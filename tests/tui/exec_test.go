package tui_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --exec is the interface an agent gets to the real editor: it spawns the
// shipped binary in a pty of its own, presses chords, runs a palette command by
// title and reads the frame back. These two scenarios are the contract — a
// script changes a file and says what it saw, and a script that cannot run is
// refused before an editor starts.

// execScript runs one script in dir and returns the combined output.
func execScript(t *testing.T, dir, script string, args ...string) (string, error) {
	t.Helper()
	bin, err := binaryPath()
	if err != nil {
		t.Fatalf("cannot build dmed: %v", err)
	}
	full := append([]string{"--exec", script}, args...)
	cmd := exec.Command(bin, full...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(),
		"TERM=xterm-256color",
		"DMED_LANG=en",
		"DMED_AI_CONSENT=demo",
		"HOME="+dir,
		"USERPROFILE="+dir,
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestExecDrivesTheEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("--exec spawns a real pty; skipped with -short")
	}
	dir := t.TempDir()
	writeFile(t, dir, "seed.txt", "hello\n")

	// Esc is deliberately not in the script: typing opens a completion popup
	// and `exec` has to get past it by itself, which is the part a hand-written
	// sequence of chords gets wrong.
	out, err := execScript(t, dir, `wait-for hello; type "X"; exec "File: Save"; screenshot -; quit`, "seed.txt")
	if err != nil {
		t.Fatalf("--exec failed: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(readFileString(t, dir, "seed.txt")); got != "Xhello" {
		t.Fatalf("seed.txt = %q, want the palette save to have kept the typed X\n%s", got, out)
	}
	// The screenshot is the frame the script was looking at, and it is what
	// makes a failure readable to whoever — or whatever — ran the script.
	if !strings.Contains(out, "Xhello") {
		t.Fatalf("the screenshot did not show the buffer:\n%s", out)
	}
}

func TestExecRefusesABadScript(t *testing.T) {
	dir := t.TempDir()
	out, err := execScript(t, dir, "key ctrl+alt+t")
	if err == nil {
		t.Fatalf("a chord with no terminal encoding was accepted:\n%s", out)
	}
	if !strings.Contains(out, "no terminal encoding") {
		t.Fatalf("the refusal did not say why:\n%s", out)
	}
}

func TestExecWaitForTimeoutNamesTheScreen(t *testing.T) {
	if testing.Short() {
		t.Skip("--exec spawns a real pty; skipped with -short")
	}
	dir := t.TempDir()
	writeFile(t, dir, "seed.txt", "hello\n")
	start := time.Now()
	out, err := execScript(t, dir, `wait-for "never painted"`, "seed.txt")
	if err == nil {
		t.Fatalf("wait-for accepted a screen that never showed the text:\n%s", out)
	}
	if !strings.Contains(out, "never painted") {
		t.Fatalf("the failure did not name the text:\n%s", out)
	}
	// The frame is what makes the failure actionable, and `wait-for`'s own
	// limit is what keeps a broken script from hanging a CI job.
	if !strings.Contains(out, "hello") {
		t.Fatalf("the failure did not carry the screen:\n%s", out)
	}
	if time.Since(start) > 60*time.Second {
		t.Fatalf("a failed wait-for took %v", time.Since(start))
	}
}

func TestExecDrivesArrowsAndFunctionKeys(t *testing.T) {
	if testing.Short() {
		t.Skip("--exec spawns a real pty; skipped with -short")
	}
	dir := t.TempDir()
	writeFile(t, dir, "seed.txt", "one\ntwo\nthree\n")

	// An arrow and F1 are the two chord families the editor's console turns
	// into win32 key records: without that answer an arrow is typed into the
	// buffer as "[B" and an F-key never arrives. Both are asserted through the
	// frame — the status bar for the caret, an overlay for the key.
	out, err := execScript(t, dir,
		`wait-for one; key down; key end; wait-for "Ln 2, Col 4"; key f1; wait-for "dmed — keys"; screenshot -; quit`,
		"seed.txt")
	if err != nil {
		t.Fatalf("--exec failed: %v\n%s", err, out)
	}
	if got := readFileString(t, dir, "seed.txt"); got != "one\ntwo\nthree\n" {
		t.Fatalf("an arrow changed the file: %q\n%s", got, out)
	}
}

// The help behind each scripting flag is the reference a script writer reads
// instead of the source. It must answer on stdout without spawning an editor:
// a help flag that waits for a pty is a help flag that hangs in a pipe.
func TestScriptingHelpPrintsTheReference(t *testing.T) {
	bin, err := binaryPath()
	if err != nil {
		t.Fatalf("cannot build dmed: %v", err)
	}
	for _, args := range [][]string{{"--exec", "--help"}, {"--exec-file", "--help"}, {"--listen", "--help"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		for _, want := range []string{
			"usage:", "steps:", "key <chord>", `exec "<title>"`, "wait-for <text>",
			"screenshot <path>", "sleep <duration>", "quit", "ctrl+space",
			"alt+<char>", "dmed --dump-palette", "--listen",
		} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%v help does not mention %q:\n%s", args, want, out)
			}
		}
	}
}

func readFileString(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}
