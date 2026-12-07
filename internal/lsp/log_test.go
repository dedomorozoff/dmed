package lsp

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestFakeServerProcess is not a test: it is the body of the misbehaving
// server the tests below spawn. The test binary re-executes itself with
// DMED_FAKE_LSP=1, writes to stderr and exits with a code, which is exactly
// the shape a language server has when it cannot load the workspace.
func TestFakeServerProcess(t *testing.T) {
	if os.Getenv("DMED_FAKE_LSP") == "" {
		t.Skip("helper process for TestServerStderrIsKept; not a test")
	}
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(os.Stderr, "fake: line %d\n", i)
	}
	os.Exit(3)
}

// spawnFake starts the helper as a server and waits for its exit report.
func spawnFake(t *testing.T) (*Client, string, string) {
	t.Helper()
	exited := make(chan [2]string, 1)
	c, err := Start(os.Args[0], []string{"-test.run=TestFakeServerProcess"}, t.TempDir(),
		nil, func(exit, log string) { exited <- [2]string{exit, log} })
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	select {
	case got := <-exited:
		return c, got[0], got[1]
	case <-time.After(30 * time.Second):
		t.Fatal("the fake server never reported its exit")
		return nil, "", ""
	}
}

// TestServerStderrIsKept is the whole point of the capture: a server that dies
// leaves its own words behind. The exit code comes from the process, the text
// from its stderr — and the report reaches the caller through the callback, so
// the editor learns about the death without asking for a completion first.
func TestServerStderrIsKept(t *testing.T) {
	t.Setenv("DMED_FAKE_LSP", "1")
	c, exit, log := spawnFake(t)
	if exit == "" {
		t.Fatal("exit text is empty; the reaper did not record the status")
	}
	if !strings.Contains(exit, "status 3") {
		t.Fatalf("exit = %q, want the process's exit status 3", exit)
	}
	for _, want := range []string{"fake: line 1", "fake: line 3"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log lost %q:\n%s", want, log)
		}
	}
	// The client keeps the tail too: the panel reads it after the death, when
	// the editor may already have dropped the process.
	if got := c.Log(); !strings.Contains(got, "fake: line 2") {
		t.Fatalf("Client.Log() = %q, want the stderr tail", got)
	}
	if got := c.ExitText(); got != exit {
		t.Fatalf("ExitText() = %q, callback said %q", got, exit)
	}
	if c.Alive() {
		t.Fatal("a process that exited is not alive")
	}
}

// A deliberate Close is not a crash: the editor respawns servers on purpose,
// and reporting that as "exited" would train the reader to ignore the line.
func TestClosedClientIsNotACrash(t *testing.T) {
	if os.Getenv("DMED_FAKE_LSP_SLEEP") != "" {
		// The helper: a server that stays up until the editor kills it.
		select {}
	}
	t.Setenv("DMED_FAKE_LSP_SLEEP", "1")
	// A long-lived process: this same test binary, re-executed into the branch
	// above, which never returns. Close kills it, and the exit must read
	// "closed" rather than an exit status.
	exited := make(chan string, 1)
	c, err := Start(os.Args[0], []string{"-test.run=TestClosedClientIsNotACrash"}, t.TempDir(),
		nil, func(exit, log string) { exited <- exit })
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	_ = c.Close()
	select {
	case got := <-exited:
		if got != "closed" {
			t.Fatalf("exit after Close = %q, want \"closed\"", got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("no exit report after Close")
	}
}

func TestStderrLogKeepsTheTail(t *testing.T) {
	var l stderrLog
	// A Windows server logs CRLF; the carriage return must not survive into the
	// panel, where it would make the terminal repaint the row from column zero.
	l.add("first\r\n")
	if got := l.Text(); got != "first" {
		t.Fatalf("Text() = %q, want the line without its CR", got)
	}
	l = stderrLog{}
	for i := 0; i < logMaxLines+25; i++ {
		l.add(fmt.Sprintf("line %d\n", i))
	}
	text := l.Text()
	if !strings.Contains(text, "line 224") {
		t.Fatalf("the newest line fell out of the tail:\n%s", text)
	}
	if strings.Contains(text, "line 0\n") {
		t.Fatalf("the oldest line survived the cap:\n%s", text)
	}
	if !strings.Contains(text, "earlier line(s) dropped") {
		t.Fatalf("a cut log must say it was cut:\n%s", text)
	}
	if l.empty() {
		t.Fatal("a log with lines is not empty")
	}
	var fresh stderrLog
	if !fresh.empty() || fresh.Text() != "" {
		t.Fatalf("a fresh log reports %q", fresh.Text())
	}
}
