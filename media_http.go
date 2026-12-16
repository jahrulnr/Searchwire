package searchwire

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// mediaSleep waits for d or until ctx ends. It is a package-level variable
// so tests can record the requested wait without actually sleeping.
var mediaSleep = func(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// mediaGetJSON GETs a media provider's JSON endpoint, retrying once on
// HTTP 429 after the server's Retry-After wait (capped at 10 seconds) or a
// 2-second default when the header is absent. provider names the source in
// the rate-limit error. Any other non-2xx status returns the HTTPError
// unchanged.
func mediaGetJSON(ctx context.Context, f *fetcher, provider, rawURL string) ([]byte, error) {
	return mediaGetJSONWithHeaders(ctx, f, provider, rawURL, nil)
}

// mediaGetJSONWithHeaders is mediaGetJSON with extra request headers, for
// providers that authenticate through a header instead of the query string.
func mediaGetJSONWithHeaders(ctx context.Context, f *fetcher, provider, rawURL string, headers http.Header) ([]byte, error) {
	body, err := f.getWithHeaders(ctx, rawURL, "application/json", []string{"application/json"}, headers)
	if err == nil {
		return body, nil
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests {
		return nil, err
	}

	wait := 2 * time.Second
	if httpErr.RetryAfter > 0 {
		wait = time.Duration(httpErr.RetryAfter) * time.Second
		if wait > 10*time.Second {
			wait = 10 * time.Second
		}
	}
	if err := mediaSleep(ctx, wait); err != nil {
		return nil, err
	}

	body, err = f.getWithHeaders(ctx, rawURL, "application/json", []string{"application/json"}, headers)
	if err == nil {
		return body, nil
	}
	if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("%s rate limited; retry after %ds", provider, int(wait/time.Second))
	}
	return nil, err
}
