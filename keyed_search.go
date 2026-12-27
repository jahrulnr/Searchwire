package searchwire

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Shared pieces of the search APIs that need a key and answer with JSON:
// Keenable, Exa, You.com, Parallel, and Perplexity Search.

const (
	// keyedSnippetMaxLen bounds snippets from APIs that return page excerpts.
	// Fusion keeps the longest snippet of a page, so an unbounded excerpt
	// would crowd out every other source's.
	keyedSnippetMaxLen = 1000
	// keyedBaseResults is the number of results Exa and Parallel include in
	// the price of one request. Each result above it is billed on its own.
	keyedBaseResults = 10
)

// postSearchJSON sends one JSON search request. The key travels in a header,
// and errors are redacted in case a response echoes it.
func postSearchJSON(ctx context.Context, f *fetcher, provider, endpoint, apiKey string, headers http.Header, params map[string]any) ([]byte, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", provider, err)
	}
	resp, err := f.postJSON(ctx, endpoint, body, headers)
	if err != nil {
		return nil, redactErrorSecret(err, apiKey)
	}
	return resp, nil
}

// keyedHit is one result before validation and ranking.
type keyedHit struct {
	title, url, snippet string
}

// rankKeyedHits drops unusable hits, keeps at most limit, and assigns ranks
// in the provider's order.
func rankKeyedHits(hits []keyedHit, limit int) []sourceResult {
	results := make([]sourceResult, 0, min(limit, len(hits)))
	for _, hit := range hits {
		if len(results) >= limit {
			break
		}
		link := strings.TrimSpace(hit.url)
		if !isSafeResultURL(link) {
			continue
		}
		results = append(results, sourceResult{
			title:   titleOrURL(hit.title, link),
			url:     link,
			snippet: truncateSnippet(collapseWhitespace(hit.snippet), keyedSnippetMaxLen),
			rank:    len(results) + 1,
		})
	}
	return results
}

// titleOrURL falls back to the page's host and path, because several APIs
// document the title as nullable and a page without one is still a hit.
func titleOrURL(title, rawURL string) string {
	if title = collapseWhitespace(title); title != "" {
		return title
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	return u.Host + strings.TrimRight(u.Path, "/")
}

// datedSnippet puts a page's publication day in front of its text. Dates are
// used only in the ISO form the APIs document; anything else is left out.
func datedSnippet(date, text string) string {
	if date = strings.TrimSpace(date); len(date) >= 10 && date[4] == '-' && date[7] == '-' {
		return strings.TrimSpace("[" + date[:10] + "] " + text)
	}
	return text
}
