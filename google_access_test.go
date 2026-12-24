package searchwire

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

const googleTestKey = "google_secret_test_key"

func clearGoogleKeys(t *testing.T) {
	t.Helper()
	t.Setenv("GOOGLE_API_KEY", "")
	t.Setenv("YOUTUBE_API_KEY", "")
	t.Setenv("SERPER_API_KEY", "")
}

// googleErrorInfoBody is the error body Google APIs send: a google.rpc.Status
// with an ErrorInfo detail, and errors[] when legacy is set. The shape was
// observed on 2026-12-24 from keyless requests to these APIs.
func googleErrorInfoBody(code int, reason, legacy, metadata string) string {
	errorsField := ""
	if legacy != "" {
		errorsField = fmt.Sprintf(`"errors":[{"message":"m","domain":"global","reason":%q}],`, legacy)
	}
	return fmt.Sprintf(`{"error":{"code":%d,"message":"m",%s"status":"S","details":[`+
		`{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":%q,"domain":"googleapis.com","metadata":{%s}},`+
		`{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","locale":"en-US","message":"m"}]}}`,
		code, errorsField, reason, metadata)
}

// googleServiceOf maps a request to the service it probes or searches.
func googleServiceOf(t *testing.T, req *http.Request) GoogleService {
	t.Helper()
	switch {
	case strings.HasPrefix(req.URL.Path, "/youtube/v3/"):
		return GoogleYouTube
	case req.URL.Host == "developerknowledge.googleapis.com":
		return GoogleDeveloperKnowledge
	case strings.HasPrefix(req.URL.Path, "/books/v1/"):
		return GoogleBooks
	case req.URL.Host == "factchecktools.googleapis.com":
		return GoogleFactCheck
	}
	t.Errorf("unexpected request %s", req.URL)
	return ""
}

type googleReply struct {
	status int
	body   string
	err    error
}

// googleClient answers each service with its reply (200 {} by default) and
// records the requests.
type googleClient struct {
	t        *testing.T
	replies  map[GoogleService]googleReply
	mu       sync.Mutex
	requests map[GoogleService]*http.Request
}

func (c *googleClient) Do(req *http.Request) (*http.Response, error) {
	service := googleServiceOf(c.t, req)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.requests == nil {
		c.requests = make(map[GoogleService]*http.Request)
	}
	c.requests[service] = req
	reply, ok := c.replies[service]
	if !ok {
		return jsonResponse(http.StatusOK, `{}`, nil), nil
	}
	if reply.err != nil {
		return nil, reply.err
	}
	return jsonResponse(reply.status, reply.body, nil), nil
}

func TestClassifyGoogleAccess(t *testing.T) {
	legacyOnly := func(code int, reason string) googleReply {
		return googleReply{status: code, body: fmt.Sprintf(`{"error":{"code":%d,"message":"m","errors":[{"reason":%q}]}}`, code, reason)}
	}
	cases := []struct {
		name   string
		reply  googleReply
		access GoogleAccess
		reason string
		says   string
	}{
		{"ok", googleReply{status: 200, body: `{}`}, GoogleAllowed, "", ""},
		{"service disabled", googleReply{status: 403, body: googleErrorInfoBody(403, "SERVICE_DISABLED", "accessNotConfigured", "")}, GoogleDenied, "SERVICE_DISABLED", "not enabled"},
		{"legacy not configured", legacyOnly(403, "accessNotConfigured"), GoogleDenied, "accessNotConfigured", "not enabled"},
		{"invalid key is a 400", googleReply{status: 400, body: googleErrorInfoBody(400, "API_KEY_INVALID", "badRequest", "")}, GoogleDenied, "API_KEY_INVALID", "invalid"},
		{"key expired", legacyOnly(400, "keyExpired"), GoogleDenied, "keyExpired", "expired"},
		{"api restriction", googleReply{status: 403, body: googleErrorInfoBody(403, "API_KEY_SERVICE_BLOCKED", "forbidden", "")}, GoogleDenied, "API_KEY_SERVICE_BLOCKED", "API restrictions"},
		{"ip restriction", googleReply{status: 403, body: googleErrorInfoBody(403, "API_KEY_IP_ADDRESS_BLOCKED", "", "")}, GoogleDenied, "API_KEY_IP_ADDRESS_BLOCKED", "IP address"},
		{"referrer restriction", googleReply{status: 403, body: googleErrorInfoBody(403, "API_KEY_HTTP_REFERRER_BLOCKED", "", "")}, GoogleDenied, "API_KEY_HTTP_REFERRER_BLOCKED", "websites"},
		{"unlisted 403", googleReply{status: 403, body: googleErrorInfoBody(403, "ACCESS_DENIED", "forbidden", "")}, GoogleDenied, "ACCESS_DENIED", "refused"},
		{"403 without a body", googleReply{status: 403, body: ""}, GoogleDenied, "", "refused"},
		{"youtube quota is a 403", legacyOnly(403, "quotaExceeded"), GoogleAllowed, "quotaExceeded", "quota"},
		{"rate limit", googleReply{status: 429, body: googleErrorInfoBody(429, "RATE_LIMIT_EXCEEDED", "rateLimitExceeded", `"quota_limit_value":"100"`)}, GoogleAllowed, "RATE_LIMIT_EXCEEDED", "quota"},
		{"quota of zero", googleReply{status: 429, body: googleErrorInfoBody(429, "RATE_LIMIT_EXCEEDED", "rateLimitExceeded", `"quota_limit_value":"0"`)}, GoogleDenied, "RATE_LIMIT_EXCEEDED", "quota of 0"},
		{"server error", googleReply{status: 503, body: `{"error":{"code":503}}`}, GoogleUnverified, "", "503"},
		{"network error", googleReply{err: errors.New("dial tcp: timeout")}, GoogleUnverified, "", "timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearGoogleKeys(t)
			statuses := CheckGoogle(context.Background(), Config{
				HTTPClient: &googleClient{t: t, replies: map[GoogleService]googleReply{GoogleBooks: tc.reply}},
				Google:     GoogleConfig{APIKey: googleTestKey, Services: []GoogleService{GoogleBooks}},
			})
			if len(statuses) != 1 {
				t.Fatalf("statuses = %#v", statuses)
			}
			got := statuses[0]
			if got.Service != GoogleBooks || got.Access != tc.access || got.Reason != tc.reason || !strings.Contains(got.Message, tc.says) {
				t.Fatalf("status = %#v", got)
			}
		})
	}
}

func TestCheckGoogleProbesEveryServiceCheaply(t *testing.T) {
	clearGoogleKeys(t)
	client := &googleClient{t: t}
	statuses := CheckGoogle(context.Background(), Config{HTTPClient: client, Google: GoogleConfig{APIKey: googleTestKey}})
	if len(statuses) != len(GoogleServices()) || len(client.requests) != len(GoogleServices()) {
		t.Fatalf("statuses = %#v, requests = %d", statuses, len(client.requests))
	}
	// search.list allows 100 calls a day, so the check must not use it.
	if path := client.requests[GoogleYouTube].URL.Path; path != "/youtube/v3/videos" {
		t.Fatalf("youtube probe path = %q", path)
	}
	for service, req := range client.requests {
		if req.Header.Get("X-Goog-Api-Key") != googleTestKey {
			t.Errorf("%s: key header = %q", service, req.Header.Get("X-Goog-Api-Key"))
		}
		if strings.Contains(req.URL.String(), googleTestKey) {
			t.Errorf("%s: key in URL %s", service, req.URL)
		}
	}
}

func TestCheckGoogleWithoutKeyMakesNoRequest(t *testing.T) {
	clearGoogleKeys(t)
	client := &googleClient{t: t}
	searcher, statuses := NewChecked(context.Background(), Config{HTTPClient: client})
	if statuses != nil || len(client.requests) != 0 {
		t.Fatalf("statuses = %#v, requests = %d", statuses, len(client.requests))
	}
	if !slices.Equal(searcher.Sources(), New(Config{HTTPClient: client}).Sources()) {
		t.Fatalf("sources = %v", searcher.Sources())
	}
}

func TestCheckGoogleRedactsKey(t *testing.T) {
	clearGoogleKeys(t)
	statuses := CheckGoogle(context.Background(), Config{
		HTTPClient: &googleClient{t: t, replies: map[GoogleService]googleReply{GoogleBooks: {err: errors.New("proxy refused " + googleTestKey)}}},
		Google:     GoogleConfig{APIKey: googleTestKey, Services: []GoogleService{GoogleBooks}},
	})
	if len(statuses) != 1 || strings.Contains(statuses[0].Message, googleTestKey) {
		t.Fatalf("statuses = %#v", statuses)
	}
}

func mediaNames(s *Searcher) []string {
	var names []string
	for _, src := range s.mediaSources {
		names = append(names, src.name())
	}
	return names
}

func TestNewCheckedRegistersAllowedAndDropsDenied(t *testing.T) {
	clearGoogleKeys(t)
	disabled := googleReply{status: 403, body: googleErrorInfoBody(403, "SERVICE_DISABLED", "accessNotConfigured", "")}
	client := &googleClient{t: t, replies: map[GoogleService]googleReply{
		GoogleBooks:     disabled,
		GoogleFactCheck: {status: 503, body: `{}`},
	}}
	searcher, statuses := NewChecked(context.Background(), Config{HTTPClient: client, Google: GoogleConfig{APIKey: googleTestKey}})
	if len(statuses) != 4 {
		t.Fatalf("statuses = %#v", statuses)
	}
	sources := searcher.Sources()
	if !slices.Contains(sources, "developerknowledge") {
		t.Errorf("allowed service missing: %v", sources)
	}
	if slices.Contains(sources, "googlebooks") {
		t.Errorf("denied service registered: %v", sources)
	}
	if !slices.Contains(sources, "factcheck") {
		t.Errorf("unverified service missing: %v", sources)
	}
	if !slices.Contains(mediaNames(searcher), "youtube") {
		t.Errorf("youtube missing: %v", mediaNames(searcher))
	}
	for _, name := range searcher.DefaultSources() {
		if name == "developerknowledge" || name == "factcheck" {
			t.Errorf("%s joined the default search", name)
		}
	}
}

// TestNewCheckedReusesYouTubeKey covers a host that only has the YouTube key:
// it opens the other services too, even when YouTube itself is denied.
func TestNewCheckedReusesYouTubeKey(t *testing.T) {
	clearGoogleKeys(t)
	t.Setenv("YOUTUBE_API_KEY", googleTestKey)
	client := &googleClient{t: t, replies: map[GoogleService]googleReply{
		GoogleYouTube: {status: 403, body: googleErrorInfoBody(403, "API_KEY_SERVICE_BLOCKED", "forbidden", "")},
	}}
	searcher, _ := NewChecked(context.Background(), Config{HTTPClient: client})
	if slices.Contains(mediaNames(searcher), "youtube") {
		t.Errorf("denied youtube registered")
	}
	if !slices.Contains(searcher.Sources(), "googlebooks") {
		t.Fatalf("sources = %v", searcher.Sources())
	}
	if _, err := searcher.SearchWithOptions(context.Background(), "go", SearchOptions{Sources: []string{"googlebooks"}}); err != nil {
		t.Fatal(err)
	}
	if got := client.requests[GoogleBooks].Header.Get("X-Goog-Api-Key"); got != googleTestKey {
		t.Fatalf("books key = %q", got)
	}
}

func TestYouTubePrefersItsOwnKey(t *testing.T) {
	clearGoogleKeys(t)
	cfg := Config{YouTube: YouTubeConfig{APIKey: "yt"}, Google: GoogleConfig{APIKey: "shared"}}
	if got := cfg.googleServiceKey(GoogleYouTube); got != "yt" {
		t.Errorf("youtube key = %q", got)
	}
	if got := cfg.googleServiceKey(GoogleBooks); got != "shared" {
		t.Errorf("books key = %q", got)
	}
}

func TestGoogleEnabledFalse(t *testing.T) {
	clearGoogleKeys(t)
	off := false
	cfg := Config{YouTube: YouTubeConfig{APIKey: "yt"}, Google: GoogleConfig{Enabled: &off, APIKey: "shared"}}
	if got := cfg.googleServiceKey(GoogleBooks); got != "" {
		t.Errorf("books key = %q", got)
	}
	if got := cfg.googleServiceKey(GoogleYouTube); got != "yt" {
		t.Errorf("youtube key = %q", got)
	}
}

// TestNewIgnoresGoogleKeyWithoutServices guards hosts that set GOOGLE_API_KEY
// for something else, such as Gemini: New must not act on it.
func TestNewIgnoresGoogleKeyWithoutServices(t *testing.T) {
	clearGoogleKeys(t)
	before, beforeMedia := New(Config{}).Sources(), mediaNames(New(Config{}))
	t.Setenv("GOOGLE_API_KEY", googleTestKey)
	s := New(Config{})
	if !slices.Equal(s.Sources(), before) || !slices.Equal(mediaNames(s), beforeMedia) {
		t.Fatalf("sources = %v, media = %v", s.Sources(), mediaNames(s))
	}
}

func TestNewRegistersNamedGoogleServices(t *testing.T) {
	clearGoogleKeys(t)
	t.Setenv("GOOGLE_API_KEY", googleTestKey)
	s := New(Config{Google: GoogleConfig{Services: []GoogleService{" YouTube ", "FactCheck", "nope"}}})
	if !slices.Contains(mediaNames(s), "youtube") || !slices.Contains(s.Sources(), "factcheck") || slices.Contains(s.Sources(), "googlebooks") {
		t.Fatalf("sources = %v, media = %v", s.Sources(), mediaNames(s))
	}
	if !slices.Contains(s.secrets, googleTestKey) {
		t.Fatal("google key is not redacted from tool output")
	}
}
