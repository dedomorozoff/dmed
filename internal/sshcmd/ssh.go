// Package sshcmd implements `dmed ssh user@host`: it detects the remote
// platform, uploads a matching static binary when needed, and attaches the
// remote editor to the caller's terminal. It has no TUI imports and every
// process call goes through an injected seam so tests never open a socket.
package sshcmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"dmed/internal/config"
)

// Platform is the detected remote pair plus its home directory. The pair is
// restricted to the eight targets the Makefile builds.
type Platform struct {
	GOOS   string
	GOARCH string
	Home   string
}

// Options carries the injected seams. Runner captures output for probes and
// builds; Attacher inherits the caller's stdio for the interactive editor.
type Options struct {
	Runner     func(ctx context.Context, env []string, dir, name string, args ...string) (string, error)
	Attacher   func(ctx context.Context, name string, args ...string) error
	LookPath   func(string) (string, error)
	Executable func() (string, error)
	ModuleRoot string
	Version    string
	Out        io.Writer
	Err        io.Writer
}

// ParseArgs separates the ssh target from the paths the remote editor opens.
// The target is one argv element to ssh, never a fragment of a shell line.
func ParseArgs(args []string) (string, []string, error) {
	if len(args) == 0 {
		return "", nil, fmt.Errorf("usage: dmed ssh user@host [dir | files...]")
	}
	target := args[0]
	if target == "" || strings.HasPrefix(target, "-") || strings.ContainsAny(target, " \t\r\n") {
		return "", nil, fmt.Errorf("invalid ssh target %q", target)
	}
	return target, args[1:], nil
}

// Detect asks the remote host for its home and uname pair in one call. An
// unsupported pair is reported with the raw answer: guessing a binary would
// produce a much less useful "exec format error" later.
func Detect(ctx context.Context, o Options, target string) (Platform, error) {
	normalize(&o)
	out, err := o.Runner(ctx, nil, "", tool(o, "ssh"), target,
		`printf '%s\n' "$HOME"; uname -s; uname -m`)
	if err != nil {
		return Platform{}, fmt.Errorf("detect %s: %w", target, err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 3 {
		return Platform{}, fmt.Errorf("detect %s: unexpected answer %q", target, out)
	}
	home := strings.TrimSpace(lines[0])
	rawSys := strings.TrimSpace(lines[1])
	rawArch := strings.TrimSpace(lines[2])
	sys := strings.ToLower(rawSys)
	arch := strings.ToLower(rawArch)
	goos, goarch, ok := platformPair(sys, arch)
	if !ok {
		return Platform{}, fmt.Errorf("unsupported remote platform %s %s", rawSys, rawArch)
	}
	return Platform{GOOS: goos, GOARCH: goarch, Home: home}, nil
}

func platformPair(sys, arch string) (string, string, bool) {
	switch {
	case sys == "linux" && (arch == "x86_64" || arch == "amd64"):
		return "linux", "amd64", true
	case sys == "linux" && (arch == "aarch64" || arch == "arm64"):
		return "linux", "arm64", true
	case sys == "darwin" && (arch == "x86_64" || arch == "amd64"):
		return "darwin", "amd64", true
	case sys == "darwin" && arch == "arm64":
		return "darwin", "arm64", true
	case (sys == "freebsd" || sys == "openbsd" || sys == "netbsd") && (arch == "x86_64" || arch == "amd64"):
		return sys, "amd64", true
	}
	return "", "", false
}

// BinaryPath is the remote location of the uploaded binary. path.Join keeps
// forward slashes even when the client runs on Windows.
func BinaryPath(p Platform) string {
	asset := "dmed-" + p.GOOS + "-" + p.GOARCH
	if p.GOOS == "windows" {
		asset += ".exe"
	}
	return path.Join(p.Home, ".dmed", "bin", asset)
}

// EnsureBinary returns the remote path, cross-building and uploading a static
// binary when the remote copy is missing or carries a different version.
func EnsureBinary(ctx context.Context, o Options, target string, p Platform) (string, error) {
	normalize(&o)
	remote := BinaryPath(p)
	sshBin := tool(o, "ssh")
	check := "test -x " + shellQuote(remote) + " && " + shellQuote(remote) + " -v"
	if out, err := o.Runner(ctx, nil, "", sshBin, target, check); err == nil {
		if strings.TrimPrefix(strings.TrimSpace(out), "dmed ") == o.Version {
			return remote, nil
		}
	}

	root := o.ModuleRoot
	if root == "" {
		var err error
		root, err = findModuleRoot()
		if err != nil {
			return "", err
		}
	}
	tmp, err := os.MkdirTemp("", "dmed-ssh-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	local := filepath.Join(tmp, path.Base(remote))
	env := []string{"CGO_ENABLED=0", "GOOS=" + p.GOOS, "GOARCH=" + p.GOARCH}
	if _, err := o.Runner(ctx, env, root, tool(o, "go"), "build",
		"-ldflags", "-s -w -X main.version="+o.Version, "-o", local, "."); err != nil {
		return "", fmt.Errorf("build %s/%s: %w", p.GOOS, p.GOARCH, err)
	}
	if _, err := o.Runner(ctx, nil, "", sshBin, target,
		"mkdir -p "+shellQuote(path.Dir(remote))); err != nil {
		return "", fmt.Errorf("create remote bin directory: %w", err)
	}
	if _, err := o.Runner(ctx, nil, "", tool(o, "scp"), local, target+":"+shellQuote(remote)); err != nil {
		return "", fmt.Errorf("upload %s: %w", remote, err)
	}
	if _, err := o.Runner(ctx, nil, "", sshBin, target,
		"chmod 0755 "+shellQuote(remote)); err != nil {
		return "", fmt.Errorf("make %s executable: %w", remote, err)
	}
	return remote, nil
}

// Launch attaches the remote editor to the caller's TTY. The session payload
// and every remote argument are single-quoted; the target itself stays a
// separate argv to ssh so a host name is never parsed by a shell.
func Launch(ctx context.Context, o Options, target, binary, payload string, editorArgs []string) error {
	normalize(&o)
	remote := "env DMED_SESSION_CONFIG=" + shellQuote(payload) +
		" DMED_REMOTE_SESSION=1 " + shellQuote(binary)
	for _, arg := range editorArgs {
		remote += " " + shellQuote(arg)
	}
	return o.Attacher(ctx, tool(o, "ssh"), "-t", target, remote)
}

// Run is the whole subcommand: load the caller's config, detect, ensure the
// binary and attach. Both ssh and scp are checked before any side effect.
func Run(ctx context.Context, o Options, args []string) error {
	normalize(&o)
	target, editorArgs, err := ParseArgs(args)
	if err != nil {
		return err
	}
	for _, name := range []string{"ssh", "scp"} {
		if _, err := o.LookPath(name); err != nil {
			return fmt.Errorf("dmed ssh: %s is required: %w", name, err)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	payload, err := config.EncodeSession(config.Load(cwd))
	if err != nil {
		return fmt.Errorf("encode session config: %w", err)
	}
	platform, err := Detect(ctx, o, target)
	if err != nil {
		return err
	}
	binary, err := EnsureBinary(ctx, o, target, platform)
	if err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "dmed ssh: %s/%s -> %s\n", platform.GOOS, platform.GOARCH, target)
	return Launch(ctx, o, target, binary, payload, editorArgs)
}

func normalize(o *Options) {
	if o.Runner == nil {
		o.Runner = defaultRunner
	}
	if o.Attacher == nil {
		o.Attacher = defaultAttacher
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Executable == nil {
		o.Executable = os.Executable
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	if o.Version == "" {
		o.Version = "dev"
	}
}

func defaultRunner(ctx context.Context, env []string, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && stderr.Len() > 0 {
		return stdout.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), err
}

func defaultAttacher(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func tool(o Options, name string) string {
	if p, err := o.LookPath(name); err == nil && p != "" {
		return p
	}
	return name
}

func findModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("dmed ssh: no go.mod above the current directory")
		}
		dir = parent
	}
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
