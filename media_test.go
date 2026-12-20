package searchwire

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeMediaSource struct {
	nameValue  string
	kindsValue []MediaKind
	searchFn   func(context.Context, *fetcher, string, []MediaKind, int, int) ([]mediaSourceResult, error)
}

func (f fakeMediaSource) name() string       { return f.nameValue }
func (f fakeMediaSource) kinds() []MediaKind { return f.kindsValue }

func (f fakeMediaSource) searchMedia(ctx context.Context, fetcher *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	return f.searchFn(ctx, fetcher, query, kinds, limit, page)
}

func mediaSourceOK(name string, kinds []MediaKind, results []mediaSourceResult) fakeMediaSource {
	return fakeMediaSource{
		nameValue:  name,
		kindsValue: kinds,
		searchFn: func(context.Context, *fetcher, string, []MediaKind, int, int) ([]mediaSourceResult, error) {
			return results, nil
		},
	}
}

func mediaSourceFail(name string, kinds []MediaKind, message string) fakeMediaSource {
	return fakeMediaSource{
		nameValue:  name,
		kindsValue: kinds,
		searchFn: func(context.Context, *fetcher, string, []MediaKind, int, int) ([]mediaSourceResult, error) {
			return nil, errors.New(message)
		},
	}
}

func findMediaResult(t *testing.T, results []MediaResult, pageURL string, kind MediaKind) MediaResult {
	t.Helper()
	for _, r := range results {
		if r.PageURL == pageURL && r.Kind == kind {
			return r
		}
	}
	t.Fatalf("no %s result for %q in %#v", kind, pageURL, results)
	return MediaResult{}
}

func TestFormatMediaAttribution(t *testing.T) {
	cases := []struct {
		title, creator, licenseRaw, pageURL, want string
	}{
		{"Sunset photo", "Alice", "CC BY 4.0", "https://x.example/p", "Sunset photo by Alice. License: CC BY 4.0. Source: https://x.example/p"},
		{"Sunset photo", "", "CC0", "https://x.example/p", "Sunset photo. License: CC0. Source: https://x.example/p"},
		{"Sunset photo", "Alice", "", "https://x.example/p", "Sunset photo by Alice. License: unknown. Source: https://x.example/p"},
		{"  ", " Bob ", " by-sa ", "", "Untitled by Bob. License: by-sa"},
	}
	for _, tc := range cases {
		if got := formatMediaAttribution(tc.title, tc.creator, tc.licenseRaw, tc.pageURL); got != tc.want {
			t.Errorf("formatMediaAttribution(%q, %q, %q, %q) = %q, want %q", tc.title, tc.creator, tc.licenseRaw, tc.pageURL, got, tc.want)
		}
	}
}

// TestSearchMediaFusion verifies per-kind RRF fusion: the shared image page
// merges both sources, the top image scores 1.0, and an audio result never
// fuses with an image result even at the same page URL.
func TestSearchMediaFusion(t *testing.T) {
	alpha := mediaSourceOK("alpha", []MediaKind{MediaImage, MediaAudio}, []mediaSourceResult{
		{kind: MediaImage, title: "Cat", pageURL: "https://example.com/cat", mediaURL: "https://cdn.example/cat.jpg", creator: "Alice", licenseRaw: "CC BY 4.0", licenseURL: "https://creativecommons.org/licenses/by/4.0", width: 800, height: 600, rank: 1},
		{kind: MediaImage, title: "Dog", pageURL: "https://example.com/dog", rank: 2},
		{kind: MediaImage, title: "Multi", pageURL: "https://example.com/multi", rank: 3},
		{kind: MediaAudio, title: "Podcast", pageURL: "https://example.com/podcast", durationSeconds: 125.5, rank: 1},
		{kind: MediaAudio, title: "Multi Audio", pageURL: "https://example.com/multi", durationSeconds: 60, rank: 2},
	})
	beta := mediaSourceOK("beta", []MediaKind{MediaImage, MediaAudio}, []mediaSourceResult{
		{kind: MediaImage, title: "Cat alt", pageURL: "https://EXAMPLE.com/cat/", mediaURL: "https://beta.example/cat.jpg", licenseRaw: "cc0", width: 1024, rank: 1},
		{kind: MediaAudio, title: "Podcast", pageURL: "https://example.com/podcast", durationSeconds: 200, rank: 1},
		{kind: MediaImage, title: "Extra", pageURL: "https://example.com/extra", rank: 1},
	})
	s := newSearcherWithMediaSources([]mediaSource{alpha, beta}, Config{})

	resp, err := s.SearchMedia(context.Background(), "animals", MediaOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Errors) != 0 {
		t.Fatalf("errors = %#v", resp.Errors)
	}
	// 4 images (cat, dog, extra, multi) + 2 audio (podcast, multi) = 6.
	if len(resp.Results) != 6 {
		t.Fatalf("results = %#v", resp.Results)
	}

	cat := findMediaResult(t, resp.Results, "https://example.com/cat", MediaImage)
	if len(cat.Sources) != 2 || cat.Sources[0] != "alpha" || cat.Sources[1] != "beta" {
		t.Fatalf("cat sources = %#v", cat.Sources)
	}
	if cat.Title != "Cat" || cat.Creator != "Alice" || cat.LicenseRaw != "CC BY 4.0" {
		t.Fatalf("cat merged fields = %#v", cat)
	}
	if cat.LicenseKind != LicenseCCBY {
		t.Fatalf("cat licenseKind = %q", cat.LicenseKind)
	}
	if cat.Width != 800 || cat.Height != 600 {
		t.Fatalf("cat dims = %dx%d", cat.Width, cat.Height)
	}
	if cat.MediaURL != "https://cdn.example/cat.jpg" {
		t.Fatalf("cat mediaURL = %q", cat.MediaURL)
	}
	if cat.Score != 1.0 {
		t.Fatalf("cat score = %v, want 1.0", cat.Score)
	}
	if !strings.Contains(cat.Attribution, "by Alice") || !strings.Contains(cat.Attribution, "License: CC BY 4.0") {
		t.Fatalf("cat attribution = %q", cat.Attribution)
	}

	// beta's empty creator did not overwrite alpha's; alpha's values win in
	// source order for every non-empty field.
	if cat.Creator != "Alice" {
		t.Fatalf("cat creator = %q", cat.Creator)
	}

	podcast := findMediaResult(t, resp.Results, "https://example.com/podcast", MediaAudio)
	if len(podcast.Sources) != 2 || podcast.DurationSeconds != 125.5 || podcast.Score != 1.0 {
		t.Fatalf("podcast = %#v", podcast)
	}

	// The same page URL under two kinds stays two results.
	findMediaResult(t, resp.Results, "https://example.com/multi", MediaImage)
	findMediaResult(t, resp.Results, "https://example.com/multi", MediaAudio)
	multiCount := 0
	for _, r := range resp.Results {
		if r.PageURL == "https://example.com/multi" {
			multiCount++
		}
	}
	if multiCount != 2 {
		t.Fatalf("same-URL image/audio fused into %d results", multiCount)
	}

	// All images precede all audio (kind order from the sources).
	for i, r := range resp.Results {
		want := MediaImage
		if i >= 4 {
			want = MediaAudio
		}
		if r.Kind != want {
			t.Fatalf("result %d kind = %q, want %q", i, r.Kind, want)
		}
	}
}

func TestSearchMediaPartialFailure(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("good", []MediaKind{MediaImage}, []mediaSourceResult{
			{kind: MediaImage, title: "OK", pageURL: "https://example.com/ok", rank: 1},
		}),
		mediaSourceFail("bad", []MediaKind{MediaImage}, "boom"),
	}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || len(resp.Errors) != 1 || resp.Errors[0].Source != "bad" {
		t.Fatalf("resp = %#v", resp)
	}
}

func TestSearchMediaAllSourcesFail(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceFail("a", []MediaKind{MediaImage}, "a fail"),
		mediaSourceFail("b", []MediaKind{MediaImage}, "b fail"),
	}, Config{})
	_, err := s.SearchMedia(context.Background(), "test", MediaOptions{})
	var searchErr *SearchError
	if !errors.As(err, &searchErr) {
		t.Fatalf("err = %v", err)
	}
	if len(searchErr.Failures) != 2 || searchErr.Failures[0].Source != "a" || searchErr.Failures[1].Source != "b" {
		t.Fatalf("failures = %#v", searchErr.Failures)
	}
}

func TestSearchMediaUnknownSourceWarnsAndRuns(t *testing.T) {
	called := false
	alpha := fakeMediaSource{
		nameValue:  "alpha",
		kindsValue: []MediaKind{MediaImage},
		searchFn: func(context.Context, *fetcher, string, []MediaKind, int, int) ([]mediaSourceResult, error) {
			called = true
			return []mediaSourceResult{{kind: MediaImage, title: "A", pageURL: "https://example.com/a", rank: 1}}, nil
		},
	}
	s := newSearcherWithMediaSources([]mediaSource{alpha}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{Sources: []string{" ALPHA ", "nope"}})
	if err != nil {
		t.Fatal(err)
	}
	if !called || len(resp.Results) != 1 {
		t.Fatalf("resp = %#v", resp)
	}
	if len(resp.Warnings) != 1 || !strings.Contains(resp.Warnings[0], `"nope"`) {
		t.Fatalf("warnings = %#v", resp.Warnings)
	}
}

// TestSearchMediaOnlyUnknownSources verifies a restriction to only unknown
// names falls back to all media sources with a warning, mirroring
// SearchWithOptions' default-source fallback.
func TestSearchMediaOnlyUnknownSources(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("alpha", []MediaKind{MediaImage}, []mediaSourceResult{
			{kind: MediaImage, title: "A", pageURL: "https://example.com/a", rank: 1},
		}),
		mediaSourceOK("beta", []MediaKind{MediaImage}, []mediaSourceResult{
			{kind: MediaImage, title: "B", pageURL: "https://example.com/b", rank: 1},
		}),
	}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{Sources: []string{"nope"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 || len(resp.Warnings) != 1 {
		t.Fatalf("resp = %#v", resp)
	}
}

func TestSearchMediaLimitPerKind(t *testing.T) {
	var gotLimit int
	alpha := fakeMediaSource{
		nameValue:  "alpha",
		kindsValue: []MediaKind{MediaImage, MediaAudio},
		searchFn: func(_ context.Context, _ *fetcher, _ string, _ []MediaKind, limit, _ int) ([]mediaSourceResult, error) {
			gotLimit = limit
			return []mediaSourceResult{
				{kind: MediaImage, title: "I1", pageURL: "https://example.com/i1", rank: 1},
				{kind: MediaImage, title: "I2", pageURL: "https://example.com/i2", rank: 2},
				{kind: MediaAudio, title: "A1", pageURL: "https://example.com/a1", rank: 1},
				{kind: MediaAudio, title: "A2", pageURL: "https://example.com/a2", rank: 2},
			}, nil
		},
	}
	s := newSearcherWithMediaSources([]mediaSource{alpha}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if gotLimit != 1 {
		t.Fatalf("source limit = %d", gotLimit)
	}
	images, audio := 0, 0
	for _, r := range resp.Results {
		switch r.Kind {
		case MediaImage:
			images++
		case MediaAudio:
			audio++
		}
	}
	if images != 1 || audio != 1 || len(resp.Results) != 2 {
		t.Fatalf("results = %#v", resp.Results)
	}
}

// TestSearchMediaPageNormalization verifies Page <= 0 reaches sources as
// page 1 while a positive page passes through unchanged.
func TestSearchMediaPageNormalization(t *testing.T) {
	for _, tc := range []struct {
		page int
		want int
	}{
		{0, 1},
		{-3, 1},
		{4, 4},
	} {
		var gotPage int
		src := fakeMediaSource{
			nameValue:  "alpha",
			kindsValue: []MediaKind{MediaImage},
			searchFn: func(_ context.Context, _ *fetcher, _ string, _ []MediaKind, _, page int) ([]mediaSourceResult, error) {
				gotPage = page
				return nil, nil
			},
		}
		s := newSearcherWithMediaSources([]mediaSource{src}, Config{})
		if _, err := s.SearchMedia(context.Background(), "x", MediaOptions{Page: tc.page}); err != nil {
			t.Fatal(err)
		}
		if gotPage != tc.want {
			t.Fatalf("Page %d: source page = %d, want %d", tc.page, gotPage, tc.want)
		}
	}
}

// TestSearchMediaKindsFilter verifies opts.Kinds restricts both the fused
// output and the kinds handed to each source; a source supporting none of
// the requested kinds is not called at all.
func TestSearchMediaKindsFilter(t *testing.T) {
	var alphaKinds, betaCalled []MediaKind
	var betaCalledFlag bool
	alpha := fakeMediaSource{
		nameValue:  "alpha",
		kindsValue: []MediaKind{MediaImage, MediaAudio},
		searchFn: func(_ context.Context, _ *fetcher, _ string, kinds []MediaKind, _, _ int) ([]mediaSourceResult, error) {
			alphaKinds = kinds
			return []mediaSourceResult{
				{kind: MediaAudio, title: "A", pageURL: "https://example.com/a", rank: 1},
				{kind: MediaImage, title: "I", pageURL: "https://example.com/i", rank: 1},
			}, nil
		},
	}
	beta := fakeMediaSource{
		nameValue:  "beta",
		kindsValue: []MediaKind{MediaImage},
		searchFn: func(_ context.Context, _ *fetcher, _ string, kinds []MediaKind, _, _ int) ([]mediaSourceResult, error) {
			betaCalledFlag = true
			betaCalled = kinds
			return []mediaSourceResult{{kind: MediaImage, title: "B", pageURL: "https://example.com/b", rank: 1}}, nil
		},
	}
	s := newSearcherWithMediaSources([]mediaSource{alpha, beta}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{Kinds: []MediaKind{MediaAudio}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Kind != MediaAudio {
		t.Fatalf("results = %#v", resp.Results)
	}
	if len(alphaKinds) != 1 || alphaKinds[0] != MediaAudio {
		t.Fatalf("alpha kinds = %#v", alphaKinds)
	}
	if betaCalledFlag {
		t.Fatalf("beta called with kinds %#v", betaCalled)
	}
}

// TestSearchMediaUnsupportedKind verifies a requested kind no selected
// source supports produces a warning and an empty result set, not an error.
func TestSearchMediaUnsupportedKind(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("alpha", []MediaKind{MediaImage}, []mediaSourceResult{
			{kind: MediaImage, title: "A", pageURL: "https://example.com/a", rank: 1},
		}),
	}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{Kinds: []MediaKind{MediaVideo}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 0 || len(resp.Warnings) != 1 {
		t.Fatalf("resp = %#v", resp)
	}
}

func TestSearchMediaRejectsEmptyQuery(t *testing.T) {
	s := New(Config{})
	if _, err := s.SearchMedia(context.Background(), "   ", MediaOptions{}); !errors.Is(err, ErrEmptyQuery) {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchMediaNilSearcher(t *testing.T) {
	var s *Searcher
	if _, err := s.SearchMedia(context.Background(), "x", MediaOptions{}); !errors.Is(err, ErrNilSearcher) {
		t.Fatalf("err = %v", err)
	}
}

// TestSearchMediaDropsUnsafeResults verifies results with an empty title or
// an unsafe page URL never reach the fused output.
func TestSearchMediaDropsUnsafeResults(t *testing.T) {
	s := newSearcherWithMediaSources([]mediaSource{
		mediaSourceOK("alpha", []MediaKind{MediaImage}, []mediaSourceResult{
			{kind: MediaImage, title: "", pageURL: "https://example.com/notitle", rank: 1},
			{kind: MediaImage, title: "Bad", pageURL: "javascript:alert(1)", rank: 2},
			{kind: MediaImage, title: "Good", pageURL: "https://example.com/good", rank: 3},
		}),
	}, Config{})
	resp, err := s.SearchMedia(context.Background(), "test", MediaOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Title != "Good" {
		t.Fatalf("results = %#v", resp.Results)
	}
}
