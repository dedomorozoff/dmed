package execscript

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/hinshun/vt10x"

	"dmed/internal/debug"
	"dmed/internal/keyseq"
	"dmed/internal/ptyterm"
)

// Timings. They are constants rather than options because a script that needs
// a different wait has `sleep` and `wait-for` for exactly that: a knob here
// would be a second, invisible way to say the same thing.
const (
	pollEvery  = 20 * time.Millisecond
	quiet      = 180 * time.Millisecond // a frame must hold still this long
	readyLimit = 25 * time.Second       // startup: plugins, session, chroma
	stepLimit  = 5 * time.Second        // a frame that never settles is an error
	textLimit  = 15 * time.Second       // wait-for
	paletteLim = 3 * time.Second        // exec: the list must show the title
	escPause   = 350 * time.Millisecond // a lone ESC needs the terminal to commit it
	exitLimit  = 3 * time.Second        // Ctrl+Q
	killLimit  = 2 * time.Second
)

// Options describes the editor a script drives.
type Options struct {
	Binary string    // the dmed to run; empty is this executable
	Args   []string  // editor arguments: a file, a directory, nothing
	Dir    string    // working directory; empty is the caller's
	Env    []string  // extra KEY=value entries over the inherited environment
	Cols   int       // window columns; 0 is 120
	Rows   int       // window rows; 0 is 30
	Out    io.Writer // where `screenshot -` and notes go; nil is os.Stdout
	Err    io.Writer // where a note about a forced close goes; nil is os.Stderr
}

// Run drives one editor through the steps and returns when the editor is gone.
// A step that cannot be performed stops the script: the remaining steps were
// written against a screen that does not exist, so running them would report
// the wrong failure.
func Run(steps []Step, o Options) error {
	if len(steps) == 0 {
		return fmt.Errorf("the script has no steps")
	}
	if err := normalizeOptions(&o); err != nil {
		return err
	}
	s, err := startSession(o)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if err := s.alive(step); err != nil {
			_ = s.term.Close()
			return err
		}
		if err := s.do(step); err != nil {
			// The frame is read before the pty is closed: a close lets the
			// editor leave the alternate screen, and the screen this error
			// is about would be gone.
			frame := block(s.screen())
			_ = s.term.Close()
			return fmt.Errorf("line %d (%s): %w\n%s", step.Line, step.Op, err, frame)
		}
		if step.Op == OpQuit {
			return nil
		}
	}
	return s.quit()
}

// normalizeOptions fills the defaults a scripted session needs: the binary to
// run, the output writers and the window size.
func normalizeOptions(o *Options) error {
	if o.Binary == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("find the dmed binary: %w", err)
		}
		o.Binary = exe
	}
	if o.Out == nil {
		o.Out = os.Stdout
	}
	if o.Err == nil {
		o.Err = os.Stderr
	}
	if o.Cols <= 0 {
		o.Cols = 120
	}
	if o.Rows <= 0 {
		o.Rows = 30
	}
	return nil
}

// startSession spawns the editor in a pty, starts the reader and the waiter,
// and waits for its first settled frame. Both --exec and --listen share it: the
// only difference between the two is who decides the next step.
func startSession(o Options) (*session, error) {
	term, err := ptyterm.Start(ptyterm.Options{
		Command: o.Binary, Args: o.Args, Dir: o.Dir, Env: o.Env,
		Width: o.Cols, Height: o.Rows,
	})
	if err != nil {
		return nil, fmt.Errorf("start dmed in a pty: %w", err)
	}
	s := &session{
		term:   term,
		vt:     vt10x.New(vt10x.WithSize(o.Cols, o.Rows)),
		out:    o.Out,
		errOut: o.Err,
		done:   make(chan struct{}),
	}
	go debug.CapturePanicReport(s.read)
	go debug.CapturePanicReport(s.wait)
	if err := s.waitReady(); err != nil {
		_ = term.Close()
		return nil, err
	}
	return s, nil
}

// session is one editor in a pty with a virtual screen beside it.
type session struct {
	term   *ptyterm.Terminal
	vt     vt10x.Terminal
	out    io.Writer
	errOut io.Writer

	mu       sync.Mutex
	lastByte time.Time
	lastSent time.Time
	// screenMu guards the virtual screen: the reader writes child output into
	// it from its own goroutine while the driver reads frames to decide the
	// next step. Both --exec and --listen share that shape.
	screenMu sync.Mutex

	// win32 follows the input mode the editor asked its terminal for. dmed
	// switches it on at startup, so from the first frame most chords travel as
	// key records rather than as escape sequences. Both halves live under mu:
	// the reader owns the mode and the keystroke path only reads it.
	win32  keyseq.Win32Input
	record bool

	done    chan struct{} // closed when the editor exits
	exitErr error         // set before done is closed
}

func (s *session) read() {
	buf := make([]byte, 32*1024)
	for {
		n, err := s.term.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.lastByte = time.Now()
			s.win32.Scan(buf[:n])
			s.record = s.win32.Enabled()
			s.mu.Unlock()
			s.screenMu.Lock()
			_, _ = s.vt.Write(buf[:n])
			s.screenMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *session) wait() {
	s.exitErr = s.term.Wait()
	close(s.done)
}

// exited reports whether the editor process is gone.
func (s *session) exited() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// screen is the painted frame, rows right-trimmed and trailing blank rows
// dropped: lipgloss pads a style to the full width, and the padding is not
// content.
func (s *session) screen() []string {
	s.screenMu.Lock()
	frame := s.vt.String()
	s.screenMu.Unlock()
	lines := strings.Split(frame, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (s *session) text() string { return strings.Join(s.screen(), "\n") }

// waitReady waits for the editor's first frame and for it to stop repainting.
// The startup sequence paints a few times (the title, the session, the syntax
// pass), and a keystroke written before the console input exists is dropped —
// the same two facts the pty harness is built around.
func (s *session) waitReady() error {
	deadline := time.Now().Add(readyLimit)
	for {
		s.mu.Lock()
		got := !s.lastByte.IsZero()
		s.mu.Unlock()
		if got {
			break
		}
		if s.exited() {
			return fmt.Errorf("dmed exited before painting its first frame: %v", s.exitErr)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("dmed painted nothing within %v", readyLimit)
		}
		time.Sleep(pollEvery)
	}
	if err := s.settle(readyLimit); err != nil && !s.exited() {
		return fmt.Errorf("the editor never settled after startup: %w", err)
	}
	return nil
}

// settle waits until the screen has held still for quiet.
func (s *session) settle(limit time.Duration) error {
	deadline := time.Now().Add(limit)
	prev := ""
	stable := time.Now()
	for {
		cur := s.text()
		if cur != prev {
			prev, stable = cur, time.Now()
		}
		s.mu.Lock()
		last, sent := s.lastByte, s.lastSent
		s.mu.Unlock()
		if time.Since(stable) >= quiet && time.Since(last) >= quiet && time.Since(sent) >= quiet {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the screen kept changing for %v", limit)
		}
		time.Sleep(pollEvery)
	}
}

func (s *session) alive(step Step) error {
	if s.exited() {
		return fmt.Errorf("dmed exited before line %d (%s): %v\n%s", step.Line, step.Op, s.exitErr, block(s.screen()))
	}
	return nil
}

func (s *session) do(step Step) error {
	switch step.Op {
	case OpKey:
		return s.press(step.Arg)
	case OpType:
		return s.write(step.Arg)
	case OpExec:
		return s.palette(step.Arg)
	case OpWaitFor:
		return s.waitFor(step.Arg, textLimit)
	case OpScreenshot:
		return s.shot(step.Arg)
	case OpSleep:
		d, err := time.ParseDuration(step.Arg)
		if err != nil {
			return err
		}
		time.Sleep(d)
		return nil
	case OpQuit:
		return s.quit()
	default:
		return fmt.Errorf("unknown step %q", step.Op)
	}
}

func (s *session) write(text string) error {
	s.markSent()
	if _, err := s.term.Write([]byte(text)); err != nil {
		return fmt.Errorf("write to the editor: %w", err)
	}
	return s.settle(stepLimit)
}

func (s *session) press(chord string) error {
	s.mu.Lock()
	record := s.record
	s.mu.Unlock()
	b, ok := keyseq.EncodeFor(chord, ptyterm.InterpretsInput && record)
	if !ok {
		return fmt.Errorf("%q has no terminal encoding", chord)
	}
	s.markSent()
	if _, err := s.term.Write(b); err != nil {
		return fmt.Errorf("press %q: %w", chord, err)
	}
	// A lone ESC is the start of an escape sequence: a terminal that receives
	// the next byte immediately reads the two as one unrecognised sequence and
	// loses both. That is the same fact that makes alt chords undrivable from a
	// pty, and it bites here whenever a script closes a popup and then opens
	// the palette. A pause lets the terminal commit the Escape as a key.
	if chord == "esc" {
		time.Sleep(escPause)
	}
	return s.settle(stepLimit)
}

func (s *session) markSent() {
	s.mu.Lock()
	s.lastSent = time.Now()
	s.mu.Unlock()
}

// palette runs a command by title: Esc, Ctrl+P, the title, Enter. The palette
// ranks a title hit above a description hit, so an exact title is the first
// row.
//
// The Esc is not politeness: a completion popup opened by the typing before
// this step owns the keyboard, and Ctrl+P inside it moves the popup's selection
// instead of opening the palette — the title would then be typed into the
// buffer. Esc returns the keyboard to the text pane; the wait below proves the
// palette actually opened rather than trusting that it did.
//
// Before pressing Enter it checks that the list actually shows the title: with
// an empty list Enter does nothing, and a script that believed otherwise would
// report success for a command that never ran. The prompt row holds the query
// too, so one occurrence is the typing and two is the typing plus a row.
func (s *session) palette(title string) error {
	if err := s.press("esc"); err != nil {
		return err
	}
	if err := s.press("ctrl+p"); err != nil {
		return err
	}
	if err := s.waitForRowPrefix(" >", paletteLim); err != nil {
		return fmt.Errorf("the palette did not open (a panel may own the keyboard): %w", err)
	}
	if err := s.write(title); err != nil {
		return err
	}
	deadline := time.Now().Add(paletteLim)
	for strings.Count(s.text(), title) < 2 {
		if s.exited() {
			return fmt.Errorf("dmed exited while the palette was open: %v", s.exitErr)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no palette command lists %q", title)
		}
		time.Sleep(pollEvery)
	}
	return s.press("enter")
}

// waitForRowPrefix waits for a painted row that starts with prefix. The palette
// prompt is such a row, and it is the only thing on the screen that says the
// palette is open — a text field somewhere else would not. The prefix is " >"
// rather than " > ": rows are right-trimmed, and an empty query leaves the
// prompt with nothing after it.
func (s *session) waitForRowPrefix(prefix string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		for _, row := range s.screen() {
			if strings.HasPrefix(row, prefix) {
				return nil
			}
		}
		if s.exited() {
			return fmt.Errorf("dmed exited: %v", s.exitErr)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no row started with %q within %v", prefix, limit)
		}
		time.Sleep(pollEvery)
	}
}

func (s *session) waitFor(want string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		if strings.Contains(s.text(), want) {
			return s.settle(stepLimit)
		}
		if s.exited() {
			return fmt.Errorf("dmed exited while waiting for %q: %v", want, s.exitErr)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the screen never showed %q within %v", want, limit)
		}
		time.Sleep(pollEvery)
	}
}

func (s *session) shot(path string) error {
	frame := s.text()
	if frame != "" && !strings.HasSuffix(frame, "\n") {
		frame += "\n"
	}
	if path == "-" {
		_, err := io.WriteString(s.out, frame)
		return err
	}
	if err := os.WriteFile(path, []byte(frame), 0o644); err != nil {
		return fmt.Errorf("write screenshot %s: %w", path, err)
	}
	return nil
}

// quit presses Ctrl+Q and waits for the editor to go. A buffer left dirty
// makes the editor ask before quitting — a human decision this driver cannot
// make — so after the wait the pty is closed and the fact is reported instead
// of hanging.
func (s *session) quit() error {
	// The script may have quit the editor itself (a palette command); a write
	// into a closed pty would then turn a finished run into an error.
	if s.exited() {
		return nil
	}
	b, ok := keyseq.Encode("ctrl+q")
	if !ok {
		return fmt.Errorf("ctrl+q has no terminal encoding")
	}
	if _, err := s.term.Write(b); err != nil {
		return fmt.Errorf("press ctrl+q: %w", err)
	}
	deadline := time.Now().Add(exitLimit)
	for !s.exited() {
		if time.Now().After(deadline) {
			_ = s.term.Close()
			fmt.Fprintf(s.errOut, "dmed --exec: the editor was still running at the end of the script and was closed (unsaved changes? save first)\n")
			select {
			case <-s.done:
			case <-time.After(killLimit):
			}
			return nil
		}
		time.Sleep(pollEvery)
	}
	return nil
}

// block indents a screen under an error so the message carries the frame the
// step was written against.
func block(rows []string) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString("    ")
		b.WriteString(r)
		b.WriteString("\n")
	}
	return b.String()
}
