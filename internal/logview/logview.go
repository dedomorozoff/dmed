// Package logview is the TUI-free streaming half of the structured-log
// viewer. It reads journalctl -o json output or a JSONL file through the same
// record decoder the table viewer uses, keeps a bounded ring of parsed rows,
// and answers snapshots filtered by level, field values and a substring.
//
// A table dump is read as data (columns, paging, sorting); a log is read as a
// stream (follow, filters, a tail ring). The two questions differ, but the
// JSONL decoder is one function in internal/tableview, not two parsers that
// drift apart. Nothing here imports the TUI or writes to the source.
package logview

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dmed/internal/debug"
	"dmed/internal/run"
)

const (
	// The run dock's bounds, not a second set of numbers. Dropped counts
	// records pushed off the head, not filtered-out rows.
	ringLines    = run.RingLines
	ringBytes    = run.RingBytes
	maxLineBytes = run.MaxLineBytes
	pollInterval = 400 * time.Millisecond
)

// Level orders severities from emergency to debug. LevelAny means the filter
// does not look at severity; lower numbers are more severe. journald's
// PRIORITY=0..7 maps to LevelEmergency..LevelDebug.
type Level int

// The zero value of Level is LevelAny, so a zero Filter asks for every row.
const (
	LevelAny Level = iota
	LevelEmergency
	LevelAlert
	LevelCritical
	LevelError
	LevelWarning
	LevelNotice
	LevelInfo
	LevelDebug
)

var levelNames = [...]string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

func (l Level) String() string {
	if l <= LevelAny || int(l) > len(levelNames) {
		return "any"
	}
	return levelNames[l-1]
}

// Record is one parsed log line. Fields keeps the journald keys (or the keys
// of a JSONL object), so a filter matches values the writer actually emitted
// rather than a regex over the painted line. Raw is always kept for rows a
// parser could not shape.
type Record struct {
	Raw     string
	Fields  map[string]string
	Level   Level
	Message string
	Source  string
	Time    string
	json    bool // a JSON object, not a -o short fallback
	short   bool // matched the journalctl -o short shape
}

// Filter is the question asked of the ring. Level is a maximum priority:
// LevelError shows errors and everything more severe, LevelDebug shows all.
// Fields is a comma-separated list of key=value pairs, all of which must
// match. Query is a case-insensitive substring over raw text or any value.
type Filter struct {
	Level  Level
	Fields string
	Query  string
}

type compiledFilter struct {
	level Level
	pairs [][2]string
	query string
}

func (f Filter) compile() compiledFilter {
	c := compiledFilter{level: f.Level, query: strings.ToLower(strings.TrimSpace(f.Query))}
	for _, pair := range strings.Split(f.Fields, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok || strings.TrimSpace(key) == "" {
			continue
		}
		c.pairs = append(c.pairs, [2]string{strings.TrimSpace(key), strings.TrimSpace(value)})
	}
	return c
}

func (c compiledFilter) match(r Record) bool {
	if c.level != LevelAny {
		if r.Level == LevelAny || r.Level > c.level {
			return false
		}
	}
	for _, pair := range c.pairs {
		if !strings.EqualFold(r.Fields[pair[0]], pair[1]) {
			return false
		}
	}
	if c.query == "" {
		return true
	}
	if strings.Contains(strings.ToLower(r.Raw), c.query) {
		return true
	}
	for _, v := range r.Fields {
		if strings.Contains(strings.ToLower(v), c.query) {
			return true
		}
	}
	return false
}

// Snapshot is what the panel paints. Rows are the records that pass the
// filter at this moment; changing the filter does not throw history away.
type Snapshot struct {
	Rows    []Record
	Dropped int
	Total   int
	Running bool
	Stopped bool
	Err     error
	Source  string
	Backend string
}

// Session owns the source and the ring. Start returns before the source has
// been drained; Updates is a one-slot wake like the run dock's, so a burst of
// lines collapses into one repaint.
type Session struct {
	mu      sync.Mutex
	buf     []Record
	head    int
	count   int
	bytes   int
	dropped int
	total   int
	view    []Record
	dirty   bool
	filter  Filter

	running  bool
	stopped  bool
	canceled bool
	err      error
	source   string
	backend  string
	sawJSON  bool

	update   chan struct{}
	done     chan struct{}
	cancel   chan struct{}
	stopOnce sync.Once
	doneOnce sync.Once
	cmd      *exec.Cmd
}

// StartReader drains r once. It is the TUI-free seam tests use to drive the
// same session the editor drives from a file or a journal command.
func StartReader(name string, r io.Reader) *Session {
	s := newSession(name)
	go debug.CapturePanicReport(func() {
		s.scan(r, true)
		s.finish(nil)
	})
	return s
}

// StartFile reads path, optionally following it as it grows. A truncated or
// rotated file is read again from the beginning rather than silently losing
// the new records.
func StartFile(path string, follow bool) (*Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	s := newSession(filepath.Base(path))
	go debug.CapturePanicReport(func() { s.readFile(f, follow) })
	return s, nil
}

// StartJournal asks journalctl for structured output. An engine that answers
// with plain -o short lines is parsed as short records rather than reported
// as a failure; Backend says which shape arrived.
func StartJournal(follow bool) (*Session, error) {
	args := []string{"-o", "json", "--no-pager"}
	if follow {
		args = append(args, "-f")
	}
	cmd := exec.Command("journalctl", args...)
	cmd.Stderr = io.Discard
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := newSession("journalctl")
	s.cmd = cmd
	go debug.CapturePanicReport(func() {
		s.scan(out, true)
		err := cmd.Wait()
		s.finish(err)
	})
	return s, nil
}

func newSession(source string) *Session {
	return &Session{
		running: true,
		source:  source,
		update:  make(chan struct{}, 1),
		done:    make(chan struct{}),
		cancel:  make(chan struct{}),
	}
}

func (s *Session) Updates() <-chan struct{} { return s.update }

// Done closes when a one-shot source reached EOF, a follow session was
// stopped, or the journal process exited.
func (s *Session) Done() <-chan struct{} { return s.done }

// Snapshot returns a fresh slice: the caller may keep or re-slice it without
// holding the session lock.
func (s *Session) Snapshot(f Filter) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirty || s.filter != f {
		s.filter = f
		c := f.compile()
		s.view = make([]Record, 0, s.count)
		for _, r := range s.records() {
			if c.match(r) {
				s.view = append(s.view, r)
			}
		}
		s.dirty = false
	}
	return Snapshot{
		Rows:    append([]Record(nil), s.view...),
		Dropped: s.dropped,
		Total:   s.total,
		Running: s.running,
		Stopped: s.stopped,
		Err:     s.err,
		Source:  s.source,
		Backend: s.backend,
	}
}

// Stop ends a follow session. Safe to call twice and safe after the source
// finished. A journal process is killed rather than left streaming.
func (s *Session) Stop() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.canceled = true
		s.mu.Unlock()
		close(s.cancel)
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	})
}

func (s *Session) readFile(f *os.File, follow bool) {
	// One owner for the descriptor in both branches: a one-shot source used to
	// return before the follow loop's Close, leaving the file open until exit.
	defer f.Close()
	// A trailing line without a newline is kept in the file, not pushed on
	// every poll: in follow mode it may still be growing.
	if err := s.scanFile(f, !follow); err != nil {
		s.finish(err)
		return
	}
	if !follow {
		s.finish(nil)
		return
	}
	tick := time.NewTicker(pollInterval)
	defer tick.Stop()
	for {
		select {
		case <-s.cancel:
			s.finish(nil)
			return
		case <-tick.C:
			st, err := f.Stat()
			if err != nil {
				s.finish(err)
				return
			}
			off, err := f.Seek(0, io.SeekCurrent)
			if err != nil {
				s.finish(err)
				return
			}
			if st.Size() < off {
				// Rotation or truncation: the bytes at this offset now
				// belong to a different file, so start over.
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					s.finish(err)
					return
				}
			}
			if err := s.scanFile(f, false); err != nil {
				s.finish(err)
				return
			}
		}
	}
}

// scanFile rewinds an unterminated tail so the next poll can read the whole
// line once the writer finished it.
func (s *Session) scanFile(f *os.File, emitPartial bool) error {
	partial := s.scan(f, emitPartial)
	if partial > 0 {
		if _, err := f.Seek(-int64(partial), io.SeekCurrent); err != nil {
			return err
		}
	}
	return nil
}

// scan pushes complete lines and returns the byte length of a trailing line
// that was withheld. A line longer than maxLineBytes is truncated instead of
// aborting the stream — one enormous record must not end a follow session.
func (s *Session) scan(r io.Reader, emitPartial bool) int {
	partial, err := scanLines(r, emitPartial, s.push)
	if err != nil && !errors.Is(err, io.EOF) {
		s.setErr(err)
	}
	return partial
}

func scanLines(r io.Reader, emitPartial bool, push func(string)) (int, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	line := make([]byte, 0, 1024)
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		overflow := err == bufio.ErrBufferFull || len(line) >= maxLineBytes
		if overflow {
			// Drop the rest of this physical line without growing the buffer.
			for err == bufio.ErrBufferFull {
				_, err = br.ReadSlice('\n')
			}
		}
		if !overflow && err != nil && err != io.EOF {
			return 0, err
		}
		if err == nil || err == io.EOF || overflow {
			text := string(line)
			hadNL := strings.HasSuffix(text, "\n")
			if trimmed := strings.TrimRight(text, "\r\n"); trimmed != "" && (emitPartial || hadNL || overflow) {
				push(trimmed)
			}
			partial := 0
			if err == io.EOF && !hadNL && !overflow && !emitPartial {
				partial = len(line)
			}
			line = line[:0]
			if partial > 0 {
				return partial, nil
			}
			if err == io.EOF {
				return 0, nil
			}
		}
	}
}

func (s *Session) push(raw string) {
	rec := Parse(raw)
	s.mu.Lock()
	s.ringPush(rec)
	// The backend names the shape that actually arrived. A -o json stream
	// that emits malformed objects is "raw", not "short"; claiming short here
	// would hide the fact that the journal answered something unexpected.
	switch {
	case rec.json:
		s.sawJSON = true
		s.backend = "json"
	case rec.short && !s.sawJSON && s.backend == "":
		s.backend = "short"
	case s.backend == "":
		s.backend = "raw"
	}
	s.dirty = true
	s.mu.Unlock()
	s.signal()
}

func (s *Session) ringPush(rec Record) {
	if len(rec.Raw) > maxLineBytes {
		rec.Raw = rec.Raw[:maxLineBytes] + ":"
	}
	if s.buf == nil {
		s.buf = make([]Record, ringLines)
	}
	for s.count > 0 && (s.count >= ringLines || s.bytes+len(rec.Raw) > ringBytes) {
		s.bytes -= len(s.buf[s.head].Raw)
		s.buf[s.head] = Record{}
		s.head = (s.head + 1) % ringLines
		s.count--
		s.dropped++
	}
	s.buf[(s.head+s.count)%ringLines] = rec
	s.count++
	s.bytes += len(rec.Raw)
	s.total++
}

func (s *Session) records() []Record {
	out := make([]Record, 0, s.count)
	for i := 0; i < s.count; i++ {
		out = append(out, s.buf[(s.head+i)%ringLines])
	}
	return out
}

func (s *Session) setErr(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
}

func (s *Session) finish(err error) {
	s.mu.Lock()
	s.running = false
	// A Stop kills journalctl; the resulting "signal: killed" is the human's
	// decision, not a failure of the source.
	if err != nil && !errors.Is(err, io.EOF) && s.err == nil && !s.canceled {
		s.err = err
	}
	s.stopped = s.canceled
	s.mu.Unlock()
	s.signal()
	s.doneOnce.Do(func() { close(s.done) })
}

func (s *Session) signal() {
	select {
	case s.update <- struct{}{}:
	default:
	}
}
