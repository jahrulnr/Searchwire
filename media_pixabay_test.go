package searchwire

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Fixture source: the response shapes documented at
// https://pixabay.com/api/docs/ (accessed 2026-12-16). These fixtures are
// built from the documentation's sample responses, not live captures; no
// PIXABAY_API_KEY is available in this environment. The image fixture keeps
// the documented hits for ids 195893 and 73424 (the second hit's remaining
// fields are elided in the docs, so only id is present); the video fixture
// keeps ids 125 and 473 likewise.

func TestParsePixabayImagesFixture(t *testing.T) {
	results, err := parsePixabayResults(MediaImage, readFixture(t, "pixabay-images-sunset.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	first := results[0]
	if first.kind != MediaImage {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.title != "blossom, bloom, flower" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://pixabay.com/en/blossom-bloom-flower-195893/" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.thumbnailURL != "https://cdn.pixabay.com/photo/2013/10/15/09/12/flower-195893_150.jpg" {
		t.Fatalf("thumbnailURL = %q", first.thumbnailURL)
	}
	if first.mediaURL != "https://pixabay.com/get/ed6a99fd0a76647_1280.jpg" {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if first.width != 4000 || first.height != 2250 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.creator != "Josch13" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.licenseRaw != "Pixabay Content License" {
		t.Fatalf("licenseRaw = %q", first.licenseRaw)
	}
	if first.licenseURL != "https://pixabay.com/service/license-summary/" {
		t.Fatalf("licenseURL = %q", first.licenseURL)
	}
	if got := normalizeMediaLicense(first.licenseRaw); got != LicenseOther {
		t.Fatalf("licenseKind = %q", got)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}
}

func TestParsePixabayVideosFixture(t *testing.T) {
	results, err := parsePixabayResults(MediaVideo, readFixture(t, "pixabay-videos-sunset.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	first := results[0]
	if first.kind != MediaVideo {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.title != "flowers, yellow, blossom" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://pixabay.com/videos/id-125/" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.thumbnailURL != "" {
		t.Fatalf("thumbnailURL = %q, want empty", first.thumbnailURL)
	}
	if first.mediaURL != "https://cdn.pixabay.com/video/2015/08/08/125-135736646_medium.mp4" {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if first.width != 1280 || first.height != 720 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.durationSeconds != 12 {
		t.Fatalf("durationSeconds = %v, want 12", first.durationSeconds)
	}
	if first.creator != "Coverr-Free-Footage" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}
}

// TestPixabayRequestParams verifies the key query parameter and the
// per_page clamp of limit into [3, 200].
func TestPixabayRequestParams(t *testing.T) {
	for _, tc := range []struct {
		limit    int
		wantPage string
	}{
		{1, "3"},
		{20, "20"},
		{500, "200"},
	} {
		var got url.Values
		var gotPath string
		client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			gotPath = req.URL.Path
			got = req.URL.Query()
			return jsonResponse(http.StatusOK, `{"hits":[]}`, nil), nil
		})}
		f := newFetcher(client, "test-agent", 1<<20)
		src := pixabaySource{apiKey: "test-key"}
		if _, err := src.searchMedia(context.Background(), f, "sunset", []MediaKind{MediaImage}, tc.limit, 1); err != nil {
			t.Fatal(err)
		}
		if gotPath != "/api/" {
			t.Fatalf("limit %d: path = %q", tc.limit, gotPath)
		}
		if got.Get("key") != "test-key" {
			t.Fatalf("limit %d: key = %q", tc.limit, got.Get("key"))
		}
		if got.Get("q") != "sunset" {
			t.Fatalf("limit %d: q = %q", tc.limit, got.Get("q"))
		}
		if got.Get("per_page") != tc.wantPage {
			t.Fatalf("limit %d: per_page = %q, want %s", tc.limit, got.Get("per_page"), tc.wantPage)
		}
	}
}

// TestPixabayTruncatesToLimit verifies results are cut to limit after
// parsing, which matters when limit < 3 forces per_page=3.
func TestPixabayTruncatesToLimit(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, `{"hits":[
			{"id":1,"pageURL":"https://pixabay.com/p/1/","tags":"a"},
			{"id":2,"pageURL":"https://pixabay.com/p/2/","tags":"b"},
			{"id":3,"pageURL":"https://pixabay.com/p/3/","tags":"c"}
		]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := pixabaySource{apiKey: "k"}
	results, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage}, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
}

// TestPixabayErrorRedaction verifies a transport error containing the API
// key comes back redacted.
func TestPixabayErrorRedaction(t *testing.T) {
	const key = "pixabay-secret-123"
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused for key " + key)
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := pixabaySource{apiKey: key}
	_, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage}, 10, 1)
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("error leaks key: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("error = %q, want redaction marker", err.Error())
	}
}

// TestPixabay429 verifies a 429 with Retry-After waits through mediaSleep
// and then succeeds.
func TestPixabay429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"1"}}), nil
		}
		return jsonResponse(http.StatusOK, `{"hits":[]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := pixabaySource{apiKey: "k"}
	if _, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage}, 10, 1); err != nil {
		t.Fatal(err)
	}
	if slept != time.Second {
		t.Fatalf("slept = %v, want 1s", slept)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

// TestPixabayErrorEnvelope verifies a top-level error object becomes a
// pixabay:-prefixed error.
func TestPixabayErrorEnvelope(t *testing.T) {
	_, err := parsePixabayResults(MediaImage, []byte(`{"error":"bad key"}`))
	if err == nil || err.Error() != "pixabay: bad key" {
		t.Fatalf("err = %v", err)
	}
}

// TestMediaSourcesRegistration verifies keyed media sources join only when
// their key resolves, in the contract order, and that Enabled=false vetoes
// registration even with a key.
func TestMediaSourcesRegistration(t *testing.T) {
	t.Setenv("PIXABAY_API_KEY", "")
	t.Setenv("PEXELS_API_KEY", "")
	t.Setenv("YOUTUBE_API_KEY", "")

	names := func(cfg Config) []string {
		var out []string
		for _, src := range mediaSourcesFromConfig(cfg) {
			out = append(out, src.name())
		}
		return out
	}
	assertNames := func(got, want []string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("sources = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("sources = %v, want %v", got, want)
			}
		}
	}

	assertNames(names(Config{}), []string{"openverse", "commons", "internetarchive"})

	assertNames(names(Config{
		Pixabay: PixabayConfig{APIKey: "x"},
		Pexels:  PexelsConfig{APIKey: "y"},
		YouTube: YouTubeConfig{APIKey: "z"},
	}), []string{"openverse", "commons", "internetarchive", "pixabay", "pexels", "youtube"})

	disabled := false
	assertNames(names(Config{
		Pixabay: PixabayConfig{APIKey: "x", Enabled: &disabled},
		Pexels:  PexelsConfig{APIKey: "y", Enabled: &disabled},
		YouTube: YouTubeConfig{APIKey: "z", Enabled: &disabled},
	}), []string{"openverse", "commons", "internetarchive"})
}

// TestSearchMediaPixabayPartialFailure runs SearchMedia with the openverse
// image fixture and a failing pixabay source: pixabay's failure lands in
// Errors while openverse results still come back.
func TestSearchMediaPixabayPartialFailure(t *testing.T) {
	openverseFixture := string(readFixture(t, "openverse-images-sunset.json"))
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "pixabay.com" {
			return jsonResponse(http.StatusInternalServerError, "boom", nil), nil
		}
		return jsonResponse(http.StatusOK, openverseFixture, nil), nil
	})}
	s := newSearcherWithMediaSources([]mediaSource{
		openverseSource{},
		pixabaySource{apiKey: "k"},
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "sunset", MediaOptions{Kinds: []MediaKind{MediaImage}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "pixabay" {
		t.Fatalf("errors = %#v", resp.Errors)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("results = %#v", resp.Results)
	}
	for _, r := range resp.Results {
		if len(r.Sources) != 1 || r.Sources[0] != "openverse" {
			t.Fatalf("result sources = %#v", r.Sources)
		}
	}
}
