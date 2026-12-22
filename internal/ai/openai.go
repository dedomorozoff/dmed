package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// openAIProvider talks to an OpenAI-compatible API (POST <chatPath>, SSE).
// Compatible with: OpenAI, DeepSeek, Groq, Together, vLLM, LM Studio,
// Unsloth, Pollinations, etc. apiPath exists because "OpenAI-compatible" does
// not always mean "/v1": Pollinations serves the same JSON under /openai, and
// there /openai is the chat endpoint itself, so chatPath is kept separate from
// the prefix other servers compose a path from.
type openAIProvider struct {
	url        string
	host       string // for the per-host request gate
	apiPath    string // e.g. "/v1" or "/openai"
	chatPath   string // e.g. "/v1/chat/completions" or "/openai"
	modelsPath string // e.g. "/v1/models" or "/models"
	model      string
	apiKey     string
	http       *http.Client
}

// The keyless cloud tiers are strictly one-request-at-a-time per IP:
// Pollinations answers a second concurrent request with a 429 ("Queue full for
// IP"), and nothing in a single-user editor gains from pipelining chat, ghost
// text and agents to the same host anyway. Requests to one host therefore
// queue on a gate instead of failing; ctx cancellation (Esc) still cuts the
// wait short.
var (
	hostGatesMu sync.Mutex
	hostGates   = map[string]chan struct{}{}
)

func gateFor(host string) chan struct{} {
	hostGatesMu.Lock()
	defer hostGatesMu.Unlock()
	g, ok := hostGates[host]
	if !ok {
		g = make(chan struct{}, 1)
		hostGates[host] = g
	}
	return g
}

// acquireGate takes the host's single slot, or gives up when ctx ends first.
func acquireGate(ctx context.Context, g chan struct{}) error {
	select {
	case g <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// modelList covers the three shapes a "list your models" endpoint comes in:
// the OpenAI one ({"data":[{"id":...}]}), a bare array of objects (Pollinations
// returns [{"name":...}]) and a bare array of names. The last two are not
// OpenAI-compatible, but refusing them would leave the keyless provider with an
// empty list and no way to pick a model — a failure that looks like "the server
// has nothing", which is exactly the confusion this code exists to remove.
func (o *openAIProvider) modelList(data []byte) ([]string, error) {
	var envelope struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err == nil && len(envelope.Data) > 0 {
		names := make([]string, 0, len(envelope.Data))
		for _, m := range envelope.Data {
			if n := firstNonEmpty(m.ID, m.Name); n != "" {
				names = append(names, n)
			}
		}
		return names, nil
	}
	var objects []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &objects); err == nil && len(objects) > 0 {
		names := make([]string, 0, len(objects))
		for _, m := range objects {
			if n := firstNonEmpty(m.ID, m.Name); n != "" {
				names = append(names, n)
			}
		}
		return names, nil
	}
	var plain []string
	if err := json.Unmarshal(data, &plain); err == nil && len(plain) > 0 {
		out := make([]string, 0, len(plain))
		for _, n := range plain {
			if n = strings.TrimSpace(n); n != "" {
				out = append(out, n)
			}
		}
		return out, nil
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, err
	}
	// A well-formed but empty list is a valid answer, not an error.
	return []string{}, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func (p *openAIProvider) Models(ctx context.Context) ([]string, error) {
	g := gateFor(p.host)
	if err := acquireGate(ctx, g); err != nil {
		return nil, err
	}
	defer func() { <-g }()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url+p.modelsPath, nil)
	if err != nil {
		return nil, err
	}
	p.setAuth(req)
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, providerError(resp.Status, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxModelList))
	if err != nil {
		return nil, err
	}
	return p.modelList(data)
}

// maxModelList caps the model list: a local Ollama can report dozens, and the
// answer only has to be readable by a person choosing from it.
const maxModelList = 1 << 20 // 1 MiB

// guestBearer is sent when no API key is configured. Some keyless endpoints
// (Pollinations) ignore the value but reject a request that carries no
// Authorization header at all — answering it with an error instead of the
// completion — so a placeholder always goes out. Servers that do not care
// about the header simply ignore it.
const guestBearer = "guest"

func (p *openAIProvider) setAuth(r *http.Request) {
	if p.apiKey != "" {
		r.Header.Set("Authorization", "Bearer "+p.apiKey)
		return
	}
	r.Header.Set("Authorization", "Bearer "+guestBearer)
}

const (
	// streamRetryDelay is the pause before retrying a request whose headers
	// never arrived: the server is probably still generating the previous
	// answer rather than dead.
	streamRetryDelay = 3 * time.Second
	// streamBusyDelay is the first pause when the server says it is still
	// working (429); it doubles on the next attempt.
	streamBusyDelay = 10 * time.Second
	// streamAttempts bounds the whole sequence, so a dead endpoint still fails
	// in a bounded time and Esc is never more than one cancel away.
	streamAttempts = 3
)

// postStream sends the chat request, waiting out a busy single-slot server
// instead of failing. The free tiers answer one request at a time per IP, so
// the natural failure modes are "your previous request is still running" (429)
// and a header wait that expires while the server is still busy with that
// previous request. Nothing has streamed in either case — no delta can have
// been delivered — so sending the same body again cannot duplicate output. A
// request the user cancelled (Esc) is never retried.
func (p *openAIProvider) postStream(ctx context.Context, payload []byte) (*http.Response, error) {
	var lastErr error
	budget := streamBusyDelay
	for attempt := 0; attempt < streamAttempts; attempt++ {
		if attempt > 0 {
			wait := streamRetryDelay
			if lastErr != nil && busy(lastErr) {
				wait = budget
				budget *= 2
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, p.url+p.chatPath, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		r.Header.Set("Content-Type", "application/json")
		p.setAuth(r)
		resp, err := p.http.Do(r)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil || !headerTimeout(err) {
				return nil, err
			}
			continue
		}
		if resp.StatusCode == http.StatusServiceUnavailable {
			// Same shape as 429 on the keyless tier: the slot is busy.
			lastErr = p.busyError(resp)
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests {
			lastErr = p.busyError(resp)
			if d := retryAfter(resp); d > 0 {
				budget = d
			}
			continue
		}
		// Anything else — a 402 free-limit notice, a 400 — is the server's
		// answer, not a queue to wait out: a daily quota cannot be retried
		// into working, so the caller gets the response and reports it.
		return resp, nil
	}
	return nil, lastErr
}

// busyError drains a "the slot is busy" response into the short message the
// chat shows. Its JSON body explains the provider's policy to a developer, not
// to someone waiting for an answer, so it is not pasted into the transcript.
func (p *openAIProvider) busyError(resp *http.Response) error {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return fmt.Errorf("%s is still answering the previous request (%s); wait a few seconds and retry", p.host, resp.Status)
}

// busy reports whether the last failure was the server saying "one at a time".
func busy(err error) bool {
	return strings.Contains(err.Error(), "still answering the previous request")
}

// providerError renders a non-200 answer for the transcript. OpenAI-shaped
// servers (Pollinations among them) put the human sentence in error.message;
// when the body carries none, the bounded raw body is kept as it was. Dumping
// the whole JSON envelope into the chat — the old shape — made a quota notice
// with a retry hint unreadable.
func providerError(status string, body []byte) error {
	msg := providerErrorMessage(body)
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	if msg == "" {
		return fmt.Errorf("openai %s", status)
	}
	return fmt.Errorf("openai %s: %s", status, msg)
}

// providerErrorMessage extracts error.message from the two shapes compatible
// servers use: {"error":{"message":"..."}} and {"error":"..."}.
func providerErrorMessage(body []byte) string {
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil || len(envelope.Error) == 0 {
		return ""
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(envelope.Error, &obj) == nil {
		return strings.TrimSpace(obj.Message)
	}
	var s string
	if json.Unmarshal(envelope.Error, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

// retryAfter reads the standard Retry-After hint (whole seconds), 0 when the
// server sent none.
func retryAfter(resp *http.Response) time.Duration {
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 120 {
		return time.Duration(n) * time.Second
	}
	return 0
}

// headerTimeout reports whether the transport gave up waiting for the response
// headers, which is the one failure where a retry cannot duplicate output.
func headerTimeout(err error) bool {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout awaiting response headers")
}

func (p *openAIProvider) ChatStream(ctx context.Context, req Request, h Handler) error {
	body := map[string]any{
		"model":    p.model,
		"messages": openAIMessages(req.Messages),
		"stream":   true,
	}
	if len(req.Tools) > 0 {
		body["tools"] = openAITools(req.Tools)
	}
	if req.Options.Temperature > 0 {
		body["temperature"] = float32(req.Options.Temperature) / 10
	}
	if req.Options.NumPredict > 0 {
		body["max_tokens"] = req.Options.NumPredict
	}
	if h.Usage != nil {
		// The usage-only final chunk arrives only when asked for; a server
		// that does not know the field ignores it (or answers without it),
		// which reads as "no report", never as a failure.
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	gate := gateFor(p.host)
	if err := acquireGate(ctx, gate); err != nil {
		return err
	}
	defer func() { <-gate }()
	resp, err := p.postStream(ctx, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return providerError(resp.Status, b)
	}

	// Tool calls stream incrementally: each chunk carries a partial index,
	// and the id/name/arguments pieces must be assembled in order.
	type accTool struct {
		id   string
		name string
		args strings.Builder
	}
	acc := map[int]*accTool{}
	var order []int

	flushTools := func() {
		if h.ToolCalls == nil {
			return
		}
		calls := make([]ToolCall, 0, len(order))
		for _, idx := range order {
			a := acc[idx]
			if a == nil || a.name == "" {
				continue
			}
			calls = append(calls, ToolCall{ID: a.id, Name: a.name, Args: a.args.String()})
		}
		if len(calls) > 0 {
			h.ToolCalls(calls)
		}
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		// See ollama.ChatStream: the stream body has no deadline, so ctx
		// cancellation is what makes Esc stop a generation promptly.
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Text()
		// SSE format: "data: {...}" or "data: [DONE]"
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			flushTools()
			return nil
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
				TotalTokens      int `json:"total_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue // skip malformed lines
		}
		if chunk.Error != nil {
			return fmt.Errorf("openai: %s", chunk.Error.Message)
		}
		// The usage chunk carries no choices and arrives after the
		// finish_reason one, so it is read ahead of the empty-choices skip.
		// Some servers end the stream right there without [DONE].
		if chunk.Usage != nil && h.Usage != nil {
			h.Usage(Usage{
				PromptTokens:     chunk.Usage.PromptTokens,
				CompletionTokens: chunk.Usage.CompletionTokens,
				TotalTokens:      chunk.Usage.TotalTokens,
			})
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		if d.Content != "" && h.Delta != nil {
			h.Delta(d.Content)
		}
		for _, tc := range d.ToolCalls {
			a, ok := acc[tc.Index]
			if !ok {
				a = &accTool{}
				acc[tc.Index] = a
				order = append(order, tc.Index)
			}
			if tc.ID != "" {
				a.id = tc.ID
			}
			if tc.Function.Name != "" {
				a.name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				a.args.WriteString(tc.Function.Arguments)
			}
		}
		if chunk.Choices[0].FinishReason != nil {
			flushTools()
			// Keep reading: the usage chunk follows the finish_reason one,
			// then [DONE] — or a silent end of stream. Returning here would
			// always lose the report, so the accumulator is drained instead
			// and a later [DONE] flush finds nothing to re-emit.
			acc = map[int]*accTool{}
			order = nil
			continue
		}
	}
	return sc.Err()
}

// openAIMsg is the wire form of a single message for /v1/chat/completions.
type openAIMsg struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// openAIMessages maps ai.Message to the OpenAI wire format. Assistant
// messages with tool_calls use a null content; role "tool" messages use the
// matching tool_call_id.
func openAIMessages(msgs []Message) []openAIMsg {
	out := make([]openAIMsg, 0, len(msgs))
	for _, m := range msgs {
		if m.Role == "tool" {
			out = append(out, openAIMsg{Role: "tool", ToolCallID: m.ToolCallID, Content: strPtr(m.Content)})
			continue
		}
		var content *string
		if len(m.ToolCalls) > 0 {
			content = nil // OpenAI requires null content when tool_calls present
		} else {
			content = strPtr(m.Content)
		}
		o := openAIMsg{Role: m.Role, Content: content}
		if len(m.ToolCalls) > 0 {
			tcs := make([]openAIToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				tcs = append(tcs, openAIToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openAIFunction{
						Name:      tc.Name,
						Arguments: tc.Args,
					},
				})
			}
			o.ToolCalls = tcs
		}
		out = append(out, o)
	}
	return out
}

func strPtr(s string) *string { return &s }

// openAITools maps ToolDef to the OpenAI tools array format.
func openAITools(tools []ToolDef) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"parameters":  t.Parameters,
			},
		})
	}
	return out
}
