package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dmed/internal/debug"
)

// Diagnostic represents a compiler error, warning, or hint.
type Diagnostic struct {
	Line     int // 0-indexed
	Col      int // 0-indexed
	EndLine  int // 0-indexed
	EndCol   int // 0-indexed
	Severity int // 1: Error, 2: Warning, 3: Info, 4: Hint
	Message  string
	Source   string
}

// Location represents a target location in a file.
type Location struct {
	Path string
	Line int // 0-indexed
	Col  int // 0-indexed
}

// CompletionItem is a single LSP textDocument/completion candidate.
type CompletionItem struct {
	Label  string
	Kind   int
	Detail string
}

// Client is a JSON-RPC 2.0 LSP client over stdin/stdout.
type Client struct {
	cmd         *exec.Cmd
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	nextID      int64
	rootURI     string
	mu          sync.Mutex
	writeMu     sync.Mutex    // serializes ALL writes + the didOpen transition
	initDone    chan struct{} // closed once the initialize handshake finished
	pending     map[int64]chan json.RawMessage
	opened      map[string]bool
	versions    map[string]int
	diagnostics map[string][]Diagnostic
	diagMu      sync.RWMutex
	onDiag      func(path string, diags []Diagnostic)
	dead        atomic.Bool // the server process exited; calls fail fast
	closing     atomic.Bool // Close was called: the exit is not a crash
	closedLive  atomic.Bool // ...and the server was still running at that point
	log         stderrLog
	onExit      func(exit, log string)
	stdoutDone  chan struct{} // closed when the protocol reader hit EOF
	stderrDone  chan struct{} // closed when the stderr tail stopped growing
	exitMu      sync.Mutex
	exitText    string // how the process ended; "" while it runs
	// workspaceSymbols is what the server answered about the capability. A
	// server without it gets no request at all: `workspace/symbol` would come
	// back either as an error or, worse, as an empty list that reads like "no
	// symbols in this project".
	workspaceSymbols atomic.Bool
	// rangeFormatting is the server's answer to documentRangeFormattingProvider.
	// Without it a selection is formatted by the whole-document request
	// instead, which still lays the selection out — the request is just wider
	// than the one the human made.
	rangeFormatting atomic.Bool
}

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      *int64      `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Start launches the language server command (e.g. "gopls") with project root.
func Start(serverCmd string, args []string, rootDir string, onDiag func(path string, diags []Diagnostic), onExit func(exit, log string)) (*Client, error) {
	cmd := exec.Command(serverCmd, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, err
	}

	rootAbs, _ := filepath.Abs(rootDir)
	rootURI := pathToURI(rootAbs)

	c := &Client{
		cmd:         cmd,
		stdin:       stdin,
		stdout:      stdout,
		rootURI:     rootURI,
		initDone:    make(chan struct{}),
		pending:     make(map[int64]chan json.RawMessage),
		opened:      make(map[string]bool),
		versions:    make(map[string]int),
		diagnostics: make(map[string][]Diagnostic),
		onDiag:      onDiag,
		onExit:      onExit,
		stdoutDone:  make(chan struct{}),
		stderrDone:  make(chan struct{}),
	}

	// The process is supervised by three goroutines: one drains stdout (the
	// protocol), one drains stderr (the explanation), one reaps the process
	// once both are done. Without the stderr reader a server that fails to
	// start says nothing at all.
	go debug.CapturePanicReport(func() {
		defer close(c.stdoutDone)
		c.readLoop()
	})
	go debug.CapturePanicReport(func() { c.captureStderr(stderr) })
	go debug.CapturePanicReport(c.reap)
	go debug.CapturePanicReport(c.initialize)

	return c, nil
}

func pathToURI(path string) string {
	// Replace backslashes on every host: filepath.ToSlash only does so under
	// Windows, and drive-letter paths must map to file:///C:/... identically
	// regardless of where the editor or a test runs.
	path = strings.ReplaceAll(path, "\\", "/")
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return "file://" + (&url.URL{Path: path}).EscapedPath()
}

func uriToPath(uriStr string) string {
	u, err := url.Parse(uriStr)
	if err != nil {
		return uriStr
	}
	path := u.Path
	// On Windows, file:///c:/path -> c:/path
	if len(path) > 2 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func (c *Client) initialize() {
	params := map[string]interface{}{
		"processId": nil,
		"rootUri":   c.rootURI,
		"capabilities": map[string]interface{}{
			"textDocument": map[string]interface{}{
				"definition":      map[string]interface{}{"dynamicRegistration": false},
				"hover":           map[string]interface{}{"dynamicRegistration": false},
				"formatting":      map[string]interface{}{"dynamicRegistration": false},
				"rangeFormatting": map[string]interface{}{"dynamicRegistration": false},
				"completion":      map[string]interface{}{"dynamicRegistration": false},
			},
			"workspace": map[string]interface{}{
				"symbol": map[string]interface{}{"dynamicRegistration": false},
			},
		},
	}
	res, _ := c.call("initialize", params)
	c.workspaceSymbols.Store(parseWorkspaceSymbolCapability(res))
	c.rangeFormatting.Store(parseRangeFormattingCapability(res))
	_ = c.notify("initialized", map[string]interface{}{})
	// Only now may other messages (didOpen/didChange/completion) be written:
	// gopls accepts them only after the initialize handshake, and messages that
	// arrive beforehand make the first completion hang until it times out.
	close(c.initDone)
}

func (c *Client) Close() error {
	// Record the intent before the kill: reap reads this flag to tell a server
	// the editor shut down from one that crashed. A client the reader already
	// declared dead was not killed by this call, so its own exit status stands.
	c.closedLive.Store(!c.dead.Load())
	c.closing.Store(true)
	_ = c.notify("exit", nil)
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.stdout != nil {
		_ = c.stdout.Close()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	return nil
}

func (c *Client) readLoop() {
	r := bufio.NewReader(c.stdout)
	for {
		// Read Content-Length header
		contentLength := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				c.closePending()
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				parts := strings.Split(line, ":")
				if len(parts) >= 2 {
					contentLength, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
				}
			}
		}
		if contentLength <= 0 {
			continue
		}
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(r, body); err != nil {
			c.closePending()
			return
		}

		var resp rpcResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			continue
		}

		if resp.ID != nil {
			c.mu.Lock()
			ch, ok := c.pending[*resp.ID]
			delete(c.pending, *resp.ID)
			c.mu.Unlock()
			if ok {
				ch <- resp.Result
			}
		} else if resp.Method != "" {
			c.handleNotification(resp.Method, resp.Params)
		}
	}
}

func (c *Client) handleNotification(method string, params json.RawMessage) {
	if method == "textDocument/publishDiagnostics" {
		var diagParams struct {
			URI         string `json:"uri"`
			Diagnostics []struct {
				Range struct {
					Start struct {
						Line      int `json:"line"`
						Character int `json:"character"`
					} `json:"start"`
					End struct {
						Line      int `json:"line"`
						Character int `json:"character"`
					} `json:"end"`
				} `json:"range"`
				Severity int    `json:"severity"`
				Message  string `json:"message"`
				Source   string `json:"source"`
			} `json:"diagnostics"`
		}
		if err := json.Unmarshal(params, &diagParams); err == nil {
			path := uriToPath(diagParams.URI)
			var diags []Diagnostic
			for _, d := range diagParams.Diagnostics {
				diags = append(diags, Diagnostic{
					Line:     d.Range.Start.Line,
					Col:      d.Range.Start.Character,
					EndLine:  d.Range.End.Line,
					EndCol:   d.Range.End.Character,
					Severity: d.Severity,
					Message:  d.Message,
					Source:   d.Source,
				})
			}
			c.diagMu.Lock()
			c.diagnostics[path] = diags
			c.diagMu.Unlock()

			if c.onDiag != nil {
				c.onDiag(path, diags)
			}
		}
	}
}

func (c *Client) GetDiagnostics(path string) []Diagnostic {
	abs, _ := filepath.Abs(path)
	c.diagMu.RLock()
	defer c.diagMu.RUnlock()
	return c.diagnostics[abs]
}

// DidChangeWatchedFiles tells the server that files changed outside the
// editor (a watcher event, an agent commit past the open tabs). Servers use
// it to drop their file caches — without it gopls keeps serving stale
// diagnostics for a file the working tree no longer holds. An empty changes
// list sends nothing.
func (c *Client) DidChangeWatchedFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	changes := make([]map[string]interface{}, 0, len(paths))
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		changes = append(changes, map[string]interface{}{"uri": pathToURI(abs)})
	}
	if len(changes) == 0 {
		return
	}
	_ = c.notify("workspace/didChangeWatchedFiles", map[string]interface{}{
		"changes": changes,
	})
}

// callTimeout bounds how long call blocks waiting for a server response. It
// must stay generous: on a cold start gopls indexes the whole module graph
// before it can answer the first completion, which can take close to a minute
// on a slow machine. Calls run off the UI thread, so a long cap costs nothing
// interactively and only turns a genuinely hung server into an error.
const callTimeout = 60 * time.Second

// closePending unblocks every call still waiting for a response. Called from
// the read loop once the server process dies, so callers error out promptly
// instead of draining the full timeout. It also marks the client dead, which
// Alive reports so the editor can respawn the server on the next request.
func (c *Client) closePending() {
	c.dead.Store(true)
	c.mu.Lock()
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

// Alive reports whether the server process is still expected to answer.
// A client whose read loop hit EOF is dead; the editor drops it and lazily
// starts a fresh one on the next LSP request (auto-restart of a crashed
// server).
func (c *Client) Alive() bool { return !c.dead.Load() }

func (c *Client) call(method string, params interface{}) (json.RawMessage, error) {
	// All requests must wait for the initialize handshake: gopls processes
	// initialize first and will not answer completion/definition requests that
	// arrive before it. Without this gate the first completion races the init
	// goroutine and times out.
	if method != "initialize" {
		select {
		case <-c.initDone:
		case <-time.After(callTimeout):
			return nil, fmt.Errorf("lsp: %s timed out before initialize", method)
		}
	}
	id := atomic.AddInt64(&c.nextID, 1)
	ch := make(chan json.RawMessage, 1)

	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()

	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}

	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	c.writeMu.Lock()
	_, err = c.stdin.Write(append([]byte(header), data...))
	c.writeMu.Unlock()
	if err != nil {
		return nil, err
	}

	select {
	case res, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("lsp: %s server closed", method)
		}
		return res, nil
	case <-time.After(callTimeout):
		return nil, fmt.Errorf("lsp: %s timed out", method)
	}
}

func (c *Client) notify(method string, params interface{}) error {
	// No live transport: a stub client in tests (or a closed one). Drop the
	// notification instead of stalling every caller on the initialize
	// handshake of a dead session.
	if c.stdin == nil {
		return nil
	}
	// Notifications are also gated on the initialize handshake. A didOpen
	// written before initialize makes gopls never answer the subsequent
	// completion; DidChange may be issued by any goroutine at any time, so
	// every write path must wait, not just the request path.
	if method != "initialized" && method != "exit" {
		select {
		case <-c.initDone:
		case <-time.After(callTimeout):
			return fmt.Errorf("lsp: %s timed out before initialize", method)
		}
	}
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	c.writeMu.Lock()
	_, err = c.stdin.Write(append([]byte(header), data...))
	c.writeMu.Unlock()
	return err
}

// EnsureOpened sends textDocument/didOpen for path exactly once. The eager
// goroutine in the editor and the lazy request goroutines may race; holding
// writeMu across the "decide to open → written → marked" span guarantees a
// later didChange can never hit the pipe before didOpen, which gopls would
// silently drop and resurface as an empty completion.
func (c *Client) EnsureOpened(path, languageID, text string) error {
	// didOpen must never reach gopls before initialize: it would hang the
	// first completion. Wait for the handshake first, then serialize the write
	// against didChange via writeMu.
	if c.stdin == nil {
		return nil
	}
	select {
	case <-c.initDone:
	case <-time.After(callTimeout):
		return fmt.Errorf("lsp: didOpen timed out before initialize")
	}
	abs, _ := filepath.Abs(path)
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	if c.opened[abs] {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	params := map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri":        pathToURI(abs),
			"languageId": languageID,
			"version":    1,
			"text":       text,
		},
	}
	req := rpcRequest{
		JSONRPC: "2.0",
		Method:  "textDocument/didOpen",
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(data))
	_, err = c.stdin.Write(append([]byte(header), data...))
	if err == nil {
		c.mu.Lock()
		c.opened[abs] = true
		c.mu.Unlock()
	}
	return err
}

// DidOpen informs the server that a document was opened.
func (c *Client) DidOpen(path, languageID, text string) {
	_ = c.EnsureOpened(path, languageID, text)
}

// DidChange informs the server that a document was edited. Versions bump
// monotonically per document; gopls ignores changes that do not follow the
// last version it saw, and the editor fires these from many goroutines.
func (c *Client) DidChange(path, text string, _ int) {
	if c.stdin == nil {
		// Stub or already-closed transport: nothing to notify, and bumping
		// bookkeeping for a session that never existed would be noise.
		return
	}
	abs, _ := filepath.Abs(path)
	c.mu.Lock()
	c.versions[abs]++
	v := c.versions[abs]
	c.mu.Unlock()
	_ = c.notify("textDocument/didChange", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri":     pathToURI(abs),
			"version": v,
		},
		"contentChanges": []map[string]interface{}{
			{"text": text},
		},
	})
}

// Completion requests textDocument/completion at the given position.
// Returns an empty (non-nil) slice when the server has no suggestions.
func (c *Client) Completion(path string, line, col int) ([]CompletionItem, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/completion", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"context": map[string]interface{}{"triggerKind": 1}, // Invoked
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}

	// Result is either []CompletionItem or {isIncomplete, items:[...]}.
	var items []CompletionItem
	if err := json.Unmarshal(res, &items); err == nil && items != nil {
		return items, nil
	}
	var wrap struct {
		Items []CompletionItem `json:"items"`
	}
	if err := json.Unmarshal(res, &wrap); err == nil {
		return wrap.Items, nil
	}
	return nil, nil
}

// Definition requests the jump target for Go to Definition.
func (c *Client) Definition(path string, line, col int) (*Location, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/definition", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}

	// Definition can return Location or []Location
	var loc struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &loc); err == nil && loc.URI != "" {
		return &Location{
			Path: uriToPath(loc.URI),
			Line: loc.Range.Start.Line,
			Col:  loc.Range.Start.Character,
		}, nil
	}

	var locs []struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &locs); err == nil && len(locs) > 0 {
		return &Location{
			Path: uriToPath(locs[0].URI),
			Line: locs[0].Range.Start.Line,
			Col:  locs[0].Range.Start.Character,
		}, nil
	}

	return nil, nil
}

// Hover is the reply of textDocument/hover: the rendered markdown of the
// symbol under the cursor and the range it covers. Both fields are optional
// in the protocol; an empty Contents means "nothing to show".
type Hover struct {
	Contents string
	// Range is 0-indexed buffer coordinates (start line/col, end line/col).
	Line     int
	Col      int
	EndLine  int
	EndCol   int
	HasRange bool
}

// SymbolKind names are the LSP SymbolKind numbers; the editor renders a
// handful of them as glyphs and falls back to the number's common name.
type DocumentSymbol struct {
	Name      string
	Kind      int
	Line      int // 0-indexed range start
	Col       int
	EndLine   int
	Detail    string
	Children  []DocumentSymbol
	Selection int // the range.start.line the outline sorts by (same as Line)
}

// rawSymbol is the wire shape of one hierarchical DocumentSymbol (children
// nested as raw JSON, so one named type can recurse without pointer gymnastics).
type rawSymbol struct {
	Name   string `json:"name"`
	Kind   int    `json:"kind"`
	Detail string `json:"detail"`
	Range  struct {
		Start struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"start"`
		End struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"end"`
	} `json:"range"`
	Children []json.RawMessage `json:"children"`
}

// DocumentSymbols returns the flat symbol list of a document. The reply shape
// is either DocumentSymbol[] (hierarchical, each with a range + selectionRange
// and optional children) or SymbolInformation[] (flat, location-based); both
// are parsed, the hierarchical tree is flattened in document order.
func (c *Client) DocumentSymbols(path string) ([]DocumentSymbol, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/documentSymbol", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": pathToURI(abs)},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	// Hierarchical shape first: [{name, kind, range{...}, children:[...], detail}].
	var hier []rawSymbol
	if err := json.Unmarshal(res, &hier); err == nil && len(hier) > 0 && hier[0].Range.End.Line != 0 {
		var out []DocumentSymbol
		var walk func(raws []rawSymbol)
		walk = func(raws []rawSymbol) {
			for _, r := range raws {
				out = append(out, DocumentSymbol{
					Name:    r.Name,
					Kind:    r.Kind,
					Detail:  r.Detail,
					Line:    r.Range.Start.Line,
					Col:     r.Range.Start.Character,
					EndLine: r.Range.End.Line,
				})
				if len(r.Children) > 0 {
					var kids []rawSymbol
					if err := json.Unmarshal([]byte("["+strings.Join(rawJSONs(r.Children), ",")+"]"), &kids); err == nil {
						walk(kids)
					}
				}
			}
		}
		walk(hier)
		if len(out) > 0 {
			sort.Slice(out, func(i, j int) bool { return out[i].Line < out[j].Line })
			return out, nil
		}
	}
	// Flat SymbolInformation shape: [{name, kind, location{uri, range}}].
	var flat []struct {
		Name     string `json:"name"`
		Kind     int    `json:"kind"`
		Location struct {
			Range struct {
				Start struct {
					Line      int `json:"line"`
					Character int `json:"character"`
				} `json:"start"`
				End struct {
					Line      int `json:"line"`
					Character int `json:"character"`
				} `json:"end"`
			} `json:"range"`
		} `json:"location"`
	}
	if err := json.Unmarshal(res, &flat); err == nil {
		var out []DocumentSymbol
		for _, r := range flat {
			out = append(out, DocumentSymbol{
				Name:    r.Name,
				Kind:    r.Kind,
				Line:    r.Location.Range.Start.Line,
				Col:     r.Location.Range.Start.Character,
				EndLine: r.Location.Range.End.Line,
			})
		}
		return out, nil
	}
	return nil, nil
}

// rawJSONs is a tiny helper: []json.RawMessage as []string for joining.
func rawJSONs(raws []json.RawMessage) []string {
	out := make([]string, len(raws))
	for i, r := range raws {
		out[i] = string(r)
	}
	return out
}

// References returns the locations referencing the symbol at (line, col).
// includeDecl controls whether the symbol's own declaration counts.
func (c *Client) References(path string, line, col int, includeDecl bool) ([]Location, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/references", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": pathToURI(abs)},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"context": map[string]interface{}{"includeDeclaration": includeDecl},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	var locs []struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &locs); err != nil {
		return nil, err
	}
	out := make([]Location, 0, len(locs))
	for _, l := range locs {
		out = append(out, Location{Path: uriToPath(l.URI), Line: l.Range.Start.Line, Col: l.Range.Start.Character})
	}
	return out, nil
}

// Hover asks for the hover information at (line, col). The reply is either
// null (nothing under the cursor) or {contents, range?}; contents is a string,
// a MarkupContent {value} or the legacy {language, value} pair.
func (c *Client) Hover(path string, line, col int) (*Hover, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/hover", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": pathToURI(abs)},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
	})
	if err != nil || len(res) == 0 || string(res) == "null" {
		return nil, err
	}
	var raw struct {
		Contents json.RawMessage `json:"contents"`
		Range    struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
			End struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"end"`
		} `json:"range"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	h := &Hover{}
	// contents: string | {value} | {language, value} | [legacy pairs]
	var s string
	if err := json.Unmarshal(raw.Contents, &s); err == nil {
		h.Contents = s
	} else {
		var mk struct {
			Value string `json:"value"`
		}
		if err := json.Unmarshal(raw.Contents, &mk); err == nil {
			h.Contents = mk.Value
		} else {
			var legacy struct {
				Language string `json:"language"`
				Value    string `json:"value"`
			}
			if err := json.Unmarshal(raw.Contents, &legacy); err == nil {
				h.Contents = legacy.Value
			}
		}
	}
	if raw.Range.End.Line != 0 || raw.Range.Start.Line != 0 {
		h.Line, h.Col = raw.Range.Start.Line, raw.Range.Start.Character
		h.EndLine, h.EndCol = raw.Range.End.Line, raw.Range.End.Character
		h.HasRange = true
	}
	if strings.TrimSpace(h.Contents) == "" {
		return nil, nil
	}
	return h, nil
}

// Signature is one overload of a call: the label the server wants printed and
// the parameters in the order that label names them.
type Signature struct {
	Label  string
	Params []string
	// Active is the parameter the caret sits in, -1 when the server does not
	// say. The help-level index is the default; a signature may override it.
	Active int
	Doc    string
}

// SignatureHelp is what the server knows about the call at a position. A nil
// help means "not inside a call" and is the common answer, not a failure.
type SignatureHelp struct {
	Signatures []Signature
	Active     int // index into Signatures, never out of range
}

// SignatureHelp asks for the parameter list of the call at a position. trigger
// is the character that opened the request ("(" or ","), and it rides the
// wire as the LSP trigger context so a server can answer "not here" without
// treating the request as an error.
func (c *Client) SignatureHelp(path string, line, col int, trigger string) (*SignatureHelp, error) {
	abs, _ := filepath.Abs(path)
	ctx := map[string]interface{}{"triggerKind": 1} // Invoked
	if trigger != "" {
		ctx = map[string]interface{}{"triggerKind": 2, "triggerCharacter": trigger} // TriggerCharacter
	}
	res, err := c.call("textDocument/signatureHelp", map[string]interface{}{
		"textDocument": map[string]interface{}{"uri": pathToURI(abs)},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"context": ctx,
	})
	if err != nil || len(res) == 0 || string(res) == "null" {
		return nil, err
	}
	return parseSignatureHelp(res)
}

// parseSignatureHelp reads the reply. It is split out because the shapes a
// server sends here differ in two places that are easy to get wrong: a
// parameter label is a string or a [start,end] pair of offsets into the
// signature label, and activeParameter may sit on the help or on one overload.
func parseSignatureHelp(res json.RawMessage) (*SignatureHelp, error) {
	var raw struct {
		Signatures []struct {
			Label         string          `json:"label"`
			Documentation json.RawMessage `json:"documentation"`
			Parameters    []struct {
				Label json.RawMessage `json:"label"`
			} `json:"parameters"`
			ActiveParameter *int `json:"activeParameter"`
		} `json:"signatures"`
		ActiveSignature *int `json:"activeSignature"`
		ActiveParameter *int `json:"activeParameter"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil, err
	}
	h := &SignatureHelp{}
	if raw.ActiveSignature != nil {
		h.Active = *raw.ActiveSignature
	}
	for _, rs := range raw.Signatures {
		sig := Signature{Label: rs.Label, Active: -1, Doc: markupText(rs.Documentation)}
		if raw.ActiveParameter != nil {
			sig.Active = *raw.ActiveParameter
		}
		if rs.ActiveParameter != nil {
			sig.Active = *rs.ActiveParameter
		}
		for _, p := range rs.Parameters {
			if label := paramLabel(p.Label, rs.Label); label != "" {
				sig.Params = append(sig.Params, label)
			}
		}
		h.Signatures = append(h.Signatures, sig)
	}
	if len(h.Signatures) == 0 {
		return nil, nil
	}
	// Clamp rather than trust: an index past the list would make the caller
	// paint an empty row and call it a signature.
	if h.Active < 0 || h.Active >= len(h.Signatures) {
		h.Active = 0
	}
	return h, nil
}

// paramLabel is one parameter's text: either the string the server sent, or
// the slice of the signature's label the [start,end] offsets name.
func paramLabel(raw json.RawMessage, sigLabel string) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var span [2]int
	if err := json.Unmarshal(raw, &span); err != nil {
		return ""
	}
	runes := []rune(sigLabel)
	start, end := span[0], span[1]
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start >= end {
		return ""
	}
	return string(runes[start:end])
}

// markupText reads the two documentation shapes: a bare string, or a
// MarkupContent {kind, value}. Anything else is "no documentation", which is
// what the row then shows.
func markupText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var m struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &m); err == nil {
		return m.Value
	}
	return ""
}

// TextEdit is one replacement inside a document. Positions are 0-based;// StartCol/EndCol are LSP character offsets (UTF-16 code units, see
// ColToRune) because the protocol says so — convert at application time when
// the line's runes are available.
type TextEdit struct {
	StartLine int
	StartCol  int
	EndLine   int
	EndCol    int
	NewText   string
}

// WorkspaceEdit is the subset of LSP WorkspaceEdit the editor applies: the
// per-file edit lists, flattened from both the "changes" and
// "documentChanges" reply shapes.
type WorkspaceEdit struct {
	// Files maps an absolute path (URI already resolved) to its edits.
	Files map[string][]TextEdit
}

// CodeAction is one quick fix / refactor the server offers for a position.
type CodeAction struct {
	Title string
	Kind  string
	// Edit is nil for command-only actions: a plain editor has no command
	// dispatcher yet, so they are shown but refuse to run.
	Edit *WorkspaceEdit
}

// ColToRune converts an LSP character offset (UTF-16 code units) into a rune
// column of the given line. Beyond the BMP one rune is two UTF-16 units.
func ColToRune(line []rune, col16 int) int {
	if col16 <= 0 {
		return 0
	}
	units := 0
	for i, r := range line {
		if units >= col16 {
			return i
		}
		if r > 0xFFFF {
			units += 2
		} else {
			units++
		}
	}
	return len(line)
}

// SortedEdits returns the edits sorted right-to-left, so applying them one by
// one never shifts a later position.
func SortedEdits(edits []TextEdit) []TextEdit {
	out := make([]TextEdit, len(edits))
	copy(out, edits)
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.StartLine != b.StartLine {
			return a.StartLine > b.StartLine
		}
		return a.StartCol > b.StartCol
	})
	return out
}

// ApplyEditsToText applies the edits onto raw document text (they are sorted
// right-to-left inside) and returns the result. Handles multi-line ranges and
// multi-line insertions.
func ApplyEditsToText(text string, edits []TextEdit) string {
	lines := strings.Split(text, "\n")
	// \r stays part of its line: the server's positions do not count it
	// either, so line splits on "\n" keep positions aligned.
	for _, e := range SortedEdits(edits) {
		if e.StartLine < 0 || e.StartLine >= len(lines) || e.EndLine < e.StartLine || e.EndLine >= len(lines) {
			continue
		}
		sl, el := []rune(lines[e.StartLine]), []rune(lines[e.EndLine])
		sc := ColToRune(sl, e.StartCol)
		ec := ColToRune(el, e.EndCol)
		if sc > len(sl) || ec > len(el) {
			continue
		}
		ins := strings.Split(e.NewText, "\n")
		out := make([]string, 0, len(ins))
		for k, part := range ins {
			// Case order matters: with a single-line replacement both the
			// first and the last part are k == 0.
			switch {
			case k == 0 && k == len(ins)-1:
				out = append(out, string(sl[:sc])+part+string(el[ec:]))
			case k == 0:
				out = append(out, string(sl[:sc])+part)
			case k == len(ins)-1:
				out = append(out, part+string(el[ec:]))
			default:
				out = append(out, part)
			}
		}
		newLines := make([]string, 0, len(lines)-(e.EndLine-e.StartLine)+len(ins))
		newLines = append(newLines, lines[:e.StartLine]...)
		newLines = append(newLines, out...)
		newLines = append(newLines, lines[e.EndLine+1:]...)
		lines = newLines
	}
	return strings.Join(lines, "\n")
}

type rawEdit struct {
	Range struct {
		Start struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"start"`
		End struct {
			Line      int `json:"line"`
			Character int `json:"character"`
		} `json:"end"`
	} `json:"range"`
	NewText string `json:"newText"`
}

// parseWorkspaceEdit flattens the two WorkspaceEdit reply shapes: the plain
// "changes" map and "documentChanges" with a versioned textDocument.
func parseWorkspaceEdit(res json.RawMessage) *WorkspaceEdit {
	var raw struct {
		Changes         map[string][]rawEdit `json:"changes"`
		DocumentChanges []struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []rawEdit `json:"edits"`
		} `json:"documentChanges"`
	}
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil
	}
	out := &WorkspaceEdit{Files: map[string][]TextEdit{}}
	add := func(uri string, edits []rawEdit) {
		if uri == "" || len(edits) == 0 {
			return
		}
		p := uriToPath(uri)
		for _, e := range edits {
			out.Files[p] = append(out.Files[p], TextEdit{
				StartLine: e.Range.Start.Line,
				StartCol:  e.Range.Start.Character,
				EndLine:   e.Range.End.Line,
				EndCol:    e.Range.End.Character,
				NewText:   e.NewText,
			})
		}
	}
	for uri, edits := range raw.Changes {
		add(uri, edits)
	}
	for _, dc := range raw.DocumentChanges {
		add(dc.TextDocument.URI, dc.Edits)
	}
	if len(out.Files) == 0 {
		return nil
	}
	return out
}

// SupportsRangeFormatting reports whether the server declared
// documentRangeFormattingProvider. A server that did not gets no
// rangeFormatting request: the answer would be an error, and the editor can
// still format the whole document instead.
func (c *Client) SupportsRangeFormatting() bool { return c.rangeFormatting.Load() }

// parseRangeFormattingCapability reads documentRangeFormattingProvider, which
// the protocol allows to be a plain `true` or an options object. Presence of
// the object is the answer; an absent or false field is a no.
func parseRangeFormattingCapability(res json.RawMessage) bool {
	if len(res) == 0 {
		return false
	}
	var out struct {
		Capabilities struct {
			DocumentRangeFormattingProvider json.RawMessage `json:"documentRangeFormattingProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return false
	}
	return capabilityPresent(out.Capabilities.DocumentRangeFormattingProvider)
}

// capabilityPresent answers a capability that is either a bool or an options
// object: `false` and absence both mean no, anything else means yes.
func capabilityPresent(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var enabled bool
	if err := json.Unmarshal(raw, &enabled); err == nil {
		return enabled
	}
	var opts map[string]interface{}
	return json.Unmarshal(raw, &opts) == nil
}

// RangeFormat asks the server to lay out the given range (line/col in runes,
// the same units every other request here sends). The reply is the bare
// TextEdit array documentFormatting carries, so it parses the same way.
func (c *Client) RangeFormat(path string, startLine, startCol, endLine, endCol int) (*WorkspaceEdit, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/rangeFormatting", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"range": map[string]interface{}{
			"start": map[string]int{"line": startLine, "character": startCol},
			"end":   map[string]int{"line": endLine, "character": endCol},
		},
		"options": formattingOptions(),
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	return parseFormatEdits(res, abs), nil
}

// formattingOptions is what both format requests send: the server lays the text
// out with the options here, and the file's own .editorconfig policy is applied
// when the buffer is written, not by the formatter.
func formattingOptions() map[string]interface{} {
	return map[string]interface{}{"tabSize": 4, "insertSpaces": false}
}

// Format asks the server for the edits that lay the whole document out
// (documentFormattingProvider: gofmt via gopls, prettier via typescript-
// language-server, and every other server that implements the request). The
// reply is a bare TextEdit array — not the "changes"/"documentChanges"
// WorkspaceEdit shapes code actions and rename use — so it parses separately.
func (c *Client) Format(path string) (*WorkspaceEdit, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/formatting", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"options": formattingOptions(),
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	return parseFormatEdits(res, abs), nil
}

// parseFormatEdits turns the bare TextEdit array a formatting reply carries
// into a single-file WorkspaceEdit. Empty replies (null, empty array) are no
// edits, not an error. The key is spelled through the URI like rename and
// code actions do, so every WorkspaceEdit consumer sees the same spelling.
func parseFormatEdits(res json.RawMessage, path string) *WorkspaceEdit {
	var raws []rawEdit
	if err := json.Unmarshal(res, &raws); err != nil {
		return nil
	}
	if len(raws) == 0 {
		return nil
	}
	out := &WorkspaceEdit{Files: map[string][]TextEdit{}}
	p := uriToPath(pathToURI(path))
	for _, e := range raws {
		out.Files[p] = append(out.Files[p], TextEdit{
			StartLine: e.Range.Start.Line,
			StartCol:  e.Range.Start.Character,
			EndLine:   e.Range.End.Line,
			EndCol:    e.Range.End.Character,
			NewText:   e.NewText,
		})
	}
	return out
}

// Rename asks the server for the edits that rename the symbol at (line, col).
func (c *Client) Rename(path string, line, col int, newName string) (*WorkspaceEdit, error) {
	abs, _ := filepath.Abs(path)
	res, err := c.call("textDocument/rename", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"position": map[string]interface{}{
			"line":      line,
			"character": col,
		},
		"newName": newName,
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	return parseWorkspaceEdit(res), nil
}

// CodeActions returns the quick fixes and refactors the server offers at
// (line, col); a bare position works as a zero-width range there.
func (c *Client) CodeActions(path string, line, col int) ([]CodeAction, error) {
	abs, _ := filepath.Abs(path)
	pos := map[string]int{"line": line, "character": col}
	res, err := c.call("textDocument/codeAction", map[string]interface{}{
		"textDocument": map[string]interface{}{
			"uri": pathToURI(abs),
		},
		"range": map[string]interface{}{
			"start": pos,
			"end":   pos,
		},
		"context": map[string]interface{}{
			"diagnostics": []interface{}{},
		},
	})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	var raws []struct {
		Title string          `json:"title"`
		Kind  string          `json:"kind"`
		Edit  json.RawMessage `json:"edit"`
	}
	if err := json.Unmarshal(res, &raws); err != nil {
		return nil, err
	}
	var out []CodeAction
	for _, r := range raws {
		ca := CodeAction{Title: r.Title, Kind: r.Kind}
		if len(r.Edit) > 0 && string(r.Edit) != "null" {
			ca.Edit = parseWorkspaceEdit(r.Edit)
		}
		out = append(out, ca)
	}
	return out, nil
}
