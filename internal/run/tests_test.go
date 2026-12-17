package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTestsGoVerbose(t *testing.T) {
	lines := strings.Split(`=== RUN   TestAdd
--- PASS: TestAdd (0.00s)
=== RUN   TestDiv
--- FAIL: TestDiv (0.00s)
    math_test.go:15: got 0, want 2
=== RUN   TestSub
--- FAIL: TestSub (0.00s)
    --- FAIL: TestSub/zero (0.00s)
        math_test.go:22: division by zero
    --- PASS: TestSub/one (0.00s)
--- SKIP: TestSlow (0.00s)
    math_test.go:30: needs a network
FAIL	example.com/x	0.05s`, "\n")

	got := ParseTests(lines)
	if got.Passed != 2 || got.Failed != 3 || got.Skipped != 1 {
		t.Fatalf("counts = %+v", got)
	}
	if got.Total() != 6 {
		t.Fatalf("total = %d", got.Total())
	}
	div := got.Results[1]
	if div.Name != "TestDiv" || div.Status != TestFailed {
		t.Fatalf("second = %+v", div)
	}
	if div.Pkg != "example.com/x" {
		t.Fatalf("package = %q, want the summary line's import path", div.Pkg)
	}
	if div.File != "math_test.go" || div.Line != 15 || div.Message != "got 0, want 2" {
		t.Fatalf("failure location = %+v", div)
	}
	// The subtest's location belongs to the subtest, not to its parent: the
	// deeper --- FAIL line comes after the parent's and before the location.
	zero := got.Results[3]
	if zero.Name != "TestSub/zero" || zero.File != "math_test.go" || zero.Line != 22 {
		t.Fatalf("subtest = %+v", zero)
	}
	if got.Results[2].File != "" {
		t.Fatalf("the parent took the child's location: %+v", got.Results[2])
	}
	if names := got.FailedTests(); len(names) != 3 || names[0] != "TestDiv" {
		t.Fatalf("failed names = %v", names)
	}
}

func TestParseTestsPanicAndPackageLine(t *testing.T) {
	got := ParseTests([]string{
		"=== RUN   TestA",
		"panic: index out of range [3] with length 3",
		"",
		"goroutine 1 [running]:",
		"FAIL\texample.com/x\t0.02s",
	})
	if got.Failed != 1 || len(got.Results) != 1 {
		t.Fatalf("counts = %+v", got)
	}
	p := got.Results[0]
	if p.Name != "panic" || !strings.Contains(p.Message, "index out of range") {
		t.Fatalf("panic result = %+v", p)
	}
	// The package summary is not a test and must not be counted.
	if strings.Contains(p.Message, "example.com") {
		t.Fatalf("the package line leaked into the result: %+v", p)
	}
}

func TestParseTestsSeparatesPackages(t *testing.T) {
	got := ParseTests([]string{
		"--- FAIL: TestA (0.00s)",
		"    a_test.go:4: bad",
		"FAIL",
		"FAIL\texample.com/x/one\t0.10s",
		"--- FAIL: TestA (0.00s)",
		"    a_test.go:9: worse",
		"FAIL",
		"FAIL\texample.com/x/two\t0.20s",
		"?   \texample.com/x/empty\t[no test files]",
	})
	if len(got.Results) != 2 {
		t.Fatalf("results = %+v", got.Results)
	}
	if got.Results[0].Pkg != "example.com/x/one" || got.Results[0].Line != 4 {
		t.Fatalf("first = %+v", got.Results[0])
	}
	if got.Results[1].Pkg != "example.com/x/two" || got.Results[1].Line != 9 {
		t.Fatalf("second = %+v", got.Results[1])
	}
}

func TestParseTestsWithoutASummaryKeepsTheNamesButNoPackage(t *testing.T) {
	got := ParseTests([]string{"--- FAIL: TestA (0.00s)", "    a_test.go:4: bad"})
	if got.Failed != 1 || got.Results[0].Pkg != "" {
		t.Fatalf("results = %+v", got)
	}
}

func TestModulePath(t *testing.T) {
	dir := t.TempDir()
	if got := ModulePath(dir); got != "" {
		t.Fatalf("no go.mod → %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("// header\nmodule example.com/x\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ModulePath(dir); got != "example.com/x" {
		t.Fatalf("module = %q", got)
	}
}

func TestParseTestsIgnoresPlainOutput(t *testing.T) {
	got := ParseTests([]string{"building", "writing binary", "exit code 2"})
	if got.Total() != 0 || got.Passed != 0 || got.Failed != 0 {
		t.Fatalf("a build log was read as tests: %+v", got)
	}
	// A pytest/npm failure shape is not guessed at: without a Go-style result
	// line the dock keeps its plain header.
	if got := ParseTests([]string{"FAILED tests/test_x.py::test_a - assert 1 == 2"}); got.Total() != 0 {
		t.Fatalf("generic failure parsed as a Go test: %+v", got)
	}
}

func TestRerunFailedGoTest(t *testing.T) {
	got, ok := RerunFailed("go test ./...", []string{"TestA", "TestSub/x"})
	if !ok {
		t.Fatal("go test must be rewritten")
	}
	want := `go test -run "^(TestA|TestSub/x)$" ./...`
	if got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	if got, ok := RerunFailed("go test -count=1 ./internal/...", []string{"TestA"}); !ok ||
		!strings.HasSuffix(got, "-count=1 ./internal/...") {
		t.Fatalf("flags lost: %q ok=%v", got, ok)
	}
}

func TestRerunFailedRefusesWhatItCannotRewrite(t *testing.T) {
	if _, ok := RerunFailed("make test", []string{"TestA"}); ok {
		t.Fatal("a make task must not be rewritten")
	}
	if _, ok := RerunFailed("go test -run TestOld ./...", []string{"TestA"}); ok {
		t.Fatal("a human's -run filter must not be replaced")
	}
	if _, ok := RerunFailed("go build ./...", []string{"TestA"}); ok {
		t.Fatal("a build must not be rewritten into a test")
	}
	if _, ok := RerunFailed("go test ./...", nil); ok {
		t.Fatal("no failed tests means no command")
	}
	// Every spelling of a hand-written filter is a decision, including the
	// equals form and a tab separator (a padded string search misses that).
	for _, command := range []string{
		"go test -run=Foo ./...",
		"go test --run=Foo ./...",
		"go test\t-run=Foo ./...",
		"go test -v\t--run=Foo ./...",
	} {
		if _, ok := RerunFailed(command, []string{"TestA"}); ok {
			t.Fatalf("a human's filter in %q must not be replaced", command)
		}
	}
	// A shell operator cannot be carried as argv, so the shell-free rewrite
	// must refuse it rather than hand it to go as a package pattern.
	if _, ok := RerunFailed("go test ./... 2>&1", []string{"TestA"}); ok {
		t.Fatal("a shell redirection must not be rewritten as argv")
	}
}

func TestRerunFailedArgvCarriesFlagsVerbatim(t *testing.T) {
	got, ok := RerunFailedArgv("go test -count=1 ./internal/...", []string{"TestA", "TestSub/x"})
	if !ok {
		t.Fatal("a plain go test must have an argv form")
	}
	want := []string{"test", "-run=^(TestA|TestSub/x)$", "-count=1", "./internal/..."}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	// A path with spaces is one argument, not two, and no quotes leak into it.
	got, ok = RerunFailedArgv(`go test -tags="foo bar" ./...`, []string{"TestA"})
	if !ok {
		t.Fatal("a quoted flag value must survive the rewrite")
	}
	if !containsArg(got, "-tags=foo bar") {
		t.Fatalf("quoted value was split or quoted again: %q", got)
	}
	for _, a := range got {
		if strings.Contains(a, `"`) {
			t.Fatalf("a quote leaked into argv: %q", got)
		}
	}
	// A Windows path is not an escape sequence: a splitter that ate
	// backslashes would silently hand go a different package.
	got, ok = RerunFailedArgv(`go test C:\src\pkg`, []string{"TestA"})
	if !ok || !containsArg(got, `C:\src\pkg`) {
		t.Fatalf("a Windows path was rewritten: %q ok=%v", got, ok)
	}
	if _, ok := RerunFailedArgv(`go test C:\src\my\ pkg`, []string{"TestA"}); ok {
		t.Fatal("a shell-escaped space cannot be carried as argv")
	}
}

func containsArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
