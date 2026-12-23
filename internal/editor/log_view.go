package editor

// The structured-log viewer is a stream, not a second table: a JSONL file or
// journalctl -o json is read through internal/logview, filtered by parsed
// field values, and painted from a bounded ring. It is read-only; the only
// thing a key can change here is the question asked of the stream.

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/logview"
)

type logSourceKind uint8

const (
	logSourceNone logSourceKind = iota
	logSourceFile
	logSourceJournal
)

type logInputKind uint8

const (
	logInputNone logInputKind = iota
	logInputPath
	logInputQuery
	logInputField
)

// logUpdateMsg is a wake, not a snapshot: the filter can change while a wait
// is in flight, and the handler must read the ring with the filter on screen
// now rather than the one that was current when the wait began.
type logUpdateMsg struct{ gen int }

func waitForLog(s *logview.Session, gen int) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-s.Updates():
		case <-s.Done():
		}
		return logUpdateMsg{gen: gen}
	}
}

// startLogPathPrompt opens the path row over the viewer. The prompt is a pane
// of the viewer, not the ordinary file prompt: an ordinary Enter there would
// open a JSONL file as a table, which answers a different question.
func (m *Model) startLogPathPrompt() {
	m.logOpen = true
	m.logInput = logInputPath
	if m.logKind == logSourceFile {
		m.logBuf = []rune(m.logPath)
	} else {
		m.logBuf = nil
	}
}

func (m *Model) startLogInput(kind logInputKind) {
	m.logOpen = true
	m.logInput = kind
	switch kind {
	case logInputQuery:
		m.logBuf = []rune(m.logFilter.Query)
	case logInputField:
		m.logBuf = []rune(m.logFilter.Fields)
	default:
		m.logBuf = nil
	}
}

// openLogFile starts a JSONL/log-file session. Follow starts off: opening an
// existing file is a question about what is already there, and `f` asks for
// the tail once the human has seen it.
func (m *Model) openLogFile(raw string) tea.Cmd {
	path := strings.TrimSpace(raw)
	if path == "" {
		m.msg = m.t("msg.log_path_empty")
		return nil
	}
	m.logKind = logSourceFile
	m.logPath = normalizePath(m.baseDir(), path)
	m.logFollow = false
	m.viewerTab(m.logPath, viewerLog)
	m.msg = m.t("msg.log_opened", filepath.Base(m.logPath))
	return m.startLogSession()
}

// openLogJournal asks journalctl for structured output. A journal that emits
// -o short lines is parsed as short records and says so in the footer.
func (m *Model) openLogJournal(follow bool) tea.Cmd {
	m.logKind = logSourceJournal
	m.logPath = "journalctl"
	m.logFollow = follow
	m.msg = m.t("msg.log_opened", "journalctl")
	return m.startLogSession()
}

// startLogSession replaces any previous source and arms the new generation.
// Stopping the old session before starting the new one keeps a dead journal
// process from streaming into the rows of its successor.
func (m *Model) startLogSession() tea.Cmd {
	m.releaseLogSession()
	m.logOpen = true
	m.logInput = logInputNone
	m.logBuf = nil
	m.logErr = ""
	m.logRows = nil
	m.logSnap = logview.Snapshot{}
	m.logSel = 0
	m.logOff = 0
	m.logTail = true

	var (
		s   *logview.Session
		err error
	)
	switch m.logKind {
	case logSourceFile:
		s, err = logview.StartFile(m.logPath, m.logFollow)
	case logSourceJournal:
		s, err = logview.StartJournal(m.logFollow)
	default:
		err = fmt.Errorf("no log source")
	}
	if err != nil {
		m.logSess = nil
		m.logErr = err.Error()
		m.msg = m.t("msg.log_failed", err.Error())
		return nil
	}
	m.logSess = s
	gen := m.logGen
	m.setLogRows(s.Snapshot(m.logFilter))
	return waitForLog(s, gen)
}

func (m *Model) releaseLogSession() {
	if m.logSess != nil {
		m.logSess.Stop()
		m.logSess = nil
	}
	m.logGen++
}

func (m *Model) handleLogUpdate(msg logUpdateMsg) tea.Cmd {
	if msg.gen != m.logGen || m.logSess == nil {
		return nil
	}
	snap := m.logSess.Snapshot(m.logFilter)
	m.setLogRows(snap)
	if snap.Err != nil {
		m.logErr = snap.Err.Error()
	}
	if snap.Running {
		return waitForLog(m.logSess, msg.gen)
	}
	switch {
	case snap.Stopped:
		m.msg = m.t("msg.log_stopped")
	case m.logErr == "":
		m.msg = m.t("msg.log_done")
	}
	return nil
}

func (m *Model) setLogRows(snap logview.Snapshot) {
	m.logSnap = snap
	m.logRows = snap.Rows
	visible := max(1, m.viewHeight()-1)
	if m.logTail && len(m.logRows) > 0 {
		m.logSel = len(m.logRows) - 1
		m.logOff = max(0, len(m.logRows)-visible)
	}
	m.clampLogCursor()
}

// applyLogFilter reasks the ring without waiting for new input. Changing a
// filter does not discard history; Snapshot keeps the ring and rebuilds only
// the visible answer.
func (m *Model) applyLogFilter() {
	if m.logSess == nil {
		m.setLogRows(logview.Snapshot{})
		return
	}
	m.setLogRows(m.logSess.Snapshot(m.logFilter))
}

func (m *Model) clampLogCursor() {
	if m.logSel < 0 {
		m.logSel = 0
	}
	if m.logSel >= len(m.logRows) {
		m.logSel = max(0, len(m.logRows)-1)
	}
	if m.logOff < 0 {
		m.logOff = 0
	}
	visible := max(1, m.viewHeight()-1)
	if m.logSel < m.logOff {
		m.logOff = m.logSel
	}
	if m.logSel >= m.logOff+visible {
		m.logOff = m.logSel - visible + 1
	}
	if m.logOff > max(0, len(m.logRows)-visible) {
		m.logOff = max(0, len(m.logRows)-visible)
	}
}

func (m *Model) logMove(dr int) {
	if len(m.logRows) == 0 {
		return
	}
	m.logSel = min(max(0, m.logSel+dr), len(m.logRows)-1)
	m.logTail = m.logSel == len(m.logRows)-1
	m.clampLogCursor()
}

func (m *Model) logPage(dir int) {
	m.logMove(dir * max(1, m.viewHeight()-1))
}

func (m *Model) logTop() {
	m.logSel, m.logOff, m.logTail = 0, 0, false
	m.clampLogCursor()
}

func (m *Model) logGoBottom() {
	m.logTail = true
	m.logSel = max(0, len(m.logRows)-1)
	m.clampLogCursor()
}

func (m *Model) toggleLogFollow() {
	if m.logKind == logSourceNone {
		m.msg = m.t("msg.log_path_empty")
		return
	}
	m.logFollow = !m.logFollow
	// startLogSession reports a failure in the footer itself; there is no
	// second error to carry here.
	_ = m.startLogSession()
	if m.logSess == nil {
		return
	}
	if m.logFollow {
		m.msg = m.t("msg.log_follow_on")
	} else {
		m.msg = m.t("msg.log_follow_off")
	}
}

func (m *Model) cycleLogLevel() {
	levels := []logview.Level{
		logview.LevelAny, logview.LevelEmergency, logview.LevelAlert,
		logview.LevelCritical, logview.LevelError, logview.LevelWarning,
		logview.LevelNotice, logview.LevelInfo, logview.LevelDebug,
	}
	idx := 0
	for i, l := range levels {
		if l == m.logFilter.Level {
			idx = i
			break
		}
	}
	m.logFilter.Level = levels[(idx+1)%len(levels)]
	m.applyLogFilter()
	m.msg = m.t("msg.log_level", m.logFilter.Level.String())
}

func (m *Model) clearLogFilters() {
	m.logFilter = logview.Filter{}
	m.applyLogFilter()
	m.msg = m.t("msg.log_filters_cleared")
}

func (m *Model) closeLog() {
	m.releaseLogSession()
	m.logOpen = false
	m.logInput = logInputNone
	m.logBuf = nil
	m.logRows = nil
	m.logSnap = logview.Snapshot{}
	m.logKind = logSourceNone
	m.logPath = ""
	m.logErr = ""
	m.msg = m.t("msg.log_closed")
}

func (m *Model) stopLogOnExit() {
	if m.logSess != nil {
		m.logSess.Stop()
	}
}

func (m *Model) handleLog(s string, _ tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("log", s) {
	case "log.close":
		m.closeLog()
	case "log.open":
		m.startLogPathPrompt()
	case "log.up":
		m.logMove(-1)
	case "log.down":
		m.logMove(1)
	case "log.page-up":
		m.logPage(-1)
	case "log.page-down":
		m.logPage(1)
	case "log.top":
		m.logTop()
	case "log.bottom":
		m.logGoBottom()
	case "log.follow":
		m.toggleLogFollow()
	case "log.reload":
		return m.startLogSession()
	case "log.query":
		m.startLogInput(logInputQuery)
	case "log.field":
		m.startLogInput(logInputField)
	case "log.level":
		m.cycleLogLevel()
	case "log.clear":
		m.clearLogFilters()
	case "log.detail":
		m.logDetail = !m.logDetail
	case paneUnbound:
		return nil
	}
	return nil
}

func (m *Model) handleLogInput(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("log-input", s) {
	case "log-input.run":
		raw := strings.TrimSpace(string(m.logBuf))
		kind := m.logInput
		m.logInput = logInputNone
		m.logBuf = nil
		switch kind {
		case logInputPath:
			return m.openLogFile(raw)
		case logInputQuery:
			m.logFilter.Query = raw
			m.applyLogFilter()
		case logInputField:
			m.logFilter.Fields = raw
			m.applyLogFilter()
		}
	case "log-input.cancel":
		m.logInput = logInputNone
		m.logBuf = nil
		if m.logSess == nil {
			m.logOpen = false
		}
	case "log-input.erase":
		if n := len(m.logBuf); n > 0 {
			m.logBuf = m.logBuf[:n-1]
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			m.logBuf = append(m.logBuf, []rune(msg.Text)...)
		}
	}
	return nil
}

func logColWidths(width int) (timeW, levelW, sourceW, msgW int) {
	timeW, levelW, sourceW = 19, 8, 18
	if width < 52 {
		timeW, sourceW = 15, 10
	}
	if width < 36 {
		timeW, levelW, sourceW = 12, 6, 8
	}
	msgW = max(10, width-timeW-levelW-sourceW-3)
	return
}

func logCellText(s string) string {
	s = strings.ToValidUTF8(s, "?")
	s = strings.ReplaceAll(s, "\r", "\\r")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return strings.ReplaceAll(s, "\t", " ")
}

func logTimeText(r logview.Record) string {
	if r.Time == "" {
		return ""
	}
	if n, err := strconv.ParseInt(r.Time, 10, 64); err == nil {
		return time.UnixMicro(n).Local().Format("2006-01-02 15:04:05")
	}
	return r.Time
}

func logSegKind(base int, selected bool) int {
	if selected {
		return 2
	}
	return base
}

func (m Model) logRow(i int) string {
	tw, lw, sw, mw := logColWidths(m.editorAreaWidth())
	var segs []sqlSeg
	add := func(text string, w, kind int) {
		text = truncateCell(logCellText(text), w)
		segs = append(segs, sqlSeg{text: padCell(text, w), kind: kind})
	}
	if i < 0 {
		add(m.t("log.col_time"), tw, 3)
		add(" ", 1, 1)
		add(m.t("log.col_level"), lw, 3)
		add(" ", 1, 1)
		add(m.t("log.col_source"), sw, 3)
		add(" ", 1, 1)
		add(m.t("log.col_message"), mw, 3)
		return paintSegs(segs, 0, m.editorAreaWidth())
	}
	if i >= len(m.logRows) {
		return ""
	}
	r := m.logRows[i]
	selected := i == m.logSel
	levelKind := 1
	if r.Level != logview.LevelAny && r.Level <= logview.LevelError {
		levelKind = 3
	}
	message := r.Message
	if message == "" {
		message = r.Raw
	}
	add(logTimeText(r), tw, logSegKind(1, selected))
	add(" ", 1, logSegKind(1, selected))
	add(r.Level.String(), lw, logSegKind(levelKind, selected))
	add(" ", 1, logSegKind(1, selected))
	add(r.Source, sw, logSegKind(1, selected))
	add(" ", 1, logSegKind(1, selected))
	add(message, mw, logSegKind(0, selected))
	return paintSegs(segs, 0, m.editorAreaWidth())
}

func (m Model) logViewRows(h int) []string {
	rows := make([]string, 0, h+2)
	rows = append(rows, m.logRow(-1))
	for i := m.logOff; i < len(m.logRows) && len(rows) < h; i++ {
		rows = append(rows, m.logRow(i))
	}
	// The note takes a spare row. A full screen has no room to add one without
	// hiding the last record — the footer already carries the error.
	if len(rows) < h {
		if m.logErr != "" {
			rows = append(rows, sqlFaintStyl.Render(" "+logCellText(m.logErr)))
		} else if len(m.logRows) == 0 {
			rows = append(rows, sqlFaintStyl.Render(" "+m.t("log.empty")))
		}
	}
	for len(rows) < h {
		rows = append(rows, "")
	}
	return rows[:h]
}

func (m Model) logFilterSummary() string {
	parts := make([]string, 0, 3)
	if m.logFilter.Level != logview.LevelAny {
		parts = append(parts, m.t("log.filter_level", m.logFilter.Level.String()))
	}
	if v := strings.TrimSpace(m.logFilter.Fields); v != "" {
		parts = append(parts, m.t("log.filter_field", v))
	}
	if v := strings.TrimSpace(m.logFilter.Query); v != "" {
		parts = append(parts, m.t("log.filter_query", v))
	}
	return strings.Join(parts, " ")
}

func (m Model) logBottom() string {
	if m.logDetail && m.logSel >= 0 && m.logSel < len(m.logRows) {
		line := m.t("log.raw") + " " + logCellText(m.logRows[m.logSel].Raw)
		return truncateCell(line, m.editorAreaWidth())
	}
	source := m.logPath
	if m.logKind == logSourceFile && source != "" {
		// The footer is one row: a full absolute path pushes the counts and
		// the drop report off the screen. The name is what distinguishes the
		// source here; the path is in the prompt when it is opened again.
		source = filepath.Base(source)
	}
	if m.logKind == logSourceJournal {
		source = "journalctl"
	}
	if source == "" {
		source = m.t("log.no_source")
	}
	if backend := m.logSnap.Backend; backend != "" {
		source += " [" + backend + "]"
	}
	state := m.t("log.live")
	if !m.logSnap.Running {
		if m.logSnap.Stopped {
			state = m.t("log.stopped")
		} else {
			state = m.t("log.done")
		}
	}
	parts := []string{
		source,
		state,
		m.t("log.counts", len(m.logRows), m.logSnap.Total, m.logSnap.Dropped),
	}
	if summary := m.logFilterSummary(); summary != "" {
		parts = append(parts, summary)
	}
	parts = append(parts, m.t("log.keys"))
	return truncateCell(strings.Join(parts, " · "), m.editorAreaWidth())
}

func (m Model) logInputLine() string {
	label := m.t("log.prompt_path")
	switch m.logInput {
	case logInputQuery:
		label = m.t("log.prompt_query")
	case logInputField:
		label = m.t("log.prompt_field")
	}
	line := statusHiStyle.Render(label) +
		statusStyle.Render(string(m.logBuf)) + cursorStyle.Render(" ")
	if fill := m.editorAreaWidth() - lipgloss.Width(line); fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}
