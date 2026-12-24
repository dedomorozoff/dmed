package execscript

import (
	"strings"

	"dmed/internal/keyseq"
)

// Help is the reference `dmed --exec --help` (and `dmed --listen --help`)
// prints. It lives beside the parser so the steps it names are the steps Parse
// accepts, and its chord list comes from keyseq.Names, so a key added to the
// encoder shows up in the help without a second edit.
func Help() string {
	var b strings.Builder
	b.WriteString(`dmed --exec — drive the editor from a script

usage:
  dmed --exec "<script>" [dir | files...]
  dmed --exec-file <path> [dir | files...]
  dmed --listen [host:port] [dir | files...]

--exec starts this same binary in a pseudo-terminal, runs the script and exits:
each step presses keys or types text, the editor paints a frame, and the driver
waits for the screen to settle. A step that cannot be performed stops the script
and prints the frame it was looking at.

--listen keeps one editor running and serves the same scripts over TCP, one
script per connection. The client sends the script and half-closes its write
side (EOF ends the request, so ';' and newlines need no escaping); the reply is
"ok" or "error: <reason>" followed by the painted frame. An empty script is a
snapshot. Requests are served one at a time, and a bad script leaves the editor
running for the next connection. The first stdout line is:
  dmed: listening on <addr>

syntax:
  Steps are separated by ';' or newlines.
  A statement whose first non-space character is '#' is a comment to end of
  line; inside an argument '#' is data (type #include works).
  An argument may be double-quoted to hold ';', newlines or surrounding spaces.
  Inside quotes: \"  \\  \n  \t  \r are escapes; any other backslash is kept.
  An unknown step, a missing argument, an unknown chord, a bad duration or a
  step after quit is refused before an editor starts.

steps:
  key <chord>         press one chord (see below)
  type <text>         type literal text into whatever holds the keyboard — the
                      buffer, a prompt, a filter field, the chat. Typing opens
                      a completion popup; the next exec dismisses it first.
  exec "<title>"      run a palette command by its exact title, e.g.
                      exec "File: Save". The title is the one the Ctrl+P
                      palette shows in the editor's UI language; dmed
                      --dump-palette prints the accepted titles. The step
                      fails if the palette does not open or the title is not
                      listed.
  wait-for <text>     wait up to 15s until the screen shows text, then wait
                      for the frame to settle
  screenshot <path>   write the visible frame to <path>; "-" prints it to
                      stdout
  sleep <duration>    wait for a Go duration: 250ms, 2s, 1m30s
  quit                press ctrl+q and end the script. A buffer with unsaved
                      changes is closed, not saved; the editor asks first and
                      the script does not answer, so after a timeout the driver
                      closes the pty and warns on stderr.

chords for key:
  ctrl+a .. ctrl+z, ctrl+space
  alt+<char>          one printable ASCII character, e.g. alt+t
  fixed names:
`)
	writeChordNames(&b)
	b.WriteString(`  A chord with no single terminal encoding — three modifiers, a multi-key
  alt+..., an unknown name — is refused when the script is read, not sent as a
  guess.

examples:
  dmed --exec 'wait-for "func main"; type "// reviewed"; exec "File: Save"; quit' main.go
  dmed --exec 'key ctrl+s; quit' notes.txt
  dmed --dump-palette
`)
	return b.String()
}

// writeChordNames prints keyseq.Names as a wrapped, indented list.
func writeChordNames(b *strings.Builder) {
	const width = 76
	names := keyseq.Names()
	line := "  "
	for i, name := range names {
		piece := name
		if i > 0 {
			piece = ", " + name
		}
		if len(line)+len(piece) > width && line != "  " {
			b.WriteString(line)
			b.WriteByte('\n')
			line = "  " + name
			continue
		}
		line += piece
	}
	if line != "  " {
		b.WriteString(line)
		b.WriteByte('\n')
	}
}
