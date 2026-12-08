package editor

import (
	"strings"
	"testing"

	"dmed/internal/buffer"
)

// stickySrc is three levels of indentation so the chain has something to
// choose from, plus a closing brace for every level.
const stickySrc = "func main() {\n" + // 0, block 0..7
	"\tfor i := 0; i < 3; i++ {\n" + // 1, block 1..6
	"\t\tif i > 0 {\n" + // 2, block 2..3
	"\t\t\twork(i)\n" + // 3
	"\t\t}\n" + // 4 closes the if
	"\t\tmore(i)\n" + // 5
	"\t}\n" + // 6 closes the for
	"}\n" // 7 closes main

func stickyModel(t *testing.T, src string) Model {
	t.Helper()
	m := New()
	m.width, m.height = 60, 12
	m.sticky = true
	// These tests are about the pinned headers; the breadcrumb strip is its
	// own row above them and is covered by breadcrumb_test.go.
	m.bread = false
	m.tabs = []tab{{buf: buffer.Load(src)}}
	m.panes[0].tabIdx = 0
	return m
}

func TestStickyChainWalksEveryEnclosingBlock(t *testing.T) {
	m := stickyModel(t, stickySrc)
	chain := m.tabs[0].stickyChain(3, 4)
	var starts []int
	for _, r := range chain {
		starts = append(starts, r.start)
	}
	if len(starts) != 3 || starts[0] != 0 || starts[1] != 1 || starts[2] != 2 {
		t.Fatalf("stickyChain(3) starts = %v, want [0 1 2]", starts)
	}

	// A block owns its closing brace line: the caret on `}` still belongs to
	// the block it closes, and its header is still the context above.
	chain = m.tabs[0].stickyChain(4, 4)
	starts = starts[:0]
	for _, r := range chain {
		starts = append(starts, r.start)
	}
	if len(starts) != 3 || starts[2] != 2 {
		t.Fatalf("stickyChain(4) starts = %v, want the if block included", starts)
	}

	if got := m.tabs[0].stickyChain(8, 4); len(got) != 0 {
		t.Fatalf("a line outside every block has no chain, got %+v", got)
	}
}

func TestStickyLinesPinHeadersAboveTheViewport(t *testing.T) {
	m := stickyModel(t, stickySrc)
	disp := m.dispRows(0, m.paneContentWidth(0))
	h := m.paneContentHeight(0)

	// At the top every header is already on screen; nothing is pinned.
	if got := m.stickyLines(0, disp, h); got != nil {
		t.Fatalf("stickyLines at the top = %v, want none", got)
	}

	// Line 3 is the innermost body: all three headers are above it, and the
	// pane keeps the two outermost.
	m.panes[0].offsetY = 3
	got := m.stickyLines(0, disp, h)
	if len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("stickyLines at line 3 = %v, want [0 1]", got)
	}

	// Scrolled to the for body, the function header alone is enough.
	m.panes[0].offsetY = 5
	if got := m.stickyLines(0, disp, h); len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("stickyLines at line 5 = %v, want [0 1]", got)
	}

	// The closing brace of the function: only main encloses it.
	m.panes[0].offsetY = 7
	if got := m.stickyLines(0, disp, h); len(got) != 1 || got[0] != 0 {
		t.Fatalf("stickyLines at the closing brace = %v, want [0]", got)
	}

	// Sticky switched off is the plain viewport, even when scrolled.
	m.sticky = false
	m.panes[0].offsetY = 3
	if got := m.stickyLines(0, disp, h); got != nil {
		t.Fatalf("stickyScroll off still pinned %v", got)
	}
}

func TestStickyLinesSkipABlankTopEdge(t *testing.T) {
	src := "func f() {\n\n\n\tx()\n}\n"
	m := stickyModel(t, src)
	disp := m.dispRows(0, m.paneContentWidth(0))
	// Line 1 is blank; the first non-blank row below it still names the block.
	m.panes[0].offsetY = 1
	got := m.stickyLines(0, disp, m.paneContentHeight(0))
	if len(got) != 1 || got[0] != 0 {
		t.Fatalf("stickyLines over a blank gap = %v, want [0]", got)
	}
}

func TestStickyRowsShiftTheViewport(t *testing.T) {
	m := stickyModel(t, stickySrc)
	m.panes[0].offsetY = 3
	h := 10
	rows := m.renderPaneRows(0, h, m.paneTotalWidth(0))
	if len(rows) != h {
		t.Fatalf("renderPaneRows = %d rows, want %d", len(rows), h)
	}
	first := plain(rows[0])
	if !strings.Contains(first, "func main()") || !strings.Contains(first, m.g.sticky) {
		t.Fatalf("row 0 = %q, want the pinned main header with a pin glyph", first)
	}
	second := plain(rows[1])
	if !strings.Contains(second, "for i := 0") {
		t.Fatalf("row 1 = %q, want the pinned for header", second)
	}
	// The pinned rows take the first two cells of the viewport: row 2 shows
	// buffer line 3 (the caret line when the offset was taken), not line 1.
	if got := plain(rows[2]); !strings.Contains(got, "work(i)") {
		t.Fatalf("row 2 = %q, want the first unpinned line (work(i))", got)
	}
	// The pinned rows are gutter-aligned like any other row: their line
	// numbers say which declaration is shown.
	if !strings.Contains(first, "1") || !strings.Contains(second, "2") {
		t.Fatalf("pinned rows lost their line numbers: %q / %q", first, second)
	}

	// The same offset without sticky paints the ordinary viewport, with no
	// rows taken from it: the first line on screen is the offset line.
	m.sticky = false
	rows = m.renderPaneRows(0, h, m.paneTotalWidth(0))
	if got := plain(rows[0]); !strings.Contains(got, "work(i)") {
		t.Fatalf("sticky off row 0 = %q, want the line at the offset", got)
	}
}

func TestStickyClickResolvesToTheHeader(t *testing.T) {
	m := stickyModel(t, stickySrc)
	m.panes[0].offsetY = 3
	x := 12 // past the gutter
	ln, _, d := m.clickPosToLineCol(0, 0, x)
	if d.summary || ln != 0 {
		t.Fatalf("click on the first pinned row = line %d/%+v, want line 0", ln, d)
	}
	ln, _, _ = m.clickPosToLineCol(0, 1, x)
	if ln != 1 {
		t.Fatalf("click on the second pinned row = line %d, want line 1", ln)
	}
	ln, _, _ = m.clickPosToLineCol(0, 2, x)
	if ln != 3 {
		t.Fatalf("click below the pinned rows = line %d, want line 3", ln)
	}
}

func TestToggleStickyReportsAndMarksTheSession(t *testing.T) {
	m := stickyModel(t, stickySrc)
	if !m.sticky {
		t.Fatal("stickyModel must start with sticky on")
	}
	m.toggleSticky()
	if m.sticky || !m.stickyTouched {
		t.Fatalf("toggle left sticky=%v touched=%v, want false/true", m.sticky, m.stickyTouched)
	}
	if m.msg == "" {
		t.Fatal("toggle did not report the new state")
	}
	m.toggleSticky()
	if !m.sticky {
		t.Fatal("a second toggle did not turn sticky back on")
	}
}

func TestStickyLinesKeepTheParentsOfAFoldedBlock(t *testing.T) {
	// The folded block's summary row is already visible and names the block,
	// so the pinned rows are its parents — not the block again, which would be
	// the same header twice.
	m := stickyModel(t, stickySrc)
	m.tabs[0].folds = map[int]bool{1: true} // fold the for loop
	disp := m.dispRows(0, m.paneContentWidth(0))
	if len(disp) != 5 || !disp[2].summary {
		t.Fatalf("the fold did not take: %+v", disp)
	}
	// The summary row paints only “N lines hidden”, never the block's name, so
	// the header it belongs to is exactly what has to be pinned.
	m.panes[0].offsetY = 2
	got := m.stickyLines(0, disp, m.paneContentHeight(0))
	if len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("stickyLines over a fold summary = %v, want [0 1]", got)
	}
}

func TestStickyLinesSkipAWrappedContinuation(t *testing.T) {
	// A continuation row carries no indentation of its own; reading it as a
	// top-level line would drop the context exactly when long lines need it
	// most.
	m := stickyModel(t, stickySrc)
	m.panes[0].wordWrap = true
	m.width = 24
	disp := m.dispRows(0, m.paneContentWidth(0))
	if len(disp) < 4 || disp[2].expStart == 0 {
		t.Fatalf("the fixture did not wrap: %+v", disp)
	}
	// The top row is the tail of the `for` line: its beginning is above the
	// edge, so pinning the same line is what restores the signature.
	m.panes[0].offsetY = 2
	got := m.stickyLines(0, disp, m.paneContentHeight(0))
	if len(got) != 2 || got[0] != 0 || got[1] != 1 {
		t.Fatalf("stickyLines on a continuation row = %v, want [0 1]", got)
	}
}

func TestClampScrollKeepsTheCaretBelowPinnedRows(t *testing.T) {
	var b strings.Builder
	b.WriteString("func main() {\n\tfor i := 0; i < 3; i++ {\n")
	for i := 0; i < 30; i++ {
		b.WriteString("\t\twork()\n")
	}
	b.WriteString("\t}\n}\n")
	m := stickyModel(t, b.String())
	m.height = 10
	m.tabs[0].buf.SetCursor(20, 0)
	m.clampScroll()

	p := m.curPane()
	disp := m.dispRows(0, m.paneContentWidth(0))
	h := m.paneContentHeight(0)
	pins := m.stickyLines(0, disp, h)
	if len(pins) == 0 {
		t.Fatal("a caret deep inside nested blocks must keep a pinned header")
	}
	row := dispCursorRow(disp, 20, 0)
	if row < p.offsetY+len(pins) || row >= p.offsetY+h {
		t.Fatalf("caret row %d outside the pane [%d..%d) with %d pinned rows",
			row, p.offsetY+len(pins), p.offsetY+h, len(pins))
	}
}

func TestScrollBottomShowsTheLastLineWithStickyRows(t *testing.T) {
	var b strings.Builder
	b.WriteString("func main() {\n\tfor i := 0; i < 3; i++ {\n")
	for i := 0; i < 30; i++ {
		b.WriteString("\t\twork()\n")
	}
	b.WriteString("\t}\n}\n")
	m := stickyModel(t, b.String())
	m.height = 10
	disp := m.dispRows(0, m.paneContentWidth(0))
	h := m.paneContentHeight(0)
	m.panes[0].offsetY = m.maxScrollOffset(0, disp)

	rows := m.renderPaneRows(0, h, m.paneTotalWidth(0))
	last := plain(rows[h-1])
	if !strings.Contains(last, "}") {
		t.Fatalf("bottom row = %q, want the last brace", last)
	}
}
