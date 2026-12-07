package editor

// openArg is one command-line file plus the position an argument may name:
// `dmed internal/editor/tabs.go:42:7` opens that file with the caret on line
// 42. The parse lives in internal/openpath (no TUI in it, so it is tested on
// its own); this is only the pair the editor carries until the tab exists.
//
// A line of 0 means the argument named no position, which is the ordinary
// `dmed file.go` case and costs nothing.
type openArg struct {
	path string
	line int
	col  int
}
