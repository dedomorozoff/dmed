package editor

import (
	"os"
	"path/filepath"
	"strings"

	"dmed/internal/run"
	"github.com/hinshun/vt10x"
)

// Clickable locations: the `path:line[:col]` a compiler prints. The parser is
// run.ParseLocations (pure, conservative); this file is the half that touches
// the disk — it decides whether the path a row names actually exists in this
// project, and moves the caret there when the human asks for it.

// locHit is a parsed and resolved row, cached by the row's text: a build log
// repeats the same line shapes hundreds of times and the panel repaints at
// every keystroke, so both the parse and the stat are done once per distinct
// line.
type locHit struct {
	loc  run.Location
	path string
	ok   bool
}

func (m Model) locationFromText(text string) (run.Location, string, bool) {
	if strings.TrimSpace(text) == "" {
		return run.Location{}, "", false
	}
	if m.runLocCache != nil {
		if h, seen := m.runLocCache[text]; seen {
			return h.loc, h.path, h.ok
		}
	}
	hit := locHit{}
	if locs := run.ParseLocations(text); len(locs) > 0 {
		if path, ok := m.resolveTaskPath(locs[0].Path); ok {
			hit = locHit{loc: locs[0], path: path, ok: true}
		}
	}
	// The map is shared with the caller's model although the receiver is a
	// value: the panel renders from a copy and must not build a map per frame.
	// A hand-built model without a cache skips the memo instead.
	if m.runLocCache != nil {
		m.runLocCache[text] = hit
	}
	return hit.loc, hit.path, hit.ok
}

// resolveTaskPath answers whether a path printed by a task is a real file of
// this project. A build run from a subdirectory prints paths relative to that
// directory, and a tool may print either form, so both the raw path and the
// project-rooted one are tried; the header's absolute paths pass through
// untouched.
func (m *Model) resolveTaskPath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", false
	}
	cands := []string{p}
	if !filepath.IsAbs(p) {
		cands = []string{filepath.Join(m.baseDir(), filepath.FromSlash(p))}
	} else {
		cands = append(cands, filepath.Join(m.baseDir(), filepath.Base(filepath.FromSlash(p))))
	}
	for _, c := range cands {
		if st, err := os.Stat(c); err == nil && st.Mode().IsRegular() {
			return normalizePath(m.baseDir(), c), true
		}
	}
	return "", false
}

// openLocation puts the caret on loc.Line:loc.Col of path, recording the jump
// first so Ctrl+Alt+← brings the reader back to what they were reading.
func (m *Model) openLocation(path string, line, col int) {
	m.pushJump()
	m.focusOrOpen(path)
	t := m.cur()
	if t == nil {
		return
	}
	// A jump names a source position, and a preview shows no source: the tab
	// returns to its text so the line the reader asked for is the line they
	// land on, instead of a caret moving behind a document they cannot see it in.
	if t.md != nil {
		t.md = nil
	}
	m.placeCaret(t, line, col)
	m.clampScroll()
	m.msg = m.t("msg.run_location", m.relPath(path), t.buf.CurLine()+1)
}

// placeCaret puts the caret on a 1-based line and column, clamped to the
// buffer: a log row may name a line the file no longer has, and the jump then
// lands on the last line instead of failing. A line or column of 0 means "the
// first" — the callers that carry no position (a go-to-line without a column,
// a definition reply) all pass 0. It moves the caret and nothing else: no jump
// is recorded and no message is written, because a startup argument is not a
// navigation the user can walk back from.
func (m *Model) placeCaret(t *tab, line, col int) {
	if t == nil || t.img != nil {
		return
	}
	if line > 0 {
		line--
	} else {
		line = 0
	}
	if line >= t.buf.LineCount() {
		line = t.buf.LineCount() - 1
	}
	col--
	if col < 0 {
		col = 0
	}
	if col > t.buf.LineLen(line) {
		col = t.buf.LineLen(line)
	}
	t.buf.SetCursor(line, col)
	t.buf.Deselect()
}

// relPath shortens a path to the project-relative form for the status line;
// a file outside the project keeps its own name.
func (m Model) relPath(p string) string {
	base := m.baseDir()
	if rel, err := filepath.Rel(base, p); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return p
}

// openRunLocation opens the location of the dock row the cursor is on. A row
// without one says so instead of moving the caret somewhere unrelated.
func (m *Model) openRunLocation() {
	lines := m.runSnap.Lines
	if len(lines) == 0 {
		m.msg = m.t("msg.run_no_location")
		return
	}
	idx := m.runSel
	if idx < 0 || idx >= len(lines) {
		idx = len(lines) - 1
	}
	loc, path, ok := m.locationFromText(lines[idx])
	if !ok {
		m.msg = m.t("msg.run_no_location")
		return
	}
	m.openLocation(path, loc.Line, loc.Col)
}

// openTerminalLocationAt opens the location printed on one row of the terminal
// panel (row is panel-local). Called from Ctrl+Click and from the palette.
func (m *Model) openTerminalLocationAt(row int) {
	if row < 0 || row >= len(m.termRows) {
		m.msg = m.t("msg.run_no_location")
		return
	}
	loc, path, ok := m.locationFromText(m.termRows[row].text)
	if !ok {
		m.msg = m.t("msg.run_no_location")
		return
	}
	m.openLocation(path, loc.Line, loc.Col)
}

// openTerminalLocationAtCursor is the keyboard route to the same jump: the row
// the shell's cursor is on. It exists because a full-screen application keeps
// the mouse for itself, and because a terminal without a mouse still has a
// keyboard.
func (m *Model) openTerminalLocationAtCursor() {
	if !m.termOpen {
		m.msg = m.t("term.not_open")
		return
	}
	row := m.termCursorY
	if !m.termCursorOK {
		// The cursor may be hidden by the application; the last row with text
		// is the best reading of "where the output ended".
		row = len(m.termRows) - 1
	}
	m.openTerminalLocationAt(row)
}

// termAppOwnsMouse reports whether the program in the panel asked for mouse
// events (a full-screen TUI does). Such a click belongs to it, not to us.
func (m Model) termAppOwnsMouse() bool {
	if m.termVT == nil {
		return false
	}
	m.termVT.Lock()
	defer m.termVT.Unlock()
	return m.termVT.Mode()&vt10x.ModeMouseMask != 0
}
