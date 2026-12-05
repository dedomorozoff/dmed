package tui_test

import (
	"strings"
	"testing"
)

// stickyPin is the glyph the editor puts in the gutter of a pinned context
// row (glyphs.go). The ASCII fallback is a different character, so the harness
// pins the Unicode one it sets up: Options never enables ASCII.
const stickyPin = "↥"

// TestStickyContextKeepsTheBlockHeader scrolls a long function out of the
// viewport and asserts on the painted frame: the function header stays on the
// first editor row instead of disappearing with the lines above it. The
// assertion is on the row the pty actually shows, not on a model field — the
// whole point of the feature is what the reader sees.
func TestStickyContextKeepsTheBlockHeader(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("func stickyHeader() {\n")
	for i := 0; i < 120; i++ {
		b.WriteString("\tbodyCall()\n")
	}
	b.WriteString("}\n")
	writeFile(t, dir, "code.go", b.String())

	s := Start(t, Options{Dir: dir, Args: []string{"code.go"}})
	s.WaitFor("stickyHeader", settleWait)

	s.Press("pgdown", "pgdown")
	// Two pages move the caret to line 53 and scroll the viewport past the
	// header; the status line is the proof the keys really landed before the
	// frame is read.
	s.WaitFor("Ln 53", settleWait)

	rows := s.Rows()
	if len(rows) < 2 {
		t.Fatalf("the frame has no editor row:\n%s", s.Screen())
	}
	// Row 0 is the tab bar, row 1 the top of the pane: the pinned header.
	if !strings.Contains(rows[1], "stickyHeader") {
		t.Fatalf("the function header did not stay pinned; row 1 = %q\n%s", rows[1], s.Screen())
	}
	// The buffer itself has scrolled on: the body is on screen below the pin.
	if !strings.Contains(s.Screen(), "bodyCall") {
		t.Fatalf("the pane did not scroll at all:\n%s", s.Screen())
	}
	// The pinned row says it is pinned: the glyph marks the gutter cell the
	// diagnostics normally own, so a reader never mistakes it for line 1.
	if !strings.Contains(rows[1], stickyPin) {
		t.Fatalf("row 1 is not marked as a pinned header: %q", rows[1])
	}

	s.Press("ctrl+q")
	s.WaitExit(settleWait)
}
