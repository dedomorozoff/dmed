package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLSPHelperProcess is the body of a language server that refuses to work:
// it says why on stderr and exits. The editor must carry that sentence to the
// status line, because "completions are empty" explains nothing.
func TestLSPHelperProcess(t *testing.T) {
	if os.Getenv("DMED_EDITOR_FAKE_LSP") == "" {
		t.Skip("helper process for TestCrashingServerReachesTheStatusLine")
	}
	fmt.Fprintln(os.Stderr, "fake server: cannot load the workspace")
	os.Exit(2)
}

// A file whose highlight pass has landed starts its language server by itself:
// the gutter marks and the squiggles must not wait for a completion request.
// The server here is the fake one from lsp_log_e2e_test.go, which dies at once —
// what matters is that it was spawned at all, without a keystroke.
func TestSyntaxPassStartsTheServer(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no test binary path: %v", err)
	}
	if strings.ContainsAny(exe, " \t") {
		t.Skip("the test binary path holds a space; [lsp] lines are space-split")
	}
	t.Setenv("DMED_EDITOR_FAKE_LSP", "1")

	dir := t.TempDir()
	file := filepath.Join(dir, "a.py")
	if err := os.WriteFile(file, []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(dir, file)
	m.width, m.height = 120, 30
	m.EnableLSPOnOpen()
	m.cfg.LSP.Enabled = true
	m.cfg.LSP.Languages = map[string]string{"python": exe + " -test.run=TestLSPHelperProcess"}
	if m.lspClient != nil {
		t.Fatal("a client existed before the highlight pass")
	}

	next, _ := m.Update(syntaxReadyMsg{tabIdx: m.activeTabIndex(), text: m.cur().buf.Text(), complete: true})
	m = next.(Model)
	if m.lspClient == nil {
		t.Fatal("the highlight pass did not start the configured server")
	}
	_ = m.lspClient.Close()
}

// TestCrashingServerReachesTheStatusLine is the feature end to end: a [lsp]
// line names the server, the server starts, prints and dies, and the editor's
// own report — not a test's synthetic message — lands in the model.
func TestCrashingServerReachesTheStatusLine(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("no test binary path: %v", err)
	}
	// lspResolve splits a config line on spaces, which is the documented shape
	// of [lsp] lang.<id>; a path with a space cannot be expressed there.
	if strings.ContainsAny(exe, " \t") {
		t.Skip("the test binary path holds a space; [lsp] lines are space-split")
	}
	t.Setenv("DMED_EDITOR_FAKE_LSP", "1")

	dir := t.TempDir()
	file := filepath.Join(dir, "a.py")
	if err := os.WriteFile(file, []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(dir, file)
	m.width, m.height = 120, 30
	m.cfg.LSP.Enabled = true
	m.cfg.LSP.Languages = map[string]string{"python": exe + " -test.run=TestLSPHelperProcess"}

	m.ensureLSP()
	if m.lspClient == nil {
		t.Fatal("the configured server was never started")
	}
	var msg lspExitMsg
	select {
	case msg = <-m.lspExitCh:
	case <-time.After(60 * time.Second):
		t.Fatal("the server died and the editor was never told")
	}
	if !strings.Contains(msg.exit, "status 2") {
		t.Fatalf("exit = %q, want the process status", msg.exit)
	}
	if !strings.Contains(msg.log, "cannot load the workspace") {
		t.Fatalf("log = %q, want the server's stderr", msg.log)
	}

	next, _ := m.Update(msg)
	m = next.(Model)
	if !strings.Contains(m.msg, "fake server: cannot load the workspace") {
		t.Fatalf("status line = %q, want the server's own words", m.msg)
	}

	// The palette action reads the same tail back, under its own title.
	m.showLspLog()
	if !m.hoverOpen || m.hoverLabel != "lsp.log.title" {
		t.Fatalf("log panel did not open (open=%v label=%q)", m.hoverOpen, m.hoverLabel)
	}
	if joined := strings.Join(m.hoverText, "\n"); !strings.Contains(joined, "cannot load the workspace") {
		t.Fatalf("panel = %q", joined)
	}
}
