package tui_test

import (
	"strings"
	"testing"
)

// TestRunTaskDockPrintsThroughThePalette starts a [run] task from the palette
// and asserts on the frames: the dock appears, the task's output lands in it,
// and `q` takes it away again. Ctrl+Alt+B is the direct chord, but ConPTY
// drops ESC+letter and ctrl+alt chords are outside what a pty can carry, so
// the palette reaches the same picker — the task list it opens is the one the
// chord opens.
func TestRunTaskDockPrintsThroughThePalette(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, ".dmed.conf", "[run]\nok = echo dmed-run-ok\n")
	writeFile(t, dir, "note.txt", "x\n")

	s := Start(t, Options{Dir: dir, Args: []string{"note.txt"}})
	s.WaitFor("note.txt", settleWait)

	s.Press("ctrl+p")
	// The palette is filtered on what the user types; every run task is
	// offered as "Run: <name>".
	s.Type("ok")
	s.WaitFor("Run: ok", settleWait)

	s.Press("enter")
	// The palette must be gone before the frame is read: its own description
	// line names the command, and a wait on the output would match that line
	// instead of the dock.
	s.WaitAbsent("Run: ok", settleWait)
	s.WaitFor("exit 0", settleWait)

	rows := s.Rows()
	header := ""
	for _, row := range rows {
		if strings.Contains(row, "RUN") {
			header = row
			break
		}
	}
	if header == "" {
		t.Fatalf("no run dock header in the frame:\n%s", s.Screen())
	}
	if !strings.Contains(header, "ok") {
		t.Fatalf("the header does not name the task: %q", header)
	}
	// The finished task reports its exit code, not "running".
	if strings.Contains(header, "running") {
		t.Fatalf("a finished task still says running: %q", header)
	}
	// The child's output reached the dock: a row showing the token without the
	// echo command in front of it is the process's own line, not the header.
	var sawOutput bool
	for _, row := range rows {
		if strings.Contains(row, "dmed-run-ok") && !strings.Contains(row, "echo") {
			sawOutput = true
			break
		}
	}
	if !sawOutput {
		t.Fatalf("the task output is not in the dock:\n%s", s.Screen())
	}

	// The dock owns the keyboard while focused: q closes it.
	s.Type("q")
	s.WaitAbsent("dmed-run-ok", settleWait)
	if strings.Contains(s.Screen(), "RUN") {
		t.Fatalf("the dock stayed after q:\n%s", s.Screen())
	}

	s.Press("ctrl+q")
	s.WaitExit(settleWait)
}
