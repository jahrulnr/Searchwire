package searchwire

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Fixture source: the response shapes documented at
// https://developers.google.com/youtube/v3/docs/search/list and
// https://developers.google.com/youtube/v3/docs/videos (accessed
// 2026-12-16; see the _comment field inside each fixture). These fixtures
// are built from the documentation's structure, not live captures; no
// YOUTUBE_API_KEY is available in this environment. The search fixture
// returns four items; youtube_videos.json answers three of them, so
// oHg5SJYRHA0 exercises the dropped-id rule, jfKfPfyJRdk omits status for
// the missing-licence case and has no thumbnails.medium for the empty
// thumbnail case.

// youtubeFixtureClient serves the two YouTube endpoints from testdata,
// routed by path, and records nothing else.
func youtubeFixtureClient(t *testing.T) *http.Client {
	t.Helper()
	searchBody := readFixture(t, "youtube_search.json")
	videosBody := readFixture(t, "youtube_videos.json")
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/youtube/v3/search":
			return jsonResponse(http.StatusOK, string(searchBody), nil), nil
		case "/youtube/v3/videos":
			return jsonResponse(http.StatusOK, string(videosBody), nil), nil
		default:
			return jsonResponse(http.StatusNotFound, "unexpected path "+req.URL.Path, nil), nil
		}
	})}
}

// TestYouTubeSearchMediaFixture runs SearchMedia over the real adapter and
// checks every mapped field of the contract on the fused results.
func TestYouTubeSearchMediaFixture(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		youtubeSource{apiKey: "test-key"},
	}, Config{HTTPClient: youtubeFixtureClient(t)})
	resp, err := s.SearchMedia(context.Background(), "timelapse", MediaOptions{Kinds: []MediaKind{MediaVideo}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 0 {
		t.Fatalf("errors = %#v", resp.Errors)
	}
	// Four search items, one absent from videos.list: three results.
	if len(resp.Results) != 3 {
		t.Fatalf("results = %#v", resp.Results)
	}
	for _, r := range resp.Results {
		if r.PageURL == "https://www.youtube.com/watch?v=oHg5SJYRHA0" {
			t.Fatalf("dropped id produced a result: %#v", r)
		}
	}

	first := resp.Results[0]
	if first.Kind != MediaVideo {
		t.Fatalf("kind = %q", first.Kind)
	}
	if first.Title != "Big Buck Bunny 60fps 4K - Official Blender Foundation Short Film" {
		t.Fatalf("title = %q", first.Title)
	}
	if first.PageURL != "https://www.youtube.com/watch?v=aqz-KE-bpKQ" {
		t.Fatalf("pageURL = %q", first.PageURL)
	}
	if first.MediaURL != "" {
		t.Fatalf("mediaURL = %q, want empty", first.MediaURL)
	}
	if first.ThumbnailURL != "https://i.ytimg.com/vi/aqz-KE-bpKQ/mqdefault.jpg" {
		t.Fatalf("thumbnailURL = %q", first.ThumbnailURL)
	}
	if first.Creator != "Blender" {
		t.Fatalf("creator = %q", first.Creator)
	}
	if first.Width != 0 || first.Height != 0 {
		t.Fatalf("dims = %dx%d, want 0x0", first.Width, first.Height)
	}
	if first.DurationSeconds != 634 {
		t.Fatalf("durationSeconds = %v, want 634 (PT10M34S)", first.DurationSeconds)
	}
	if len(first.Sources) != 1 || first.Sources[0] != "youtube" {
		t.Fatalf("sources = %#v", first.Sources)
	}
	if first.LicenseRaw != "CC BY" || first.LicenseURL != "" {
		t.Fatalf("license = %q %q", first.LicenseRaw, first.LicenseURL)
	}
	if first.LicenseKind != LicenseCCBY {
		t.Fatalf("licenseKind = %q", first.LicenseKind)
	}
	wantAttribution := "Big Buck Bunny 60fps 4K - Official Blender Foundation Short Film by Blender. " +
		"License: CC BY. Source: https://www.youtube.com/watch?v=aqz-KE-bpKQ"
	if first.Attribution != wantAttribution {
		t.Fatalf("attribution = %q, want %q", first.Attribution, wantAttribution)
	}
	if first.Score != 1.0 {
		t.Fatalf("score = %v, want 1.0", first.Score)
	}

	second := resp.Results[1]
	if second.PageURL != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" || second.Creator != "Rick Astley" {
		t.Fatalf("second = %#v", second)
	}
	if second.DurationSeconds != 213 {
		t.Fatalf("second durationSeconds = %v, want 213 (PT3M33S)", second.DurationSeconds)
	}
	if second.LicenseRaw != "YouTube Standard License" || second.LicenseURL != "https://www.youtube.com/t/terms" {
		t.Fatalf("second license = %q %q", second.LicenseRaw, second.LicenseURL)
	}
	if second.LicenseKind != LicenseOther {
		t.Fatalf("second licenseKind = %q", second.LicenseKind)
	}

	third := resp.Results[2]
	if third.PageURL != "https://www.youtube.com/watch?v=jfKfPfyJRdk" {
		t.Fatalf("third = %#v", third)
	}
	if third.ThumbnailURL != "" {
		t.Fatalf("third thumbnailURL = %q, want empty (no thumbnails.medium)", third.ThumbnailURL)
	}
	if third.LicenseRaw != "" || third.LicenseURL != "" {
		t.Fatalf("third license = %q %q, want empty (missing status)", third.LicenseRaw, third.LicenseURL)
	}
	if third.LicenseKind != LicenseUnknown {
		t.Fatalf("third licenseKind = %q", third.LicenseKind)
	}
	if third.DurationSeconds != 3723 {
		t.Fatalf("third durationSeconds = %v, want 3723 (PT1H2M3S)", third.DurationSeconds)
	}
}

// TestYouTubeRequestParams verifies the two-call contract: search.list
// first with the documented parameters, then videos.list with the
// comma-joined ids — and nothing else.
func TestYouTubeRequestParams(t *testing.T) {
	for _, tc := range []struct {
		limit   int
		wantMax string
	}{
		{1, "1"},
		{20, "20"},
		{500, "50"},
	} {
		type capturedRequest struct {
			path  string
			query url.Values
		}
		var requests []capturedRequest
		searchBody := readFixture(t, "youtube_search.json")
		videosBody := readFixture(t, "youtube_videos.json")
		client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			requests = append(requests, capturedRequest{req.URL.Path, req.URL.Query()})
			if req.URL.Path == "/youtube/v3/search" {
				return jsonResponse(http.StatusOK, string(searchBody), nil), nil
			}
			return jsonResponse(http.StatusOK, string(videosBody), nil), nil
		})}
		f := newFetcher(client, "test-agent", 1<<20)
		src := youtubeSource{apiKey: "test-key"}
		if _, err := src.searchMedia(context.Background(), f, "timelapse", []MediaKind{MediaVideo}, tc.limit, 1); err != nil {
			t.Fatal(err)
		}
		if len(requests) != 2 {
			t.Fatalf("limit %d: requests = %d, want 2", tc.limit, len(requests))
		}
		search, videos := requests[0], requests[1]
		if search.path != "/youtube/v3/search" {
			t.Fatalf("limit %d: first path = %q, want search", tc.limit, search.path)
		}
		if search.query.Get("part") != "snippet" ||
			search.query.Get("type") != "video" ||
			search.query.Get("q") != "timelapse" ||
			search.query.Get("maxResults") != tc.wantMax ||
			search.query.Get("videoLicense") != "any" ||
			search.query.Get("key") != "test-key" {
			t.Fatalf("limit %d: search query = %v", tc.limit, search.query)
		}
		if search.query.Get("pageToken") != "" {
			t.Fatalf("limit %d: pageToken = %q, want absent", tc.limit, search.query.Get("pageToken"))
		}
		if videos.path != "/youtube/v3/videos" {
			t.Fatalf("limit %d: second path = %q, want videos", tc.limit, videos.path)
		}
		if videos.query.Get("part") != "status,contentDetails" ||
			videos.query.Get("key") != "test-key" {
			t.Fatalf("limit %d: videos query = %v", tc.limit, videos.query)
		}
		wantIDs := "aqz-KE-bpKQ,dQw4w9WgXcQ,jfKfPfyJRdk,oHg5SJYRHA0"
		if videos.query.Get("id") != wantIDs {
			t.Fatalf("limit %d: id = %q, want %q", tc.limit, videos.query.Get("id"), wantIDs)
		}
	}
}

// TestYouTubePaging verifies page N asks search.list for limit*N results
// (capped at 50) and drops the first (page-1)*limit items: the videos.list
// call and the returned results cover only the page's slice.
func TestYouTubePaging(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limit     int
		page      int
		wantMax   string
		wantFirst string
		wantCount int
	}{
		{"page 2 limit 5", 5, 2, "10", "vid-05", 5},
		{"page 3 limit 20", 20, 3, "50", "vid-40", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var searchMax, videoIDs string
			client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				q := req.URL.Query()
				switch req.URL.Path {
				case "/youtube/v3/search":
					searchMax = q.Get("maxResults")
					n, _ := strconv.Atoi(searchMax)
					var b strings.Builder
					b.WriteString(`{"items":[`)
					for i := range n {
						if i > 0 {
							b.WriteString(",")
						}
						fmt.Fprintf(&b, `{"id":{"videoId":"vid-%02d"},"snippet":{"title":"Video %02d","channelTitle":"Chan","thumbnails":{"medium":{"url":"https://img/%02d.jpg"}}}}`, i, i, i)
					}
					b.WriteString(`]}`)
					return jsonResponse(http.StatusOK, b.String(), nil), nil
				case "/youtube/v3/videos":
					videoIDs = q.Get("id")
					var b strings.Builder
					b.WriteString(`{"items":[`)
					for i, id := range strings.Split(videoIDs, ",") {
						if i > 0 {
							b.WriteString(",")
						}
						fmt.Fprintf(&b, `{"id":%q,"status":{"license":"youtube"},"contentDetails":{"duration":"PT1M"}}`, id)
					}
					b.WriteString(`]}`)
					return jsonResponse(http.StatusOK, b.String(), nil), nil
				}
				return jsonResponse(http.StatusNotFound, "unexpected "+req.URL.Path, nil), nil
			})}
			f := newFetcher(client, "test-agent", 1<<20)
			results, err := youtubeSource{apiKey: "k"}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, tc.limit, tc.page)
			if err != nil {
				t.Fatal(err)
			}
			if searchMax != tc.wantMax {
				t.Fatalf("maxResults = %q, want %q", searchMax, tc.wantMax)
			}
			if len(results) != tc.wantCount {
				t.Fatalf("results = %d, want %d", len(results), tc.wantCount)
			}
			if results[0].pageURL != "https://www.youtube.com/watch?v="+tc.wantFirst {
				t.Fatalf("first pageURL = %q, want vid %s", results[0].pageURL, tc.wantFirst)
			}
			if strings.Contains(videoIDs, "vid-00") {
				t.Fatalf("videos.list ids = %q, want dropped prefix excluded", videoIDs)
			}
		})
	}
}

// TestYouTubePagePastEnd verifies a page beyond the available items returns
// no results and makes no videos.list call.
func TestYouTubePagePastEnd(t *testing.T) {
	paths := 0
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		paths++
		return jsonResponse(http.StatusOK, `{"items":[{"id":{"videoId":"vid-00"},"snippet":{"title":"V","channelTitle":"C","thumbnails":{"medium":{"url":"u"}}}}]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := youtubeSource{apiKey: "k"}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 5, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
	if paths != 1 {
		t.Fatalf("requests = %d, want only the search call", paths)
	}
}

// TestYouTubeNoVideoKindNoCalls verifies the adapter makes no HTTP call
// when the requested kinds do not include video.
func TestYouTubeNoVideoKindNoCalls(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusOK, `{}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := youtubeSource{apiKey: "k"}.searchMedia(context.Background(), f, "x", []MediaKind{MediaImage, MediaAudio}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0", calls)
	}
}

// TestYouTubeEmptySearchSkipsVideosCall verifies a search response with no
// items makes no videos.list call.
func TestYouTubeEmptySearchSkipsVideosCall(t *testing.T) {
	var paths []string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.URL.Path)
		return jsonResponse(http.StatusOK, `{"items":[]}`, nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	results, err := youtubeSource{apiKey: "k"}.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Fatalf("results = %#v", results)
	}
	if len(paths) != 1 || paths[0] != "/youtube/v3/search" {
		t.Fatalf("paths = %#v, want only the search call", paths)
	}
}

// youtubePartialFailureClient serves the search fixture and fails the
// videos endpoint with the given status and body.
func youtubePartialFailureClient(t *testing.T, status int, body string) *http.Client {
	t.Helper()
	searchBody := readFixture(t, "youtube_search.json")
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/youtube/v3/videos" {
			return jsonResponse(status, body, nil), nil
		}
		return jsonResponse(http.StatusOK, string(searchBody), nil), nil
	})}
}

// TestYouTubeVideosCallFails verifies a videos.list failure — a plain 500
// and a 403 quotaExceeded — records exactly one youtube SourceError, no
// YouTube results, and the other sources still return results.
func TestYouTubeVideosCallFails(t *testing.T) {
	quotaBody := `{"error":{"code":403,"message":"The request cannot be completed because you have exceeded your quota.","errors":[{"message":"The request cannot be completed because you have exceeded your quota.","domain":"youtube.quota","reason":"quotaExceeded"}]}}`
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"videos 500", http.StatusInternalServerError, "boom", ""},
		{"videos 403 quotaExceeded", http.StatusForbidden, quotaBody, "quotaExceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := mediaSourceOK("other", []MediaKind{MediaVideo}, []mediaSourceResult{
				{kind: MediaVideo, title: "Other video", pageURL: "https://example.com/vid", rank: 1},
			})
			s := newSearcherWithMediaSources([]mediaSource{
				youtubeSource{apiKey: "test-key"},
				other,
			}, Config{HTTPClient: youtubePartialFailureClient(t, tc.status, tc.body)})
			resp, err := s.SearchMedia(context.Background(), "timelapse", MediaOptions{Kinds: []MediaKind{MediaVideo}})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Errors) != 1 || resp.Errors[0].Source != "youtube" {
				t.Fatalf("errors = %#v", resp.Errors)
			}
			if tc.wantErr != "" && !strings.Contains(resp.Errors[0].Error, tc.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", resp.Errors[0].Error, tc.wantErr)
			}
			if len(resp.Results) != 1 {
				t.Fatalf("results = %#v", resp.Results)
			}
			got := resp.Results[0]
			if got.PageURL != "https://example.com/vid" || len(got.Sources) != 1 || got.Sources[0] != "other" {
				t.Fatalf("result = %#v", got)
			}
		})
	}
}

// TestYouTubeSearchCallFails verifies a search.list failure likewise
// records one youtube SourceError while other sources still answer.
func TestYouTubeSearchCallFails(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/youtube/v3/search" {
			return jsonResponse(http.StatusInternalServerError, "boom", nil), nil
		}
		return jsonResponse(http.StatusOK, `{"items":[]}`, nil), nil
	})}
	other := mediaSourceOK("other", []MediaKind{MediaVideo}, []mediaSourceResult{
		{kind: MediaVideo, title: "Other video", pageURL: "https://example.com/vid", rank: 1},
	})
	s := newSearcherWithMediaSources([]mediaSource{
		youtubeSource{apiKey: "test-key"},
		other,
	}, Config{HTTPClient: client})
	resp, err := s.SearchMedia(context.Background(), "timelapse", MediaOptions{Kinds: []MediaKind{MediaVideo}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 1 || resp.Errors[0].Source != "youtube" {
		t.Fatalf("errors = %#v", resp.Errors)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("results = %#v", resp.Results)
	}
}

// TestYouTubeErrorRedaction verifies a transport error containing the API
// key comes back redacted.
func TestYouTubeErrorRedaction(t *testing.T) {
	const key = "youtube-secret-789"
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused for key " + key)
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := youtubeSource{apiKey: key}
	_, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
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

// TestYouTube429 verifies a 429 with Retry-After on the search call waits
// through the mediaSleep seam, retries once, and then succeeds — the same
// rule as every other media source.
func TestYouTube429(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	searchBody := readFixture(t, "youtube_search.json")
	videosBody := readFixture(t, "youtube_videos.json")
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path == "/youtube/v3/search" {
			if calls == 1 {
				return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"1"}}), nil
			}
			return jsonResponse(http.StatusOK, string(searchBody), nil), nil
		}
		return jsonResponse(http.StatusOK, string(videosBody), nil), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := youtubeSource{apiKey: "k"}
	results, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 {
		t.Fatal("expected results after retry")
	}
	if slept != time.Second {
		t.Fatalf("slept = %v, want 1s", slept)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3 (429, search retry, videos)", calls)
	}
}

// TestYouTube429RateLimited verifies a persistent 429 surfaces the named
// rate-limit error after the single retry.
func TestYouTube429RateLimited(t *testing.T) {
	var slept time.Duration
	stubMediaSleep(t, &slept)
	calls := 0
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return jsonResponse(http.StatusTooManyRequests, "slow down", http.Header{"Retry-After": []string{"1"}}), nil
	})}
	f := newFetcher(client, "test-agent", 1<<20)
	src := youtubeSource{apiKey: "k"}
	_, err := src.searchMedia(context.Background(), f, "x", []MediaKind{MediaVideo}, 10, 1)
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "youtube rate limited; retry after 1s" {
		t.Fatalf("err = %q", err.Error())
	}
	if slept != time.Second {
		t.Fatalf("slept = %v, want 1s", slept)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

// TestYouTubeLicense covers the status.license mapping: creativeCommon is
// the only openly licensed value; youtube is the standard licence; anything
// else or missing yields no licence.
func TestYouTubeLicense(t *testing.T) {
	for _, tc := range []struct {
		license  string
		wantRaw  string
		wantURL  string
		wantKind LicenseKind
	}{
		{"creativeCommon", "CC BY", "", LicenseCCBY},
		{"youtube", "YouTube Standard License", "https://www.youtube.com/t/terms", LicenseOther},
		{"", "", "", LicenseUnknown},
		{"somethingElse", "", "", LicenseUnknown},
	} {
		raw, u := youtubeLicense(tc.license)
		if raw != tc.wantRaw || u != tc.wantURL {
			t.Errorf("youtubeLicense(%q) = %q %q, want %q %q", tc.license, raw, u, tc.wantRaw, tc.wantURL)
		}
		if got := normalizeMediaLicense(raw); got != tc.wantKind {
			t.Errorf("normalizeMediaLicense(%q) = %q, want %q", raw, got, tc.wantKind)
		}
	}
}

// TestYouTubeDurationSeconds covers the ISO 8601 PT[nH][nM][nS] parse.
func TestYouTubeDurationSeconds(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
	}{
		{"PT1H2M3S", 3723},
		{"PT45S", 45},
		{"PT2M", 120},
		{"PT1H30M", 5400},
		{"PT10M34S", 634},
		{"P0D", 0},
		{"P1DT2H", 0},
		{"", 0},
		{"PT", 0},
		{"PT1.5S", 0},
		{"PT5S2M", 0},
		{"PT1M2M", 0},
		{"PT1H2M3S ", 3723},
	} {
		if got := youtubeDurationSeconds(tc.in); got != tc.want {
			t.Errorf("youtubeDurationSeconds(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestYouTubeRegistration verifies the source joins only when a key
// resolves and Enabled is not explicitly false.
func TestYouTubeRegistration(t *testing.T) {
	t.Setenv("YOUTUBE_API_KEY", "")
	names := func(cfg Config) []string {
		var out []string
		for _, src := range mediaSourcesFromConfig(cfg) {
			out = append(out, src.name())
		}
		return out
	}
	has := func(list []string, name string) bool {
		return slices.Contains(list, name)
	}

	if has(names(Config{}), "youtube") {
		t.Fatal("youtube registered without a key")
	}
	if !has(names(Config{YouTube: YouTubeConfig{APIKey: "k"}}), "youtube") {
		t.Fatal("youtube not registered with Config.YouTube.APIKey")
	}

	t.Setenv("YOUTUBE_API_KEY", "env-key")
	if !has(names(Config{}), "youtube") {
		t.Fatal("youtube not registered with YOUTUBE_API_KEY")
	}

	disabled := false
	if has(names(Config{YouTube: YouTubeConfig{APIKey: "k", Enabled: &disabled}}), "youtube") {
		t.Fatal("youtube registered with Enabled=false")
	}
}
