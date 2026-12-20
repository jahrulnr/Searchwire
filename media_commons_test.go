package searchwire

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Fixture source URLs (captured live 2026-12-16), all against
// https://commons.wikimedia.org/w/api.php with action=query&format=json:
//   commons-search-sunset.json:      list=search&srsearch=sunset&srnamespace=6&srlimit=50
//   commons-imageinfo-sunset.json:   titles=File:Sunset 2007-1.jpg|File:Päijänne and päijätsalo.jpg
//                                    &prop=imageinfo&iiprop=url|size|mime|mediatype|duration|extmetadata&iiurlwidth=640
//   commons-search-birdsong.json:    list=search&srsearch=birdsong&srnamespace=6&srlimit=50
//                                    (query.search trimmed to indices 0,1,3 so the fixture keeps
//                                    an AUDIO file title — the first audio hit is index 3)
//   commons-imageinfo-birdsong.json: titles=File:Solsort.jpg|File:En-us-birdsong.oga
//                                    &prop=imageinfo&iiprop=url|size|mime|mediatype|duration|extmetadata&iiurlwidth=640

func TestParseCommonsImageInfoSunset(t *testing.T) {
	titles, err := parseCommonsSearchTitles(readFixture(t, "commons-search-sunset.json"))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := parseCommonsImageInfo(readFixture(t, "commons-imageinfo-sunset.json"))
	if err != nil {
		t.Fatal(err)
	}
	results := buildCommonsResults(titles, pages, []MediaKind{MediaImage}, 10)
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}

	first := results[0]
	if first.kind != MediaImage {
		t.Fatalf("kind = %q", first.kind)
	}
	if first.title != "Sunset 2007-1.jpg" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://commons.wikimedia.org/wiki/File:Sunset_2007-1.jpg" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if !strings.HasPrefix(first.mediaURL, "https://upload.wikimedia.org/") {
		t.Fatalf("mediaURL = %q", first.mediaURL)
	}
	if !strings.HasPrefix(first.thumbnailURL, "https://thumb.wikimedia.org/") {
		t.Fatalf("thumbnailURL = %q", first.thumbnailURL)
	}
	if first.width != 2789 || first.height != 1980 {
		t.Fatalf("dims = %dx%d", first.width, first.height)
	}
	if first.creator != "Alvesgaspar" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.licenseRaw != "CC BY-SA 3.0" {
		t.Fatalf("licenseRaw = %q", first.licenseRaw)
	}
	if got := normalizeMediaLicense(first.licenseRaw); got != LicenseCCBYSA {
		t.Fatalf("licenseKind = %q", got)
	}
	if first.durationSeconds != 0 {
		t.Fatalf("image durationSeconds = %v", first.durationSeconds)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}

	second := results[1]
	if second.title != "Päijänne and päijätsalo.jpg" || second.creator != "Joonas Lyytinen" {
		t.Fatalf("second = %#v", second)
	}
	if second.licenseRaw != "CC BY 2.0" || normalizeMediaLicense(second.licenseRaw) != LicenseCCBY {
		t.Fatalf("second license = %q", second.licenseRaw)
	}
	if second.rank != 2 {
		t.Fatalf("second rank = %d", second.rank)
	}
}

func TestParseCommonsImageInfoBirdsong(t *testing.T) {
	titles, err := parseCommonsSearchTitles(readFixture(t, "commons-search-birdsong.json"))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := parseCommonsImageInfo(readFixture(t, "commons-imageinfo-birdsong.json"))
	if err != nil {
		t.Fatal(err)
	}
	results := buildCommonsResults(titles, pages, []MediaKind{MediaImage, MediaAudio, MediaVideo}, 10)
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}

	image := results[0]
	if image.kind != MediaImage || image.title != "Solsort.jpg" || image.durationSeconds != 0 {
		t.Fatalf("image result = %#v", image)
	}

	audio := results[1]
	if audio.kind != MediaAudio {
		t.Fatalf("audio kind = %q", audio.kind)
	}
	if audio.title != "En-us-birdsong.oga" {
		t.Fatalf("audio title = %q", audio.title)
	}
	if audio.durationSeconds <= 0 {
		t.Fatalf("audio durationSeconds = %v", audio.durationSeconds)
	}
	if audio.licenseRaw != "CC0" || normalizeMediaLicense(audio.licenseRaw) != LicenseCC0 {
		t.Fatalf("audio license = %q", audio.licenseRaw)
	}
	if audio.creator != "Paul2520" {
		t.Fatalf("audio creator = %q", audio.creator)
	}
}

// TestCommonsErrorEnvelope verifies the MediaWiki API's HTTP-200 error
// envelope surfaces as a source error instead of an empty result.
func TestCommonsErrorEnvelope(t *testing.T) {
	body := []byte(`{"error":{"code":"cirrussearch-too-busy-error","info":"Search is currently too busy"}}`)
	want := "commons: cirrussearch-too-busy-error: Search is currently too busy"

	if _, err := parseCommonsSearchTitles(body); err == nil || err.Error() != want {
		t.Fatalf("search titles err = %v", err)
	}
	if _, err := parseCommonsImageInfo(body); err == nil || err.Error() != want {
		t.Fatalf("imageinfo err = %v", err)
	}
}

// TestCommonsEmptyResponse verifies a body with no query key is a real
// empty result, not an error.
func TestCommonsEmptyResponse(t *testing.T) {
	titles, err := parseCommonsSearchTitles([]byte(`{"batchcomplete":""}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(titles) != 0 {
		t.Fatalf("titles = %#v", titles)
	}
}

// TestCommonsMediatypeFilter verifies a page whose mediatype maps to a kind
// the caller did not request produces no result.
func TestCommonsMediatypeFilter(t *testing.T) {
	titles := []string{"File:Song.mp3"}
	pages := map[string]commonsPage{
		"File:Song.mp3": {
			Title: "File:Song.mp3",
			ImageInfo: []commonsImageInfo{{
				MediaType:      "AUDIO",
				DescriptionURL: "https://commons.wikimedia.org/wiki/File:Song.mp3",
				URL:            "https://upload.wikimedia.org/x/song.mp3",
				Duration:       12.5,
			}},
		},
	}
	results := buildCommonsResults(titles, pages, []MediaKind{MediaImage}, 10)
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
}

func commonsFakeClient(t *testing.T, onRequest func(q url.Values) *http.Response) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return onRequest(req.URL.Query()), nil
	})}
}

func emptyCommonsSearch() string {
	return `{"batchcomplete":"","query":{"search":[]}}`
}

func TestCommonsSearchBatchesImageInfo(t *testing.T) {
	var titlesParam []string
	client := commonsFakeClient(t, func(q url.Values) *http.Response {
		if q.Get("list") == "search" {
			var sb strings.Builder
			sb.WriteString(`{"query":{"search":[`)
			for i := range 120 {
				if i > 0 {
					sb.WriteString(",")
				}
				fmt.Fprintf(&sb, `{"title":"File:T%03d.jpg"}`, i)
			}
			sb.WriteString(`]}}`)
			return jsonResponse(http.StatusOK, sb.String(), nil)
		}
		titlesParam = append(titlesParam, q.Get("titles"))
		return jsonResponse(http.StatusOK, `{"query":{"pages":{}}}`, nil)
	})
	f := newFetcher(client, "test-agent", 1<<20)
	_, err := commonsSource{}.searchMedia(context.Background(), f, "test", []MediaKind{MediaImage}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(titlesParam) != 3 {
		t.Fatalf("imageinfo calls = %d, want 3", len(titlesParam))
	}
	for i, want := range []int{50, 50, 20} {
		if got := len(strings.Split(titlesParam[i], "|")); got != want {
			t.Fatalf("batch %d titles = %d, want %d", i, got, want)
		}
	}
}

func TestCommonsSearchSrlimit(t *testing.T) {
	for _, tc := range []struct {
		limit int
		want  string
	}{
		{10, "30"},
		{30, "50"},
	} {
		var gotSrlimit string
		client := commonsFakeClient(t, func(q url.Values) *http.Response {
			gotSrlimit = q.Get("srlimit")
			return jsonResponse(http.StatusOK, emptyCommonsSearch(), nil)
		})
		f := newFetcher(client, "test-agent", 1<<20)
		if _, err := (commonsSource{}).searchMedia(context.Background(), f, "test", []MediaKind{MediaImage}, tc.limit, 1); err != nil {
			t.Fatal(err)
		}
		if gotSrlimit != tc.want {
			t.Fatalf("limit %d: srlimit = %q, want %q", tc.limit, gotSrlimit, tc.want)
		}
	}
}

// TestCommonsSearch429 verifies a 429 with Retry-After on the search call
// waits through the mediaSleep seam and then succeeds.
func TestCommonsSearch429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"2"}}), nil
		}
		return jsonResponse(http.StatusOK, emptyCommonsSearch(), nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := commonsSource{}.searchMedia(context.Background(), f, "test", []MediaKind{MediaImage}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
	if slept != 2*time.Second {
		t.Fatalf("slept = %v, want 2s", slept)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

// TestSearchMediaCommonsPartialFailure runs SearchMedia over openverse
// (fake client serving the image fixture) and commons (fake client serving
// 500 for its search call): commons's failure lands in Errors while
// openverse's results still come back.
func TestSearchMediaCommonsPartialFailure(t *testing.T) {
	openverseFixture := string(readFixture(t, "openverse-images-sunset.json"))
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "commons.wikimedia.org" {
			return jsonResponse(http.StatusInternalServerError, "boom", nil), nil
		}
		return jsonResponse(http.StatusOK, openverseFixture, nil), nil
	})}
	s := newSearcherWithMediaSources([]mediaSource{
		openverseSource{},
		commonsSource{},
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "sunset", MediaOptions{Kinds: []MediaKind{MediaImage}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "commons" {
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

// TestSearchMediaCommonsErrorEnvelope runs SearchMedia with openverse
// serving its image fixture and commons answering its search call with the
// HTTP-200 error envelope: commons lands in Errors while openverse's
// results still come back.
func TestSearchMediaCommonsErrorEnvelope(t *testing.T) {
	openverseFixture := string(readFixture(t, "openverse-images-sunset.json"))
	envelope := `{"error":{"code":"cirrussearch-too-busy-error","info":"Search is currently too busy"}}`
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "commons.wikimedia.org" {
			return jsonResponse(http.StatusOK, envelope, nil), nil
		}
		return jsonResponse(http.StatusOK, openverseFixture, nil), nil
	})}
	s := newSearcherWithMediaSources([]mediaSource{
		openverseSource{},
		commonsSource{},
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "sunset", MediaOptions{Kinds: []MediaKind{MediaImage}})
	if err != nil {
		t.Fatal(err)
	}
	wantErr := "commons: cirrussearch-too-busy-error: Search is currently too busy"
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "commons" || resp.Errors[0].Error != wantErr {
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
