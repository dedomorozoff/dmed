package editor

import (
	"strings"
	"testing"
)

// TestOutlineFallsBackToLocalScan pins the bare-server behaviour: a Markdown
// file has no language server in the table, and the outline must open from the
// built-in scan instead of refusing the chord. Markdown is the honest test
// case — Go would ask gopls first, and whether gopls is installed is a property
// of the machine, not of this test.
func TestOutlineFallsBackToLocalScan(t *testing.T) {
	dir := t.TempDir()
	f := writeTemp(t, dir, "README.md", "# Title\n\n## Install\n\n```sh\n# a comment, not a heading\n```\n")
	m := New(f)
	m.width, m.height = 80, 24

	if cmd := m.startOutlineCmd(); cmd != nil {
		t.Fatal("the local scan must answer without a tea.Cmd")
	}
	if !m.outlineOpen {
		t.Fatalf("outline did not open, status %q", m.msg)
	}
	var names []string
	for _, s := range m.outline {
		names = append(names, s.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "Title") || !strings.Contains(joined, "Install") {
		t.Fatalf("outline = %v", names)
	}
	if strings.Contains(joined, "a comment") {
		t.Fatalf("a fenced shell comment leaked into the outline: %v", names)
	}
	if !strings.Contains(m.msg, "built-in") && m.msg != m.t("msg.outline_local") {
		t.Fatalf("status = %q, want the local-scan note", m.msg)
	}
}

func TestLocalOutlineForGo(t *testing.T) {
	syms, ok := localOutlineFor("x.go", "package x\n\nfunc main() {}\n\ntype Queue struct{}\n\nfunc (q *Queue) Push() {}\n")
	if !ok {
		t.Fatal("a .go file must have a local scanner")
	}
	if len(syms) != 3 {
		t.Fatalf("symbols = %+v", syms)
	}
	got := syms[0].Name + "/" + itoa(syms[0].Kind) + " " + syms[1].Name + "/" + itoa(syms[1].Kind) + " " + syms[2].Name + "/" + itoa(syms[2].Kind)
	want := "main/12 Queue/23 Push/6"
	if got != want {
		t.Fatalf("symbols = %q, want %q", got, want)
	}
}

func TestLocalOutlineUnsupportedType(t *testing.T) {
	if _, ok := localOutlineFor("notes.txt", "# heading\n"); ok {
		t.Fatal("a .txt file has no local scanner")
	}
}

// TestSymKindGlyphs pins the LSP numbers the glyph table reads. 6 (method) and
// 11 (interface) are the pair a shifted table swaps without a failure anywhere
// else.
func TestSymKindGlyphs(t *testing.T) {
	m := New()
	cases := map[int]string{
		2: "M", 3: "n", 5: "C", 6: "m", 8: "F", 9: "c", 10: "E",
		11: "I", 12: "f", 13: "v", 14: "k", 23: "S", 99: "·",
	}
	for kind, want := range cases {
		if got := m.symKindGlyph(kind); got != want {
			t.Errorf("symKindGlyph(%d) = %q, want %q", kind, got, want)
		}
	}
}
