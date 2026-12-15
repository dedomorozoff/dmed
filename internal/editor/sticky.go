package editor

import (
	"sort"
	"strconv"
	"strings"

	"dmed/internal/syntax"
)

// Sticky context: while a pane is scrolled into a block, the block's header
// (and its enclosing header) stay pinned above the viewport. The rows are
// display-only — they are not part of dispRows, carry no caret and are never
// edited — so folding, wrapping, the gutter and every existing scroll path
// keep their meaning. The chain comes from the indentation fold scan, which is
// already cached per buffer and is the only syntax knowledge this editor has.
const maxStickyRows = 2

// stickyLines returns the buffer lines to pin above the pane viewport, from the
// outermost enclosing block inward. It answers nil when the pane is at the top,
// when the first visible line belongs to no block, or when the pane is too
// short to spend rows on context.
//
// The row under the top edge names the scope. When it is blank (a gap between
// declarations, a run of empty lines inside a function), the first non-blank
// row just below it is used instead: a blank line has no indentation of its
// own, yet the header above it is exactly what the reader lost.
func (m Model) stickyLines(paneIdx int, disp []dispRow, h int) []int {
	return m.stickyLinesAt(paneIdx, disp, h, m.panes[paneIdx].offsetY)
}

// stickyLinesAt is stickyLines for a hypothetical offset. maxScrollOffset needs
// to ask what the bottom would look like before the pane is there, because the
// headers the bottom reveals are exactly the rows the last lines must clear.
func (m Model) stickyLinesAt(paneIdx int, disp []dispRow, h, offsetY int) []int {
	h -= m.breadRows(paneIdx)
	if !m.sticky || h < 4 || len(disp) == 0 {
		return nil
	}
	p := &m.panes[paneIdx]
	if offsetY <= 0 || offsetY >= len(disp) {
		return nil
	}
	t := &m.tabs[p.tabIdx]
	// Neither a picture nor a Markdown preview is laid out in display rows, so
	// a header pinned "above the viewport" would name a scope the reader is
	// not looking at and sit on a row the renderer already painted.
	if t.img != nil || t.md != nil {
		return nil
	}
	tabW := m.tabStop(t)

	anchor, self := -1, false
	cont := false
	// A handful of rows is enough: scanning the whole viewport would pin the
	// header of a block that begins at the bottom of the screen.
	scan := min(len(disp), offsetY+6)
	for di := offsetY; di < scan; di++ {
		d := disp[di]
		if d.summary {
			// The synthetic row of a folded block: its header is the block's
			// own start line, which is one row above the viewport by now.
			anchor, self = d.ln, true
			break
		}
		if t.buf.IndentWidth(d.ln, tabW) >= 0 {
			anchor, cont = d.ln, d.expStart > 0
			break
		}
	}
	if anchor < 0 {
		return nil
	}

	chain := t.stickyChain(anchor, tabW)
	out := make([]int, 0, len(chain))
	for _, r := range chain {
		// The block header is pinned when it starts above the viewport — or
		// when the top row is the block's own line but not its beginning: a
		// wrapped continuation cuts the signature's head off, and the summary
		// row of a folded block paints only "N lines hidden", never the name.
		if r.start < anchor || ((self || cont) && r.start == anchor) {
			out = append(out, r.start)
		}
	}
	if len(out) == 0 {
		return nil
	}
	limit := maxStickyRows
	if h < 10 {
		limit = 1
	}
	if len(out) > limit {
		// Keep the outermost headers: the class and the method say where the
		// reader is; a third-level `if` says only what the next lines already
		// show.
		out = out[:limit]
	}
	return out
}

// stickyChain returns the blocks containing ln, outermost first. Fold ranges
// are sorted by start line, so the last block that starts at or before ln is
// the only candidate: either it contains ln, or it ended above and the walk
// through its parent links reaches the enclosing block. Blocks are properly
// nested by construction (the fold scan pops shallower blocks before pushing a
// deeper one), which is what makes that walk complete.
func (t *tab) stickyChain(ln, tabW int) []foldRange {
	rs := t.foldRanges(tabW)
	if len(rs) == 0 {
		return nil
	}
	i := sort.Search(len(rs), func(i int) bool { return rs[i].start > ln }) - 1
	var rev []foldRange
	for i >= 0 && i < len(rs) {
		r := rs[i]
		if ln <= r.end+1 {
			// A block owns its closing brace line too; the fold scanner leaves
			// that line visible, so a pane scrolled to it still belongs to the
			// block.
			rev = append(rev, r)
		}
		parent, ok := t.foldParents[r.start]
		if !ok || parent < 0 {
			break
		}
		i = sort.Search(len(rs), func(j int) bool { return rs[j].start >= parent })
		if i >= len(rs) || rs[i].start != parent {
			break
		}
	}
	for l, r := 0, len(rev)-1; l < r; l, r = l+1, r-1 {
		rev[l], rev[r] = rev[r], rev[l]
	}
	return rev
}

// renderStickyRow paints one pinned header: the line number and a pin glyph in
// the gutter, then the line's syntax as a faint row. The width budget is the
// same the ordinary rows get, so content below stays aligned.
func (m Model) renderStickyRow(p *pane, t *tab, ln, gw, foldW, contentW int, syntaxLines []syntax.HighlightedLine) string {
	if contentW <= 0 || ln < 0 || ln >= t.buf.LineCount() {
		return strings.Repeat(" ", gw)
	}
	num := strconv.Itoa(ln + 1)
	pad := gw - 3 - foldW - len(num)
	if pad < 0 {
		pad = 0
	}
	// The pin glyph takes the diagnostics cell; the git and breakpoint cells
	// stay blank, because a marker on a header nobody can click would lie.
	var out strings.Builder
	out.WriteString(stickyGutterStyle.Render(strings.Repeat(" ", pad) + num))
	out.WriteString(stickyPinStyle.Render(m.g.sticky))
	out.WriteString(" ")
	out.WriteString(" ")
	if foldW > 0 {
		out.WriteString(" ")
	}
	pp := *p
	out.WriteString(m.renderLineDiags(&pp, t, ln, contentW, false, syntaxLines, true, nil))
	return out.String()
}

// toggleSticky flips the sticky context rows for this session and says so on
// the status bar. The preference is read from [editor] sticky_scroll at
// startup; the toggle is not written back to the file, like word wrap.
func (m *Model) toggleSticky() {
	m.sticky = !m.sticky
	m.stickyTouched = true
	if m.sticky {
		m.msg = m.t("msg.sticky_on")
	} else {
		m.msg = m.t("msg.sticky_off")
	}
}
