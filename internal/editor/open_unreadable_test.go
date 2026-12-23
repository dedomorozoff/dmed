package editor

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestOpenUnreadableFileReportsError pins the fix for a permission-denied file
// (e.g. a root-owned config.yaml): openPath used to mistake the failed text
// probe for a binary and reported "binary file not supported", sending the
// human to a hex grid that could not read it either.
func TestOpenUnreadableFileReportsError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 000 does not deny read access to the owner on Windows")
	}
	root := mkProj(t)
	p := filepath.Join(root, "config.yaml")
	writeTemp(t, root, "config.yaml", "key: value\n")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0644) })
	if f, err := os.Open(p); err == nil {
		_ = f.Close()
		t.Skip("running as a user that can read mode-000 files")
	}

	m := New(root)
	before := len(m.tabs)
	m.openPath(p)
	if !strings.Contains(m.msg, "open failed:") {
		t.Fatalf("unreadable file must report the open error, got %q", m.msg)
	}
	if strings.Contains(m.msg, "binary file not supported") {
		t.Fatalf("unreadable file must not be called binary: %q", m.msg)
	}
	// New's initial untitled tab is expected; the unreadable path must not add
	// another one.
	if len(m.tabs) != before {
		t.Fatalf("unreadable file added a tab: had %d, now %d: %+v", before, len(m.tabs), m.tabs)
	}
	want := normalizePath(m.baseDir(), p)
	for _, tab := range m.tabs {
		if tab.path == want {
			t.Fatalf("unreadable file got a tab: %+v", tab)
		}
	}
}
