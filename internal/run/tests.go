package run

import (
	"regexp"
	"strings"
)

// Test output: the run dock shows a task's raw lines, but a test run has a
// structure the reader wants before the raw output — how many passed, how many
// failed, and where each failure is. The parser here is deliberately narrow: it
// understands the shapes `go test` prints (with and without -v, nested
// subtests included) and reports nothing at all for a task that never printed a
// result line, so a build log keeps its plain header.
type TestStatus int

const (
	TestPassed TestStatus = iota
	TestFailed
	TestSkipped
)

// TestResult is one test (or subtest) the run reported.
type TestResult struct {
	Name    string
	Status  TestStatus
	Pkg     string // the import path of the package the block belonged to
	File    string // the first location printed under a failure, package-relative
	Line    int    // 1-based, as the compiler prints it
	Message string
}

// TestRun is what one task's output said about tests.
type TestRun struct {
	Results []TestResult
	Passed  int
	Failed  int
	Skipped int
}

// Total is the number of reported tests (subtests counted separately: the
// output reports them separately, and a failing subtest is the one to fix).
func (t TestRun) Total() int { return len(t.Results) }

// FailedTests names the failed tests in output order, deduped.
func (t TestRun) FailedTests() []string {
	out := make([]string, 0, t.Failed)
	seen := make(map[string]bool, t.Failed)
	for _, r := range t.Results {
		if r.Status != TestFailed || seen[r.Name] {
			continue
		}
		seen[r.Name] = true
		out = append(out, r.Name)
	}
	return out
}

var (
	testResultRE = regexp.MustCompile(`^\s*--- (PASS|FAIL|SKIP): (\S+) \(`)
	// A location line printed under a failure: "    x_test.go:12: got 1, want 2".
	testLocRE = regexp.MustCompile(`^\s+(\S+):(\d+)(?::\d+)?: ?(.*)$`)
	panicRE   = regexp.MustCompile(`^(panic|fatal error): (.*)$`)
	// The package summary line: "FAIL\texample.com/x\t0.123s" or "ok  \t...".
	pkgSummaryRE = regexp.MustCompile(`^(FAIL|ok)\s+(\S+)`)
	// A package with nothing to run: "?   \texample.com/x\t[no test files]".
	pkgEmptyRE = regexp.MustCompile(`^\?\s+(\S+)`)
)

// ParseTests reads the output of a test run. It returns an empty TestRun when
// the output never mentions a test result, which is what tells the dock to keep
// its plain "exit N" header.
//
// A result line carries no package and a location line is relative to the
// package it was printed in, so results are held back until the package's
// summary line (`FAIL\t<import>\t…`) names it; without that line the location
// could only be guessed at, and a wrong guess opens the wrong file.
func ParseTests(lines []string) TestRun {
	var out TestRun
	var pending []TestResult
	// The location block belongs to the most recent failure; deeper nested
	// failures appear before their own locations, so "last" is right.
	lastFailed := -1
	flush := func(pkg string) {
		for _, r := range pending {
			r.Pkg = pkg
			switch r.Status {
			case TestPassed:
				out.Passed++
			case TestSkipped:
				out.Skipped++
			default:
				out.Failed++
			}
			out.Results = append(out.Results, r)
		}
		pending = nil
		lastFailed = -1
	}
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if m := testResultRE.FindStringSubmatch(line); m != nil {
			res := TestResult{Name: m[2]}
			switch m[1] {
			case "PASS":
				res.Status = TestPassed
			case "SKIP":
				res.Status = TestSkipped
			default:
				res.Status = TestFailed
				lastFailed = len(pending)
			}
			pending = append(pending, res)
			continue
		}
		if m := pkgSummaryRE.FindStringSubmatch(line); m != nil {
			flush(m[2])
			continue
		}
		// A package that prints a summary with no results at all (`ok` on a
		// cached package, `?` on one without tests) still closes a block.
		if m := pkgEmptyRE.FindStringSubmatch(line); m != nil {
			flush(m[1])
			continue
		}
		if m := panicRE.FindStringSubmatch(line); m != nil {
			pending = append(pending, TestResult{
				Name:    m[1],
				Status:  TestFailed,
				Message: m[2],
			})
			lastFailed = len(pending) - 1
			continue
		}
		if lastFailed < 0 {
			continue
		}
		// Only a failed result takes locations, and only the first one: the
		// rest of the block is the failure's own narrative.
		if pending[lastFailed].File != "" {
			continue
		}
		if m := testLocRE.FindStringSubmatch(line); m != nil {
			pending[lastFailed].File = m[1]
			pending[lastFailed].Line = atoiOrZero(m[2])
			pending[lastFailed].Message = strings.TrimSpace(m[3])
		}
	}
	// The last block may end without a summary line (the task was stopped, or
	// the shell cut the output): keep what was read, with no package.
	flush("")
	return out
}

func atoiOrZero(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// RerunFailed rewrites a `go test` command so it runs only the named tests.
// It refuses anything else: rewriting a build command or a test command the
// human already filtered would change what the run means without saying so.
func RerunFailed(command string, names []string) (string, bool) {
	cmd := strings.TrimSpace(command)
	if len(names) == 0 {
		return "", false
	}
	if !strings.HasPrefix(cmd, "go test") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(cmd, "go test"))
	// A human-written -run is left alone: their filter is a decision.
	if strings.Contains(" "+rest+" ", " -run") || strings.Contains(" "+rest+" ", " --run") {
		return "", false
	}
	filter := strings.Join(names, "|")
	// Double quotes: cmd.exe and sh both take them, and a test name never
	// holds a character either shell would expand inside them.
	return `go test -run "^(` + filter + `)$"` + " " + rest, true
}
