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

// TestRunEnterJumpsToTheReportedLine runs a task that prints a compiler-style
// location and presses Enter in the dock: the editor opens that file with the
// caret on that line. This is the loop the milestone exists for — run, read the
// failure, land on it — driven through the pty, with the status bar as the
// proof the caret moved.
func TestRunEnterJumpsToTheReportedLine(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, ".dmed.conf", "[run]\nfail = echo main.go:3:1: undefined: boom\n")
	writeFile(t, dir, "main.go", "package main\n\nfunc main() {\n\tboom()\n}\n")
	writeFile(t, dir, "note.txt", "x\n")

	s := Start(t, Options{Dir: dir, Args: []string{"note.txt"}})
	s.WaitFor("note.txt", settleWait)

	s.Press("ctrl+p")
	s.Type("run fail")
	s.WaitFor("Run: fail", settleWait)
	s.Press("enter")
	s.WaitAbsent("Run: fail", settleWait)
	s.WaitFor("undefined: boom", settleWait)

	// The dock owns the keyboard after a start, so Enter goes to the row the
	// cursor lands on: the last one, where the failure was printed.
	s.Press("enter")
	s.WaitFor("Ln 3", settleWait)

	rows := s.Rows()
	if !strings.Contains(s.Screen(), "func main()") {
		// The tab bar carries the file name; the buffer carries the source.
		t.Fatalf("main.go did not open:\n%s", s.Screen())
	}
	if len(rows) == 0 || !strings.Contains(rows[0], "main.go") {
		t.Fatalf("the active tab is not main.go: %q", rows[0])
	}

	s.Press("ctrl+q")
	s.WaitExit(settleWait)
}
