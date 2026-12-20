package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	pexelsProvider       = "pexels"
	pexelsPhotosEndpoint = "https://api.pexels.com/v1/search"
	pexelsVideosEndpoint = "https://api.pexels.com/v1/videos/search"
	// pexelsLicenseRaw and pexelsLicenseURL are the provider's own licence
	// strings; the Pexels License is not a CC licence.
	pexelsLicenseRaw = "Pexels License"
	pexelsLicenseURL = "https://www.pexels.com/license/"
	pexelsMaxPerPage = 80
)

var pexelsEndpoints = map[MediaKind]string{
	MediaImage: pexelsPhotosEndpoint,
	MediaVideo: pexelsVideosEndpoint,
}

// pexelsSource searches the Pexels API for photos and videos. The API key is
// sent raw in the Authorization header.
type pexelsSource struct {
	apiKey string
}

func (pexelsSource) name() string { return pexelsProvider }

func (pexelsSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaVideo}
}

func (s pexelsSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	var results []mediaSourceResult
	for _, kind := range kinds {
		endpoint, ok := pexelsEndpoints[kind]
		if !ok {
			continue
		}
		items, err := pexelsQueryKind(ctx, f, s.apiKey, endpoint, kind, query, limit, page)
		if err != nil {
			return nil, err
		}
		results = append(results, items...)
	}
	return results, nil
}

func pexelsQueryKind(ctx context.Context, f *fetcher, apiKey, endpoint string, kind MediaKind, query string, limit, page int) ([]mediaSourceResult, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("pexels: invalid endpoint %q: %w", endpoint, err)
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("per_page", strconv.Itoa(min(limit, pexelsMaxPerPage)))
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()

	headers := http.Header{"Authorization": []string{apiKey}}
	body, err := mediaGetJSONWithHeaders(ctx, f, pexelsProvider, u.String(), headers)
	if err != nil {
		return nil, fmt.Errorf("pexels: %w", redactErrorSecret(err, apiKey))
	}
	return parsePexelsResults(kind, body)
}

type pexelsPhoto struct {
	ID           int    `json:"id"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	URL          string `json:"url"`
	Alt          string `json:"alt"`
	Photographer string `json:"photographer"`
	Src          struct {
		Medium   string `json:"medium"`
		Original string `json:"original"`
	} `json:"src"`
}

type pexelsVideoFile struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Link   string `json:"link"`
}

type pexelsVideo struct {
	ID       int     `json:"id"`
	URL      string  `json:"url"`
	Image    string  `json:"image"`
	Duration float64 `json:"duration"`
	User     struct {
		Name string `json:"name"`
	} `json:"user"`
	VideoFiles []pexelsVideoFile `json:"video_files"`
}

func parsePexelsResults(kind MediaKind, body []byte) ([]mediaSourceResult, error) {
	if kind == MediaImage {
		var resp struct {
			Photos []pexelsPhoto `json:"photos"`
			Error  any           `json:"error"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("pexels: decode response: %w", err)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("pexels: %s", pexelsErrorText(resp.Error))
		}
		var results []mediaSourceResult
		for _, photo := range resp.Photos {
			pageURL := strings.TrimSpace(photo.URL)
			if pageURL == "" {
				continue
			}
			title := strings.TrimSpace(photo.Alt)
			if title == "" {
				title = fmt.Sprintf("Pexels photo %d", photo.ID)
			}
			results = append(results, mediaSourceResult{
				kind:         MediaImage,
				title:        title,
				pageURL:      pageURL,
				thumbnailURL: strings.TrimSpace(photo.Src.Medium),
				mediaURL:     strings.TrimSpace(photo.Src.Original),
				creator:      strings.TrimSpace(photo.Photographer),
				licenseRaw:   pexelsLicenseRaw,
				licenseURL:   pexelsLicenseURL,
				width:        photo.Width,
				height:       photo.Height,
				rank:         len(results) + 1,
			})
		}
		return results, nil
	}

	var resp struct {
		Videos []pexelsVideo `json:"videos"`
		Error  any           `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("pexels: decode response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("pexels: %s", pexelsErrorText(resp.Error))
	}
	var results []mediaSourceResult
	for _, video := range resp.Videos {
		pageURL := strings.TrimSpace(video.URL)
		if pageURL == "" {
			continue
		}
		best := -1
		for i, file := range video.VideoFiles {
			if best < 0 || file.Width > video.VideoFiles[best].Width {
				best = i
			}
		}
		result := mediaSourceResult{
			kind:            MediaVideo,
			title:           fmt.Sprintf("Pexels video %d", video.ID),
			pageURL:         pageURL,
			thumbnailURL:    strings.TrimSpace(video.Image),
			creator:         strings.TrimSpace(video.User.Name),
			licenseRaw:      pexelsLicenseRaw,
			licenseURL:      pexelsLicenseURL,
			durationSeconds: video.Duration,
			rank:            len(results) + 1,
		}
		if best >= 0 {
			result.mediaURL = strings.TrimSpace(video.VideoFiles[best].Link)
			result.width = video.VideoFiles[best].Width
			result.height = video.VideoFiles[best].Height
		}
		results = append(results, result)
	}
	return results, nil
}

func pexelsErrorText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprint(v)
}
