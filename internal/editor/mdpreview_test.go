package editor

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ctrlAltM is the chord that toggles the preview. Ctrl+Alt is the family the
// palette also reaches, so a scenario that cannot press it still has a route.
var ctrlAltM = tea.KeyPressMsg{Code: 'm', Mod: tea.ModCtrl | tea.ModAlt}

// openMarkdownTab is the setup the preview tests share: an 80x24 editor with
// one Markdown file open and the preview switched on.
func openMarkdownTab(t *testing.T, src string) Model {
	t.Helper()
	dir := t.TempDir()
	p := writeTemp(t, dir, "README.md", src)
	m := New(p)
	m.width, m.height = 80, 24
	m = press(m, ctrlAltM)
	if m.cur().md == nil {
		t.Fatalf("Ctrl+Alt+M did not open the preview (status %q)", m.msg)
	}
	return m
}

// TestMarkdownPreviewRendersBlocks pins the subset the renderer promises: the
// markup is gone, the text it wrapped is not, and each block is painted in its
// own shape.
func TestMarkdownPreviewRendersBlocks(t *testing.T) {
	const src = "# Title\n\nSome *emphasis*, `code` and [link](https://x).\n\n" +
		"- one\n- [x] done\n\n1. first\n\n> quoted\n\n" +
		"```go\nfunc main() {}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"
	m := New()
	rows := m.renderMarkdown(src, 60)
	text := stripANSI(strings.Join(rows, "\n"))

	for _, want := range []string{"Title", "emphasis", "code", "link", "one", "done", "1.", "quoted", "func main() {}", "a", "b"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered preview lost %q:\n%s", want, text)
		}
	}
	for _, bad := range []string{"# Title", "```", "*emphasis*", "](", "> quoted", "|---"} {
		if strings.Contains(text, bad) {
			t.Errorf("rendered preview still shows the markup %q:\n%s", bad, text)
		}
	}
	if !strings.Contains(text, m.g.bullet+" one") {
		t.Errorf("a bullet item lost its marker:\n%s", text)
	}
	if !strings.Contains(text, m.g.check+" done") {
		t.Errorf("a checked task lost its box:\n%s", text)
	}

	// The heading and the fence body are styled, not plain: a preview that
	// dropped every escape would still pass the text checks above.
	styled := 0
	for _, row := range rows {
		if row != stripANSI(row) {
			styled++
		}
	}
	if styled < 2 {
		t.Fatalf("only %d styled rows: the preview is not painting", styled)
	}
}

// TestMarkdownPreviewRowsFitThePane: a row wider than the pane breaks the whole
// screen, because View joins rows and the terminal wraps the join. Every width
// of terminal has to survive a document with long words, a wide table and a
// long code line.
func TestMarkdownPreviewRowsFitThePane(t *testing.T) {
	src := strings.Repeat("word ", 80) + "\n\n" +
		"| long header name | " + strings.Repeat("x", 120) + " |\n|---|---|\n" +
		"| a very long cell that cannot fit | y |\n\n" +
		"```go\n" + strings.Repeat("x", 300) + "\n```\n\n" +
		"> " + strings.Repeat("quote ", 60) + "\n\n" +
		"- " + strings.Repeat("item ", 70) + "\n"
	m := New()
	for _, w := range []int{8, 16, 24, 40, 80, 120} {
		for i, row := range m.renderMarkdown(src, w) {
			if got := lipgloss.Width(row); got > w {
				t.Fatalf("width %d: row %d is %d cells wide: %q", w, i, got, stripANSI(row))
			}
		}
	}
}

// TestMarkdownPreviewReadsTheBuffer: the preview draws what the buffer holds,
// not what the file on disk holds — a dirty README must preview what the next
// save writes.
func TestMarkdownPreviewReadsTheBuffer(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "README.md", "# old\n")
	m := New(p)
	m.width, m.height = 80, 24
	m = typeStr(m, "new ")
	m = press(m, ctrlAltM)

	text := stripANSI(strings.Join(m.mdPreview(m.cur(), 80), "\n"))
	if !strings.Contains(text, "new") {
		t.Fatalf("the preview shows the disk, not the buffer:\n%s", text)
	}
}

// TestMarkdownPreviewRefusesANonMarkdownTab: the command says why instead of
// styling some other file as prose.
func TestMarkdownPreviewRefusesANonMarkdownTab(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "notes.txt", "hello\n")
	m := New(p)
	m.width, m.height = 80, 24
	m = press(m, ctrlAltM)
	if m.cur().md != nil {
		t.Fatal("a .txt tab must not open a Markdown preview")
	}
	if m.msg != m.t("msg.md_preview_no") {
		t.Fatalf("status = %q, want the refusal", m.msg)
	}
}

// TestMarkdownPreviewKeepsTypingOutOfTheBuffer: a preview draws text that looks
// editable, so the keys have to be dropped *and* explained; Esc is the way back.
func TestMarkdownPreviewKeepsTypingOutOfTheBuffer(t *testing.T) {
	m := openMarkdownTab(t, "# Title\n")
	before := m.cur().buf.Text()

	m = typeStr(m, "abc")
	if got := m.cur().buf.Text(); got != before {
		t.Fatalf("typing leaked into the buffer: %q", got)
	}
	if m.msg != m.t("msg.md_preview_readonly") {
		t.Fatalf("status = %q, want the read-only note", m.msg)
	}
	if v := m.View(); !strings.Contains(v.Content, "Title") {
		t.Fatal("the pane does not show the rendered document")
	}

	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.cur().md != nil {
		t.Fatal("Esc must return the tab to its source")
	}
	if m.cur().buf.Text() != before {
		t.Fatal("returning to the source must not edit it")
	}
}

// TestMarkdownPreviewScrollStopsAtTheEnd: the preview scrolls its rendered
// rows, and the end of the document is the end of those rows.
func TestMarkdownPreviewScrollStopsAtTheEnd(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		b.WriteString("paragraph line\n\n")
	}
	m := openMarkdownTab(t, b.String())

	m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.cur().md.off == 0 {
		t.Fatal("pgdown must scroll the preview")
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	for i := 0; i < 50; i++ {
		m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	maxOff := m.mdScrollMax()
	if maxOff <= 0 {
		t.Fatal("the document must be taller than the pane")
	}
	if m.cur().md.off != maxOff {
		t.Fatalf("scrolled to %d, want the end at %d", m.cur().md.off, maxOff)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.cur().md.off != 0 {
		t.Fatalf("home must return to the top, off=%d", m.cur().md.off)
	}

	// The wheel drives the same offset, not the pane's buffer offset.
	next, _ := m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 40, Y: 5})
	if nm := next.(Model); nm.cur().md.off == 0 {
		t.Fatal("the wheel must scroll the preview")
	}
}

// TestMarkdownPreviewSavesTheBuffer: the preview is a view, so Ctrl+S still
// writes the document under it.
func TestMarkdownPreviewSavesTheBuffer(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "README.md", "# one\n")
	m := New(p)
	m.width, m.height = 80, 24
	m = typeStr(m, "X")
	m = press(m, ctrlAltM)
	m = press(m, tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})

	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "X") {
		t.Fatalf("the preview refused the save: %q", data)
	}
}

// TestMarkdownPreviewToggleThroughThePalette: the chord and the palette are one
// command, and the palette is how a scenario reaches it when a pty cannot carry
// Ctrl+Alt.
func TestMarkdownPreviewToggleThroughThePalette(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "README.md", "# Title\n")
	m := New(p)
	m.width, m.height = 80, 24
	for _, cmd := range m.getPaletteCommands() {
		if cmd.id != "markdown_preview" {
			continue
		}
		cmd.action(&m)
		if m.cur().md == nil {
			t.Fatalf("the palette command did not toggle: %q", m.msg)
		}
		return
	}
	t.Fatal("the palette has no markdown_preview command")
}

// TestMarkdownPreviewCacheFollowsTheBuffer: the rendered rows are cached per
// tab, and the cache must notice a change made behind the preview — an agent
// apply or an external reload can rewrite the file while the reader is looking
// at it. A cache keyed on "the text I last saw" would also have allocated the
// whole document on every frame.
func TestMarkdownPreviewCacheFollowsTheBuffer(t *testing.T) {
	m := openMarkdownTab(t, "# before\n")
	if text := stripANSI(strings.Join(m.mdPreviewRows(m.cur(), 10, 60), "\n")); !strings.Contains(text, "before") {
		t.Fatalf("first render lost the heading: %s", text)
	}
	m.cur().buf.ReplaceRange(0, 0, len("# before"), []rune("# after"))
	if text := stripANSI(strings.Join(m.mdPreviewRows(m.cur(), 10, 60), "\n")); !strings.Contains(text, "after") {
		t.Fatalf("the cached rows did not follow the buffer: %s", text)
	}
}

// TestMarkdownPreviewIsAdvertisedOnTheStatusRow: a view mode nobody can see is
// a view mode nobody uses. The bottom row carries the chord while a Markdown
// file is shown as source, goes quiet for other file types, and gives the row
// back to the preview once it is on.
func TestMarkdownPreviewIsAdvertisedOnTheStatusRow(t *testing.T) {
	m := openMarkdownTab(t, "# Title\n")
	m.toggleMarkdownPreview() // back to the source
	if got := stripANSI(m.statusBar()); !strings.Contains(got, m.t("status.md_hint")) {
		t.Fatalf("the status row does not advertise the preview: %q", got)
	}
	if !strings.Contains(stripANSI(m.View().Content), m.t("status.md_hint")) {
		t.Fatal("the advertised hint is not on screen")
	}

	m.toggleMarkdownPreview()
	if got := stripANSI(m.statusBar()); strings.Contains(got, m.t("status.md_hint")) {
		t.Fatalf("the hint is still there with the preview open: %q", got)
	}

	dir := t.TempDir()
	plain := New(writeTemp(t, dir, "main.go", "package main\n"))
	plain.width, plain.height = 80, 24
	if got := stripANSI(plain.statusBar()); strings.Contains(got, plain.t("status.md_hint")) {
		t.Fatalf("a Go file advertises a Markdown preview: %q", got)
	}
}

// TestMarkdownPreviewIsNotAPageToClickIn: a rendered document has no caret to
// move, so a click is swallowed rather than dragging a selection the reader
// cannot see. The same holds for a paste, and the status bar says why the
// position is gone.
func TestMarkdownPreviewIsNotAPageToClickIn(t *testing.T) {
	m := openMarkdownTab(t, "# Title\n\nsecond line\n")
	before := m.cur().buf
	curLn, curCol := before.CurLine(), before.Col()

	_ = m.handleMouseClick(tea.MouseClickMsg{Button: tea.MouseLeft, X: 20, Y: 4})
	if got := m.cur().buf; got.CurLine() != curLn || got.Col() != curCol || got.HasSelection() {
		t.Fatalf("the click moved the hidden caret to %d:%d", got.CurLine(), got.Col())
	}
	if m.cur().md == nil {
		t.Fatal("the click closed the preview")
	}

	next, _ := m.Update(tea.PasteMsg{Content: "pasted"})
	m = next.(Model)
	if strings.Contains(m.cur().buf.Text(), "pasted") {
		t.Fatalf("the paste landed in the buffer: %q", m.cur().buf.Text())
	}
	if m.msg != m.t("msg.md_preview_readonly") {
		t.Fatalf("status = %q, want the read-only note", m.msg)
	}

	if !strings.Contains(stripANSI(m.statusBar()), m.t("status.md_preview")) {
		t.Fatalf("the status bar still reports a caret: %q", stripANSI(m.statusBar()))
	}
	if !strings.Contains(stripANSI(m.paneStatusBar(0)), m.t("status.md_preview")) {
		t.Fatalf("the per-pane status bar still reports a caret: %q", stripANSI(m.paneStatusBar(0)))
	}
	// A strip naming declarations the hidden caret is inside, and headers
	// pinned above rows the preview painted, are both rows of a page that is
	// not on screen.
	m.bread, m.sticky = true, true
	if got := m.breadRows(0); got != 0 {
		t.Fatalf("breadRows on a preview = %d, want 0", got)
	}
	if pins := m.stickyLines(0, m.dispRows(0, 40), 10); len(pins) != 0 {
		t.Fatalf("sticky pins on a preview = %v, want none", pins)
	}
}

// TestMarkdownPreviewChipIsAButtonBackToTheSource: the status-bar label is
// clickable — a click inside its painted cell returns the tab to the source,
// the same way Esc does, and a click elsewhere on the bar leaves the preview
// alone.
func TestMarkdownPreviewChipIsAButtonBackToTheSource(t *testing.T) {
	m := openMarkdownTab(t, "# Title\n\nbody\n")
	x0, x1, ok := m.mdPreviewButtonBox()
	if !ok || x1 <= x0 {
		t.Fatalf("mdPreviewButtonBox = (%d, %d, %v), want the painted chip", x0, x1, ok)
	}
	plain := []rune(stripANSI(m.statusBar()))
	if x1 > len(plain) {
		t.Fatalf("the box %d..%d is outside the %d-cell status row", x0, x1, len(plain))
	}
	if got := strings.TrimSpace(string(plain[x0:x1])); got != m.t("status.md_preview") {
		t.Fatalf("the box %d..%d names %q, want %q", x0, x1, got, m.t("status.md_preview"))
	}

	// A click elsewhere on the row does not leave the preview.
	_ = m.handleMouseClick(tea.MouseClickMsg{Button: tea.MouseLeft, X: x0 - 1, Y: m.statusBarRow()})
	if m.cur().md == nil {
		t.Fatal("a click left of the chip closed the preview")
	}

	// The chip itself does.
	_ = m.handleMouseClick(tea.MouseClickMsg{Button: tea.MouseLeft, X: x0, Y: m.statusBarRow()})
	if m.cur().md != nil {
		t.Fatal("a click on the chip did not return to the source")
	}
	if m.msg != m.t("msg.md_preview_off") {
		t.Fatalf("status = %q, want the source note", m.msg)
	}
	if _, _, ok := m.mdPreviewButtonBox(); ok {
		t.Fatal("the source tab still reports a preview button")
	}
}

// TestMarkdownPreviewLeavesForAJump: a path:line jump names a source position,
// so the tab it lands in must show that source — a caret moving behind the
// document would be a jump the reader never sees.
func TestMarkdownPreviewLeavesForAJump(t *testing.T) {
	m := openMarkdownTab(t, "# one\n\n## two\n\n## three\n")
	m.openLocation(m.cur().path, 5, 1)
	if m.cur().md != nil {
		t.Fatal("the jump left the tab in preview mode")
	}
	if got := m.cur().buf.CurLine(); got != 4 {
		t.Fatalf("caret line = %d, want 4", got)
	}
}
