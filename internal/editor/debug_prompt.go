package editor

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/dap"
)

// dbgPromptContext is everything one debugger stop can tell a model: where
// execution is, how it got there, what the frame holds, and the source around
// the line. It is a value rather than a Model method so the text can be built
// and asserted without a debugger running, and so there is exactly one composer
// — the chat, a future copy button and anything else asking the same question
// read the same block.
type dbgPromptContext struct {
	Path     string // project-relative when the stop is inside the project
	Line     int    // 1-based
	Function string
	Reason   string // breakpoint, exception, step, pause
	Frames   []dap.StackFrame
	Locals   []string // pre-rendered "name = value (type)"
	Source   []string // numbered, the stop line marked
	Missing  string   // why the source could not be read
}

const (
	// dbgPromptSourceWindow is how many lines of source travel with a stop:
	// enough for the loop or the branch to be visible, few enough to leave the
	// answer room in the context window.
	dbgPromptSourceWindow = 12
	// dbgPromptFramesMax keeps a deep recursion from turning the prompt into a
	// stack dump the model reads instead of the code.
	dbgPromptFramesMax = 6
	// dbgPromptLocalsMax caps the variable block for the same reason: a frame
	// with a 200-field struct has one interesting field.
	dbgPromptLocalsMax = 30
	// dbgPromptSourceLineMax is how long one source line may be before it is
	// cut. A minified file would otherwise spend the whole budget on one row.
	dbgPromptSourceLineMax = 200
)

// text renders the prompt the chat sends. The instruction leads, the evidence
// follows: a model that reads the question first spends its attention on the
// state, not on guessing what was asked.
func (c dbgPromptContext) text() string {
	var b strings.Builder
	b.WriteString("I am stopped in a debugger. Explain what this state means and what is most likely wrong. ")
	b.WriteString("If a code change would fix it, propose the change — I review the diff before anything is written.\n")

	if c.Path != "" {
		fmt.Fprintf(&b, "\nStop: %s:%d", c.Path, c.Line)
		if c.Function != "" {
			fmt.Fprintf(&b, " in %s", c.Function)
		}
		if c.Reason != "" {
			fmt.Fprintf(&b, " (%s)", c.Reason)
		}
		b.WriteString("\n")
	} else if c.Function != "" {
		fmt.Fprintf(&b, "\nStop: %s\n", c.Function)
	}

	if len(c.Frames) > 0 {
		b.WriteString("\nStack (innermost first):\n")
		for i, f := range c.Frames {
			mark := "  "
			if i == 0 {
				mark = "> "
			}
			fmt.Fprintf(&b, "%s#%d %s", mark, i, f.Name)
			if f.Path != "" {
				fmt.Fprintf(&b, " %s:%d", f.Path, f.Line)
			}
			b.WriteString("\n")
		}
	}

	if len(c.Locals) > 0 {
		b.WriteString("\nVariables:\n")
		for _, l := range c.Locals {
			b.WriteString("  " + l + "\n")
		}
	}

	switch {
	case len(c.Source) > 0:
		b.WriteString("\nSource:\n")
		for _, l := range c.Source {
			b.WriteString(l + "\n")
		}
	case c.Missing != "":
		b.WriteString("\nSource: " + c.Missing + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// askAIAboutStop is the chord behind "Debug: Ask AI about current state": it
// turns the stop into a prompt and starts a chat turn with it. The question is
// not a template the user edits first — a debugger stop is a moment, and a
// field to fill in is the moment ending. Everything that was sent is a message
// bubble in the transcript, so the context is auditable after the fact.
func (m *Model) askAIAboutStop() tea.Cmd {
	if m.dapRunState != dapStopped {
		m.msg = m.t("dap.ai_not_stopped")
		return nil
	}
	ctx := m.debugPromptContext()
	if ctx.Path == "" && m.dapCurPath == "" && len(ctx.Frames) == 0 {
		m.msg = m.t("dap.ai_no_frame")
		return nil
	}
	m.chatOpen = true
	m.chatFocus = true
	m.chatIn = nil
	return m.chatSend(ctx.text())
}

// debugPromptContext gathers the stop as it stands in the panel: the selected
// frame, the variables the refresh already fetched, and the source the editor
// already holds. Nothing is fetched here — a chord must not wait on an adapter,
// and what is on screen is what the human is looking at when they press it.
func (m *Model) debugPromptContext() dbgPromptContext {
	c := dbgPromptContext{
		Line:   m.dapCurLine,
		Reason: m.dapReason,
	}

	frames := m.dapFrames
	sel := m.dapSelFrame
	if sel < 0 || sel >= len(frames) {
		sel = 0
	}
	if len(frames) > 0 {
		// The selected frame leads: it is the one whose variables are shown,
		// and a caller's line reads as context only after it.
		ordered := make([]dap.StackFrame, 0, len(frames))
		ordered = append(ordered, frames[sel])
		for i, f := range frames {
			if i == sel {
				continue
			}
			if len(ordered) >= dbgPromptFramesMax {
				break
			}
			ordered = append(ordered, f)
		}
		c.Frames = ordered
		c.Function = frames[sel].Name
		if c.Line <= 0 {
			c.Line = frames[sel].Line
		}
		if c.Path == "" && frames[sel].Path != "" {
			c.Path = frames[sel].Path
		}
	}
	if c.Path == "" {
		c.Path = m.dapCurPath
	}
	if c.Path != "" {
		c.Path = m.relPath(c.Path)
	}

	c.Locals = m.debugPromptLocals()
	c.Source, c.Missing = m.debugPromptSource(m.dapCurPath, c.Line)
	return c
}

// debugPromptLocals renders the variable tree's top level. Scope rows become
// captions; the values under them are what the refresh fetched when the stop
// happened, so an unexpanded struct still shows as one line rather than as
// nothing.
func (m *Model) debugPromptLocals() []string {
	if len(m.dapVarStack) == 0 {
		return nil
	}
	rows := m.dapVarStack[0]
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(out) >= dbgPromptLocalsMax {
			out = append(out, "…")
			break
		}
		if r.isScope {
			out = append(out, r.name+":")
			continue
		}
		line := r.name + " = " + r.val
		if r.typ != "" {
			line += " (" + r.typ + ")"
		}
		out = append(out, line)
	}
	return out
}

// debugPromptSource numbers the lines around the stop, with the stop line
// marked. An open tab wins over the disk: the human may have edited since the
// last save, and the debugger is stopped in the binary, so what the buffer says
// is the closest thing to the truth the editor can offer.
func (m *Model) debugPromptSource(path string, line int) ([]string, string) {
	if path == "" || line <= 0 {
		return nil, ""
	}
	var text string
	if t := m.tabByPath(path); t != nil {
		text = t.buf.Text()
	} else if data, err := os.ReadFile(path); err == nil {
		text = strings.ReplaceAll(string(data), "\r\n", "\n")
	} else {
		return nil, "the file is not on disk and not open"
	}
	lines := strings.Split(text, "\n")
	if line > len(lines) {
		return nil, fmt.Sprintf("the stop is at line %d but the file has %d", line, len(lines))
	}
	from := line - 1 - dbgPromptSourceWindow
	if from < 0 {
		from = 0
	}
	to := line + dbgPromptSourceWindow
	if to > len(lines) {
		to = len(lines)
	}
	out := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		mark := "  "
		if i == line-1 {
			mark = "> "
		}
		row := lines[i]
		if runes := []rune(row); len(runes) > dbgPromptSourceLineMax {
			row = string(runes[:dbgPromptSourceLineMax]) + "…"
		}
		out = append(out, fmt.Sprintf("%s%4d| %s", mark, i+1, row))
	}
	return out, ""
}
