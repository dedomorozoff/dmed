package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/buffer"
)

func TestFocusTreeOnStartFocusesTreeForEmptyProject(t *testing.T) {
	root := mkProj(t)
	chdir(t, t.TempDir())

	m := New(root)
	m.width, m.height = 100, 24
	if m.treeFocus {
		t.Fatal("New must not focus tree by itself")
	}
	m.FocusTreeOnStart()
	if !m.treeVisible || !m.treeFocus {
		t.Fatalf("FocusTreeOnStart must focus tree on empty project: visible=%v focus=%v", m.treeVisible, m.treeFocus)
	}
}

func TestFocusTreeOnStartSkipsWhenFileOpen(t *testing.T) {
	root := mkProj(t)
	chdir(t, t.TempDir())
	f := filepath.Join(root, "b.txt")
	m := New(f)
	m.width, m.height = 100, 24
	m.FocusTreeOnStart()
	if m.treeFocus {
		t.Fatal("FocusTreeOnStart must not steal focus when a real file is open")
	}
}

func TestTabHoverShowsCloseAndClickCloses(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	m.tabs = []tab{{buf: buffer.New(), path: "/tmp/a.go"}, {buf: buffer.New(), path: "/tmp/b.go"}}
	m.panes[0].tabIdx = 0

	if got := m.tabLabel(0); !strings.HasSuffix(got, "   ") {
		t.Fatalf("unhovered tab must reserve close slot, got %q", got)
	}

	next, _ := m.Update(tea.MouseMotionMsg{X: 2, Y: 0})
	m = next.(Model)
	if m.hoverTab != 0 || m.hoverTabClose {
		t.Fatalf("hovering tab body: hoverTab=%d close=%v", m.hoverTab, m.hoverTabClose)
	}
	if got := m.tabLabel(0); !strings.Contains(got, "×") {
		t.Fatalf("hovered tab must show close glyph, got %q", got)
	}

	// Click the close affordance (last 3 cells of the label).
	w0 := lipgloss.Width(m.tabLabel(0))
	_ = m.handleMouseClick(tea.MouseClickMsg{X: w0 - 2, Y: 0})
	if len(m.tabs) != 1 || m.tabs[0].path != "/tmp/b.go" {
		t.Fatalf("close click must close hovered tab, got %d tabs active=%q", len(m.tabs), m.tabs[0].path)
	}
}

func TestTabCloseAtXOnlyOnHoveredTab(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	m.tabs = []tab{{buf: buffer.New(), path: "/tmp/a.go"}, {buf: buffer.New(), path: "/tmp/b.go"}}
	m.panes[0].tabIdx = 0
	w0 := lipgloss.Width(m.tabLabel(0))
	// Hover second tab.
	next, _ := m.Update(tea.MouseMotionMsg{X: w0 + 1, Y: 0})
	m = next.(Model)
	if m.hoverTab != 1 {
		t.Fatalf("hoverTab=%d want 1", m.hoverTab)
	}
	// First tab should not show close glyph now.
	if strings.Contains(m.tabLabel(0), "×") {
		t.Fatal("only hovered tab shows close glyph")
	}
}

func TestSpecialViewsKeepSidebarInView(t *testing.T) {
	dir := t.TempDir()
	chdir(t, t.TempDir())
	// binary file for hex view
	bin := filepath.Join(dir, "a.bin")
	if err := os.WriteFile(bin, []byte{0x00, 0x01, 0x02, 0x03}, 0644); err != nil {
		t.Fatal(err)
	}
	m := New(dir)
	m.width, m.height = 100, 24
	if err := m.tryOpenHex(bin); err != nil {
		t.Fatalf("open hex: %v", err)
	}
	t.Cleanup(func() { m.closeHex() })
	m.treeVisible = true
	m.rebuildTree()
	view := m.View().Content
	if !strings.Contains(view, "a.bin") {
		t.Fatal("hex view must render")
	}
	if !strings.Contains(view, "│") {
		t.Fatal("sidebar must remain visible in hex view")
	}
}
