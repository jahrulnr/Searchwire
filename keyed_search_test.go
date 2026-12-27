package searchwire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The fixtures used here (keenable-search, exa-search, youcom-search,
// parallel-search, perplexity-search, brave-news, brave-images, brave-videos,
// tavily-news) are synthetic: they follow the response schemas in each
// provider's reference, read 2026-12-27, with made-up pages. None of them is a
// recorded reply. docs/search-provider-contracts.md lists the sources.

const keyedTestKey = "keyed_secret_test_key"

// keyedCase describes one keyed search API and what its fixture must become.
type keyedCase struct {
	src      source
	fixture  string
	method   string
	url      string // without query string
	header   string // the header that carries the key
	value    string
	optIn    bool
	family   string
	params   map[string]any // JSON body, or query parameters for GET
	capped   func(params map[string]any) any
	maxAsked float64
	want     []sourceResult
}

func keyedCases() []keyedCase {
	field := func(name string) func(map[string]any) any {
		return func(p map[string]any) any { return p[name] }
	}
	return []keyedCase{
		{
			src: keenableSource{apiKey: keyedTestKey}, fixture: "keenable-search.json",
			method: http.MethodPost, url: "https://api.keenable.ai/v1/search", header: "X-API-Key", value: keyedTestKey, family: "keenable",
			params: map[string]any{"query": "go context", "max_results": 5.0, "snippet_max_length": 1000.0, "disable_cards": true},
			capped: field("max_results"), maxAsked: 50,
			want: []sourceResult{
				{title: "Example paper on quantization", url: "https://arxiv.org/abs/0000.00001", snippet: "[2026-10-30] We study **post-training** quantization of language models.", rank: 1},
				{title: "example.com/quantization.pdf", url: "https://example.com/quantization.pdf", rank: 2},
			},
		},
		{
			src: ExaConfig{APIKey: keyedTestKey}.source(), fixture: "exa-search.json",
			method: http.MethodPost, url: "https://api.exa.ai/search", header: "X-Api-Key", value: keyedTestKey, family: "exa",
			params: map[string]any{"query": "go context", "type": "lite", "numResults": 5.0, "contents": map[string]any{"highlights": true}},
			capped: field("numResults"), maxAsked: 10,
			want: []sourceResult{
				{title: "An example result", url: "https://example.com/llm", snippet: "[2025-04-14] First relevant excerpt. … Second relevant excerpt.", rank: 1},
				{title: "example.org/untitled", url: "https://example.org/untitled/", snippet: "Excerpt of a page without a title.", rank: 2},
			},
		},
		{
			src: youComSource{apiKey: keyedTestKey}, fixture: "youcom-search.json",
			method: http.MethodPost, url: "https://ydc-index.io/v1/search", header: "X-API-Key", value: keyedTestKey, family: "youcom",
			params: map[string]any{"query": "go context", "count": 5.0},
			capped: field("count"), maxAsked: 100,
			want: []sourceResult{
				{title: "Example article title", url: "https://example.com/article", snippet: "[2026-01-15] Short description of the page.", rank: 1},
				{title: "Another title", url: "https://example.org/other", snippet: "First fragment. … Second fragment.", rank: 2},
			},
		},
		{
			src: ParallelConfig{APIKey: keyedTestKey}.source(), fixture: "parallel-search.json",
			method: http.MethodPost, url: "https://api.parallel.ai/v1/search", header: "X-Api-Key", value: keyedTestKey, family: "parallel",
			params: map[string]any{"search_queries": []any{"go context"}, "mode": "fast", "advanced_settings": map[string]any{"max_results": 5.0}},
			capped: func(p map[string]any) any {
				settings, _ := p["advanced_settings"].(map[string]any)
				return settings["max_results"]
			}, maxAsked: 10,
			want: []sourceResult{
				{title: "Sample webpage title", url: "https://www.example.com", snippet: "[2024-01-15] Sample excerpt 1 … Sample excerpt 2", rank: 1},
				{title: "www.example.org/docs", url: "https://www.example.org/docs/", rank: 2},
			},
		},
		{
			src: perplexitySource{apiKey: keyedTestKey, searchType: perplexityDefaultSearchType}, fixture: "perplexity-search.json",
			method: http.MethodPost, url: "https://api.perplexity.ai/search", header: "Authorization", value: "Bearer " + keyedTestKey, optIn: true, family: "perplexity",
			params: map[string]any{"query": "go context", "search_type": "fast", "max_results": 5.0, "max_tokens_per_page": 256.0},
			capped: field("max_results"), maxAsked: 20,
			want: []sourceResult{
				{title: "Example Result Title", url: "https://example.com/post", snippet: "[2025-03-01] A short excerpt relevant to the query.", rank: 1},
				{title: "Undated result", url: "https://example.com/undated", snippet: "Another excerpt.", rank: 2},
			},
		},
		{
			src: braveNewsSource{apiKey: keyedTestKey}, fixture: "brave-news.json",
			method: http.MethodGet, url: "https://api.search.brave.com/res/v1/news/search", header: "X-Subscription-Token", value: keyedTestKey, optIn: true, family: "brave",
			params: map[string]any{"q": "go context", "count": "5"},
			capped: func(p map[string]any) any { return map[string]any{"50": 50.0}[p["count"].(string)] }, maxAsked: 50,
			want: []sourceResult{
				{title: "Example article title", url: "https://example.com/article", snippet: "[example.com · 2025-01-15] Example description of the article.", rank: 1},
				{title: "Fresh article", url: "https://news.example.org/fresh", snippet: "[3 hours ago]", rank: 2},
			},
		},
		{
			src: tavilyNewsSource{apiKey: keyedTestKey}, fixture: "tavily-news.json",
			method: http.MethodPost, url: "https://api.tavily.com/search", header: "Authorization", value: "Bearer " + keyedTestKey, optIn: true, family: "tavily",
			params: map[string]any{"query": "go context", "max_results": 5.0, "topic": "news"},
			capped: field("max_results"), maxAsked: 20,
			want: []sourceResult{
				{title: "Example headline", url: "https://news.example.com/story", snippet: "[2025-03-11] What happened, in short.", rank: 1},
				{title: "Undated headline", url: "https://news.example.com/undated", snippet: "No date here.", rank: 2},
			},
		},
	}
}

// runKeyed sends one search through src to a fake server and returns what the
// server saw.
func runKeyed(t *testing.T, src source, limit int, reply func() (*http.Response, error)) ([]sourceResult, *http.Request, map[string]any, error) {
	t.Helper()
	var seen *http.Request
	params := map[string]any{}
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		seen = r
		if r.Body != nil {
			raw, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Errorf("request body %q: %v", raw, err)
			}
		}
		for name, values := range r.URL.Query() {
			params[name] = values[0]
		}
		return reply()
	})}
	results, err := src.search(context.Background(), newFetcher(client, defaultUserAgent, defaultMaxResponseBytes), "go context", limit)
	return results, seen, params, err
}

func forEachKeyed(t *testing.T, fn func(*testing.T, keyedCase)) {
	t.Helper()
	for _, tc := range keyedCases() {
		t.Run(tc.src.name(), func(t *testing.T) { fn(t, tc) })
	}
}

func TestKeyedSearchContract(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		results, req, params, err := runKeyed(t, tc.src, 5, func() (*http.Response, error) {
			return jsonResponse(http.StatusOK, readFixtureString(t, tc.fixture), nil), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		endpoint := *req.URL
		endpoint.RawQuery = ""
		if req.Method != tc.method || endpoint.String() != tc.url {
			t.Errorf("request = %s %s", req.Method, req.URL)
		}
		if got := req.Header.Get(tc.header); got != tc.value {
			t.Errorf("%s = %q", tc.header, got)
		}
		if strings.Contains(req.URL.String(), keyedTestKey) {
			t.Error("the key is in the URL")
		}
		if !reflect.DeepEqual(params, tc.params) {
			t.Errorf("params = %#v, want %#v", params, tc.params)
		}
		if !reflect.DeepEqual(results, tc.want) {
			t.Errorf("results = %#v\nwant %#v", results, tc.want)
		}
		if isOptIn(tc.src) != tc.optIn || indexFamily(tc.src) != tc.family || !hasTrustedRanking(tc.src) {
			t.Errorf("opt-in = %v, family = %q, trusted = %v", isOptIn(tc.src), indexFamily(tc.src), hasTrustedRanking(tc.src))
		}
	})
}

// TestKeyedSearchAsksWithinLimits pins the largest request each source may
// make: the documented maximum, or for Exa and Parallel the number of results
// included in the base price.
func TestKeyedSearchAsksWithinLimits(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		_, _, params, err := runKeyed(t, tc.src, 1000, func() (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{}`, nil), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := tc.capped(params); got != tc.maxAsked {
			t.Fatalf("asked for %v results, want %v", got, tc.maxAsked)
		}
	})
}

func TestKeyedSearchEmptyReplies(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		for _, body := range []string{`{}`, `{"results":null}`} {
			results, _, _, err := runKeyed(t, tc.src, 5, func() (*http.Response, error) {
				return jsonResponse(http.StatusOK, body, nil), nil
			})
			if err != nil || len(results) != 0 {
				t.Errorf("%s: results = %#v, err = %v", body, results, err)
			}
		}
	})
}

func TestKeyedSearchMalformedReplies(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		for _, body := range []string{``, `{`, `[]`, `{"results":"none"}`} {
			_, _, _, err := runKeyed(t, tc.src, 5, func() (*http.Response, error) {
				return jsonResponse(http.StatusOK, body, nil), nil
			})
			if err == nil || !strings.Contains(err.Error(), "parse") {
				t.Errorf("%q: err = %v", body, err)
			}
		}
		_, _, _, err := runKeyed(t, tc.src, 5, func() (*http.Response, error) {
			resp := jsonResponse(http.StatusOK, `<html></html>`, nil)
			resp.Header.Set("Content-Type", "text/html")
			return resp, nil
		})
		if !errors.Is(err, ErrUnexpectedContentType) {
			t.Errorf("html reply: err = %v", err)
		}
	})
}

// TestKeyedSearchRefusals checks that a refused key, an empty balance, and a
// rate limit stay distinguishable, and that a key echoed by the server shows
// in no part of the error.
func TestKeyedSearchRefusals(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusTooManyRequests} {
			_, _, _, err := runKeyed(t, tc.src, 5, func() (*http.Response, error) {
				return jsonResponse(status, `{"error":{"message":"refused `+keyedTestKey+`"},"detail":["`+keyedTestKey+`"]}`, http.Header{"Retry-After": {"7"}}), nil
			})
			var httpErr *HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode != status || httpErr.RetryAfter != 7 {
				t.Errorf("status %d: err = %#v", status, err)
				continue
			}
			envelope, _ := json.Marshal(httpErr.ErrorBody)
			if strings.Contains(err.Error()+httpErr.Body+string(envelope), keyedTestKey) {
				t.Errorf("status %d: key leaked: %v %s", status, err, envelope)
			}
			if !strings.Contains(string(envelope), "[redacted]") {
				t.Errorf("status %d: error body lost: %s", status, envelope)
			}
		}
	})
}

func TestKeyedSearchTimeoutKeepsOtherResults(t *testing.T) {
	forEachKeyed(t, func(t *testing.T, tc keyedCase) {
		client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		})}
		s := newSearcherWithSources([]source{
			fakeSource{nameValue: "steady", searchFn: okSource("https://go.dev/")},
			tc.src,
		}, Config{HTTPClient: client})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		resp, err := s.SearchWithOptions(ctx, "go", SearchOptions{Sources: []string{"steady", tc.src.name()}})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Results) != 1 || len(resp.Errors) != 1 || resp.Errors[0].Source != tc.src.name() {
			t.Fatalf("results = %#v errors = %#v", resp.Results, resp.Errors)
		}
	})
}

func TestKeyedHitsAreFiltered(t *testing.T) {
	got := rankKeyedHits([]keyedHit{
		{title: "script", url: "javascript:alert(1)"},
		{title: "no link"},
		{title: " Kept  one ", url: " https://example.com/a ", snippet: strings.Repeat("word ", 1000)},
		{url: "https://example.com"},
		{title: "past the limit", url: "https://example.com/c"},
	}, 2)
	if len(got) != 2 || got[0].title != "Kept one" || got[0].url != "https://example.com/a" || got[0].rank != 1 || got[1].title != "example.com" || got[1].rank != 2 {
		t.Fatalf("results = %#v", got)
	}
	if n := len(got[0].snippet); n > keyedSnippetMaxLen {
		t.Fatalf("snippet is %d bytes", n)
	}
}

// clearSearchKeys makes a test independent of the developer's own keys.
func clearSearchKeys(t *testing.T) {
	t.Helper()
	clearGoogleKeys(t)
	for _, env := range []string{
		"BRAVE_SEARCH_API_KEY", "TAVILY_API_KEY", "PERPLEXITY_API_KEY", "SEMANTIC_SCHOLAR_API_KEY",
		"KEENABLE_API_KEY", "EXA_API_KEY", "YDC_API_KEY", "PARALLEL_API_KEY",
		"EXA_SEARCH_TYPE", "PARALLEL_SEARCH_MODE", "PERPLEXITY_SEARCH_TYPE",
	} {
		t.Setenv(env, "")
	}
}

// TestKeyedSourcesRegistration pins which sources each key opens, and which
// of those join the default search.
func TestKeyedSourcesRegistration(t *testing.T) {
	on, off := true, false
	cases := []struct {
		name            string
		env             string
		enabled         Config
		disabled        Config
		offByDefault    bool
		opens, defaults []string
	}{
		{"keenable", "KEENABLE_API_KEY", Config{Keenable: KeenableConfig{Enabled: &on}}, Config{}, true, []string{"keenable"}, []string{"keenable"}},
		{"exa", "EXA_API_KEY", Config{Exa: ExaConfig{Enabled: &on}}, Config{}, true, []string{"exa"}, []string{"exa"}},
		{"youcom", "YDC_API_KEY", Config{YouCom: YouComConfig{Enabled: &on}}, Config{}, true, []string{"youcom"}, []string{"youcom"}},
		{"parallel", "PARALLEL_API_KEY", Config{Parallel: ParallelConfig{Enabled: &on}}, Config{}, true, []string{"parallel"}, []string{"parallel"}},
		{"tavily", "TAVILY_API_KEY", Config{Tavily: TavilyConfig{Enabled: &on}}, Config{}, true, []string{"tavily", "tavilynews"}, []string{"tavily"}},
		{"brave", "BRAVE_SEARCH_API_KEY", Config{}, Config{Brave: BraveConfig{Enabled: &off}}, false, []string{"bravenews"}, nil},
		{"perplexity", "PERPLEXITY_API_KEY", Config{}, Config{Perplexity: PerplexityConfig{Enabled: &off}}, false, []string{"perplexity"}, nil},
	}
	clearSearchKeys(t)
	base := New(Config{})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := New(tc.enabled); !slices.Equal(got.Sources(), base.Sources()) {
				t.Errorf("without a key: sources = %v", got.Sources())
			}
			t.Setenv(tc.env, keyedTestKey)
			got := New(tc.enabled)
			if added := without(got.Sources(), base.Sources()); !slices.Equal(added, tc.opens) {
				t.Errorf("key opens %v, want %v", added, tc.opens)
			}
			if added := without(got.DefaultSources(), base.DefaultSources()); !slices.Equal(added, tc.defaults) {
				t.Errorf("key adds %v to the default search, want %v", added, tc.defaults)
			}
			if off := New(tc.disabled); len(without(off.Sources(), base.Sources())) != 0 {
				t.Errorf("not enabled: sources = %v", off.Sources())
			}
			if !slices.Contains(got.secrets, keyedTestKey) {
				t.Error("the key is not in the list of secrets to redact")
			}
		})
	}
}

func without(all, drop []string) []string {
	var rest []string
	for _, name := range all {
		if !slices.Contains(drop, name) {
			rest = append(rest, name)
		}
	}
	return rest
}

// TestExpensiveSearchModesAreOptIn pins the cheap defaults and the ways to
// choose something else.
func TestExpensiveSearchModesAreOptIn(t *testing.T) {
	clearSearchKeys(t)
	if src := (ExaConfig{}).source(); src.searchType != "lite" || src.maxResults != 10 {
		t.Errorf("exa defaults = %#v", src)
	}
	if src := (ParallelConfig{}).source(); src.mode != "fast" || src.maxResults != 10 {
		t.Errorf("parallel defaults = %#v", src)
	}
	t.Setenv("EXA_SEARCH_TYPE", "auto")
	t.Setenv("PARALLEL_SEARCH_MODE", "basic")
	t.Setenv("PERPLEXITY_SEARCH_TYPE", "web")
	if src := (ExaConfig{MaxResults: 500}).source(); src.searchType != "auto" || src.maxResults != 100 {
		t.Errorf("exa from env = %#v", src)
	}
	if src := (ExaConfig{Type: "deep"}).source(); src.searchType != "deep" {
		t.Errorf("exa explicit = %#v", src)
	}
	if src := (ParallelConfig{MaxResults: 25}).source(); src.mode != "basic" || src.maxResults != 25 {
		t.Errorf("parallel from env = %#v", src)
	}
	sources := sourcesFromConfig(Config{Perplexity: PerplexityConfig{APIKey: keyedTestKey}})
	i := slices.Index(sourceNames(sources), "perplexity")
	if i < 0 || sources[i].(perplexitySource).searchType != "web" {
		t.Errorf("perplexity source = %v", sourceNames(sources))
	}
}

func TestSearchToolNamesNewOptInSources(t *testing.T) {
	clearSearchKeys(t)
	on := true
	s := New(Config{
		Brave:      BraveConfig{APIKey: keyedTestKey},
		Tavily:     TavilyConfig{Enabled: &on, APIKey: keyedTestKey},
		Perplexity: PerplexityConfig{APIKey: keyedTestKey},
	})
	description := s.Tools()[0].Description
	_, optional, found := strings.Cut(description, "also run only when named in sources: ")
	if !found {
		t.Fatalf("description = %s", description)
	}
	for _, name := range []string{"bravenews", "tavilynews", "perplexity"} {
		if !strings.Contains(optional, name+" (") {
			t.Errorf("%s has no hint in: %s", name, optional)
		}
	}
}

// ------------------------------------------------------------- Brave media

func TestBraveMediaContract(t *testing.T) {
	clearSearchKeys(t)
	requests := map[string]string{}
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Subscription-Token") != keyedTestKey {
			t.Errorf("token = %q", r.Header.Get("X-Subscription-Token"))
		}
		requests[r.URL.Path] = r.URL.RawQuery
		if strings.Contains(r.URL.Path, "images") {
			return jsonResponse(http.StatusOK, readFixtureString(t, "brave-images.json"), nil), nil
		}
		return jsonResponse(http.StatusOK, readFixtureString(t, "brave-videos.json"), nil), nil
	})}
	s := New(Config{HTTPClient: client, Brave: BraveConfig{APIKey: keyedTestKey}})
	resp, err := s.SearchMedia(context.Background(), "alps", MediaOptions{Limit: 2, Sources: []string{"brave"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 4 {
		t.Fatalf("results = %#v", resp.Results)
	}
	image, untitled, video := resp.Results[0], resp.Results[1], resp.Results[2]
	if image.Kind != MediaImage || image.PageURL != "https://www.example.com/gallery/alpine-peaks" ||
		image.MediaURL != "https://www.example.com/images/alpine-peaks.jpg" || image.Width != 1920 || image.Height != 1280 ||
		image.ThumbnailURL != "https://imgs.example.com/thumb/alpine.jpg" || image.LicenseKind != LicenseUnknown {
		t.Errorf("image = %#v", image)
	}
	if untitled.Title != "www.example.org/untitled" || untitled.MediaURL != "" {
		t.Errorf("untitled = %#v", untitled)
	}
	if video.Kind != MediaVideo || video.DurationSeconds != 754 || video.Creator != "Example Channel" {
		t.Errorf("video = %#v", video)
	}
	want := map[string]string{"/res/v1/images/search": "count=2&q=alps", "/res/v1/videos/search": "count=2&offset=0&q=alps"}
	if !reflect.DeepEqual(requests, want) {
		t.Errorf("requests = %v", requests)
	}
}

// TestBraveMediaPaging covers images, which have no offset, and the pages
// Brave does not serve: those must not send a billed request.
func TestBraveMediaPaging(t *testing.T) {
	var queries []string
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		queries = append(queries, r.URL.Path+"?"+r.URL.RawQuery)
		return jsonResponse(http.StatusOK, readFixtureString(t, "brave-images.json"), nil), nil
	})}
	f := newFetcher(client, defaultUserAgent, defaultMaxResponseBytes)
	src := braveMediaSource{apiKey: keyedTestKey}

	images, err := src.searchMedia(context.Background(), f, "alps", []MediaKind{MediaImage}, 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].title != "Third image" || images[0].mediaURL != "" || images[0].rank != 1 {
		t.Errorf("page 2 = %#v", images)
	}
	if len(queries) != 1 || queries[0] != "/res/v1/images/search?count=4&q=alps" {
		t.Errorf("queries = %v", queries)
	}
	past, err := src.searchMedia(context.Background(), f, "alps", src.kinds(), 20, 11)
	if err != nil || len(past) != 0 || len(queries) != 1 {
		t.Errorf("page 11: results = %#v, err = %v, queries = %v", past, err, queries)
	}
}

func TestBraveMediaRunsOnlyWhenNamed(t *testing.T) {
	clearSearchKeys(t)
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.search.brave.com" {
			t.Errorf("default media search called %s", r.URL)
		}
		return jsonResponse(http.StatusOK, `{}`, nil), nil
	})}
	s := New(Config{HTTPClient: client, Brave: BraveConfig{APIKey: keyedTestKey}})
	if _, err := s.SearchMedia(context.Background(), "alps", MediaOptions{}); err != nil {
		t.Fatal(err)
	}
}

// ------------------------------------------------------------ Fusion votes

// TestFuseCountsEachIndexOnce checks that sources serving the same index get
// one vote between them, so two independent engines beat two Google ones.
func TestFuseCountsEachIndexOnce(t *testing.T) {
	const google, shared = "https://google-only.example/", "https://two-indexes.example/"
	sources := []source{braveSource{apiKey: "k"}, serperSource{}, startpageSource{}, exaSource{}, braveNewsSource{}}
	outcomes := []sourceOutcome{
		{name: "serper", results: []sourceResult{{title: "a", url: google, rank: 1}}},
		{name: "startpage", results: []sourceResult{{title: "a", url: google, rank: 2}}},
		{name: "brave", results: []sourceResult{{title: "b", url: shared, rank: 3}}},
		{name: "exa", results: []sourceResult{{title: "b", url: shared, rank: 3}}},
	}
	results := fuseResults("", nil, outcomes, sources, 10)
	if len(results) != 2 || results[0].URL != shared {
		t.Fatalf("results = %#v", results)
	}
	// Both names are still reported: they did find the page.
	if !slices.Equal(results[1].Sources, []string{"serper", "startpage"}) {
		t.Fatalf("sources = %v", results[1].Sources)
	}
	// The best rank of the family counts, in whichever order replies arrive.
	slices.Reverse(outcomes)
	reversed := fuseResults("", nil, outcomes, sources, 10)
	want := (1.0 / (rrfK + 1)) / (2.0 / (rrfK + 3))
	for _, r := range [][]Result{results, reversed} {
		if diff := r[1].Score - want; diff > 1e-9 || diff < -1e-9 {
			t.Fatalf("score = %v, want %v", r[1].Score, want)
		}
	}
}

// TestFuseIgnoresRepeatsWithinOneSource: a page listed twice by one source
// (here with and without a tracking parameter) used to score twice.
func TestFuseIgnoresRepeatsWithinOneSource(t *testing.T) {
	outcomes := []sourceOutcome{{name: "brave", results: []sourceResult{
		{title: "first", url: "https://example.com/first", rank: 1},
		{title: "twice", url: "https://example.com/twice", rank: 2},
		{title: "twice", url: "https://example.com/twice?utm_source=x", rank: 3},
	}}}
	results := fuseResults("", nil, outcomes, defaultSources(), 10)
	if len(results) != 2 || results[0].Title != "first" {
		t.Fatalf("results = %#v", results)
	}
	media := fuseMediaResults([]mediaSourceOutcome{{name: "brave", results: []mediaSourceResult{
		{kind: MediaImage, title: "first", pageURL: "https://example.com/first", rank: 1},
		{kind: MediaImage, title: "gallery", pageURL: "https://example.com/gallery", rank: 2},
		{kind: MediaImage, title: "gallery", pageURL: "https://example.com/gallery", rank: 3},
	}}}, []MediaKind{MediaImage}, 10)
	if len(media) != 2 || media[0].Title != "first" {
		t.Fatalf("media = %#v", media)
	}
}
