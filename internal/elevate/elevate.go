// Package elevate implements the privileged half of saving a file the editor
// cannot write as the current user (a root-owned config, typically).
//
// The editor never runs as root. On a permission error it calls Save, which
// runs this same binary in its --elevated-write helper mode through sudo. The
// helper validates that the file still holds the bytes the editor opened
// (the same stale check agent.Applier performs), then rewrites the file in
// place so its inode, owner, mode and extended attributes (SELinux labels
// included) stay what the system put there. A file that did not exist is
// created through a temp file and rename.
package elevate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// HelperFlag is the argv switch the editor passes to sudo. It is handled at
// the top of main() before any editor starts.
const HelperFlag = "--elevated-write"

// MaxFileBytes bounds the content a helper request may carry. The editor's
// hex and table editors cap their own changes at tableview.EditCap; this is
// the ceiling for a plain text save, high enough for a large config or source
// file and low enough that a bad request cannot fill memory.
const MaxFileBytes = 128 << 20

// MaxRequestBytes bounds the JSON request file itself (new bytes are
// base64-encoded, so it is larger than the payload).
const MaxRequestBytes = 192 << 20

var (
	// ErrPasswordRequired is returned by Save in passwordless mode when sudo
	// needs a password. The editor answers it by asking the human.
	ErrPasswordRequired = errors.New("sudo password is required")
	// ErrStale means the file on disk no longer matches the bytes the editor
	// opened; the helper refuses to overwrite a change nobody reviewed.
	ErrStale = errors.New("file changed on disk since it was opened")
	// ErrUnsupported is returned on platforms without sudo.
	ErrUnsupported = errors.New("saving with sudo is not supported on this platform")
)

// AuthError is a sudo authentication failure (wrong password, cancelled
// PAM prompt). It is distinct from a helper failure so the editor can keep
// the password prompt open and let the human try again.
type AuthError struct {
	Detail string
}

func (e *AuthError) Error() string {
	if e.Detail == "" {
		return "sudo authentication failed"
	}
	return "sudo: " + e.Detail
}

// IsAuthError reports a wrong password or other sudo authentication refusal,
// which the editor answers by re-arming the password prompt.
func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrPasswordRequired) {
		return true
	}
	var ae *AuthError
	return errors.As(err, &ae)
}

// Request is the helper's JSON input. OrigHash is the SHA-256 of the file the
// editor opened; when OrigExists is false the path must not exist yet.
type Request struct {
	Path       string `json:"path"`
	OrigExists bool   `json:"orig_exists"`
	OrigHash   string `json:"orig_hash,omitempty"`
	New        []byte `json:"new"`
}

func hashHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Apply performs one request. It runs inside the helper (as root) and is
// deliberately free of any UI or sudo knowledge so it can be unit-tested
// unprivileged on ordinary temp files.
func Apply(req Request) error {
	path := req.Path
	if path == "" || !filepath.IsAbs(path) {
		return fmt.Errorf("invalid path %q", path)
	}
	if len(req.New) > MaxFileBytes {
		return fmt.Errorf("%s: file is too large to save with sudo (%d bytes, limit %d)", path, len(req.New), MaxFileBytes)
	}
	if req.OrigExists {
		return applyExisting(req)
	}
	return applyCreate(req)
}

func applyExisting(req Request) error {
	if req.OrigHash == "" {
		return fmt.Errorf("%s: missing original hash", req.Path)
	}
	f, err := os.OpenFile(req.Path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", req.Path)
	}
	cur, err := readLimited(f, MaxFileBytes)
	if err != nil {
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	if hashHex(cur) != req.OrigHash {
		return fmt.Errorf("%s: %w", req.Path, ErrStale)
	}
	if bytes.Equal(cur, req.New) {
		return nil
	}
	// Rewrite through the open descriptor: the inode keeps its owner, mode
	// and extended attributes (a temp-file rename would not). The original
	// bytes are put back if a write or fsync fails partway.
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		_ = restore(f, cur)
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if _, err := f.Write(req.New); err != nil {
		_ = restore(f, cur)
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if err := f.Sync(); err != nil {
		_ = restore(f, cur)
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	return nil
}

func applyCreate(req Request) error {
	if _, err := os.Lstat(req.Path); err == nil {
		return fmt.Errorf("%s: %w", req.Path, ErrStale)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	dir := filepath.Dir(req.Path)
	tmp, err := os.CreateTemp(dir, ".dmed-elev-*")
	if err != nil {
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(req.New); err != nil {
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		return fmt.Errorf("chmod %s: %w", req.Path, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", req.Path, err)
	}
	if err := os.Rename(tmpName, req.Path); err != nil {
		_ = os.Remove(tmpName)
		cleanup = false
		return fmt.Errorf("%s: %w", req.Path, err)
	}
	cleanup = false
	return nil
}

func restore(f *os.File, orig []byte) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := f.Write(orig); err != nil {
		return err
	}
	return f.Sync()
}

func readLimited(r io.Reader, max int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > max {
		return nil, fmt.Errorf("file is too large (limit %d bytes)", max)
	}
	return b, nil
}

// RunHelper is the --elevated-write entry point: read the request file named
// on the command line and apply it. The editor removes the temp directory
// after sudo returns.
func RunHelper(reqPath string) error {
	if reqPath == "" {
		return fmt.Errorf("missing request file")
	}
	info, err := os.Stat(reqPath)
	if err != nil {
		return err
	}
	if info.Size() > MaxRequestBytes {
		return fmt.Errorf("request file is too large")
	}
	f, err := os.Open(reqPath)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxRequestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > MaxRequestBytes {
		return fmt.Errorf("request file is too large")
	}
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		return fmt.Errorf("parse request: %w", err)
	}
	return Apply(req)
}

// cleanOutput collapses sudo's stderr into one readable line.
func cleanOutput(out string) string {
	out = strings.TrimSpace(strings.ReplaceAll(out, "\r\n", "\n"))
	if out == "" {
		return ""
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.Join(lines, "; ")
}
