package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
	"dmed/internal/config"
	"dmed/internal/doctor"
	"dmed/internal/editor"
	"dmed/internal/execscript"
	"dmed/internal/setup"
	"dmed/internal/syntax"
	"dmed/internal/update"
)

// version is set via ldflags: -X main.version=0.3.0
var version = "dev"

// run holds the editor lifetime. It is separated from main so a panic in the
// Bubble Tea update/render loop is reported with a stack trace instead of
// taking the whole process down with a bare exit status 2 — the editor is a
// long-running TUI holding unsaved buffers, so losing it silently (or
// printing nothing actionable) is the worst possible failure mode.
// Panics in background goroutines are already caught by
// internal/debug.CapturePanicReport; this covers the ones on this goroutine.
func run() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error: %v\n%s", r, debug.Stack())
		}
	}()
	model := editor.New(os.Args[1:]...)
	model.ApplyTerminalCompat()
	model.EnableLSPOnOpen()
	model.Version = version
	model.MaybeAskAIConsent()

	// Enable Win32 input mode on terminals that support it (Windows Terminal / ConPTY),
	// allowing bare modifier keys (like double Shift) to be reported as escape codes.
	// Terminals that do not support private mode 9001 silently ignore it.
	os.Stdout.WriteString("\x1b[?9001h")
	defer os.Stdout.WriteString("\x1b[?9001l")
	// Ctrl+C must never kill the editor: in a terminal it arrives as a key
	// (the editor copies the selection and says how to quit), and when the
	// input is not a terminal it arrives as SIGINT, which bubbletea would
	// turn into an interrupt. SIGTERM still stops the editor.
	p := tea.NewProgram(model, tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
		if _, ok := msg.(tea.InterruptMsg); ok {
			return nil
		}
		return msg
	}))
	_, err = p.Run()
	return err
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-h", "--help":
			fmt.Println("usage: dmed [dir | files...]")
			fmt.Println("       dmed file:line[:col]  open straight at a place a log or test row named")
			fmt.Println("       dmed setup-ai     interactive AI provider setup (writes ~/.dmed.conf)")
			fmt.Println("       dmed update       check GitHub for a newer release and install it")
			fmt.Println("       dmed --dump-keys  print the key cheat sheet the editor shows (md|roff|actions)")
			fmt.Println("       dmed --dump-tokens  print the syntax token names a [theme] rule may name")
			fmt.Println("       dmed --exec \"<script>\" [dir | files...]  drive the editor from a script and exit")
			fmt.Println("       dmed --exec-file <path> [dir | files...]  the same, with the script read from a file")
			fmt.Println("       dmed --listen [host:port] [dir | files...]  keep the editor running and serve scripts over TCP (default 127.0.0.1:0)")
			fmt.Println("       dmed doctor       report terminal, LSP, DAP and AI support on this machine")
			return
		case "--dump-keys":
			format := "md"
			if len(os.Args) > 2 {
				format = os.Args[2]
			}
			out, err := editor.DumpKeys(format)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Print(out)
			return
		case "--dump-tokens":
			fmt.Print(syntax.DumpTokens())
			return
		case "--exec", "--exec-file":
			// The script is the argument right after the flag; everything
			// else is the editor's own (a directory, files), so a script
			// drives the editor exactly as the shell would have opened it.
			if len(os.Args) < 3 {
				fmt.Fprintf(os.Stderr, "usage: dmed %s <script> [dir | files...]\n", os.Args[1])
				os.Exit(2)
			}
			src := os.Args[2]
			if os.Args[1] == "--exec-file" {
				b, err := os.ReadFile(src)
				if err != nil {
					fmt.Fprintf(os.Stderr, "dmed %s: %v\n", os.Args[1], err)
					os.Exit(1)
				}
				src = string(b)
			}
			runExec(src, os.Args[3:])
			return
		case "--listen":
			// The interactive half of --exec: one persistent editor, one
			// script per connection, the screen streamed back after each.
			addr := ""
			args := os.Args[2:]
			if len(args) > 0 {
				if a := execscript.ListenAddr(args[0]); a != "" {
					addr = a
					args = args[1:]
				}
			}
			runListen(addr, args)
			return
		case "doctor":
			runDoctor()
			return
		case "-v", "--version":
			fmt.Printf("dmed %s\n", version)
			return
		case "setup-ai":
			if err := setup.Run(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "update":
			// `dmed update` checks for a newer release and installs it, then
			// relaunches the editor. It is the command-line twin of the
			// palette's update.apply, for users who would rather not open the
			// editor first.
			runUpdate()
			return
		}
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runExec parses a script and drives a real editor with it. The editor is this
// same binary in a pty: an agent that can press a chord and read the frame is
// testing the shipped program, not a model of it.
func runExec(src string, args []string) {
	steps, err := execscript.Parse(src)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmed --exec: %v\n", err)
		os.Exit(1)
	}
	if err := execscript.Run(steps, execscript.Options{Args: args, Out: os.Stdout, Err: os.Stderr}); err != nil {
		fmt.Fprintf(os.Stderr, "dmed --exec: %v\n", err)
		os.Exit(1)
	}
}

// runListen keeps one editor running in a pty and serves scripts over a
// loopback TCP socket until the editor exits. The first line on stdout names
// the address the kernel assigned, which is how a caller finds an ephemeral
// port: `dmed: listening on 127.0.0.1:43117`.
func runListen(addr string, args []string) {
	err := execscript.Listen(execscript.Options{Args: args, Out: os.Stdout, Err: os.Stderr}, addr, func(got string) {
		fmt.Printf("dmed: listening on %s\n", got)
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmed --listen: %v\n", err)
		os.Exit(1)
	}
}

// runDoctor reports what the machine can do. It is a plain text command on
// purpose: the answer has to survive being pasted into a bug report, where a
// styled TUI panel does not.
func runDoctor() {
	root := doctor.ProjectRoot()
	cfg := config.Load(root)
	o := doctor.Options{
		Version:     version,
		ConfigFiles: doctor.ConfigPaths(root),
		AICfg:       cfg.AI,
	}
	if !cfg.AI.Unconfigured() {
		preset := config.ResolvePreset(cfg.AI.Provider)
		url := cfg.AI.OllamaURL
		if url == "" {
			url = preset.BaseURL
		}
		prov := ai.NewProvider(ai.ConfigFor(
			ai.ProviderType(preset.Kind), url, cfg.AI.Model, cfg.AI.APIKey,
			cfg.AI.APIPath, cfg.AI.ModelsPath, 0,
		))
		o.AIProbe = func(ctx context.Context) ([]string, error) { return prov.Models(ctx) }
	}
	doctor.Print(os.Stdout, o)
}

// runUpdate checks GitHub for a newer release and, if one exists, downloads
// and installs it before relaunching the editor. It is the command-line twin
// of the palette's update.apply: the same pipeline, driven from a switch
// rather than a TUI.
func runUpdate() {
	rel, err := update.Check(update.CheckOptions{
		CurrentVersion: version,
		Force:          true,
		CacheFile:      update.DefaultCacheFile(),
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "dmed update: %s\n", err)
		os.Exit(1)
	}
	if rel == nil {
		fmt.Printf("dmed %s is up to date\n", version)
		return
	}
	fmt.Printf("dmed %s -> %s, downloading…\n", version, rel.Version)
	if err := update.Apply(update.ApplyOptions{Release: rel}); err != nil {
		fmt.Fprintf(os.Stderr, "dmed update: %s\n", err)
		os.Exit(1)
	}
	_ = update.Restart(os.Args[1:])
}
