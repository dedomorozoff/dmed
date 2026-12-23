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
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"dmed/internal/config"
	"dmed/internal/update"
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
// FetchRelease downloads the latest GitHub release binary for a platform into
// dest and returns its version (seam so tests never touch the network).
type Options struct {
	Runner       func(ctx context.Context, env []string, dir, name string, args ...string) (string, error)
	Attacher     func(ctx context.Context, name string, args ...string) error
	LookPath     func(string) (string, error)
	Executable   func() (string, error)
	FetchRelease func(ctx context.Context, o Options, p Platform, dest string) (string, error)
	HTTPClient   *http.Client
	ModuleRoot   string
	Version      string
	Out          io.Writer
	Err          io.Writer
}

// ParseArgs separates the ssh target, optional port and the paths the remote
// editor opens. The target is one argv element to ssh, never a fragment of a
// shell line. Port is passed as a separate argv element too (-p for ssh, -P for
// scp) so it is never interpolated into a command string.
func ParseArgs(args []string) (target string, port string, rest []string, err error) {
	for len(args) > 0 {
		switch {
		case args[0] == "-p":
			if len(args) < 2 {
				return "", "", nil, fmt.Errorf("usage: dmed ssh [-p port] user@host [dir | files...]")
			}
			port = args[1]
			if !validPort(port) {
				return "", "", nil, fmt.Errorf("invalid ssh port %q", port)
			}
			args = args[2:]
		case strings.HasPrefix(args[0], "-p") && len(args[0]) > 2:
			port = args[0][2:]
			if !validPort(port) {
				return "", "", nil, fmt.Errorf("invalid ssh port %q", port)
			}
			args = args[1:]
		case args[0] == "--":
			args = args[1:]
			if len(args) == 0 {
				return "", "", nil, fmt.Errorf("usage: dmed ssh [-p port] user@host [dir | files...]")
			}
			target = args[0]
			args = args[1:]
			goto gotTarget
		case strings.HasPrefix(args[0], "-"):
			return "", "", nil, fmt.Errorf("unknown ssh option %q", args[0])
		default:
			target = args[0]
			args = args[1:]
			goto gotTarget
		}
	}
gotTarget:
	if target == "" || strings.HasPrefix(target, "-") || strings.ContainsAny(target, " \t\r\n") {
		if target == "" {
			return "", "", nil, fmt.Errorf("usage: dmed ssh [-p port] user@host [dir | files...]")
		}
		return "", "", nil, fmt.Errorf("invalid ssh target %q", target)
	}
	return target, port, args, nil
}

func validPort(p string) bool {
	if p == "" || len(p) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n > 0 && n <= 65535
}

// Detect asks the remote host for its home and uname pair in one call. An
// unsupported pair is reported with the raw answer: guessing a binary would
// produce a much less useful "exec format error" later.
func Detect(ctx context.Context, o Options, target, port string) (Platform, error) {
	normalize(&o)
	// Quote-safe probes: avoid nested single/double quotes because Go's
	// Windows command-line quoting can mangle them before ssh.exe sees them.
	// Each probe is one argv element passed to ssh.
	probes := []string{
		`echo $HOME; uname -s; uname -m`,
		`sh -c "echo $HOME; uname -s; uname -m"`,
		`uname -s; uname -m; echo $HOME`,
		detectCmdExeCmd(),
		detectPowerShellCmd(),
	}
	var lastOut string
	var lastErr error
	for _, probe := range probes {
		out, err := o.Runner(ctx, nil, "", tool(o, "ssh"), sshArgs(port, target, probe)...)
		p, perr := parseDetect(out)
		if err == nil && perr == nil {
			return p, nil
		}
		if err == nil && perr != nil && strings.Contains(perr.Error(), "unsupported remote platform") {
			return Platform{}, fmt.Errorf("detect %s: %w", target, perr)
		}
		if strings.TrimSpace(out) != "" {
			lastOut = out
		}
		if err != nil {
			lastErr = err
		}
	}
	if lastOut != "" {
		return Platform{}, fmt.Errorf("detect %s: unexpected answer %q (check manually: ssh -p %s %s uname -a)", target, strings.TrimSpace(lastOut), portOrDefault(port), target)
	}
	if lastErr != nil {
		return Platform{}, fmt.Errorf("detect %s: %w (check manually: ssh -p %s %s uname -a)", target, lastErr, portOrDefault(port), target)
	}
	return Platform{}, fmt.Errorf("detect %s: no platform info received (check manually: ssh -p %s %s uname -a)", target, portOrDefault(port), target)
}

func portOrDefault(port string) string {
	if port == "" {
		return "22"
	}
	return port
}

// detectPowerShellCmd is for Windows OpenSSH servers whose default shell is
// PowerShell/cmd. It prints HOME, OS and arch in the same 3-line shape.
// No embedded double quotes: Go's Windows CreateProcess quoting mangles them.
func detectPowerShellCmd() string {
	return `powershell -NoProfile -Command $h=$env:USERPROFILE; if(-not $h){$h=$env:HOME}; Write-Output $h; Write-Output windows; $a=$env:PROCESSOR_ARCHITECTURE; if($a -eq 'AMD64'){Write-Output x86_64} elseif($a -eq 'ARM64'){Write-Output arm64} else {Write-Output $a.ToLower()}`
}

// detectCmdExeCmd is a last-resort probe for cmd.exe default shells.
func detectCmdExeCmd() string {
	return `cmd.exe /C echo %USERPROFILE%& echo windows& echo %PROCESSOR_ARCHITECTURE%`
}

func parseDetect(out string) (Platform, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(out), "\r\n", "\n"), "\n")
	clean := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l != "" {
			clean = append(clean, l)
		}
	}
	if len(clean) < 3 {
		return Platform{}, fmt.Errorf("unexpected answer %q", out)
	}
	// Take the last 3 non-empty lines to tolerate banner/motd noise.
	clean = clean[len(clean)-3:]
	home := clean[0]
	rawSys := clean[1]
	rawArch := clean[2]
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

// EnsureBinary returns the remote path, uploading a binary when the remote
// copy is missing or carries a different version. The binary comes from the
// latest GitHub release for the detected platform; only when the download is
// unavailable does it fall back to cross-building the local source tree.
func EnsureBinary(ctx context.Context, o Options, target, port string, p Platform) (string, error) {
	normalize(&o)
	remote := BinaryPath(p)
	sshBin := tool(o, "ssh")
	check := "test -x " + shellQuote(remote) + " && " + shellQuote(remote) + " -v"
	if out, err := o.Runner(ctx, nil, "", sshBin, sshArgs(port, target, check)...); err == nil {
		remoteVer := strings.TrimPrefix(strings.TrimSpace(out), "dmed ")
		if remoteVer == o.Version {
			return remote, nil
		}
		// A local "dev" build has no release version to compare against: a
		// released binary already on the remote (e.g. from GitHub) is valid.
		if o.Version == "dev" && remoteVer != "" && remoteVer != "dev" {
			return remote, nil
		}
	}

	tmp, err := os.MkdirTemp("", "dmed-ssh-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	local := filepath.Join(tmp, path.Base(remote))

	fmt.Fprintf(o.Err, "dmed ssh: downloading latest release for %s/%s...\n", p.GOOS, p.GOARCH)
	version, err := o.FetchRelease(ctx, o, p, local)
	if err != nil {
		fmt.Fprintf(o.Err, "dmed ssh: release download failed (%v); cross-building local source...\n", err)
		version = o.Version
		root := o.ModuleRoot
		if root == "" {
			root, err = findModuleRoot()
			if err != nil {
				return "", err
			}
		}
		env := []string{"CGO_ENABLED=0", "GOOS=" + p.GOOS, "GOARCH=" + p.GOARCH}
		if _, err := o.Runner(ctx, env, root, tool(o, "go"), "build",
			"-ldflags", "-s -w -X main.version="+version, "-o", local, "."); err != nil {
			return "", fmt.Errorf("build %s/%s: %w", p.GOOS, p.GOARCH, err)
		}
	}
	fmt.Fprintf(o.Err, "dmed ssh: installing dmed %s for %s/%s on %s...\n", version, p.GOOS, p.GOARCH, target)
	if _, err := o.Runner(ctx, nil, "", sshBin, sshArgs(port, target, "mkdir -p "+shellQuote(path.Dir(remote)))...); err != nil {
		return "", fmt.Errorf("create remote bin directory: %w", err)
	}
	// scp is invoked directly by Go: no POSIX shell parses this argument.
	// Windows OpenSSH's scp.exe treats single quotes as literal filename
	// characters, so the remote path must not be shell-quoted.
	if _, err := o.Runner(ctx, nil, "", tool(o, "scp"), scpArgs(port, local, target+":"+remote)...); err != nil {
		return "", fmt.Errorf("upload %s: %w", remote, err)
	}
	if _, err := o.Runner(ctx, nil, "", sshBin, sshArgs(port, target, "chmod 0755 "+shellQuote(remote))...); err != nil {
		return "", fmt.Errorf("make %s executable: %w", remote, err)
	}
	return remote, nil
}

// fetchRelease downloads the latest GitHub release asset matching p into dest
// and returns the release version. It uses the same release API as `dmed update`
// (including DMED_UPDATE_URL) so the asset name and download URL cannot drift.
func fetchRelease(ctx context.Context, o Options, p Platform, dest string) (string, error) {
	client := o.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	rel, err := update.Latest(ctx, update.CheckOptions{
		CurrentVersion: o.Version,
		GOOS:           p.GOOS,
		GOARCH:         p.GOARCH,
		HTTPClient:     client,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.AssetURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", rel.AssetName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %d", rel.AssetName, resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return "", err
	}
	// Bound the download (128 MiB) so a hostile redirect cannot fill the disk.
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, 128<<20))
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n == 0 {
		return "", fmt.Errorf("download %s: empty binary", rel.AssetName)
	}
	return rel.Version, nil
}

// Launch attaches the remote editor to the caller's TTY. The session payload
// and every remote argument are single-quoted; the target itself stays a
// separate argv to ssh so a host name is never parsed by a shell.
func Launch(ctx context.Context, o Options, target, port, binary, payload string, editorArgs []string) error {
	normalize(&o)
	remote := "env DMED_SESSION_CONFIG=" + shellQuote(payload) +
		" DMED_REMOTE_SESSION=1 " + shellQuote(binary)
	for _, arg := range editorArgs {
		remote += " " + shellQuote(arg)
	}
	return o.Attacher(ctx, tool(o, "ssh"), sshArgs(port, target, remote, "-t")...)
}

// Run is the whole subcommand: load the caller's config, detect, ensure the
// binary and attach. Both ssh and scp are checked before any side effect.
func Run(ctx context.Context, o Options, args []string) error {
	normalize(&o)
	target, port, editorArgs, err := ParseArgs(args)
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
	fmt.Fprintf(o.Err, "dmed ssh: connecting to %s...\n", target)
	platform, err := Detect(ctx, o, target, port)
	if err != nil {
		return err
	}
	binary, err := EnsureBinary(ctx, o, target, port, platform)
	if err != nil {
		return err
	}
	fmt.Fprintf(o.Out, "dmed ssh: %s/%s -> %s\n", platform.GOOS, platform.GOARCH, target)
	return Launch(ctx, o, target, port, binary, payload, editorArgs)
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
	if o.FetchRelease == nil {
		o.FetchRelease = fetchRelease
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
	cmd.Stdin = os.Stdin
	cmd.Stdout = &stdout
	// Let ssh/scp prompt on the terminal (password/host key) instead of hanging
	// with a captured stderr pipe; tee stderr so it stays visible live and is
	// also available for error messages.
	cmd.Stderr = io.MultiWriter(&stderr, os.Stderr)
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

// sshArgs builds argv for ssh. Extra flags (like "-t") are placed before the
// target. The remote command, when non-empty, is the final argument.
func sshArgs(port, target, remoteCmd string, flags ...string) []string {
	args := make([]string, 0, 4+len(flags))
	args = append(args, flags...)
	if port != "" {
		args = append(args, "-p", port)
	}
	args = append(args, target)
	if remoteCmd != "" {
		args = append(args, remoteCmd)
	}
	return args
}

// scpArgs builds argv for scp. scp uses -P (capital) for port.
func scpArgs(port string, parts ...string) []string {
	args := make([]string, 0, 2+len(parts))
	if port != "" {
		args = append(args, "-P", port)
	}
	args = append(args, parts...)
	return args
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
