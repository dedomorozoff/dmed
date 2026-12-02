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
	out := make([]commandItem, 0, len(tasks))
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
	case "run.up":
		m.runScroll(1)
	case "run.down":
		m.runScroll(-1)
	case "run.page-up":
		m.runScroll(m.runBodyRows())
	case "run.page-down":
		m.runScroll(-m.runBodyRows())
	case "run.top":
		m.runOff = m.runMaxOff()
	case "run.bottom":
		m.runOff = 0
	}
	return nil
}

func (m Model) runBodyRows() int {
	return m.runPanelHeight() - 1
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
		rows = append(rows, runOutputLine(text, m.width))
	}
	return rows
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
	hint := hintStyle.Render(" " + m.t("run.hint") + " ")
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(hint)
	if gap < 0 {
		gap = 0
	}
	return left + strings.Repeat(" ", gap) + hint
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
