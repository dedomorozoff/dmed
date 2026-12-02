package editor

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/run"
)

func TestRunHeaderSummarisesTests(t *testing.T) {
	m := New()
	m.width = 160
	m.runSnap = run.Snapshot{
		Task:  run.Task{Name: "test", Command: "go test ./..."},
		Lines: []string{"--- PASS: TestA (0.00s)", "--- FAIL: TestB (0.00s)"},
		Tests: run.TestRun{Passed: 3, Failed: 2, Skipped: 1, Results: []run.TestResult{
			{Name: "TestB", Status: run.TestFailed},
			{Name: "TestC", Status: run.TestFailed},
		}},
	}
	header := m.runHeader()
	for _, want := range []string{fmt.Sprintf(m.t("run.tests_ok"), 3), fmt.Sprintf(m.t("run.tests_fail"), 2), m.t("run.rerun_hint")} {
		if !strings.Contains(header, want) {
			t.Fatalf("header missing %q: %q", want, header)
		}
	}
}

func TestRunHeaderStaysPlainWithoutTestLines(t *testing.T) {
	m := New()
	m.width = 120
	m.runSnap = run.Snapshot{Task: run.Task{Name: "build", Command: "go build ./..."}, Exit: 2}
	header := m.runHeader()
	if strings.Contains(header, m.t("run.rerun_hint")) || strings.Contains(header, "passed") {
		t.Fatalf("a build log grew a test summary: %q", header)
	}
}

func TestRerunFailedRefusesACommandItCannotNarrow(t *testing.T) {
	m := New()
	m.runSnap = run.Snapshot{
		Task:  run.Task{Name: "test", Command: "make test"},
		Tests: run.TestRun{Failed: 1, Results: []run.TestResult{{Name: "TestA", Status: run.TestFailed}}},
	}
	m.handleRun("f", tea.KeyPressMsg{Text: "f"})
	if m.msg != m.t("msg.rerun_refused") {
		t.Fatalf("status = %q", m.msg)
	}
	if m.runSnap.Running {
		t.Fatal("a refused rerun must not start anything")
	}
}

func TestRerunFailedWithoutFailuresSaysSo(t *testing.T) {
	m := New()
	m.runSnap = run.Snapshot{Task: run.Task{Name: "test", Command: "go test ./..."}}
	m.handleRun("f", tea.KeyPressMsg{Text: "f"})
	if m.msg != m.t("msg.rerun_none") {
		t.Fatalf("status = %q", m.msg)
	}
}
