package keyseq

import (
	"sort"
	"testing"
)

// The table is the inverse of internal/editor's keyOf, so what is worth
// pinning is the spelling: every name a binding is written in also has bytes,
// and a name with no encoding is refused instead of guessed.
func TestEncode(t *testing.T) {
	cases := []struct {
		name string
		want string
		ok   bool
	}{
		{"ctrl+a", "\x01", true},
		{"ctrl+z", "\x1a", true},
		{"ctrl+A", "\x01", true},
		{"CTRL+Q", "\x11", true},
		{"ctrl+space", "\x00", true},
		{"ctrl+1", "", false},
		{"ctrl+shift+f", "", false},
		{"ctrl+alt+t", "", false},

		{"enter", "\r", true},
		{"Return", "\r", true},
		{"esc", "\x1b", true},
		{"escape", "\x1b", true},
		{"tab", "\t", true},
		{"shift+tab", "\x1b[Z", true},
		{"backspace", "\x7f", true},
		{"delete", "\x1b[3~", true},
		{"del", "\x1b[3~", true},
		{"space", " ", true},

		{"up", "\x1b[A", true},
		{"down", "\x1b[B", true},
		{"left", "\x1b[D", true},
		{"right", "\x1b[C", true},
		{"home", "\x1b[H", true},
		{"end", "\x1b[F", true},
		{"pgup", "\x1b[5~", true},
		{"pageup", "\x1b[5~", true},
		{"pagedown", "\x1b[6~", true},
		{"ctrl+left", "\x1b[1;5D", true},
		{"shift+down", "\x1b[1;2B", true},

		{"f1", "\x1bOP", true},
		{"f5", "\x1b[15~", true},
		{"f12", "\x1b[24~", true},

		{"alt+t", "\x1bt", true},
		{"alt+enter", "", false},
		{"alt+п", "", false},
		{"nonsense", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := Encode(tc.name)
		if ok != tc.ok {
			t.Errorf("Encode(%q) ok = %v, want %v", tc.name, ok, tc.ok)
			continue
		}
		if ok && string(got) != tc.want {
			t.Errorf("Encode(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A paste is text, not a chord: a multi-character name must not silently turn
// into its first byte.
func TestEncodeRefusesMultiCharacterAlt(t *testing.T) {
	if _, ok := Encode("alt+tf"); ok {
		t.Fatal("alt+tf encoded; a multi-key alt chord has no single encoding")
	}
}

// The help text lists Names() as the chords `key` accepts, so every name in
// it must actually encode, and the list must be sorted and duplicate-free: a
// name that is advertised but refused is the exact failure the list exists to
// prevent.
func TestNamesAllEncode(t *testing.T) {
	names := Names()
	if len(names) == 0 {
		t.Fatal("Names() is empty")
	}
	if !sort.StringsAreSorted(names) {
		t.Fatalf("Names() is not sorted: %q", names)
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			t.Errorf("%q is listed twice", name)
		}
		seen[name] = true
		if _, ok := Encode(name); !ok {
			t.Errorf("Names() lists %q, which Encode refuses", name)
		}
	}
	for _, want := range []string{"enter", "esc", "tab", "f1", "f12", "ctrl+space", "ctrl+up", "shift+tab"} {
		if !seen[want] {
			t.Errorf("Names() is missing %q", want)
		}
	}
}
