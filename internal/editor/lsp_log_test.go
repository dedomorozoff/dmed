package editor

import (
	"strconv"
	"strings"
	"testing"
)

// A crashed server is news: the status line names the process, how it ended and
// the first thing it said. Without this line "completions are empty" has no
// explanation anywhere in the UI.
func TestLSPExitIsReported(t *testing.T) {
	m := New()
	m.width, m.height = 100, 30
	m.lspGen = 7

	m.handleLSPExit(lspExitMsg{
		gen:    7,
		server: "gopls",
		exit:   "exit status 2",
		log:    "go: cannot find main module\nsee 'go help modules'\n",
	})
	if !strings.Contains(m.msg, "gopls") || !strings.Contains(m.msg, "exit status 2") {
		t.Fatalf("msg = %q, want the server and the status", m.msg)
	}
	if !strings.Contains(m.msg, "cannot find main module") {
		t.Fatalf("msg = %q, want the server's own first line", m.msg)
	}
	if len(m.lspLogLines) != 2 {
		t.Fatalf("log lines = %d, want the two the server wrote: %q", len(m.lspLogLines), m.lspLogLines)
	}
	if m.lspLogExit != "exit status 2" || m.lspLogName != "gopls" {
		t.Fatalf("stored %q/%q", m.lspLogName, m.lspLogExit)
	}
}

// A server the editor killed is not a crash: respawning happens on its own, and
// a status line nobody can act on would train the reader to ignore the real
// ones. The log is still stored, because the death is when you want to read it.
func TestLSPExitAfterCloseIsQuiet(t *testing.T) {
	m := New()
	m.lspGen = 3
	m.msg = "before"

	m.handleLSPExit(lspExitMsg{gen: 3, server: "gopls", exit: "closed", log: "shutting down"})
	if m.msg != "before" {
		t.Fatalf("a deliberate close wrote %q", m.msg)
	}
	if len(m.lspLogLines) != 1 || m.lspLogLines[0] != "shutting down" {
		t.Fatalf("log = %q", m.lspLogLines)
	}
}

// A report from a client the editor already replaced must not paint over the
// live server's row: the stale death is a fact about a process nobody is
// waiting on any more.
func TestLSPExitFromASupersededClientIsDropped(t *testing.T) {
	m := New()
	m.lspGen = 9
	m.msg = "before"

	m.handleLSPExit(lspExitMsg{gen: 8, server: "gopls", exit: "exit status 2", log: "old news"})
	if m.msg != "before" {
		t.Fatalf("stale exit wrote %q", m.msg)
	}
	if len(m.lspLogLines) != 0 {
		t.Fatalf("stale exit stored %q", m.lspLogLines)
	}
}

// The palette action opens the tail in the shared text panel under its own
// title, with the exit status as the header, and says so when the server never
// wrote a word — an empty box reads as a broken panel.
func TestShowLSPLogOpensThePanel(t *testing.T) {
	m := New()
	m.width, m.height = 100, 30
	m.lspLogName = "gopls"
	m.lspLogExit = "exit status 2"
	m.lspLogLines = []string{"line one", "line two"}

	m.showLspLog()
	if !m.hoverOpen {
		t.Fatal("the log did not open the text panel")
	}
	if m.hoverLabel != "lsp.log.title" {
		t.Fatalf("panel title = %q", m.hoverLabel)
	}
	joined := strings.Join(m.hoverText, "\n")
	for _, want := range []string{"[gopls] exit status 2", "line one", "line two"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("panel lost %q:\n%s", want, joined)
		}
	}

	m2 := New()
	m2.showLspLog()
	if joined := strings.Join(m2.hoverText, "\n"); !strings.Contains(joined, m2.t("msg.lsp_log_empty")) {
		t.Fatalf("an empty log reads as:\n%s", joined)
	}
}

// A long log is a tail: the newest lines survive and the cut is marked, so a
// server that logged for an hour still shows why it died at the end.
func TestLSPLogPanelIsATail(t *testing.T) {
	var lines []string
	for i := 0; i < 40; i++ {
		lines = append(lines, "line "+strconv.Itoa(i))
	}
	got := tailLines(lines, 12)
	if len(got) != 13 { // 12 lines + the cut marker
		t.Fatalf("tail = %d rows, want 13", len(got))
	}
	if !strings.Contains(got[0], "28 earlier") {
		t.Fatalf("cut marker = %q", got[0])
	}
	if got[len(got)-1] != "line 39" {
		t.Fatalf("the last line is %q, want the newest", got[len(got)-1])
	}
	// A log shorter than the window is shown whole: a marker on a complete log
	// would be a lie.
	if short := tailLines(lines[:3], 12); len(short) != 3 {
		t.Fatalf("short log = %d rows", len(short))
	}
}
