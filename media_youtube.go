package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	youtubeProvider       = "youtube"
	youtubeSearchEndpoint = "https://www.googleapis.com/youtube/v3/search"
	youtubeVideosEndpoint = "https://www.googleapis.com/youtube/v3/videos"
	// youtubeMaxResults is the largest maxResults the search endpoint accepts.
	youtubeMaxResults = 50
	// youtubeTermsURL is the licence page for YouTube's standard licence.
	youtubeTermsURL = "https://www.youtube.com/t/terms"
)

// youtubeSource searches the YouTube Data API v3 for video references: a
// link to the video page and a thumbnail, never the video file itself. The
// API key travels in the query string, so every HTTP error is redacted
// before it is returned.
type youtubeSource struct {
	apiKey string
}

func (youtubeSource) name() string { return youtubeProvider }

func (youtubeSource) kinds() []MediaKind {
	return []MediaKind{MediaVideo}
}

func (s youtubeSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	if slices.Contains(kinds, MediaVideo) {
		return youtubeSearchVideos(ctx, f, s.apiKey, query, limit, page)
	}
	return nil, nil
}

// youtubeSearchVideos runs the two-call contract: search.list for the
// snippet fields, then videos.list for status and contentDetails of the
// returned ids. A failure of either call is one source error. YouTube has
// no numeric pages, so page N asks for limit*N items and drops the first
// (page-1)*limit of them.
func youtubeSearchVideos(ctx context.Context, f *fetcher, apiKey, query string, limit, page int) ([]mediaSourceResult, error) {
	maxResults := max(limit*page, 1)
	if maxResults > youtubeMaxResults {
		maxResults = youtubeMaxResults
	}

	searchURL, err := url.Parse(youtubeSearchEndpoint)
	if err != nil {
		return nil, fmt.Errorf("youtube: invalid endpoint %q: %w", youtubeSearchEndpoint, err)
	}
	q := searchURL.Query()
	q.Set("part", "snippet")
	q.Set("type", "video")
	q.Set("q", query)
	q.Set("maxResults", strconv.Itoa(maxResults))
	q.Set("videoLicense", "any")
	q.Set("key", apiKey)
	searchURL.RawQuery = q.Encode()

	body, err := mediaGetJSON(ctx, f, youtubeProvider, searchURL.String())
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	items, err := parseYouTubeSearchItems(body)
	if err != nil {
		return nil, err
	}
	drop := (page - 1) * limit
	if drop > 0 {
		if drop >= len(items) {
			return nil, nil
		}
		items = items[drop:]
	}
	if len(items) == 0 {
		return nil, nil
	}

	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.id)
	}

	videosURL, err := url.Parse(youtubeVideosEndpoint)
	if err != nil {
		return nil, fmt.Errorf("youtube: invalid endpoint %q: %w", youtubeVideosEndpoint, err)
	}
	q = videosURL.Query()
	q.Set("part", "status,contentDetails")
	q.Set("id", strings.Join(ids, ","))
	q.Set("key", apiKey)
	videosURL.RawQuery = q.Encode()

	body, err = mediaGetJSON(ctx, f, youtubeProvider, videosURL.String())
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	details, err := parseYouTubeVideoDetails(body)
	if err != nil {
		return nil, err
	}

	var results []mediaSourceResult
	for _, item := range items {
		detail, ok := details[item.id]
		if !ok {
			continue
		}
		licenseRaw, licenseURL := youtubeLicense(detail.license)
		results = append(results, mediaSourceResult{
			kind:            MediaVideo,
			title:           item.title,
			pageURL:         "https://www.youtube.com/watch?v=" + item.id,
			thumbnailURL:    item.thumbnailURL,
			creator:         item.channelTitle,
			licenseRaw:      licenseRaw,
			licenseURL:      licenseURL,
			durationSeconds: youtubeDurationSeconds(detail.duration),
			rank:            len(results) + 1,
		})
	}
	return results, nil
}

// youtubeSearchItem is one search.list item: the id and the snippet fields
// the result needs.
type youtubeSearchItem struct {
	id           string
	title        string
	channelTitle string
	thumbnailURL string
}

// parseYouTubeSearchItems maps a search.list response to items in response
// order. Items without a videoId are skipped.
func parseYouTubeSearchItems(body []byte) ([]youtubeSearchItem, error) {
	var resp struct {
		Items []struct {
			ID struct {
				VideoID string `json:"videoId"`
			} `json:"id"`
			Snippet struct {
				Title        string `json:"title"`
				ChannelTitle string `json:"channelTitle"`
				Thumbnails   struct {
					Medium struct {
						URL string `json:"url"`
					} `json:"medium"`
				} `json:"thumbnails"`
			} `json:"snippet"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("youtube: decode search response: %w", err)
	}
	items := make([]youtubeSearchItem, 0, len(resp.Items))
	for _, item := range resp.Items {
		id := strings.TrimSpace(item.ID.VideoID)
		if id == "" {
			continue
		}
		items = append(items, youtubeSearchItem{
			id:           id,
			title:        strings.TrimSpace(item.Snippet.Title),
			channelTitle: strings.TrimSpace(item.Snippet.ChannelTitle),
			thumbnailURL: strings.TrimSpace(item.Snippet.Thumbnails.Medium.URL),
		})
	}
	return items, nil
}

// youtubeVideoDetail is the videos.list slice the adapter reads: the
// licence flag and the ISO 8601 duration.
type youtubeVideoDetail struct {
	license  string
	duration string
}

// parseYouTubeVideoDetails maps a videos.list response to details keyed by
// video id. Items without an id are skipped.
func parseYouTubeVideoDetails(body []byte) (map[string]youtubeVideoDetail, error) {
	var resp struct {
		Items []struct {
			ID     string `json:"id"`
			Status struct {
				License string `json:"license"`
			} `json:"status"`
			ContentDetails struct {
				Duration string `json:"duration"`
			} `json:"contentDetails"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("youtube: decode videos response: %w", err)
	}
	details := make(map[string]youtubeVideoDetail, len(resp.Items))
	for _, item := range resp.Items {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		details[id] = youtubeVideoDetail{
			license:  strings.TrimSpace(item.Status.License),
			duration: strings.TrimSpace(item.ContentDetails.Duration),
		}
	}
	return details, nil
}

// youtubeLicense renders the provider's licence flag as the raw licence
// string and its URL. status.license is "youtube" or "creativeCommon"; the
// Creative Commons version behind YouTube's CC option is not stated in the
// API docs, so the raw string is "CC BY" with no version. Any other or
// missing value yields no licence.
func youtubeLicense(license string) (raw, url string) {
	switch license {
	case "creativeCommon":
		return "CC BY", ""
	case "youtube":
		return "YouTube Standard License", youtubeTermsURL
	default:
		return "", ""
	}
}

// youtubeDurationSeconds parses a contentDetails.duration of the form
// PT[nH][nM][nS] with integer parts, in canonical order. Any other form —
// including date forms such as P0D — gives 0.
func youtubeDurationSeconds(iso string) float64 {
	s := strings.TrimSpace(iso)
	if !strings.HasPrefix(s, "PT") {
		return 0
	}
	rest := s[len("PT"):]
	var total float64
	prevRank := -1
	for i := 0; i < len(rest); {
		j := i
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j == i || j >= len(rest) {
			return 0
		}
		n, err := strconv.Atoi(rest[i:j])
		if err != nil {
			return 0
		}
		var rank int
		var mult float64
		switch rest[j] {
		case 'H':
			rank, mult = 0, 3600
		case 'M':
			rank, mult = 1, 60
		case 'S':
			rank, mult = 2, 1
		default:
			return 0
		}
		if rank <= prevRank {
			return 0
		}
		prevRank = rank
		total += float64(n) * mult
		i = j + 1
	}
	return total
}
