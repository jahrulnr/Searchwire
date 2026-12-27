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

// The other search types of Brave's Search plan. They share one credit
// balance with the web search in brave.go, so nothing here runs unless a call
// names the source. Access is not checked at startup: every Brave request is
// billed, so the check would cost money each time a server starts. A key
// whose plan lacks a type gets Brave's own error (OPTION_NOT_IN_PLAN or
// API_KEY_NOT_GRANTED) on the call that needs it.

const (
	braveNewsMaxCount   = 50
	braveVideoMaxCount  = 50
	braveVideoMaxPage   = 10
	braveImagesMaxCount = 200
)

// braveGet calls one Brave Search API endpoint. The key travels in a header,
// and errors are redacted in case a response echoes it.
func braveGet(ctx context.Context, f *fetcher, apiKey, path string, params url.Values) ([]byte, error) {
	endpoint := url.URL{Scheme: "https", Host: "api.search.brave.com", Path: path, RawQuery: params.Encode()}
	body, err := f.getWithHeaders(ctx, endpoint.String(), "application/json", []string{"application/json"}, map[string][]string{"X-Subscription-Token": {apiKey}})
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	return body, nil
}

// -------------------------------------------------------------------- News

type braveNewsSource struct{ apiKey string }

func (braveNewsSource) name() string         { return "bravenews" }
func (braveNewsSource) optIn() bool          { return true }
func (braveNewsSource) trustedRanking() bool { return true }

func (s braveNewsSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := braveGet(ctx, f, s.apiKey, "/res/v1/news/search", url.Values{
		"q":     {query},
		"count": {strconv.Itoa(min(limit, braveNewsMaxCount))},
	})
	if err != nil {
		return nil, err
	}
	return parseBraveNews(body, limit)
}

func parseBraveNews(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			Age         string `json:"age"`
			PageAge     string `json:"page_age"`
			MetaURL     struct {
				Hostname string `json:"hostname"`
			} `json:"meta_url"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse brave news response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Results)))
	for _, item := range payload.Results {
		if len(results) >= limit {
			break
		}
		link := strings.TrimSpace(item.URL)
		if !isSafeResultURL(link) {
			continue
		}
		// page_age is a timestamp, age is relative ("2 days ago").
		date := item.Age
		if len(item.PageAge) >= 10 {
			date = item.PageAge[:10]
		}
		results = append(results, sourceResult{
			title:   titleOrURL(item.Title, link),
			url:     link,
			snippet: bracketSnippet([]string{item.MetaURL.Hostname, date}, item.Description),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}

// -------------------------------------------------------- Images and videos

// braveMediaSource finds images and videos on the open web. Brave reports no
// licence for either, so every result has an unknown licence.
type braveMediaSource struct{ apiKey string }

func (braveMediaSource) name() string { return "brave" }
func (braveMediaSource) optIn() bool  { return true }

func (braveMediaSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaVideo}
}

// searchMedia makes one request per requested kind, and none for a page past
// the last one Brave serves.
func (s braveMediaSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	page = max(page, 1)
	var results []mediaSourceResult
	if first := (page - 1) * limit; slices.Contains(kinds, MediaImage) && first < braveImagesMaxCount {
		// Image search has no offset, so page N asks for N pages and keeps
		// the last one. A request costs the same whatever its count.
		body, err := braveGet(ctx, f, s.apiKey, "/res/v1/images/search", url.Values{
			"q":     {query},
			"count": {strconv.Itoa(min(limit*page, braveImagesMaxCount))},
		})
		if err != nil {
			return nil, err
		}
		images, err := parseBraveImages(body, limit, page)
		if err != nil {
			return nil, err
		}
		results = append(results, images...)
	}
	if slices.Contains(kinds, MediaVideo) && page <= braveVideoMaxPage {
		body, err := braveGet(ctx, f, s.apiKey, "/res/v1/videos/search", url.Values{
			"q":      {query},
			"count":  {strconv.Itoa(min(limit, braveVideoMaxCount))},
			"offset": {strconv.Itoa(page - 1)},
		})
		if err != nil {
			return nil, err
		}
		videos, err := parseBraveVideos(body, limit)
		if err != nil {
			return nil, err
		}
		results = append(results, videos...)
	}
	return results, nil
}

func parseBraveImages(body []byte, limit, page int) ([]mediaSourceResult, error) {
	var payload struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Thumbnail struct {
				Src string `json:"src"`
			} `json:"thumbnail"`
			Properties struct {
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"properties"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse brave images response: %w", err)
	}
	items := payload.Results
	items = items[min((page-1)*limit, len(items)):]
	results := make([]mediaSourceResult, 0, min(limit, len(items)))
	for _, item := range items {
		if len(results) >= limit {
			break
		}
		if !isSafeResultURL(item.URL) {
			continue
		}
		results = append(results, mediaSourceResult{
			kind:         MediaImage,
			title:        titleOrURL(item.Title, item.URL),
			pageURL:      item.URL,
			mediaURL:     safeURLOrEmpty(item.Properties.URL),
			thumbnailURL: safeURLOrEmpty(item.Thumbnail.Src),
			width:        item.Properties.Width,
			height:       item.Properties.Height,
			rank:         len(results) + 1,
		})
	}
	return results, nil
}

func parseBraveVideos(body []byte, limit int) ([]mediaSourceResult, error) {
	var payload struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Thumbnail struct {
				Src string `json:"src"`
			} `json:"thumbnail"`
			Video struct {
				Duration string `json:"duration"`
				Creator  string `json:"creator"`
			} `json:"video"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse brave videos response: %w", err)
	}
	results := make([]mediaSourceResult, 0, min(limit, len(payload.Results)))
	for _, item := range payload.Results {
		if len(results) >= limit {
			break
		}
		if !isSafeResultURL(item.URL) {
			continue
		}
		results = append(results, mediaSourceResult{
			kind:            MediaVideo,
			title:           titleOrURL(item.Title, item.URL),
			pageURL:         item.URL,
			thumbnailURL:    safeURLOrEmpty(item.Thumbnail.Src),
			creator:         collapseWhitespace(item.Video.Creator),
			durationSeconds: clockDurationSeconds(item.Video.Duration),
			rank:            len(results) + 1,
		})
	}
	return results, nil
}
