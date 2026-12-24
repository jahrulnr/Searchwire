package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// serperBaseURL is the host of every Serper search type; the path names the
// type.
const serperBaseURL = "https://google.serper.dev"

type serperSource struct {
	apiKey string
}

func (serperSource) name() string { return "serper" }

func (s serperSource) search(ctx context.Context, f *fetcher, query string, limit int) ([]sourceResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	resp, err := serperPost(ctx, f, s.apiKey, "/search", map[string]any{
		"q":   query,
		"num": limit,
	})
	if err != nil {
		return nil, err
	}
	return parseSerperResults(resp, limit)
}

// serperPost calls one Serper search type. The key travels in a header, and
// errors are redacted in case a response echoes it.
func serperPost(ctx context.Context, f *fetcher, apiKey, path string, params map[string]any) ([]byte, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("build serper request: %w", err)
	}
	headers := http.Header{"X-API-KEY": []string{apiKey}}
	resp, err := f.postJSON(ctx, serperBaseURL+path, body, headers)
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	return resp, nil
}

type serperResponse struct {
	Organic []struct {
		Title   string `json:"title"`
		Link    string `json:"link"`
		Snippet string `json:"snippet"`
	} `json:"organic"`
}

func parseSerperResults(body []byte, limit int) ([]sourceResult, error) {
	var payload serperResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("parse serper response: %w", err)
	}
	results := make([]sourceResult, 0, min(limit, len(payload.Organic)))
	for _, item := range payload.Organic {
		if len(results) >= limit {
			break
		}
		title := collapseWhitespace(item.Title)
		resultURL := strings.TrimSpace(item.Link)
		if title == "" || !isSafeResultURL(resultURL) {
			continue
		}
		results = append(results, sourceResult{
			title:   title,
			url:     resultURL,
			snippet: collapseWhitespace(item.Snippet),
			rank:    len(results) + 1,
		})
	}
	return results, nil
}
