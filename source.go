package searchwire

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

const rrfK = 60

type source interface {
	name() string
	search(context.Context, *fetcher, string, int) ([]sourceResult, error)
}

// sharedIndexSource marks a source that serves another engine's index.
// Sources of one family are not independent opinions, so together they get
// one vote for a page in fuseResults.
type sharedIndexSource interface {
	indexFamily() string
}

// indexFamily names the index behind a source: the family it declares, or the
// source itself.
func indexFamily(src source) string {
	if s, ok := src.(sharedIndexSource); ok {
		return s.indexFamily()
	}
	return src.name()
}

// Startpage sends queries to Google and Bing; Serper returns Google's
// results. The news types repeat pages of the same provider's web search.
func (startpageSource) indexFamily() string     { return "google" }
func (serperSource) indexFamily() string        { return "google" }
func (serperNewsSource) indexFamily() string    { return "google" }
func (serperScholarSource) indexFamily() string { return "google" }
func (braveNewsSource) indexFamily() string     { return "brave" }
func (tavilyNewsSource) indexFamily() string    { return "tavily" }

// ballot adds up reciprocal-rank votes for one page, counting only the best
// rank of each voter.
type ballot map[string]float64

// cast records a vote and returns how much it adds to the total.
func (b ballot) cast(voter string, score float64) float64 {
	gain := max(score-b[voter], 0)
	b[voter] += gain
	return gain
}

type sourceResult struct {
	title   string
	url     string
	snippet string
	rank    int
}

type fetcher struct {
	client          HTTPClient
	userAgent       string
	maxResponseSize int64
}

func newFetcher(client HTTPClient, userAgent string, maxSize int64) *fetcher {
	return &fetcher{
		client:          client,
		userAgent:       userAgent,
		maxResponseSize: maxSize,
	}
}

func (f *fetcher) get(ctx context.Context, rawURL, accept string, allowedTypes []string) ([]byte, error) {
	return f.getWithHeaders(ctx, rawURL, accept, allowedTypes, nil)
}

func (f *fetcher) getWithHeaders(ctx context.Context, rawURL, accept string, allowedTypes []string, headers http.Header) ([]byte, error) {
	return f.do(ctx, http.MethodGet, rawURL, accept, "", nil, allowedTypes, headers)
}

func (f *fetcher) postJSON(ctx context.Context, rawURL string, body []byte, headers http.Header) ([]byte, error) {
	return f.do(ctx, http.MethodPost, rawURL, "application/json", "application/json", bytes.NewReader(body), []string{"application/json"}, headers)
}

func (f *fetcher) do(ctx context.Context, method, rawURL, accept, contentType string, requestBody io.Reader, allowedTypes []string, headers http.Header) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, requestBody)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", f.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for name, values := range headers {
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(body)) > f.maxResponseSize {
		return nil, ErrResponseTooLarge
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, newHTTPError(resp, body)
	}
	if err := validateContentType(resp.Header.Get("Content-Type"), allowedTypes); err != nil {
		return nil, err
	}
	return body, nil
}

func (f *fetcher) getGitHub(ctx context.Context, rawURL, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", f.userAgent)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxResponseSize+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if int64(len(body)) > f.maxResponseSize {
		return nil, ErrResponseTooLarge
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, newHTTPError(resp, body)
	}
	if err := validateContentType(resp.Header.Get("Content-Type"), []string{"application/json"}); err != nil {
		return nil, err
	}
	return body, nil
}

// challengeMarkers are lowercase substrings that identify bot-challenge /
// CAPTCHA interstitials served in place of a results page.
var challengeMarkers = []string{
	"anubis_challenge", "captcha", "cf-challenge", "challenge-platform",
	"cf_chl_", "are you a robot", "unusual traffic",
}

// checkScrapeBlocked turns a results page that parsed to nothing into an
// explicit error when it is a bot challenge, so the source shows up in
// Response.Errors instead of silently contributing zero hits.
func checkScrapeBlocked(body []byte, results []sourceResult) error {
	if len(results) > 0 {
		return nil
	}
	lower := strings.ToLower(string(body))
	for _, marker := range challengeMarkers {
		if strings.Contains(lower, marker) {
			return ErrSourceBlocked
		}
	}
	return nil
}

func validateContentType(header string, allowed []string) error {
	if len(allowed) == 0 || strings.TrimSpace(header) == "" {
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil || mediaType == "" {
		return nil
	}
	for _, allowedType := range allowed {
		if mediaType == allowedType {
			return nil
		}
		if allowedType == "application/json" && (strings.HasSuffix(mediaType, "+json") || mediaType == "application/json") {
			return nil
		}
		if allowedType == "text/html" && strings.HasPrefix(mediaType, "text/html") {
			return nil
		}
	}
	return fmt.Errorf("%w: %q", ErrUnexpectedContentType, mediaType)
}

func isSafeResultURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if strings.HasPrefix(strings.ToLower(raw), "javascript:") {
		return false
	}
	if strings.HasPrefix(raw, "//") {
		return false
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return false
	}
	return true
}

func defaultSources() []source {
	return sourcesFromConfig(DefaultConfig())
}

func sourceNames(sources []source) []string {
	names := make([]string, len(sources))
	for i, src := range sources {
		names[i] = src.name()
	}
	return names
}

func orderSourceErrors(failures []SourceError, sources []source) []SourceError {
	names := make([]string, len(sources))
	for i, src := range sources {
		names[i] = src.name()
	}
	return orderSourceErrorsByName(failures, names)
}

func orderSourceErrorsByName(failures []SourceError, names []string) []SourceError {
	if len(failures) <= 1 {
		return failures
	}
	order := make(map[string]int, len(names))
	for i, name := range names {
		order[name] = i
	}
	ordered := append([]SourceError(nil), failures...)
	for i := range ordered {
		for j := i + 1; j < len(ordered); j++ {
			if order[ordered[j].Source] < order[ordered[i].Source] {
				ordered[i], ordered[j] = ordered[j], ordered[i]
			}
		}
	}
	return ordered
}

// newSearcherWithSources is used by package tests to inject fake sources.
func newSearcherWithSources(sources []source, cfg Config) *Searcher {
	s := New(cfg)
	s.sources = sources
	return s
}
