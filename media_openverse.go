package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

const (
	openverseProvider       = "openverse"
	openverseImagesEndpoint = "https://api.openverse.org/v1/images/"
	openverseAudioEndpoint  = "https://api.openverse.org/v1/audio/"
	// openverseMaxPageSize is the largest page_size the anonymous API accepts.
	openverseMaxPageSize = 20
)

var openverseEndpoints = map[MediaKind]string{
	MediaImage: openverseImagesEndpoint,
	MediaAudio: openverseAudioEndpoint,
}

// openverseSource searches Openverse's anonymous API for openly licensed
// images and audio. No token is used; its auth flow is not verified yet.
type openverseSource struct{}

func (openverseSource) name() string { return openverseProvider }

func (openverseSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaAudio}
}

func (openverseSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	var results []mediaSourceResult
	for _, kind := range kinds {
		endpoint, ok := openverseEndpoints[kind]
		if !ok {
			continue
		}
		items, err := openverseQueryKind(ctx, f, endpoint, kind, query, limit, page)
		if err != nil {
			return nil, err
		}
		results = append(results, items...)
	}
	return results, nil
}

func openverseQueryKind(ctx context.Context, f *fetcher, endpoint string, kind MediaKind, query string, limit, page int) ([]mediaSourceResult, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("openverse: invalid endpoint %q: %w", endpoint, err)
	}
	pageSize := min(limit, openverseMaxPageSize)
	q := u.Query()
	q.Set("q", query)
	q.Set("page_size", strconv.Itoa(pageSize))
	q.Set("page", strconv.Itoa(page))
	// Freesound is excluded on the audio endpoint only: its API terms allow
	// non-commercial use only, and freesound is not an image source, so the
	// images endpoint rejects the parameter with HTTP 400. The client-side
	// source check in parseOpenverseResults is the fallback if the
	// parameter is ignored.
	if kind == MediaAudio {
		q.Set("excluded_source", "freesound")
	}
	u.RawQuery = q.Encode()

	body, err := mediaGetJSON(ctx, f, openverseProvider, u.String())
	if err != nil {
		return nil, err
	}
	return parseOpenverseResults(kind, body)
}

type openverseResponse struct {
	Results []openverseItem `json:"results"`
}

type openverseItem struct {
	Title             string  `json:"title"`
	ForeignLandingURL string  `json:"foreign_landing_url"`
	Source            string  `json:"source"`
	URL               string  `json:"url"`
	Thumbnail         string  `json:"thumbnail"`
	Creator           string  `json:"creator"`
	License           string  `json:"license"`
	LicenseVersion    string  `json:"license_version"`
	LicenseURL        string  `json:"license_url"`
	Width             int     `json:"width"`
	Height            int     `json:"height"`
	Duration          float64 `json:"duration"`
}

// parseOpenverseResults maps one endpoint's results array to media hits.
// rank is the item's 1-based position in the response, including skipped
// items, so provider ordering is preserved.
func parseOpenverseResults(kind MediaKind, body []byte) ([]mediaSourceResult, error) {
	var resp openverseResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("openverse: decode response: %w", err)
	}
	results := make([]mediaSourceResult, 0, len(resp.Results))
	for i, item := range resp.Results {
		pageURL := strings.TrimSpace(item.ForeignLandingURL)
		if pageURL == "" || strings.EqualFold(strings.TrimSpace(item.Source), "freesound") {
			continue
		}
		result := mediaSourceResult{
			kind:         kind,
			title:        strings.TrimSpace(item.Title),
			pageURL:      pageURL,
			mediaURL:     strings.TrimSpace(item.URL),
			thumbnailURL: strings.TrimSpace(item.Thumbnail),
			creator:      strings.TrimSpace(item.Creator),
			licenseRaw:   strings.TrimSpace(item.License + " " + item.LicenseVersion),
			licenseURL:   strings.TrimSpace(item.LicenseURL),
			width:        item.Width,
			height:       item.Height,
			rank:         i + 1,
		}
		if kind == MediaAudio {
			result.durationSeconds = item.Duration / 1000
		}
		results = append(results, result)
	}
	return results, nil
}
