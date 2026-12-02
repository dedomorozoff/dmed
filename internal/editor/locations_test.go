package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/run"
)

func TestResolveTaskPath(t *testing.T) {
	dir := t.TempDir()
	abs := writeTemp(t, dir, "main.go", "package main\n")
	m := New()
	m.root = dir

	if got, ok := m.resolveTaskPath("main.go"); !ok || got != normalizePath(dir, abs) {
		t.Fatalf("relative path: %q %v", got, ok)
	}
	if got, ok := m.resolveTaskPath(abs); !ok || got != normalizePath(dir, abs) {
		t.Fatalf("absolute path: %q %v", got, ok)
	}
	if _, ok := m.resolveTaskPath("missing.go"); ok {
		t.Fatal("a file that does not exist must not resolve")
	}
	if _, ok := m.resolveTaskPath(""); ok {
		t.Fatal("an empty path must not resolve")
	}
}

func TestLocationFromTextChecksTheDisk(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "main.go", "package main\nfunc main() {}\n")
	m := New()
	m.root = dir

	loc, path, ok := m.locationFromText("main.go:2:1: undefined: nope")
	if !ok || loc.Line != 2 || loc.Col != 1 {
		t.Fatalf("loc = %+v ok=%v", loc, ok)
	}
	if path != normalizePath(dir, dir+"/main.go") && !strings.HasSuffix(path, "main.go") {
		t.Fatalf("path = %q", path)
	}
	// A plausible-looking path that is not there stays plain text: marking it
	// would advertise a jump Enter cannot make.
	if _, _, ok := m.locationFromText("ghost.go:7:1: no such file"); ok {
		t.Fatal("nonexistent path resolved")
	}
	// Noise with no location at all.
	if _, _, ok := m.locationFromText("PASS"); ok {
		t.Fatal("a plain line resolved")
	}
}

func TestRunEnterOpensTheLocation(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc main() {\n\tboom()\n}\n")
	m := New()
	m.root = dir
	m.runOpen, m.runFocus = true, true
	m.runSnap = run.Snapshot{Lines: []string{
		"ok   example.com/x",
		"main.go:3:2: undefined: boom",
		"FAIL",
	}}
	m.runSelect(1)

	cmd := m.handleRun("enter", tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Fatal("opening a location needs no command")
	}
	if got := m.activeTab().path; got != normalizePath(dir, src) {
		t.Fatalf("opened %q", got)
	}
	if ln := m.cur().buf.CurLine(); ln != 2 {
		t.Fatalf("cursor line = %d, want 2", ln)
	}
	if !strings.Contains(m.msg, "main.go:3") {
		t.Fatalf("status = %q", m.msg)
	}
}

func TestRunEnterWithoutALocationSaysSo(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.runOpen, m.runFocus = true, true
	m.runSnap = run.Snapshot{Lines: []string{"PASS", "ok"}}
	m.runSelect(1)

	before := m.activeTab().path
	m.handleRun("enter", tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.activeTab().path; got != before {
		t.Fatalf("caret moved to %q", got)
	}
	if m.msg != m.t("msg.run_no_location") {
		t.Fatalf("status = %q", m.msg)
	}
}

func TestRunMoveSelectsTheLastLineFirst(t *testing.T) {
	m := New()
	m.runSnap = run.Snapshot{Lines: []string{"a", "b", "c"}}
	if m.runSel != -1 {
		t.Fatalf("a fresh model has no cursor, got %d", m.runSel)
	}
	m.runMove(1)
	if m.runSel != 2 {
		t.Fatalf("first move landed on %d, want the last line", m.runSel)
	}
	m.runMove(-1)
	if m.runSel != 1 {
		t.Fatalf("sel = %d", m.runSel)
	}
	m.runMove(10)
	if m.runSel != 2 {
		t.Fatalf("sel not clamped: %d", m.runSel)
	}
}

func TestRunRowAtMapsThePanel(t *testing.T) {
	m := New()
	m.runOpen = true
	m.runSnap = run.Snapshot{Lines: make([]string, 40)}
	// Body starts one row below the header, which sits one row below the
	// panel's divider.
	start := m.runStartRow() + 2
	if idx, ok := m.runRowAt(start); !ok || idx != 40-m.runBodyRows() {
		t.Fatalf("top body row = %d %v", idx, ok)
	}
	if _, ok := m.runRowAt(start - 1); ok {
		t.Fatal("the header reported a line")
	}
	if _, ok := m.runRowAt(start + m.runBodyRows()); ok {
		t.Fatal("a row past the body reported a line")
	}
}

func TestTerminalLocationAtCursor(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "app.log", "x\ny\n")
	m := New()
	m.root = dir
	m.termOpen = true
	m.termRows = []terminalRow{
		{text: "building"},
		{text: "app.log:2:1: boom"},
	}
	m.termCursorY = 1
	m.termCursorOK = true

	m.openTerminalLocationAtCursor()
	if got := m.activeTab().path; got != normalizePath(dir, src) {
		t.Fatalf("opened %q", got)
	}
	if ln := m.cur().buf.CurLine(); ln != 1 {
		t.Fatalf("cursor line = %d", ln)
	}
}

func TestTerminalLocationWithoutSessionSaysSo(t *testing.T) {
	m := New()
	m.openTerminalLocationAtCursor()
	if m.msg == "" {
		t.Fatal("no status message without a terminal")
	}
}
