package run

import (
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
}
