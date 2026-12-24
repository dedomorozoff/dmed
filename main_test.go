package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestWin32InputAllowed(t *testing.T) {
	t.Setenv("DMED_REMOTE_SESSION", "")
	if !win32InputAllowed() {
		t.Fatal("a local editor must be allowed to ask for win32 input records")
	}
	t.Setenv("DMED_REMOTE_SESSION", "1")
	if win32InputAllowed() {
		t.Fatal("a remote editor must not ask the local terminal for win32 input records")
	}
}

func TestHelpMentionsSSH(t *testing.T) {
	var out bytes.Buffer
	printHelp(&out)
	if !strings.Contains(out.String(), "dmed ssh [-p port] user@host [dir | files...]") {
		t.Fatalf("help does not mention dmed ssh:\n%s", out.String())
	}
}

// The scripting flags are advertised with their self-describing entry points:
// the help text is the one place a user sees the whole CLI, and a flag that
// exists but is not named here is a flag nobody finds.
func TestHelpMentionsScriptingHelp(t *testing.T) {
	var out bytes.Buffer
	printHelp(&out)
	for _, want := range []string{"dmed --exec --help", "dmed --dump-palette"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help does not mention %q:\n%s", want, out.String())
		}
	}
}
