package editor

import (
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"dmed/internal/buffer"
	"dmed/internal/syntax"
)

// The Markdown preview is a *rendering* of a tab, not a second document: the
// buffer stays exactly where it is, is still the thing Ctrl+S writes, and the
// pane paints rows built from its text. That is what makes a dirty file preview
// what the next save will contain instead of what is on disk, and it is why
// nothing here can lose an edit.
//
// The renderer is a hand-rolled subset of CommonMark, deliberately: ATX
// headings, bullet and ordered lists (with task boxes), fenced code painted by
// the editor's own highlighter, block quotes, tables, horizontal rules, and
// inline code/emphasis/links/images. A full engine is a dependency the binary
// does not need to carry for a README, and a subset that is honest about what
// it misses beats a parser that half-renders footnotes and HTML.
//
// Layout follows the same rule as everything else drawn in a pane: rows are
// produced at a width and handed to the pane, which pads them. No row may be
// wider than the pane, or the joined view line would break the whole screen —
// so every path here either wraps or truncates.

var (
	mdHeadStyle = [6]lipgloss.Style{
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")),
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("75")),
		lipgloss.NewStyle().Bold(true),
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245")),
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("245")),
		lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("240")),
	}
	mdTextStyle      = lipgloss.NewStyle()
	mdCodeStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("252"))
	mdCodeBarStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	mdQuoteStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Italic(true)
	mdQuoteBarStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	mdRuleStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	mdBulletStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("176"))
	mdTaskDoneStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	mdTableBarStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	mdTableHeadStyle = lipgloss.NewStyle().Bold(true)
)

// mdPreviewInline is the inline style set of the preview: the same parser the
// chat transcript uses, in the colours of a document rather than of a message.
var mdPreviewInline = mdStyles{
	code:   lipgloss.NewStyle().Foreground(lipgloss.Color("176")),
	bold:   lipgloss.NewStyle().Bold(true),
	italic: lipgloss.NewStyle().Italic(true),
	link:   lipgloss.NewStyle().Foreground(lipgloss.Color("75")).Underline(true),
	image:  lipgloss.NewStyle().Foreground(lipgloss.Color("245")),
}

// mdView is the preview state of one tab: the rows the buffer last rendered to,
// what they were rendered from (the cache key — the buffer they came from, its
// change counter and the pane width), and how far the preview is scrolled.
//
// The key is the buffer pointer plus its counter rather than the text: asking a
// 200 KB document for its text on every frame allocates 200 KB per frame, and a
// pointer that no longer matches is exactly what an external reload looks like.
type mdView struct {
	rows []string
	buf  *buffer.Buffer
	ver  uint64
	w    int
	off  int
}

// mdMarkdownExtensions are the suffixes a preview can render. A .txt file is
// not offered one: the command says why rather than styling bytes as prose.
var mdMarkdownExtensions = map[string]bool{
	".md":       true,
	".markdown": true,
	".mdown":    true,
	".mkd":      true,
}

// looksLikeMarkdown reports whether a path is a Markdown document.
func looksLikeMarkdown(path string) bool {
	if path == "" {
		return false
	}
	return mdMarkdownExtensions[strings.ToLower(filepath.Ext(path))]
}

// toggleMarkdownPreview renders the active tab as Markdown, or returns it to
// the source. The buffer is untouched in both directions: the preview is a way
// of looking at the file, and Esc is not an edit.
func (m *Model) toggleMarkdownPreview() {
	t := m.cur()
	if t == nil || t.img != nil || !looksLikeMarkdown(t.path) {
		m.msg = m.t("msg.md_preview_no")
		return
	}
	if t.md != nil {
		t.md = nil
		m.msg = m.t("msg.md_preview_off")
		return
	}
	t.md = &mdView{}
	m.msg = m.t("msg.md_preview_on")
}

// mdPreview returns the rendered rows of a tab at the given width, rendering
// them only when the buffer it draws and the width both stayed put. The cache
// lives on the tab because the pane is redrawn for reasons that have nothing to
// do with this file (a click, a keystroke elsewhere), and re-parsing a README on
// each frame is the kind of cost that shows up as a slow cursor.
func (m Model) mdPreview(t *tab, w int) []string {
	if t == nil || t.md == nil || t.buf == nil {
		return nil
	}
	if t.md.rows != nil && t.md.buf == t.buf && t.md.ver == t.buf.Changes() && t.md.w == w {
		return t.md.rows
	}
	rows := m.renderMarkdown(t.buf.Text(), w)
	t.md.rows, t.md.buf, t.md.ver, t.md.w = rows, t.buf, t.buf.Changes(), w
	if maxOff := max(0, len(rows)-1); t.md.off > maxOff {
		t.md.off = maxOff
	}
	return rows
}

// mdRows paints a preview into the pane: the rendered rows, scrolled by the
// preview's own offset.
//
// The offset is the preview's, not the pane's, because the two count different
// things: a buffer line is not a rendered row once a paragraph wraps, a list
// item takes a marker and a fence takes a bar. Sharing offsetY would make the
// wheel and the caret-follow clamp disagree about where the file ends.
func (m Model) mdPreviewRows(t *tab, h, totalW int) []string {
	rows := make([]string, h)
	for i := range rows {
		rows[i] = strings.Repeat(" ", max(totalW, 0))
	}
	if t.md == nil || h < 1 || totalW < 4 {
		return rows
	}
	art := m.mdPreview(t, totalW)
	off := t.md.off
	if maxOff := max(0, len(art)-h); off > maxOff {
		off = maxOff
	}
	if off < 0 {
		off = 0
	}
	for i := 0; i < h; i++ {
		if idx := off + i; idx >= 0 && idx < len(art) {
			rows[i] = padTo(art[idx], totalW)
		}
	}
	return rows
}

// mdScrollMax is how far a preview can be scrolled: its rendered height minus
// the rows the pane can show.
func (m Model) mdScrollMax() int {
	t := m.cur()
	if t == nil || t.md == nil || len(m.panes) == 0 {
		return 0
	}
	h := m.paneContentHeight(m.activePane)
	rows := m.mdPreview(t, m.paneTotalWidth(m.activePane))
	return max(0, len(rows)-h)
}

// scrollMarkdown moves the preview by dir rows and clamps it to its own height.
func (m *Model) scrollMarkdown(dir int) {
	t := m.cur()
	if t == nil || t.md == nil {
		return
	}
	t.md.off += dir
	if maxOff := m.mdScrollMax(); t.md.off > maxOff {
		t.md.off = maxOff
	}
	if t.md.off < 0 {
		t.md.off = 0
	}
}

// handleMarkdownKey answers the keys that mean something while a preview is on
// screen.
//
// The pane claims every key, as a picture tab does, and for the same reason: the
// buffer behind it is the source, not the cursor. A key that reached the editor
// would move a caret nobody can see and let typing disappear into a document the
// reader is not looking at — so the drop happens here, and it says so, because
// unlike a picture there is text on screen that looks editable.
func (m *Model) handleMarkdownKey(s string) tea.Cmd {
	switch m.paneCmd("markdown", s) {
	case paneUnbound:
		// A chord the user switched off is swallowed, not narrated: the message
		// is for a key that means "edit", not for one they removed.
	case "markdown.toggle":
		m.toggleMarkdownPreview()
	case "markdown.prev-tab":
		return m.switchTab(-1)
	case "markdown.next-tab":
		return m.switchTab(1)
	case "markdown.save":
		return m.saveActive()
	case "markdown.up":
		m.scrollMarkdown(-1)
	case "markdown.down":
		m.scrollMarkdown(1)
	case "markdown.page-up":
		m.scrollMarkdown(-max(1, m.paneContentHeight(m.activePane)/2))
	case "markdown.page-down":
		m.scrollMarkdown(max(1, m.paneContentHeight(m.activePane)/2))
	case "markdown.top":
		m.scrollMarkdown(-1 << 30)
	case "markdown.bottom":
		m.scrollMarkdown(1 << 30)
	default:
		m.msg = m.t("msg.md_preview_readonly")
	}
	return nil
}

// mdRender is one pass over a Markdown source: the pane width it lays out for,
// the rows produced so far, and the model it borrows the glyphs and the
// highlighter from.
type mdRender struct {
	m    Model
	w    int
	rows []string
}

// renderMarkdown turns Markdown source into pane rows at width w.
func (m Model) renderMarkdown(text string, w int) []string {
	if w < 1 {
		w = 1
	}
	r := &mdRender{m: m, w: w}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line, trimmed := lines[i], strings.TrimSpace(lines[i])
		if marker, lang, ok := mdFence(trimmed); ok {
			var body []string
			for i++; i < len(lines); i++ {
				if mdClosesFence(strings.TrimSpace(lines[i]), marker) {
					break
				}
				body = append(body, lines[i])
			}
			r.code(body, lang)
			continue
		}
		switch {
		case trimmed == "":
			r.gap()
		case isMDHeading(trimmed):
			r.heading(trimmed)
		case isMDRule(trimmed):
			r.gap()
			r.push(mdRuleStyle.Render(strings.Repeat(m.g.hline, w)))
		case isMDQuote(trimmed):
			r.quote(line)
		case mdStartsTable(lines, i):
			i = r.table(lines, i)
		case mdListLine(trimmed).ok:
			r.item(line)
		default:
			r.paragraph(line)
		}
	}
	// A trailing blank row is layout, not content: it would let the preview
	// scroll one row past what it shows.
	for len(r.rows) > 0 && r.rows[len(r.rows)-1] == "" {
		r.rows = r.rows[:len(r.rows)-1]
	}
	return r.rows
}

// push appends one row, truncated to the pane so no row can break the screen.
func (r *mdRender) push(row string) {
	r.rows = append(r.rows, ansi.Truncate(row, r.w, r.m.g.ellipsis))
}

// gap separates blocks with one blank row, never at the top and never twice.
func (r *mdRender) gap() {
	if n := len(r.rows); n > 0 && r.rows[n-1] != "" {
		r.rows = append(r.rows, "")
	}
}

// wrapped lays styled segments out with a first-row prefix and a prefix for the
// continuation rows (the hanging indent of a list item, the bar of a quote),
// wrapping at the pane width.
func (r *mdRender) wrapped(segs []mdSeg, first, cont string) {
	inner := r.w - lipgloss.Width(first)
	if w := r.w - lipgloss.Width(cont); w < inner {
		inner = w
	}
	if inner < 1 {
		inner = 1
	}
	lines := wrapSegs(segs, inner)
	if len(lines) == 0 {
		r.push(strings.TrimRight(first, " "))
		return
	}
	for i, row := range lines {
		var b strings.Builder
		if i == 0 {
			b.WriteString(first)
		} else {
			b.WriteString(cont)
		}
		for _, s := range row {
			b.WriteString(s.style.Render(s.text))
		}
		r.push(b.String())
	}
}

// paragraph renders one source line of prose. Consecutive lines are not joined
// into one paragraph: a document wrapped by hand reads the way its author
// wrapped it, and joining would reflow every README to the pane's width.
func (r *mdRender) paragraph(line string) {
	r.wrapped(parseInlineMD(line, mdTextStyle, mdPreviewInline), "", "")
}

// heading renders an ATX heading, coloured by its level. The closing sequence
// (## Title ##) is dropped, because it is punctuation, not text.
func (r *mdRender) heading(trimmed string) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	text := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(trimmed[level:]), "#"))
	st := mdHeadStyle[min(max(level, 1), 6)-1]
	r.gap()
	r.wrapped(parseInlineMD(text, st, mdPreviewInline), "", "")
}

// quote renders a block-quote line: one bar per nesting level and the text in
// the quote style, wrapped so the bar keeps its column.
func (r *mdRender) quote(line string) {
	level := 0
	s := strings.TrimLeft(line, " ")
	for strings.HasPrefix(s, ">") {
		level++
		s = s[1:]
		if strings.HasPrefix(s, " ") {
			s = s[1:]
		}
	}
	bar := mdQuoteBarStyle.Render(strings.Repeat(r.m.g.vline, max(level, 1))) + " "
	cont := strings.Repeat(" ", lipgloss.Width(bar))
	r.wrapped(parseInlineMD(s, mdQuoteStyle, mdPreviewInline), bar, cont)
}

// mdFence reads an opening code fence: three or more backticks or tildes,
// optionally followed by an info string. The marker returned is the run as
// written, so a longer fence closes itself and not a shorter one inside it.
func mdFence(trimmed string) (marker, lang string, ok bool) {
	if len(trimmed) < 3 {
		return "", "", false
	}
	c := trimmed[0]
	if c != '`' && c != '~' {
		return "", "", false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < 3 {
		return "", "", false
	}
	info := strings.TrimSpace(trimmed[n:])
	if c == '`' && strings.Contains(info, "`") {
		// A backtick in the info string means this line was not a fence
		// opener: CommonMark says a code span cannot open one.
		return "", "", false
	}
	if f := strings.Fields(info); len(f) > 0 {
		lang = f[0]
	}
	return trimmed[:n], lang, true
}

// mdClosesFence reports whether a line ends the fence opened by marker: the
// same character, at least as many of them, and nothing else on the line.
func mdClosesFence(trimmed, marker string) bool {
	if len(trimmed) < len(marker) || trimmed == "" {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != marker[0] {
			return false
		}
	}
	return true
}

// code renders a fenced block: a dim bar in the gutter and the body painted by
// the editor's highlighter, so a README's snippets are the same colours as the
// file the README describes.
func (r *mdRender) code(body []string, lang string) {
	r.gap()
	bar := mdCodeBarStyle.Render(r.m.g.vline) + " "
	for i := range body {
		body[i] = string(expandTabs([]rune(body[i]), 4))
	}
	var hl []syntax.HighlightedLine
	if r.m.syn != nil && lang != "" {
		hl = r.m.syn.HighlightFence(lang, strings.Join(body, "\n")+"\n")
	}
	for i, line := range body {
		var b strings.Builder
		b.WriteString(bar)
		if i < len(hl) && r.m.syn != nil {
			b.WriteString(r.paintTokens(line, hl[i]))
		} else {
			b.WriteString(mdCodeStyle.Render(line))
		}
		r.push(b.String())
	}
}

// paintTokens renders one line from the token list of a highlight pass, one
// lipgloss call per run of equal style rather than per character.
func (r *mdRender) paintTokens(line string, toks syntax.HighlightedLine) string {
	rs := []rune(line)
	var b strings.Builder
	for i := 0; i < len(rs); {
		j := i + 1
		for j < len(rs) && j < len(toks) && toks[j] == toks[i] {
			j++
		}
		text := string(rs[i:j])
		if i < len(toks) {
			b.WriteString(r.m.syn.StyleFor(toks[i]).Render(text))
		} else {
			b.WriteString(mdCodeStyle.Render(text))
		}
		i = j
	}
	return b.String()
}

// mdTaskKind classifies one list line.
type mdTaskKind int

const (
	mdTaskNone    mdTaskKind = iota // a plain bullet
	mdTaskOpen                      // - [ ] unchecked
	mdTaskDone                      // - [x] checked
	mdTaskOrdered                   // 1. numbered
)

// mdListItem is one parsed list line: its kind, the ordered item's own number
// and the text after the marker.
type mdListItem struct {
	kind   mdTaskKind
	marker string // the ordered item's number as written, otherwise empty
	rest   string
	ok     bool
}

// mdListLine reads a list item. A bullet must be followed by a space (so *** is
// a rule, not a list), and an ordered item must carry a number and a
// terminator — the same shape CommonMark accepts, without the "lazy" forms.
func mdListLine(s string) mdListItem {
	if len(s) >= 2 && (s[0] == '-' || s[0] == '*' || s[0] == '+') && s[1] == ' ' {
		rest := s[2:]
		if len(rest) >= 4 && rest[0] == '[' && rest[2] == ']' && rest[3] == ' ' {
			switch rest[1] {
			case ' ':
				return mdListItem{kind: mdTaskOpen, rest: rest[4:], ok: true}
			case 'x', 'X':
				return mdListItem{kind: mdTaskDone, rest: rest[4:], ok: true}
			}
		}
		return mdListItem{kind: mdTaskNone, rest: rest, ok: true}
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
		return mdListItem{kind: mdTaskOrdered, marker: s[:i+1], rest: s[i+2:], ok: true}
	}
	return mdListItem{}
}

// item renders one list line: a bullet, a task box or the item's own number,
// with the text hanging under itself so a wrapped item keeps its indent.
func (r *mdRender) item(line string) {
	lead := len(line) - len(strings.TrimLeft(line, " "))
	level := min(lead/2, 6)
	it := mdListLine(strings.TrimSpace(line))
	if !it.ok {
		return
	}
	marker, style := r.m.g.bullet, mdBulletStyle
	if level%2 == 1 {
		marker = r.m.g.bulletAlt
	}
	switch it.kind {
	case mdTaskOpen:
		marker, style = r.m.g.bullet, mdBulletStyle
	case mdTaskDone:
		marker, style = r.m.g.check, mdTaskDoneStyle
	case mdTaskOrdered:
		marker = it.marker
	}
	first := strings.Repeat("  ", level) + style.Render(marker) + " "
	cont := strings.Repeat(" ", lipgloss.Width(first))
	segs := parseInlineMD(it.rest, mdTextStyle, mdPreviewInline)
	if it.kind == mdTaskDone {
		for i := range segs {
			segs[i].style = segs[i].style.Foreground(lipgloss.Color("245"))
		}
	}
	r.wrapped(segs, first, cont)
}

// mdStartsTable reports whether line i opens a table: a row with a pipe and a
// separator row under it. Requiring both is what keeps a paragraph that happens
// to contain "a | b" from becoming a one-row table.
func mdStartsTable(lines []string, i int) bool {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") {
		return false
	}
	return mdTableSep(lines[i+1])
}

// mdSplitRow splits a table row into cells. The leading and trailing pipes are
// optional, and a row without a pipe is not a table row at all.
func mdSplitRow(s string) ([]string, bool) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "|") {
		return nil, false
	}
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	cells := strings.Split(s, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells, true
}

// mdTableSep reports whether a row is a header separator (---, :--, --:, :-:).
func mdTableSep(s string) bool {
	cells, ok := mdSplitRow(s)
	if !ok || len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		core := strings.TrimSuffix(strings.TrimPrefix(c, ":"), ":")
		if core == "" {
			return false
		}
		for _, r := range core {
			if r != '-' {
				return false
			}
		}
	}
	return true
}

// table renders a table and returns the index of its last row, so the caller's
// loop continues after it.
func (r *mdRender) table(lines []string, start int) int {
	head, _ := mdSplitRow(lines[start])
	rows := [][]string{head}
	i := start + 2 // the separator row was the header's, not data
	for ; i < len(lines); i++ {
		cells, ok := mdSplitRow(lines[i])
		if !ok {
			break
		}
		rows = append(rows, cells)
	}
	r.drawTable(rows)
	return i - 1
}

// drawTable lays a table out: columns sized to their contents, shrinking the
// widest one when the pane cannot hold them all — a wide prose column must not
// starve the numbers beside it.
func (r *mdRender) drawTable(rows [][]string) {
	if len(rows) == 0 {
		return
	}
	n := 0
	for _, row := range rows {
		n = max(n, len(row))
	}
	if n == 0 {
		return
	}
	widths := make([]int, n)
	for _, row := range rows {
		for c := range row {
			widths[c] = max(widths[c], lipgloss.Width(row[c]))
		}
	}
	// Each cell is " " + text + " " and each gap is one bar: the row costs
	// 3*n - 1 cells beyond the text itself.
	avail := r.w - (3*n - 1)
	for {
		sum := 0
		for _, wd := range widths {
			sum += wd
		}
		if sum <= avail {
			break
		}
		best, bestW := -1, 1
		for c, wd := range widths {
			if wd > bestW {
				best, bestW = c, wd
			}
		}
		if best < 0 {
			break
		}
		widths[best]--
	}
	cell := func(text string, wd int, head bool) string {
		base := mdTextStyle
		if head {
			base = mdTableHeadStyle
		}
		var b strings.Builder
		for _, s := range parseInlineMD(text, base, mdPreviewInline) {
			b.WriteString(s.style.Render(s.text))
		}
		out := ansi.Truncate(b.String(), max(wd, 0), r.m.g.ellipsis)
		return " " + padTo(out, max(wd, 0)) + " "
	}
	bar := mdTableBarStyle.Render(r.m.g.vline)
	row := func(cells []string, head bool) string {
		parts := make([]string, n)
		for c := 0; c < n; c++ {
			text := ""
			if c < len(cells) {
				text = cells[c]
			}
			parts[c] = cell(text, widths[c], head)
		}
		return strings.Join(parts, bar)
	}
	r.gap()
	r.push(row(rows[0], true))
	rule := make([]string, n)
	for c := range rule {
		rule[c] = strings.Repeat(r.m.g.hline, widths[c]+2)
	}
	r.push(mdTableBarStyle.Render(strings.Join(rule, mdTableBarStyle.Render(r.m.g.tableJoin))))
	for _, data := range rows[1:] {
		r.push(row(data, false))
	}
}
