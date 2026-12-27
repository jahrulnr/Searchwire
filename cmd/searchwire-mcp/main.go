// Command searchwire-mcp exposes Searchwire as an MCP stdio server.
package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jahrulnr/searchwire"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	serverName      = "searchwire"
	fallbackVersion = "0.1.0"
	// Tool names drop the "searchwire_" prefix because the MCP server
	// name already carries it. Clients address tools as
	// "<server-name>.<tool>" (e.g. "searchwire.search"), so a prefixed
	// tool name would be doubly redundant: "searchwire.searchwire_search".
	maxErrorLen         = 240
	envLimit            = "SEARCHWIRE_LIMIT"
	envTimeout          = "SEARCHWIRE_TIMEOUT"
	envAnswerTimeout    = "SEARCHWIRE_ANSWER_TIMEOUT"
	envMaxBytes         = "SEARCHWIRE_MAX_BYTES"
	envTempDir          = "SEARCHWIRE_TEMP_DIR"
	envDefaultSources   = "SEARCHWIRE_DEFAULT_SOURCES"
	envGitHubToken      = "GITHUB_TOKEN"
	envStackExchangeKey = "STACKEXCHANGE_API_KEY"
	envOpenAlexKey      = "OPENALEX_API_KEY"
	envS2Key            = "SEMANTIC_SCHOLAR_API_KEY"
	envBraveAPIKey      = "BRAVE_SEARCH_API_KEY"
	envOpenRouterAPIKey = "OPENROUTER_API_KEY"
	envOpenAIAPIKey     = "OPENAI_API_KEY"
	envPerplexityAPIKey = "PERPLEXITY_API_KEY"
	envAnthropicAPIKey  = "ANTHROPIC_API_KEY"
	envXAIAPIKey        = "XAI_API_KEY"
	envOmniAPIKey       = "OMNI_API_KEY"
	envOmniBaseURL      = "OMNI_BASE_URL"
	envOpenCodeAPIKey   = "OPENCODE_API_KEY"
	envOpenCode2APIKey  = "OPENCODE2_API_KEY"
	envSerperAPIKey     = "SERPER_API_KEY"
	envTavilyAPIKey     = "TAVILY_API_KEY"
	envKeenableAPIKey   = "KEENABLE_API_KEY"
	envExaAPIKey        = "EXA_API_KEY"
	envYouComAPIKey     = "YDC_API_KEY"
	envParallelAPIKey   = "PARALLEL_API_KEY"

	// googleCheckTimeout bounds the Google access check that runs before the
	// server starts, so a slow network cannot hold up the MCP handshake.
	googleCheckTimeout = 5 * time.Second
)

func main() {
	log.SetOutput(os.Stderr)
	log.SetFlags(0)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := newServerFor(newCheckedSearcher(ctx, configFromEnv()))
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatalf("searchwire-mcp: %v", err)
	}
}

// newCheckedSearcher builds the Searcher with only the Google services that
// accept the configured key, and logs what the check found. It makes no
// request when no Google key is set.
func newCheckedSearcher(ctx context.Context, cfg searchwire.Config) *searchwire.Searcher {
	ctx, cancel := context.WithTimeout(ctx, googleCheckTimeout)
	defer cancel()
	searcher, statuses := searchwire.NewChecked(ctx, cfg)
	for _, status := range statuses {
		line := "searchwire-mcp: google service " + string(status.Service) + ": " + string(status.Access)
		if status.Message != "" {
			line += " (" + status.Message + ")"
		}
		log.Print(line)
	}
	return searcher
}

func newServer(cfg searchwire.Config) *mcp.Server {
	return newServerFor(searchwire.New(cfg))
}

// newServerFor registers every tool the Searcher exposes. Tool names,
// descriptions, schemas, and execution all live in the library so other hosts
// share one contract; this binary only adapts them to the MCP wire.
func newServerFor(searcher *searchwire.Searcher) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{
		Name:    serverName,
		Version: moduleVersion(),
	}, nil)
	for _, def := range searcher.Tools() {
		server.AddTool(&mcp.Tool{
			Name:        def.Name,
			Description: def.Description,
			InputSchema: def.InputSchema,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			out, err := def.Run(ctx, req.Params.Arguments)
			if err != nil {
				return &mcp.CallToolResult{
					IsError: true,
					Content: []mcp.Content{&mcp.TextContent{Text: sanitizeError(err.Error())}},
				}, nil
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: string(out)}},
				StructuredContent: out,
			}, nil
		})
	}
	return server
}

func configFromEnv() searchwire.Config {
	cfg := searchwire.Config{}
	if raw := strings.TrimSpace(os.Getenv(envLimit)); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			log.Printf("searchwire-mcp: ignoring invalid %s=%q", envLimit, raw)
		} else if n > 0 {
			cfg.Limit = n
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envTimeout)); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			log.Printf("searchwire-mcp: ignoring invalid %s=%q", envTimeout, raw)
		} else if d > 0 {
			cfg.Timeout = d
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envAnswerTimeout)); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			log.Printf("searchwire-mcp: ignoring invalid %s=%q", envAnswerTimeout, raw)
		} else if d > 0 {
			cfg.AnswerTimeout = d
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envMaxBytes)); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			log.Printf("searchwire-mcp: ignoring invalid %s=%q", envMaxBytes, raw)
		} else if n > 0 {
			cfg.MaxResponseBytes = n
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envTempDir)); raw != "" {
		cfg.TempDir = raw
	}
	if raw := strings.TrimSpace(os.Getenv(envDefaultSources)); raw != "" {
		for name := range strings.SplitSeq(raw, ",") {
			if name = strings.TrimSpace(name); name != "" {
				cfg.DefaultSources = append(cfg.DefaultSources, name)
			}
		}
	}
	// The library keeps these search APIs off until a host enables them.
	// Setting a key for this binary is that decision, as the README says.
	on := true
	for env, enabled := range map[string]**bool{
		envSerperAPIKey:   &cfg.Serper.Enabled,
		envTavilyAPIKey:   &cfg.Tavily.Enabled,
		envKeenableAPIKey: &cfg.Keenable.Enabled,
		envExaAPIKey:      &cfg.Exa.Enabled,
		envYouComAPIKey:   &cfg.YouCom.Enabled,
		envParallelAPIKey: &cfg.Parallel.Enabled,
	} {
		if strings.TrimSpace(os.Getenv(env)) != "" {
			*enabled = &on
		}
	}
	return cfg
}

func moduleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info == nil {
		return fallbackVersion
	}
	if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
		return strings.TrimPrefix(v, "v")
	}
	for _, dep := range info.Deps {
		if dep != nil && dep.Path == "github.com/jahrulnr/searchwire" {
			if v := strings.TrimSpace(dep.Version); v != "" && v != "(devel)" {
				return strings.TrimPrefix(v, "v")
			}
		}
	}
	return fallbackVersion
}

func sanitizeError(msg string) string {
	msg = redactSecrets(msg)
	msg = strings.TrimSpace(msg)
	if len(msg) > maxErrorLen {
		return msg[:maxErrorLen] + "…"
	}
	return msg
}

func redactSecrets(msg string) string {
	secrets := []string{
		strings.TrimSpace(os.Getenv(envGitHubToken)),
		strings.TrimSpace(os.Getenv(envStackExchangeKey)),
		strings.TrimSpace(os.Getenv(envOpenAlexKey)),
		strings.TrimSpace(os.Getenv(envS2Key)),
		strings.TrimSpace(os.Getenv(envBraveAPIKey)),
		strings.TrimSpace(os.Getenv(envOpenRouterAPIKey)),
		strings.TrimSpace(os.Getenv(envOpenAIAPIKey)),
		strings.TrimSpace(os.Getenv(envPerplexityAPIKey)),
		strings.TrimSpace(os.Getenv(envAnthropicAPIKey)),
		strings.TrimSpace(os.Getenv(envXAIAPIKey)),
		strings.TrimSpace(os.Getenv(envOmniAPIKey)),
		strings.TrimSpace(os.Getenv(envOpenCodeAPIKey)),
		strings.TrimSpace(os.Getenv(envOpenCode2APIKey)),
		strings.TrimSpace(os.Getenv("OPENAI")),
		strings.TrimSpace(os.Getenv(envSerperAPIKey)),
		strings.TrimSpace(os.Getenv(envTavilyAPIKey)),
		strings.TrimSpace(os.Getenv(envKeenableAPIKey)),
		strings.TrimSpace(os.Getenv(envExaAPIKey)),
		strings.TrimSpace(os.Getenv(envYouComAPIKey)),
		strings.TrimSpace(os.Getenv(envParallelAPIKey)),
		strings.TrimSpace(os.Getenv("GOOGLE_API_KEY")),
		strings.TrimSpace(os.Getenv("YOUTUBE_API_KEY")),
		strings.TrimSpace(os.Getenv("PIXABAY_API_KEY")),
		strings.TrimSpace(os.Getenv("PEXELS_API_KEY")),
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, secret, "[redacted]")
		msg = strings.ReplaceAll(msg, "Bearer "+secret, "Bearer [redacted]")
	}
	return msg
}
