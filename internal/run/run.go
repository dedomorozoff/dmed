// Package run holds the tasks the human runs from the editor: the command a
// project offers ("test", "build"), a process that streams its output, and the
// file:line:col locations that output names.
//
// It is deliberately TUI-free, like internal/todo: the editor owns the panel,
// this package owns the process and the text. Nothing here reaches the network
// or the model — a [run] command is the user's own, the same trust as typing
// it into the terminal.
package run

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"dmed/internal/debug"
)

// Limits keep a runaway command from growing the editor's memory. The ring is
// what the dock shows; the counter of dropped lines rides the snapshot so the
// header can say "2 000+ lines" instead of lying about the tail.
const (
	ringLines    = 2000
	ringBytes    = 1 << 20
	maxLineBytes = 64 * 1024
)

// Exported bounds for the other bounded stream in the editor (internal/logview).
// They are aliases, not a second set of numbers: "the run dock's bound" in the
// roadmap is the same limit both panels must enforce.
const (
	RingLines    = ringLines
	RingBytes    = ringBytes
	MaxLineBytes = maxLineBytes
)

// Task is one run configuration: a name the user picks, the shell command, and
// where the suggestion came from ("config", "go.mod", ...).
type Task struct {
	Name    string
	Command string
	Source  string
}

// Snapshot is the state of a session at one moment: the ring of output, what
// was dropped off its top, and the result once the process is gone. The UI
// re-reads it on every wake instead of holding the lines itself, so a burst of
// output cannot block the shell.
type Snapshot struct {
	Task    Task
	Lines   []string
	Dropped int
	Running bool
	Stopped bool
	Exit    int
	Err     error
	Took    time.Duration
	Started time.Time
	// Tests is what the output said about a test run (ParseTests), derived once
	// when the task finishes: the dock header reports the counts, and the
	// failed names are what a rerun can be narrowed to. Zero for a task that
	// never printed a result line.
	Tests TestRun
}

// Session is one running task. Start returns before the command finishes; the
// caller watches Updates (coalesced) or Done (closed at the end) and reads
// Snapshot for the output.
type Session struct {
	task   Task
	update chan struct{}
	done   chan struct{}

	mu      sync.Mutex
	ring    ring
	running bool
	stopped bool
	exit    int
	err     error
	started time.Time
	took    time.Duration
	cmd     *exec.Cmd
	// tests is the parsed test summary, computed once when the task finishes:
	// the dock asks for a snapshot on every frame, and re-parsing the ring on
	// each of them would be the slow way to answer a question whose answer
	// cannot change after the exit.
	tests  TestRun
	parsed bool
}

// ShellArgs returns the executable and arguments that run a command line the
// same way Start does. A checker that must not stream output can use it
// without re-implementing the Unix/Windows shell split.
func ShellArgs(command string) (string, []string) {
	cmd := shellCommand(command)
	if len(cmd.Args) == 0 {
		return cmd.Path, nil
	}
	return cmd.Path, cmd.Args[1:]
}

// Start launches task in dir. The shell is the platform's (sh -c on Unix,
// cmd /c on Windows), the same split the model's RUN tool uses. An empty
// command is refused here rather than handed to the shell.
func Start(dir string, task Task) (*Session, error) {
	if strings.TrimSpace(task.Command) == "" {
		return nil, errEmptyCommand
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd := shellCommand(task.Command)
	cmd.Dir = dir
	cmd.Stdout = pw
	cmd.Stderr = pw
	configureProcess(cmd)
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return nil, err
	}
	// The child holds its own copy of the write end; ours must close or the
	// scanner never sees EOF, even after the command exits.
	_ = pw.Close()

	s := &Session{
		task:    task,
		update:  make(chan struct{}, 1),
		done:    make(chan struct{}),
		running: true,
		exit:    -1,
		started: time.Now(),
		cmd:     cmd,
	}
	s.signal()
	go debug.CapturePanicReport(func() { s.pump(pr) })
	return s, nil
}

// Updates is a one-slot wake channel: a burst of lines collapses into one
// receive, and the reader re-reads Snapshot. It never blocks the writer.
func (s *Session) Updates() <-chan struct{} { return s.update }

// Done is closed when the process has exited and the final snapshot is ready.
func (s *Session) Done() <-chan struct{} { return s.done }

// Snapshot returns a copy of the session's state. The lines slice is fresh, so
// the caller may keep or re-slice it without holding the lock.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running && !s.parsed {
		s.tests = ParseTests(s.ring.snapshot())
		s.parsed = true
	}
	return Snapshot{
		Task:    s.task,
		Lines:   s.ring.snapshot(),
		Dropped: s.ring.dropped,
		Running: s.running,
		Stopped: s.stopped,
		Exit:    s.exit,
		Err:     s.err,
		Took:    s.took,
		Started: s.started,
		Tests:   s.tests,
	}
}

// Stop kills the process tree. It is safe to call twice and safe after the
// command has already finished (it becomes a no-op).
func (s *Session) Stop() {
	s.mu.Lock()
	if !s.running || s.cmd == nil {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	cmd := s.cmd
	s.mu.Unlock()
	killProcessTree(cmd)
}

// pump drains the pipe and then reaps the process. Reading to EOF first is what
// makes Wait safe: the child closes its write end on exit, the scanner returns,
// and only then does Wait collect the exit code.
func (s *Session) pump(r *os.File) {
	defer r.Close()
	s.scan(r)
	err := s.cmd.Wait()

	s.mu.Lock()
	s.running = false
	if s.cmd.ProcessState != nil {
		s.exit = s.cmd.ProcessState.ExitCode()
	}
	s.err = err
	s.took = time.Since(s.started)
	s.mu.Unlock()

	s.signal()
	close(s.done)
}

// scan turns the byte stream into lines, capping one line at maxLineBytes so a
// program that never prints a newline cannot exhaust memory. An over-long line
// is emitted truncated and the rest of it is skipped up to the next newline.
func (s *Session) scan(r io.Reader) {
	br := bufio.NewReaderSize(r, 32*1024)
	var line []byte
	overflow := false
	for {
		frag, err := br.ReadSlice('\n')
		if len(frag) > 0 && !overflow {
			if len(line)+len(frag) > maxLineBytes {
				line = append(line, frag[:maxLineBytes-len(line)]...)
				overflow = true
			} else {
				line = append(line, frag...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if len(line) > 0 || overflow {
			text := string(line)
			text = strings.TrimRight(text, "\r\n")
			if overflow {
				text += " …"
			}
			s.push(text)
		}
		line = line[:0]
		overflow = false
		if err != nil {
			return
		}
	}
}

// push appends one line and wakes the UI without blocking. The wake is
// coalesced on purpose: a test that prints a thousand lines per second must not
// schedule a thousand frames.
func (s *Session) push(line string) {
	s.mu.Lock()
	s.ring.push(line)
	s.mu.Unlock()
	s.signal()
}

func (s *Session) signal() {
	select {
	case s.update <- struct{}{}:
	default:
	}
}

// ring is a fixed-size circular buffer of output lines, bounded by both count
// and bytes. Dropping always happens at the front: the reader cares about the
// tail, and the dropped counter says how much of the head is gone.
type ring struct {
	buf     []string
	head    int
	count   int
	bytes   int
	dropped int
}

func (r *ring) push(line string) {
	if len(line) > maxLineBytes {
		line = line[:maxLineBytes] + " …"
	}
	if r.buf == nil {
		r.buf = make([]string, ringLines)
	}
	for r.count > 0 && (r.count >= ringLines || r.bytes+len(line) > ringBytes) {
		r.bytes -= len(r.buf[r.head])
		r.buf[r.head] = ""
		r.head = (r.head + 1) % ringLines
		r.count--
		r.dropped++
	}
	r.buf[(r.head+r.count)%ringLines] = line
	r.count++
	r.bytes += len(line)
}

func (r *ring) snapshot() []string {
	out := make([]string, r.count)
	for i := 0; i < r.count; i++ {
		out[i] = r.buf[(r.head+i)%ringLines]
	}
	return out
}

// errEmptyCommand is refused in Start rather than left to the shell: an empty
// task is a configuration mistake, and "sh: : command not found" hides it.
var errEmptyCommand = errors.New("run: empty command")
