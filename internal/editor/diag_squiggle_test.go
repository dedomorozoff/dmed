package editor

import (
	"path/filepath"
	"strings"
	"testing"

	"dmed/internal/lsp"
)

// diagSpans is the whole geometry of a squiggle: which cells of one line a
// diagnostic covers. The table is the contract, including the cases a server
// actually sends — a zero-width range, a range that runs past the line, a
// multi-line range, a missing severity.
func TestDiagSpans(t *testing.T) {
	// An identity mapping: raw column == expanded column, as on a line with no
	// tabs.
	ident := func(n int) []int {
		out := make([]int, n+1)
		for i := range out {
			out[i] = i
		}
		return out
	}
	const lineLen = 12

	cases := []struct {
		name  string
		diags []lsp.Diagnostic
		ln    int
		want  []diagSpan
	}{
		{
			name:  "single line range",
			diags: []lsp.Diagnostic{{Line: 2, Col: 3, EndLine: 2, EndCol: 7, Severity: 1}},
			ln:    2,
			want:  []diagSpan{{start: 3, end: 7, sev: 1}},
		},
		{
			name:  "another line is untouched",
			diags: []lsp.Diagnostic{{Line: 2, Col: 3, EndLine: 2, EndCol: 7}},
			ln:    3,
			want:  nil,
		},
		{
			name:  "zero width marks one cell",
			diags: []lsp.Diagnostic{{Line: 1, Col: 4, EndLine: 1, EndCol: 4, Severity: 2}},
			ln:    1,
			want:  []diagSpan{{start: 4, end: 5, sev: 2}},
		},
		{
			name:  "zero width at the end of the line marks the last cell",
			diags: []lsp.Diagnostic{{Line: 1, Col: lineLen, EndLine: 1, EndCol: lineLen}},
			ln:    1,
			want:  []diagSpan{{start: lineLen - 1, end: lineLen, sev: 1}},
		},
		{
			name:  "a range past the line clamps",
			diags: []lsp.Diagnostic{{Line: 1, Col: 8, EndLine: 1, EndCol: 900}},
			ln:    1,
			want:  []diagSpan{{start: 8, end: lineLen, sev: 1}},
		},
		{
			name:  "first line of a multi-line range runs to the end",
			diags: []lsp.Diagnostic{{Line: 1, Col: 5, EndLine: 3, EndCol: 2, Severity: 3}},
			ln:    1,
			want:  []diagSpan{{start: 5, end: lineLen, sev: 3}},
		},
		{
			name:  "middle line of a multi-line range is whole",
			diags: []lsp.Diagnostic{{Line: 1, Col: 5, EndLine: 3, EndCol: 2}},
			ln:    2,
			want:  []diagSpan{{start: 0, end: lineLen, sev: 1}},
		},
		{
			name:  "last line of a multi-line range starts at column zero",
			diags: []lsp.Diagnostic{{Line: 1, Col: 5, EndLine: 3, EndCol: 2, Severity: 2}},
			ln:    3,
			want:  []diagSpan{{start: 0, end: 2, sev: 2}},
		},
		{
			name:  "a missing severity reads as an error",
			diags: []lsp.Diagnostic{{Line: 0, Col: 0, EndLine: 0, EndCol: 3}},
			ln:    0,
			want:  []diagSpan{{start: 0, end: 3, sev: 1}},
		},
		{
			name:  "a hint keeps its severity",
			diags: []lsp.Diagnostic{{Line: 0, Col: 0, EndLine: 0, EndCol: 3, Severity: 4}},
			ln:    0,
			want:  []diagSpan{{start: 0, end: 3, sev: 4}},
		},
	}
	for _, c := range cases {
		got := diagSpans(c.diags, c.ln, ident(lineLen), lineLen)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d spans, want %d (%v)", c.name, len(got), len(c.want), got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: span %d = %+v, want %+v", c.name, i, got[i], c.want[i])
			}
		}
	}
	// An empty line has no cell to mark, however the server frames the range.
	if got := diagSpans([]lsp.Diagnostic{{Line: 0, Col: 0, EndLine: 0, EndCol: 0}}, 0, []int{0}, 0); len(got) != 0 {
		t.Errorf("an empty line got %v", got)
	}
}

// A diagnostic column is a column of the buffer, but the screen expands tabs:
// the span has to be translated through the same table the painter uses, or the
// squiggle lands under the wrong characters on any indented file.
func TestDiagSpansFollowTabs(t *testing.T) {
	// "\tx" — the tab takes four cells, so the 'x' is cell 4.
	rawToExp := []int{0, 4, 5}
	got := diagSpans([]lsp.Diagnostic{{Line: 0, Col: 1, EndLine: 0, EndCol: 2}}, 0, rawToExp, 2)
	if len(got) != 1 {
		t.Fatalf("got %d spans", len(got))
	}
	if got[0].start != 4 || got[0].end != 5 {
		t.Fatalf("span = %+v, want the cell of the 'x' after the tab", got[0])
	}
}

// Two diagnostics over one cell: the more severe one paints, whichever order the
// server listed them in.
func TestDiagSpansForCellWorstWins(t *testing.T) {
	spans := []diagSpan{{start: 0, end: 6, sev: 2}, {start: 2, end: 4, sev: 1}}
	for i := 0; i < 6; i++ {
		want := 2
		if i >= 2 && i < 4 {
			want = 1
		}
		if got := diagSpansForCell(spans, i); got != want {
			t.Errorf("cell %d = %d, want %d", i, got, want)
		}
	}
	if got := diagSpansForCell(spans, 9); got != 0 {
		t.Errorf("a cell outside every span = %d, want 0", got)
	}
}

// The underline reaches the painted row: a curly underline (SGR 4:3) in the
// severity colour, on the diagnostic's cells only, with the text unchanged.
func TestSquiggleIsPaintedInTheLine(t *testing.T) {
	dir := t.TempDir()
	f := writeTemp(t, dir, "s.go", "var alpha = 1\nvar beta = 2\n")
	m := New(f)
	m.width, m.height = 80, 24
	abs, _ := filepath.Abs(f)
	m.diags[abs] = []lsp.Diagnostic{{Line: 0, Col: 4, EndLine: 0, EndCol: 9, Severity: 1}}

	full := m.View().Content
	marked := ""
	for _, row := range strings.Split(full, "\n") {
		if strings.Contains(stripANSI(row), "alpha") {
			marked = row
			break
		}
	}
	if marked == "" {
		t.Fatalf("the marked line is not on screen:\n%s", stripANSI(full))
	}
	if !strings.Contains(marked, "4:3") {
		t.Fatalf("no curly underline on the diagnostic's line: %q", marked)
	}
	// The other line stays plain.
	for _, row := range strings.Split(full, "\n") {
		if strings.Contains(stripANSI(row), "beta") && strings.Contains(row, "4:3") {
			t.Fatalf("an unmarked line carries the underline: %q", row)
		}
	}
	// The squiggle is decoration: the visible text must be exactly the code.
	if got := strings.TrimSpace(stripANSI(marked)); !strings.HasSuffix(got, "var alpha = 1") {
		t.Fatalf("the row's text changed: %q", got)
	}
}

// The same file in a split pane, or a tab that is not in front, keeps its
// squiggles: they belong to the buffer, not to the focus.
func TestSquiggleIsPerFileNotPerFocus(t *testing.T) {
	dir := t.TempDir()
	a := writeTemp(t, dir, "a.go", "var one = 1\n")
	b := writeTemp(t, dir, "b.go", "var two = 2\n")
	m := New(a, b)
	m.width, m.height = 80, 24
	absA, _ := filepath.Abs(a)
	m.diags[absA] = []lsp.Diagnostic{{Line: 0, Col: 4, EndLine: 0, EndCol: 7}}

	if !strings.Contains(m.renderLine(m.curPane(), &m.tabs[0], 0, 40, false, nil, false), "4:3") {
		t.Fatal("the file's own diagnostics were not painted for a pane that is not focused")
	}
	if strings.Contains(m.renderLine(m.curPane(), &m.tabs[1], 0, 40, false, nil, false), "4:3") {
		t.Fatal("another file got the squiggle")
	}
}
