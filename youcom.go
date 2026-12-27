package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	youComEndpoint = "https://ydc-index.io/v1/search"
	// youComMaxResults is the documented maximum. A call costs the same for
	// 1 result as for 100.
	youComMaxResults = 100
)

// youComSource queries the You.com Web Search API, which runs on You.com's
// own index. News articles come back in the same list as web pages.
// Contract: https://you.com/docs/api-reference/search/v1-search.md
type youComSource struct{ apiKey string }

func (youComSource) name() string         { return "youcom" }
func (youComSource) trustedRanking() bool { return true }

func (s youComSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := postSearchJSON(ctx, f, "you.com", youComEndpoint, s.apiKey, http.Header{"X-API-Key": {s.apiKey}}, map[string]any{
		"query": query,
		"count": min(limit, youComMaxResults),
	})
	if err != nil {
		return nil, err
	}
	return parseYouComResults(body, limit)
}

func parseYouComResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results struct {
			Web []struct {
				Title       string   `json:"title"`
				URL         string   `json:"url"`
				Description string   `json:"description"`
				Snippets    []string `json:"snippets"`
				PageAge     string   `json:"page_age"`
			} `json:"web"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse you.com response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results.Web))
	for i, item := range payload.Results.Web {
		text := item.Description
		if strings.TrimSpace(text) == "" {
			text = strings.Join(item.Snippets, " … ")
		}
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(item.PageAge, text)}
	}
	return rankKeyedHits(hits, limit), nil
}
