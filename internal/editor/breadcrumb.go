package editor

import (
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/lsp"
)

// Breadcrumbs: one row above the text naming the file and the chain of
// declarations the caret is inside — `main.go › Editor › handleKey › switch`.
//
// The chain is built from document symbols, so the same row works for every
// language the editor can outline: the language server's tree when one is up,
// the built-in Go/Markdown scan otherwise (internal/outline), which is what
// keeps the row alive on a bare server. The symbols are cached per tab and
// invalidated by the buffer's change counter; the row itself is rebuilt on
// every frame from that cache, because it depends on the caret, not on the
// text.
//
// The row is the top line of a pane's text area, above the sticky headers. It
// is a row *inside* the pane rather than a strip outside it: the pane's height,
// scroll bounds and hit-testing all already agree on where the text starts, and
// one row taken from that budget keeps them in agreement (see breadRows).

// symSpan is one declaration's range, flattened from the symbol tree.
type symSpan struct {
	name   string
	line   int
	end    int
	col    int
	detail string
}

// breadSeg is one clickable segment of the row. A segment with line < 0 is the
// file name and is not clickable: the file is already open.
type breadSeg struct {
	text string
	line int
	col  int
}

// breadHit is a segment's cell range inside the pane, for the mouse.
type breadHit struct {
	x0, x1 int
	line   int
	col    int
}

var (
	breadStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	breadLastStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Bold(true)
	breadSepStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
)

// breadSeparator is the divider between segments. It is ASCII-wide (three
// cells) so the hit boxes can be counted in runes without a width table.
const breadSeparator = " › "

// spansFromSymbols flattens the tree into ranges sorted for the chain walk:
// outer declarations first. Children come from the server already nested, but
// the local scan emits a flat list, and sorting here lets both go through one
// path.
func spansFromSymbols(syms []lsp.DocumentSymbol) []symSpan {
	var out []symSpan
	var walk func([]lsp.DocumentSymbol)
	walk = func(list []lsp.DocumentSymbol) {
		for _, s := range list {
			end := s.EndLine
			if end < s.Line {
				end = s.Line
			}
			out = append(out, symSpan{name: s.Name, line: s.Line, end: end, col: s.Col, detail: s.Detail})
			walk(s.Children)
		}
	}
	walk(syms)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].end > out[j].end
	})
	return out
}

// symbolChain returns the spans containing line, outermost first. A span that
// is not nested in the previous one is skipped rather than appended: siblings
// that both claim the line (a cursor on a one-line function whose type sits on
// the same line) would otherwise paint a chain that never existed.
func symbolChain(spans []symSpan, line int) []symSpan {
	var inside []symSpan
	for _, s := range spans {
		if s.line <= line && line <= s.end {
			inside = append(inside, s)
		}
	}
	var chain []symSpan
	for _, s := range inside {
		if n := len(chain); n > 0 {
			p := chain[n-1]
			if s.line < p.line || s.end > p.end {
				continue
			}
			if s.line == p.line && s.name == p.name {
				continue
			}
		}
		chain = append(chain, s)
	}
	return chain
}

// receiverOf reads the receiver type the built-in Go scan writes into Detail
// ("on Queue"): a method belongs to its type for the reader even when the two
// ranges are siblings in the file, and the breadcrumb is where that shows.
func receiverOf(detail string) string {
	const p = "on "
	if strings.HasPrefix(detail, p) {
		return strings.TrimSpace(detail[len(p):])
	}
	return ""
}

// breadChain puts the receiver in front of a method whose type is not already
// an enclosing range. The language server may nest it itself; this covers the
// built-in scan, where a method and its type are two top-level declarations.
func breadChain(spans []symSpan, line int) []symSpan {
	chain := symbolChain(spans, line)
	if len(chain) == 0 {
		return chain
	}
	last := chain[len(chain)-1]
	recv := receiverOf(last.detail)
	if recv == "" {
		return chain
	}
	if len(chain) >= 2 && chain[len(chain)-2].name == recv {
		return chain
	}
	for _, s := range spans {
		if s.name != recv || s.line > last.line {
			continue
		}
		return append([]symSpan{s}, chain...)
	}
	return chain
}

// breadRows is how many rows the breadcrumb strip takes from a pane's text
// area: one, unless it is switched off, the pane is a picture, the pane is a
// Markdown preview, or the buffer is an empty untitled one (a strip naming
// nothing is noise above a blank page).
//
// A preview is excluded for the same reason a picture is: the strip is a chain
// of declarations the *caret* is inside, and a preview has no caret on screen.
// Its segments would also be click targets that jumped a reader to a line they
// cannot see, and the row itself would be one the preview never painted.
func (m Model) breadRows(paneIdx int) int {
	if !m.bread || paneIdx < 0 || paneIdx >= len(m.panes) {
		return 0
	}
	idx := m.panes[paneIdx].tabIdx
	if idx < 0 || idx >= len(m.tabs) {
		return 0
	}
	t := &m.tabs[idx]
	if t.img != nil || t.md != nil {
		return 0
	}
	// An untitled buffer has no file to name: the strip would be the word
	// "[untitled]" over a blank page, and it would take a row from every
	// scratch buffer the editor opens.
	if t.path == "" {
		return 0
	}
	return 1
}

// breadcrumbRow builds the strip and its click targets for one pane.
func (m Model) breadcrumbRow(paneIdx int) (string, []breadHit) {
	if m.breadRows(paneIdx) == 0 {
		return "", nil
	}
	t := &m.tabs[m.panes[paneIdx].tabIdx]
	segs := []breadSeg{{text: t.name(m.baseDir()), line: -1}}
	for _, s := range breadChain(t.breadSyms, t.buf.CurLine()) {
		segs = append(segs, breadSeg{text: s.name, line: s.line, col: s.col})
	}
	return layoutBreadcrumbs(segs, m.paneTotalWidth(paneIdx))
}

// layoutBreadcrumbs renders the strip to exactly w cells, dropping whole
// segments from the left when it does not fit. The last segment is the
// declaration under the caret, which is the one the reader is asking about, so
// it survives every cut; only a single segment too long for the pane is
// truncated, and then its hit box still covers what is painted.
func layoutBreadcrumbs(segs []breadSeg, w int) (string, []breadHit) {
	if w <= 0 || len(segs) == 0 {
		return "", nil
	}
	prefix := ""
	for {
		text, hits, n := breadPlain(segs, prefix)
		if n <= w {
			return paintBread(segs, prefix) + strings.Repeat(" ", w-n), hits
		}
		if len(segs) <= 1 {
			// One segment wider than the pane: cut its tail rather than the
			// head, because the start of a name is what tells two apart.
			avail := w - utf8.RuneCountInString(prefix) - 1
			if avail < 1 {
				return paintBread(nil, ""), nil
			}
			r := []rune(segs[0].text)
			if len(r) > avail {
				segs = []breadSeg{{text: string(r[:avail]) + "…", line: segs[0].line, col: segs[0].col}}
			}
			text, hits, n = breadPlain(segs, prefix)
			_ = text
			return paintBread(segs, prefix) + strings.Repeat(" ", max(0, w-n)), hits
		}
		segs = segs[1:]
		prefix = "…› "
	}
}

// breadPlain lays the segments out as plain text and returns the visible
// width; hits are cell offsets from the pane's left edge.
func breadPlain(segs []breadSeg, prefix string) (string, []breadHit, int) {
	var b strings.Builder
	b.WriteString(prefix)
	x := utf8.RuneCountInString(prefix)
	hits := make([]breadHit, 0, len(segs))
	for i, s := range segs {
		if i > 0 {
			b.WriteString(breadSeparator)
			x += utf8.RuneCountInString(breadSeparator)
		}
		n := utf8.RuneCountInString(s.text)
		hits = append(hits, breadHit{x0: x, x1: x + n - 1, line: s.line, col: s.col})
		b.WriteString(s.text)
		x += n
	}
	return b.String(), hits, x
}

// paintBread is breadPlain with the styles applied. The visible width is the
// same, which is why the hit boxes can be measured once, unstyled.
func paintBread(segs []breadSeg, prefix string) string {
	var b strings.Builder
	if prefix != "" {
		b.WriteString(breadSepStyle.Render(prefix))
	}
	for i, s := range segs {
		if i > 0 {
			b.WriteString(breadSepStyle.Render(breadSeparator))
		}
		style := breadStyle
		if i == len(segs)-1 {
			style = breadLastStyle
		}
		b.WriteString(style.Render(s.text))
	}
	return b.String()
}

// ---------- where the symbols come from ----------

// breadcrumbMsg carries a document-symbol reply for one tab. The generation
// stamp is the model's, not the tab's: a reply that arrives after the tab was
// closed or another request was armed belongs to a row nobody is looking at.
type breadcrumbMsg struct {
	path string
	gen  int
	syms []lsp.DocumentSymbol
	err  error
}

// requestBreadcrumbs refreshes the cached symbols of the active tab when the
// text moved on. It is cheap enough to call on every message: the cache is
// checked against the buffer's change counter first, and the local scan is a
// parse of a file already in memory.
//
// A language server that is not running yet is not started for this row: the
// strip is a hint, and spawning a server to paint it would make opening a file
// slower than the file. Once the editor's first highlight pass has spawned the
// server (the same pass that makes the diagnostics exist), the richer tree is
// picked up on the next change.
func (m *Model) requestBreadcrumbs() tea.Cmd {
	if !m.bread {
		return nil
	}
	t := m.cur()
	if t == nil || t.path == "" || t.img != nil {
		return nil
	}
	changes := t.buf.Changes()
	if t.breadSyms != nil && t.breadChanges == changes {
		return nil
	}
	if t.breadInflight {
		return nil
	}
	if m.lspClient != nil {
		cmd, _, lang := m.lspResolve(strings.ToLower(filepath.Ext(t.path)))
		if cmd != "" {
			if _, err := exec.LookPath(cmd); err == nil {
				m.breadGen++
				gen := m.breadGen
				path := t.path
				text := t.buf.Text()
				c := m.lspClient
				t.breadInflight = true
				return func() tea.Msg {
					_ = c.EnsureOpened(path, lang, text)
					syms, err := c.DocumentSymbols(path)
					return breadcrumbMsg{path: path, gen: gen, syms: syms, err: err}
				}
			}
		}
	}
	// No server: the built-in scan answers for the file types it knows.
	syms, ok := localOutlineFor(t.path, t.buf.Text())
	if !ok {
		return nil
	}
	t.breadSyms = spansFromSymbols(syms)
	t.breadChanges = changes
	return nil
}

// applyBreadcrumbs stores a reply for the tab that asked for it.
func (m *Model) applyBreadcrumbs(msg breadcrumbMsg) {
	if msg.gen != m.breadGen {
		return
	}
	for i := range m.tabs {
		t := &m.tabs[i]
		if t.path != msg.path {
			continue
		}
		t.breadInflight = false
		if msg.err != nil {
			// A server that answers an error leaves the last chain painted:
			// the row is context, and blanking it on a transient failure is
			// worse than a stale name.
			return
		}
		t.breadSyms = spansFromSymbols(msg.syms)
		t.breadChanges = t.buf.Changes()
		return
	}
}

// breadcrumbTopRow is the editor-relative row where a pane's breadcrumb strip
// is painted. The top pane (and the only pane) starts at 0; the bottom pane of
// a horizontal split starts after the top pane's rows, its own status line and
// the divider — the same arithmetic editorRows uses to assemble the frame.
func (m Model) breadcrumbTopRow(paneIdx int) int {
	if m.layout == splitHoriz && paneIdx == 1 {
		return m.paneViewHeight(0) + 1
	}
	return 0
}

// paneLocalX maps a screen column to a column inside the pane, returning -1
// when the pointer is left of it (the tree rail, or the other pane's cells).
func (m Model) paneLocalX(paneIdx, x int) int {
	lx := x - m.leftRailWidth()
	if m.layout == splitVert && paneIdx == 1 {
		lx -= m.paneTotalWidth(0) + 1
	}
	if lx < 0 {
		return -1
	}
	return lx
}

// clickBreadcrumb jumps to the declaration whose segment sits at col (a pane
// cell, the pane's left edge is 0). It records the jump like every other
// navigation, so Ctrl+Alt+← brings the reader back.
func (m *Model) clickBreadcrumb(paneIdx, col int) bool {
	_, hits := m.breadcrumbRow(paneIdx)
	for _, h := range hits {
		if h.line < 0 || col < h.x0 || col > h.x1 {
			continue
		}
		t := &m.tabs[m.panes[paneIdx].tabIdx]
		m.pushJump()
		m.placeCaret(t, h.line+1, h.col+1)
		m.clampScroll()
		return true
	}
	return false
}

// toggleBreadcrumbs flips the strip and remembers that the user, not the
// config file, decides from now on.
func (m *Model) toggleBreadcrumbs() tea.Cmd {
	m.bread = !m.bread
	m.breadTouched = true
	if m.bread {
		m.msg = m.t("msg.breadcrumbs_on")
	} else {
		m.msg = m.t("msg.breadcrumbs_off")
	}
	return m.requestBreadcrumbs()
}
