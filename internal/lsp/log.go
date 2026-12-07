package lsp

import (
	"bufio"
	"io"
	"strconv"
	"strings"
	"sync"
)

// The server's own stderr is the only place a language server explains itself:
// a missing module cache, a workspace it refuses to load, a panic. The client
// used to inherit the editor's stderr (that is, /dev/null as far as a packaged
// binary is concerned), so a server that started and died left completions
// silently empty and nothing to read.
//
// The tail is bounded because a server can log without end and this is a TUI:
// the last lines are the ones that explain the exit, and the count of dropped
// ones rides the text so a cut log never reads as a complete one.
const (
	logMaxLines = 200
	logMaxBytes = 16 << 10
)

type stderrLog struct {
	mu      sync.Mutex
	lines   []string
	bytes   int
	dropped int
}

func (l *stderrLog) add(line string) {
	// Both the \n ReadString kept and the \r of a CRLF line: a stray carriage
	// return makes the terminal repaint the row from column zero, which paints
	// the line away instead of showing it.
	line = strings.TrimRight(line, "\r\n")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	l.bytes += len(line) + 1
	for len(l.lines) > 1 && (len(l.lines) > logMaxLines || l.bytes > logMaxBytes) {
		l.bytes -= len(l.lines[0]) + 1
		l.lines = l.lines[1:]
		l.dropped++
	}
}

// Text is the tail as the panels read it: no surrounding blank lines (a server
// usually opens with one and exits after another), and an explicit marker for
// the lines the ring dropped.
func (l *stderrLog) Text() string {
	l.mu.Lock()
	lines := append([]string(nil), l.lines...)
	dropped := l.dropped
	l.mu.Unlock()
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	var b strings.Builder
	if dropped > 0 {
		b.WriteString("… ")
		b.WriteString(strconv.Itoa(dropped))
		b.WriteString(" earlier line(s) dropped\n")
	}
	b.WriteString(strings.Join(lines, "\n"))
	return strings.TrimRight(b.String(), "\n")
}

// empty reports whether the server never wrote anything. A silent server is a
// different story from a loud one, and the panel says so instead of painting an
// empty box.
func (l *stderrLog) empty() bool { return l.Text() == "" }

// captureStderr reads the server's stderr until it closes. The reading is
// line-based on purpose: a server that logs a progress bar without newlines
// must not grow one unbounded line in memory.
func (c *Client) captureStderr(r io.Reader) {
	defer close(c.stderrDone)
	br := bufio.NewReaderSize(r, 4096)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			c.log.add(line)
		}
		if err != nil {
			return
		}
	}
}

// reap waits for the process and records how it ended. It runs after both
// readers hit EOF, because net/http's rule applies here too: Wait closes the
// pipes, so calling it while the reader is still draining truncates the very
// stderr this type exists to keep.
func (c *Client) reap() {
	<-c.stdoutDone
	<-c.stderrDone
	text := ""
	if c.cmd != nil {
		if err := c.cmd.Wait(); err != nil {
			text = err.Error()
		} else {
			text = "exit status 0"
		}
	}
	// A close the editor asked for is not news: the caller killed the server
	// on purpose (a respawn, a restart, a config change). A server that died on
	// its own keeps its own status even if a Close followed the death.
	if c.closing.Load() && c.closedLive.Load() {
		text = "closed"
	}
	c.exitMu.Lock()
	c.exitText = text
	c.exitMu.Unlock()
	if c.onExit != nil {
		c.onExit(text, c.log.Text())
	}
}

// Log is the server's stderr tail, trimmed. It is readable while the server
// runs — a wedged gopls says so on stderr long before it exits — and after it
// died, until the client is dropped.
func (c *Client) Log() string { return c.log.Text() }

// ExitText is how the server ended ("exit status 2", "signal: killed",
// "closed"), or "" while it is still running.
func (c *Client) ExitText() string {
	c.exitMu.Lock()
	defer c.exitMu.Unlock()
	return c.exitText
}
