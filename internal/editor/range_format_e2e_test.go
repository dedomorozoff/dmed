package editor

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestRangeFormatServerProcess is a minimal language server: it declares
// textDocument/rangeFormatting and answers the request by replacing the range
// it was given with a marker naming that range — so the test sees exactly which
// bytes the editor asked to have laid out.
func TestRangeFormatServerProcess(t *testing.T) {
	if os.Getenv("DMED_EDITOR_RANGE_LSP") == "" {
		t.Skip("helper process for TestSelectionFormatsOnlyItsRange")
	}
	r := bufio.NewReader(os.Stdin)
	for {
		length := 0
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			if strings.HasPrefix(strings.ToLower(line), "content-length:") {
				length, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
			}
		}
		if length <= 0 {
			continue
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		var req struct {
			ID     int64  `json:"id"`
			Method string `json:"method"`
			Params struct {
				Range struct {
					Start struct{ Line, Character int } `json:"start"`
					End   struct{ Line, Character int } `json:"end"`
				} `json:"range"`
			} `json:"params"`
		}
		if json.Unmarshal(body, &req) != nil {
			continue
		}
		if req.ID == 0 {
			continue // a notification: nothing to answer
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"capabilities":{"documentRangeFormattingProvider":true,"documentFormattingProvider":true}}`
		case "textDocument/rangeFormatting":
			rr := req.Params.Range
			marker := fmt.Sprintf("<%d:%d-%d:%d>", rr.Start.Line, rr.Start.Character, rr.End.Line, rr.End.Character)
			edit := map[string]interface{}{
				"range":   req.Params.Range,
				"newText": marker,
			}
			data, _ := json.Marshal([]interface{}{edit})
			result = string(data)
		case "textDocument/formatting":
			data, _ := json.Marshal([]map[string]interface{}{{
				"range": map[string]interface{}{
					"start": map[string]int{"line": 0, "character": 0},
					"end":   map[string]int{"line": 0, "character": 0},
				},
				"newText": "<WHOLE-DOCUMENT>",
			}})
			result = string(data)
		default:
			result = "null"
		}
		reply := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
		if _, err := fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(reply), reply); err != nil {
			return
		}
	}
}

// selectionFormatModel is a model on a .txt file whose server is the helper
// process above, so both format requests are answered without a real LSP.
func selectionFormatModel(t *testing.T) Model {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no test binary path: %v", err)
	}
	if strings.ContainsAny(exe, " \t") {
		t.Skip("the test binary path holds a space; [lsp] lines are space-split")
	}
	t.Setenv("DMED_EDITOR_RANGE_LSP", "1")
	dir := t.TempDir()
	f := writeTemp(t, dir, "notes.txt", "alpha\nbravo\ncharlie\ndelta\n")
	m := New(dir, f)
	m.width, m.height = 100, 24
	m.cfg.LSP.Enabled = true
	m.cfg.LSP.Languages = map[string]string{"txt": exe + " -test.run=TestRangeFormatServerProcess"}
	return m
}

// runFormatCmd runs a format command to completion and applies its message.
func runFormatCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		t.Fatal("no format command")
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(30 * time.Second):
		t.Fatal("the server never answered the format request")
	}
	next, _ := m.Update(msg)
	nm := next.(Model)
	if nm.lspClient != nil {
		t.Cleanup(func() { _ = nm.lspClient.Close() })
	}
	return nm
}

// A selection goes through textDocument/rangeFormatting with the selection's
// own range: the server must be asked to lay out what the human selected, not
// the whole file and not an empty range.
func TestSelectionFormatsOnlyItsRange(t *testing.T) {
	m := selectionFormatModel(t)
	m.cur().buf.SelectRange(1, 2, 3, 4)
	cmd := m.lspFormatCmd()

	// The request is built on the UI thread, so the range is already decided;
	// the background half is what runFormatCmd waits for.
	if cmd == nil {
		t.Fatal("no format command: the configured server was not used")
	}
	m = runFormatCmd(t, m, cmd)

	text := m.cur().buf.Text()
	if !strings.Contains(text, "<1:2-3:4>") {
		t.Fatalf("the server was not asked for the selection's range:\n%s", text)
	}
	if strings.Contains(text, "<WHOLE-DOCUMENT>") {
		t.Fatalf("a selection must not fall back to the document formatter:\n%s", text)
	}
	if !strings.HasPrefix(text, "alpha\nbr") {
		t.Fatalf("the format reached beyond the selection:\n%s", text)
	}
	if !strings.HasSuffix(text, "a\n") {
		t.Fatalf("the text after the selection must be intact:\n%s", text)
	}
}

// Without a selection the same chord formats the document — the request name
// changes, the human's intent does not.
func TestNoSelectionFormatsTheDocument(t *testing.T) {
	m := selectionFormatModel(t)
	m.cur().buf.SetCursor(0, 0)
	m = runFormatCmd(t, m, m.lspFormatCmd())
	if text := m.cur().buf.Text(); !strings.Contains(text, "<WHOLE-DOCUMENT>") {
		t.Fatalf("no selection did not reach the document formatter:\n%s", text)
	}
}
