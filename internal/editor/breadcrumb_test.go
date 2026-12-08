package editor

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"dmed/internal/buffer"
)

// breadSrc is a file with a method inside a type and an if inside the method:
// the three shapes a chain has to choose between.
const breadSrc = "package main\n" + // 0
	"\n" + // 1
	"type Queue struct {\n" + // 2
	"\titems []int\n" + // 3
	"}\n" + // 4
	"\n" + // 5
	"func (q *Queue) Push(v int) {\n" + // 6
	"\tif v > 0 {\n" + // 7
	"\t\tq.items = append(q.items, v)\n" + // 8
	"\t}\n" + // 9
	"}\n" // 10

func breadModel(t *testing.T, path, src string) Model {
	t.Helper()
	m := New()
	m.width, m.height = 80, 24
	m.bread = true
	m.sticky = false
	m.tabs = []tab{{path: path, buf: buffer.Load(src)}}
	m.panes = []pane{{tabIdx: 0}}
	return m
}

func TestBreadChainPicksTheInnermostDeclaration(t *testing.T) {
	m := breadModel(t, "main.go", breadSrc)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("a Go file must be scanned locally, not through a cmd")
	}
	chain := breadChain(m.tabs[0].breadSyms, 8)
	var names []string
	for _, s := range chain {
		names = append(names, s.name)
	}
	// The method is not nested in the type in a Go file — the two declarations
	// are siblings — so the receiver is what puts Queue in front of Push.
	want := []string{"Queue", "Push"}
	if strings.Join(names, ">") != strings.Join(want, ">") {
		t.Fatalf("chain at line 8 = %v, want %v", names, want)
	}

	// A top-level declaration is its own chain.
	chain = breadChain(m.tabs[0].breadSyms, 3)
	names = names[:0]
	for _, s := range chain {
		names = append(names, s.name)
	}
	if len(names) != 1 || names[0] != "Queue" {
		t.Fatalf("chain inside the struct = %v, want [Queue]", names)
	}

	// Line 1 is blank and belongs to nothing.
	if got := breadChain(m.tabs[0].breadSyms, 1); len(got) != 0 {
		t.Fatalf("chain on a blank line = %+v, want none", got)
	}
}

func TestBreadChainFollowsMarkdownHeadings(t *testing.T) {
	src := "# Title\n\nintro\n\n## Install\n\ntext\n\n### Linux\n\nbody\n"
	m := breadModel(t, "README.md", src)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("Markdown is scanned locally, not through a cmd")
	}
	chain := breadChain(m.tabs[0].breadSyms, 10)
	var names []string
	for _, s := range chain {
		names = append(names, s.name)
	}
	want := "Title>Install>Linux"
	if strings.Join(names, ">") != want {
		t.Fatalf("chain = %v, want %s", names, want)
	}
	if got := breadChain(m.tabs[0].breadSyms, 2); len(got) != 1 || got[0].name != "Title" {
		t.Fatalf("chain under the first heading = %+v, want Title", got)
	}
}

func TestBreadcrumbLayoutDropsTheLeftSide(t *testing.T) {
	segs := []breadSeg{
		{text: "internal", line: -1},
		{text: "editor"},
		{text: "breadcrumb.go"},
		{text: "layoutBreadcrumbs"},
	}
	// Wide enough for everything.
	row, hits := layoutBreadcrumbs(segs, 80)
	if !strings.Contains(row, "layoutBreadcrumbs") || len(hits) != 4 {
		t.Fatalf("wide row = %q with %d hits", row, len(hits))
	}

	// Too narrow: whole segments go from the left, the last one stays.
	row, hits = layoutBreadcrumbs(segs, 24)
	if !strings.HasPrefix(stripANSI(row), "…› ") {
		t.Fatalf("narrow row = %q, want the ellipsis prefix", stripANSI(row))
	}
	if !strings.Contains(stripANSI(row), "layoutBreadcrumbs") {
		t.Fatalf("narrow row = %q, want the innermost name kept", stripANSI(row))
	}
	if len(hits) == 0 {
		t.Fatal("the remaining segment lost its hit box")
	}
	last := hits[len(hits)-1]
	if last.x1 >= 24 {
		t.Fatalf("hit %+v reaches past the pane width", last)
	}
	if got := lipgloss.Width(row); got != 24 {
		t.Fatalf("row %q paints %d cells, want exactly 24", stripANSI(row), got)
	}
}

func TestBreadcrumbClickJumpsToTheDeclaration(t *testing.T) {
	m := breadModel(t, "main.go", breadSrc)
	m.tabs[0].buf.SetCursor(8, 3)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("the local scan must answer synchronously")
	}
	_, hits := m.breadcrumbRow(0)
	var push breadHit
	found := false
	for _, h := range hits {
		if h.line == 6 {
			push, found = h, true
		}
	}
	if !found {
		t.Fatalf("no hit for the method: %+v", hits)
	}
	if !m.clickBreadcrumb(0, push.x0) {
		t.Fatal("the click on a segment did not resolve")
	}
	if got := m.tabs[0].buf.CurLine(); got != 6 {
		t.Fatalf("caret on line %d after the click, want 6", got)
	}
	if len(m.curPane().backs) == 0 {
		t.Fatal("the jump was not recorded for Ctrl+Alt+←")
	}

	// The file name is not a jump target: the file is already open.
	if m.clickBreadcrumb(0, 0) {
		t.Fatal("clicking the file name moved the caret")
	}
}

func TestBreadcrumbRowTakesTheFirstPaneLine(t *testing.T) {
	m := breadModel(t, "main.go", breadSrc)
	m.tabs[0].buf.SetCursor(8, 3)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("the local scan must answer synchronously")
	}
	rows := m.renderPaneRows(0, 8, m.paneTotalWidth(0))
	first := stripANSI(rows[0])
	if !strings.Contains(first, "main.go") || !strings.Contains(first, "Push") {
		t.Fatalf("row 0 = %q, want the breadcrumb strip", first)
	}
	// The line under the strip is the first buffer line, not the second.
	second := stripANSI(rows[1])
	if !strings.Contains(second, "package main") {
		t.Fatalf("row 1 = %q, want the first buffer line", second)
	}
	// A click under the strip lands on line 0, which is what the shifted
	// strip would break.
	if ln, _, _ := m.clickPosToLineCol(0, 1, m.gutterWidthForTab(&m.tabs[0])+2); ln != 0 {
		t.Fatalf("click on the first text row = line %d, want 0", ln)
	}
	// Pins (when on) sit between the strip and the text.
	if m.breadRows(0) != 1 {
		t.Fatalf("breadRows = %d, want 1", m.breadRows(0))
	}
}

func TestBreadcrumbsOffCostNoRow(t *testing.T) {
	m := breadModel(t, "main.go", breadSrc)
	m.bread = false
	if got := m.breadRows(0); got != 0 {
		t.Fatalf("breadRows with the strip off = %d, want 0", got)
	}
	rows := m.renderPaneRows(0, 6, m.paneTotalWidth(0))
	if got := stripANSI(rows[0]); strings.Contains(got, "main.go ›") {
		t.Fatalf("row 0 = %q, want the buffer without a strip", got)
	}
	if ln, _, _ := m.clickPosToLineCol(0, 0, m.gutterWidthForTab(&m.tabs[0])+2); ln != 0 {
		t.Fatalf("click on row 0 = line %d, want 0", ln)
	}

	// A second toggle must restore the row and mark the session.
	m.toggleBreadcrumbs()
	if !m.bread || !m.breadTouched {
		t.Fatalf("toggle left bread=%v touched=%v", m.bread, m.breadTouched)
	}
	if m.msg == "" {
		t.Fatal("the toggle did not report the new state")
	}
}

func TestBreadcrumbCacheFollowsTheBuffer(t *testing.T) {
	m := breadModel(t, "main.go", breadSrc)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("unexpected async request for a Go file")
	}
	if len(m.tabs[0].breadSyms) == 0 {
		t.Fatal("the cache stayed empty")
	}
	before := m.tabs[0].breadChanges

	// A caret move is not a change: the cache must stand.
	m.tabs[0].buf.SetCursor(8, 0)
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("a caret move re-requested the symbols")
	}
	if m.tabs[0].breadChanges != before {
		t.Fatal("a caret move invalidated the cache")
	}

	// An edit is: the next request rescans the buffer.
	m.tabs[0].buf.InsertText("\nfunc extra() {}\n")
	if m.tabs[0].buf.Changes() == before {
		t.Fatal("the fixture did not change the text")
	}
	if cmd := m.requestBreadcrumbs(); cmd != nil {
		t.Fatal("a local rescan must not need a cmd")
	}
	if m.tabs[0].breadChanges != m.tabs[0].buf.Changes() {
		t.Fatal("the cache was not refreshed to the new change counter")
	}
}

func TestBreadcrumbStripsRefuseAnEmptyUntitledBuffer(t *testing.T) {
	m := breadModel(t, "", "")
	if got := m.breadRows(0); got != 0 {
		t.Fatalf("breadRows on an empty untitled buffer = %d, want 0", got)
	}
}
