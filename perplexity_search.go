package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	perplexitySearchEndpoint = "https://api.perplexity.ai/search"
	// perplexityDefaultSearchType costs a fifth of the API's own default, web.
	perplexityDefaultSearchType = "fast"
	perplexitySearchMaxResults  = 20
	// perplexitySnippetTokens keeps the response small; the price does not
	// depend on it.
	perplexitySnippetTokens = 256
)

// perplexitySource queries the Perplexity Search API, which returns ranked
// pages and no generated text. It shares its key with the perplexity answer
// provider, so it is opt-in: a key that was set for answers must not start
// spending on every search.
// Contract: https://docs.perplexity.ai/api-reference/search-post.md
type perplexitySource struct {
	apiKey     string
	searchType string
}

func (perplexitySource) name() string         { return "perplexity" }
func (perplexitySource) optIn() bool          { return true }
func (perplexitySource) trustedRanking() bool { return true }

func (s perplexitySource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := postSearchJSON(ctx, f, "perplexity", perplexitySearchEndpoint, s.apiKey, http.Header{"Authorization": {"Bearer " + s.apiKey}}, map[string]any{
		"query":               query,
		"search_type":         s.searchType,
		"max_results":         min(limit, perplexitySearchMaxResults),
		"max_tokens_per_page": perplexitySnippetTokens,
	})
	if err != nil {
		return nil, err
	}
	return parsePerplexityResults(body, limit)
}

func parsePerplexityResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Snippet string `json:"snippet"`
			Date    string `json:"date"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse perplexity search response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results))
	for i, item := range payload.Results {
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(item.Date, item.Snippet)}
	}
	return rankKeyedHits(hits, limit), nil
}
