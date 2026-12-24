package elevate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeReq(t *testing.T, dir string, req Request) string {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "request.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestApplyExistingRewritesInPlace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("old\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Path: path, OrigExists: true, OrigHash: hashHex([]byte("old\n")), New: []byte("new\n")}
	if err := Apply(req); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new\n" {
		t.Fatalf("content = %q, want new", got)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && after.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %o, want 640 preserved", after.Mode().Perm())
	}
	if !os.SameFile(before, after) {
		t.Fatal("rewrite must preserve the inode (and with it owner/xattrs)")
	}
}

func TestApplyExistingRejectsStale(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("changed elsewhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := Request{Path: path, OrigExists: true, OrigHash: hashHex([]byte("old\n")), New: []byte("new\n")}
	err := Apply(req)
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "changed elsewhere\n" {
		t.Fatalf("stale refusal must not write, got %q", got)
	}
}

func TestApplyCreateAndConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.conf")
	if err := Apply(Request{Path: path, New: []byte("hello")}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("content = %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("new file mode = %o, want 644", info.Mode().Perm())
	}
	// A second create must see the existing file as stale, not truncate it.
	err = Apply(Request{Path: path, New: []byte("again")})
	if !errors.Is(err, ErrStale) {
		t.Fatalf("create over existing: err = %v, want ErrStale", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "hello" {
		t.Fatalf("existing content changed: %q", got)
	}
}

func TestApplyRejectsRelativeAndOversize(t *testing.T) {
	if err := Apply(Request{Path: "relative.conf", New: []byte("x")}); err == nil {
		t.Fatal("relative path must be refused")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "big")
	if err := Apply(Request{Path: path, New: make([]byte, MaxFileBytes+1)}); err == nil {
		t.Fatal("oversize payload must be refused")
	}
}

func TestRunHelperRoundTrip(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "etc.conf")
	if err := os.WriteFile(target, []byte("a=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reqPath := writeReq(t, dir, Request{
		Path:       target,
		OrigExists: true,
		OrigHash:   hashHex([]byte("a=1\n")),
		New:        []byte("a=2\n"),
	})
	if err := RunHelper(reqPath); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "a=2\n" {
		t.Fatalf("content = %q", got)
	}
	if err := RunHelper(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing request file must fail")
	}
	if err := RunHelper(writeReq(t, dir, Request{Path: target, OrigExists: true, OrigHash: "nope", New: []byte("x")})); !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("wrong hash error = %v", err)
	}
}
