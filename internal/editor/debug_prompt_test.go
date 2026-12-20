package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dmed/internal/config"
	"dmed/internal/dap"
)

// The prompt is the whole feature: if the text does not carry the stop, the
// answer is about another program. These tests pin what a model must be able
// to read — where, how it got there, what the frame holds, the source — and
// the order, because an instruction after a wall of variables is an
// instruction half the models skip.
func TestDebugPromptTextCarriesTheStop(t *testing.T) {
	c := dbgPromptContext{
		Path:     "internal/run/run.go",
		Line:     142,
		Function: "(*Session).Wait",
		Reason:   "breakpoint",
		Frames: []dap.StackFrame{
			{Name: "(*Session).Wait", Path: "/src/internal/run/run.go", Line: 142},
			{Name: "main.main", Path: "/src/cmd/dmed/main.go", Line: 31},
		},
		Locals: []string{
			"Locals:",
			"out = \"\" (string)",
			"n = 3 (int)",
		},
		Source: []string{
			">  142| \tif n > len(out) {",
			"   143| \t\treturn",
		},
	}
	text := c.text()

	if !strings.HasPrefix(text, "I am stopped in a debugger.") {
		t.Fatalf("the question must lead the prompt:\n%s", text)
	}
	for _, want := range []string{
		"Stop: internal/run/run.go:142 in (*Session).Wait (breakpoint)",
		"> #0 (*Session).Wait /src/internal/run/run.go:142",
		"  #1 main.main /src/cmd/dmed/main.go:31",
		"Variables:",
		"out = \"\" (string)",
		"n = 3 (int)",
		"Source:",
		">  142| \tif n > len(out) {",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("prompt is missing %q:\n%s", want, text)
		}
	}
}

// A stop with no source readable is still worth asking about: the prompt says
// why the block is missing instead of pretending the line is empty.
func TestDebugPromptTextWithoutSource(t *testing.T) {
	c := dbgPromptContext{Path: "a.go", Line: 7, Missing: "the file is not on disk and not open"}
	text := c.text()
	if !strings.Contains(text, "Source: the file is not on disk and not open") {
		t.Fatalf("missing source must be explained, got:\n%s", text)
	}
}

func TestDebugPromptSourceMarksTheStopLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(path)
	m.width, m.height = 80, 24

	lines, missing := m.debugPromptSource(path, 20)
	if missing != "" {
		t.Fatalf("source must be read: %s", missing)
	}
	if len(lines) != 2*dbgPromptSourceWindow+1 {
		t.Fatalf("window = %d rows, want %d", len(lines), 2*dbgPromptSourceWindow+1)
	}
	if !strings.HasPrefix(lines[dbgPromptSourceWindow], "> ") {
		t.Fatalf("the stop line must be marked, got %q", lines[dbgPromptSourceWindow])
	}
	if !strings.Contains(lines[dbgPromptSourceWindow], "  20| ") {
		t.Fatalf("rows must carry their numbers, got %q", lines[dbgPromptSourceWindow])
	}
}

// The chord is a no-op outside a stop, and it says so: sending a prompt about
// a frame that does not exist spends a request on a guess.
func TestAskAIAboutStopRefusesWhenNotStopped(t *testing.T) {
	f := writeTemp(t, t.TempDir(), "a.go", "package main\n")
	m := New(f)
	m.width, m.height = 80, 24
	m.chatModel = "test-model"

	if cmd := m.askAIAboutStop(); cmd != nil {
		t.Fatal("not stopped: nothing may be sent")
	}
	if m.chatOpen {
		t.Fatal("not stopped: the chat must not open")
	}
	if m.msg == "" {
		t.Fatal("not stopped: the status line must say why")
	}
}

func TestAskAIAboutStopSendsTheFrame(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	src := "package main\n\nfunc main() {\n\tx := 1\n\t_ = x\n}\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	m := New(path)
	m.width, m.height = 80, 24
	m.chatModel = "test-model"
	m.cfg.AI.Consent = config.ConsentLocal
	m.cfg.AI.OllamaURL = config.DefaultOllamaURL
	m.dapRunState = dapStopped
	m.dapCurPath = path
	m.dapCurLine = 4
	m.dapReason = "breakpoint"
	m.dapFrames = []dap.StackFrame{
		{Name: "main.main", Path: path, Line: 4},
		{Name: "runtime.main", Path: "/usr/local/go/src/runtime/proc.go", Line: 271},
	}
	m.dapVarStack = [][]dapVarRow{{
		{isScope: true, name: "Locals"},
		{name: "x", val: "1", typ: "int"},
	}}

	m.askAIAboutStop()

	if !m.chatOpen || !m.chatFocus {
		t.Fatal("the chord must open and focus the chat")
	}
	if len(m.chatMsgs) == 0 {
		t.Fatal("the prompt must land in the transcript")
	}
	last := m.chatMsgs[len(m.chatMsgs)-1]
	if last.Role != "user" {
		t.Fatalf("the prompt must be a user message, got %q", last.Role)
	}
	for _, want := range []string{"Stop:", "a.go:4", "main.main", "x = 1 (int)"} {
		if !strings.Contains(last.Content, want) {
			t.Errorf("prompt is missing %q:\n%s", want, last.Content)
		}
	}
	if !strings.Contains(last.Content, ">    4| \tx := 1") {
		t.Errorf("prompt must carry the stopped line:\n%s", last.Content)
	}
}
