package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	keenableEndpoint = "https://api.keenable.ai/v1/search"
	// keenableMaxResults is the documented maximum. A request costs the same
	// for 1 result as for 50.
	keenableMaxResults = 50
)

// keenableSource queries the Keenable Search API, which runs on Keenable's
// own index. Contract: https://docs.keenable.ai/api-reference/search.md
type keenableSource struct{ apiKey string }

func (keenableSource) name() string         { return "keenable" }
func (keenableSource) trustedRanking() bool { return true }

func (s keenableSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	body, err := postSearchJSON(ctx, f, "keenable", keenableEndpoint, s.apiKey, http.Header{"X-API-Key": {s.apiKey}}, map[string]any{
		"query":              query,
		"max_results":        min(limit, keenableMaxResults),
		"snippet_max_length": keyedSnippetMaxLen,
		// Cards are text Keenable writes itself, not pages.
		"disable_cards": true,
	})
	if err != nil {
		return nil, err
	}
	return parseKeenableResults(body, limit)
}

func parseKeenableResults(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Snippet     string `json:"snippet"`
			PublishedAt string `json:"published_at"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse keenable response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results))
	for i, item := range payload.Results {
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(item.PublishedAt, item.Snippet)}
	}
	return rankKeyedHits(hits, limit), nil
}
