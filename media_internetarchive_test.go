package searchwire

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// Fixture source URLs (captured live 2026-12-16), all against
// https://archive.org/advancedsearch.php with output=json&page=1&rows=50
// and fl[]=identifier,title,creator,licenseurl,mediatype,width,height:
//   internetarchive-images-sunset.json:
//     q=sunset AND mediatype:(image)
//   internetarchive-audio-birdsong.json:
//     q=birdsong AND mediatype:(audio)
//   internetarchive-video-birdsong.json:
//     q=birdsong AND mediatype:(movies)
// response.docs trimmed to the first 2 items in each file.

func TestParseInternetArchiveImagesFixture(t *testing.T) {
	results, err := parseInternetArchiveResults(readFixture(t, "internetarchive-images-sunset.json"))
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
	if first.title != "Tivi Mate(v 3.9.9.2) Sunset Tv Mate" {
		t.Fatalf("title = %q", first.title)
	}
	if first.pageURL != "https://archive.org/details/tivi-matev-3.9.9.2-sunset-tv-mate_202212" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.thumbnailURL != "https://archive.org/services/img/tivi-matev-3.9.9.2-sunset-tv-mate_202212" {
		t.Fatalf("thumbnailURL = %q", first.thumbnailURL)
	}
	if first.mediaURL != "" {
		t.Fatalf("mediaURL = %q, want empty", first.mediaURL)
	}
	if first.creator != "" || first.licenseRaw != "" {
		t.Fatalf("creator/licenseRaw = %q %q", first.creator, first.licenseRaw)
	}
	if got := normalizeMediaLicense(first.licenseRaw); got != LicenseUnknown {
		t.Fatalf("licenseKind = %q", got)
	}
	if first.rank != 1 {
		t.Fatalf("rank = %d", first.rank)
	}

	second := results[1]
	if second.title != "KRISTA RAINA™ Sunset Glass exclusively designed by Krista Raina Dandridge-Barnett. KRISTA RAINA™ is a Trademark of Krista Raina Dandridge-Barnett." {
		t.Fatalf("second title = %q", second.title)
	}
	if second.creator != "Krista Raina Dandridge-Barnett" {
		t.Fatalf("second creator = %q", second.creator)
	}
	if second.pageURL != "https://archive.org/details/screenshot-2023-06-21-1.50.05-pm" {
		t.Fatalf("second pageURL = %q", second.pageURL)
	}
	if second.rank != 2 {
		t.Fatalf("second rank = %d", second.rank)
	}
}

func TestParseInternetArchiveAudioFixture(t *testing.T) {
	results, err := parseInternetArchiveResults(readFixture(t, "internetarchive-audio-birdsong.json"))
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
	if first.title != "147.DEEPFUSION @ IBIZAGLOBALRADIO (Alex Kentucky) 25/09/18" {
		t.Fatalf("title = %q", first.title)
	}
	if first.creator != "Alex Kentucky" {
		t.Fatalf("creator = %q", first.creator)
	}
	if first.pageURL != "https://archive.org/details/2pj8bqhjiohmqpayjxeipnllxz25odleabnpz46n" {
		t.Fatalf("pageURL = %q", first.pageURL)
	}
	if first.thumbnailURL != "" {
		t.Fatalf("audio thumbnailURL = %q, want empty", first.thumbnailURL)
	}
	if first.durationSeconds != 0 {
		t.Fatalf("durationSeconds = %v, want 0", first.durationSeconds)
	}
	if results[1].creator != "Writer Unleashed" || results[1].rank != 2 {
		t.Fatalf("second = %#v", results[1])
	}
}

func TestInternetArchiveLicenseRaw(t *testing.T) {
	cases := []struct{ in, want string }{
		{"https://creativecommons.org/licenses/by-sa/4.0/", "by-sa 4.0"},
		{"https://creativecommons.org/licenses/by-nc-nd/3.0/", "by-nc-nd 3.0"},
		{"https://creativecommons.org/publicdomain/zero/1.0/", "cc0 1.0"},
		{"https://creativecommons.org/publicdomain/mark/1.0/", "pdm"},
		{"https://example.org/custom", "https://example.org/custom"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := internetArchiveLicenseRaw(tc.in); got != tc.want {
			t.Errorf("internetArchiveLicenseRaw(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestInternetArchiveCreatorArray(t *testing.T) {
	if got := internetArchiveCreator([]any{"A", "B"}); got != "A, B" {
		t.Fatalf("creator = %q", got)
	}
	if got := internetArchiveCreator(" Solo "); got != "Solo" {
		t.Fatalf("creator = %q", got)
	}
	if got := internetArchiveCreator(nil); got != "" {
		t.Fatalf("creator = %q", got)
	}
}

func TestParseInternetArchiveSkips(t *testing.T) {
	body := []byte(`{"response":{"docs":[
		{"identifier":"ok-1","mediatype":"texts","title":"A text"},
		{"identifier":"","mediatype":"image","title":"No id"},
		{"identifier":"ok-2","mediatype":"image","title":"  "},
		{"identifier":"ok-3","mediatype":"movies","title":"A film"}
	]}}`)
	results, err := parseInternetArchiveResults(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].kind != MediaVideo || results[0].rank != 1 {
		t.Fatalf("result = %#v", results[0])
	}
}

func TestInternetArchiveErrorEnvelope(t *testing.T) {
	_, err := parseInternetArchiveResults([]byte(`{"error":"search failed","errorCode":"bad"}`))
	if err == nil || err.Error() != "internetarchive: search failed" {
		t.Fatalf("err = %v", err)
	}
}

// TestInternetArchiveRequestParams verifies q, fl[], rows cap, page, and
// output on the wire.
func TestInternetArchiveRequestParams(t *testing.T) {
	var got url.Values
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req.URL.Query()
		return jsonResponse(http.StatusOK, `{"response":{"docs":[]}}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	_, err := internetArchiveSource{}.searchMedia(context.Background(), f, "sunset", []MediaKind{MediaImage, MediaAudio, MediaVideo}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "sunset AND mediatype:(image OR audio OR movies)" {
		t.Fatalf("q = %q", got.Get("q"))
	}
	wantFields := []string{"identifier", "title", "creator", "licenseurl", "mediatype", "width", "height"}
	fields := got["fl[]"]
	if len(fields) != len(wantFields) {
		t.Fatalf("fl[] = %#v", fields)
	}
	for i, want := range wantFields {
		if fields[i] != want {
			t.Fatalf("fl[][%d] = %q, want %q", i, fields[i], want)
		}
	}
	if got.Get("rows") != "50" {
		t.Fatalf("rows = %q, want 50 (cap)", got.Get("rows"))
	}
	if got.Get("page") != "1" || got.Get("output") != "json" {
		t.Fatalf("page/output = %q %q", got.Get("page"), got.Get("output"))
	}
}

// TestInternetArchiveRequestKinds verifies only the requested kinds reach
// the mediatype filter.
func TestInternetArchiveRequestKinds(t *testing.T) {
	var got url.Values
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req.URL.Query()
		return jsonResponse(http.StatusOK, `{"response":{"docs":[]}}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	_, err := internetArchiveSource{}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "x AND mediatype:(movies)" {
		t.Fatalf("q = %q", got.Get("q"))
	}
	if got.Get("rows") != "10" {
		t.Fatalf("rows = %q", got.Get("rows"))
	}
}

// TestInternetArchive429 verifies a 429 with Retry-After waits through the
// mediaSleep seam and then succeeds.
func TestInternetArchive429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"1"}}), nil
		}
		return jsonResponse(http.StatusOK, `{"response":{"docs":[]}}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := internetArchiveSource{}.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
	if slept != time.Second {
		t.Fatalf("slept = %v, want 1s", slept)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

// TestSearchMediaInternetArchivePartialFailure runs SearchMedia with
// openverse serving its image fixture and the archive answering 500:
// internetarchive's failure lands in Errors while openverse results
// still come back.
func TestSearchMediaInternetArchivePartialFailure(t *testing.T) {
	openverseFixture := string(readFixture(t, "openverse-images-sunset.json"))
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "archive.org" {
			return jsonResponse(http.StatusInternalServerError, "boom", nil), nil
		}
		return jsonResponse(http.StatusOK, openverseFixture, nil), nil
	})}
	s := newSearcherWithMediaSources([]mediaSource{
		openverseSource{},
		internetArchiveSource{},
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "sunset", MediaOptions{Kinds: []MediaKind{MediaImage}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "internetarchive" {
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
