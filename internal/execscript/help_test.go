package execscript

import (
	"strings"
	"testing"

	"dmed/internal/keyseq"
)

// The help is the contract a script writer reads instead of the source, so it
// has to cover every step the parser accepts and every chord the encoder
// takes: a reference that omits a step or advertises one that does not parse
// is how a script gets written against a screen that does not exist.
func TestHelpListsEveryStepAndChord(t *testing.T) {
	help := Help()
	for _, op := range []Op{OpKey, OpType, OpExec, OpWaitFor, OpScreenshot, OpSleep, OpQuit} {
		if !strings.Contains(help, "\n  "+string(op)+" ") {
			t.Errorf("help does not describe the %q step:\n%s", op, help)
		}
	}
	for _, name := range keyseq.Names() {
		if !strings.Contains(help, name) {
			t.Errorf("help omits the chord %q", name)
		}
	}
	for _, want := range []string{"dmed --exec-file", "dmed --listen", "dmed --dump-palette", "ctrl+a .. ctrl+z", "alt+<char>"} {
		if !strings.Contains(help, want) {
			t.Errorf("help omits %q", want)
		}
	}
	for _, line := range strings.Split(help, "\n") {
		if len(line) > 100 {
			t.Errorf("help line is %d chars, too wide to read:\n%s", len(line), line)
		}
	}
}
