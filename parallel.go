package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	parallelEndpoint = "https://api.parallel.ai/v1/search"
	// parallelDefaultMode is the cheapest mode that is not limited to English
	// and Japanese queries. The API's own default, advanced, costs 5 times as
	// much and takes about 3 seconds.
	parallelDefaultMode = "fast"
)

// parallelSource queries the Parallel Search API.
// Contract: https://docs.parallel.ai/api-reference/search/search.md
type parallelSource struct {
	apiKey     string
	mode       string
	maxResults int
}

func (parallelSource) name() string         { return "parallel" }
func (parallelSource) trustedRanking() bool { return true }

func (s parallelSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := postSearchJSON(ctx, f, "parallel", parallelEndpoint, s.apiKey, http.Header{"X-Api-Key": {s.apiKey}}, map[string]any{
		"search_queries": []string{query},
		"mode":           s.mode,
		// max_results is refused at the top level.
		"advanced_settings": map[string]any{"max_results": min(limit, s.maxResults)},
	})
	if err != nil {
		return nil, err
	}
	return parseParallelResults(body, limit)
}

func parseParallelResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title       string   `json:"title"`
			URL         string   `json:"url"`
			PublishDate string   `json:"publish_date"`
			Excerpts    []string `json:"excerpts"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse parallel response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results))
	for i, item := range payload.Results {
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(item.PublishDate, strings.Join(item.Excerpts, " … "))}
	}
	return rankKeyedHits(hits, limit), nil
}
