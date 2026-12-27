package searchwire

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// MediaKind identifies the kind of media a result points to.
type MediaKind string

const (
	MediaImage MediaKind = "image"
	MediaAudio MediaKind = "audio"
	MediaVideo MediaKind = "video"
)

// LicenseKind is the normalised licence. Filled by normalizeMediaLicense only.
type LicenseKind string

const (
	LicenseCC0          LicenseKind = "cc0"
	LicensePublicDomain LicenseKind = "public-domain" // CC PDM mark or Commons "Public domain"
	LicenseCCBY         LicenseKind = "cc-by"
	LicenseCCBYSA       LicenseKind = "cc-by-sa"
	LicenseCCBYNC       LicenseKind = "cc-by-nc"
	LicenseCCBYND       LicenseKind = "cc-by-nd"
	LicenseCCBYNCSA     LicenseKind = "cc-by-nc-sa"
	LicenseCCBYNCND     LicenseKind = "cc-by-nc-nd"
	LicenseOther        LicenseKind = "other"   // a non-empty licence that is not CC or public domain; LicenseRaw keeps it as given
	LicenseUnknown      LicenseKind = "unknown" // no licence string from the provider
)

// MediaResult is one ranked media hit after per-kind deduplication and
// fusion.
type MediaResult struct {
	Kind            MediaKind
	Title           string
	PageURL         string // original page on the provider; required, must pass isSafeResultURL
	MediaURL        string // direct file URL when the provider gives one; may be empty
	ThumbnailURL    string // provider-supplied thumbnail; may be empty; never stored by searchwire
	Creator         string // plain text, HTML stripped; may be empty
	Attribution     string // built by formatMediaAttribution, always non-empty
	LicenseKind     LicenseKind
	LicenseRaw      string   // the provider's own licence string, as the adapter builds it
	LicenseURL      string   // may be empty
	Width           int      // 0 when unknown
	Height          int      // 0 when unknown
	DurationSeconds float64  // 0 when unknown; images never set it
	Sources         []string // providers that returned this page, in source order
	// Score is the reciprocal-rank-fusion weight of the hit normalised
	// against the top result of the SAME kind (top = 1.0). It is a relative
	// rank within this kind's result set, not an absolute relevance measure.
	Score float64
}

// MediaOptions controls one media search call. Zero values keep the
// configured defaults.
type MediaOptions struct {
	// Kinds restricts the search to the named media kinds. Names are matched
	// case-insensitively after trimming whitespace; a kind no selected
	// source supports is ignored and reported in MediaResponse.Warnings.
	// Empty means every kind the selected media sources support.
	Kinds []MediaKind
	// Limit caps the fused results returned per kind and bounds each
	// source's requested count per kind. When <= 0, Config.Limit applies.
	Limit int
	// Page selects the 1-based page of results; zero or less means page 1.
	// Each page holds up to Limit results per kind. Paging is stateless:
	// every call re-queries the sources, so a result can repeat across
	// pages when sources reorder, and exact paging holds only while Limit
	// is at most each source's page-size cap (Openverse 20, which is why
	// the tool caps limit at 20).
	Page int
	// Sources restricts the query to the named registered media sources.
	// Names are matched case-insensitively after trimming whitespace;
	// unknown names are ignored and reported in MediaResponse.Warnings.
	// Empty means every media source except opt-in ones ("brave" and
	// "serper", which spend credits) participates.
	Sources []string
}

// MediaResponse is the merged output of a media metasearch query.
type MediaResponse struct {
	Query   string
	Results []MediaResult
	Errors  []SourceError
	// Warnings carries non-fatal notes about the request itself, such as
	// unknown source or kind names that were ignored.
	Warnings []string
}

// mediaSource is the media-search counterpart of source: one provider that
// can return licensed media results for one or more kinds.
type mediaSource interface {
	name() string
	kinds() []MediaKind
	searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error)
}

// mediaSourceResult is one raw media hit as a source reports it. rank is
// the 1-based rank within this source's response for the kind.
type mediaSourceResult struct {
	kind            MediaKind
	title           string
	pageURL         string
	mediaURL        string
	thumbnailURL    string
	creator         string
	licenseRaw      string
	licenseURL      string
	width, height   int
	durationSeconds float64
	rank            int
}

// mediaSourceOutcome is the result of one media source's searchMedia call.
type mediaSourceOutcome struct {
	index   int
	name    string
	results []mediaSourceResult
	err     error
}

// mediaCandidate is a fused media hit while scores are still raw RRF sums.
type mediaCandidate struct {
	result         MediaResult
	score          float64
	votes          ballot
	sourcePriority int
	bestRank       int
}

// SearchMedia runs the query across the registered media sources
// concurrently and fuses the results per kind. When at least one source
// succeeds, partial failures are returned in MediaResponse.Errors.
func (s *Searcher) SearchMedia(ctx context.Context, query string, opts MediaOptions) (*MediaResponse, error) {
	if s == nil {
		return nil, ErrNilSearcher
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, ErrEmptyQuery
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = s.limit
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	page := opts.Page
	if page <= 0 {
		page = 1
	}

	registered := make(map[string]mediaSource, len(s.mediaSources))
	allNames := make([]string, 0, len(s.mediaSources))
	for _, src := range s.mediaSources {
		registered[src.name()] = src
		allNames = append(allNames, src.name())
	}

	sources := defaultMediaSources(s.mediaSources)
	var warnings []string
	if len(opts.Sources) > 0 {
		want := make(map[string]bool, len(opts.Sources))
		var unknown []string
		for _, raw := range opts.Sources {
			name := strings.ToLower(strings.TrimSpace(raw))
			if name == "" {
				continue
			}
			if _, ok := registered[name]; !ok {
				unknown = append(unknown, strconv.Quote(strings.TrimSpace(raw)))
				continue
			}
			want[name] = true
		}
		filtered := make([]mediaSource, 0, len(want))
		for _, src := range s.mediaSources {
			if want[src.name()] {
				filtered = append(filtered, src)
			}
		}
		if len(unknown) > 0 {
			msg := "unknown media source " + strings.Join(unknown, ", ") + " ignored"
			if len(filtered) == 0 {
				msg += "; no requested source is registered, searched the default media sources instead"
			}
			warnings = append(warnings, msg+" (available: "+strings.Join(allNames, ", ")+")")
		}
		if len(filtered) > 0 {
			sources = filtered
		}
	}

	supported := make(map[MediaKind]bool)
	var allKinds []MediaKind
	for _, src := range sources {
		for _, kind := range src.kinds() {
			if !supported[kind] {
				supported[kind] = true
				allKinds = append(allKinds, kind)
			}
		}
	}
	var kinds []MediaKind
	if len(opts.Kinds) == 0 {
		kinds = allKinds
	} else {
		seen := make(map[MediaKind]bool, len(opts.Kinds))
		for _, raw := range opts.Kinds {
			kind := MediaKind(strings.ToLower(strings.TrimSpace(string(raw))))
			if kind == "" || seen[kind] {
				continue
			}
			seen[kind] = true
			if !supported[kind] {
				warnings = append(warnings, fmt.Sprintf("media kind %q is not supported by the selected sources, ignored", string(kind)))
				continue
			}
			kinds = append(kinds, kind)
		}
	}
	if len(kinds) == 0 {
		return &MediaResponse{Query: query, Results: []MediaResult{}, Warnings: warnings}, nil
	}

	fanSources := make([]mediaSource, 0, len(sources))
	fanKinds := make([][]MediaKind, 0, len(sources))
	for _, src := range sources {
		offered := make(map[MediaKind]bool, len(src.kinds()))
		for _, kind := range src.kinds() {
			offered[kind] = true
		}
		var srcKinds []MediaKind
		for _, kind := range kinds {
			if offered[kind] {
				srcKinds = append(srcKinds, kind)
			}
		}
		if len(srcKinds) == 0 {
			continue
		}
		fanSources = append(fanSources, src)
		fanKinds = append(fanKinds, srcKinds)
	}

	ch := make(chan mediaSourceOutcome, len(fanSources))
	for i, src := range fanSources {
		go func(index int, src mediaSource, srcKinds []MediaKind) {
			fetcher := newFetcher(s.httpClient, s.userAgent, s.maxRawResponseSize)
			results, err := src.searchMedia(ctx, fetcher, query, srcKinds, limit, page)
			ch <- mediaSourceOutcome{index: index, name: src.name(), results: results, err: err}
		}(i, src, fanKinds[i])
	}

	// Every source runs in its own goroutine, so wall time is the slowest
	// source rather than the sum. When the caller's deadline expires first,
	// keep what already arrived: one stalled source must not discard the
	// others' results. Sources still pending are reported as failures.
	byIndex := make([]mediaSourceOutcome, len(fanSources))
	done := make([]bool, len(fanSources))
	var failures []SourceError
	successes := 0
collect:
	for range fanSources {
		select {
		case <-ctx.Done():
			if successes == 0 || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, ctx.Err()
			}
			for i, src := range fanSources {
				if !done[i] {
					failures = append(failures, SourceError{Source: src.name(), Error: "timed out before responding"})
				}
			}
			break collect
		case outcome := <-ch:
			done[outcome.index] = true
			byIndex[outcome.index] = outcome
			if outcome.err != nil {
				failures = append(failures, SourceError{Source: outcome.name, Error: outcome.err.Error()})
				continue
			}
			successes++
		}
	}

	if successes == 0 {
		return nil, &SearchError{Failures: orderSourceErrorsByName(failures, allNames)}
	}

	// Outcomes arrive in completion order; fusion needs source order so the
	// first non-empty field value wins deterministically.
	ordered := make([]mediaSourceOutcome, 0, successes)
	for i := range fanSources {
		if done[i] && byIndex[i].err == nil {
			ordered = append(ordered, byIndex[i])
		}
	}

	results := fuseMediaResults(ordered, kinds, limit)
	return &MediaResponse{
		Query:    query,
		Results:  results,
		Errors:   orderSourceErrorsByName(failures, allNames),
		Warnings: warnings,
	}, nil
}

// defaultMediaSources returns the sources a media search uses when it names
// none: all of them except opt-in ones.
func defaultMediaSources(all []mediaSource) []mediaSource {
	out := make([]mediaSource, 0, len(all))
	for _, src := range all {
		if o, ok := src.(optInSource); ok && o.optIn() {
			continue
		}
		out = append(out, src)
	}
	return out
}

// formatMediaAttribution renders the attribution line every media result
// carries so a caller can credit the creator and licence correctly.
func formatMediaAttribution(title, creator, licenseRaw, pageURL string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Untitled"
	}
	creator = strings.TrimSpace(creator)
	licenseRaw = strings.TrimSpace(licenseRaw)
	if licenseRaw == "" {
		licenseRaw = "unknown"
	}
	pageURL = strings.TrimSpace(pageURL)

	var b strings.Builder
	b.WriteString(title)
	if creator != "" {
		b.WriteString(" by ")
		b.WriteString(creator)
	}
	b.WriteString(". License: ")
	b.WriteString(licenseRaw)
	if pageURL != "" {
		b.WriteString(". Source: ")
		b.WriteString(pageURL)
	}
	return b.String()
}

// mediaPageKey normalises a page URL for deduplication: lowercase scheme
// and host, strip a trailing slash. Query and fragment are kept.
func mediaPageKey(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return strings.TrimRight(strings.ToLower(raw), "/")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

// fuseMediaResults merges per-source media hits by normalised page URL with
// reciprocal-rank fusion, per kind — kinds never fuse across each other.
// outcomes must be ordered by source priority (the order the sources were
// searched); kinds is the resolved kind list, whose order also orders the
// emitted results. limit caps each kind's fused output.
func fuseMediaResults(outcomes []mediaSourceOutcome, kinds []MediaKind, limit int) []MediaResult {
	allowed := make(map[MediaKind]bool, len(kinds))
	for _, kind := range kinds {
		allowed[kind] = true
	}

	byKind := make(map[MediaKind]map[string]*mediaCandidate, len(kinds))
	for outcomeIndex, outcome := range outcomes {
		for _, item := range outcome.results {
			if !allowed[item.kind] {
				continue
			}
			title := strings.TrimSpace(item.title)
			pageURL := strings.TrimSpace(item.pageURL)
			if title == "" || !isSafeResultURL(pageURL) {
				continue
			}
			key := mediaPageKey(pageURL)
			if key == "" {
				continue
			}
			bucket := byKind[item.kind]
			if bucket == nil {
				bucket = make(map[string]*mediaCandidate)
				byKind[item.kind] = bucket
			}
			score := 1.0 / (rrfK + float64(item.rank))
			candidate, ok := bucket[key]
			if !ok {
				bucket[key] = &mediaCandidate{
					result: MediaResult{
						Kind:            item.kind,
						Title:           title,
						PageURL:         pageURL,
						MediaURL:        strings.TrimSpace(item.mediaURL),
						ThumbnailURL:    strings.TrimSpace(item.thumbnailURL),
						Creator:         strings.TrimSpace(item.creator),
						LicenseRaw:      strings.TrimSpace(item.licenseRaw),
						LicenseURL:      strings.TrimSpace(item.licenseURL),
						Width:           item.width,
						Height:          item.height,
						DurationSeconds: item.durationSeconds,
						Sources:         []string{outcome.name},
					},
					score:          score,
					votes:          ballot{outcome.name: score},
					sourcePriority: outcomeIndex,
					bestRank:       item.rank,
				}
				continue
			}
			// A page that one source lists twice still gets one vote from it.
			candidate.score += candidate.votes.cast(outcome.name, score)
			if !containsString(candidate.result.Sources, outcome.name) {
				candidate.result.Sources = append(candidate.result.Sources, outcome.name)
			}
			// The first non-empty value in source order wins each field;
			// outcomes arrive in source order, so only empty fields fill.
			if candidate.result.MediaURL == "" {
				candidate.result.MediaURL = strings.TrimSpace(item.mediaURL)
			}
			if candidate.result.ThumbnailURL == "" {
				candidate.result.ThumbnailURL = strings.TrimSpace(item.thumbnailURL)
			}
			if candidate.result.Creator == "" {
				candidate.result.Creator = strings.TrimSpace(item.creator)
			}
			if candidate.result.LicenseRaw == "" {
				candidate.result.LicenseRaw = strings.TrimSpace(item.licenseRaw)
			}
			if candidate.result.LicenseURL == "" {
				candidate.result.LicenseURL = strings.TrimSpace(item.licenseURL)
			}
			if candidate.result.Width == 0 {
				candidate.result.Width = item.width
			}
			if candidate.result.Height == 0 {
				candidate.result.Height = item.height
			}
			if candidate.result.DurationSeconds == 0 {
				candidate.result.DurationSeconds = item.durationSeconds
			}
			if outcomeIndex < candidate.sourcePriority || (outcomeIndex == candidate.sourcePriority && item.rank < candidate.bestRank) {
				candidate.sourcePriority = outcomeIndex
				candidate.bestRank = item.rank
			}
		}
	}

	results := make([]MediaResult, 0)
	for _, kind := range kinds {
		bucket := byKind[kind]
		if len(bucket) == 0 {
			continue
		}
		candidates := make([]*mediaCandidate, 0, len(bucket))
		for _, candidate := range bucket {
			candidates = append(candidates, candidate)
		}
		sort.Slice(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.score != b.score {
				return a.score > b.score
			}
			if a.sourcePriority != b.sourcePriority {
				return a.sourcePriority < b.sourcePriority
			}
			if a.bestRank != b.bestRank {
				return a.bestRank < b.bestRank
			}
			return a.result.PageURL < b.result.PageURL
		})
		count := min(limit, len(candidates))
		if count <= 0 {
			continue
		}
		topScore := candidates[0].score
		for i := 0; i < count; i++ {
			candidate := candidates[i]
			result := candidate.result
			result.Sources = append([]string(nil), candidate.result.Sources...)
			if topScore > 0 {
				result.Score = candidate.score / topScore
			}
			result.LicenseKind = normalizeMediaLicense(result.LicenseRaw)
			result.Attribution = formatMediaAttribution(result.Title, result.Creator, result.LicenseRaw, result.PageURL)
			results = append(results, result)
		}
	}
	return results
}

// mediaSourcesFromConfig registers the built-in media sources. Keyed
// providers join only when their key resolves and they are not disabled.
func mediaSourcesFromConfig(cfg Config) []mediaSource {
	sources := []mediaSource{openverseSource{}, commonsSource{}, internetArchiveSource{}}
	if settings := cfg.Pixabay.resolved(); settings.enabled && settings.apiKey != "" {
		sources = append(sources, pixabaySource{apiKey: settings.apiKey})
	}
	if settings := cfg.Pexels.resolved(); settings.enabled && settings.apiKey != "" {
		sources = append(sources, pexelsSource{apiKey: settings.apiKey})
	}
	if settings := cfg.YouTube.resolved(); settings.enabled && settings.apiKey != "" {
		sources = append(sources, youtubeSource{apiKey: settings.apiKey})
	} else if key := cfg.selectedGoogleKey(GoogleYouTube); key != "" {
		sources = append(sources, youtubeSource{apiKey: key})
	}
	if settings := cfg.Brave.resolved(); settings.enabled && settings.apiKey != "" {
		sources = append(sources, braveMediaSource{apiKey: settings.apiKey})
	}
	if key := cfg.Serper.activeKey(); key != "" {
		sources = append(sources, serperMediaSource{apiKey: key})
	}
	return sources
}

// newSearcherWithMediaSources is used by package tests to inject fake media
// sources.
func newSearcherWithMediaSources(mediaSources []mediaSource, cfg Config) *Searcher {
	s := New(cfg)
	s.mediaSources = mediaSources
	return s
}
