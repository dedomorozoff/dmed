package execscript

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/hinshun/vt10x"
)

// ListenAddr decides whether the optional argument of `dmed --listen` is an
// address or the first editor argument. Only host:port with a numeric port is
// an address, so a path or a file name never gets swallowed.
func TestListenAddr(t *testing.T) {
	cases := map[string]string{
		"":                  "",
		"seed.txt":          "",
		"src/main.go":       "",
		`C:\src\main.go`:    "",
		"127.0.0.1:5555":    "127.0.0.1:5555",
		"localhost:0":       "localhost:0",
		":7777":             ":7777",
		"[::1]:9000":        "[::1]:9000",
		"host:not-a-number": "",
		"host:":             "",
		"host:12x":          "",
		"host:1:2":          "",
	}
	for arg, want := range cases {
		if got := ListenAddr(arg); got != want {
			t.Errorf("ListenAddr(%q) = %q, want %q", arg, got, want)
		}
	}
}

// The reply is one status line followed by the frame and one terminating
// newline. A client reads until EOF rather than counting screen rows, so a
// frame that already ends in a newline must not gain a second one.
func TestWriteReplyFraming(t *testing.T) {
	cases := []struct {
		name, status, screen, want string
	}{
		{"frame", "ok", "a\nb", "ok\na\nb\n"},
		{"trailing newline", "ok", "a\nb\n", "ok\na\nb\n"},
		{"no frame", "error: bad script", "", "error: bad script\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				writeReply(server, tc.status, tc.screen)
				// serveConn closes the connection after the reply; net.Pipe has
				// no EOF until then, so mirror that here.
				_ = server.Close()
			}()
			_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
			got, err := io.ReadAll(client)
			if err != nil {
				t.Fatalf("read reply: %v", err)
			}
			<-done
			if string(got) != tc.want {
				t.Fatalf("reply = %q, want %q", got, tc.want)
			}
		})
	}
}

// A bad address is refused before an editor is spawned: a listener that half
// started would leave a pty child behind with nobody serving it.
func TestListenRefusesBadAddress(t *testing.T) {
	called := false
	err := Listen(Options{}, "not-an-address", func(string) { called = true })
	if err == nil || !strings.Contains(err.Error(), "listen on") {
		t.Fatalf("Listen(bad address) = %v, want a listen error", err)
	}
	if called {
		t.Fatal("the ready callback must not fire when no socket was bound")
	}
}

// A screen is a snapshot of a live session: rows are right-trimmed and the
// trailing blank rows are dropped, so a client can compare two frames without
// styling or padding getting in the way.
func TestSessionTextUsesVisibleRows(t *testing.T) {
	s := &session{vt: vt10x.New(vt10x.WithSize(80, 24))}
	_, _ = s.vt.Write([]byte("hello   \r\nworld\r\n\r\n\r\n"))
	if got, want := s.text(), "hello\nworld"; got != want {
		t.Fatalf("screen = %q, want %q", got, want)
	}
	if got := strings.Count(s.text(), "\n"); got != 1 {
		t.Fatalf("screen has %d newlines, want 1", got)
	}
}
