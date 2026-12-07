// Package openpath reads the argument form `file[:line[:col]]`, the one every
// compiler, test runner and CI log uses to point at a place in the tree.
//
// It exists so `dmed internal/editor/tabs.go:42:7` opens where the row says
// instead of opening a tab named "tabs.go:42:7" — the mistake is silent
// otherwise, and the file a log row names is exactly the file that does not
// exist under that name.
//
// The parser reads from the right, because a path may hold colons of its own:
// a Windows drive (`C:\src\a.go`) has one, and on Unix a file name legally
// can. Only a colon followed by a number is a position, and a bare drive
// letter is never one.
package openpath

import (
	"strconv"
	"strings"
)

// Split returns the path and the 1-based line and column an argument names.
// A line or column of 0 means the argument did not carry one: `a.go` and
// `a.go:12` both have a column of 0. An argument that is not of this form is
// returned unchanged, positionless — refused rather than half-read, so a path
// with a strange suffix still opens as itself.
func Split(arg string) (path string, line, col int) {
	rest, last, ok := cutNumber(arg)
	if !ok {
		return arg, 0, 0
	}
	if head, first, ok := cutNumber(rest); ok {
		if !plausiblePath(head) {
			return arg, 0, 0
		}
		return head, first, last
	}
	if !plausiblePath(rest) {
		return arg, 0, 0
	}
	return rest, last, 0
}

// cutNumber peels one trailing `:<digits>` off s. The number has to be a
// positive decimal: `:0` is not a line, and a suffix that is not a number at
// all (`a.go:new`) is part of the name.
func cutNumber(s string) (head string, n int, ok bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 || i == len(s)-1 {
		return s, 0, false
	}
	digits := s[i+1:]
	for j := 0; j < len(digits); j++ {
		if digits[j] < '0' || digits[j] > '9' {
			return s, 0, false
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 1 {
		return s, 0, false
	}
	return s[:i], n, true
}

// plausiblePath is what may remain once the numeric suffixes are gone: a real
// name, not empty, not ending in a colon (the middle of `a.go::12`), not a
// third number (`a.go:1:2:3` is not a location this form describes), and not a
// bare drive letter (`C:12` names a file called 12 on drive C, not line 12).
func plausiblePath(s string) bool {
	if s == "" || strings.HasSuffix(s, ":") {
		return false
	}
	if len(s) == 1 && isLetter(s[0]) {
		return false
	}
	if _, _, ok := cutNumber(s); ok {
		return false
	}
	return true
}

func isLetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
