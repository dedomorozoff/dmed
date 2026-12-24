//go:build !windows

package elevate

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// RunFunc executes one child process and returns its combined output. It is
// a field on Client so tests never invoke a real sudo.
type RunFunc func(name string, args []string, stdin string, env []string) (string, error)

// Client knows how to talk to sudo and where the dmed binary lives.
type Client struct {
	LookPath   func(string) (string, error)
	Executable func() (string, error)
	Run        RunFunc
	// TempDir overrides the request directory (tests).
	TempDir string
}

// DefaultClient returns the production client.
func DefaultClient() *Client { return &Client{} }

func (c *Client) normalize() {
	if c.LookPath == nil {
		c.LookPath = exec.LookPath
	}
	if c.Executable == nil {
		c.Executable = os.Executable
	}
	if c.Run == nil {
		c.Run = runCommand
	}
}

func runCommand(name string, args []string, stdin string, env []string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Save writes newData to path through the --elevated-write helper.
//
// With an empty password it runs sudo -n: a passwordless (NOPASSWD) or
// already-cached sudo succeeds with no prompt, and a password requirement is
// reported as ErrPasswordRequired so the editor can ask the human. With a
// password it feeds sudo -S through stdin; a wrong password comes back as
// *AuthError so the prompt can stay open for a retry.
func (c *Client) Save(path string, orig []byte, origExists bool, newData []byte, password string) error {
	c.normalize()
	if len(newData) > MaxFileBytes {
		return fmt.Errorf("%s: file is too large to save with sudo (%d bytes, limit %d)", path, len(newData), MaxFileBytes)
	}
	sudo, err := c.LookPath("sudo")
	if err != nil {
		return fmt.Errorf("sudo is required to save %s: %w", path, err)
	}
	exe, err := c.Executable()
	if err != nil {
		return fmt.Errorf("locate dmed: %w", err)
	}
	req := Request{Path: path, OrigExists: origExists, New: newData}
	if origExists {
		req.OrigHash = hashHex(orig)
	}
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(c.TempDir, "dmed-elevate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	reqPath := filepath.Join(dir, "request.json")
	if err := os.WriteFile(reqPath, data, 0o600); err != nil {
		return err
	}
	// Force English diagnostics so the password-needs/auth-failure checks do
	// not depend on the server's locale.
	env := []string{"LC_ALL=C", "LANG=C"}
	if password == "" {
		out, runErr := c.Run(sudo, []string{"-n", "--", exe, HelperFlag, reqPath}, "", env)
		if runErr == nil {
			return nil
		}
		if sudoNeedsPassword(out) {
			return ErrPasswordRequired
		}
		return sudoFailure(out, runErr)
	}
	out, runErr := c.Run(sudo, []string{"-S", "-p", "", "--", exe, HelperFlag, reqPath}, password+"\n", env)
	if runErr == nil {
		return nil
	}
	if sudoAuthFailed(out) {
		detail := cleanOutput(out)
		if detail == "" {
			detail = runErr.Error()
		}
		return &AuthError{Detail: detail}
	}
	return sudoFailure(out, runErr)
}

// Save runs DefaultClient().Save; the editor calls this unless a test seam is
// installed on the model.
func Save(path string, orig []byte, origExists bool, newData []byte, password string) error {
	return DefaultClient().Save(path, orig, origExists, newData, password)
}

func sudoNeedsPassword(out string) bool {
	s := strings.ToLower(out)
	for _, p := range []string{
		"password is required",
		"terminal is required",
		"no tty present",
		"askpass",
		"must have a tty",
	} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func sudoAuthFailed(out string) bool {
	s := strings.ToLower(out)
	for _, p := range []string{
		"sorry, try again",
		"try again",
		"incorrect password",
		"authentication failure",
		"no password was provided",
	} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func sudoFailure(out string, runErr error) error {
	detail := cleanOutput(out)
	if detail == "" {
		detail = runErr.Error()
	}
	return fmt.Errorf("sudo: %s", detail)
}
