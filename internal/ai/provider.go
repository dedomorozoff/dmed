// Package ai provides clients for LLM backends with a unified provider
// interface. Supported providers: Ollama (local), OpenAI-compatible (cloud).
package ai

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Message is one chat turn. For an assistant message that invoked tools,
// Content may be empty and ToolCalls holds the invocations; for a role "tool"
// message, ToolCallID links back to the assistant's call and ToolName carries
// the function name (required by Ollama).
type Message struct {
	Role       string // "system" | "user" | "assistant" | "tool"
	Content    string
	ToolCalls  []ToolCall // assistant: functions invoked by the model
	ToolCallID string     // tool: id of the assistant call being answered
	ToolName   string     // tool: function name (Ollama needs it explicitly)
	// Usage records what one assistant turn cost, for the transcript's
	// token card. Providers serialize the selected fields of a message into
	// their wire form and never this struct, so the field is display and
	// thread-history state — it is not sent back over the API.
	Usage *Usage
}

// ToolDef describes one callable tool the model may invoke.
type ToolDef struct {
	Name        string
	Description string
	Parameters  any // JSON Schema object describing the arguments
}

// ToolCall is one function invocation emitted by the model.
type ToolCall struct {
	ID   string // call id (OpenAI); synthesized for Ollama
	Name string // function name
	Args string // JSON-encoded arguments object
}

// Options carries generation parameters. All fields are 0 when unset, meaning
// "use the provider default" (this keeps Request literals terse). Temperature
// is in tenths (e.g. 8 => 0.8) so config parsing can stay on integers.
type Options struct {
	Temperature int // temperature in tenths; 0 = provider default
	NumCtx      int // ollama context window in tokens; 0 = provider default
	NumPredict  int // max output tokens; 0 = provider default
}

// Usage is the token accounting one stream reported. Not every server answers
// it: Ollama sends the counts in its final chunk, OpenAI-compatible servers
// send them in a usage-only chunk after the finish_reason — with
// include_usage asked for — and a server that knows neither shape simply
// reports nothing. Zero means unknown, never zero tokens.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// Add folds another report in, for a session total built turn by turn.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		PromptTokens:     u.PromptTokens + o.PromptTokens,
		CompletionTokens: u.CompletionTokens + o.CompletionTokens,
		TotalTokens:      u.TotalTokens + o.TotalTokens,
	}
}

// Empty reports whether nothing was measured at all.
func (u Usage) Empty() bool { return u.PromptTokens == 0 && u.CompletionTokens == 0 }

// Request bundles the conversation, the tools available for one turn, and the
// optional generation parameters.
type Request struct {
	Messages []Message
	Tools    []ToolDef
	Options  Options
}

// Handler delivers the streamed content and, once complete, any tool calls
// the model produced.
type Handler struct {
	Delta     func(string)     // called for each content chunk
	ToolCalls func([]ToolCall) // called at most once per turn, if any
	// Usage is called at most once per turn, when the server reported
	// token counts. A stream cancelled mid-flight may never report.
	Usage func(Usage)
}

// Provider is the unified interface for all LLM backends.
type Provider interface {
	// Models returns available model tags from the server.
	Models(ctx context.Context) ([]string, error)
	// ChatStream streams a response for the request, invoking h.Delta for each
	// content chunk and h.ToolCalls when the model finishes with tool calls.
	ChatStream(ctx context.Context, req Request, h Handler) error
}

// ProviderType identifies a backend implementation.
type ProviderType string

const (
	OllamaProvider ProviderType = "ollama"
	OpenAIProvider ProviderType = "openai"
)

// Config holds the configuration for creating a provider.
type Config struct {
	Type   ProviderType // ollama | openai
	URL    string       // base URL
	Model  string       // model tag
	APIKey string       // API key (OpenAI only)
	// APIPath is the path prefix of the OpenAI-compatible endpoints. Almost
	// every server uses /v1, but Pollinations serves the same protocol under
	// /openai, so the prefix is configurable instead of hardcoded.
	APIPath string
	// ModelsPath overrides the model-list path when it differs from
	// APIPath + "/models" (Pollinations lists its text models at /models).
	ModelsPath string
	// ResponseTimeout bounds the wait for response headers on a chat request.
	// Zero means DefaultResponseTimeout; the free public tiers routinely miss
	// a 30s window on a tool round that re-sends the whole transcript.
	ResponseTimeout time.Duration
}

// Stream timeouts are deliberately split: the header wait is bounded so a
// dead server cannot pin a chat forever, while the body itself has no overall
// deadline — a long generation must not be cut off mid-answer. Cancellation
// is driven by the request context (ctx), which the editor wires to Esc.
const (
	connectTimeout    = 10 * time.Second
	responseHdrTimout = 30 * time.Second
)

// DefaultResponseTimeout is the header wait a provider uses when the config
// leaves it unset.
const DefaultResponseTimeout = responseHdrTimout

// freeTierHeaderTimeout is the first-token budget of a keyless public tier.
// Those endpoints serve one request at a time per IP, so a silent wait there is
// a queue rather than a dead socket: the generic 30s cut a slow tool round into
// a retry the server then answered with 429 ("your previous request is still
// running").
const freeTierHeaderTimeout = 120 * time.Second

// isPollinationsHost reports whether host[:port] points at the public
// Pollinations hosts (text.pollinations.ai, gen.pollinations.ai, …). The port,
// when present, is not part of the match.
func isPollinationsHost(host string) bool {
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	return host == "pollinations.ai" || strings.HasSuffix(host, ".pollinations.ai")
}

// defaultHeaderTimeout picks the header wait for a host that has no configured
// one. Only the keyless tiers get the long budget; a paid endpoint that has not
// answered in 30s is worth reporting.
func defaultHeaderTimeout(host string) time.Duration {
	if isPollinationsHost(host) {
		return freeTierHeaderTimeout
	}
	return responseHdrTimout
}

// newHTTPClient builds the shared client. No http.Client.Timeout is set,
// because it would also abort an in-flight stream. headerTimeout bounds the
// wait for response headers; <= 0 means the default.
func newHTTPClient(headerTimeout time.Duration) *http.Client {
	if headerTimeout <= 0 {
		headerTimeout = responseHdrTimout
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: connectTimeout}).DialContext,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: headerTimeout,
			ExpectContinueTimeout: time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

// NewProvider creates a Provider based on the given config.
// hostOf returns the host[:port] of a base URL, for the per-host request gate.
// An unparsable URL yields the whole string, which only costs gate sharing.
func hostOf(u string) string {
	if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return u
}

// normalizeProviderURL corrects the Pollinations domain mix-up: the advertised
// https://pollinations.ai is the landing site, not the API — a POST there never
// returns headers and the caller only sees the cryptic "timeout awaiting
// response headers". The OpenAI-compatible endpoint lives on
// text.pollinations.ai, so the bare domain is rewritten to it.
func normalizeProviderURL(u string) string {
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return u
	}
	switch parsed.Hostname() {
	case "pollinations.ai", "www.pollinations.ai":
		host := "text.pollinations.ai"
		if p := parsed.Port(); p != "" {
			host += ":" + p
		}
		parsed.Host = host
	}
	return parsed.String()
}

// ConfigFor builds a provider configuration from the flat settings the editor
// stores in `[ai]`. It is what `dmed doctor` and the chat both call, so the
// endpoint a doctor probe names is the endpoint the chat would dial — including
// the non-/v1 APIPath and ModelsPath a Pollinations-style provider needs.
func ConfigFor(kind ProviderType, url, model, key, apiPath, modelsPath string, timeout time.Duration) Config {
	return Config{
		Type:            kind,
		URL:             url,
		Model:           model,
		APIKey:          key,
		APIPath:         apiPath,
		ModelsPath:      modelsPath,
		ResponseTimeout: timeout,
	}
}

func NewProvider(cfg Config) Provider {
	if cfg.URL == "" {
		switch cfg.Type {
		case OpenAIProvider:
			cfg.URL = "https://api.openai.com"
		default:
			cfg.URL = "http://localhost:11434"
		}
	}
	cfg.URL = strings.TrimRight(cfg.URL, "/")
	// The provider appends /v1/... paths itself; beginners pasting endpoints
	// like https://api.deepseek.com/v1 (or LM Studio's advertised URL) would
	// otherwise hit /v1/v1/chat/completions. Strip a trailing /v1 so both the
	// bare origin and the full endpoint form work.
	if cfg.Type == OpenAIProvider && strings.HasSuffix(cfg.URL, "/v1") {
		cfg.URL = strings.TrimSuffix(cfg.URL, "/v1")
	}
	if cfg.Type == OpenAIProvider {
		cfg.URL = normalizeProviderURL(cfg.URL)
	}

	host := hostOf(cfg.URL)
	headerTimeout := cfg.ResponseTimeout
	if headerTimeout <= 0 {
		headerTimeout = defaultHeaderTimeout(host)
	}
	httpClient := newHTTPClient(headerTimeout)
	switch cfg.Type {
	case OpenAIProvider:
		apiPath := "/" + strings.Trim(cfg.APIPath, "/")
		if apiPath == "/" {
			apiPath = "/v1"
		}
		modelsPath := apiPath + "/models"
		if p := "/" + strings.Trim(cfg.ModelsPath, "/"); cfg.ModelsPath != "" {
			modelsPath = p
		}
		// Pollinations' Classic text API serves chat completions at
		// POST /openai itself (the docs also name /v1/chat/completions). An
		// /openai/… tail is that worker's prompt-path route, not an OpenAI
		// path prefix: appending /chat/completions there only happens to work
		// while the body's messages override the path prompt, so use the
		// documented endpoint.
		chatPath := apiPath + "/chat/completions"
		if isPollinationsHost(host) && apiPath == "/openai" {
			chatPath = apiPath
		}
		return &openAIProvider{
			url:        cfg.URL,
			host:       host,
			apiPath:    apiPath,
			chatPath:   chatPath,
			modelsPath: modelsPath,
			model:      cfg.Model,
			apiKey:     cfg.APIKey,
			http:       httpClient,
		}
	default:
		return &ollamaProvider{
			url:   cfg.URL,
			model: cfg.Model,
			http:  httpClient,
		}
	}
}
