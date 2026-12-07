// Package execscript drives a running dmed from a script: it parses the steps
// of `dmed --exec` and runs them against the editor in a pseudo-terminal.
//
// This is the interface an agent (or a shell script) gets to the real editor:
// press a chord, type, run a palette command, wait for the screen to say
// something, save a screenshot. tests/tui drives a pty from Go and asserts on
// frames, but that is a test seam, not something a caller outside the module
// can use; a script names a command rather than a keystroke, and
// `dmed --dump-keys actions` prints the names.
package execscript

import (
	"fmt"
	"strings"
	"time"

	"dmed/internal/keyseq"
)

// Op is one verb of the script grammar.
type Op string

const (
	OpKey        Op = "key"        // key <chord>        press one chord
	OpType       Op = "type"       // type <text>        write literal text
	OpExec       Op = "exec"       // exec <title>       run a palette command by title
	OpWaitFor    Op = "wait-for"   // wait-for <text>    poll the screen for text
	OpScreenshot Op = "screenshot" // screenshot <file>  write the screen ("-" is stdout)
	OpSleep      Op = "sleep"      // sleep <duration>   wait for a while
	OpQuit       Op = "quit"       // quit               Ctrl+Q, then the script ends
)

// Step is one parsed command. Line is the 1-based statement number, so an
// error names the place in the script a human can find.
type Step struct {
	Op   Op
	Arg  string
	Line int
}

// Parse reads a script. Statements are separated by newlines or semicolons,
// an argument may be quoted (which is how it holds a separator: `type "a;b"`),
// and a statement whose first non-space character is '#' is a comment.
//
// A comment is a whole statement on purpose. `#` inside one is data, because
// `type #include <stdio.h>` is a line a script legitimately types; a trailing
// `# note` would make that line impossible to express.
//
// Everything a script could get wrong is refused here, before an editor is
// started: an unknown verb, a missing argument, a chord with no terminal
// encoding, a duration that does not parse. The failure mode this avoids is a
// script that half-runs and leaves a buffer dirty because step 4 was a typo.
func Parse(src string) ([]Step, error) {
	var steps []Step
	for _, stmt := range splitStatements(src) {
		verb, arg, hasArg, err := cutVerb(stmt.text)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", stmt.line, err)
		}
		if verb == "" {
			continue
		}
		step := Step{Op: Op(strings.ToLower(verb)), Arg: arg, Line: stmt.line}
		switch step.Op {
		case OpKey:
			if !hasArg {
				return nil, fmt.Errorf("line %d: key needs a chord", step.Line)
			}
			if _, ok := keyseq.Encode(step.Arg); !ok {
				return nil, fmt.Errorf("line %d: %q has no terminal encoding", step.Line, step.Arg)
			}
		case OpType:
			if !hasArg {
				return nil, fmt.Errorf("line %d: type needs text", step.Line)
			}
		case OpExec:
			if !hasArg {
				return nil, fmt.Errorf("line %d: exec needs a command title", step.Line)
			}
		case OpWaitFor:
			if !hasArg {
				return nil, fmt.Errorf("line %d: wait-for needs text", step.Line)
			}
		case OpScreenshot:
			if !hasArg {
				return nil, fmt.Errorf("line %d: screenshot needs a path (\"-\" for stdout)", step.Line)
			}
		case OpSleep:
			if !hasArg {
				return nil, fmt.Errorf("line %d: sleep needs a duration", step.Line)
			}
			d, err := time.ParseDuration(step.Arg)
			if err != nil || d < 0 {
				return nil, fmt.Errorf("line %d: sleep %q is not a duration", step.Line, step.Arg)
			}
			step.Arg = d.String()
		case OpQuit:
			if hasArg {
				return nil, fmt.Errorf("line %d: quit takes no argument", step.Line)
			}
		default:
			return nil, fmt.Errorf("line %d: unknown step %q (key, type, exec, wait-for, screenshot, sleep, quit)", step.Line, verb)
		}
		if len(steps) > 0 && steps[len(steps)-1].Op == OpQuit {
			return nil, fmt.Errorf("line %d: %s comes after quit, which ends the script", step.Line, step.Op)
		}
		steps = append(steps, step)
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("the script has no steps")
	}
	return steps, nil
}

type statement struct {
	text string
	line int
}

// splitStatements cuts the script on ';' and newlines that are outside a
// quoted argument, and drops comments and blank statements. Quotes are kept in
// the statement text: cutVerb is what unquotes, because only it knows whether
// the argument was quoted at all.
func splitStatements(src string) []statement {
	var out []statement
	var b strings.Builder
	line, startLine := 1, 1
	var quoted bool
	var escaped bool
	flush := func() {
		text := strings.TrimSpace(b.String())
		if text != "" {
			out = append(out, statement{text: text, line: startLine})
		}
		b.Reset()
		startLine = line
	}
	for i := 0; i < len(src); i++ {
		c := src[i]
		if escaped {
			escaped = false
			b.WriteByte(c)
			continue
		}
		switch {
		case c == '\\' && quoted:
			escaped = true
			b.WriteByte(c)
		case c == '"':
			quoted = !quoted
			b.WriteByte(c)
		case quoted:
			if c == '\n' {
				// A quoted argument may span lines; the count still has to
				// match the file a human is looking at.
				line++
			}
			b.WriteByte(c)
		case c == '\n':
			flush()
			line++
			startLine = line
		case c == ';':
			flush()
		case c == '#' && strings.TrimSpace(b.String()) == "":
			// A comment at the start of a statement swallows the rest of
			// the line; the newline that ends it still flushes.
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		default:
			b.WriteByte(c)
		}
	}
	flush()
	return out
}

// cutVerb splits "verb arg" in two and unquotes a quoted argument. hasArg is
// false for a bare verb. An argument that opens a quote must be one clean
// quoted string: `type "x" y` is refused rather than typed with its quotes,
// because the mistake would only surface on the screen.
func cutVerb(stmt string) (verb, arg string, hasArg bool, err error) {
	verb, rest, found := strings.Cut(stmt, " ")
	if !found {
		return verb, "", false, nil
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return verb, "", false, nil
	}
	if strings.HasPrefix(rest, `"`) {
		unq, uerr := unquoteArg(rest)
		if uerr != nil {
			return verb, "", false, uerr
		}
		return verb, unq, true, nil
	}
	return verb, rest, true, nil
}

// unquoteArg reads a double-quoted argument. It is not strconv.Unquote: a
// script types text, not a Go literal, so a raw newline inside the quotes is
// the natural way to write a block and must survive. A bare quote inside is an
// error — escape it — because that is how a half-quoted argument shows up.
func unquoteArg(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", fmt.Errorf("unbalanced quoting in %s", s)
	}
	body := s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' {
			return "", fmt.Errorf("unbalanced quoting in %s", s)
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(body) {
			return "", fmt.Errorf("unbalanced quoting in %s", s)
		}
		i++
		switch body[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		default:
			// An unknown escape keeps its backslash, the way a shell's double
			// quotes do: `type "C:\dir"` types the path, not a lost letter.
			b.WriteByte('\\')
			b.WriteByte(body[i])
		}
	}
	return b.String(), nil
}
