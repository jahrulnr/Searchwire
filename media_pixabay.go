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
	pixabayProvider       = "pixabay"
	pixabayImagesEndpoint = "https://pixabay.com/api/"
	pixabayVideosEndpoint = "https://pixabay.com/api/videos/"
	// pixabayLicenseRaw and pixabayLicenseURL are the provider's own licence
	// strings; Pixabay Content License is not a CC licence.
	pixabayLicenseRaw = "Pixabay Content License"
	pixabayLicenseURL = "https://pixabay.com/service/license-summary/"
	pixabayMinPerPage = 3
	pixabayMaxPerPage = 200
)

var pixabayEndpoints = map[MediaKind]string{
	MediaImage: pixabayImagesEndpoint,
	MediaVideo: pixabayVideosEndpoint,
}

// pixabaySource searches Pixabay's API for images and videos. The API key
// travels in the query string, so every HTTP error is redacted before it is
// returned.
type pixabaySource struct {
	apiKey string
}

func (pixabaySource) name() string { return pixabayProvider }

func (pixabaySource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaVideo}
}

func (s pixabaySource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	var results []mediaSourceResult
	for _, kind := range kinds {
		endpoint, ok := pixabayEndpoints[kind]
		if !ok {
			continue
		}
		items, err := pixabayQueryKind(ctx, f, s.apiKey, endpoint, kind, query, limit, page)
		if err != nil {
			return nil, err
		}
		results = append(results, items...)
	}
	return results, nil
}

func pixabayQueryKind(ctx context.Context, f *fetcher, apiKey, endpoint string, kind MediaKind, query string, limit, page int) ([]mediaSourceResult, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("pixabay: invalid endpoint %q: %w", endpoint, err)
	}
	perPage := max(limit, pixabayMinPerPage)
	if perPage > pixabayMaxPerPage {
		perPage = pixabayMaxPerPage
	}
	q := u.Query()
	q.Set("key", apiKey)
	q.Set("q", query)
	q.Set("per_page", strconv.Itoa(perPage))
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()

	body, err := mediaGetJSON(ctx, f, pixabayProvider, u.String())
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	results, err := parsePixabayResults(kind, body)
	if err != nil {
		return nil, err
	}
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

// pixabayHit covers both the image and video hit shapes; each endpoint only
// fills the fields relevant to its kind.
type pixabayHit struct {
	ID            int     `json:"id"`
	PageURL       string  `json:"pageURL"`
	Tags          string  `json:"tags"`
	PreviewURL    string  `json:"previewURL"`
	LargeImageURL string  `json:"largeImageURL"`
	ImageWidth    int     `json:"imageWidth"`
	ImageHeight   int     `json:"imageHeight"`
	Duration      float64 `json:"duration"`
	User          string  `json:"user"`
	Videos        struct {
		Medium struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"medium"`
	} `json:"videos"`
}

func parsePixabayResults(kind MediaKind, body []byte) ([]mediaSourceResult, error) {
	var resp struct {
		Hits  []pixabayHit `json:"hits"`
		Error any          `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("pixabay: decode response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("pixabay: %s", pixabayErrorText(resp.Error))
	}
	var results []mediaSourceResult
	for _, hit := range resp.Hits {
		pageURL := strings.TrimSpace(hit.PageURL)
		if pageURL == "" {
			continue
		}
		title := strings.TrimSpace(hit.Tags)
		result := mediaSourceResult{
			kind:       kind,
			pageURL:    pageURL,
			creator:    strings.TrimSpace(hit.User),
			licenseRaw: pixabayLicenseRaw,
			licenseURL: pixabayLicenseURL,
			rank:       len(results) + 1,
		}
		switch kind {
		case MediaImage:
			if title == "" {
				title = fmt.Sprintf("Pixabay image %d", hit.ID)
			}
			result.title = title
			result.thumbnailURL = strings.TrimSpace(hit.PreviewURL)
			result.mediaURL = strings.TrimSpace(hit.LargeImageURL)
			result.width = hit.ImageWidth
			result.height = hit.ImageHeight
		case MediaVideo:
			if title == "" {
				title = fmt.Sprintf("Pixabay video %d", hit.ID)
			}
			result.title = title
			result.mediaURL = strings.TrimSpace(hit.Videos.Medium.URL)
			result.width = hit.Videos.Medium.Width
			result.height = hit.Videos.Medium.Height
			result.durationSeconds = hit.Duration
		}
		results = append(results, result)
	}
	return results, nil
}

func pixabayErrorText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprint(v)
}
