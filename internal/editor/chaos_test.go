package editor

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestChaos is the seeded fuzz the roadmap asks for: a stream of keys, clicks,
// resizes, pastes and palette commands replayed against the model — never a pty,
// so a crash is a Go panic with a reproducible seed instead of a screen
// recording.
//
// It runs only when asked (`DMED_CHAOS=1`, `make chaos`): a fuzz that fires on
// every `go test` turns one rare panic into a flaky suite. A crash prints the
// seed and the tail of the event log, which is enough to replay it:
//
//	DMED_CHAOS=1 DMED_CHAOS_SEED=17 DMED_CHAOS_STEPS=400 \
//	    go test ./internal/editor -run '^TestChaos$' -count=1 -v
func TestChaos(t *testing.T) {
	if os.Getenv("DMED_CHAOS") == "" {
		t.Skip("set DMED_CHAOS=1 (or run `make chaos`)")
	}
	isolateEditor(t)
	seeds := envInt("DMED_CHAOS_SEEDS", 40)
	steps := envInt("DMED_CHAOS_STEPS", 250)
	only := envInt("DMED_CHAOS_SEED", -1)

	ran := 0
	for seed := 0; seed < seeds; seed++ {
		if only >= 0 && only != seed {
			continue
		}
		ran++
		runChaosSeed(t, seed, steps)
	}
	if ran == 0 {
		t.Fatalf("no seed ran (DMED_CHAOS_SEED=%d, DMED_CHAOS_SEEDS=%d)", only, seeds)
	}
}

func envInt(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}

// chaosRoot is a fresh project per seed. Sharing one root made a seed's crash
// depend on the seeds before it (a random `save` edits the fixture), which is
// exactly what a reproducible seed must not do.
func chaosRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeTemp(t, root, "main.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	writeTemp(t, root, "README.md", "# Title\n\n## Install\n\ntext\n")
	writeTemp(t, root, "notes.txt", "one\n\ttwo\nthree\n")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTemp(t, root, filepath.Join("sub", "lib.go"), "package sub\n\nfunc Add(a, b int) int { return a + b }\n")
	return root
}

// chaosCommands is the palette half of the stream. It is an allowlist, not a
// denylist: a fuzz that can start a run task, install a language server or
// apply an update is a fuzz that touches the network and the disk outside its
// sandbox. What remains is every command that only moves the editor's own
// state.
var chaosCommands = map[string]bool{
	"save": true, "save_as": true, "close_tab": true, "open": true,
	"new_file": true, "new_folder": true, "finder": true, "search": true,
	"proj_search": true, "proj_replace": true, "goto_line": true,
	"word_wrap": true, "sticky": true, "breadcrumbs": true, "problems": true,
	"markdown_preview": true, "undo": true, "redo": true, "uppercase": true, "lowercase": true,
	"sort_lines": true, "trim_lines": true, "align_indent": true,
	"number_lines": true, "duplicate_line": true, "delete_line": true,
	"move_line_up": true, "move_line_down": true, "toggle_comment": true,
	"toggle_bookmark": true, "fold_toggle": true, "fold_all": true,
	"goto_definition": true, "jump_bracket": true, "col_select_toggle": true,
	"select_inside_brackets": true, "diag_next": true, "outline": true,
	"jump_back": true, "jump_forward": true, "tab_mru": true, "last_edit": true,
	"git_diff": true, "git_next": true, "git_prev": true,
	"split_v": true, "split_h": true, "pane_focus": true, "pane_close": true,
	"tree_toggle": true, "tree_rename": true, "tree_duplicate": true,
	"merge_ours": true, "merge_theirs": true, "merge_both": true,
	"run_close": true, "run_open_loc": true, "term_open_loc": true,
}

// chaosKey is one keyboard event the fuzz may press. The alphabet is small on
// purpose: every branch of keyOf (printable, control byte, named special key,
// Cyrillic layout, alt) is represented by at least one entry.
func chaosKey(rng *rand.Rand) tea.KeyPressMsg {
	letters := []rune("abcdefghijklmnopqrstuvwxyz0123456789 ./:-\t中жé")
	special := []tea.KeyPressMsg{
		{Code: tea.KeyEnter}, {Code: tea.KeyTab}, {Code: tea.KeyEscape},
		{Code: tea.KeyBackspace}, {Code: tea.KeyDelete},
		{Code: tea.KeyUp}, {Code: tea.KeyDown}, {Code: tea.KeyLeft}, {Code: tea.KeyRight},
		{Code: tea.KeyHome}, {Code: tea.KeyEnd}, {Code: tea.KeyPgUp}, {Code: tea.KeyPgDown},
		{Code: 'p', Mod: tea.ModCtrl}, {Code: 'f', Mod: tea.ModCtrl},
		{Code: 'h', Mod: tea.ModCtrl}, {Code: 's', Mod: tea.ModCtrl},
		{Code: 'b', Mod: tea.ModCtrl}, {Code: 'g', Mod: tea.ModCtrl},
		{Code: 'l', Mod: tea.ModCtrl}, {Code: 'd', Mod: tea.ModCtrl},
		{Code: 'z', Mod: tea.ModCtrl}, {Code: 'y', Mod: tea.ModCtrl},
		{Code: 'w', Mod: tea.ModCtrl}, {Code: 'k', Mod: tea.ModCtrl},
		{Code: 'z', Mod: tea.ModAlt}, {Code: 'c', Mod: tea.ModAlt},
		{Code: 'n', Mod: tea.ModAlt}, {Code: '[', Mod: tea.ModAlt},
		{Code: ']', Mod: tea.ModAlt},
	}
	if rng.Intn(10) < 6 {
		r := letters[rng.Intn(len(letters))]
		return tea.KeyPressMsg{Code: r, Text: string(r)}
	}
	return special[rng.Intn(len(special))]
}

func runChaosSeed(t *testing.T, seed, steps int) {
	t.Helper()
	root := chaosRoot(t)
	rng := rand.New(rand.NewSource(int64(seed)))
	m := New(root, filepath.Join(root, "main.go"))
	m.width, m.height = 100, 30
	// The fuzz owns the editor's state, not the network: a random palette
	// command must not reach a provider or the public fallback.
	m.cfg.AI.FreeFallback = false
	m.cfg.Editor.CheckUpdates = false

	var log []string
	record := func(label string) {
		log = append(log, label)
		if len(log) > 200 {
			log = log[len(log)-200:]
		}
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic with seed %d after %d events: %v\nevent log (%d kept):\n%s\n%s",
				seed, len(log), r, len(log), strings.Join(log, "\n"), debug.Stack())
		}
	}()

	for i := 0; i < steps; i++ {
		var msg tea.Msg
		switch n := rng.Intn(100); {
		case n < 65:
			k := chaosKey(rng)
			msg = k
			record(fmt.Sprintf("%03d key code=%v text=%q mod=%v", i, k.Code, k.Text, k.Mod))
		case n < 78:
			x, y := rng.Intn(m.width+20), rng.Intn(m.height+10)
			msg = tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
			if rng.Intn(4) == 0 {
				msg = tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseMiddle}
			}
			record(fmt.Sprintf("%03d click %d,%d", i, x, y))
		case n < 88:
			d := tea.MouseWheelUp
			if rng.Intn(2) == 0 {
				d = tea.MouseWheelDown
			}
			msg = tea.MouseWheelMsg{X: rng.Intn(m.width + 1), Y: rng.Intn(m.height + 1), Button: d}
			record(fmt.Sprintf("%03d wheel %v", i, d))
		case n < 94:
			w, h := 20+rng.Intn(140), 8+rng.Intn(50)
			msg = tea.WindowSizeMsg{Width: w, Height: h}
			record(fmt.Sprintf("%03d resize %dx%d", i, w, h))
		case n < 97:
			text := "pasted "
			for j := 0; j < rng.Intn(30); j++ {
				text += string(rune('a' + rng.Intn(26)))
			}
			if rng.Intn(3) == 0 {
				text += "\nsecond line"
			}
			msg = tea.PasteMsg{Content: text}
			record(fmt.Sprintf("%03d paste %d bytes", i, len(text)))
		default:
			cmds := m.getPaletteCommands()
			id := ""
			for tries := 0; tries < len(cmds)*2 && id == ""; tries++ {
				if c := cmds[rng.Intn(len(cmds))]; chaosCommands[c.id] {
					id = c.id
					record(fmt.Sprintf("%03d palette %s", i, id))
					_ = c.action(&m)
					_ = m.View()
				}
			}
			continue
		}
		next, _ := m.Update(msg)
		if nm, ok := next.(Model); ok {
			m = nm
		}
		// Rendering is where most layout arithmetic lives (the pane rows, the
		// panels' budgets). A model that survives Update but panics in View is
		// still a crash.
		_ = m.View()
	}
}
