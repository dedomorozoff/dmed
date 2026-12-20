package execscript

import (
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"dmed/internal/debug"
)

// --listen is the interactive half of the scripted driver: the editor keeps
// running and serves scripts over a TCP socket, one script per connection, so
// a caller can look at the screen, decide what to type next, and come back. It
// reuses the same pty session, the same grammar and the same vt10x frame the
// batch form (--exec) drives.
//
// Framing is one script per connection terminated by the client's EOF (TCP
// half-close), which is what makes multi-line text and semicolons inside a
// script need no escaping. The reply is one status line followed by the frame:
//
//	ok\n<screen>\n
//	error: <message>\n<screen>\n
//
// An empty script (just connect and close the write side) is a snapshot: it
// answers ok and the current screen. Requests are served one at a time against
// the same editor; the editor's lifetime is the server's lifetime — a script
// containing quit (or a palette command that exits) ends the listener too.
const (
	listenAddrDefault = "127.0.0.1:0"
	// listenScriptMax bounds one request so a broken client cannot make the
	// server allocate without end. A script is a few dozen lines; 1 MiB is three
	// orders of magnitude of headroom.
	listenScriptMax = 1 << 20
	// listenReadLimit is how long a client may take to finish sending its
	// script; the processing itself may take longer (wait-for is in a script).
	listenReadLimit  = 15 * time.Second
	listenWriteLimit = 15 * time.Second
)

// Listen starts the editor in a pty and serves scripts on a loopback TCP
// socket until the editor exits. addr is a listen address ("127.0.0.1:0",
// "localhost:7777", ":0"); empty means 127.0.0.1:0 — an ephemeral port bound
// to loopback, never exposed to the network by accident. ready, when set, is
// called with the address the kernel assigned ("127.0.0.1:43117") before the
// first Accept, which is how a caller learns an ephemeral port.
func Listen(o Options, addr string, ready func(addr string)) error {
	if err := normalizeOptions(&o); err != nil {
		return err
	}
	if addr == "" {
		addr = listenAddrDefault
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	s, err := startSession(o)
	if err != nil {
		_ = ln.Close()
		return err
	}
	if host, _, err := net.SplitHostPort(ln.Addr().String()); err == nil {
		if ip := net.ParseIP(host); ip != nil && !ip.IsLoopback() {
			fmt.Fprintf(o.Err, "dmed --listen: warning: listening on a non-loopback address (%s); scripts can drive the editor from the network\n", ln.Addr().String())
		}
	}
	if ready != nil {
		ready(ln.Addr().String())
	}
	// The editor can exit on its own (a quit step, a palette command): closing
	// the listener wakes Accept so the server ends with the editor.
	done := make(chan struct{})
	defer close(done)
	go debug.CapturePanicReport(func() {
		select {
		case <-s.done:
			_ = ln.Close()
			_ = s.term.Close()
		case <-done:
		}
	})
	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.exited() {
				return nil
			}
			return fmt.Errorf("accept on %s: %w", ln.Addr().String(), err)
		}
		serveConn(s, conn)
		if s.exited() {
			_ = ln.Close()
			_ = s.term.Close()
			return nil
		}
	}
}

// serveConn runs one connection's script against the live session and writes
// the reply. It never panics the server on a malformed request: parse and step
// errors are answers, not crashes.
func serveConn(s *session, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(listenReadLimit))
	src, err := io.ReadAll(io.LimitReader(conn, listenScriptMax+1))
	if err != nil {
		writeReply(conn, fmt.Sprintf("error: read script: %v", err), "")
		return
	}
	if len(src) > listenScriptMax {
		writeReply(conn, fmt.Sprintf("error: script is larger than %d bytes", listenScriptMax), "")
		return
	}
	if strings.TrimSpace(string(src)) == "" {
		writeReply(conn, "ok", s.text())
		return
	}
	steps, err := Parse(string(src))
	if err != nil {
		writeReply(conn, "error: "+err.Error(), s.text())
		return
	}
	for _, step := range steps {
		if err := s.alive(step); err != nil {
			writeReply(conn, "error: "+err.Error(), "")
			return
		}
		if err := s.do(step); err != nil {
			writeReply(conn, fmt.Sprintf("error: line %d (%s): %v", step.Line, step.Op, err), s.text())
			return
		}
		if step.Op == OpQuit {
			break
		}
	}
	if s.exited() {
		writeReply(conn, "ok", "")
		return
	}
	writeReply(conn, "ok", s.text())
}

// writeReply writes the status line and, when the frame is non-empty, the
// screen under it. One trailing newline keeps a client's line scanner simple.
func writeReply(conn net.Conn, status, screen string) {
	_ = conn.SetWriteDeadline(time.Now().Add(listenWriteLimit))
	if screen != "" && !strings.HasSuffix(screen, "\n") {
		screen += "\n"
	}
	_, _ = io.WriteString(conn, status+"\n"+screen)
}

// ListenAddr parses the optional address of `dmed --listen [addr]`: an
// argument is an address only when it is host:port with a numeric port (which
// is what keeps a Windows path like C:\dir from being mistaken for one). An
// empty return means the default loopback ephemeral bind.
func ListenAddr(arg string) string {
	if arg == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(arg)
	if err != nil {
		return ""
	}
	if port == "" {
		return ""
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return ""
		}
	}
	_ = host
	return arg
}
