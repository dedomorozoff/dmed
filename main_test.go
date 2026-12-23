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
