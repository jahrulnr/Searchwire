package searchwire

import (
	"context"
	"net/http"
	"net/url"
	"strings"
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
	_, err := internetArchiveSource{}.searchMedia(context.Background(), f, "sunset", []MediaKind{MediaImage, MediaAudio, MediaVideo}, 100, 1)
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
	_, err := internetArchiveSource{}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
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
	results, err := internetArchiveSource{}.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage}, 10, 1)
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

// searchInternetArchive runs internetArchiveSource.searchMedia against a
// fake transport: docs is the advancedsearch response body and metadata
// answers each /metadata/<id> request.
func searchInternetArchive(t *testing.T, docs string, kinds []MediaKind, metadata func(id string) *http.Response) ([]mediaSourceResult, error) {
	t.Helper()
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if id, ok := strings.CutPrefix(req.URL.Path, "/metadata/"); ok {
			return metadata(id), nil
		}
		return jsonResponse(http.StatusOK, docs, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	return internetArchiveSource{}.searchMedia(context.Background(), f, "x", kinds, 10, 1)
}

// TestInternetArchiveVideoMediaURL verifies the metadata lookup asks
// /metadata/<identifier> and picks the best preferred format, escaping the
// file name into the download URL.
func TestInternetArchiveVideoMediaURL(t *testing.T) {
	metadata := string(readFixture(t, "internetarchive-metadata-video.json"))
	var metadataPath string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if id, ok := strings.CutPrefix(req.URL.Path, "/metadata/"); ok {
			metadataPath = "/metadata/" + id
			return jsonResponse(http.StatusOK, metadata, nil), nil
		}
		return jsonResponse(http.StatusOK, `{"response":{"docs":[
			{"identifier":"test-video","title":"A film","mediatype":"movies"}
		]}}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := internetArchiveSource{}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if metadataPath != "/metadata/test-video" {
		t.Fatalf("metadata path = %q", metadataPath)
	}
	want := "https://archive.org/download/test-video/a%20b.mp4"
	if results[0].mediaURL != want {
		t.Fatalf("mediaURL = %q, want %q", results[0].mediaURL, want)
	}
}

// TestInternetArchiveAudioMediaURL verifies the audio preference list wins
// over file order: VBR MP3 outranks Flac even though the Flac file is listed
// first.
func TestInternetArchiveAudioMediaURL(t *testing.T) {
	metadata := string(readFixture(t, "internetarchive-metadata-audio.json"))
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"test-audio","title":"A song","mediatype":"audio"}
	]}}`, []MediaKind{MediaAudio}, func(string) *http.Response {
		return jsonResponse(http.StatusOK, metadata, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if !strings.HasSuffix(results[0].mediaURL, "/t.mp3") {
		t.Fatalf("mediaURL = %q, want suffix /t.mp3", results[0].mediaURL)
	}
}

// TestInternetArchiveImageMediaURL verifies format matching is exact:
// "JPEG Thumb" never satisfies "JPEG".
func TestInternetArchiveImageMediaURL(t *testing.T) {
	metadata := string(readFixture(t, "internetarchive-metadata-image.json"))
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"test-image","title":"A picture","mediatype":"image"}
	]}}`, []MediaKind{MediaImage}, func(string) *http.Response {
		return jsonResponse(http.StatusOK, metadata, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if !strings.HasSuffix(results[0].mediaURL, "/x.jpg") {
		t.Fatalf("mediaURL = %q, want suffix /x.jpg", results[0].mediaURL)
	}
}

// TestInternetArchiveMetadata404 verifies one item's metadata failure is
// silent: its mediaURL stays empty while the other result is enriched and
// searchMedia returns no error.
func TestInternetArchiveMetadata404(t *testing.T) {
	metadata := string(readFixture(t, "internetarchive-metadata-video.json"))
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"gone-id","title":"Gone","mediatype":"movies"},
		{"identifier":"good-id","title":"Good","mediatype":"movies"}
	]}}`, []MediaKind{MediaVideo}, func(id string) *http.Response {
		if id == "gone-id" {
			return jsonResponse(http.StatusNotFound, "not found", nil)
		}
		return jsonResponse(http.StatusOK, metadata, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].mediaURL != "" {
		t.Fatalf("gone mediaURL = %q, want empty", results[0].mediaURL)
	}
	want := "https://archive.org/download/good-id/a%20b.mp4"
	if results[1].mediaURL != want {
		t.Fatalf("good mediaURL = %q, want %q", results[1].mediaURL, want)
	}
}

// TestInternetArchiveThumbnailsAllKinds verifies every kind gets the item
// thumbnail, not only images.
func TestInternetArchiveThumbnailsAllKinds(t *testing.T) {
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"vid-id","title":"A film","mediatype":"movies"},
		{"identifier":"aud-id","title":"A song","mediatype":"audio"}
	]}}`, []MediaKind{MediaVideo, MediaAudio}, func(string) *http.Response {
		return jsonResponse(http.StatusOK, `{"files":[]}`, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].thumbnailURL != "https://archive.org/services/img/vid-id" {
		t.Fatalf("video thumbnailURL = %q", results[0].thumbnailURL)
	}
	if results[1].thumbnailURL != "https://archive.org/services/img/aud-id" {
		t.Fatalf("audio thumbnailURL = %q", results[1].thumbnailURL)
	}
}

// TestInternetArchiveEmptyFileNameSkipped verifies a metadata file with an
// empty name is skipped in favour of the next file of the same format.
func TestInternetArchiveEmptyFileNameSkipped(t *testing.T) {
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"test-video","title":"A film","mediatype":"movies"}
	]}}`, []MediaKind{MediaVideo}, func(string) *http.Response {
		return jsonResponse(http.StatusOK, `{"files":[
			{"name":"","format":"h.264","source":"derivative"},
			{"name":"v.mp4","format":"h.264","source":"derivative"}
		]}`, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	want := "https://archive.org/download/test-video/v.mp4"
	if results[0].mediaURL != want {
		t.Fatalf("mediaURL = %q, want %q", results[0].mediaURL, want)
	}
}

// TestInternetArchiveNoMatchingFormat verifies files outside the kind's
// preference list leave mediaURL empty without failing the search.
func TestInternetArchiveNoMatchingFormat(t *testing.T) {
	results, err := searchInternetArchive(t, `{"response":{"docs":[
		{"identifier":"pdf-only","title":"A film","mediatype":"movies"}
	]}}`, []MediaKind{MediaVideo}, func(string) *http.Response {
		return jsonResponse(http.StatusOK, `{"files":[
			{"name":"movie.avi","format":"Cinepack","source":"original"},
			{"name":"movie.pdf","format":"Text PDF","source":"derivative"}
		]}`, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %#v", results)
	}
	if results[0].mediaURL != "" {
		t.Fatalf("mediaURL = %q, want empty", results[0].mediaURL)
	}
}
