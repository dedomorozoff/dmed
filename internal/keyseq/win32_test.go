package keyseq

import "testing"

// A terminal that was asked for win32 input mode owes the program key records,
// not escape sequences. What these pin is the record shape (the six fields
// ConPTY parses) and the fact that a chord which is one byte in either mode
// keeps that byte: sending a record for Ctrl+Q would lose the chord entirely.
func TestEncodeForRecords(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"down", "\x1b[40;80;0;1;0;1_"},
		{"up", "\x1b[38;72;0;1;0;1_"},
		{"home", "\x1b[36;71;0;1;0;1_"},
		{"end", "\x1b[35;79;0;1;0;1_"},
		{"pgdown", "\x1b[34;81;0;1;0;1_"},
		{"delete", "\x1b[46;83;0;1;0;1_"},
		{"f1", "\x1b[112;59;0;1;0;1_"},
		{"f12", "\x1b[123;88;0;1;0;1_"},
		// Modifiers travel in the control-state field: shift is 0x10,
		// left-ctrl 0x08.
		{"shift+tab", "\x1b[9;15;0;1;16;1_"},
		{"shift+up", "\x1b[38;72;0;1;16;1_"},
		{"ctrl+up", "\x1b[38;72;0;1;8;1_"},
	}
	for _, c := range cases {
		got, ok := EncodeFor(c.name, true)
		if !ok {
			t.Errorf("EncodeFor(%q, win32) refused a record chord", c.name)
			continue
		}
		if string(got) != c.want {
			t.Errorf("EncodeFor(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestEncodeForSingleByteChordsStayBytes(t *testing.T) {
	// No record for these: they are one byte, and one byte is what a terminal
	// sends in win32 mode too.
	for _, name := range []string{"ctrl+q", "ctrl+s", "enter", "tab", "esc", "space"} {
		plain, ok1 := Encode(name)
		recorded, ok2 := EncodeFor(name, true)
		if !ok1 || !ok2 {
			t.Fatalf("EncodeFor(%q) refused a chord Encode accepts", name)
		}
		if string(plain) != string(recorded) {
			t.Errorf("EncodeFor(%q) = %q, want the plain byte %q", name, recorded, plain)
		}
	}
	// Alt chords are the documented exception: no record, and the plain
	// ESC+letter form is what a pty loses, so neither mode can drive one.
	if got, ok := EncodeFor("alt+t", true); !ok || string(got) != "\x1bt" {
		t.Errorf("EncodeFor(alt+t) = %q, %v", got, ok)
	}
	// Without the mode the escape sequence is the right answer: that is what
	// an ordinary pty hands the program.
	if got, _ := EncodeFor("down", false); string(got) != "\x1b[B" {
		t.Errorf("EncodeFor(down, plain) = %q", got)
	}
}

// The mode is asked for on the program's output and can change mid-session, so
// the scanner follows the last request it saw — including one split across two
// reads, which is how a terminal really receives it.
func TestWin32InputScan(t *testing.T) {
	var w Win32Input
	if w.Enabled() {
		t.Fatal("a fresh pty is in plain VT mode")
	}
	w.Scan([]byte("frame\x1b[?1049h more"))
	if w.Enabled() {
		t.Fatal("an unrelated mode change switched the input mode")
	}

	w.Scan([]byte("\x1b[?9001h"))
	if !w.Enabled() {
		t.Fatal("the request was not noticed")
	}

	w.Scan([]byte("\x1b[?1049l"))
	if !w.Enabled() {
		t.Fatal("another mode turned the input mode off")
	}

	// Split across two reads, and then switched off again.
	w = Win32Input{}
	w.Scan([]byte("...\x1b[?90"))
	w.Scan([]byte("01h..."))
	if !w.Enabled() {
		t.Fatal("a request split across reads was missed")
	}
	w.Scan([]byte("\x1b[?9001l"))
	if w.Enabled() {
		t.Fatal("the reset was missed")
	}

	// The last request in one chunk wins, whatever order it arrives in.
	w = Win32Input{}
	w.Scan([]byte("\x1b[?9001h\x1b[?9001l\x1b[?9001h"))
	if !w.Enabled() {
		t.Fatal("the last request in a chunk did not win")
	}
}
