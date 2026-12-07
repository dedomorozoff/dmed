package tui_test

import (
	"testing"

	"dmed/internal/keyseq"
)

// encodeChord is the harness's name for the one table the binary also uses for
// `dmed --exec`. Keeping it here as a call rather than a copy is the point: a
// chord the harness can send is a chord a script can send, or neither works.
func encodeChord(name string) ([]byte, bool) { return keyseq.Encode(name) }

func TestEncodeChord(t *testing.T) {
	cases := []struct {
		name string
		want string
		ok   bool
	}{
		// The chords every scenario in this package is built from: control
		// bytes survive a pty unchanged, which is why the harness prefers
		// them over F-keys and three-modifier combinations.
		{"ctrl+q", "\x11", true},
		{"ctrl+s", "\x13", true},
		{"ctrl+p", "\x10", true},
		{"ctrl+o", "\x0f", true},
		{"ctrl+c", "\x03", true},
		{"ctrl+space", "\x00", true},
		{"enter", "\r", true},
		{"esc", "\x1b", true},
		{"alt+t", "\x1bt", true},
		{"shift+tab", "\x1b[Z", true},
		{"down", "\x1b[B", true},
		// The driver can send what a pty harness cannot: an F-key is one
		// static sequence, so a script presses one where a scenario cannot.
		{"f5", "\x1b[15~", true},
		{"pgdown", "\x1b[6~", true},
		{"ctrl+right", "\x1b[1;5C", true},
		// No terminal encoding exists, so a script is refused rather than
		// sent a made-up sequence.
		{"ctrl+shift+f", "", false},
		{"ctrl+1", "", false},
		{"ctrl+alt+t", "", false},
		{"nonsense", "", false},
	}
	for _, tc := range cases {
		got, ok := encodeChord(tc.name)
		if ok != tc.ok {
			t.Errorf("encodeChord(%q) ok = %v, want %v", tc.name, ok, tc.ok)
			continue
		}
		if ok && string(got) != tc.want {
			t.Errorf("encodeChord(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}
