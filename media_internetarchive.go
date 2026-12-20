package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

const (
	internetArchiveProvider        = "internetarchive"
	internetArchiveEndpoint        = "https://archive.org/advancedsearch.php"
	internetArchiveMaxRows         = 50
	internetArchiveDetailsURL      = "https://archive.org/details/"
	internetArchiveImageURL        = "https://archive.org/services/img/"
	internetArchiveMetadataURL     = "https://archive.org/metadata/"
	internetArchiveDownloadURL     = "https://archive.org/download/"
	internetArchiveMetadataWorkers = 6
)

// internetArchiveFormatPreferences lists, per kind, the metadata file
// formats worth linking directly, best first. Matching is case-insensitive
// but exact, so "JPEG Thumb" never satisfies "JPEG".
var internetArchiveFormatPreferences = map[MediaKind][]string{
	MediaVideo: {"h.264", "MPEG4", "512Kb MPEG4", "Ogg Video", "WebM", "Matroska"},
	MediaAudio: {"VBR MP3", "MP3", "128Kbps MP3", "64Kbps MP3", "Ogg Vorbis", "Flac"},
	MediaImage: {"JPEG", "PNG", "GIF"},
}

// internetArchiveSource searches the Internet Archive's advancedsearch
// endpoint for openly licensed images, audio, and video. No key is needed.
type internetArchiveSource struct{}

func (internetArchiveSource) name() string { return internetArchiveProvider }

func (internetArchiveSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaAudio, MediaVideo}
}

func (internetArchiveSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	var mediaTypes []string
	for _, kind := range kinds {
		switch kind {
		case MediaImage:
			mediaTypes = append(mediaTypes, "image")
		case MediaAudio:
			mediaTypes = append(mediaTypes, "audio")
		case MediaVideo:
			mediaTypes = append(mediaTypes, "movies")
		}
	}
	if len(mediaTypes) == 0 {
		return nil, nil
	}

	u, err := url.Parse(internetArchiveEndpoint)
	if err != nil {
		return nil, fmt.Errorf("internetarchive: invalid endpoint %q: %w", internetArchiveEndpoint, err)
	}
	q := u.Query()
	q.Set("q", query+" AND mediatype:("+strings.Join(mediaTypes, " OR ")+")")
	for _, field := range []string{"identifier", "title", "creator", "licenseurl", "mediatype", "width", "height"} {
		q.Add("fl[]", field)
	}
	q.Set("rows", strconv.Itoa(min(limit, internetArchiveMaxRows)))
	q.Set("page", strconv.Itoa(page))
	q.Set("output", "json")
	u.RawQuery = q.Encode()

	body, err := mediaGetJSON(ctx, f, internetArchiveProvider, u.String())
	if err != nil {
		return nil, err
	}
	results, err := parseInternetArchiveResults(body)
	if err != nil {
		return nil, err
	}
	internetArchiveEnrichMedia(ctx, f, results)
	return results, nil
}

// internetArchiveEnrichMedia fills in what the search rows cannot carry:
// every result gets the item's thumbnail, and each mediaURL is resolved
// through one metadata request per item, at most
// internetArchiveMetadataWorkers in flight. Metadata failures are silent —
// a result keeps an empty mediaURL rather than failing the search.
func internetArchiveEnrichMedia(ctx context.Context, f *fetcher, results []mediaSourceResult) {
	if len(results) == 0 {
		return
	}
	sem := make(chan struct{}, internetArchiveMetadataWorkers)
	var wg sync.WaitGroup
	for i := range results {
		escaped := strings.TrimPrefix(results[i].pageURL, internetArchiveDetailsURL)
		if escaped == "" {
			continue
		}
		results[i].thumbnailURL = internetArchiveImageURL + escaped
		kind := results[i].kind
		wg.Add(1)
		go func(i int, escaped string, kind MediaKind) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if mediaURL := internetArchiveMediaURL(ctx, f, escaped, kind); mediaURL != "" {
				results[i].mediaURL = mediaURL
			}
		}(i, escaped, kind)
	}
	wg.Wait()
}

// internetArchiveMediaURL asks the item's metadata endpoint for its files
// and returns the download URL of the best file for kind, or "" when the
// request fails or no file's format is in the kind's preference list.
func internetArchiveMediaURL(ctx context.Context, f *fetcher, escapedID string, kind MediaKind) string {
	body, err := mediaGetJSON(ctx, f, internetArchiveProvider, internetArchiveMetadataURL+escapedID)
	if err != nil {
		return ""
	}
	var resp struct {
		Files []struct {
			Name   string `json:"name"`
			Format string `json:"format"`
			Source string `json:"source"`
		} `json:"files"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return ""
	}
	for _, format := range internetArchiveFormatPreferences[kind] {
		for _, file := range resp.Files {
			if file.Name != "" && strings.EqualFold(file.Format, format) {
				return internetArchiveDownloadURL + escapedID + "/" + internetArchiveEscapePath(file.Name)
			}
		}
	}
	return ""
}

// internetArchiveEscapePath escapes each /-separated segment of a metadata
// file name for use in a download URL.
func internetArchiveEscapePath(name string) string {
	segments := strings.Split(name, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}
	return strings.Join(segments, "/")
}

// internetArchiveDoc is one advancedsearch doc. Creator may be a string or
// an array of strings; Width and Height are metadata values that may be
// absent, numeric, or numeric strings.
type internetArchiveDoc struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Creator    any    `json:"creator"`
	LicenseURL string `json:"licenseurl"`
	MediaType  string `json:"mediatype"`
	Width      any    `json:"width"`
	Height     any    `json:"height"`
}

func parseInternetArchiveResults(body []byte) ([]mediaSourceResult, error) {
	var resp struct {
		Response *struct {
			Docs []internetArchiveDoc `json:"docs"`
		} `json:"response"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("internetarchive: decode response: %w", err)
	}
	if resp.Response == nil {
		if resp.Error != nil {
			return nil, fmt.Errorf("internetarchive: %s", internetArchiveErrorText(resp.Error))
		}
		return nil, nil
	}
	var results []mediaSourceResult
	for _, doc := range resp.Response.Docs {
		kind, ok := internetArchiveKind(doc.MediaType)
		if !ok {
			continue
		}
		identifier := strings.TrimSpace(doc.Identifier)
		title := strings.TrimSpace(doc.Title)
		if identifier == "" || title == "" {
			continue
		}
		escaped := url.PathEscape(identifier)
		result := mediaSourceResult{
			kind:       kind,
			title:      title,
			pageURL:    internetArchiveDetailsURL + escaped,
			creator:    internetArchiveCreator(doc.Creator),
			licenseRaw: internetArchiveLicenseRaw(doc.LicenseURL),
			licenseURL: strings.TrimSpace(doc.LicenseURL),
			width:      internetArchiveDocInt(doc.Width),
			height:     internetArchiveDocInt(doc.Height),
			rank:       len(results) + 1,
		}
		if kind == MediaImage {
			result.thumbnailURL = internetArchiveImageURL + escaped
		}
		results = append(results, result)
	}
	return results, nil
}

func internetArchiveKind(mediatype string) (MediaKind, bool) {
	switch strings.TrimSpace(mediatype) {
	case "image":
		return MediaImage, true
	case "audio":
		return MediaAudio, true
	case "movies":
		return MediaVideo, true
	default:
		return "", false
	}
}

func internetArchiveCreator(v any) string {
	switch c := v.(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, e := range c {
			if s, ok := e.(string); ok {
				if s = strings.TrimSpace(s); s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, ", ")
	default:
		return ""
	}
}

func internetArchiveDocInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return 0
}

func internetArchiveErrorText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprint(v)
}

// internetArchiveLicenseRaw renders the CC licence code and version from a
// licenseurl, or returns the URL unchanged when it is not a recognised CC
// licence.
func internetArchiveLicenseRaw(licenseURL string) string {
	raw := strings.TrimSpace(licenseURL)
	if raw == "" {
		return ""
	}
	switch raw {
	case "https://creativecommons.org/publicdomain/zero/1.0/":
		return "cc0 1.0"
	case "https://creativecommons.org/publicdomain/mark/1.0/":
		return "pdm"
	}
	const prefix = "https://creativecommons.org/licenses/"
	if rest, ok := strings.CutPrefix(raw, prefix); ok && strings.HasSuffix(rest, "/") {
		parts := strings.Split(rest, "/")
		if len(parts) == 3 && internetArchiveCCCode(parts[0]) && internetArchiveVersion(parts[1]) {
			return parts[0] + " " + parts[1]
		}
	}
	return raw
}

func internetArchiveCCCode(code string) bool {
	switch code {
	case "by", "by-sa", "by-nc", "by-nd", "by-nc-sa", "by-nc-nd":
		return true
	}
	return false
}

func internetArchiveVersion(v string) bool {
	digits := false
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9':
			digits = true
		case r == '.':
		default:
			return false
		}
	}
	return digits
}
