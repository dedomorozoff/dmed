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
	raw, _, ok := rerunArgs(command, names)
	if !ok {
		return "", false
	}
	filter := strings.Join(names, "|")
	// Double quotes: cmd.exe and sh both take them, and a test name never
	// holds a character either shell would expand inside them.
	return `go test -run "^(` + filter + `)$"` + " " + raw, true
}

// RerunFailedArgv is the same rewrite as RerunFailed, but returns the command
// as argv for a caller that must pass a generated path through verbatim. A
// command string handed to `cmd /c` cannot carry quotes reliably: Go escapes
// them for CommandLineToArgvW while cmd.exe parses the raw line with its own
// rules, so an `-overlay="C:\..."` reaches go with the quotes in the path.
// Passing each argument separately keeps that path — and the -run filter —
// exactly as generated on every platform.
func RerunFailedArgv(command string, names []string) ([]string, bool) {
	_, rest, ok := rerunArgs(command, names)
	if !ok {
		return nil, false
	}
	filter := strings.Join(names, "|")
	return append([]string{"test", "-run=^(" + filter + ")$"}, rest...), true
}

// rerunArgs answers with the original text and the parsed arguments after
// `go test`, refusing a command this narrow path must not rewrite. A
// human-written -run is a decision, whatever spelling it uses: -run Foo,
// -run=Foo, --run Foo or --run=Foo (with spaces, tabs or an equals sign).
func rerunArgs(command string, names []string) (string, []string, bool) {
	if len(names) == 0 {
		return "", nil, false
	}
	cmd := strings.TrimSpace(command)
	if !strings.HasPrefix(cmd, "go test") {
		return "", nil, false
	}
	tail := cmd[len("go test"):]
	if tail != "" && !isSpace(tail[0]) {
		return "", nil, false
	}
	rest, ok := testFields(tail)
	if !ok {
		return "", nil, false
	}
	for _, arg := range rest {
		name := arg
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		if name == "-run" || name == "--run" {
			return "", nil, false
		}
	}
	return strings.TrimSpace(tail), rest, true
}

// testFields splits the tail of a go test task into arguments. It is a narrow
// splitter, not a shell: quotes keep a value with spaces together, and shell
// syntax that cannot be carried as argv is refused rather than silently
// reinterpreted as a package pattern.
func testFields(s string) ([]string, bool) {
	var out []string
	var cur strings.Builder
	var quote byte
	have := false
	flush := func() {
		if have {
			out = append(out, cur.String())
			cur.Reset()
			have = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			// Backslash is a path separator on Windows and a literal on
			// most shells inside single quotes. Quoting here only keeps a
			// value with spaces together; it does not reinterpret escapes.
			cur.WriteByte(c)
			continue
		}
		switch {
		case c == '\'' || c == '"':
			quote = c
			have = true
		case isSpace(c):
			flush()
		case c == '\\' && i+1 < len(s) && isSpace(s[i+1]):
			// A shell-escaped space has no argv meaning: refusing is safer
			// than turning one package pattern into two.
			return nil, false
		case strings.ContainsRune("|&;<>()$`", rune(c)):
			return nil, false
		default:
			// Keep backslashes verbatim: C:\... is a path, not an escape.
			cur.WriteByte(c)
			have = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	flush()
	return out, true
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}
