package editor

// The table browser is a full-screen read-only grid for CSV, TSV and JSONL
// dumps. It opens on the file's extension and never loads the file: the
// TUI-free reader keeps a sparse byte index and hands the editor one page at
// a time. That is the difference from opening a dump as a text buffer — a
// two-gigabyte export opens as fast as a small one, and a row is a row rather
// than a line of commas to be counted by eye.

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/agent"
	"dmed/internal/tableview"
)

// tableCellEdit is the active in-place cell editor: the absolute data row and
// column, the original text (so a no-op can be recognised before building a
// Change) and the runes typed so far.
type tableCellEdit struct {
	row, col int
	old      string
	buf      []rune
}

const (
	tablePageSize    = 60
	maxTableColWidth = 40
)

// tryOpenTable opens the paged grid for a table-shaped file. A reader that
// cannot be opened (missing, unreadable, malformed header) is reported by the
// caller, which falls back to the ordinary text view.
func (m *Model) tryOpenTable(path string) error {
	format, ok := tableview.Detect(path)
	if !ok {
		return fmt.Errorf("not a table file: %s", path)
	}
	// Parquet is binary by design; only the text formats get the plausibility
	// check. A .csv full of NULs is not a table, a .parquet full of them is.
	if format != tableview.PARQUET && !isPlausibleText(path) {
		return fmt.Errorf("binary file named as a table: %s", path)
	}
	r, err := tableview.Open(path)
	if err != nil {
		return err
	}
	if m.tblReader != nil {
		_ = m.tblReader.Close()
	}
	m.tblReader = r
	m.tblPath = path
	m.tblOpen = true
	m.tblOff, m.tblOffY, m.tblRow, m.tblCol, m.tblOffX = 0, 0, 0, 0, 0
	m.tblTotal = -1
	m.tblErr = ""
	m.tblEdit = nil
	m.tblCols = r.Columns()
	m.reloadTable()
	return nil
}

// closeTable releases the reader and leaves the grid. The file is read-only,
// so there is nothing to save and no buffer state to preserve.
func (m *Model) closeTable() {
	if m.tblReader != nil {
		_ = m.tblReader.Close()
	}
	m.tblReader = nil
	m.tblOpen = false
	m.tblPath = ""
	m.tblCols = nil
	m.tblRows = nil
	m.tblOff, m.tblOffY, m.tblRow, m.tblCol, m.tblOffX = 0, 0, 0, 0, 0
	m.tblTotal = -1
	m.tblErr = ""
	m.tblEdit = nil
	m.tblFocusLast = false
	m.msg = m.t("msg.table_closed")
}

// reloadTable fetches the page at tblOff and clamps the cursor into it. A
// short page means the file ended, so the total becomes known for free.
func (m *Model) reloadTable() {
	if m.tblReader == nil {
		return
	}
	rows, err := m.tblReader.Page(m.tblOff, tablePageSize)
	if err != nil {
		m.tblErr = err.Error()
		m.tblRows = nil
		return
	}
	m.tblErr = ""
	if len(rows) == 0 && m.tblOff > 0 {
		m.tblOff = 0
		rows, err = m.tblReader.Page(0, tablePageSize)
		if err != nil {
			m.tblErr = err.Error()
			m.tblRows = nil
			return
		}
	}
	m.tblRows = rows
	m.tblOffY = 0
	if len(rows) < tablePageSize {
		m.tblTotal = m.tblOff + len(rows)
	}
	m.clampTableCursor()
	m.clampTableOffX()
}

func (m *Model) clampTableCursor() {
	if m.tblRow < 0 {
		m.tblRow = 0
	}
	if m.tblRow >= len(m.tblRows) {
		m.tblRow = max(0, len(m.tblRows)-1)
	}
	if m.tblCol < 0 {
		m.tblCol = 0
	}
	if m.tblCol >= len(m.tblCols) {
		m.tblCol = max(0, len(m.tblCols)-1)
	}
	// Keep the cursor row on screen: a page can be taller than the viewport.
	visible := max(1, m.viewHeight()-2) // header + shared status row
	if m.tblRow < m.tblOffY {
		m.tblOffY = m.tblRow
	}
	if m.tblRow >= m.tblOffY+visible {
		m.tblOffY = m.tblRow - visible + 1
	}
	if m.tblOffY > max(0, len(m.tblRows)-visible) {
		m.tblOffY = max(0, len(m.tblRows)-visible)
	}
}

// tableMove walks the grid, fetching the next page when the row leaves the one
// in memory. The total is only consulted when it is known; otherwise a short
// page is what says the file ended.
func (m *Model) tableMove(dr, dc int) {
	if dc != 0 && len(m.tblCols) > 0 {
		m.tblCol = min(max(0, m.tblCol+dc), len(m.tblCols)-1)
		m.clampTableOffX()
	}
	if dr == 0 {
		return
	}
	abs := m.tblOff + m.tblRow + dr
	if abs < 0 {
		return
	}
	if m.tblTotal >= 0 && abs >= m.tblTotal {
		return
	}
	if abs < m.tblOff || abs >= m.tblOff+len(m.tblRows) {
		m.tblOff = abs
		m.reloadTable()
		if len(m.tblRows) == 0 {
			// Walking off the end teaches the viewer the total; do not leave
			// the page parked past the last row.
			if m.tblReader != nil {
				if n, err := m.tblReader.Count(); err == nil {
					m.tblTotal = n
					m.tblOff = max(0, n-1)
					m.reloadTable()
				}
			}
			return
		}
		m.tblRow = abs - m.tblOff
	} else {
		m.tblRow = abs - m.tblOff
	}
	m.clampTableCursor()
	m.clampTableOffX()
}

// tableGoto loads the page containing an absolute row, keeping the column.
func (m *Model) tableGoto(abs int) {
	if abs < 0 {
		abs = 0
	}
	if m.tblTotal >= 0 {
		abs = min(abs, max(0, m.tblTotal-1))
	}
	m.tblOff = abs / tablePageSize * tablePageSize
	m.reloadTable()
	m.tblRow = abs - m.tblOff
	m.clampTableCursor()
}

// tableEnd asks the reader to count the file once, then jumps to the last row.
// Counting a huge dump is slow, but it happens only when the human asks for
// the end; opening and ordinary paging never pay for it.
func (m *Model) tableEnd() {
	if m.tblReader == nil {
		return
	}
	if m.tblTotal < 0 {
		n, err := m.tblReader.Count()
		if err != nil {
			m.tblErr = err.Error()
			return
		}
		m.tblTotal = n
	}
	if m.tblTotal == 0 {
		m.tableGoto(0)
		return
	}
	m.tableGoto(m.tblTotal - 1)
	m.msg = m.t("msg.table_counted", m.tblTotal)
}

// tableColWidths derives the grid widths from the header and the loaded page,
// capped so one enormous cell cannot push every other column off screen.
func (m Model) tableColWidths() []int {
	ws := make([]int, len(m.tblCols))
	for i, name := range m.tblCols {
		ws[i] = min(lipgloss.Width(name), maxTableColWidth)
	}
	for _, row := range m.tblRows {
		for i, cell := range row.Cells {
			if i >= len(ws) {
				break
			}
			if row.Irregular && i == 0 {
				cell = row.Raw
			}
			w := min(lipgloss.Width(cell), maxTableColWidth)
			if w > ws[i] {
				ws[i] = w
			}
		}
	}
	return ws
}

func (m Model) clampTableOffX() {
	ws := m.tableColWidths()
	total := 0
	for _, w := range ws {
		total += w + 3
	}
	start, width := 0, 0
	for i, w := range ws {
		if i == m.tblCol {
			width = w
			break
		}
		start += w + 3
	}
	if total == 0 {
		m.tblOffX = 0
		return
	}
	m.tblOffX = min(max(0, m.tblOffX), total-1)
	if width >= m.editorAreaWidth() {
		m.tblOffX = start
		return
	}
	if m.tblOffX > start {
		m.tblOffX = start
	}
	if m.tblOffX+m.editorAreaWidth() < start+width {
		m.tblOffX = max(0, start+width-m.editorAreaWidth())
	}
}

// tableGridRow paints one line: -1 is the header, i >= 0 a data row. A JSONL
// record whose keys do not fit the discovered shape is shown as its raw text
// in the first column instead of being silently split into wrong cells.
func (m Model) tableGridRow(i int) string {
	ws := m.tableColWidths()
	var segs []sqlSeg
	for c, name := range m.tblCols {
		if c > 0 {
			segs = append(segs, sqlSeg{text: " | ", kind: 1})
		}
		text, kind := "", 0
		switch {
		case i < 0:
			text, kind = name, 3
		case i < len(m.tblRows):
			row := m.tblRows[i]
			if row.Irregular {
				if c == 0 {
					text, kind = row.Raw, 1
				}
			} else if c < len(row.Cells) {
				text = row.Cells[c]
			}
			if m.tblEdit != nil && m.tblOff+i == m.tblEdit.row && c == m.tblEdit.col {
				// The typed value is the cell's preview, like the hex editor's
				// two digits: the grid paints what Enter is about to propose.
				text = string(m.tblEdit.buf)
			}
			if i == m.tblRow && c == m.tblCol {
				kind = 2
			}
		}
		segs = append(segs, sqlSeg{text: padCell(truncateCell(text, ws[c]), ws[c]), kind: kind})
	}
	return paintSegs(segs, m.tblOffX, m.editorAreaWidth())
}

func (m Model) tableViewRows(h int) []string {
	rows := make([]string, 0, h)
	rows = append(rows, m.tableGridRow(-1))
	for i := m.tblOffY; i < len(m.tblRows) && len(rows) < h; i++ {
		rows = append(rows, m.tableGridRow(i))
	}
	if m.tblErr != "" {
		rows = append(rows, sqlFaintStyl.Render(" "+m.tblErr))
	}
	for len(rows) < h {
		rows = append(rows, "")
	}
	return rows
}

// tableBottom is the shared status line: file, shape, loaded range and the
// chords that matter. The total is absent until the reader counted the file —
// saying "of 0" for a huge dump nobody counted would be a lie.
func (m Model) tableBottom() string {
	format := ""
	if m.tblReader != nil {
		format = strings.ToUpper(string(m.tblReader.Format()))
	}
	span := m.t("table.rows", m.tblOff+1, m.tblOff+len(m.tblRows))
	if m.tblTotal >= 0 {
		span = m.t("table.rows_total", m.tblOff+1, m.tblOff+len(m.tblRows), m.tblTotal)
	}
	line := fmt.Sprintf("%s · %s · %s · %s", filepath.Base(m.tblPath), format, span, m.t("table.keys"))
	return truncateCell(line, m.editorAreaWidth())
}

func (m *Model) handleTable(s string, msg tea.KeyPressMsg) tea.Cmd {
	if m.tblEdit != nil {
		return m.handleTableEdit(s, msg)
	}
	switch m.paneCmd("table", s) {
	case "table.close":
		m.closeTable()
	case "table.up":
		m.tableMove(-1, 0)
	case "table.down":
		m.tableMove(1, 0)
	case "table.left":
		m.tableMove(0, -1)
	case "table.right":
		m.tableMove(0, 1)
	case "table.page-up":
		m.tableGoto(m.tblOff - tablePageSize)
	case "table.page-down":
		m.tableGoto(m.tblOff + tablePageSize)
	case "table.top":
		m.tableGoto(0)
	case "table.bottom":
		m.tableEnd()
	case "table.edit-cell":
		m.beginTableEdit()
	case "table.insert-row":
		return m.tableInsertRow()
	case "table.delete-row":
		return m.tableDeleteRow()
	case paneUnbound:
		return nil
	}
	return nil
}

// ---- Cell and row editing: the edit is a Change, never a direct write ----

// tableEditLine is the bottom row while a cell is being edited.
func (m Model) tableEditLine() string {
	e := m.tblEdit
	if e == nil || e.col >= len(m.tblCols) {
		return ""
	}
	label := m.t("table.edit_col", m.tblCols[e.col])
	hint := "  " + m.t("table.edit_hint")
	return truncateCell(label+string(e.buf)+"▌"+hint, m.editorAreaWidth())
}

// beginTableEdit starts the in-place editor on the cursor cell. Nothing is
// written here: a commit builds a Change and sends it through the agent diff
// review, so the grid is not a second write path.
func (m *Model) beginTableEdit() {
	if !m.tblOpen || m.tblReader == nil {
		return
	}
	if !tableview.Editable(m.tblReader.Format()) {
		m.msg = m.t("table.edit_readonly")
		return
	}
	if m.tblReader.Size() > tableview.EditCap {
		m.msg = m.t("table.edit_too_big", hexSizeText(tableview.EditCap))
		return
	}
	if m.tblRow < 0 || m.tblRow >= len(m.tblRows) || m.tblCol < 0 || m.tblCol >= len(m.tblCols) {
		return
	}
	if m.tblRows[m.tblRow].Irregular {
		m.msg = m.t("table.edit_irregular")
		return
	}
	abs := m.tblOff + m.tblRow
	old, err := m.tblReader.CellValue(abs, m.tblCol)
	if err != nil {
		m.msg = m.t("table.edit_fail", err.Error())
		return
	}
	m.tblEdit = &tableCellEdit{row: abs, col: m.tblCol, old: old, buf: []rune(old)}
}

// handleTableEdit drives the cell editor: typed text is the new value, Enter
// commits, Esc cancels, Backspace erases. The command keys are pane commands
// like any other pane's, so [keys] can rebind them.
func (m *Model) handleTableEdit(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("table-edit", s) {
	case "table-edit.commit":
		return m.tableEditCommit()
	case "table-edit.cancel":
		m.tblEdit = nil
	case "table-edit.erase":
		if e := m.tblEdit; e != nil && len(e.buf) > 0 {
			e.buf = e.buf[:len(e.buf)-1]
		}
	case paneUnbound:
		return nil
	default:
		if m.tblEdit != nil && msg.Text != "" {
			m.tblEdit.buf = append(m.tblEdit.buf, []rune(msg.Text)...)
		}
	}
	return nil
}

// tableChangeTarget checks the shared preconditions for a reviewed table
// change and names the project-relative path; "" means the reason is already
// on the status bar.
func (m *Model) tableChangeTarget() string {
	if !m.tblOpen || m.tblReader == nil {
		return ""
	}
	if !tableview.Editable(m.tblReader.Format()) {
		m.msg = m.t("table.edit_readonly")
		return ""
	}
	if m.tblReader.Size() > tableview.EditCap {
		m.msg = m.t("table.edit_too_big", hexSizeText(tableview.EditCap))
		return ""
	}
	rel := m.relPath(m.tblPath)
	if filepath.IsAbs(rel) || strings.HasPrefix(filepath.ToSlash(rel), "..") {
		m.msg = m.t("table.edit_outside")
		return ""
	}
	return rel
}

// reviewTableChange enqueues an already-reviewed table Change and opens the
// agent diff review on it. Nothing is written here.
func (m *Model) reviewTableChange(prompt string, ch agent.Change) tea.Cmd {
	var cmd tea.Cmd
	if m.agentQueue == nil {
		cmd = m.ensureAgent()
	}
	task := m.agentQueue.EnqueueReview(prompt, []agent.Change{ch})
	m.startAgentReview(task.ID)
	return cmd
}

// tableEditCommit turns the typed value into a whole-file Change and opens
// the agent review on it. The file is not written here: the change waits for
// the human's y in the review and lands through the same atomic Applier every
// other agent edit uses.
func (m *Model) tableEditCommit() tea.Cmd {
	e := m.tblEdit
	m.tblEdit = nil
	if e == nil || m.tblReader == nil || m.tblPath == "" {
		return nil
	}
	value := string(e.buf)
	if value == e.old {
		m.msg = m.t("table.edit_same")
		return nil
	}
	rel := m.tableChangeTarget()
	if rel == "" {
		return nil
	}
	orig, next, err := m.tblReader.CellChange(e.row, e.col, value)
	if err != nil {
		m.msg = m.t("table.edit_fail", err.Error())
		return nil
	}
	col := ""
	if e.col >= 0 && e.col < len(m.tblCols) {
		col = m.tblCols[e.col]
	}
	prompt := fmt.Sprintf("table edit: %s row %d %s: %q -> %q", rel, e.row+1, col, e.old, value)
	m.tblFocusLast = false
	return m.reviewTableChange(prompt, agent.Change{Path: rel, Orig: orig, New: next})
}

// tableInsertRow proposes an empty row appended to the end of the table. The
// grid jumps to it once the review accepts.
func (m *Model) tableInsertRow() tea.Cmd {
	if !m.tblOpen || m.tblReader == nil {
		return nil
	}
	rel := m.tableChangeTarget()
	if rel == "" {
		return nil
	}
	orig, next, err := m.tblReader.InsertRowChange()
	if err != nil {
		m.msg = m.t("table.edit_fail", err.Error())
		return nil
	}
	m.tblFocusLast = true
	prompt := fmt.Sprintf("table edit: %s append row", rel)
	return m.reviewTableChange(prompt, agent.Change{Path: rel, Orig: orig, New: next})
}

// tableDeleteRow proposes removing the row under the cursor. The diff review
// is the confirmation; the grid keeps the cursor at the same position after
// the accept, which is now the following row.
func (m *Model) tableDeleteRow() tea.Cmd {
	if !m.tblOpen || m.tblReader == nil {
		return nil
	}
	if m.tblRow < 0 || m.tblRow >= len(m.tblRows) {
		return nil
	}
	abs := m.tblOff + m.tblRow
	rel := m.tableChangeTarget()
	if rel == "" {
		return nil
	}
	orig, next, err := m.tblReader.DeleteRowChange(abs)
	if err != nil {
		m.msg = m.t("table.edit_fail", err.Error())
		return nil
	}
	m.tblFocusLast = false
	prompt := fmt.Sprintf("table edit: %s delete row %d", rel, abs+1)
	return m.reviewTableChange(prompt, agent.Change{Path: rel, Orig: orig, New: next})
}

// refreshTableViewer reloads the open table grid when the applied or reverted
// path is the file it shows, keeping the cursor on the same row and column.
func (m *Model) refreshTableViewer(full string) bool {
	if !m.tblOpen || m.tblReader == nil || !sameHexPath(m.tblPath, full) {
		return false
	}
	absRow, col := m.tblOff+m.tblRow, m.tblCol
	if err := m.tryOpenTable(m.tblPath); err != nil {
		return false
	}
	m.tableGoto(absRow)
	m.tblCol = col
	m.clampTableCursor()
	m.clampTableOffX()
	if m.tblFocusLast {
		// An accepted insert lands at the end of the file: jump there so the
		// new row is what the human sees, not the row they were editing.
		m.tblFocusLast = false
		if n, err := m.tblReader.Count(); err == nil && n > 0 {
			m.tblTotal = n
			m.tableGoto(n - 1)
		}
	}
	return true
}
