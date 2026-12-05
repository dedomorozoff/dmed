package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseWorkspaceSymbolCapability(t *testing.T) {
	cases := map[string]bool{
		`{"capabilities":{"workspaceSymbolProvider":true}}`:                     true,
		`{"capabilities":{"workspaceSymbolProvider":false}}`:                    false,
		`{"capabilities":{"workspaceSymbolProvider":{"resolveProvider":true}}}`: true,
		`{"capabilities":{}}`:         false,
		`{}`:                          false,
		``:                            false,
		`{"capabilities":"nonsense"}`: false,
		`{"capabilities":{"workspaceSymbolProvider":null}}`: false,
	}
	for in, want := range cases {
		if got := parseWorkspaceSymbolCapability(json.RawMessage(in)); got != want {
			t.Fatalf("%s → %v, want %v", in, got, want)
		}
	}
}

func TestParseWorkspaceSymbols(t *testing.T) {
	res := json.RawMessage(`[
		{"name":"main","kind":12,"location":{"uri":"file:///home/u/proj/main.go",
		 "range":{"start":{"line":2,"character":5},"end":{"line":4,"character":1}}}},
		{"name":"no-file","kind":13},
		{"name":"Server","kind":5,"detail":"net","location":{"uri":"file:///home/u/proj/srv.go",
		 "range":{"start":{"line":0,"character":0},"end":{"line":9,"character":0}}}}
	]`)
	syms := parseWorkspaceSymbols(res)
	if len(syms) != 2 {
		t.Fatalf("syms = %+v", syms)
	}
	if syms[0].Name != "main" || syms[0].Line != 2 || syms[0].Col != 5 {
		t.Fatalf("first = %+v", syms[0])
	}
	if !strings.HasSuffix(syms[0].Path, "main.go") {
		t.Fatalf("path = %q", syms[0].Path)
	}
	// A symbol without a location cannot be jumped to and is dropped, not
	// listed as a row that goes nowhere.
	if syms[1].Name != "Server" || syms[1].Detail != "net" {
		t.Fatalf("second = %+v", syms[1])
	}
	if parseWorkspaceSymbols(json.RawMessage(`{broken`)) != nil {
		t.Fatal("a malformed reply must be empty, not a crash")
	}
	if parseWorkspaceSymbols(nil) != nil {
		t.Fatal("an empty reply must be empty")
	}
}

func TestParseWorkspaceSymbolsCapsTheList(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < MaxWorkspaceSymbols+120; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"name":"s%d","kind":12,"location":{"uri":"file:///x/a.go","range":{"start":{"line":%d,"character":0},"end":{"line":%d,"character":0}}}}`, i, i, i)
	}
	b.WriteString("]")
	syms := parseWorkspaceSymbols(json.RawMessage(b.String()))
	if len(syms) != MaxWorkspaceSymbols {
		t.Fatalf("kept %d symbols, want the cap %d", len(syms), MaxWorkspaceSymbols)
	}
}

// TestWorkspaceSymbolsRefusedWithoutCapability pins the difference between "the
// server cannot" and "the project has none": the refusal is an error the editor
// reports, never an empty list.
func TestWorkspaceSymbolsRefusedWithoutCapability(t *testing.T) {
	c := testClient()
	syms, err := c.WorkspaceSymbols("main")
	if err != ErrWorkspaceSymbolsUnsupported {
		t.Fatalf("err = %v", err)
	}
	if syms != nil {
		t.Fatalf("syms = %+v", syms)
	}
}

// TestWorkspaceSymbolsWire drives the request through the real client and a
// framed reply: the method name, the query and the parse of the answer are all
// part of the contract a language server sees, not of an internal helper.
func TestWorkspaceSymbolsWire(t *testing.T) {
	reqR, reqW := io.Pipe()
	resR, resW := io.Pipe()
	done := make(chan struct{})
	close(done)
	c := &Client{
		stdin:    reqW,
		stdout:   resR,
		initDone: done,
		pending:  make(map[int64]chan json.RawMessage),
		opened:   make(map[string]bool),
		versions: make(map[string]int),
	}
	c.workspaceSymbols.Store(true)
	go c.readLoop()
	t.Cleanup(func() {
		_ = reqW.Close()
		_ = resR.Close()
		_ = resW.Close()
	})

	type seen struct {
		method string
		query  string
	}
	got := make(chan seen, 1)
	go func() {
		r := bufio.NewReader(reqR)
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
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		var req struct {
			ID     int64 `json:"id"`
			Method string
			Params struct {
				Query string `json:"query"`
			} `json:"params"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return
		}
		got <- seen{method: req.Method, query: req.Params.Query}
		reply := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":[{"name":"Alpha","kind":12,"location":{"uri":"file:///p/a.go","range":{"start":{"line":7,"character":3},"end":{"line":8,"character":1}}}}]}`, req.ID)
		_, _ = fmt.Fprintf(resW, "Content-Length: %d\r\n\r\n%s", len(reply), reply)
	}()

	syms, err := c.WorkspaceSymbols("alp")
	if err != nil {
		t.Fatalf("WorkspaceSymbols: %v", err)
	}
	if len(syms) != 1 || syms[0].Name != "Alpha" || syms[0].Line != 7 || syms[0].Col != 3 {
		t.Fatalf("syms = %+v", syms)
	}
	select {
	case s := <-got:
		if s.method != "workspace/symbol" {
			t.Fatalf("method = %q", s.method)
		}
		if s.query != "alp" {
			t.Fatalf("query = %q", s.query)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the request never reached the server side")
	}
}
