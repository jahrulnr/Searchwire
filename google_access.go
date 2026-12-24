package searchwire

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// GoogleService names a Google API that a Google Cloud API key can open in
// Searchwire. The value is also the name of the source the service registers.
type GoogleService string

const (
	// GoogleYouTube is the YouTube Data API v3: video references in SearchMedia.
	GoogleYouTube GoogleService = youtubeProvider
	// GoogleDeveloperKnowledge is the Developer Knowledge API: Google's own
	// developer documentation. Opt-in search source.
	GoogleDeveloperKnowledge GoogleService = "developerknowledge"
	// GoogleBooks is the Books API: books and magazines. Opt-in search source.
	GoogleBooks GoogleService = "googlebooks"
	// GoogleFactCheck is the Fact Check Tools API: published fact checks.
	// Opt-in search source.
	GoogleFactCheck GoogleService = "factcheck"
)

// GoogleServices returns every Google service Searchwire supports.
func GoogleServices() []GoogleService {
	return []GoogleService{GoogleYouTube, GoogleDeveloperKnowledge, GoogleBooks, GoogleFactCheck}
}

// GoogleAccess is the outcome of an access check for one Google service.
type GoogleAccess string

const (
	// GoogleAllowed means the service accepted the key. A key whose quota is
	// used up for now is allowed too: the permission is there.
	GoogleAllowed GoogleAccess = "allowed"
	// GoogleDenied means the service refused the key or its project.
	GoogleDenied GoogleAccess = "denied"
	// GoogleUnverified means the check got no usable answer (timeout, network
	// failure, 5xx), which says nothing about the key.
	GoogleUnverified GoogleAccess = "unverified"
)

// GoogleServiceStatus reports whether one Google service accepts the key.
type GoogleServiceStatus struct {
	Service GoogleService
	Access  GoogleAccess
	// Reason is Google's machine-readable error reason, such as
	// SERVICE_DISABLED or API_KEY_SERVICE_BLOCKED. Empty when there is none.
	Reason string
	// Message explains a denied, unverified, or quota-limited status. It never
	// contains the API key.
	Message string
}

// CheckGoogle asks each Google service selected by cfg.Google.Services (all
// supported ones when empty) whether it accepts the configured key, with one
// small request per service, sent concurrently. Services without a key are
// left out, so the result is nil and no request is made when no key resolves.
//
// Each request counts against the quota of its service. The YouTube check
// uses videos.list (1 unit of the daily 10,000), never search.list, whose
// separate limit is 100 calls a day.
func CheckGoogle(ctx context.Context, cfg Config) []GoogleServiceStatus {
	cfg = cfg.withDefaults()
	var statuses []GoogleServiceStatus
	var keys []string
	for _, service := range cfg.Google.candidates() {
		if key := cfg.googleServiceKey(service); key != "" {
			statuses = append(statuses, GoogleServiceStatus{Service: service})
			keys = append(keys, key)
		}
	}
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f := newFetcher(cfg.HTTPClient, cfg.UserAgent, cfg.MaxRawResponseBytes)
			err := probeGoogleService(ctx, f, statuses[i].Service, keys[i])
			statuses[i].Access, statuses[i].Reason, statuses[i].Message = classifyGoogleAccess(err)
		}()
	}
	wg.Wait()
	return statuses
}

// NewChecked is New for a Google key whose permissions are not known up
// front: it runs CheckGoogle, then registers the services that accept the key
// and leaves out the ones that deny it. An unverified service is registered,
// because a network failure at startup should not hide it for the life of the
// Searcher; if the key turns out to lack access, its searches report a source
// error.
//
// The returned statuses are those of CheckGoogle. Without a Google key,
// NewChecked makes no request and equals New.
func NewChecked(ctx context.Context, cfg Config) (*Searcher, []GoogleServiceStatus) {
	statuses := CheckGoogle(ctx, cfg)
	// Pin the shared key first: it may be the YouTube key, which stops
	// resolving for the other services once YouTube is turned off below.
	cfg.Google.APIKey = cfg.sharedGoogleKey()
	cfg.Google.Services = nil
	for _, status := range statuses {
		if status.Access != GoogleDenied {
			cfg.Google.Services = append(cfg.Google.Services, status.Service)
			continue
		}
		if status.Service == GoogleYouTube {
			off := false
			cfg.YouTube.Enabled = &off
		}
	}
	return New(cfg), statuses
}

// candidates returns the services to check: Services, or all of them.
func (c GoogleConfig) candidates() []GoogleService {
	if len(c.Services) == 0 {
		return GoogleServices()
	}
	var out []GoogleService
	for _, service := range GoogleServices() {
		if c.selected(service) {
			out = append(out, service)
		}
	}
	return out
}

// selected reports whether Services names the service.
func (c GoogleConfig) selected(service GoogleService) bool {
	return slices.ContainsFunc(c.Services, func(name GoogleService) bool {
		return strings.EqualFold(strings.TrimSpace(string(name)), string(service))
	})
}

// sharedGoogleKey resolves the key for every service without a key of its
// own: Config.Google first, then the YouTube key, which is an ordinary Google
// Cloud API key too. Empty when Config.Google is disabled.
func (c Config) sharedGoogleKey() string {
	if !enabledByDefault(c.Google.Enabled) {
		return ""
	}
	if key := c.Google.apiKey(); key != "" {
		return key
	}
	if settings := c.YouTube.resolved(); settings.enabled {
		return settings.apiKey
	}
	return ""
}

// googleServiceKey returns the key to use for one service, empty when the
// service is turned off or no key resolves. YouTube prefers its own key.
func (c Config) googleServiceKey(service GoogleService) string {
	if service == GoogleYouTube {
		settings := c.YouTube.resolved()
		if !settings.enabled {
			return ""
		}
		if settings.apiKey != "" {
			return settings.apiKey
		}
	}
	return c.sharedGoogleKey()
}

// selectedGoogleKey is googleServiceKey for a service that New should
// register: empty unless Config.Google.Services names it.
func (c Config) selectedGoogleKey(service GoogleService) string {
	if !c.Google.selected(service) {
		return ""
	}
	return c.googleServiceKey(service)
}

// probeGoogleService sends the smallest useful request to one service.
func probeGoogleService(ctx context.Context, f *fetcher, service GoogleService, apiKey string) error {
	var err error
	switch service {
	case GoogleYouTube:
		_, err = googleGet(ctx, f, youtubeVideosEndpoint, apiKey, map[string]string{"part": "id", "id": "dQw4w9WgXcQ"})
	case GoogleDeveloperKnowledge:
		_, err = googleGet(ctx, f, developerKnowledgeEndpoint, apiKey, map[string]string{"query": "api", "pageSize": "1"})
	case GoogleBooks:
		_, err = googleGet(ctx, f, googleBooksEndpoint, apiKey, map[string]string{"q": "book", "maxResults": "1"})
	case GoogleFactCheck:
		_, err = googleGet(ctx, f, factCheckEndpoint, apiKey, map[string]string{"query": "health", "pageSize": "1"})
	default:
		err = fmt.Errorf("unknown Google service %q", service)
	}
	return err
}

// googleDeniedReasons maps the reasons that mean "this key may not use this
// service" to an explanation. Upper-case reasons are google.rpc.ErrorInfo
// values from googleapis' google/api/error_reason.proto; the camel-case ones
// are the older errors[].reason form that the YouTube API documents.
var googleDeniedReasons = map[string]string{
	"SERVICE_DISABLED":              "the API is not enabled in the key's Google Cloud project",
	"accessNotConfigured":           "the API is not enabled in the key's Google Cloud project",
	"API_KEY_INVALID":               "the API key is invalid or expired",
	"keyInvalid":                    "the API key is invalid or expired",
	"keyExpired":                    "the API key is invalid or expired",
	"API_KEY_SERVICE_BLOCKED":       "the key's API restrictions do not include this API",
	"API_KEY_IP_ADDRESS_BLOCKED":    "the key's IP address restriction does not allow this host",
	"API_KEY_HTTP_REFERRER_BLOCKED": "the key is restricted to websites, which a server-side request cannot satisfy",
	"API_KEY_ANDROID_APP_BLOCKED":   "the key is restricted to Android apps",
	"API_KEY_IOS_APP_BLOCKED":       "the key is restricted to iOS apps",
	"BILLING_DISABLED":              "billing is disabled for the key's Google Cloud project",
	"CONSUMER_SUSPENDED":            "the key's Google Cloud project is suspended",
	"CONSUMER_INVALID":              "the key's Google Cloud project is invalid",
}

// googleQuotaReasons mean the key was accepted but has no quota left for now.
// YouTube sends its quota errors as 403, so the status code is not enough.
var googleQuotaReasons = map[string]bool{
	"RATE_LIMIT_EXCEEDED":     true,
	"RESOURCE_QUOTA_EXCEEDED": true,
	"quotaExceeded":           true,
	"quotaExceeded402":        true,
	"dailyLimitExceeded":      true,
	"dailyLimitExceeded402":   true,
	"rateLimitExceeded":       true,
	"userRateLimitExceeded":   true,
	"servingLimitExceeded":    true,
	"concurrentLimitExceeded": true,
}

// classifyGoogleAccess turns the outcome of a probe into an access status.
func classifyGoogleAccess(err error) (access GoogleAccess, reason, message string) {
	if err == nil {
		return GoogleAllowed, "", ""
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		return GoogleUnverified, "", "no usable answer: " + err.Error()
	}
	reasons, zeroQuota := googleErrorReasons(httpErr.ErrorBody)
	if len(reasons) > 0 {
		reason = reasons[0]
	}
	for _, r := range reasons {
		if text, ok := googleDeniedReasons[r]; ok {
			return GoogleDenied, r, text
		}
	}
	quota := httpErr.StatusCode == http.StatusTooManyRequests
	for _, r := range reasons {
		if googleQuotaReasons[r] {
			quota, reason = true, r
			break
		}
	}
	switch {
	case quota && zeroQuota:
		return GoogleDenied, reason, "the key's Google Cloud project has a quota of 0 for this API"
	case quota:
		return GoogleAllowed, reason, "the key is accepted, but its quota is used up for now"
	case httpErr.StatusCode == http.StatusUnauthorized, httpErr.StatusCode == http.StatusForbidden:
		return GoogleDenied, reason, fmt.Sprintf("the service refused the key (HTTP %d)", httpErr.StatusCode)
	default:
		return GoogleUnverified, reason, fmt.Sprintf("no usable answer: HTTP %d", httpErr.StatusCode)
	}
}

// googleErrorReasons reads the machine-readable reasons from a Google error
// body: error.details[].reason of google.rpc.ErrorInfo entries first, then
// the older error.errors[].reason. zeroQuota reports an ErrorInfo whose quota
// limit is 0, which no amount of waiting resolves.
func googleErrorReasons(body map[string]any) (reasons []string, zeroQuota bool) {
	envelope, _ := body["error"].(map[string]any)
	details, _ := envelope["details"].([]any)
	for _, raw := range details {
		detail, _ := raw.(map[string]any)
		kind, _ := detail["@type"].(string)
		reason, _ := detail["reason"].(string)
		if reason == "" || !strings.HasSuffix(kind, "google.rpc.ErrorInfo") {
			continue
		}
		reasons = append(reasons, reason)
		metadata, _ := detail["metadata"].(map[string]any)
		if limit, _ := metadata["quota_limit_value"].(string); limit == "0" {
			zeroQuota = true
		}
	}
	legacy, _ := envelope["errors"].([]any)
	for _, raw := range legacy {
		item, _ := raw.(map[string]any)
		if reason, _ := item["reason"].(string); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return reasons, zeroQuota
}
