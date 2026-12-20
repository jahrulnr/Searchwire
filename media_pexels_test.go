package searchwire

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Fixture source: the response shapes documented at
// https://www.pexels.com/api/documentation/ (accessed 2026-12-16, via the
// page's rendered text). These fixtures are built from the documentation's
// sample responses, not live captures; no PEXELS_API_KEY is available in
// this environment. The photos fixture keeps the documented Photo objects
// for ids 3573351 (search example) and 2014422 (photo overview example).
// The videos fixture keeps the documented Video objects for ids 1448735
// (video search example) and 2499611 (video overview example); the first
// video's video_files include the documented hls entry whose width and
// height are null.

func TestParsePexelsPhotosFixture(t *testing.T) {
	results, err := parsePexelsResults(MediaImage, readFixture(t, "pexels-photos-sunset.json"))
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
	if first.title != "Brown Rocks During Golden Hour" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://www.pexels.com/photo/trees-during-day-3573351/" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.thumbnailURL != "https://images.pexels.com/photos/3573351/pexels-photo-3573351.png?auto=compress&cs=tinysrgb&h=350" {
		t.Fatalf("thumbnailURL = %q", first.thumbnailURL)
	}
	if first.mediaURL != "https://images.pexels.com/photos/3573351/pexels-photo-3573351.png" {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if first.width != 3066 || first.height != 3968 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.creator != "Lukas Rodriguez" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.licenseRaw != "Pexels License" || first.licenseURL != "https://www.pexels.com/license/" {
		t.Fatalf("license = %q %q", first.licenseRaw, first.licenseURL)
	}
	if got := normalizeMediaLicense(first.licenseRaw); got != LicenseOther {
		t.Fatalf("licenseKind = %q", got)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}

	second := results[1]
	if second.creator != "Joey Farina" || second.width != 3024 || second.rank != 2 {
		t.Fatalf("second = %#v", second)
	}
}

func TestParsePexelsVideosFixture(t *testing.T) {
	results, err := parsePexelsResults(MediaVideo, readFixture(t, "pexels-videos-sunset.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	first := results[0]
	if first.kind != MediaVideo {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.title != "Pexels video 1448735" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://www.pexels.com/video/video-of-forest-1448735/" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	// The largest-width video_files entry (4096) wins; the hls entry has
	// null width and loses.
	want := "https://player.vimeo.com/external/291648067.hd.mp4?s=94998971682c6a3267e4cbd19d16a7b6c720f345&profile_id=172&oauth2_token_id=57447761"
	if first.mediaURL != want {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if first.width != 4096 || first.height != 2160 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.durationSeconds != 32 {
		t.Fatalf("durationSeconds = %v, want 32", first.durationSeconds)
	}
	if first.creator != "Ruvim Miksanskiy" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.thumbnailURL == "" {
		t.Fatal("thumbnailURL empty, want video image")
	}

	second := results[1]
	if second.title != "Pexels video 2499611" || second.creator != "Joey Farina" {
		t.Fatalf("second = %#v", second)
	}
	if second.width != 1080 || second.height != 1920 {
		t.Fatalf("second dims = %dx%d", second.width, second.height)
	}
}

// TestPexelsVideoFileTie verifies the first video_files entry wins when two
// entries share the largest width.
func TestPexelsVideoFileTie(t *testing.T) {
	body := []byte(`{"videos":[{"id":7,"url":"https://www.pexels.com/video/7/","duration":5,
		"video_files":[
			{"width":640,"height":360,"link":"https://example.com/a.mp4"},
			{"width":1280,"height":720,"link":"https://example.com/b.mp4"},
			{"width":1280,"height":720,"link":"https://example.com/c.mp4"}
		]}]}`)
	results, err := parsePexelsResults(MediaVideo, body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].mediaURL != "https://example.com/b.mp4" {
		t.Fatalf("mediaURL = %q, want first of the tied entries", results[0].mediaURL)
	}
	if results[0].width != 1280 || results[0].height != 720 {
		t.Fatalf("dims = %dx%d", results[0].width, results[0].height)
	}
}

// TestPexelsRequestParams verifies the Authorization header carries the raw
// key (no Bearer prefix) and per_page is min(limit, 80).
func TestPexelsRequestParams(t *testing.T) {
	for _, tc := range []struct {
		limit    int
		wantPage string
		wantPath string
	}{
		{10, "10", "/v1/search"},
		{500, "80", "/v1/search"},
	} {
		var got url.Values
		var gotPath, gotAuth string
		client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			gotPath = req.URL.Path
			gotAuth = req.Header.Get("Authorization")
			got = req.URL.Query()
			return jsonResponse(http.StatusOK, `{"photos":[]}`, nil), nil
		})}
		f := newFetcher(client, "test-agent", 1<<20)
		src := pexelsSource{apiKey: "pexels-secret"}
		if _, err := src.searchMedia(context.Background(), f, "sunset", []MediaKind{MediaImage}, tc.limit, 1); err != nil {
			t.Fatal(err)
		}
		if gotPath != tc.wantPath {
			t.Fatalf("limit %d: path = %q", tc.limit, gotPath)
		}
		if gotAuth != "pexels-secret" {
			t.Fatalf("limit %d: Authorization = %q, want raw key", tc.limit, gotAuth)
		}
		if strings.HasPrefix(gotAuth, "Bearer") {
			t.Fatalf("limit %d: Authorization has Bearer prefix: %q", tc.limit, gotAuth)
		}
		if got.Get("query") != "sunset" {
			t.Fatalf("limit %d: query = %q", tc.limit, got.Get("query"))
		}
		if got.Get("per_page") != tc.wantPage {
			t.Fatalf("limit %d: per_page = %q, want %s", tc.limit, got.Get("per_page"), tc.wantPage)
		}
	}
}

// TestPexelsVideosEndpoint verifies the video kind hits the videos search
// endpoint with the same auth header.
func TestPexelsVideosEndpoint(t *testing.T) {
	var gotPath, gotAuth string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		gotPath = req.URL.Path
		gotAuth = req.Header.Get("Authorization")
		return jsonResponse(http.StatusOK, `{"videos":[]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := pexelsSource{apiKey: "k"}
	if _, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v1/videos/search" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "k" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

// TestPexelsErrorRedaction verifies a transport error containing the API
// key comes back redacted.
func TestPexelsErrorRedaction(t *testing.T) {
	const key = "pexels-secret-456"
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused for key " + key)
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := pexelsSource{apiKey: key}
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

// TestPexelsErrorEnvelope verifies a top-level error object becomes a
// pexels:-prefixed error.
func TestPexelsErrorEnvelope(t *testing.T) {
	_, err := parsePexelsResults(MediaImage, []byte(`{"error":"bad key"}`))
	if err == nil || err.Error() != "pexels: bad key" {
		t.Fatalf("err = %v", err)
	}
}
