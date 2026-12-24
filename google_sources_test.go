package searchwire

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func searchFixture(t *testing.T, src source, fixture, query string, limit int) ([]sourceResult, *http.Request) {
	t.Helper()
	var got *http.Request
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req
		return jsonResponse(http.StatusOK, readFixtureString(t, fixture), nil), nil
	})}
	results, err := src.search(context.Background(), newFetcher(client, defaultUserAgent, defaultMaxResponseBytes), query, limit)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range results {
		if r.rank != i+1 {
			t.Errorf("result %d has rank %d", i, r.rank)
		}
	}
	return results, got
}

func assertQuery(t *testing.T, got url.Values, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("query = %v, want %v", got, want)
	}
	for name, value := range want {
		if got.Get(name) != value {
			t.Errorf("%s = %q, want %q", name, got.Get(name), value)
		}
	}
}

func TestDeveloperKnowledgeSearch(t *testing.T) {
	results, req := searchFixture(t, developerKnowledgeSource{apiKey: "k"}, "developerknowledge-search.json", "create bucket", 5)
	if req.Method != http.MethodGet || req.URL.Host != "developerknowledge.googleapis.com" || req.URL.Path != "/v1/documents:searchDocumentChunks" {
		t.Fatalf("request = %s %s", req.Method, req.URL)
	}
	assertQuery(t, req.URL.Query(), map[string]string{"query": "create bucket", "pageSize": "15"})
	if len(results) != 2 {
		t.Fatalf("chunks of one page were not merged: %#v", results)
	}
	want := sourceResult{
		title:   "Create buckets",
		url:     "https://docs.cloud.google.com/storage/docs/creating-buckets",
		snippet: "# Create a bucket Run `gcloud storage buckets create gs://<BUCKET>`.",
		rank:    1,
	}
	if results[0] != want {
		t.Fatalf("first = %#v", results[0])
	}
}

func TestDeveloperKnowledgeBounds(t *testing.T) {
	_, req := searchFixture(t, developerKnowledgeSource{apiKey: "k"}, "developerknowledge-search.json", strings.Repeat("é", 501), 50)
	if got := len([]rune(req.URL.Query().Get("query"))); got != 500 {
		t.Errorf("query length = %d, want 500", got)
	}
	if got := req.URL.Query().Get("pageSize"); got != "100" {
		t.Errorf("pageSize = %s, want 100", got)
	}
}

func TestGoogleBooksSearch(t *testing.T) {
	results, req := searchFixture(t, googleBooksSource{apiKey: "k"}, "googlebooks-volumes.json", "flowers", 50)
	if req.URL.Host != "www.googleapis.com" || req.URL.Path != "/books/v1/volumes" {
		t.Fatalf("url = %s", req.URL)
	}
	assertQuery(t, req.URL.Query(), map[string]string{"q": "flowers", "maxResults": "40"})
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	want := sourceResult{
		title:   "Flowers: A Field Guide",
		url:     "https://books.google.com/books/about/Flowers.html?id=a1",
		snippet: "[A Author, B Author · Example Press · 2004-05-01] All about flowers & bees.",
		rank:    1,
	}
	if results[0] != want {
		t.Fatalf("first = %#v", results[0])
	}
	if results[1].url != "https://books.google.com/books?id=a2" || results[1].snippet != "On bees." {
		t.Fatalf("second = %#v", results[1])
	}
}

func TestFactCheckSearch(t *testing.T) {
	results, req := searchFixture(t, factCheckSource{apiKey: "k"}, "factcheck-claims.json", "crime", 5)
	if req.URL.Host != "factchecktools.googleapis.com" || req.URL.Path != "/v1alpha1/claims:search" {
		t.Fatalf("url = %s", req.URL)
	}
	assertQuery(t, req.URL.Query(), map[string]string{"query": "crime", "pageSize": "5"})
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	want := sourceResult{
		title:   "No, crime has not doubled",
		url:     "https://awesomefactchecks.com/crime",
		snippet: "[Awesome Fact Checks · rating: Mostly false · 2026-01-05] Claim by John Doe: Crime has doubled in the last 2 years.",
		rank:    1,
	}
	if results[0] != want {
		t.Fatalf("first = %#v", results[0])
	}
	if results[1].title != "Crime has doubled in the last 2 years." || !strings.HasPrefix(results[1].snippet, "[other.example · rating: False]") {
		t.Fatalf("second = %#v", results[1])
	}
	if one, _ := searchFixture(t, factCheckSource{apiKey: "k"}, "factcheck-claims.json", "crime", 1); len(one) != 1 {
		t.Fatalf("limit ignored: %#v", one)
	}
}

func TestGoogleSourcesReportErrorsWithoutKey(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusForbidden, `{"error":{"message":"bad key `+googleTestKey+`"}}`, nil), nil
	})}
	f := newFetcher(client, defaultUserAgent, defaultMaxResponseBytes)
	for _, src := range []source{developerKnowledgeSource{googleTestKey}, googleBooksSource{googleTestKey}, factCheckSource{googleTestKey}} {
		_, err := src.search(context.Background(), f, "q", 5)
		if err == nil || strings.Contains(err.Error(), googleTestKey) {
			t.Errorf("%s: err = %v", src.name(), err)
		}
	}
}

func TestVerticalParsersRejectMalformedJSON(t *testing.T) {
	bad := []byte(`{`)
	parsers := map[string]func() error{
		"developerknowledge": func() error { _, err := parseDeveloperKnowledgeResults(bad, 1); return err },
		"googlebooks":        func() error { _, err := parseGoogleBooksResults(bad, 1); return err },
		"factcheck":          func() error { _, err := parseFactCheckResults(bad, 1); return err },
		"serper news":        func() error { _, err := parseSerperNews(bad, 1); return err },
		"serper scholar":     func() error { _, err := parseSerperScholar(bad, 1); return err },
		"serper images":      func() error { _, err := parseSerperImages(bad, 1); return err },
		"serper videos":      func() error { _, err := parseSerperVideos(bad, 1); return err },
		"serper shopping":    func() error { _, err := parseSerperShopping(bad, 1); return err },
		"serper places":      func() error { _, err := parseSerperPlaces(bad, 1); return err },
	}
	for name, parse := range parsers {
		if parse() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}
