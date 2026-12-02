package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dmed/internal/run"
)

// TestProblemListCarriesFailedTests pins the whole point of attributing a
// package: `go test ./...` prints `x_test.go:12` with no directory, and only
// the package summary line says which x_test.go that was.
func TestProblemListCarriesFailedTests(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/x\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "internal", "math"), 0o755); err != nil {
		t.Fatal(err)
	}
	math := writeTemp(t, filepath.Join(dir, "internal", "math"), "math_test.go", "package math\n")
	other := writeTemp(t, dir, "math_test.go", "package x\n")

	m := New()
	m.root = dir
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "test", Command: "go test ./..."},
		Exit: 1,
		Tests: run.TestRun{Failed: 2, Results: []run.TestResult{
			{Name: "TestDiv", Status: run.TestFailed, Pkg: "example.com/x/internal/math",
				File: "math_test.go", Line: 15, Message: "got 0, want 2"},
			{Name: "TestRoot", Status: run.TestFailed, Pkg: "example.com/x",
				File: "math_test.go", Line: 3, Message: "boom"},
		}},
	}

	list := m.problemList()
	if len(list) != 2 {
		t.Fatalf("problems = %+v", list)
	}
	if normalizePath(dir, list[0].path) != math || list[0].line != 14 {
		t.Fatalf("nested package resolved to %+v (want %q:14)", list[0], math)
	}
	if normalizePath(dir, list[1].path) != other || list[1].line != 2 {
		t.Fatalf("root package resolved to %+v (want %q:2)", list[1], other)
	}
	if !strings.Contains(list[0].message, "TestDiv") || !strings.Contains(list[0].message, "got 0, want 2") {
		t.Fatalf("message lost the test name or the reason: %q", list[0].message)
	}
}

// TestProblemListDropsUnattributableTests: a block that never named its package
// cannot be resolved, and a guessed path would open the wrong file.
func TestProblemListDropsUnattributableTests(t *testing.T) {
	dir := t.TempDir()
	writeTemp(t, dir, "math_test.go", "package x\n")
	m := New()
	m.root = dir
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "test"},
		Exit: 1,
		Tests: run.TestRun{Failed: 1, Results: []run.TestResult{
			{Name: "TestDiv", Status: run.TestFailed, File: "math_test.go", Line: 15},
		}},
	}
	if list := m.problemList(); len(list) != 0 {
		t.Fatalf("a location with no package was guessed at: %+v", list)
	}
}
