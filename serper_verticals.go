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

// The other search types behind a Serper key. They share one credit balance
// with the web search in serper.go, so nothing here runs unless a call names
// the source or uses SearchProducts / SearchPlaces.

// -------------------------------------------------------------------- News

type serperNewsSource struct{ apiKey string }

func (serperNewsSource) name() string         { return "serpernews" }
func (serperNewsSource) optIn() bool          { return true }
func (serperNewsSource) trustedRanking() bool { return true }

func (s serperNewsSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := serperPost(ctx, f, s.apiKey, "/news", map[string]any{"q": query, "num": limit})
	if err != nil {
		return nil, err
	}
	return parseSerperNews(body, limit)
}

func parseSerperNews(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		News []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
			Date    string `json:"date"`
			Source  string `json:"source"`
		} `json:"news"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper news response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.News)))
	for _, item := range payload.News {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		link := strings.TrimSpace(item.Link)
		if title == "" || !isSafeResultURL(link) {
			continue
		}
		results = append(results, sourceResult{
			title:   title,
			url:     link,
			snippet: bracketSnippet([]string{item.Source, item.Date}, item.Snippet),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}

// ----------------------------------------------------------------- Scholar

type serperScholarSource struct{ apiKey string }

func (serperScholarSource) name() string         { return "serperscholar" }
func (serperScholarSource) optIn() bool          { return true }
func (serperScholarSource) trustedRanking() bool { return true }

func (s serperScholarSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := serperPost(ctx, f, s.apiKey, "/scholar", map[string]any{"q": query, "num": limit})
	if err != nil {
		return nil, err
	}
	return parseSerperScholar(body, limit)
}

func parseSerperScholar(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Organic []struct {
			Title           string `json:"title"`
			Link            string `json:"link"`
			PublicationInfo string `json:"publicationInfo"`
			Snippet         string `json:"snippet"`
			Year            int    `json:"year"`
			CitedBy         *int   `json:"citedBy"`
			PDFURL          string `json:"pdfUrl"`
		} `json:"organic"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper scholar response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Organic)))
	for _, item := range payload.Organic {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		link := strings.TrimSpace(item.Link)
		if title == "" || !isSafeResultURL(link) {
			continue
		}
		// publicationInfo reads "authors - venue, year - host".
		meta := scholarlyMeta{venue: item.PublicationInfo, citations: -1}
		if !strings.Contains(item.PublicationInfo, strconv.Itoa(item.Year)) {
			meta.year = item.Year
		}
		if item.CitedBy != nil {
			meta.citations = *item.CitedBy
		}
		if pdf := strings.TrimSpace(item.PDFURL); isSafeResultURL(pdf) && pdf != link {
			meta.pdf = pdf
		}
		results = append(results, sourceResult{
			title:   title,
			url:     link,
			snippet: scholarlySnippet(meta, item.Snippet),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}

// -------------------------------------------------------- Images and videos

// serperMediaSource finds images and videos on the open web. Google reports
// no licence for either, so every result has an unknown licence.
type serperMediaSource struct{ apiKey string }

func (serperMediaSource) name() string { return "serper" }
func (serperMediaSource) optIn() bool  { return true }

func (serperMediaSource) kinds() []MediaKind {
	return []MediaKind{MediaImage, MediaVideo}
}

// searchMedia makes one request per requested kind.
func (s serperMediaSource) searchMedia(ctx context.Context, f *fetcher, query string, kinds []MediaKind, limit, page int) ([]mediaSourceResult, error) {
	params := map[string]any{"q": query, "num": limit, "page": max(page, 1)}
	var results []mediaSourceResult
	if slices.Contains(kinds, MediaImage) {
		body, err := serperPost(ctx, f, s.apiKey, "/images", params)
		if err != nil {
			return nil, err
		}
		images, err := parseSerperImages(body, limit)
		if err != nil {
			return nil, err
		}
		results = append(results, images...)
	}
	if slices.Contains(kinds, MediaVideo) {
		body, err := serperPost(ctx, f, s.apiKey, "/videos", params)
		if err != nil {
			return nil, err
		}
		videos, err := parseSerperVideos(body, limit)
		if err != nil {
			return nil, err
		}
		results = append(results, videos...)
	}
	return results, nil
}

func parseSerperImages(body []byte, limit int) ([]mediaSourceResult, error) {
	var payload struct {
		Images []struct {
			Title        string `json:"title"`
			ImageURL     string `json:"imageUrl"`
			ImageWidth   int    `json:"imageWidth"`
			ImageHeight  int    `json:"imageHeight"`
			ThumbnailURL string `json:"thumbnailUrl"`
			Link         string `json:"link"`
		} `json:"images"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper images response: %w", err)
	}
	results := make([]mediaSourceResult, 0, min(limit, len(payload.Images)))
	for _, item := range payload.Images {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		if title == "" || !isSafeResultURL(item.Link) {
			continue
		}
		results = append(results, mediaSourceResult{
			kind:         MediaImage,
			title:        title,
			pageURL:      item.Link,
			mediaURL:     safeURLOrEmpty(item.ImageURL),
			thumbnailURL: safeURLOrEmpty(item.ThumbnailURL),
			width:        item.ImageWidth,
			height:       item.ImageHeight,
			rank:         len(results) + 1,
		})
	}
	return results, nil
}

func parseSerperVideos(body []byte, limit int) ([]mediaSourceResult, error) {
	var payload struct {
		Videos []struct {
			Title    string `json:"title"`
			Link     string `json:"link"`
			ImageURL string `json:"imageUrl"`
			Duration string `json:"duration"`
			Channel  string `json:"channel"`
		} `json:"videos"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper videos response: %w", err)
	}
	results := make([]mediaSourceResult, 0, min(limit, len(payload.Videos)))
	for _, item := range payload.Videos {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		if title == "" || !isSafeResultURL(item.Link) {
			continue
		}
		results = append(results, mediaSourceResult{
			kind:            MediaVideo,
			title:           title,
			pageURL:         item.Link,
			thumbnailURL:    safeURLOrEmpty(item.ImageURL),
			creator:         collapseWhitespace(item.Channel),
			durationSeconds: clockDurationSeconds(item.Duration),
			rank:            len(results) + 1,
		})
	}
	return results, nil
}

// clockDurationSeconds parses "M:SS" or "H:MM:SS". Any other form gives 0.
func clockDurationSeconds(clock string) float64 {
	parts := strings.Split(strings.TrimSpace(clock), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	total := 0
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || (i > 0 && n > 59) {
			return 0
		}
		total = total*60 + n
	}
	return float64(total)
}

// safeURLOrEmpty drops anything but http(s) URLs, such as inline data: images.
func safeURLOrEmpty(raw string) string {
	if raw = strings.TrimSpace(raw); isSafeResultURL(raw) {
		return raw
	}
	return ""
}

// ----------------------------------------------------- Products and places

// Product is one shopping offer.
type Product struct {
	Title    string
	URL      string
	Merchant string
	// Price is the text the shop shows, currency included, e.g. "$104.97".
	Price       string
	Delivery    string  // e.g. "Free shipping"; may be empty
	Rating      float64 // 0 when unknown
	RatingCount int     // 0 when unknown
	ImageURL    string  // may be empty
}

// ProductResponse is the output of SearchProducts, in the provider's order.
type ProductResponse struct {
	Query   string
	Results []Product
}

// Place is one business or other place.
type Place struct {
	Name        string
	Address     string
	Category    string
	Phone       string  // may be empty
	Website     string  // may be empty
	MapsURL     string  // opens the place in Google Maps
	Latitude    float64 // 0 together with Longitude when unknown
	Longitude   float64
	Rating      float64 // 0 when unknown
	RatingCount int     // 0 when unknown
}

// PlaceResponse is the output of SearchPlaces, in the provider's order.
type PlaceResponse struct {
	Query   string
	Results []Place
}

// LocalOptions controls one SearchProducts or SearchPlaces call.
type LocalOptions struct {
	// Limit caps the results returned. When <= 0, Config.Limit applies.
	Limit int
	// Page selects the 1-based page of results; zero or less means page 1.
	Page int
	// Country is a two-letter country code such as "id". It decides which
	// shops, currency, and places are searched. Empty leaves it to Serper,
	// which uses the United States.
	Country string
	// Language is a two-letter language code such as "id". Empty leaves it to
	// Serper, which uses English.
	Language string
}

// SearchProducts searches shopping offers with prices and ratings through
// Serper. It needs Config.Serper enabled with a key and returns
// ErrSerperUnavailable otherwise. Each call spends Serper credits.
func (s *Searcher) SearchProducts(ctx context.Context, query string, opts LocalOptions) (*ProductResponse, error) {
	query, limit, body, err := s.serperLocal(ctx, "/shopping", query, opts)
	if err != nil {
		return nil, err
	}
	results, err := parseSerperShopping(body, limit)
	if err != nil {
		return nil, err
	}
	return &ProductResponse{Query: query, Results: results}, nil
}

// SearchPlaces searches businesses and other places through Serper. Name the
// area in the query, e.g. "coffee in Bandung". It needs Config.Serper enabled
// with a key and returns ErrSerperUnavailable otherwise. Each call spends
// Serper credits.
func (s *Searcher) SearchPlaces(ctx context.Context, query string, opts LocalOptions) (*PlaceResponse, error) {
	query, limit, body, err := s.serperLocal(ctx, "/places", query, opts)
	if err != nil {
		return nil, err
	}
	results, err := parseSerperPlaces(body, limit)
	if err != nil {
		return nil, err
	}
	return &PlaceResponse{Query: query, Results: results}, nil
}

// serperLocal validates one product or place search and sends it.
func (s *Searcher) serperLocal(ctx context.Context, path, rawQuery string, opts LocalOptions) (query string, limit int, body []byte, err error) {
	if s == nil {
		return "", 0, nil, ErrNilSearcher
	}
	if query = strings.TrimSpace(rawQuery); query == "" {
		return "", 0, nil, ErrEmptyQuery
	}
	if s.serperKey == "" {
		return "", 0, nil, ErrSerperUnavailable
	}
	if limit = opts.Limit; limit <= 0 {
		limit = s.limit
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	params := map[string]any{"q": query, "num": limit, "page": max(opts.Page, 1)}
	if country := strings.ToLower(strings.TrimSpace(opts.Country)); country != "" {
		params["gl"] = country
	}
	if language := strings.ToLower(strings.TrimSpace(opts.Language)); language != "" {
		params["hl"] = language
	}
	f := newFetcher(s.httpClient, s.userAgent, s.maxRawResponseSize)
	body, err = serperPost(ctx, f, s.serperKey, path, params)
	return query, limit, body, err
}

func parseSerperShopping(body []byte, limit int) ([]Product, error) {
	var payload struct {
		Shopping []struct {
			Title       string  `json:"title"`
			Source      string  `json:"source"`
			Link        string  `json:"link"`
			Price       string  `json:"price"`
			Delivery    string  `json:"delivery"`
			ImageURL    string  `json:"imageUrl"`
			Rating      float64 `json:"rating"`
			RatingCount int     `json:"ratingCount"`
		} `json:"shopping"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper shopping response: %w", err)
	}
	results := make([]Product, 0, min(limit, len(payload.Shopping)))
	for _, item := range payload.Shopping {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		link := safeURLOrEmpty(item.Link)
		if title == "" || link == "" {
			continue
		}
		results = append(results, Product{
			Title:       title,
			URL:         link,
			Merchant:    collapseWhitespace(item.Source),
			Price:       collapseWhitespace(item.Price),
			Delivery:    collapseWhitespace(item.Delivery),
			Rating:      item.Rating,
			RatingCount: item.RatingCount,
			ImageURL:    safeURLOrEmpty(item.ImageURL),
		})
	}
	return results, nil
}

func parseSerperPlaces(body []byte, limit int) ([]Place, error) {
	var payload struct {
		Places []struct {
			Title       string  `json:"title"`
			Address     string  `json:"address"`
			Type        string  `json:"type"`
			Category    string  `json:"category"`
			PhoneNumber string  `json:"phoneNumber"`
			Website     string  `json:"website"`
			PlaceID     string  `json:"placeId"`
			Latitude    float64 `json:"latitude"`
			Longitude   float64 `json:"longitude"`
			Rating      float64 `json:"rating"`
			RatingCount int     `json:"ratingCount"`
		} `json:"places"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper places response: %w", err)
	}
	results := make([]Place, 0, min(limit, len(payload.Places)))
	for _, item := range payload.Places {
		if len(results) >= limit {
			break
		}
		name := collapseWhitespace(item.Title)
		if name == "" {
			continue
		}
		// Serper's own samples use either field for the kind of place.
		category := collapseWhitespace(item.Type)
		if category == "" {
			category = collapseWhitespace(item.Category)
		}
		address := collapseWhitespace(item.Address)
		results = append(results, Place{
			Name:        name,
			Address:     address,
			Category:    category,
			Phone:       collapseWhitespace(item.PhoneNumber),
			Website:     safeURLOrEmpty(item.Website),
			MapsURL:     googleMapsURL(name, address, item.PlaceID),
			Latitude:    item.Latitude,
			Longitude:   item.Longitude,
			Rating:      item.Rating,
			RatingCount: item.RatingCount,
		})
	}
	return results, nil
}

// googleMapsURL builds a Maps search link in the documented Maps URLs form
// (https://developers.google.com/maps/documentation/urls/get-started). The
// place id, when known, pins the exact place; the text is the fallback.
func googleMapsURL(name, address, placeID string) string {
	query := url.Values{"api": {"1"}, "query": {strings.TrimSpace(name + " " + address)}}
	if placeID = strings.TrimSpace(placeID); placeID != "" {
		query.Set("query_place_id", placeID)
	}
	return "https://www.google.com/maps/search/?" + query.Encode()
}
