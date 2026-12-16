package searchwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// toolFixtureClient serves every built-in source from testdata.
func toolFixtureClient(t *testing.T) *http.Client {
	t.Helper()
	brave := readFixture(t, "brave-results.html")
	startpage := readFixture(t, "startpage-results.html")
	wikipedia := readFixture(t, "wikipedia-results.json")
	repos := readFixture(t, "github-repos.json")
	issues := readFixture(t, "github-issues.json")
	stackexchange := readFixture(t, "stackexchange-excerpts.json")
	hackernews := readFixture(t, "hackernews-search.json")

	return &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		host := r.URL.Host
		path := r.URL.Path
		switch {
		case strings.Contains(host, "search.brave.com"):
			return okBody("text/html; charset=utf-8", brave), nil
		case strings.Contains(host, "startpage.com"):
			return okBody("text/html; charset=utf-8", startpage), nil
		case strings.Contains(host, "wikipedia.org"):
			return okBody("application/json", wikipedia), nil
		case strings.Contains(host, "api.github.com") && strings.Contains(path, "/search/repositories"):
			return okBody("application/json", repos), nil
		case strings.Contains(host, "api.github.com") && strings.Contains(path, "/search/issues"):
			return okBody("application/json", issues), nil
		case strings.Contains(host, "api.stackexchange.com"):
			return okBody("application/json", stackexchange), nil
		case strings.Contains(host, "hn.algolia.com"):
			return okBody("application/json", hackernews), nil
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Status:     "404 Not Found",
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader("unknown host")),
			}, nil
		}
	})}
}

func okBody(contentType string, body []byte) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(string(body))),
	}
}

func findDef(t *testing.T, defs []ToolDef, name string) ToolDef {
	t.Helper()
	for _, def := range defs {
		if def.Name == name {
			return def
		}
	}
	t.Fatalf("tool %q not found", name)
	return ToolDef{}
}

func TestToolsAlwaysExposesSearchFetchAndMedia(t *testing.T) {
	clearAnswerProviderKeys(t)
	defs := New(Config{HTTPClient: toolFixtureClient(t)}).Tools()
	var names []string
	for _, def := range defs {
		names = append(names, def.Name)
	}
	if len(names) != 3 || names[0] != ToolSearch || names[1] != ToolFetch || names[2] != ToolSearchMedia {
		t.Fatalf("names = %#v", names)
	}
	for _, def := range defs {
		if def.Description == "" || def.Run == nil {
			t.Fatalf("incomplete def: %#v", def)
		}
		var schema map[string]any
		if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
			t.Fatalf("schema for %s: %v", def.Name, err)
		}
		if schema["type"] != "object" {
			t.Fatalf("schema type for %s = %v", def.Name, schema["type"])
		}
	}
}

func TestToolsGatesAnswerOnProvider(t *testing.T) {
	clearAnswerProviderKeys(t)
	if defs := New(Config{}).Tools(); len(defs) != 3 {
		t.Fatalf("names without provider = %#v", defs)
	}
	t.Setenv("BRAVE_SEARCH_API_KEY", "brave_test_key")
	defs := New(Config{HTTPClient: toolFixtureClient(t)}).Tools()
	findDef(t, defs, ToolAnswer)
}

func TestSearchToolRunDecodesArgsAndReturnsJSON(t *testing.T) {
	defs := New(Config{HTTPClient: toolFixtureClient(t)}).Tools()
	def := findDef(t, defs, ToolSearch)
	raw, err := def.Run(context.Background(), json.RawMessage(`{"query":"Go","limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Query   string   `json:"query"`
		Results []Result `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Query != "Go" || len(out.Results) == 0 || len(out.Results) > 2 {
		t.Fatalf("out = %#v", out)
	}
}

func TestSearchMediaToolListedWithContractDescription(t *testing.T) {
	clearAnswerProviderKeys(t)
	defs := New(Config{}).Tools()
	def := findDef(t, defs, ToolSearchMedia)
	want := "Search images, audio, and video across the media sources enabled on this server. " +
		"Every result has licenseKind, licenseRaw, and attribution: show the attribution with any use of the media, " +
		"and check the licence before reuse. YouTube results are references only, with a link to the video page and a thumbnail; " +
		"a YouTube result is openly licensed only when its licenseKind is cc-by. " +
		"This tool returns links and thumbnails; it does not download media. " +
		"Use the search tool for web pages."
	if def.Description != want {
		t.Fatalf("description = %q", def.Description)
	}
	var schema map[string]any
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	props, _ := schema["properties"].(map[string]any)
	for _, field := range []string{"query", "kinds", "limit", "sources"} {
		if _, ok := props[field]; !ok {
			t.Fatalf("schema missing %q: %v", field, props)
		}
	}
}

func TestSearchMediaToolRunMapsResults(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("fakeimg", []MediaKind{MediaImage}, []mediaSourceResult{
			{
				kind:            MediaImage,
				title:           "Sunset",
				pageURL:         "https://example.com/sunset",
				mediaURL:        "https://cdn.example.com/sunset.jpg",
				thumbnailURL:    "https://cdn.example.com/sunset-thumb.jpg",
				creator:         "Alice",
				licenseRaw:      "CC BY 4.0",
				licenseURL:      "https://creativecommons.org/licenses/by/4.0/",
				width:           800,
				height:          600,
				durationSeconds: 0,
				rank:            1,
			},
		}),
	}, Config{})
	def := findDef(t, s.Tools(), ToolSearchMedia)
	raw, err := def.Run(context.Background(), json.RawMessage(`{"query":"sunset","kinds":["image"],"sources":["fakeimg"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out toolSearchMediaOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Query != "sunset" || len(out.Results) != 1 {
		t.Fatalf("out = %#v", out)
	}
	r := out.Results[0]
	if r.Kind != "image" || r.Title != "Sunset" || r.PageURL != "https://example.com/sunset" {
		t.Fatalf("result = %#v", r)
	}
	if r.MediaURL != "https://cdn.example.com/sunset.jpg" || r.ThumbnailURL != "https://cdn.example.com/sunset-thumb.jpg" {
		t.Fatalf("urls = %#v", r)
	}
	if r.Creator != "Alice" || r.Attribution == "" {
		t.Fatalf("creator/attribution = %#v", r)
	}
	if r.LicenseKind != "cc-by" || r.LicenseRaw != "CC BY 4.0" || r.LicenseURL == "" {
		t.Fatalf("license fields = %#v", r)
	}
	if r.Width != 800 || r.Height != 600 || r.DurationSeconds != 0 {
		t.Fatalf("dims = %#v", r)
	}
	if len(r.Sources) != 1 || r.Sources[0] != "fakeimg" {
		t.Fatalf("sources = %#v", r.Sources)
	}
	if r.Score != 1 {
		t.Fatalf("score = %v", r.Score)
	}
}

func TestSearchMediaToolEmptyQueryMatchesSearchTool(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("fakeimg", []MediaKind{MediaImage}, nil),
	}, Config{})
	defs := s.Tools()
	for _, name := range []string{ToolSearch, ToolSearchMedia} {
		_, err := findDef(t, defs, name).Run(context.Background(), json.RawMessage(`{"query":"  "}`))
		if !errors.Is(err, ErrEmptyQuery) {
			t.Fatalf("%s empty query err = %v", name, err)
		}
	}
}

func TestSearchMediaToolUnknownKindWarnsAndRuns(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("fakeimg", []MediaKind{MediaImage, MediaAudio}, []mediaSourceResult{
			{kind: MediaImage, title: "Cat", pageURL: "https://example.com/cat", rank: 1},
		}),
	}, Config{})
	def := findDef(t, s.Tools(), ToolSearchMedia)
	raw, err := def.Run(context.Background(), json.RawMessage(`{"query":"cat","kinds":["poster","IMAGE"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out toolSearchMediaOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Results) != 1 || out.Results[0].Kind != "image" {
		t.Fatalf("results = %#v", out.Results)
	}
	found := false
	for _, w := range out.Warnings {
		if strings.Contains(w, `"poster"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %#v", out.Warnings)
	}
}

// TestSearchMediaToolSchemaListsRegisteredSources verifies the sources
// enum in the search_media schema names exactly the registered media
// sources: the three keyless ones without keys, all six once the keyed
// providers resolve.
func TestSearchMediaToolSchemaListsRegisteredSources(t *testing.T) {
	mediaSourceNames := func(t *testing.T, cfg Config) []string {
		t.Helper()
		def := findDef(t, New(cfg).Tools(), ToolSearchMedia)
		var schema map[string]any
		if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		props, _ := schema["properties"].(map[string]any)
		sources, _ := props["sources"].(map[string]any)
		desc, _ := sources["description"].(string)
		const marker = "Available: "
		i := strings.Index(desc, marker)
		if i < 0 {
			t.Fatalf("sources description missing %q: %q", marker, desc)
		}
		rest := desc[i+len(marker):]
		if j := strings.Index(rest, "."); j >= 0 {
			rest = rest[:j]
		}
		return strings.Split(rest, ", ")
	}

	t.Run("keyless only", func(t *testing.T) {
		t.Setenv("PIXABAY_API_KEY", "")
		t.Setenv("PEXELS_API_KEY", "")
		t.Setenv("YOUTUBE_API_KEY", "")
		got := mediaSourceNames(t, Config{})
		want := []string{"openverse", "commons", "internetarchive"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("sources = %v, want %v", got, want)
		}
	})

	t.Run("with keys", func(t *testing.T) {
		t.Setenv("PIXABAY_API_KEY", "")
		t.Setenv("PEXELS_API_KEY", "")
		t.Setenv("YOUTUBE_API_KEY", "")
		got := mediaSourceNames(t, Config{
			Pixabay: PixabayConfig{APIKey: "x"},
			Pexels:  PexelsConfig{APIKey: "y"},
			YouTube: YouTubeConfig{APIKey: "z"},
		})
		want := []string{"openverse", "commons", "internetarchive", "pixabay", "pexels", "youtube"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("sources = %v, want %v", got, want)
		}
	})
}

func TestFetchToolRunDecodesArgsAndReturnsJSON(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("page body")),
		}, nil
	})}
	defs := New(Config{HTTPClient: client}).Tools()
	raw, err := findDef(t, defs, ToolFetch).Run(context.Background(), json.RawMessage(`{"url":"https://example.com/x"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		URL  string `json:"url"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Text != "page body" {
		t.Fatalf("out = %#v", out)
	}
}

func TestToolRunRejectsMalformedArgs(t *testing.T) {
	defs := New(Config{HTTPClient: toolFixtureClient(t)}).Tools()
	for _, def := range defs {
		if _, err := def.Run(context.Background(), json.RawMessage(`{nope`)); err == nil {
			t.Fatalf("%s accepted malformed args", def.Name)
		}
	}
}

func TestAnswerToolRunDecodesArgsAndReturnsJSON(t *testing.T) {
	clearAnswerProviderKeys(t)
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return answerJSONResponse(`{"choices":[{"message":{"content":"grounded"}}]}`), nil
	})}
	defs := New(Config{HTTPClient: client, Brave: BraveConfig{APIKey: "k"}}).Tools()
	raw, err := findDef(t, defs, ToolAnswer).Run(context.Background(), json.RawMessage(`{"question":"q"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Question     string `json:"question"`
		Answer       string `json:"answer"`
		Provider     string `json:"provider"`
		SearchStatus string `json:"searchStatus"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Answer != "grounded" || out.Provider != "brave" || out.SearchStatus != "unknown" {
		t.Fatalf("out = %#v", out)
	}
}

func TestFetchToolBoundsPageLinksAndLLMsTxt(t *testing.T) {
	var page strings.Builder
	page.WriteString("<html><body><p>hi</p>")
	for i := range toolFetchMaxLinks + 10 {
		fmt.Fprintf(&page, `<a href="https://example.com/p%d">link %d</a>`, i, i)
	}
	page.WriteString("</body></html>")
	var llms strings.Builder
	llms.WriteString("# Docs\n\n## Big\n")
	for i := range toolFetchMaxLLMsTxtLinks + 25 {
		fmt.Fprintf(&llms, "- [d%d](https://example.com/d%d)\n", i, i)
	}
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/llms.txt") {
			return okBody("text/plain", []byte(llms.String())), nil
		}
		return okBody("text/html", []byte(page.String())), nil
	})}
	defs := New(Config{HTTPClient: client}).Tools()
	raw, err := findDef(t, defs, ToolFetch).Run(context.Background(), json.RawMessage(`{"url":"https://example.com/"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Links        []json.RawMessage `json:"links"`
		LinksOmitted int               `json:"linksOmitted"`
		LLMsTxt      struct {
			Sections []struct {
				Links []json.RawMessage `json:"links"`
			} `json:"sections"`
			LinksOmitted int `json:"linksOmitted"`
		} `json:"llmsTxt"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Links) != toolFetchMaxLinks || out.LinksOmitted != 10 {
		t.Fatalf("links = %d omitted = %d", len(out.Links), out.LinksOmitted)
	}
	total := 0
	for _, sec := range out.LLMsTxt.Sections {
		total += len(sec.Links)
	}
	if total != toolFetchMaxLLMsTxtLinks || out.LLMsTxt.LinksOmitted != 25 {
		t.Fatalf("llmsTxt links = %d omitted = %d", total, out.LLMsTxt.LinksOmitted)
	}
}

func TestFetchToolErrorBodyIsBounded(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Status:     "404 Not Found",
			Header:     http.Header{"Content-Type": []string{"text/html"}},
			Body:       io.NopCloser(strings.NewReader(strings.Repeat("<p>not found</p>", 8000))),
		}, nil
	})}
	defs := New(Config{HTTPClient: client}).Tools()
	_, err := findDef(t, defs, ToolFetch).Run(context.Background(), json.RawMessage(`{"url":"https://example.com/"}`))
	if err == nil {
		t.Fatal("expected error")
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("err type = %T", err)
	}
	if len(err.Error()) > toolErrorMaxLen*2 {
		t.Fatalf("error text = %d chars — upstream body must be bounded", len(err.Error()))
	}
	if !strings.HasSuffix(httpErr.Body, "…") {
		t.Fatalf("body = %q…", httpErr.Body[:80])
	}
}

func TestToolErrorsRedactConfiguredSecrets(t *testing.T) {
	const secret = "tok_secret_do_not_leak"
	t.Setenv("GITHUB_TOKEN", secret)
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Status:     "401 Unauthorized",
			Header:     http.Header{"Content-Type": []string{"text/plain"}},
			Body:       io.NopCloser(strings.NewReader("unauthorized: " + secret)),
		}, nil
	})}
	defs := New(Config{HTTPClient: client}).Tools()
	_, err := findDef(t, defs, ToolSearch).Run(context.Background(), json.RawMessage(`{"query":"x"}`))
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("err = %v", err)
	}
}

// TestFetchToolScopesRootLLMsTxtCatalog verifies that a site-root llms.txt
// catalog covering none of the fetched path is reduced to its header:
// url/title/summary stay (the catalog exists and is worth knowing about)
// but its link sections are omitted instead of flooding the document with
// domain-wide navigation unrelated to the page.
func TestFetchToolScopesRootLLMsTxtCatalog(t *testing.T) {
	catalog := `# BigCo

> Whole-site docs index.

## Docs

- [Feature](https://example.com/features/x): f
- [Blog](https://blog.example.com/post)

## More

- [API](https://example.com/api/ref)
`
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		var resp *http.Response
		switch r.URL.Path {
		case "/llms.txt":
			resp = okBody("text/plain", []byte(catalog))
		case "/jahrulnr/llms.txt", "/features/llms.txt":
			resp = &http.Response{
				StatusCode: 404, Status: "404 Not Found",
				Header: http.Header{"Content-Type": []string{"text/plain"}},
				Body:   io.NopCloser(strings.NewReader("missing")),
			}
		default:
			resp = okBody("text/html", []byte(`<html><body><p>page</p></body></html>`))
		}
		resp.Request = r
		return resp, nil
	})}
	defs := New(Config{HTTPClient: client}).Tools()
	fetch := findDef(t, defs, ToolFetch)

	// A repo page under /jahrulnr: the catalog links to /features, /api and
	// a different host — nothing under the page's directory, so sections
	// are dropped.
	raw, err := fetch.Run(context.Background(), json.RawMessage(`{"url":"https://example.com/jahrulnr/NusaShell"}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		LLMsTxt *struct {
			URL          string            `json:"url"`
			Title        string            `json:"title"`
			Sections     []json.RawMessage `json:"sections"`
			LinksOmitted int               `json:"linksOmitted"`
		} `json:"llmsTxt"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.LLMsTxt == nil || out.LLMsTxt.URL == "" || out.LLMsTxt.Title != "BigCo" {
		t.Fatalf("llmsTxt = %#v", out.LLMsTxt)
	}
	if len(out.LLMsTxt.Sections) != 0 || out.LLMsTxt.LinksOmitted != 3 {
		t.Fatalf("sections = %d omitted = %d", len(out.LLMsTxt.Sections), out.LLMsTxt.LinksOmitted)
	}

	// A page under /features is covered by the catalog (a link points into
	// the same directory) — sections pass through in full.
	raw, err = fetch.Run(context.Background(), json.RawMessage(`{"url":"https://example.com/features/x"}`))
	if err != nil {
		t.Fatal(err)
	}
	var covered struct {
		LLMsTxt *struct {
			Sections []struct {
				Name  string            `json:"name"`
				Links []json.RawMessage `json:"links"`
			} `json:"sections"`
		} `json:"llmsTxt"`
	}
	if err := json.Unmarshal(raw, &covered); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if covered.LLMsTxt == nil || len(covered.LLMsTxt.Sections) != 2 {
		t.Fatalf("covered llmsTxt = %#v", covered.LLMsTxt)
	}
}
