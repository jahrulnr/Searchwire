package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
)

const (
	commonsProvider        = "commons"
	commonsAPIEndpoint     = "https://commons.wikimedia.org/w/api.php"
	commonsFileNamespace   = "6"
	commonsSearchBatchSize = 50
	commonsSearchLimitCap  = 50
	commonsSearchFactor    = 3
)

// commonsSource searches Wikimedia Commons for openly licensed images,
// audio, and video files (File: namespace) through the MediaWiki API.
type commonsSource struct{}

func (commonsSource) name() string { return commonsProvider }

func (commonsSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaAudio, MediaVideo}
}

func (commonsSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	titles, err := commonsSearchTitles(ctx, f, query, limit, page)
	if err != nil {
		return nil, err
	}
	if len(titles) == 0 {
		return nil, nil
	}
	pages, err := commonsFileInfo(ctx, f, titles)
	if err != nil {
		return nil, err
	}
	return buildCommonsResults(titles, pages, kinds, limit), nil
}

func commonsAPIURL() *url.URL {
	u, _ := url.Parse(commonsAPIEndpoint)
	return u
}

// commonsSearchTitles runs the File:-namespace search and returns the page
// titles in search order. Page 2 onward offsets by whole srlimit windows.
func commonsSearchTitles(ctx context.Context, f *fetcher, query string, limit, page int) ([]string, error) {
	srlimit := min(commonsSearchFactor*limit, commonsSearchLimitCap)
	u := commonsAPIURL()
	q := u.Query()
	q.Set("action", "query")
	q.Set("list", "search")
	q.Set("srsearch", query)
	q.Set("srnamespace", commonsFileNamespace)
	q.Set("srlimit", strconv.Itoa(srlimit))
	if page > 1 {
		q.Set("sroffset", strconv.Itoa((page-1)*srlimit))
	}
	q.Set("format", "json")
	u.RawQuery = q.Encode()

	body, err := mediaGetJSON(ctx, f, commonsProvider, u.String())
	if err != nil {
		return nil, err
	}
	return parseCommonsSearchTitles(body)
}

// commonsError is the MediaWiki API error envelope: the API answers HTTP
// 200 with {"error":{"code":...,"info":...}} for backend failures such as
// cirrussearch-too-busy-error, which must surface as a source error rather
// than an empty result.
type commonsError struct {
	Code string `json:"code"`
	Info string `json:"info"`
}

func (e commonsError) failure() error {
	code := strings.TrimSpace(e.Code)
	if code == "" {
		return nil
	}
	return fmt.Errorf("commons: %s: %s", code, strings.TrimSpace(e.Info))
}

func parseCommonsSearchTitles(body []byte) ([]string, error) {
	var resp struct {
		Error commonsError `json:"error"`
		Query struct {
			Search []struct {
				Title string `json:"title"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("commons: decode search response: %w", err)
	}
	if err := resp.Error.failure(); err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(resp.Query.Search))
	for _, hit := range resp.Query.Search {
		if title := strings.TrimSpace(hit.Title); title != "" {
			titles = append(titles, title)
		}
	}
	return titles, nil
}

// commonsFileInfo fetches imageinfo for the titles in batches of 50 and
// returns the pages keyed by their File: title.
func commonsFileInfo(ctx context.Context, f *fetcher, titles []string) (map[string]commonsPage, error) {
	pages := make(map[string]commonsPage)
	for start := 0; start < len(titles); start += commonsSearchBatchSize {
		batch := titles[start:min(start+commonsSearchBatchSize, len(titles))]
		u := commonsAPIURL()
		q := u.Query()
		q.Set("action", "query")
		q.Set("titles", strings.Join(batch, "|"))
		q.Set("prop", "imageinfo")
		q.Set("iiprop", "url|size|mime|mediatype|duration|extmetadata")
		q.Set("iiurlwidth", "640")
		q.Set("format", "json")
		u.RawQuery = q.Encode()

		body, err := mediaGetJSON(ctx, f, commonsProvider, u.String())
		if err != nil {
			return nil, err
		}
		batchPages, err := parseCommonsImageInfo(body)
		if err != nil {
			return nil, err
		}
		maps.Copy(pages, batchPages)
	}
	return pages, nil
}

type commonsPage struct {
	Title     string             `json:"title"`
	ImageInfo []commonsImageInfo `json:"imageinfo"`
}

type commonsImageInfo struct {
	DescriptionURL string                    `json:"descriptionurl"`
	URL            string                    `json:"url"`
	ThumbURL       string                    `json:"thumburl"`
	Width          int                       `json:"width"`
	Height         int                       `json:"height"`
	Duration       float64                   `json:"duration"`
	MediaType      string                    `json:"mediatype"`
	ExtMetadata    map[string]commonsExtMeta `json:"extmetadata"`
}

// commonsExtMeta holds one extmetadata entry. Value is any because the API
// returns strings for Artist/LicenseShortName/LicenseUrl but numbers for
// unrelated fields such as CommonsMetadataExtension.
type commonsExtMeta struct {
	Value any `json:"value"`
}

func parseCommonsImageInfo(body []byte) (map[string]commonsPage, error) {
	var resp struct {
		Error commonsError `json:"error"`
		Query struct {
			// Pages is keyed by pageid; re-key by title so callers can look
			// pages up in search order.
			Pages map[string]commonsPage `json:"pages"`
		} `json:"query"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("commons: decode imageinfo response: %w", err)
	}
	if err := resp.Error.failure(); err != nil {
		return nil, err
	}
	pages := make(map[string]commonsPage, len(resp.Query.Pages))
	for _, page := range resp.Query.Pages {
		if page.Title != "" {
			pages[page.Title] = page
		}
	}
	return pages, nil
}

func commonsMediaKind(mediaType string) (MediaKind, bool) {
	switch mediaType {
	case "BITMAP", "DRAWING":
		return MediaImage, true
	case "AUDIO":
		return MediaAudio, true
	case "VIDEO":
		return MediaVideo, true
	default:
		return "", false
	}
}

func commonsExtMetaValue(info commonsImageInfo, key string) string {
	meta, ok := info.ExtMetadata[key]
	if !ok {
		return ""
	}
	switch v := meta.Value.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

// buildCommonsResults walks the search titles in order, keeps the requested
// kinds up to limit per kind, and ranks each result by its position in the
// search response.
func buildCommonsResults(titles []string, pages map[string]commonsPage, kinds []MediaKind, limit int) []mediaSourceResult {
	wanted := make(map[MediaKind]bool, len(kinds))
	for _, kind := range kinds {
		wanted[kind] = true
	}
	kept := make(map[MediaKind]int, len(kinds))
	var results []mediaSourceResult
	for i, title := range titles {
		page, ok := pages[title]
		if !ok || len(page.ImageInfo) == 0 {
			continue
		}
		info := page.ImageInfo[0]
		kind, ok := commonsMediaKind(info.MediaType)
		if !ok || !wanted[kind] || kept[kind] >= limit {
			continue
		}
		pageURL := strings.TrimSpace(info.DescriptionURL)
		mediaURL := strings.TrimSpace(info.URL)
		if pageURL == "" || mediaURL == "" {
			continue
		}
		kept[kind]++
		var durationSeconds float64
		if kind == MediaAudio || kind == MediaVideo {
			durationSeconds = info.Duration
		}
		results = append(results, mediaSourceResult{
			kind:            kind,
			title:           strings.TrimPrefix(page.Title, "File:"),
			pageURL:         pageURL,
			mediaURL:        mediaURL,
			thumbnailURL:    strings.TrimSpace(info.ThumbURL),
			creator:         htmlText(commonsExtMetaValue(info, "Artist")),
			licenseRaw:      strings.TrimSpace(commonsExtMetaValue(info, "LicenseShortName")),
			licenseURL:      strings.TrimSpace(commonsExtMetaValue(info, "LicenseUrl")),
			width:           info.Width,
			height:          info.Height,
			durationSeconds: durationSeconds,
			rank:            i + 1,
		})
	}
	return results
}
