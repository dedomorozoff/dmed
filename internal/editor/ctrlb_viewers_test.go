package editor

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/logview"
	"dmed/internal/vcs"
)

// TestCtrlBFocusesTreeFromFullScreenViewers pins the fix for viewers that
// compose with the sidebar: hex, table, SQLite, log and diff views are drawn
// beside the project tree now, so Ctrl+B has to hand the keyboard to the tree
// instead of letting the viewer keep swallowing arrow keys. Esc returns the
// keys to the still-open viewer.
func TestCtrlBFocusesTreeFromFullScreenViewers(t *testing.T) {
	cases := []struct {
		name string
		// setup returns a model with the viewer open over a project tree.
		setup func(t *testing.T) Model
		// open reports whether the viewer is still open.
		open func(m Model) bool
		// moved reports whether the viewer consumed the Down key.
		moved func(m Model) bool
	}{
		{
			name: "hex",
			setup: func(t *testing.T) Model {
				root := mkProj(t)
				writeTemp(t, root, "blob.bin", string(make([]byte, 64)))
				m := New(root)
				m.openPath(filepath.Join(root, "blob.bin"))
				t.Cleanup(func() {
					if m.hexReader != nil {
						_ = m.hexReader.Close()
					}
				})
				return m
			},
			open:  func(m Model) bool { return m.hexOpen },
			moved: func(m Model) bool { return m.hexRow != 0 },
		},
		{
			name: "table",
			setup: func(t *testing.T) Model {
				root := mkProj(t)
				writeTemp(t, root, "people.csv", "name,age\nalex,30\nbob,40\n")
				m := New(root)
				m.openPath(filepath.Join(root, "people.csv"))
				t.Cleanup(func() {
					if m.tblReader != nil {
						_ = m.tblReader.Close()
					}
				})
				return m
			},
			open:  func(m Model) bool { return m.tblOpen },
			moved: func(m Model) bool { return m.tblRow != 0 },
		},
		{
			name: "sqlite",
			setup: func(t *testing.T) Model {
				root := mkProj(t)
				m := New(root)
				m.width, m.height = 100, 24
				m.openPath(newSqliteFile(t))
				t.Cleanup(func() {
					if m.sqlDB != nil {
						m.sqlDB.Close()
					}
				})
				return m
			},
			open:  func(m Model) bool { return m.sqlOpen },
			moved: func(m Model) bool { return m.sqlRow != 0 },
		},
		{
			name: "log",
			setup: func(t *testing.T) Model {
				root := mkProj(t)
				m := New(root)
				m.logOpen = true
				m.logRows = make([]logview.Record, 5)
				return m
			},
			open:  func(m Model) bool { return m.logOpen },
			moved: func(m Model) bool { return m.logSel != 0 },
		},
		{
			name: "diff",
			setup: func(t *testing.T) Model {
				root := mkProj(t)
				m := New(root)
				m.diffViewOpen = true
				m.diffRows = make([]vcs.DiffRow, 60)
				return m
			},
			open:  func(m Model) bool { return m.diffViewOpen },
			moved: func(m Model) bool { return m.diffOffsetY != 0 },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.setup(t)
			if !tc.open(m) {
				t.Fatal("setup: the viewer did not open")
			}
			m.width, m.height = 100, 24
			if !m.treeVisible || len(m.treeRows) < 2 {
				t.Fatalf("setup: want a visible tree with rows, visible=%v rows=%d", m.treeVisible, len(m.treeRows))
			}
			if m.treeFocus {
				t.Fatal("setup: the tree must start unfocused")
			}

			m = press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
			if !m.treeFocus {
				t.Fatal("ctrl+b must move keyboard focus into the project tree")
			}
			if !tc.open(m) {
				t.Fatal("ctrl+b must leave the viewer open")
			}

			sel := m.treeSel
			m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
			if m.treeSel == sel {
				t.Fatal("down must move the tree cursor while the viewer stays open")
			}
			if tc.moved(m) {
				t.Fatal("the viewer must not consume arrows while the tree owns the keyboard")
			}

			m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
			if m.treeFocus {
				t.Fatal("esc must return the keyboard to the viewer")
			}
			if !tc.open(m) {
				t.Fatal("esc on the tree must not close the viewer")
			}
			m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
			if !tc.moved(m) {
				t.Fatal("after esc the viewer must receive arrows again")
			}
		})
	}
}

// The Agents rail takes the sidebar ahead of the tree; Ctrl+B switches it back
// to the tree the same way it leaves the Git panel (background tasks keep
// running, only the panel closes).
// A file shown in a full-screen viewer is a tab like any other: switching to
// another file closes the viewer, and coming back reopens it for that tab.
func TestViewerTabsFollowFocus(t *testing.T) {
	root := mkProj(t)
	blob := writeTemp(t, root, "blob.bin", string(make([]byte, 64)))
	text := writeTemp(t, root, "note.txt", "hello\n")
	m := New(root)
	m.width, m.height = 100, 24
	t.Cleanup(func() {
		if m.hexReader != nil {
			_ = m.hexReader.Close()
		}
	})
	m.openPath(blob)
	if !m.hexOpen || len(m.tabs) != 2 || m.tabs[1].path != blob {
		t.Fatalf("setup: hex=%v tabs=%+v", m.hexOpen, m.tabs)
	}
	m.openPath(text)
	if m.hexOpen {
		t.Fatal("opening another file must close the hex viewer")
	}
	m.setActiveTab(2) // note.txt
	if m.hexOpen {
		t.Fatal("a text tab must not reopen the hex viewer")
	}
	m.setActiveTab(1) // blob.bin
	if !m.hexOpen || m.hexPath != blob {
		t.Fatalf("returning to the blob tab must reopen its viewer: open=%v path=%q", m.hexOpen, m.hexPath)
	}
}

func TestCtrlBSwitchesAgentPanelBackToTree(t *testing.T) {
	root := mkProj(t)
	m := New(root)
	m.width, m.height = 100, 24
	m.agentOpen = true
	m.agentFocus = true

	m = press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	if m.agentOpen || m.agentFocus {
		t.Fatal("ctrl+b must close the Agents rail so the project tree can show")
	}
	if !m.treeVisible || !m.treeFocus {
		t.Fatalf("ctrl+b must show and focus the project tree: visible=%v focus=%v", m.treeVisible, m.treeFocus)
	}
	sel := m.treeSel
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	if m.treeSel == sel {
		t.Fatal("down must move the tree cursor after switching from Agents")
	}
}

// A file opened from the focused tree replaces the viewer overlay with the
// file the user picked, the same way opening a file from any other panel does.
func TestTreeOpeningAFileLeavesViewerForTheFile(t *testing.T) {
	root := mkProj(t)
	writeTemp(t, root, "blob.bin", string(make([]byte, 32)))

	m := New(root)
	m.width, m.height = 100, 24
	m.openPath(filepath.Join(root, "blob.bin"))
	if !m.hexOpen {
		t.Fatal("setup: the binary must open the hex viewer")
	}
	t.Cleanup(func() {
		if m.hexReader != nil {
			_ = m.hexReader.Close()
		}
	})

	m = press(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
	// Rows are [sub/, b.txt]; move to b.txt.
	m.treeSel = 1
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.hexOpen {
		t.Fatal("opening a text file from the tree must close the hex viewer")
	}
	if m.treeFocus {
		t.Fatal("opening a file returns focus to the editor")
	}
	rows := plainRows(m.View().Content)
	if got := strings.Join(rows, "\n"); !strings.Contains(got, "bee") {
		t.Fatalf("the opened file must be on screen:\n%s", got)
	}
}
