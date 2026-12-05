package editor

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/run"
)

// The run dock: the human's [run] task, its streamed output, and the keys that
// drive it. The dock is the terminal panel's sibling — visible while unfocused
// and owned by a focus flag — because a test run should keep going while the
// user edits. It is not a modal: Esc hands the keyboard back and the dock stays
// on screen.
const runPanelRows = 12

// runUpdateMsg carries one snapshot. gen stamps the session, so a late update
// from a task the user already replaced cannot repaint the panel.
type runUpdateMsg struct {
	gen  int
	snap run.Snapshot
}

func (m Model) runPanelHeight() int {
	h := runPanelRows
	if m.height > 0 && h > m.height-4 {
		h = m.height - 4
	}
	if h < 3 {
		h = 3
	}
	return h
}

// runExtraRows is what the dock takes from the editor's height: the rows and
// the divider above them, like the terminal panel.
func (m Model) runExtraRows() int {
	if !m.runOpen {
		return 0
	}
	return m.runPanelHeight() + 1
}

// runTaskList is the picker's list: the config tasks in name order, then what
// the project markers suggest. A config task shadows a detected one of the same
// name — the user's command wins over dmed's guess.
func (m *Model) runTaskList() []run.Task {
	names := make([]string, 0, len(m.cfg.Run.Tasks))
	for name := range m.cfg.Run.Tasks {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]run.Task, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		command := strings.TrimSpace(m.cfg.Run.Tasks[name])
		if command == "" {
			continue
		}
		seen[name] = true
		out = append(out, run.Task{Name: name, Command: command, Source: "config"})
	}
	for _, task := range run.Detect(m.baseDir()) {
		if seen[task.Name] {
			continue
		}
		out = append(out, task)
	}
	return out
}

// paletteRunItems offers one "Run: <name>" entry per task. Picking one starts it
// and opens the dock; the palette is the picker, so there is no second list to
// learn.
func (m *Model) paletteRunItems() []commandItem {
	tasks := m.runTaskList()
	out := make([]commandItem, 0, len(tasks)+1)
	// The failed-test rerun is a palette entry of its own because the dock's `f`
	// is a chord a terminal may not carry — and because the reader who comes
	// back to a red run reaches for the same list they started it from.
	if failed := m.runSnap.Tests.FailedTests(); len(failed) > 0 && !m.runSnap.Running {
		if cmd, ok := run.RerunFailed(m.runSnap.Task.Command, failed); ok {
			out = append(out, commandItem{
				id:    "run:rerun-failed",
				title: m.t("run.palette_failed"),
				desc:  cmd,
				action: func(m *Model) tea.Cmd {
					return m.rerunFailedTests()
				},
			})
		}
	}
	for _, task := range tasks {
		task := task
		desc := task.Command
		if task.Source != "" && task.Source != "config" {
			desc += " · " + task.Source
		}
		out = append(out, commandItem{
			id:    "run:" + task.Name,
			title: m.t("run.palette_prefix") + " " + task.Name,
			desc:  desc,
			action: func(m *Model) tea.Cmd {
				return m.startRun(task)
			},
		})
	}
	return out
}

// openRunPalette opens the command palette already filtered to the run tasks.
// Ctrl+Alt+B is the chord; the palette's own matching does the rest.
func (m *Model) openRunPalette() {
	m.openPalette(false)
	m.paletteQ = []rune("run")
}

// runChord is Ctrl+Alt+B: focus a dock that is already on screen, or open the
// task list. A focused dock asks for the list instead, so the same chord is
// "back to the tasks" once the output has the keyboard.
func (m *Model) runChord() {
	if m.runOpen && !m.runFocus {
		m.runFocus = true
		m.msg = m.t("run.focused")
		return
	}
	m.openRunPalette()
}

// startRun launches one task and returns the first wait command. A task that is
// already running is refused rather than replaced: two processes writing into
// one dock is a state nobody can read.
func (m *Model) startRun(task run.Task) tea.Cmd {
	if m.runSnap.Running {
		m.msg = m.t("msg.run_busy")
		return nil
	}
	s, err := run.Start(m.baseDir(), task)
	if err != nil {
		m.msg = m.t("msg.run_failed", err.Error())
		return nil
	}
	m.runGen++
	gen := m.runGen
	m.runSess = s
	m.runSnap = s.Snapshot()
	m.runOpen = true
	m.runFocus = true
	m.runOff = 0
	m.runSel = -1
	m.runLocCache = map[string]locHit{}
	m.msg = m.t("msg.run_started", task.Name)
	return waitForRun(s, gen)
}

// waitForRun blocks off the UI thread until the session has news: coalesced
// output, or the process exiting. The handler re-arms while it is still running.
func waitForRun(s *run.Session, gen int) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-s.Updates():
		case <-s.Done():
		}
		return runUpdateMsg{gen: gen, snap: s.Snapshot()}
	}
}

func (m *Model) handleRunUpdate(msg runUpdateMsg) tea.Cmd {
	if msg.gen != m.runGen {
		return nil
	}
	m.runSnap = msg.snap
	// A reader who put the cursor on a row keeps it while the task streams:
	// following the tail would carry the line Enter opens off the screen.
	if m.runSel >= 0 {
		m.runEnsureVisible()
	}
	if msg.snap.Running {
		return waitForRun(m.runSess, msg.gen)
	}
	name := msg.snap.Task.Name
	switch {
	case msg.snap.Stopped:
		m.msg = m.t("msg.run_stopped", name)
	case msg.snap.Exit == 0:
		m.msg = m.t("msg.run_ok", name)
	default:
		m.msg = m.t("msg.run_exit", name, msg.snap.Exit)
	}
	return nil
}

// rerunFailedTests narrows the last task's command to the tests that failed.
// The refusal is the point: a command that is not a plain `go test`, or one
// the human already filtered, is not silently rewritten into something else —
// the dock says why instead.
func (m *Model) rerunFailedTests() tea.Cmd {
	if m.runSnap.Running {
		m.msg = m.t("msg.run_busy")
		return nil
	}
	failed := m.runSnap.Tests.FailedTests()
	if len(failed) == 0 {
		m.msg = m.t("msg.rerun_none")
		return nil
	}
	cmd, ok := run.RerunFailed(m.runSnap.Task.Command, failed)
	if !ok {
		m.msg = m.t("msg.rerun_refused")
		return nil
	}
	task := m.runSnap.Task
	task.Name = task.Name + " (failed)"
	task.Command = cmd
	return m.startRun(task)
}

// stopRun kills the running task. The exit itself arrives as an update; this
// only records the intent and tells the user what is happening.
func (m *Model) stopRun() {
	if !m.runSnap.Running {
		m.msg = m.t("msg.run_none")
		return
	}
	m.runSess.Stop()
	m.msg = m.t("msg.run_stopping")
}

// closeRun takes the dock off screen. A running task is not hidden: the panel
// is the only place its exit code and failure are reported, so it must be
// stopped first.
func (m *Model) closeRun() {
	if m.runSnap.Running {
		m.msg = m.t("msg.run_close_busy")
		return
	}
	m.runOpen = false
	m.runFocus = false
}

// stopRunOnExit is shutdown's half: a task must not outlive the editor that
// started it.
func (m *Model) stopRunOnExit() {
	if m.runSnap.Running && m.runSess != nil {
		m.runSess.Stop()
	}
}

// handleRun drives the dock while it owns the keyboard.
func (m *Model) handleRun(s string, _ tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("run", s) {
	case "run.blur":
		m.runFocus = false
		m.msg = m.t("run.unfocused")
	case "run.close":
		m.closeRun()
	case "run.stop":
		m.stopRun()
	case "run.repeat":
		if m.runSess != nil {
			return m.startRun(m.runSnap.Task)
		}
	case "run.rerun-failed":
		return m.rerunFailedTests()
	case "run.enter":
		m.openRunLocation()
	case "run.up":
		m.runMove(-1)
	case "run.down":
		m.runMove(1)
	case "run.page-up":
		m.runMove(-m.runBodyRows())
	case "run.page-down":
		m.runMove(m.runBodyRows())
	case "run.top":
		m.runSelect(0)
	case "run.bottom":
		m.runSelect(len(m.runSnap.Lines) - 1)
	}
	return nil
}

func (m Model) runBodyRows() int {
	return m.runPanelHeight() - 1
}

// runRowAt maps a screen row onto the ring: the panel's first row is the
// header, so the body starts one row below it.
func (m Model) runRowAt(y int) (int, bool) {
	idx := y - m.runStartRow() - 2
	if idx < 0 || idx >= m.runBodyRows() {
		return 0, false
	}
	n := len(m.runSnap.Lines)
	line := n - m.runOff - m.runBodyRows() + idx
	if line < 0 || line >= n {
		return 0, false
	}
	return line, true
}

// runOff counts lines scrolled back from the tail: 0 follows the output, the
// maximum is the first line the ring still holds.
func (m Model) runMaxOff() int {
	max := len(m.runSnap.Lines) - m.runBodyRows()
	if max < 0 {
		max = 0
	}
	return max
}

func (m *Model) runScroll(delta int) {
	m.runOff += delta
	if m.runOff < 0 {
		m.runOff = 0
	}
	if max := m.runMaxOff(); m.runOff > max {
		m.runOff = max
	}
}

// runSelect puts the cursor on one line of the ring and scrolls the view far
// enough to show it. The cursor is separate from the scroll offset: the wheel
// moves the window without moving the line Enter would open, the way the other
// panels behave.
func (m *Model) runSelect(idx int) {
	n := len(m.runSnap.Lines)
	if n == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx > n-1 {
		idx = n - 1
	}
	m.runSel = idx
	m.runEnsureVisible()
}

// runMove walks the cursor. The first press without a cursor lands on the last
// line — where a failure is printed — rather than at the top of a log the user
// would have to walk down.
func (m *Model) runMove(delta int) {
	n := len(m.runSnap.Lines)
	if n == 0 {
		return
	}
	if m.runSel < 0 {
		m.runSelect(n - 1)
		return
	}
	m.runSelect(m.runSel + delta)
}

// runEnsureVisible scrolls the smallest amount that brings the cursor into the
// window. The visible lines are [n-off-body, n-off).
func (m *Model) runEnsureVisible() {
	n, body := len(m.runSnap.Lines), m.runBodyRows()
	if m.runSel < 0 || n == 0 {
		return
	}
	if m.runSel >= n-m.runOff {
		m.runOff = n - 1 - m.runSel
	}
	if m.runSel < n-m.runOff-body {
		m.runOff = n - body - m.runSel
	}
	if m.runOff < 0 {
		m.runOff = 0
	}
	if max := m.runMaxOff(); m.runOff > max {
		m.runOff = max
	}
}

// runPanel renders the dock: a header row with the task and its state, then the
// tail of the output. The rows are plain text — build output is not source and
// colouring it would mean a second lexer.
func (m Model) runPanel() []string {
	h := m.runPanelHeight()
	rows := make([]string, 0, h)
	rows = append(rows, m.runHeader())
	body := h - 1
	lines := m.runSnap.Lines
	end := len(lines) - m.runOff
	if end > len(lines) {
		end = len(lines)
	}
	if end < 0 {
		end = 0
	}
	start := end - body
	if start < 0 {
		start = 0
	}
	for i := 0; i < body; i++ {
		idx := start + i
		text := ""
		if idx >= 0 && idx < end {
			text = lines[idx]
		}
		rows = append(rows, m.runBodyLine(text, idx, idx < end))
	}
	return rows
}

// runBodyLine paints one output row. A row carrying a `path:line` the project
// really has is underlined, because that is the row Enter opens; the cursor row
// is reversed so the target of Enter is never a guess. Both styles are applied
// to the stripped text: an escape sequence from the log would fight the
// underline otherwise.
func (m Model) runBodyLine(raw string, idx int, exists bool) string {
	text := runOutputLine(raw, m.width)
	if !exists {
		return text
	}
	if idx == m.runSel && m.runSel >= 0 {
		return cursorStyle.Render(padTo(text, m.width))
	}
	if _, _, ok := m.locationFromText(raw); ok {
		return runLinkStyle.Render(text)
	}
	return text
}

func (m Model) runHeader() string {
	snap := m.runSnap
	name := snap.Task.Name
	if name == "" {
		name = "—"
	}
	var state string
	switch {
	case snap.Running:
		state = m.t("run.running") + " " + runDuration(time.Since(snap.Started))
	case snap.Stopped:
		state = m.t("run.stopped")
	default:
		state = fmt.Sprintf(m.t("run.exit"), snap.Exit) + " · " + runDuration(snap.Took)
	}
	left := statusHiStyle.Render(" "+m.t("run.title")+" ") + " " + name + " · " + state
	if snap.Dropped > 0 {
		left += " · +" + fmt.Sprint(snap.Dropped)
	}
	// The counts go before the hint: a test run is read for its score first and
	// its raw lines second.
	if t := snap.Tests; t.Total() > 0 {
		left += " · " + m.runTestSummary(t)
	}
	hint := hintStyle.Render(" " + m.t("run.hint") + " ")
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(hint)
	if gap < 0 {
		gap = 0
	}
	return left + strings.Repeat(" ", gap) + hint
}

var runLinkStyle = lipgloss.NewStyle().Underline(true)

// runTestSummary is the header's answer for a test run: passed/failed counts
// and, when the rerun is offerable, the chord that narrows the command.
func (m Model) runTestSummary(t run.TestRun) string {
	parts := []string{fmt.Sprintf(m.t("run.tests_ok"), t.Passed)}
	if t.Failed > 0 {
		parts = append(parts, fmt.Sprintf(m.t("run.tests_fail"), t.Failed))
	}
	if t.Skipped > 0 {
		parts = append(parts, fmt.Sprintf(m.t("run.tests_skip"), t.Skipped))
	}
	out := strings.Join(parts, " · ")
	if _, ok := run.RerunFailed(m.runSnap.Task.Command, t.FailedTests()); ok {
		out += " · " + m.t("run.rerun_hint")
	}
	return out
}

// ansiEscape strips the colour sequences a command prints for a terminal; the
// dock is a text panel, not an emulator, and an escape left in would paint the
// next row wrong.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

func runOutputLine(text string, width int) string {
	if text == "" {
		return ""
	}
	text = ansiEscape.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r", "")
	text = strings.ReplaceAll(text, "\t", "    ")
	return clipRunLine(text, width)
}

// clipRunLine cuts a line to the pane width, ending in an ellipsis. Runes, not
// bytes: a build log is full of non-ASCII paths on a Russian or CJK machine.
func clipRunLine(s string, width int) string {
	if width <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= width {
		return s
	}
	if width == 1 {
		return string(r[:1])
	}
	return string(r[:width-1]) + "…"
}

func runDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}
