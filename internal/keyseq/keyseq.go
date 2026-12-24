// Package keyseq turns a dmed binding name ("ctrl+s", "enter", "alt+t") into
// the bytes a terminal sends for that chord.
//
// It is the inverse of internal/editor's keyOf, which reads a terminal's bytes
// back into the one name a binding is matched on. The two live apart on
// purpose: keyOf needs the TUI's message shapes, while this needs nothing but
// a string, so the scripted driver (dmed --exec) and the pty harness in
// tests/tui can share one table instead of each spelling out forty entries.
//
// Unknown names are refused rather than guessed at. A silently wrong byte
// string would make a script pass for the wrong reason — the same failure the
// key resolver refuses a `[keys]` line for.
package keyseq

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

// static holds the chords that are one fixed byte sequence. Control bytes and
// static escape sequences are the encodings every terminal agrees on, which is
// why the pty scenarios are built from them; the f-keys are here because a
// scripted driver is the one caller a pty cannot fake them for.
var static = map[string]string{
	"enter":     "\r",
	"return":    "\r",
	"esc":       "\x1b",
	"tab":       "\t",
	"shift+tab": "\x1b[Z",
	"backspace": "\x7f",
	"delete":    "\x1b[3~",
	"insert":    "\x1b[2~",
	"space":     " ",

	"up":    "\x1b[A",
	"down":  "\x1b[B",
	"right": "\x1b[C",
	"left":  "\x1b[D",
	"home":  "\x1b[H",
	"end":   "\x1b[F",

	"pgup":   "\x1b[5~",
	"pgdown": "\x1b[6~",

	"shift+up":    "\x1b[1;2A",
	"shift+down":  "\x1b[1;2B",
	"shift+left":  "\x1b[1;2D",
	"shift+right": "\x1b[1;2C",
	"ctrl+up":     "\x1b[1;5A",
	"ctrl+down":   "\x1b[1;5B",
	"ctrl+left":   "\x1b[1;5D",
	"ctrl+right":  "\x1b[1;5C",

	// xterm's function-key encodings. A native Windows console translates
	// these back into key records through ConPTY's VT input parser; the
	// sequence is what a terminal sends, and that is what this package
	// promises.
	"f1": "\x1bOP", "f2": "\x1bOQ", "f3": "\x1bOR", "f4": "\x1bOS",
	"f5": "\x1b[15~", "f6": "\x1b[17~", "f7": "\x1b[18~", "f8": "\x1b[19~",
	"f9": "\x1b[20~", "f10": "\x1b[21~", "f11": "\x1b[23~", "f12": "\x1b[24~",
}

// aliases spell the same key twice. The editor's tables use the short forms;
// a script written by hand reaches for the long ones.
var aliases = map[string]string{
	"pageup":   "pgup",
	"pagedown": "pgdown",
	"escape":   "esc",
	"return":   "enter",
	"del":      "delete",
	"ins":      "insert",
}

// record is one key as the Win32 console names it: a virtual-key code and a
// scan code. A pty whose program switched on win32 input mode (private mode
// 9001) takes these instead of escape sequences — see EncodeFor.
type record struct {
	vk, sc uint16
}

const (
	vkBack   = 0x08
	vkTab    = 0x09
	vkReturn = 0x0D
	vkEscape = 0x1B
	vkPrior  = 0x21
	vkNext   = 0x22
	vkEnd    = 0x23
	vkHome   = 0x24
	vkLeft   = 0x25
	vkUp     = 0x26
	vkRight  = 0x27
	vkDown   = 0x28
	vkInsert = 0x2D
	vkDelete = 0x2E
	vkF1     = 0x70
)

// sc* are the Set 1 scan codes that go with those keys. A scanner reads the
// virtual key; the scan code is what a console app compares against when it
// wants the physical key, so it is filled in rather than left zero.
var records = map[string]record{
	"esc":       {vkEscape, 0x01},
	"enter":     {vkReturn, 0x1C},
	"tab":       {vkTab, 0x0F},
	"backspace": {vkBack, 0x0E},
	"space":     {0x20, 0x39},

	"up":    {vkUp, 0x48},
	"down":  {vkDown, 0x50},
	"left":  {vkLeft, 0x4B},
	"right": {vkRight, 0x4D},
	"home":  {vkHome, 0x47},
	"end":   {vkEnd, 0x4F},

	"pgup":   {vkPrior, 0x49},
	"pgdown": {vkNext, 0x51},
	"insert": {vkInsert, 0x52},
	"delete": {vkDelete, 0x53},

	"f1":  {vkF1 + 0, 0x3B},
	"f2":  {vkF1 + 1, 0x3C},
	"f3":  {vkF1 + 2, 0x3D},
	"f4":  {vkF1 + 3, 0x3E},
	"f5":  {vkF1 + 4, 0x3F},
	"f6":  {vkF1 + 5, 0x40},
	"f7":  {vkF1 + 6, 0x41},
	"f8":  {vkF1 + 7, 0x42},
	"f9":  {vkF1 + 8, 0x43},
	"f10": {vkF1 + 9, 0x44},
	"f11": {vkF1 + 10, 0x57},
	"f12": {vkF1 + 11, 0x58},
}

// control-state bits of a Win32 KEY_EVENT_RECORD.
const (
	csLeftCtrl = 0x0008
	csShift    = 0x0010
)

// Encode returns the bytes for one chord name, or false when the chord has no
// terminal encoding. Three-modifier combinations and arbitrary unicode keys
// are refused: no encoding exists, and inventing one would be a lie.
func Encode(name string) ([]byte, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if alias, ok := aliases[name]; ok {
		name = alias
	}
	if s, ok := static[name]; ok {
		return []byte(s), true
	}
	if name == "ctrl+space" {
		// The editor names NUL ctrl+space; completion is the only consumer.
		return []byte{0}, true
	}
	if rest, ok := strings.CutPrefix(name, "ctrl+"); ok && len(rest) == 1 {
		c := rest[0]
		if c >= 'a' && c <= 'z' {
			return []byte{c - 'a' + 1}, true
		}
		if c >= 'A' && c <= 'Z' {
			// Ctrl+A..Ctrl+Z share one control byte with their lowercase
			// spelling; a terminal cannot tell them apart either.
			return []byte{c - 'A' + 1}, true
		}
		return nil, false
	}
	if rest, ok := strings.CutPrefix(name, "alt+"); ok {
		r := []rune(rest)
		if len(r) == 1 && r[0] >= 0x20 && r[0] < 0x7f {
			return []byte("\x1b" + rest), true
		}
		return nil, false
	}
	return nil, false
}

// Names returns every fixed chord name Encode accepts, sorted: the named keys
// of the static table, their aliases and ctrl+space. The two open families —
// ctrl+a..ctrl+z and alt+<one printable ASCII character> — are described by
// the help text that prints this list rather than enumerated.
//
// It exists so the scripted driver's help lists the chords the encoder really
// takes instead of a hand-kept copy that drifts the first time a key is added.
func Names() []string {
	seen := make(map[string]bool, len(static)+len(aliases)+1)
	for name := range static {
		seen[name] = true
	}
	for name := range aliases {
		seen[name] = true
	}
	seen["ctrl+space"] = true
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// EncodeFor is Encode as a *terminal* has to answer, not as a keyboard does.
// Once the program under the pty switches on win32 input mode (private mode
// 9001 — dmed does it at startup for double-Shift), the terminal is supposed to
// send key records instead of escape sequences. Keep writing \x1b[B into such a
// pty and every arrow arrives as an Escape press followed by the literal text
// "[B", which is typed straight into the buffer.
//
// Chords that encode to a single byte need no record: a terminal sends that
// byte in either mode, which is why a pty scenario can keep pressing ctrl+q,
// Enter or Esc. The mode only changes how a *sequence* is spelled.
func EncodeFor(name string, win32 bool) ([]byte, bool) {
	plain, ok := Encode(name)
	if !ok || !win32 {
		return plain, ok
	}
	if len(plain) < 2 || plain[0] != 0x1b {
		return plain, true
	}
	if b, ok := recordFor(name); ok {
		return b, true
	}
	return plain, true
}

// recordFor encodes a chord as one `CSI Vk;Sc;Uc;Kd;Cs;Rc _` win32 input
// record, the shape Windows Terminal writes for a key press.
func recordFor(name string) ([]byte, bool) {
	ctrl, shift := false, false
	base := name
	for {
		switch {
		case strings.HasPrefix(base, "ctrl+"):
			ctrl, base = true, strings.TrimPrefix(base, "ctrl+")
		case strings.HasPrefix(base, "shift+"):
			shift, base = true, strings.TrimPrefix(base, "shift+")
		default:
			r, ok := records[base]
			if !ok {
				return nil, false
			}
			cs := 0
			if ctrl {
				cs |= csLeftCtrl
			}
			if shift {
				cs |= csShift
			}
			// Uc is the character the key would type; a functional key has
			// none, and 0 is what a console reports for it.
			return []byte(fmt.Sprintf("\x1b[%d;%d;0;1;%d;1_", r.vk, r.sc, cs)), true
		}
	}
}

// Win32Input follows the input mode the program under the pty has asked for.
// A driver of a real terminal has to: the request is made on the program's
// output, and everything the driver writes afterwards must match it.
type Win32Input struct {
	tail []byte
	on   bool
}

var (
	setWin32   = []byte("\x1b[?9001h")
	resetWin32 = []byte("\x1b[?9001l")
)

// Scan reads a chunk of the program's output and notes the last mode 9001
// request in it. Sequences split across two reads are handled by keeping the
// tail of the previous chunk.
func (w *Win32Input) Scan(p []byte) {
	buf := p
	if len(w.tail) > 0 {
		buf = append(append([]byte{}, w.tail...), p...)
	}
	for i := 0; i < len(buf); i++ {
		if buf[i] != 0x1b {
			continue
		}
		if bytes.HasPrefix(buf[i:], setWin32) {
			w.on = true
			i += len(setWin32) - 1
			continue
		}
		if bytes.HasPrefix(buf[i:], resetWin32) {
			w.on = false
			i += len(resetWin32) - 1
		}
	}
	// Keep enough of the tail for a sequence that starts at the very end.
	keep := len(setWin32) - 1
	if len(buf) < keep {
		keep = len(buf)
	}
	w.tail = append(w.tail[:0], buf[len(buf)-keep:]...)
}

// Enabled reports whether the program asked for win32 input records.
func (w *Win32Input) Enabled() bool { return w.on }
