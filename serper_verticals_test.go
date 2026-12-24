package searchwire

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

const serperTestKey = "serper_secret_test_key"

// serperClient serves every Serper search type from testdata and records the
// request body per path.
type serperClient struct {
	t      *testing.T
	mu     sync.Mutex
	bodies map[string]map[string]any
}

func (c *serperClient) Do(req *http.Request) (*http.Response, error) {
	if req.URL.Host != "google.serper.dev" {
		return jsonResponse(http.StatusNotFound, `{}`, nil), nil
	}
	if req.Method != http.MethodPost || req.Header.Get("X-API-KEY") != serperTestKey {
		c.t.Errorf("%s %s key = %q", req.Method, req.URL, req.Header.Get("X-API-KEY"))
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		c.t.Errorf("decode request: %v", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bodies == nil {
		c.bodies = make(map[string]map[string]any)
	}
	c.bodies[req.URL.Path] = body
	fixture := "serper-" + strings.TrimPrefix(req.URL.Path, "/") + ".json"
	if req.URL.Path == "/search" {
		fixture = "serper-results.json"
	}
	return jsonResponse(http.StatusOK, readFixtureString(c.t, fixture), nil), nil
}

func newSerperSearcher(t *testing.T) (*Searcher, *serperClient) {
	t.Helper()
	clearGoogleKeys(t)
	on := true
	client := &serperClient{t: t}
	return New(Config{HTTPClient: client, Serper: SerperConfig{Enabled: &on, APIKey: serperTestKey}}), client
}

// TestSerperDefaultsSpendOneCredit pins which Serper endpoints an ordinary
// search may call: only the web search that was there before.
func TestSerperDefaultsSpendOneCredit(t *testing.T) {
	s, client := newSerperSearcher(t)
	if _, err := s.Search(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if len(client.bodies) != 1 || client.bodies["/search"] == nil {
		t.Fatalf("search called %v", client.bodies)
	}
	client.bodies = nil
	_, _ = s.SearchMedia(context.Background(), "lion", MediaOptions{})
	_, _ = s.SearchMedia(context.Background(), "lion", MediaOptions{Sources: []string{"nope"}})
	if len(client.bodies) != 0 {
		t.Fatalf("default media search called %v", client.bodies)
	}
}

func TestSerperVerticalsNeedEnabled(t *testing.T) {
	clearGoogleKeys(t)
	t.Setenv("SERPER_API_KEY", serperTestKey)
	s := New(Config{})
	if slices.Contains(s.Sources(), "serpernews") || slices.Contains(mediaNames(s), "serper") {
		t.Fatalf("registered while disabled: %v %v", s.Sources(), mediaNames(s))
	}
	if _, err := s.SearchProducts(context.Background(), "shoes", LocalOptions{}); !errors.Is(err, ErrSerperUnavailable) {
		t.Fatalf("products err = %v", err)
	}
	if _, err := s.SearchPlaces(context.Background(), "coffee", LocalOptions{}); !errors.Is(err, ErrSerperUnavailable) {
		t.Fatalf("places err = %v", err)
	}
}

func TestSerperNews(t *testing.T) {
	s, client := newSerperSearcher(t)
	resp, err := s.SearchWithOptions(context.Background(), "go release", SearchOptions{Sources: []string{"serpernews"}, Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if body := client.bodies["/news"]; body["q"] != "go release" || body["num"] != 5.0 || len(client.bodies) != 1 {
		t.Fatalf("requests = %v", client.bodies)
	}
	if len(resp.Results) != 2 || resp.Results[0].Snippet != "[Example News · 2 weeks ago] The new release is out." {
		t.Fatalf("results = %#v", resp.Results)
	}
}

func TestSerperScholar(t *testing.T) {
	s, _ := newSerperSearcher(t)
	resp, err := s.SearchWithOptions(context.Background(), "paper", SearchOptions{Sources: []string{"serperscholar"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("results = %#v", resp.Results)
	}
	// The year is already part of publicationInfo in the first item only, and
	// a missing citedBy is unknown rather than zero.
	if got := resp.Results[0].Snippet; got != "[A Author, B Author - Journal of Examples, 2017 - example.org · 42 citations · open-access PDF: https://example.org/paper.pdf] We show things." {
		t.Errorf("first snippet = %q", got)
	}
	if got := resp.Results[1].Snippet; got != "[2020 · C Author - example.org] Short." {
		t.Errorf("second snippet = %q", got)
	}
}

func TestSerperMedia(t *testing.T) {
	s, client := newSerperSearcher(t)
	resp, err := s.SearchMedia(context.Background(), "lion", MediaOptions{Sources: []string{"serper"}, Limit: 5, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/images", "/videos"} {
		if body := client.bodies[path]; body["num"] != 5.0 || body["page"] != 2.0 {
			t.Errorf("%s body = %v", path, body)
		}
	}
	if len(resp.Results) != 4 {
		t.Fatalf("results = %#v", resp.Results)
	}
	image := resp.Results[0]
	if image.Kind != MediaImage || image.PageURL != "https://example.com/lion" || image.MediaURL != "https://example.com/lion.jpg" ||
		image.ThumbnailURL != "https://example.com/lion-t.jpg" || image.Width != 1200 || image.Height != 900 || image.LicenseKind != LicenseUnknown {
		t.Errorf("image = %#v", image)
	}
	if resp.Results[1].ThumbnailURL != "" {
		t.Errorf("inline thumbnail kept: %q", resp.Results[1].ThumbnailURL)
	}
	video := resp.Results[2]
	if video.Kind != MediaVideo || video.Creator != "Example Channel" || video.DurationSeconds != 8553 || video.MediaURL != "" {
		t.Errorf("video = %#v", video)
	}
}

func TestSerperMediaAsksOnlyForRequestedKind(t *testing.T) {
	s, client := newSerperSearcher(t)
	if _, err := s.SearchMedia(context.Background(), "lion", MediaOptions{Sources: []string{"serper"}, Kinds: []MediaKind{MediaVideo}}); err != nil {
		t.Fatal(err)
	}
	if len(client.bodies) != 1 || client.bodies["/videos"] == nil {
		t.Fatalf("requests = %v", client.bodies)
	}
}

func TestClockDurationSeconds(t *testing.T) {
	for clock, want := range map[string]float64{"0:09": 9, "12:34": 754, "2:22:33": 8553, "": 0, "34": 0, "1:2:3:4": 0, "1:99": 0, "a:10": 0, "LIVE": 0} {
		if got := clockDurationSeconds(clock); got != want {
			t.Errorf("clockDurationSeconds(%q) = %v, want %v", clock, got, want)
		}
	}
}

func TestSearchProducts(t *testing.T) {
	s, client := newSerperSearcher(t)
	resp, err := s.SearchProducts(context.Background(), " running shoes ", LocalOptions{Limit: 5, Country: "ID", Language: "id"})
	if err != nil {
		t.Fatal(err)
	}
	body := client.bodies["/shopping"]
	if body["q"] != "running shoes" || body["num"] != 5.0 || body["page"] != 1.0 || body["gl"] != "id" || body["hl"] != "id" {
		t.Fatalf("body = %v", body)
	}
	want := Product{
		Title: "Running shoes", URL: "https://example.com/shoes", Merchant: "Example Shop", Price: "$104.97",
		Delivery: "$8.00 shipping", Rating: 4.5, RatingCount: 1200, ImageURL: "https://example.com/shoes.jpg",
	}
	if len(resp.Results) != 2 || resp.Results[0] != want {
		t.Fatalf("results = %#v", resp.Results)
	}
}

func TestSearchPlaces(t *testing.T) {
	s, client := newSerperSearcher(t)
	resp, err := s.SearchPlaces(context.Background(), "stores", LocalOptions{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if body := client.bodies["/places"]; body["gl"] != nil || body["hl"] != nil {
		t.Fatalf("unset options were sent: %v", body)
	}
	if len(resp.Results) != 2 {
		t.Fatalf("results = %#v", resp.Results)
	}
	want := Place{
		Name: "Example Store", Address: "1 Example Ave, New York, NY", Category: "Clothing store", Phone: "+1 555-0100",
		Website: "https://example.com/store", Latitude: 40.75, Longitude: -73.98, Rating: 4.1, RatingCount: 1900,
		MapsURL: "https://www.google.com/maps/search/?api=1&query=Example+Store+1+Example+Ave%2C+New+York%2C+NY&query_place_id=ChIJexample",
	}
	if resp.Results[0] != want {
		t.Fatalf("first = %#v", resp.Results[0])
	}
	if second := resp.Results[1]; second.Category != "Cafe" || strings.Contains(second.MapsURL, "query_place_id") {
		t.Fatalf("second = %#v", second)
	}
}

func TestSerperLocalValidation(t *testing.T) {
	s, client := newSerperSearcher(t)
	if _, err := s.SearchProducts(context.Background(), "  ", LocalOptions{}); !errors.Is(err, ErrEmptyQuery) {
		t.Errorf("err = %v", err)
	}
	if _, err := (*Searcher)(nil).SearchPlaces(context.Background(), "x", LocalOptions{}); !errors.Is(err, ErrNilSearcher) {
		t.Errorf("err = %v", err)
	}
	if len(client.bodies) != 0 {
		t.Errorf("invalid input spent credits: %v", client.bodies)
	}
}

func TestSerperLocalTools(t *testing.T) {
	s, client := newSerperSearcher(t)
	defs := s.Tools()
	raw, err := findDef(t, defs, ToolSearchProducts).Run(context.Background(), json.RawMessage(`{"query":"shoes","limit":99,"country":"id"}`))
	if err != nil {
		t.Fatal(err)
	}
	if body := client.bodies["/shopping"]; body["num"] != 20.0 || body["gl"] != "id" {
		t.Errorf("body = %v", body)
	}
	if !strings.Contains(string(raw), `"price":"$104.97"`) || !strings.Contains(string(raw), `"merchant":"Example Shop"`) {
		t.Errorf("products = %s", raw)
	}
	raw, err = findDef(t, defs, ToolSearchPlaces).Run(context.Background(), json.RawMessage(`{"query":"coffee"}`))
	if err != nil {
		t.Fatal(err)
	}
	if client.bodies["/places"]["num"] != 10.0 || !strings.Contains(string(raw), `"mapsUrl":"https://www.google.com/maps/search/`) {
		t.Errorf("body = %v, places = %s", client.bodies["/places"], raw)
	}
}

func TestSerperToolErrorsRedactKey(t *testing.T) {
	clearGoogleKeys(t)
	on := true
	s := New(Config{
		HTTPClient: &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusForbidden, `{"message":"no credits for `+serperTestKey+`"}`, nil), nil
		})},
		Serper: SerperConfig{Enabled: &on, APIKey: serperTestKey},
	})
	_, err := findDef(t, s.Tools(), ToolSearchProducts).Run(context.Background(), json.RawMessage(`{"query":"shoes"}`))
	if err == nil || strings.Contains(err.Error(), serperTestKey) {
		t.Fatalf("err = %v", err)
	}
}

func TestToolsDescribeOptInSources(t *testing.T) {
	s, _ := newSerperSearcher(t)
	defs := s.Tools()
	search := findDef(t, defs, ToolSearch)
	if !strings.Contains(search.Description, "serpernews (recent news articles, spends paid credits)") {
		t.Errorf("search description = %s", search.Description)
	}
	media := findDef(t, defs, ToolSearchMedia)
	if !strings.Contains(string(media.InputSchema), "used only when named: serper") {
		t.Errorf("media schema = %s", media.InputSchema)
	}
}
