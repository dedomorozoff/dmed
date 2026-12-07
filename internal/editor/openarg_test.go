package editor

import (
	"os"
	"path/filepath"
	"testing"
)

// The argument form is the whole feature: `dmed a.go:42:7` has to open a.go with
// the caret there, not a tab called "a.go:42:7". These go through New, because
// the parse is only useful if it reaches the open path and the pane that
// scrolls to the caret.
func TestNewOpensAtArgumentPosition(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\nfour\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := New(path + ":3:2")
	if len(m.tabs) != 1 {
		t.Fatalf("tabs = %d, want the one file the argument named: %v", len(m.tabs), m.msg)
	}
	if got := filepath.Clean(m.tabs[0].path); got != filepath.Clean(path) {
		t.Fatalf("opened %q, want %q", got, path)
	}
	if l, c := m.tabs[0].buf.CurLine(), m.tabs[0].buf.Col(); l != 2 || c != 1 {
		t.Fatalf("caret at line %d col %d, want 1-based 3:2", l, c)
	}
	if idx := m.activeTabIndex(); idx != 0 {
		t.Fatalf("active tab = %d, the positioned file must be in front", idx)
	}

	// A line the file does not have lands on the last one instead of failing,
	// and a column past the end of a line is the end of that line.
	m = New(path + ":999")
	if l, c := m.tabs[0].buf.CurLine(), m.tabs[0].buf.Col(); l != 3 || c != 0 {
		t.Fatalf("clamped caret at %d:%d, want 3:0", l, c)
	}
	m = New(path + ":2:999")
	if l, c := m.tabs[0].buf.CurLine(), m.tabs[0].buf.Col(); l != 1 || c != 3 {
		t.Fatalf("clamped caret at %d:%d, want 1:3 (end of \"two\")", l, c)
	}

	// No position: the caret stays where an open always leaves it.
	m = New(path)
	if l, c := m.tabs[0].buf.CurLine(), m.tabs[0].buf.Col(); l != 0 || c != 0 {
		t.Fatalf("plain open put the caret at %d:%d", l, c)
	}
}

// A directory argument carries no position, and the suffix of one that looks
// like a number must not turn the project root into a missing file.
func TestNewArgumentDirectoryIgnoresPosition(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "proj")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(sub)
	if filepath.Clean(m.root) != filepath.Clean(sub) {
		t.Fatalf("root = %q, want %q", m.root, sub)
	}
	if len(m.tabs) != 1 || m.tabs[0].path != "" {
		t.Fatalf("a directory opened %d tabs (first %q), want the one untitled buffer", len(m.tabs), m.tabs[0].path)
	}
}

// placeCaret is the one clamp both the startup argument and a clicked
// path:line row go through, so an empty buffer and a zero position are its
// edges, not a caller's problem.
func TestPlaceCaretEdges(t *testing.T) {
	m := New()
	tb := m.cur()
	if tb == nil {
		t.Fatal("no active tab")
	}
	m.placeCaret(tb, 0, 0)
	if l, c := tb.buf.CurLine(), tb.buf.Col(); l != 0 || c != 0 {
		t.Fatalf("0:0 placed the caret at %d:%d", l, c)
	}
	m.placeCaret(tb, 5, 9)
	if l, c := tb.buf.CurLine(), tb.buf.Col(); l != 0 || c != 0 {
		t.Fatalf("a position past an empty buffer landed at %d:%d", l, c)
	}
	m.placeCaret(nil, 1, 1) // a nil tab is a no-op, not a panic
}
