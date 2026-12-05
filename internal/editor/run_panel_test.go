package editor

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/run"
)

// waitRunMsg runs one wait command and returns the snapshot it produced.
func waitRunMsg(cmd tea.Cmd) (runUpdateMsg, bool) {
	msg, ok := cmd().(runUpdateMsg)
	return msg, ok
}

func TestRunTaskListConfigShadowsDetected(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "go.mod", "module example.com/x\n")
	writeTemp(t, dir, "Makefile", "all:\n\ttrue\n")

	m := New()
	m.root = dir
	m.cfg.Run.Tasks = map[string]string{
		"test": "go test -count=1 ./...", // shadows the detected "test"
		"lint": "echo lint",
	}

	tasks := m.runTaskList()
	if len(tasks) != 3 {
		t.Fatalf("tasks = %v", tasks)
	}
	// Config tasks come first, in name order.
	if tasks[0].Name != "lint" || tasks[0].Source != "config" {
		t.Fatalf("first task = %+v", tasks[0])
	}
	if tasks[1].Name != "test" || tasks[1].Source != "config" {
		t.Fatalf("second task = %+v", tasks[1])
	}
	if tasks[1].Command != "go test -count=1 ./..." {
		t.Fatalf("config command not used: %q", tasks[1].Command)
	}
	// The detected "test" is shadowed by the config entry; the Makefile stays.
	if tasks[2].Name != "build" || tasks[2].Source == "config" {
		t.Fatalf("third task = %+v", tasks[2])
	}
}

func TestRunTaskListSkipsEmptyCommand(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.cfg.Run.Tasks = map[string]string{"blank": "   "}
	if got := m.runTaskList(); len(got) != 0 {
		t.Fatalf("empty command offered: %v", got)
	}
}

func TestRunStartStreamsAndReportsExit(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.cfg.Run.Tasks = map[string]string{"ok": "echo ready"}

	cmd := m.startRun(m.runTaskList()[0])
	if cmd == nil {
		t.Fatal("startRun returned no wait command")
	}
	if !m.runOpen || !m.runFocus {
		t.Fatal("dock must open focused")
	}

	snap := m.drainRun(t, cmd)
	if snap.Running {
		t.Fatal("task still running")
	}
	if snap.Exit != 0 {
		t.Fatalf("exit = %d (%s)", snap.Exit, snap.Err)
	}
	if len(snap.Lines) == 0 || !strings.Contains(strings.Join(snap.Lines, "\n"), "ready") {
		t.Fatalf("output = %q", snap.Lines)
	}
	if m.msg == "" {
		t.Fatal("no status message for a finished task")
	}
}

// drainRun feeds the wait command until the task reports it is no longer
// running, the way the Update loop would.
func (m *Model) drainRun(t *testing.T, cmd tea.Cmd) run.Snapshot {
	t.Helper()
	for i := 0; i < 200; i++ {
		msg, ok := waitRunMsg(cmd)
		if !ok {
			t.Fatal("wait command returned no message")
		}
		m.handleRunUpdate(msg)
		if !m.runSnap.Running {
			return m.runSnap
		}
		cmd = waitForRun(m.runSess, m.runGen)
	}
	t.Fatal("task did not finish")
	return run.Snapshot{}
}

func TestRunCloseRefusedWhileRunning(t *testing.T) {
	m := New()
	m.runOpen, m.runFocus = true, true
	m.runSnap = run.Snapshot{Running: true, Task: run.Task{Name: "slow"}}
	m.closeRun()
	if !m.runOpen {
		t.Fatal("dock closed under a running task")
	}
	m.runSnap.Running = false
	m.closeRun()
	if m.runOpen || m.runFocus {
		t.Fatal("dock stayed after the task ended")
	}
}

func TestRunStopRefusedWithNothingRunning(t *testing.T) {
	m := New()
	m.stopRun() // must not panic on a nil session
	if m.msg == "" {
		t.Fatal("stopping nothing must say so")
	}
}

func TestRunScrollClamps(t *testing.T) {
	m := New()
	lines := make([]string, 100)
	for i := range lines {
		lines[i] = "line"
	}
	m.runSnap = run.Snapshot{Lines: lines}
	m.runScroll(-5)
	if m.runOff != 0 {
		t.Fatalf("scrolled past the tail: %d", m.runOff)
	}
	m.runScroll(10_000)
	if max := m.runMaxOff(); m.runOff != max {
		t.Fatalf("off = %d, want clamp to %d", m.runOff, max)
	}
	if m.runOff == 0 {
		t.Fatal("100 lines in a 11-row body must scroll")
	}
}

func TestRunPanelLines(t *testing.T) {
	m := New()
	m.runOpen = true
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "build", Command: "make"},
		Lines: []string{
			"\x1b[31merror:\x1b[0m broken",
			"done",
		},
		Exit: 2,
		Took: time.Second,
	}
	rows := m.runPanel()
	if len(rows) != m.runPanelHeight() {
		t.Fatalf("rows = %d, want %d", len(rows), m.runPanelHeight())
	}
	if !strings.Contains(rows[0], "build") {
		t.Fatalf("header = %q", rows[0])
	}
	if !strings.Contains(rows[0], "2") {
		t.Fatalf("header does not report the exit code: %q", rows[0])
	}
	body := strings.Join(rows[1:], "\n")
	if !strings.Contains(body, "error: broken") {
		t.Fatalf("escape sequence not stripped: %q", body)
	}
}

func TestRunOutputLineClips(t *testing.T) {
	long := strings.Repeat("x", 100)
	got := runOutputLine(long, 20)
	if w := len([]rune(got)); w != 20 {
		t.Fatalf("width = %d, want 20", w)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("no ellipsis: %q", got)
	}
}

func TestRunExtraRowsOnlyWhenOpen(t *testing.T) {
	m := New()
	if m.runExtraRows() != 0 {
		t.Fatal("closed dock must take no rows")
	}
	m.runOpen = true
	if got, want := m.runExtraRows(), m.runPanelHeight()+1; got != want {
		t.Fatalf("extra rows = %d, want %d", got, want)
	}
}

func TestPaletteOffersRerunFailedOnlyWhenThereAreFailures(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.cfg.Run.Tasks = map[string]string{"test": "go test ./..."}

	for _, it := range m.paletteRunItems() {
		if it.id == "run:rerun-failed" {
			t.Fatal("a green run must not offer a rerun of its failures")
		}
	}

	m.runSnap = run.Snapshot{
		Task:  run.Task{Name: "test", Command: "go test ./..."},
		Exit:  1,
		Tests: run.TestRun{Failed: 1, Results: []run.TestResult{{Name: "TestA", Status: run.TestFailed}}},
	}
	var found *commandItem
	items := m.paletteRunItems()
	for i := range items {
		if items[i].id == "run:rerun-failed" {
			found = &items[i]
		}
	}
	if found == nil {
		t.Fatalf("no rerun entry: %+v", items)
	}
	if !strings.HasPrefix(found.title, m.t("run.palette_prefix")) {
		t.Fatalf("title = %q", found.title)
	}
	if !strings.Contains(found.desc, "-run") || !strings.Contains(found.desc, "TestA") {
		t.Fatalf("desc must show the narrowed command: %q", found.desc)
	}
	// The entry is a palette command like any other: it must be reachable by
	// the title's words, not only by its id.
	var listed bool
	for _, it := range m.paletteItems() {
		if it.id == "run:rerun-failed" {
			listed = true
		}
	}
	if !listed {
		t.Fatal("rerun entry missing from the full palette")
	}
}

func TestPaletteRerunRefusedForACommandItCannotNarrow(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.runSnap = run.Snapshot{
		Task:  run.Task{Name: "test", Command: "make test"},
		Tests: run.TestRun{Failed: 1, Results: []run.TestResult{{Name: "TestA", Status: run.TestFailed}}},
	}
	for _, it := range m.paletteRunItems() {
		if it.id == "run:rerun-failed" {
			t.Fatal("an entry that could only refuse must not be offered")
		}
	}
}

func TestPaletteOffersRunTasks(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.cfg.Run.Tasks = map[string]string{"dev": "echo hi"}

	items := m.paletteRunItems()
	if len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
	if !strings.HasPrefix(items[0].title, "Run: ") {
		t.Fatalf("title = %q", items[0].title)
	}
	if items[0].desc != "echo hi" {
		t.Fatalf("desc = %q", items[0].desc)
	}
	// The task list is offered in the plain mode too, not only "search
	// everywhere": a run task is a command, not a file.
	var found bool
	for _, it := range m.paletteItems() {
		if it.id == "run:dev" {
			found = true
		}
	}
	if !found {
		t.Fatal("run task missing from the palette")
	}
}
