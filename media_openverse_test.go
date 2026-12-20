package searchwire

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Fixture source URLs (captured live 2026-12-16):
//   testdata/openverse-images-sunset.json: https://api.openverse.org/v1/images/?q=sunset&page_size=20
//   testdata/openverse-audio-sunset.json:  https://api.openverse.org/v1/audio/?q=sunset&page_size=20

func TestParseOpenverseImagesFixture(t *testing.T) {
	body := readFixture(t, "openverse-images-sunset.json")
	results, err := parseOpenverseResults(MediaImage, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}

	first := results[0]
	if first.kind != MediaImage {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.title != "Orange sunset" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://www.flickr.com/photos/29468339@N02/2775233719" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.mediaURL != "https://live.staticflickr.com/3080/2775233719_3bb58f6c05.jpg" {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if first.thumbnailURL != "https://api.openverse.org/v1/images/bcefaf9d-d07b-4fc0-b652-98344a3a2a4c/thumb/" {
		t.Fatalf("thumbnailURL = %q", first.thumbnailURL)
	}
	if first.creator != "@Doug88888" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.licenseRaw != "by-nc-sa 2.0" {
		t.Fatalf("licenseRaw = %q", first.licenseRaw)
	}
	if got := normalizeMediaLicense(first.licenseRaw); got != LicenseCCBYNCSA {
		t.Fatalf("licenseKind = %q", got)
	}
	if first.width != 500 || first.height != 375 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}

	second := results[1]
	if second.title != "Flickr Mosaic: A Thousand and One Sunsets" || second.creator != "krazydad / jbum" {
		t.Fatalf("second = %#v", second)
	}
	if second.licenseRaw != "by-nc-sa 2.0" || normalizeMediaLicense(second.licenseRaw) != LicenseCCBYNCSA {
		t.Fatalf("second license = %q", second.licenseRaw)
	}
	if second.rank != 2 {
		t.Fatalf("second rank = %d", second.rank)
	}
}

func TestParseOpenverseAudioFixture(t *testing.T) {
	body := readFixture(t, "openverse-audio-sunset.json")
	results, err := parseOpenverseResults(MediaAudio, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	first := results[0]
	if first.kind != MediaAudio {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.durationSeconds != 320 {
		t.Fatalf("durationSeconds = %v, want 320 (duration 320000ms / 1000)", first.durationSeconds)
	}
	if first.licenseRaw != "by-nc-nd 3.0" || normalizeMediaLicense(first.licenseRaw) != LicenseCCBYNCND {
		t.Fatalf("license = %q", first.licenseRaw)
	}
	if results[1].durationSeconds != 365 {
		t.Fatalf("second durationSeconds = %v, want 365", results[1].durationSeconds)
	}
}

// TestParseOpenverseSkipsMissingLandingURL verifies an item without
// foreign_landing_url is dropped rather than given an invented page URL.
func TestParseOpenverseSkipsMissingLandingURL(t *testing.T) {
	body := []byte(`{"results":[
		{"title":"No URL","foreign_landing_url":"","url":"https://x.example/f.jpg","license":"cc0"},
		{"title":"Has URL","foreign_landing_url":"https://x.example/p","url":"https://x.example/f.jpg","license":"cc0"}
	]}`)
	results, err := parseOpenverseResults(MediaImage, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].title != "Has URL" {
		t.Fatalf("results = %#v", results)
	}
}

// TestOpenverseRequestParams verifies the adapter sends q and page_size
// (capped at 20) to the images endpoint, and that the images request does
// not carry excluded_source (the images endpoint rejects it with HTTP 400;
// freesound is audio-only).
func TestOpenverseRequestParams(t *testing.T) {
	var gotQuery url.Values
	var gotPath string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		gotQuery = req.URL.Query()
		gotPath = req.URL.Path
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"results":[]}`)),
		}, nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	_, err := openverseSource{}.searchMedia(context.Background(), f, "sunset", []MediaKind{MediaImage}, 50, 1)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/images/" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotQuery.Get("q") != "sunset" {
		t.Fatalf("q = %q", gotQuery.Get("q"))
	}
	if gotQuery.Get("page_size") != "20" {
		t.Fatalf("page_size = %q, want 20 (min(50,20))", gotQuery.Get("page_size"))
	}
	if gotQuery.Get("excluded_source") != "" {
		t.Fatalf("excluded_source = %q, want absent on images endpoint", gotQuery.Get("excluded_source"))
	}
}

func stubMediaSleep(t *testing.T, slept *time.Duration) {
	t.Helper()
	old := mediaSleep
	mediaSleep = func(_ context.Context, d time.Duration) error {
		*slept = d
		return nil
	}
	t.Cleanup(func() { mediaSleep = old })
}

func mediaHTTPClient(t *testing.T, respond func(call int) *http.Response) *http.Client {
	t.Helper()
	calls := 0
	return &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return respond(calls), nil
	})}
}

func jsonResponse(status int, body string, headers http.Header) *http.Response {
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     headers,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// TestMediaGetJSONRetriesOnceOn429 verifies a single 429 with Retry-After
// waits the given seconds (via the mediaSleep seam) and returns the retried
// body.
func TestMediaGetJSONRetriesOnceOn429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	client := mediaHTTPClient(t, func(call int) *http.Response {
		if call == 1 {
			return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"3"}})
		}
		return jsonResponse(http.StatusOK, `{"results":[]}`, nil)
	})
	f := newFetcher(client, "test-agent", 1<<20)
	body, err := mediaGetJSON(context.Background(), f, "openverse", "https://api.openverse.org/v1/images/?q=x")
	if err != nil {
		t.Fatal(err)
	}
	if slept != 3*time.Second {
		t.Fatalf("slept = %v, want 3s", slept)
	}
	if string(body) != `{"results":[]}` {
		t.Fatalf("body = %q", body)
	}
}

// TestMediaGetJSONDouble429 verifies a second 429 returns the named
// rate-limit error with the wait that was used.
func TestMediaGetJSONDouble429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	client := mediaHTTPClient(t, func(call int) *http.Response {
		return jsonResponse(http.StatusTooManyRequests, "slow down", nil)
	})
	f := newFetcher(client, "test-agent", 1<<20)
	_, err := mediaGetJSON(context.Background(), f, "openverse", "https://api.openverse.org/v1/images/?q=x")
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "openverse rate limited; retry after 2s" {
		t.Fatalf("err = %q", err.Error())
	}
	if slept != 2*time.Second {
		t.Fatalf("slept = %v, want 2s", slept)
	}
}

// TestMediaGetJSONRetryAfterCapped verifies Retry-After is capped at 10s.
func TestMediaGetJSONRetryAfterCapped(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	client := mediaHTTPClient(t, func(call int) *http.Response {
		if call == 1 {
			return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"60"}})
		}
		return jsonResponse(http.StatusOK, `{"results":[]}`, nil)
	})
	f := newFetcher(client, "test-agent", 1<<20)
	if _, err := mediaGetJSON(context.Background(), f, "openverse", "https://api.openverse.org/v1/images/?q=x"); err != nil {
		t.Fatal(err)
	}
	if slept != 10*time.Second {
		t.Fatalf("slept = %v, want 10s cap", slept)
	}
}

// TestSearchMediaOpenversePartialFailure runs SearchMedia over a failing
// fake source and the real openverse adapter backed by a fake HTTP client:
// the failure lands in Errors while openverse results still come back.
func TestSearchMediaOpenversePartialFailure(t *testing.T) {
	fixture := readFixture(t, "openverse-images-sunset.json")
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, string(fixture), nil), nil
	})}
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceFail("bad", []MediaKind{MediaImage}, "boom"),
		openverseSource{},
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "sunset", MediaOptions{Kinds: []MediaKind{MediaImage}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "bad" {
		t.Fatalf("errors = %#v", resp.Errors)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("results = %#v", resp.Results)
	}
	got := resp.Results[0]
	if got.Kind != MediaImage || got.PageURL != "https://www.flickr.com/photos/29468339@N02/2775233719" {
		t.Fatalf("result = %#v", got)
	}
	if len(got.Sources) != 1 || got.Sources[0] != "openverse" {
		t.Fatalf("sources = %#v", got.Sources)
	}
	if got.Attribution == "" || got.LicenseKind != LicenseCCBYNCSA {
		t.Fatalf("attribution/license = %q %q", got.Attribution, got.LicenseKind)
	}
}

// TestOpenverseRequestExcludedSource verifies excluded_source=freesound is
// sent on the audio request only: the images endpoint rejects the parameter
// with HTTP 400 because freesound is not an image source.
func TestOpenverseRequestExcludedSource(t *testing.T) {
	type request struct {
		path  string
		query url.Values
	}
	var requests []request
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, request{path: req.URL.Path, query: req.URL.Query()})
		return jsonResponse(http.StatusOK, `{"results":[]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := openverseSource{}
	if _, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage, MediaAudio}, 10, 1); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(requests))
	}
	for _, r := range requests {
		switch r.path {
		case "/v1/images/":
			if r.query.Get("excluded_source") != "" {
				t.Fatalf("images request excluded_source = %q, want absent", r.query.Get("excluded_source"))
			}
		case "/v1/audio/":
			if r.query.Get("excluded_source") != "freesound" {
				t.Fatalf("audio request excluded_source = %q, want freesound", r.query.Get("excluded_source"))
			}
		default:
			t.Fatalf("unexpected path %q", r.path)
		}
	}
}

// TestParseOpenverseDropsFreesound builds a copy of the audio fixture in
// memory with the first item's source set to "freesound" and verifies the
// client-side filter drops it while keeping the rest and their ranks.
func TestParseOpenverseDropsFreesound(t *testing.T) {
	var resp struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(readFixture(t, "openverse-audio-sunset.json"), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) == 0 {
		t.Fatal("fixture has no results")
	}
	resp.Results[0]["source"] = "freesound"
	body, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	results, err := parseOpenverseResults(MediaAudio, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].title != "Jazzy Sunset" || results[0].rank != 2 {
		t.Fatalf("result = %#v", results[0])
	}
}
