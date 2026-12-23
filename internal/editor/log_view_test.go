package editor

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/logview"
)

func logStep(m Model, msg tea.KeyPressMsg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

// logApply feeds wakes from a log session back through Update until the source
// finishes and the handler stops rearming. A source may signal after the first
// line and finish a moment later; stopping at the first wake would snapshot
// half the file.
func logApply(m Model, cmd tea.Cmd) Model {
	for i := 0; cmd != nil && i < 32; i++ {
		next, nextCmd := m.Update(cmd())
		m = next.(Model)
		cmd = nextCmd
	}
	return m
}

func logType(m Model, s string) Model {
	for _, r := range s {
		m = logStepOrPanic(m, tea.KeyPressMsg{Text: string(r)})
	}
	return m
}

func logStepOrPanic(m Model, msg tea.KeyPressMsg) Model {
	next, _ := logStep(m, msg)
	return next
}

func logEnter(m Model) (Model, tea.Cmd) {
	return logStep(m, tea.KeyPressMsg{Code: tea.KeyEnter})
}

func paletteLogCommand(t *testing.T, m *Model, id string) tea.Cmd {
	t.Helper()
	for _, c := range m.getPaletteCommands() {
		if c.id == id {
			return c.action(m)
		}
	}
	t.Fatalf("palette has no %q command", id)
	return nil
}

func waitLogRows(t *testing.T, s *logview.Session, want int) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		if got := len(s.Snapshot(logview.Filter{}).Rows); got >= want {
			return
		}
		select {
		case <-s.Updates():
		case <-s.Done():
		case <-deadline:
			t.Fatalf("log source produced %d rows, want %d", len(s.Snapshot(logview.Filter{}).Rows), want)
		}
	}
}

func TestLogViewerOpensJSONLAndFilters(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "app.jsonl", strings.Join([]string{
		`{"MESSAGE":"disk full","PRIORITY":"3","SYSLOG_IDENTIFIER":"kernel","__REALTIME_TIMESTAMP":"1700000000000000"}`,
		`{"MESSAGE":"all good","PRIORITY":"6","SYSLOG_IDENTIFIER":"app"}`,
		`not json at all`,
	}, "\n")+"\n")

	m := New(dir)
	m.width, m.height = 100, 12
	_ = paletteLogCommand(t, &m, "log_file")
	if !m.logOpen || m.logInput != logInputPath {
		t.Fatal("the log palette command did not open the path prompt")
	}
	m = logType(m, "app.jsonl")
	m, cmd := logEnter(m)
	m = logApply(m, cmd)
	defer m.closeLog()

	if m.logInput != logInputNone || m.logErr != "" {
		t.Fatalf("log open left input=%v err=%q", m.logInput, m.logErr)
	}
	if got := len(m.logRows); got != 3 {
		t.Fatalf("opened %d rows, want 3: %+v", got, m.logRows)
	}
	if got := m.logRows[0].Message; got != "disk full" {
		t.Fatalf("first message = %q", got)
	}
	if got := m.logSnap.Backend; got != "json" {
		t.Fatalf("backend = %q, want json", got)
	}
	if !strings.Contains(m.logBottom(), "dropped 0") {
		t.Fatalf("bottom row does not report drops: %q", m.logBottom())
	}

	// A substring query asks the ring again without discarding its history.
	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "/"})
	m = logType(m, "disk")
	m, cmd = logEnter(m)
	m = logApply(m, cmd)
	if got := len(m.logRows); got != 1 || m.logRows[0].Message != "disk full" {
		t.Fatalf("query matched %+v", m.logRows)
	}

	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "x"})
	if got := len(m.logRows); got != 3 {
		t.Fatalf("clear left %d rows, want 3", got)
	}

	// journald priority 3 maps to LevelError: emergency → alert → critical → error.
	for range 4 {
		m = logStepOrPanic(m, tea.KeyPressMsg{Text: "l"})
	}
	if got := len(m.logRows); got != 1 || m.logRows[0].Level != logview.LevelError {
		t.Fatalf("level filter matched %+v", m.logRows)
	}
	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "x"})

	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "="})
	m = logType(m, "SYSLOG_IDENTIFIER=kernel")
	m, cmd = logEnter(m)
	m = logApply(m, cmd)
	if got := len(m.logRows); got != 1 || m.logRows[0].Source != "kernel" {
		t.Fatalf("field filter matched %+v", m.logRows)
	}
}

func TestLogViewerOwnsKeysAndCloses(t *testing.T) {
	m := New()
	m.width, m.height = 100, 10
	s := logview.StartReader("many", strings.NewReader(strings.Join([]string{
		`{"MESSAGE":"first","PRIORITY":"6"}`,
		`{"MESSAGE":"second","PRIORITY":"3"}`,
		`{"MESSAGE":"third","PRIORITY":"6"}`,
	}, "\n")+"\n"))
	defer s.Stop()
	waitLogRows(t, s, 3)

	m.logOpen = true
	m.logKind = logSourceFile
	m.logSess = s
	m.setLogRows(s.Snapshot(logview.Filter{}))

	before := m.cur().buf.Text()
	m = logStepOrPanic(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.logSel != 1 {
		t.Fatalf("cursor after down = %d, want 1", m.logSel)
	}
	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "x"})
	if m.logSel != 1 || m.cur().buf.Text() != before {
		t.Fatal("an unbound log key moved the selection or edited the buffer")
	}

	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "o"})
	if m.logInput != logInputPath {
		t.Fatal("o did not open the path prompt inside the viewer")
	}
	m = logStepOrPanic(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.logInput != logInputNone || !m.logOpen {
		t.Fatal("canceling the path prompt closed the viewer")
	}

	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "d"})
	if !m.logDetail || !strings.Contains(m.logBottom(), "raw:") {
		t.Fatalf("d did not show the raw record: %q", m.logBottom())
	}
	if !strings.Contains(m.View().Content, "second") {
		t.Fatal("the viewer did not paint the selected record")
	}

	m = logStepOrPanic(m, tea.KeyPressMsg{Text: "q"})
	if m.logOpen || m.logSess != nil {
		t.Fatal("q did not close the viewer and release its session")
	}
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("closing the viewer left the source running")
	}
}

func TestLogViewerDropsStaleUpdate(t *testing.T) {
	m := New()
	old := logview.StartReader("old", strings.NewReader("{\"MESSAGE\":\"old\"}\n"))
	waitLogRows(t, old, 1)
	m.logOpen = true
	m.logSess = old
	m.logGen = 7
	m.setLogRows(old.Snapshot(logview.Filter{}))

	gen := m.logGen
	m.releaseLogSession()
	fresh := logview.StartReader("fresh", strings.NewReader("{\"MESSAGE\":\"fresh\"}\n"))
	defer fresh.Stop()
	m.logSess = fresh
	waitLogRows(t, fresh, 1)
	m.setLogRows(fresh.Snapshot(logview.Filter{}))

	m.handleLogUpdate(logUpdateMsg{gen: gen})
	if got := len(m.logRows); got != 1 || m.logRows[0].Message != "fresh" {
		t.Fatalf("a stale wake replaced the current rows: %+v", m.logRows)
	}
}

// A log file has a tab like every other open file, and returning to that tab
// reopens the log viewer it was opened with. A .jsonl extension alone would
// send the generic viewer sync to the table grid — the log viewer is a
// different question about the same bytes, so the tab remembers its kind.
func TestLogViewerTabReopensLogNotTable(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "app.jsonl", strings.Join([]string{
		`{"MESSAGE":"disk full","PRIORITY":"3"}`,
		`{"MESSAGE":"all good","PRIORITY":"6"}`,
	}, "\n")+"\n")
	writeTemp(t, dir, "note.txt", "hello\n")

	m := New(dir)
	m.width, m.height = 100, 12
	m.openPath("note.txt")
	textIdx := m.activeTabIndex()
	if m.tabs[textIdx].viewer != viewerNone {
		t.Fatalf("text tab viewer = %v", m.tabs[textIdx].viewer)
	}

	_ = paletteLogCommand(t, &m, "log_file")
	m = logType(m, "app.jsonl")
	m, cmd := logEnter(m)
	m = logApply(m, cmd)
	defer m.closeLog()

	if len(m.tabs) != 3 {
		t.Fatalf("opening a log file left %d tabs, want 3", len(m.tabs))
	}
	logIdx := m.activeTabIndex()
	if m.tabs[logIdx].path != normalizePath(m.baseDir(), "app.jsonl") || m.tabs[logIdx].viewer != viewerLog {
		t.Fatalf("log tab = %+v", m.tabs[logIdx])
	}

	if cmd := m.setActiveTab(textIdx); cmd != nil {
		t.Fatal("leaving the log tab returned a log command")
	}
	if m.logOpen || m.logSess != nil {
		t.Fatal("the log viewer stayed open over another file")
	}

	cmd = m.setActiveTab(logIdx)
	if !m.logOpen || m.tblOpen {
		t.Fatalf("returning to the log tab opened the wrong viewer: logOpen=%v tblOpen=%v", m.logOpen, m.tblOpen)
	}
	if m.logPath != normalizePath(m.baseDir(), "app.jsonl") {
		t.Fatalf("logPath = %q", m.logPath)
	}
	if cmd == nil {
		t.Fatal("reopening the log tab did not arm the log wake")
	}
	m = logApply(m, cmd)
	if got := len(m.logRows); got != 2 {
		t.Fatalf("reopened log viewer shows %d rows, want 2", got)
	}
}
