package tui_test

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// listenRequest sends one script over a fresh connection and returns the whole
// reply. An empty script is a screen snapshot.
func listenRequest(t *testing.T, addr, script string) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", addr, err)
	}
	defer conn.Close()
	if script != "" {
		if _, err := io.WriteString(conn, script); err != nil {
			t.Fatalf("write script: %v", err)
		}
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		if err := tc.CloseWrite(); err != nil {
			t.Fatalf("half-close: %v", err)
		}
	}
	_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
	out, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	return string(out)
}

// --listen is the interactive half of --exec: one editor keeps running and
// accepts a script per connection, answering with the screen so the caller can
// decide the next step. This drives the real shipped binary, not a model.
func TestListenServesScriptsAcrossConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("--listen spawns a real pty; skipped with -short")
	}
	bin, err := binaryPath()
	if err != nil {
		t.Fatalf("cannot build dmed: %v", err)
	}
	dir := t.TempDir()
	writeFile(t, dir, "seed.txt", "hello\n")

	cmd := exec.Command(bin, "--listen", "seed.txt")
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(),
		"TERM=xterm-256color",
		"DMED_LANG=en",
		"DMED_AI_CONSENT=demo",
		"HOME="+dir,
		"USERPROFILE="+dir,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dmed --listen: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
		}
	})

	lineCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		if sc.Scan() {
			lineCh <- sc.Text()
		} else {
			lineCh <- ""
		}
		// Keep draining so the child can never block on stdout.
		_, _ = io.Copy(io.Discard, stdout)
	}()
	var line string
	select {
	case line = <-lineCh:
	case <-time.After(30 * time.Second):
		t.Fatalf("no listening line within 30s; stderr: %s", stderr.String())
	}
	const prefix = "dmed: listening on "
	if !strings.HasPrefix(line, prefix) {
		t.Fatalf("first line = %q, want %q... (stderr: %s)", line, prefix, stderr.String())
	}
	addr := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if host, _, err := net.SplitHostPort(addr); err != nil || host != "127.0.0.1" {
		t.Fatalf("default bind = %q, want a loopback 127.0.0.1 address", addr)
	}

	// A connection with no script is a snapshot of the running editor.
	snap := listenRequest(t, addr, "")
	if !strings.HasPrefix(snap, "ok\n") || !strings.Contains(snap, "hello") {
		t.Fatalf("snapshot reply = %q, want ok and the buffer", snap)
	}

	// First request edits and saves; the reply carries the resulting screen.
	first := listenRequest(t, addr, "type \"X\"\nexec \"File: Save\"\n")
	if !strings.HasPrefix(first, "ok\n") {
		t.Fatalf("edit reply = %q, want ok", first)
	}
	if !strings.Contains(first, "Xhello") {
		t.Fatalf("edit reply did not show Xhello:\n%s", first)
	}
	if got := strings.TrimSpace(readFileString(t, dir, "seed.txt")); got != "Xhello" {
		t.Fatalf("seed.txt = %q, want Xhello (stderr: %s)", got, stderr.String())
	}

	// A bad script is answered, not fatal: the editor is still there for the
	// next connection.
	bad := listenRequest(t, addr, "key nonsense\n")
	if !strings.HasPrefix(bad, "error:") || !strings.Contains(bad, "no terminal encoding") {
		t.Fatalf("bad-script reply = %q", bad)
	}
	still := listenRequest(t, addr, "")
	if !strings.HasPrefix(still, "ok\n") || !strings.Contains(still, "Xhello") {
		t.Fatalf("editor did not survive the bad script: %q", still)
	}

	// quit ends the editor and therefore the listener.
	last := listenRequest(t, addr, "quit\n")
	if !strings.HasPrefix(last, "ok\n") {
		t.Fatalf("quit reply = %q, want ok", last)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("dmed --listen exited with %v (stderr: %s)", err, stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("dmed --listen did not exit after quit (stderr: %s)", stderr.String())
	}
}
