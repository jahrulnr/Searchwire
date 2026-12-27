package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	exaEndpoint = "https://api.exa.ai/search"
	// exaDefaultType is Exa's cheapest search type.
	exaDefaultType = "lite"
	exaMaxResults  = 100
)

// exaSource queries the Exa Search API.
// Contract: https://exa.ai/docs/reference/search
type exaSource struct {
	apiKey     string
	searchType string
	maxResults int
}

func (exaSource) name() string         { return "exa" }
func (exaSource) trustedRanking() bool { return true }

func (s exaSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := postSearchJSON(ctx, f, "exa", exaEndpoint, s.apiKey, http.Header{"X-Api-Key": {s.apiKey}}, map[string]any{
		"query":      query,
		"type":       s.searchType,
		"numResults": min(limit, s.maxResults),
		// Without contents a result has no text at all. Highlights are part
		// of the search price.
		"contents": map[string]any{"highlights": true},
	})
	if err != nil {
		return nil, err
	}
	return parseExaResults(body, limit)
}

func parseExaResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title         string   `json:"title"`
			URL           string   `json:"url"`
			PublishedDate string   `json:"publishedDate"`
			Highlights    []string `json:"highlights"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse exa response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results))
	for i, item := range payload.Results {
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(item.PublishedDate, strings.Join(item.Highlights, " … "))}
	}
	return rankKeyedHits(hits, limit), nil
}
