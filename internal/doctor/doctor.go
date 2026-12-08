// Package doctor answers one question a terminal editor owes its user: what
// does this machine actually have? A bare server has no package list to read,
// so `dmed doctor` reports the terminal's colour and input capabilities, the
// language servers and debug adapters on PATH, and whether the configured AI
// endpoint answers — one command instead of five guesses.
//
// The package is output-shaping and probing only: every external fact comes
// through Options (LookPath, Getenv, RunCommand, AIProbe), so the report is
// testable without any of those tools being installed.
package doctor

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"dmed/internal/config"
	"dmed/internal/lsp"
)

// Status is how a row reads at a glance.
type Status int

const (
	OK      Status = iota // present and usable
	Missing               // not found; the detail says how to get it
	Info                  // an observation, not a verdict
)

// Line is one row of the report.
type Line struct {
	Name   string
	Status Status
	Detail string
}

// Section groups rows under a heading.
type Section struct {
	Title string
	Lines []Line
}

// Options carries everything the report needs from the machine. The zero value
// is not usable on purpose: a caller states what it is probing.
type Options struct {
	Version string
	GOOS    string
	GOARCH  string
	// Getenv reads the environment; nil means os.Getenv.
	Getenv func(string) string
	// LookPath finds a binary; nil means exec.LookPath.
	LookPath func(string) (string, error)
	// RunCommand runs a short probe; nil means exec.CommandContext with a
	// Timeout budget.
	RunCommand func(ctx context.Context, name string, args ...string) ([]byte, error)
	// ConfigFiles are the configuration paths to report (global first).
	ConfigFiles []string
	// AICfg is the loaded [ai] section.
	AICfg config.AIConfig
	// AIProbe asks the configured endpoint for its model list; nil skips the
	// probe and reports the endpoint only.
	AIProbe func(ctx context.Context) ([]string, error)
	// Timeout bounds each external probe; 0 means three seconds.
	Timeout time.Duration
}

func (o *Options) fill() {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Timeout <= 0 {
		o.Timeout = 3 * time.Second
	}
	if o.RunCommand == nil {
		o.RunCommand = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.GOARCH == "" {
		o.GOARCH = runtime.GOARCH
	}
}

// Checks builds the report. It never returns an error: a probe that fails is a
// row, because "the endpoint did not answer" is the answer doctor exists to
// give.
func Checks(o Options) []Section {
	o.fill()
	return []Section{
		configSection(o),
		terminalSection(o),
		lspSection(o),
		dapSection(o),
		aiSection(o),
	}
}

func configSection(o Options) Section {
	s := Section{Title: "config"}
	for i, p := range o.ConfigFiles {
		name := "project"
		if i == 0 {
			name = "global"
		}
		if _, err := os.Stat(p); err != nil {
			s.Lines = append(s.Lines, Line{name, Info, p + " (not created)"})
			continue
		}
		s.Lines = append(s.Lines, Line{name, OK, p})
	}
	return s
}

// terminalSection reports what the terminal can carry. The colour answer is the
// one number that decides whether the picture tabs and the diff view degrade;
// the input answer decides whether double-Shift and alt chords exist at all.
func terminalSection(o Options) Section {
	s := Section{Title: "terminal"}
	term := o.Getenv("TERM")
	program := o.Getenv("TERM_PROGRAM")
	colourTerm := strings.ToLower(o.Getenv("COLORTERM"))
	kitty := o.Getenv("KITTY_WINDOW_ID")
	wt := o.Getenv("WT_SESSION")
	tmux := o.Getenv("TMUX") != "" || o.Getenv("STY") != ""

	name := program
	if name == "" {
		name = term
	}
	if name == "" {
		name = "unknown"
	}
	if wt != "" {
		name += " (Windows Terminal)"
	}
	s.Lines = append(s.Lines, Line{"name", Info, name})

	switch {
	case colourTerm == "truecolor" || colourTerm == "24bit" || strings.Contains(term, "direct"):
		s.Lines = append(s.Lines, Line{"colours", OK, "truecolor"})
	case strings.Contains(term, "256color"):
		s.Lines = append(s.Lines, Line{"colours", OK, "256 colours"})
	case term == "dumb" || term == "":
		s.Lines = append(s.Lines, Line{"colours", Missing, "none (TERM is " + quoteEmpty(term) + ")"})
	default:
		s.Lines = append(s.Lines, Line{"colours", Info, "16 colours"})
	}

	switch {
	case kitty != "":
		s.Lines = append(s.Lines, Line{"input", OK, "Kitty keyboard protocol (all chords)"})
	case wt != "" || o.GOOS == "windows":
		s.Lines = append(s.Lines, Line{"input", OK, "Windows console (win32 input records, double-Shift)"})
	case tmux:
		s.Lines = append(s.Lines, Line{"input", Info, "tmux/screen (alt chords pass through, ctrl+alt may not)"})
	default:
		s.Lines = append(s.Lines, Line{"input", Info, "terminal escape sequences"})
	}
	return s
}

func quoteEmpty(s string) string {
	if s == "" {
		return "unset"
	}
	return s
}

func lspSection(o Options) Section {
	s := Section{Title: "lsp"}
	seen := map[string]bool{}
	found := 0
	for _, srv := range lsp.Servers() {
		if seen[srv.Command] {
			continue
		}
		seen[srv.Command] = true
		if p, err := o.LookPath(srv.Command); err == nil {
			found++
			s.Lines = append(s.Lines, Line{srv.Command, OK, p})
			continue
		}
		detail := srv.Install
		if detail == "" {
			detail = "not installed"
		}
		s.Lines = append(s.Lines, Line{srv.Command, Missing, detail})
	}
	if found == 0 {
		s.Lines = append(s.Lines, Line{"completion", Info, "words only (no server found; install gopls for Go)"})
	}
	return s
}

func dapSection(o Options) Section {
	s := Section{Title: "dap"}
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()
	for _, c := range []struct {
		name, hint string
	}{
		{"dlv", "go install github.com/go-delve/delve/cmd/dlv@latest"},
		{"lldb-dap", "install LLVM (lldb-dap ships with it)"},
		{"gdb", "install GDB 14+ (it speaks DAP itself)"},
		{"debugpy", "pip install debugpy"},
		{"node", "install Node.js"},
	} {
		if p, err := o.LookPath(c.name); err == nil {
			s.Lines = append(s.Lines, Line{c.name, OK, p})
			continue
		}
		s.Lines = append(s.Lines, Line{c.name, Missing, c.hint})
	}
	// debugpy is usually a Python module, not a script on PATH. The module is
	// what the debug preset actually launches, so the module is what is probed.
	if py, err := o.LookPath("python"); err == nil {
		out, rerr := o.RunCommand(ctx, py, "-c", "import debugpy; print(debugpy.__version__)")
		if rerr == nil {
			s.Lines = append(s.Lines, Line{"debugpy module", OK, strings.TrimSpace(string(out))})
		} else {
			s.Lines = append(s.Lines, Line{"debugpy module", Missing, "pip install debugpy (for " + py + ")"})
		}
	}
	if ph, err := o.LookPath("php"); err == nil {
		s.Lines = append(s.Lines, Line{"php", OK, ph + " (Xdebug over DBGp)"})
	}
	return s
}

func aiSection(o Options) Section {
	s := Section{Title: "ai"}
	aiCfg := o.AICfg
	if aiCfg.Unconfigured() {
		detail := "nothing configured; the keyless public fallback is available"
		if !aiCfg.FreeFallback {
			detail = "nothing configured; free_fallback = false, so AI stays off"
		}
		s.Lines = append(s.Lines, Line{"endpoint", Info, detail})
		return s
	}
	preset := config.ResolvePreset(aiCfg.Provider)
	url := aiCfg.OllamaURL
	if url == "" {
		url = preset.BaseURL
	}
	model := aiCfg.Model
	if model == "" {
		model = preset.Model
	}
	label := aiCfg.Provider
	if label == "" {
		label = preset.Name
	}
	s.Lines = append(s.Lines, Line{"endpoint", Info, fmt.Sprintf("%s (%s) at %s, model %s", label, preset.Kind, displayURL(url), displayModel(model))})
	if o.AIProbe == nil {
		return s
	}
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()
	models, err := o.AIProbe(ctx)
	if err != nil {
		s.Lines = append(s.Lines, Line{"probe", Missing, strings.TrimSpace(err.Error())})
		return s
	}
	s.Lines = append(s.Lines, Line{"probe", OK, fmt.Sprintf("%d model(s)", len(models))})
	return s
}

func displayURL(u string) string {
	if u == "" {
		return "(preset default)"
	}
	return u
}

func displayModel(m string) string {
	if m == "" {
		return "(resolved from the server)"
	}
	return m
}

// Print writes the report and returns how many rows are Missing. The exit code
// stays zero in main: a machine without gopls is normal, and a doctor that
// fails for it would train people to ignore the command.
func Print(w io.Writer, o Options) int {
	o.fill()
	fmt.Fprintf(w, "dmed doctor %s (%s/%s)\n", strings.TrimSpace(o.Version), o.GOOS, o.GOARCH)
	missing := 0
	for _, sec := range Checks(o) {
		fmt.Fprintf(w, "\n%s\n", sec.Title)
		for _, l := range sec.Lines {
			status := "ok"
			switch l.Status {
			case Missing:
				status = "missing"
				missing++
			case Info:
				status = "-"
			}
			detail := l.Detail
			if status == "-" {
				fmt.Fprintf(w, "  %-22s %s\n", l.Name, detail)
				continue
			}
			fmt.Fprintf(w, "  %-22s %-8s %s\n", l.Name, status, detail)
		}
	}
	return missing
}

// ConfigPaths is the pair the editor reads: the global file and the project
// one, in that order. Exposed so main does not have to know the layout.
func ConfigPaths(root string) []string {
	paths := []string{config.ConfigPath()}
	if p := config.ProjectConfigPath(root); p != "" {
		paths = append(paths, p)
	}
	return paths
}

// ProjectRoot is where the project configuration is read from: the working
// directory, which is what the shell that ran `dmed doctor` opened.
func ProjectRoot() string {
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return "."
}
