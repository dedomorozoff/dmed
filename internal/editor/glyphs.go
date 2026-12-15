package editor

import (
	"os"
	"runtime"

	"dmed/internal/terminal"
)

// glyphSet holds every non-ASCII token the TUI renders, in one table. The
// unicode set is the default look; asciiGlyphs trades box drawing, arrows and
// symbols for plain ASCII so legacy consoles and dumb terminals still render a
// readable UI. Single-cell glyphs keep hit-testing and padding identical in
// either mode; the chat button labels are the exception — they are measured
// with lipgloss.Width, so the ASCII set can spell words out instead of leaving
// the user guessing what "+", "c" or "d" meant.
type glyphSet struct {
	vline      string // │         continuous vertical rule (splits, diff view)
	hline      string // ─         horizontal rule (pane separator, git header)
	boxTL      string // ╭         chat bubble: top left corner
	boxTR      string // ╮         chat bubble: top right corner
	boxBL      string // ╰         chat bubble: bottom left corner
	boxBR      string // ╯         chat bubble: bottom right corner
	chatBar    string // ▌         chat: the assistant's speaker bar
	tee        string // ├         tree branch to a deeper level
	corner     string // └         tree branch to the last child
	expand     string // ▸         collapsed folder / variable
	collapse   string // ▾         expanded folder
	sticky     string // ↥         pinned context header
	stop       string // ▶         execution point / reviewing task
	breakpt    string // ●         verified breakpoint / current branch
	breakptO   string // ○         rejected breakpoint
	bookmark   string // ◆         bookmark marker
	diagInfo   string // •         info-severity gutter marker
	check      string // ✓         done / connected
	cross      string // ×         cancelled / failed
	ellipsis   string // …         truncation indicator
	dotSep     string // ·         separator dot (blame, status headers)
	progFull   string // █         progress bar filled cell
	progEmpty  string // ·         progress bar empty cell
	iconTree   string // ▤         status-bar tree toggle
	iconGit    string // ⎇         status-bar git toggle
	iconChat   string // ✦         status-bar chat toggle
	iconDebug  string // ◉         status-bar debug toggle
	iconTerm   string // ❯         status-bar terminal toggle
	iconSplitV string // ◫ / V    tab-bar vertical-split toggle
	iconSplitH string // ▤ / H    tab-bar horizontal-split toggle
	mask       string // • / *     obscured secret (API key fields)
	bullet     string // • / -     Markdown list bullet
	bulletAlt  string // ◦ / -     nested Markdown list bullet
	tableJoin  string // ┼ / +     table header rule joint
	btnNew     string // ✚ / NEW   chat: new-thread button
	btnCopy    string // ⎘ / COPY  chat: copy-reply button
	btnClear   string // ⌫ / CLEAR chat: clear-history button
	btnClose   string // × / X     chat: close-panel button
}

var unicodeGlyphs = glyphSet{
	vline:      "│",
	hline:      "─",
	boxTL:      "╭",
	boxTR:      "╮",
	boxBL:      "╰",
	boxBR:      "╯",
	chatBar:    "▌",
	tee:        "├",
	corner:     "└",
	expand:     "▸",
	collapse:   "▾",
	sticky:     "↥",
	stop:       "▶",
	breakpt:    "●",
	breakptO:   "○",
	bookmark:   "◆",
	diagInfo:   "•",
	check:      "✓",
	cross:      "×",
	ellipsis:   "…",
	dotSep:     "·",
	progFull:   "█",
	progEmpty:  "·",
	iconTree:   "▤",
	iconGit:    "⎇",
	iconChat:   "✦",
	iconDebug:  "◉",
	iconTerm:   "❯",
	iconSplitV: "◫",
	iconSplitH: "▤",
	mask:       "•",
	bullet:     "•",
	bulletAlt:  "◦",
	tableJoin:  "┼",
	btnNew:     "✚",
	btnCopy:    "⎘",
	btnClear:   "⌫",
	btnClose:   "×",
}

var asciiGlyphs = glyphSet{
	vline:      "|",
	hline:      "-",
	boxTL:      "+",
	boxTR:      "+",
	boxBL:      "+",
	boxBR:      "+",
	chatBar:    "|",
	tee:        "|",
	corner:     "\\",
	expand:     ">",
	collapse:   "v",
	sticky:     "^",
	stop:       ">",
	breakpt:    "*",
	breakptO:   "o",
	bookmark:   "*",
	diagInfo:   ".",
	check:      "v",
	cross:      "x",
	ellipsis:   "~",
	dotSep:     ".",
	progFull:   "#",
	progEmpty:  ".",
	iconTree:   "T",
	iconGit:    "G",
	iconChat:   "C",
	iconDebug:  "D",
	iconTerm:   ">",
	iconSplitV: "V",
	iconSplitH: "H",
	mask:       "*",
	bullet:     "-",
	bulletAlt:  "-",
	tableJoin:  "+",
	btnNew:     "NEW",
	btnCopy:    "COPY",
	btnClear:   "CLEAR",
	btnClose:   "X",
}

// ApplyTerminalCompat switches the render glyph set to ASCII when the running
// terminal cannot be trusted with non-ASCII output (legacy Windows consoles,
// dumb or unknown unix terminals), honoring an explicit [ui] ascii override.
// Modern terminals keep the full Unicode look untouched.
func (m *Model) ApplyTerminalCompat() {
	comp := terminal.DetectCompat(m.cfg.UI.Ascii, terminal.EnvMap(os.Environ()), runtime.GOOS)
	if comp.Ascii {
		m.g = asciiGlyphs
	}
}

// icon returns the status-bar glyph for a panel toggle action.
func (g glyphSet) icon(a statusAction) string {
	switch a {
	case actTree:
		return g.iconTree
	case actGit:
		return g.iconGit
	case actChat:
		return g.iconChat
	case actDebug:
		return g.iconDebug
	case actTerm:
		return g.iconTerm
	}
	return "?"
}

// splitIcon returns the tab-bar glyph for a split action.
func (g glyphSet) splitIcon(a statusAction) string {
	switch a {
	case actSplitV:
		return g.iconSplitV
	case actSplitH:
		return g.iconSplitH
	}
	return "?"
}
