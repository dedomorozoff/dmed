package openpath

import "testing"

// The table is the contract: which arguments carry a position, which are just
// paths that happen to contain a colon, and which are refused whole. The last
// group matters most — a half-read argument opens the wrong file quietly.
func TestSplit(t *testing.T) {
	cases := []struct {
		arg  string
		path string
		line int
		col  int
	}{
		{"a.go", "a.go", 0, 0},
		{"a.go:12", "a.go", 12, 0},
		{"a.go:12:7", "a.go", 12, 7},
		{"dir/sub/a.go:3:1", "dir/sub/a.go", 3, 1},

		// Colons that are part of the name.
		{`C:\src\a.go`, `C:\src\a.go`, 0, 0},
		{`C:\src\a.go:42`, `C:\src\a.go`, 42, 0},
		{`C:\src\a.go:42:5`, `C:\src\a.go`, 42, 5},
		{"a.go:new", "a.go:new", 0, 0},
		{"weird:name.txt", "weird:name.txt", 0, 0},

		// Not a location: refused whole rather than partly applied.
		{"a.go:0", "a.go:0", 0, 0},
		{"a.go:12:0", "a.go:12:0", 0, 0},
		{"a.go:", "a.go:", 0, 0},
		{":12", ":12", 0, 0},
		{"a.go::12", "a.go::12", 0, 0},
		{"a.go:1:2:3", "a.go:1:2:3", 0, 0},
		{"C:12", "C:12", 0, 0},
		{"a.go:+12", "a.go:+12", 0, 0},
		{"a.go:99999999999999999999", "a.go:99999999999999999999", 0, 0},
		{"", "", 0, 0},
	}
	for _, c := range cases {
		path, line, col := Split(c.arg)
		if path != c.path || line != c.line || col != c.col {
			t.Errorf("Split(%q) = (%q, %d, %d), want (%q, %d, %d)",
				c.arg, path, line, col, c.path, c.line, c.col)
		}
	}
}

// A single-digit path is a drive letter, never a line: `C:12` must not open a
// file called "C" and jump to line 12.
func TestSplitNeverEatsADriveLetter(t *testing.T) {
	for _, arg := range []string{"C:12", "c:1", "Z:99:2"} {
		if path, line, _ := Split(arg); path != arg || line != 0 {
			t.Errorf("Split(%q) = %q, line %d; want the argument untouched", arg, path, line)
		}
	}
}
