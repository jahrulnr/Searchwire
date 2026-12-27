package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	tavilyEndpoint = "https://api.tavily.com/search"
	// tavilyMaxResults is the documented maximum; Tavily refuses a request
	// that asks for more.
	tavilyMaxResults = 20
)

type tavilySource struct {
	apiKey string
}

func (tavilySource) name() string { return "tavily" }

func (s tavilySource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	resp, err := tavilyPost(ctx, f, s.apiKey, map[string]any{
		"query":       query,
		"max_results": min(limit, tavilyMaxResults),
	})
	if err != nil {
		return nil, err
	}
	return parseTavilyResults(resp, limit)
}

func tavilyPost(ctx context.Context, f *fetcher, apiKey string, params map[string]any) ([]byte, error) {
	return postSearchJSON(ctx, f, "tavily", tavilyEndpoint, apiKey, http.Header{"Authorization": {"Bearer " + apiKey}}, params)
}

// tavilyNewsSource is Tavily's news topic. It spends the same credits as the
// web search, so it runs only when a call names it.
type tavilyNewsSource struct{ apiKey string }

func (tavilyNewsSource) name() string         { return "tavilynews" }
func (tavilyNewsSource) optIn() bool          { return true }
func (tavilyNewsSource) trustedRanking() bool { return true }

func (s tavilyNewsSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	resp, err := tavilyPost(ctx, f, s.apiKey, map[string]any{
		"query":       query,
		"max_results": min(limit, tavilyMaxResults),
		"topic":       "news",
	})
	if err != nil {
		return nil, err
	}
	return parseTavilyNews(resp, limit)
}

func parseTavilyNews(body []byte, limit int) ([]sourceResult, error) {
	var payload struct {
		Results []struct {
			Title         string `json:"title"`
			URL           string `json:"url"`
			Content       string `json:"content"`
			PublishedDate string `json:"published_date"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse tavily news response: %w", err)
	}
	hits := make([]keyedHit, len(payload.Results))
	for i, item := range payload.Results {
		// The date comes as "Tue, 11 Mar 2025 17:00:00 GMT".
		date := ""
		if t, err := time.Parse(time.RFC1123, strings.TrimSpace(item.PublishedDate)); err == nil {
			date = t.Format(time.DateOnly)
		}
		hits[i] = keyedHit{item.Title, item.URL, datedSnippet(date, item.Content)}
	}
	return rankKeyedHits(hits, limit), nil
}

type tavilyResponse struct {
	Results []struct {
		Title   string `json:"title"`
		URL     string `json:"url"`
		Content string `json:"content"`
	} `json:"results"`
}

func parseTavilyResults(body []byte, limit int) ([]sourceResult, error) {
	var payload tavilyResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse tavily response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Results)))
	for _, item := range payload.Results {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		resultURL := strings.TrimSpace(item.URL)
		if title == "" || !isSafeResultURL(resultURL) {
			continue
		}
		results = append(results, sourceResult{
			title:   title,
			url:     resultURL,
			snippet: collapseWhitespace(item.Content),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}
