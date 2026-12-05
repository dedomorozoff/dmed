package editor

import (
	"os/exec"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/config"
)

// TestGdbCppBreakpointHit drives a real C session end to end: the
// auto-detected gcc build, GDB in its DAP mode, a breakpoint set through the
// editor's own gutter toggle, the stop line reported back, and the debuggee
// running to completion. It is the test that proves F5 on a .c file works on a
// machine whose only adapter is GDB — the common MinGW/Windows setup.
func TestGdbCppBreakpointHit(t *testing.T) {
	if _, err := exec.LookPath("gcc"); err != nil {
		t.Skip("no gcc on PATH")
	}
	gdb, err := exec.LookPath("gdb")
	if err != nil {
		t.Skip("no gdb on PATH")
	}
	if err := dapAdapterSanityCheck(gdb); err != nil {
		t.Skip(err)
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "main.c")
	mustWrite(t, src, "int main(void) {\n\tint s = 0;\n\ts += 1;\n\treturn s;\n}\n")

	m := New(src)
	m.width, m.height = 80, 24
	// Pin GDB: a machine that also has lldb-dap installed must still exercise
	// this path, since that is the adapter the MinGW preset falls back to.
	m.cfg.Debug = config.DebugConfig{
		AdapterCmd:    "gdb",
		AdapterMode:   "stdio",
		AdapterArgs:   "-q -i dap",
		LaunchType:    "lldb",
		LaunchRequest: "launch",
		AutoDetect:    true,
	}
	m.toggleBreakpointAt(2) // 0-based line 2 = "s += 1;"

	stopLine := 0
	resumed := false
	pumpDlvSession(t, &m, func(m *Model) tea.Cmd {
		if m.dapRunState == dapStopped && len(m.dapFrames) > 0 && !resumed {
			stopLine = m.dapFrames[0].Line
			resumed = true
			return m.startDebugging() // F5 resumes from a stop
		}
		return nil
	}, func(m *Model) bool {
		return m.dapRunState == dapEnded
	})

	if stopLine != 3 {
		t.Fatalf("stopped at line %d, want 3 (console: %q)", stopLine, m.dapConsole)
	}
	abs, _ := filepath.Abs(src)
	if v, ok := m.dapBPVerif[abs][3]; !ok || !v {
		t.Errorf("verification for %s:3 = %v (present=%v), want true", abs, v, ok)
	}
	// The auto-detected gcc build left the program where the adapter expects
	// it — the session above could not have started otherwise.
	if built := dapCppExec(src); built == "" {
		t.Errorf("auto-detected build left no executable for %s", src)
	}
	stopDlvSession(t, &m)
}
