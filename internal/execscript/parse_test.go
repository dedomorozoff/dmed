package execscript

import (
	"strings"
	"testing"
)

// A script is written by hand or by a model, and both get punctuation wrong.
// What this pins is that the mistakes are refused with a line number instead of
// half-running: a driver that starts an editor and then stops in the middle is
// worse than one that never starts.
func TestParse(t *testing.T) {
	src := `
# open the palette and save
key ctrl+p
exec "File: Save"; key ctrl+q
`
	steps, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []Step{
		{OpKey, "ctrl+p", 3},
		{OpExec, "File: Save", 4},
		{OpKey, "ctrl+q", 4},
	}
	if len(steps) != len(want) {
		t.Fatalf("got %d steps, want %d: %+v", len(steps), len(want), steps)
	}
	for i, w := range want {
		if steps[i] != w {
			t.Errorf("step %d = %+v, want %+v", i, steps[i], w)
		}
	}
}

func TestParseType(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{`type hello world`, "hello world"},
		{`type "a; b"`, "a; b"},
		{`type "two\nlines"`, "two\nlines"},
		{`type "say \"hi\""`, `say "hi"`},
		{`type "C:\dir\file"`, `C:\dir\file`},
		{`type  spaced`, "spaced"},
	}
	for _, tc := range cases {
		steps, err := Parse(tc.src)
		if err != nil {
			t.Errorf("Parse(%q): %v", tc.src, err)
			continue
		}
		if len(steps) != 1 || steps[0].Op != OpType || steps[0].Arg != tc.want {
			t.Errorf("Parse(%q) = %+v, want type %q", tc.src, steps, tc.want)
		}
	}
}

// A quoted argument holds the separators the grammar uses; a comment holds
// text a step never sees. The comment is its own statement: `#` inside a
// statement is data, which is what lets a script type `#include`.
func TestParseQuotedSemicolonAndComment(t *testing.T) {
	steps, err := Parse("# trailing note\ntype \"x;y\"\nkey esc")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(steps) != 2 || steps[0].Arg != "x;y" || steps[1].Op != OpKey {
		t.Fatalf("steps = %+v", steps)
	}
	steps, err = Parse("type #include")
	if err != nil || steps[0].Arg != "#include" {
		t.Fatalf("type #include = %+v, %v", steps, err)
	}
}

func TestParseSleep(t *testing.T) {
	steps, err := Parse("sleep 250ms")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if steps[0].Op != OpSleep || steps[0].Arg != "250ms" {
		t.Fatalf("steps = %+v", steps)
	}
}

func TestParseRefusals(t *testing.T) {
	cases := []struct {
		src  string
		want string // a fragment of the error
	}{
		{"", "no steps"},
		{"# only a comment", "no steps"},
		{"fly", "unknown step"},
		{"key", "needs a chord"},
		{"key ctrl+alt+t", "no terminal encoding"},
		{"key nonsense", "no terminal encoding"},
		{"type", "needs text"},
		{"exec", "needs a command"},
		{"wait-for", "needs text"},
		{"screenshot", "needs a path"},
		{"sleep", "needs a duration"},
		{"sleep soon", "not a duration"},
		{"quit now", "takes no argument"},
		{"quit; key esc", "after quit"},
		{`type "x" y`, "unbalanced quoting"},
	}
	for _, tc := range cases {
		_, err := Parse(tc.src)
		if err == nil {
			t.Errorf("Parse(%q) accepted, want an error", tc.src)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Parse(%q) = %v, want it to mention %q", tc.src, err, tc.want)
		}
	}
}

// A quoted argument may span lines — a block of text is the natural thing to
// type — and the count must still name the line a human sees in their editor.
func TestParseMultiLineArgument(t *testing.T) {
	steps, err := Parse("type \"two\nlines\"")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if steps[0].Arg != "two\nlines" {
		t.Fatalf("arg = %q, want the raw newline kept", steps[0].Arg)
	}
	_, err = Parse("type \"two\nlines\"\nkey nope")
	if err == nil || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("error = %v, want line 3", err)
	}
}

// The line number is what makes a refusal actionable in a long script.
func TestParseErrorLine(t *testing.T) {
	_, err := Parse("key esc\nkey esc\nkey nope")
	if err == nil {
		t.Fatal("accepted an unencodable chord")
	}
	if !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("error = %v, want line 3", err)
	}
}
