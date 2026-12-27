package searchwire

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrEmptyQuery            = errors.New("searchwire: query is required")
	ErrEmptyQuestion         = errors.New("searchwire: question is required")
	ErrEmptyURL              = errors.New("searchwire: url is required")
	ErrInvalidURL            = errors.New("searchwire: invalid url")
	ErrUnsupportedScheme     = errors.New("searchwire: unsupported url scheme")
	ErrNilSearcher           = errors.New("searchwire: nil searcher")
	ErrResponseTooLarge      = errors.New("searchwire: response exceeds configured limit")
	ErrUnexpectedContentType = errors.New("searchwire: unexpected content type")
	// ErrLLMsTxtNotFound is returned by FetchLLMsTxt when no llms.txt file
	// exists at the enclosing directory or the site root (all probes 404/410).
	ErrLLMsTxtNotFound = errors.New("searchwire: llms.txt not found")
	// ErrInvalidLLMsTxt is returned when llms.txt content exists but violates
	// the required structure (missing H1 heading).
	ErrInvalidLLMsTxt            = errors.New("searchwire: invalid llms.txt")
	ErrAnswerUnavailable         = errors.New("searchwire: answer provider is unavailable")
	ErrAnswerProviderUnavailable = errors.New("searchwire: requested answer provider is unavailable")
	ErrInvalidProviderResponse   = errors.New("searchwire: invalid provider response")
	// ErrSerperUnavailable is returned by SearchProducts and SearchPlaces when
	// Serper is not enabled or has no key.
	ErrSerperUnavailable = errors.New("searchwire: product and place search need Config.Serper enabled with an API key")
	// ErrSourceBlocked is reported for a scraped source that answered with a
	// bot challenge or CAPTCHA page instead of results. Searchwire does not
	// attempt to solve or evade such challenges; configure an API-backed
	// source (e.g. BRAVE_SEARCH_API_KEY) for reliable coverage.
	ErrSourceBlocked = errors.New("searchwire: source served a bot challenge instead of results")
)

// SearchError is returned when every built-in source fails.
type SearchError struct {
	Failures []SourceError
}

func (e *SearchError) Error() string {
	if e == nil || len(e.Failures) == 0 {
		return "searchwire: all sources failed"
	}
	parts := make([]string, len(e.Failures))
	for i, f := range e.Failures {
		parts[i] = f.Source + ": " + f.Error
	}
	return "searchwire: all sources failed: " + strings.Join(parts, "; ")
}

// SourceError records one source failure without aborting the whole search.
type SourceError struct {
	Source string
	Error  string
}

// HTTPError reports a non-2xx HTTP response from a source.
type HTTPError struct {
	StatusCode int
	Status     string
	Body       string
	// RetryAfter is the parsed Retry-After header value in seconds when the
	// server provided one (e.g. on 429/503). Zero when absent or unparseable.
	RetryAfter int
	// ErrorBody is the structured error envelope parsed from Body when it is
	// valid JSON of the form {"error":...} or {"errors":[...]} or
	// {"message":"..."} or {"detail":"..."}. Nil when Body is not JSON or
	// does not match a known shape.
	ErrorBody map[string]any
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("searchwire: source returned %s", e.Status)
	}
	return fmt.Sprintf("searchwire: source returned %s: %s", e.Status, cleanErrorBody(e.Body))
}

// redactErrorBody returns a copy of a parsed error envelope without secret.
func redactErrorBody(body map[string]any, secret string) map[string]any {
	if body == nil {
		return nil
	}
	return redactJSONValue(body, secret).(map[string]any)
}

func redactJSONValue(value any, secret string) any {
	switch v := value.(type) {
	case string:
		return strings.ReplaceAll(v, secret, "[redacted]")
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactJSONValue(item, secret)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[strings.ReplaceAll(key, secret, "[redacted]")] = redactJSONValue(item, secret)
		}
		return out
	default:
		return value
	}
}

func redactErrorSecret(err error, secret string) error {
	if err == nil || secret == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		return &HTTPError{
			StatusCode: httpErr.StatusCode,
			Status:     strings.ReplaceAll(httpErr.Status, secret, "[redacted]"),
			Body:       strings.ReplaceAll(httpErr.Body, secret, "[redacted]"),
			RetryAfter: httpErr.RetryAfter,
			ErrorBody:  redactErrorBody(httpErr.ErrorBody, secret),
		}
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}
