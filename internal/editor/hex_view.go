package editor

// The hex viewer is a window into a blob that the text editor refuses to load.
// It uses ReadAt a screenful at a time, so opening a binary file never means
// reading the whole file into a buffer. A byte edit does not write here: `e`
// builds a binary Change and sends it through the agent diff review and the
// atomic Applier — this view is not a second write path.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/agent"
	"dmed/internal/hexview"
)

// tryOpenHex opens a binary file in the byte grid. A failure leaves the
// previous viewer intact so the caller can decide what to say.
func (m *Model) tryOpenHex(path string) error {
	r, err := hexview.Open(path)
	if err != nil {
		return err
	}
	// Reopening the same blob — after an accepted byte edit or an external
	// reload — keeps the cursor on the same absolute row and column instead
	// of jumping back to the top of the file.
	keep := m.hexOpen && m.hexReader != nil && sameHexPath(m.hexPath, path)
	oldOff, oldRow, oldCol, oldPer := m.hexOff, m.hexRow, m.hexCol, m.hexPerRow
	if m.hexReader != nil {
		_ = m.hexReader.Close()
	}
	m.hexReader = r
	m.hexPath = path
	m.hexOpen = true
	m.hexOff, m.hexRow, m.hexCol = 0, 0, 0
	m.hexErr = ""
	m.hexEditMode, m.hexEditDigits = false, ""
	m.hexPerRow = m.hexBytesPerRow()
	m.reloadHex()
	if keep && oldPer == m.hexPerRow && r.Size() > 0 {
		per := int64(max(1, m.hexPerRow))
		lastRow := (r.Size() - 1) / per
		absRow := oldOff/per + int64(oldRow)
		if absRow > lastRow {
			absRow = lastRow
		}
		page := oldOff / per
		if page > lastRow {
			visible := int64(max(1, m.viewHeight()-2))
			page = max(int64(0), lastRow-visible+1)
		}
		m.hexOff = page * per
		m.reloadHex()
		m.hexRow = int(absRow - page)
		m.hexCol = oldCol
		m.clampHexCursor()
	}
	return nil
}

func (m *Model) closeHex() {
	if m.hexReader != nil {
		_ = m.hexReader.Close()
	}
	m.hexReader = nil
	m.hexOpen = false
	m.hexPath = ""
	m.hexRows = nil
	m.hexOff, m.hexRow, m.hexCol, m.hexPerRow = 0, 0, 0, 0
	m.hexErr = ""
	m.hexEditMode, m.hexEditDigits = false, ""
	m.msg = m.t("msg.hex_closed")
}

// hexBytesPerRow fits the offset column, the hex bytes and the ASCII gutter
// into the screen. A narrow terminal simply shows fewer bytes per row; a wide
// one is capped at sixteen so the eye can still pair hex and ASCII.
func (m Model) hexBytesPerRow() int {
	const overhead = 11 // "%08x  " + one space + " |" + "|"
	w := (m.editorAreaWidth() - overhead) / 4
	if w < 4 {
		w = 4
	}
	return min(16, w)
}

func (m Model) hexTotalRows() int {
	if m.hexReader == nil || m.hexPerRow <= 0 {
		return 0
	}
	n := int(m.hexReader.Size())
	return (n + m.hexPerRow - 1) / m.hexPerRow
}

func (m *Model) reloadHex() {
	if m.hexReader == nil {
		return
	}
	if per := m.hexBytesPerRow(); per > 0 && per != m.hexPerRow {
		row := int64(0)
		if m.hexPerRow > 0 {
			row = m.hexOff / int64(m.hexPerRow)
		}
		m.hexPerRow = per
		m.hexOff = row * int64(per)
	}
	rows := max(1, m.viewHeight()-2) // header + shared status row
	data, err := m.hexReader.Page(m.hexOff, m.hexPerRow, rows)
	if err != nil {
		m.hexErr = err.Error()
		m.hexRows = nil
		return
	}
	m.hexErr = ""
	m.hexRows = data
	m.hexRow = 0
	m.clampHexCursor()
}

func (m *Model) clampHexCursor() {
	if m.hexCol < 0 {
		m.hexCol = 0
	}
	if m.hexCol >= m.hexPerRow {
		m.hexCol = m.hexPerRow - 1
	}
	if m.hexRow < 0 {
		m.hexRow = 0
	}
	if m.hexRow >= len(m.hexRows) {
		m.hexRow = max(0, len(m.hexRows)-1)
	}
	if m.hexRow >= 0 && m.hexRow < len(m.hexRows) && m.hexCol >= len(m.hexRows[m.hexRow]) {
		m.hexCol = max(0, len(m.hexRows[m.hexRow])-1)
	}
}

// hexGotoRow places the window at an absolute row, so the row is the first
// visible one — the same paging rule the table grid uses.
func (m *Model) hexGotoRow(row int) {
	total := m.hexTotalRows()
	if row < 0 {
		row = 0
	}
	if total > 0 && row >= total {
		row = total - 1
	}
	m.hexOff = int64(row) * int64(max(1, m.hexPerRow))
	m.reloadHex()
}

// hexMove walks bytes. Walking off the right edge of a row wraps to the next
// one (fetching a page when needed); walking off the left wraps back.
// hexEnd puts the last byte at the bottom of the window rather than at its
// top: the end of a file is a viewport, not a single row.
func (m *Model) hexEnd() {
	visible := max(1, m.viewHeight()-2)
	row := max(0, m.hexTotalRows()-visible)
	m.hexGotoRow(row)
	if len(m.hexRows) > 0 {
		m.hexRow = min(visible-1, len(m.hexRows)-1)
	}
	m.clampHexCursor()
}

func (m *Model) hexMove(dr, dc int) {
	per := max(1, m.hexPerRow)
	if dc != 0 {
		m.hexCol += dc
		for m.hexCol < 0 {
			if m.hexRow > 0 {
				m.hexRow--
				m.hexCol += per
			} else {
				m.hexCol = 0
			}
		}
		for m.hexCol >= per {
			if m.hexRow+1 < len(m.hexRows) {
				m.hexRow++
				m.hexCol -= per
			} else if m.hexNextRow() {
				// hexNextRow reloads with row 0: the first byte of the new
				// page is exactly the byte after the old page's last row.
				m.hexCol -= per
			} else {
				m.hexCol = per - 1
			}
		}
	}
	if dr != 0 {
		pageRow := int(m.hexOff / int64(per))
		abs := pageRow + m.hexRow + dr
		if abs >= 0 && abs < m.hexTotalRows() {
			if abs >= pageRow && abs < pageRow+len(m.hexRows) {
				m.hexRow = abs - pageRow
			} else {
				// A step past the window loads a new one with the target at
				// its top; a single step never scrolls the cursor away.
				m.hexOff = int64(abs) * int64(per)
				m.reloadHex()
				m.hexRow = 0
			}
		}
	}
	m.clampHexCursor()
}

func (m *Model) hexNextRow() bool {
	next := int(m.hexOff/int64(max(1, m.hexPerRow))) + len(m.hexRows)
	if next >= m.hexTotalRows() {
		return false
	}
	m.hexOff = int64(next) * int64(m.hexPerRow)
	m.reloadHex()
	return len(m.hexRows) > 0
}

func (m Model) hexASCII(b byte) string {
	if b >= 0x20 && b <= 0x7e {
		return string(rune(b))
	}
	return "."
}

// hexRows renders the header and the loaded window. The selected byte is
// highlighted in both halves, so the eye can find it without counting.
func (m Model) hexGridRow(i int) string {
	per := max(1, m.hexPerRow)
	var b strings.Builder
	if i < 0 {
		b.WriteString(" OFFSET   ")
		for c := 0; c < per; c++ {
			b.WriteString(fmt.Sprintf("%02x ", c))
		}
		b.WriteString(" |" + strings.Repeat(" ", per) + "|")
		return truncateCell(b.String(), m.editorAreaWidth())
	}
	if i >= len(m.hexRows) {
		return ""
	}
	row := m.hexRows[i]
	preview, havePreview := m.hexEditPreview()
	var segs []sqlSeg
	segs = append(segs, sqlSeg{text: fmt.Sprintf("%08x  ", m.hexOff+int64(i)*int64(per))})
	for c := 0; c < per; c++ {
		text := "   "
		if c < len(row) {
			b := row[c]
			if havePreview && i == m.hexRow && c == m.hexCol {
				// The two typed digits preview in place of the old byte; Esc
				// restores the real one without touching anything.
				b = preview
			}
			text = fmt.Sprintf("%02x ", b)
		}
		kind := 0
		if i == m.hexRow && c == m.hexCol {
			kind = 2
		}
		segs = append(segs, sqlSeg{text: text, kind: kind})
	}
	segs = append(segs, sqlSeg{text: " |", kind: 1})
	for c := 0; c < per; c++ {
		text := " "
		if c < len(row) {
			b := row[c]
			if havePreview && i == m.hexRow && c == m.hexCol {
				b = preview
			}
			text = m.hexASCII(b)
		}
		kind := 0
		if i == m.hexRow && c == m.hexCol {
			kind = 2
		}
		segs = append(segs, sqlSeg{text: text, kind: kind})
	}
	segs = append(segs, sqlSeg{text: "|", kind: 1})
	// paintSegs clips by visible width, not by the rune count of the styled
	// string: counting escapes would chop the ASCII gutter off a full row.
	return paintSegs(segs, 0, m.editorAreaWidth())
}

func (m Model) hexViewRows(h int) []string {
	rows := make([]string, 0, h)
	rows = append(rows, sqlHeadStyl.Render(m.hexGridRow(-1)))
	for i := 0; i < len(m.hexRows) && len(rows) < h; i++ {
		rows = append(rows, m.hexGridRow(i))
	}
	if m.hexErr != "" {
		rows = append(rows, sqlFaintStyl.Render(" "+m.hexErr))
	}
	for len(rows) < h {
		rows = append(rows, "")
	}
	return rows
}

// hexBottom names the position the cursor is on: an offset is what a hex
// editor is expected to answer, not a line and column in a text file.
func (m Model) hexBottom() string {
	per := max(1, m.hexPerRow)
	at := m.hexOff + int64(m.hexRow*per+m.hexCol)
	if r := m.hexReader; r != nil && at > r.Size() {
		at = r.Size()
	}
	where := fmt.Sprintf(m.t("hex.offset"), at)
	size := ""
	if m.hexReader != nil {
		size = hexSizeText(m.hexReader.Size())
	}
	line := fmt.Sprintf("%s · %s · %s · %s", filepath.Base(m.hexPath), size, where, m.t("hex.keys"))
	return truncateCell(line, m.editorAreaWidth())
}

func hexSizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (m *Model) handleHex(s string, msg tea.KeyPressMsg) tea.Cmd {
	if m.hexEditMode {
		return m.handleHexEdit(s, msg)
	}
	switch m.paneCmd("hex", s) {
	case "hex.close":
		m.closeHex()
	case "hex.up":
		m.hexMove(-1, 0)
	case "hex.down":
		m.hexMove(1, 0)
	case "hex.left":
		m.hexMove(0, -1)
	case "hex.right":
		m.hexMove(0, 1)
	case "hex.page-up":
		rows := max(1, m.viewHeight()-2)
		m.hexGotoRow(int(m.hexOff/int64(max(1, m.hexPerRow))) - rows)
	case "hex.page-down":
		rows := max(1, m.viewHeight()-2)
		m.hexGotoRow(int(m.hexOff/int64(max(1, m.hexPerRow))) + rows)
	case "hex.top":
		m.hexGotoRow(0)
	case "hex.bottom":
		m.hexEnd()
	case "hex.edit":
		m.beginHexEdit()
	case paneUnbound:
		return nil
	}
	return nil
}

// ---- Byte editing: the edit is a Change, never a direct write ----

// hexEditMaxBytes caps a byte edit: a Change carries the whole file as Orig
// and New (that is what the Applier validates and rewrites), while the hex
// viewer itself reads a blob one page at a time. Past the cap the grid stays
// a viewer rather than turning one keystroke into a whole-file load.
const hexEditMaxBytes = 64 << 20

// beginHexEdit starts the two-digit editor on the cursor byte. Nothing is
// written here: a commit builds a Change and sends it through the agent diff
// review, so the hex grid is not a second write path.
func (m *Model) beginHexEdit() {
	if !m.hexOpen || m.hexReader == nil {
		return
	}
	if m.hexReader.Size() > hexEditMaxBytes {
		m.msg = m.t("hex.edit_too_big", hexSizeText(hexEditMaxBytes))
		return
	}
	if m.hexRow < 0 || m.hexRow >= len(m.hexRows) || m.hexCol < 0 || m.hexCol >= len(m.hexRows[m.hexRow]) {
		return
	}
	m.hexEditMode = true
	m.hexEditDigits = ""
}

func (m *Model) cancelHexEdit() {
	m.hexEditMode = false
	m.hexEditDigits = ""
}

// hexEditPreview is the byte the two typed digits name while the editor is
// open, so the grid paints what is about to become a Change.
func (m Model) hexEditPreview() (byte, bool) {
	if !m.hexEditMode || len(m.hexEditDigits) != 2 {
		return 0, false
	}
	v, err := strconv.ParseUint(m.hexEditDigits, 16, 8)
	if err != nil {
		return 0, false
	}
	return byte(v), true
}

// hexEditBottom is the prompt row while the two-digit editor is open.
func (m Model) hexEditBottom() string {
	per := max(1, m.hexPerRow)
	at := m.hexOff + int64(m.hexRow*per+m.hexCol)
	if m.hexRow < 0 || m.hexRow >= len(m.hexRows) || m.hexCol < 0 || m.hexCol >= len(m.hexRows[m.hexRow]) {
		return m.hexBottom()
	}
	old := m.hexRows[m.hexRow][m.hexCol]
	typed := m.hexEditDigits
	if typed == "" {
		typed = "__"
	}
	line := fmt.Sprintf(m.t("hex.edit_line"), at, old, typed)
	return truncateCell(line, m.editorAreaWidth())
}

// hexDigit accepts one hex digit in either case. Anything else — a chord
// name, an arrow, a printable that is not 0-9a-f — is refused rather than
// guessed at.
func hexDigit(s string) (string, bool) {
	if len(s) != 1 {
		return "", false
	}
	switch c := s[0]; {
	case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		return s, true
	case c >= 'A' && c <= 'F':
		return strings.ToLower(s), true
	}
	return "", false
}

// handleHexEdit drives the byte editor: two hex digits fill the byte, Enter
// commits, Esc/x cancels, Backspace erases. Digits arrive as typed text
// (msg.Text), so the editor works in any keyboard layout; the command keys
// are pane commands like any other pane's.
func (m *Model) handleHexEdit(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("hex-edit", s) {
	case "hex-edit.commit":
		return m.hexEditCommit()
	case "hex-edit.cancel":
		m.cancelHexEdit()
	case "hex-edit.erase":
		if n := len(m.hexEditDigits); n > 0 {
			m.hexEditDigits = m.hexEditDigits[:n-1]
		}
	case paneUnbound:
		return nil
	default:
		text := msg.Text
		if text == "" {
			text = s
		}
		if d, ok := hexDigit(text); ok && len(m.hexEditDigits) < 2 {
			m.hexEditDigits += d
		}
	}
	return nil
}

// hexEditCommit turns the two typed digits into a binary Change and opens the
// agent review on it. The file is not written here: the change waits for the
// human's y in the review and lands through the same atomic Applier every
// other agent edit uses.
func (m *Model) hexEditCommit() tea.Cmd {
	if len(m.hexEditDigits) != 2 {
		m.msg = m.t("hex.edit_need_two")
		return nil
	}
	v, err := strconv.ParseUint(m.hexEditDigits, 16, 8)
	if err != nil {
		m.msg = m.t("hex.edit_need_two")
		return nil
	}
	value := byte(v)
	per := max(1, m.hexPerRow)
	offset := m.hexOff + int64(m.hexRow*per+m.hexCol)
	rel := m.relPath(m.hexPath)
	if filepath.IsAbs(rel) || strings.HasPrefix(filepath.ToSlash(rel), "..") {
		m.msg = m.t("hex.edit_outside")
		return nil
	}
	ch, err := hexByteChange(m.hexPath, offset, value)
	if err != nil {
		m.msg = m.t("hex.edit_fail", err.Error())
		return nil
	}
	old := ch.Orig[int(offset)]
	if old == value {
		m.cancelHexEdit()
		m.msg = m.t("hex.edit_same", old)
		return nil
	}
	ch.Path = rel
	m.cancelHexEdit()
	var cmd tea.Cmd
	if m.agentQueue == nil {
		cmd = m.ensureAgent()
	}
	prompt := fmt.Sprintf("hex edit: %s @ %#x %02x -> %02x", rel, offset, old, value)
	task := m.agentQueue.EnqueueReview(prompt, []agent.Change{ch})
	m.startAgentReview(task.ID)
	return cmd
}

// hexByteChange reads the file and returns the binary Change replacing one
// byte. The caller sets Path to the project-relative form the review and the
// Applier use; Orig is the exact disk content.
func hexByteChange(path string, offset int64, value byte) (agent.Change, error) {
	if offset < 0 {
		return agent.Change{}, fmt.Errorf("offset %d out of range", offset)
	}
	info, err := os.Stat(path)
	if err != nil {
		return agent.Change{}, err
	}
	if info.Size() > hexEditMaxBytes {
		return agent.Change{}, fmt.Errorf("file is %s (cap %s)", hexSizeText(info.Size()), hexSizeText(hexEditMaxBytes))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return agent.Change{}, err
	}
	if offset >= int64(len(data)) {
		return agent.Change{}, fmt.Errorf("offset %#x is past the end of the file (%d bytes)", offset, len(data))
	}
	next := append([]byte(nil), data...)
	next[int(offset)] = value
	return agent.Change{Path: path, Orig: string(data), New: string(next), Binary: true}, nil
}

// sameHexPath compares two blob paths for the same file: case-insensitively
// on Windows, where the filesystem is.
func sameHexPath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
