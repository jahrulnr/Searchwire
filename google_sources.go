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

// Search sources opened by a Google Cloud API key. Each covers one narrow
// corpus, so all of them are opt-in: they run only when a search names them
// in SearchOptions.Sources or Config.DefaultSources.

const (
	developerKnowledgeEndpoint = "https://developerknowledge.googleapis.com/v1/documents:searchDocumentChunks"
	googleBooksEndpoint        = "https://www.googleapis.com/books/v1/volumes"
	factCheckEndpoint          = "https://factchecktools.googleapis.com/v1alpha1/claims:search"

	// developerKnowledgeMaxQuery is the longest query the API accepts, in
	// characters; longer ones fail with INVALID_ARGUMENT.
	developerKnowledgeMaxQuery = 500
	// developerKnowledgeMaxPageSize is the largest pageSize the API honours.
	developerKnowledgeMaxPageSize = 100
	// googleBooksMaxResults is the largest maxResults the API accepts.
	googleBooksMaxResults = 40
	// googleSnippetMaxLen bounds snippets built from long upstream text.
	googleSnippetMaxLen = 600
)

// googleGet calls a Google API with the key in the X-Goog-Api-Key header, so
// it never becomes part of a URL. Errors are redacted all the same, in case a
// response echoes the key.
func googleGet(ctx context.Context, f *fetcher, endpoint, apiKey string, params map[string]string) ([]byte, error) {
	query := url.Values{}
	for name, value := range params {
		query.Set(name, value)
	}
	headers := http.Header{"X-Goog-Api-Key": []string{apiKey}}
	body, err := f.getWithHeaders(ctx, endpoint+"?"+query.Encode(), "application/json", []string{"application/json"}, headers)
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	return body, nil
}

// bracketSnippet renders "[a · b] text", leaving out empty parts.
func bracketSnippet(parts []string, text string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = collapseWhitespace(part); part != "" {
			kept = append(kept, part)
		}
	}
	snippet := ""
	if len(kept) > 0 {
		snippet = "[" + strings.Join(kept, " · ") + "]"
	}
	if text = sanitizeSnippet(text); text != "" {
		snippet = strings.TrimSpace(snippet + " " + truncateSnippet(text, googleSnippetMaxLen))
	}
	return snippet
}

// ----------------------------------------------------- Developer Knowledge

type developerKnowledgeSource struct{ apiKey string }

func (developerKnowledgeSource) name() string         { return string(GoogleDeveloperKnowledge) }
func (developerKnowledgeSource) optIn() bool          { return true }
func (developerKnowledgeSource) trustedRanking() bool { return true }

func (s developerKnowledgeSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if runes := []rune(query); len(runes) > developerKnowledgeMaxQuery {
		query = string(runes[:developerKnowledgeMaxQuery])
	}
	// The API returns chunks, often several per page, and a call costs the
	// same whatever its size: ask for extra so that limit pages remain.
	body, err := googleGet(ctx, f, developerKnowledgeEndpoint, s.apiKey, map[string]string{
		"query":    query,
		"pageSize": strconv.Itoa(min(limit*3, developerKnowledgeMaxPageSize)),
	})
	if err != nil {
		return nil, err
	}
	return parseDeveloperKnowledgeResults(body, limit)
}

// parseDeveloperKnowledgeResults keeps the best-ranked chunk of each page.
func parseDeveloperKnowledgeResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Content  string `json:"content"`
			Document struct {
				Title string `json:"title"`
				URI   string `json:"uri"`
			} `json:"document"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode developerknowledge response: %w", err)
	}
	seen := make(map[string]bool)
	results := make([]sourceResult, 0, min(limit, len(payload.Results)))
	for _, chunk := range payload.Results {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(chunk.Document.Title)
		link := strings.TrimSpace(chunk.Document.URI)
		if title == "" || !isSafeResultURL(link) || seen[link] {
			continue
		}
		seen[link] = true
		results = append(results, sourceResult{
			title: title,
			url:   link,
			// The chunk is Markdown, where <...> is code rather than a tag
			// to strip, so it is only collapsed and cut.
			snippet: truncateSnippet(collapseWhitespace(chunk.Content), googleSnippetMaxLen),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}

// ------------------------------------------------------------ Google Books

type googleBooksSource struct{ apiKey string }

func (googleBooksSource) name() string         { return string(GoogleBooks) }
func (googleBooksSource) optIn() bool          { return true }
func (googleBooksSource) trustedRanking() bool { return true }

func (s googleBooksSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := googleGet(ctx, f, googleBooksEndpoint, s.apiKey, map[string]string{
		"q":          query,
		"maxResults": strconv.Itoa(min(limit, googleBooksMaxResults)),
	})
	if err != nil {
		return nil, err
	}
	return parseGoogleBooksResults(body, limit)
}

func parseGoogleBooksResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Items []struct {
			VolumeInfo struct {
				Title               string   `json:"title"`
				Subtitle            string   `json:"subtitle"`
				Authors             []string `json:"authors"`
				Publisher           string   `json:"publisher"`
				PublishedDate       string   `json:"publishedDate"`
				Description         string   `json:"description"`
				CanonicalVolumeLink string   `json:"canonicalVolumeLink"`
				InfoLink            string   `json:"infoLink"`
			} `json:"volumeInfo"`
			SearchInfo struct {
				TextSnippet string `json:"textSnippet"`
			} `json:"searchInfo"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode googlebooks response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Items)))
	for _, item := range payload.Items {
		if len(results) >= limit {
			break
		}
		volume := item.VolumeInfo
		title := collapseWhitespace(volume.Title)
		if subtitle := collapseWhitespace(volume.Subtitle); title != "" && subtitle != "" {
			title += ": " + subtitle
		}
		link := strings.TrimSpace(volume.CanonicalVolumeLink)
		if !isSafeResultURL(link) {
			link = strings.TrimSpace(volume.InfoLink)
		}
		if title == "" || !isSafeResultURL(link) {
			continue
		}
		text := item.SearchInfo.TextSnippet
		if strings.TrimSpace(text) == "" {
			text = volume.Description
		}
		results = append(results, sourceResult{
			title:   title,
			url:     link,
			snippet: bracketSnippet([]string{strings.Join(volume.Authors, ", "), volume.Publisher, volume.PublishedDate}, text),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}

// -------------------------------------------------------------- Fact Check

type factCheckSource struct{ apiKey string }

func (factCheckSource) name() string         { return string(GoogleFactCheck) }
func (factCheckSource) optIn() bool          { return true }
func (factCheckSource) trustedRanking() bool { return true }

func (s factCheckSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := googleGet(ctx, f, factCheckEndpoint, s.apiKey, map[string]string{
		"query":    query,
		"pageSize": strconv.Itoa(limit),
	})
	if err != nil {
		return nil, err
	}
	return parseFactCheckResults(body, limit)
}

// parseFactCheckResults maps every review of every claim to one hit, because
// two publishers can rate the same claim differently.
func parseFactCheckResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Claims []struct {
			Text        string `json:"text"`
			Claimant    string `json:"claimant"`
			ClaimReview []struct {
				Publisher struct {
					Name string `json:"name"`
					Site string `json:"site"`
				} `json:"publisher"`
				URL           string `json:"url"`
				Title         string `json:"title"`
				ReviewDate    string `json:"reviewDate"`
				TextualRating string `json:"textualRating"`
			} `json:"claimReview"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("decode factcheck response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Claims)))
	for _, claim := range payload.Claims {
		text := collapseWhitespace(claim.Text)
		for _, review := range claim.ClaimReview {
			if len(results) >= limit {
				return results, nil
			}
			title := collapseWhitespace(review.Title)
			if title == "" {
				title = text
			}
			link := strings.TrimSpace(review.URL)
			if title == "" || !isSafeResultURL(link) {
				continue
			}
			publisher := review.Publisher.Name
			if strings.TrimSpace(publisher) == "" {
				publisher = review.Publisher.Site
			}
			rating := collapseWhitespace(review.TextualRating)
			if rating != "" {
				rating = "rating: " + rating
			}
			date, _, _ := strings.Cut(review.ReviewDate, "T")
			claimed := ""
			if text != "" {
				claimed = "Claim: " + text
				if claimant := collapseWhitespace(claim.Claimant); claimant != "" {
					claimed = "Claim by " + claimant + ": " + text
				}
			}
			results = append(results, sourceResult{
				title:   title,
				url:     link,
				snippet: bracketSnippet([]string{publisher, rating, date}, claimed),
				rank:    len(results) + 1,
			})
		}
	}
	return results, nil
}
