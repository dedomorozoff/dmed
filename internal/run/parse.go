package run

import (
	"strconv"
	"strings"
)

// Location is one path:line[:col] found in a line of output. Start and End are
// byte offsets in that line, so the UI can underline exactly the text the
// parser read without searching for it again.
//
// The parser is pure: it does not touch the filesystem, because a line of build
// output is not a trusted path and resolving is the caller's job. The caller
// resolves Path against the project root and ignores a location whose file does
// not exist, which is what keeps "12:30" and "http://host:80" out of the links.
type Location struct {
	Path  string
	Line  int
	Col   int // 1-based; 0 when the output named only a line
	Start int
	End   int
}

// ParseLocations returns every path:line[:col] candidate in line, left to right.
// A quoted path may contain spaces; an unquoted one ends at the first space or
// bracket, which is what compilers and test runners print.
func ParseLocations(line string) []Location {
	var out []Location
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '"', '\'':
			if loc, end, ok := quotedAt(line, i); ok {
				out = append(out, loc)
				i = end - 1
				continue
			}
		}
		if line[i] != ':' {
			continue
		}
		loc, end, ok := locationAt(line, i)
		if !ok {
			continue
		}
		out = append(out, loc)
		i = end - 1
	}
	return out
}

// quotedAt parses "path:line[:col]" where the whole token sits inside one pair
// of quotes. The quotes themselves are not part of Start/End.
func quotedAt(line string, q int) (Location, int, bool) {
	quote := line[q]
	rest := line[q+1:]
	closeAt := strings.IndexByte(rest, quote)
	if closeAt < 0 {
		return Location{}, 0, false
	}
	closeAt += q + 1
	loc, ok := splitLocation(rest[:closeAt-q-1])
	if !ok {
		return Location{}, 0, false
	}
	loc.Start += q + 1
	loc.End += q + 1
	return loc, closeAt + 1, true
}

// splitLocation parses path:line[:col] from the right, which is the only side
// that works: a Windows path starts with a colon of its own (C:\).
func splitLocation(s string) (Location, bool) {
	end := len(s)
	i := end
	for i > 0 && isDigit(s[i-1]) {
		i--
	}
	if i == end {
		return Location{}, false
	}
	tail := atoiDigits(s[i:end])

	lineNo, col := tail, 0
	pathEnd := i
	if i > 0 && s[i-1] == ':' {
		j := i - 1
		k := j
		for k > 0 && isDigit(s[k-1]) {
			k--
		}
		if k < j {
			// Two numbers: the last one is the column.
			lineNo, col = atoiDigits(s[k:j]), tail
			pathEnd = k
			if pathEnd > 0 && s[pathEnd-1] == ':' {
				pathEnd--
			}
		} else {
			pathEnd = j
		}
	}
	if lineNo <= 0 {
		return Location{}, false
	}
	path := s[:pathEnd]
	if !looksLikePath(path) {
		return Location{}, false
	}
	return Location{Path: path, Line: lineNo, Col: col, Start: 0, End: end}, true
}

// locationAt parses the candidate whose line number starts right after the
// colon at c, and walks left for the path. The walk does not stop at ':' — a
// drive letter owns one — so "C:\src\main.go:12:5" keeps its prefix.
func locationAt(line string, c int) (Location, int, bool) {
	j := c + 1
	for j < len(line) && isDigit(line[j]) {
		j++
	}
	if j == c+1 {
		return Location{}, 0, false
	}
	lineNo := atoiDigits(line[c+1 : j])
	col := 0
	end := j
	if j < len(line) && line[j] == ':' {
		k := j + 1
		for k < len(line) && isDigit(line[k]) {
			k++
		}
		if k > j+1 {
			col = atoiDigits(line[j+1 : k])
			end = k
		}
	}
	start := pathStart(line, c)
	path := line[start:c]
	if lineNo <= 0 || !looksLikePath(path) {
		return Location{}, 0, false
	}
	return Location{Path: path, Line: lineNo, Col: col, Start: start, End: end}, end, true
}

// pathStart walks left from the colon to the first byte that cannot belong to
// a path. A colon is not a boundary: a Windows drive letter needs it.
func pathStart(line string, c int) int {
	start := c
	for start > 0 {
		switch line[start-1] {
		case ' ', '\t', '"', '\'', '(', '[', '<', '=', ',', '|', ';':
			return start
		}
		start--
	}
	return 0
}

// looksLikePath is the cheap half of resolution: it rejects the shapes that are
// obviously not files (a URL, a clock time, a flag) but does not claim the path
// exists. Requiring a dot in the last element keeps "error:12" out; a directory
// separator is enough for extension-less files.
func looksLikePath(p string) bool {
	if p == "" || len(p) > 4096 {
		return false
	}
	if strings.Contains(p, "://") || strings.HasPrefix(p, "-") {
		return false
	}
	base := p
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		base = p[i+1:]
	}
	if base == "" {
		return false
	}
	return strings.Contains(base, ".") || strings.ContainsAny(p, `/\`)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func atoiDigits(s string) int {
	if len(s) > 9 {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
