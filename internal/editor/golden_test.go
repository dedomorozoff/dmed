package editor

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// The model-level screen tests are the pty harness's cheaper sibling: the same
// painted frame, without a built binary, a pseudo-terminal or a window. They
// exist for the things a pty cannot state — a golden screen at a fixed size
// (the layout of every panel is a text contract), and the fact that the model
// answers the same chord whichever terminal encoding carried it.
//
// Run with -update to rewrite the goldens after a deliberate layout change:
//
//	go test ./internal/editor -run TestGoldenScreens -update

var updateGolden = flag.Bool("update", false, "rewrite the golden screens under testdata/screens")

// screenModel feeds the model like the program loop does, one message at a
// time. Commands are dropped: a golden screen is about what is painted now, not
// about the background work that will land later (the syntax pass, the tree
// walk). A message that needs a reply is still recorded by the model's own
// state, which is what the next key reads.
func screenModel(m Model, msgs ...tea.Msg) Model {
	for _, msg := range msgs {
		next, _ := m.Update(msg)
		if nm, ok := next.(Model); ok {
			m = nm
		}
	}
	return m
}

func screenText(m Model) string {
	return strings.TrimRight(stripANSI(m.View().Content), "\n")
}

// sanitizeScreen removes the temp directory from a frame before it becomes a
// golden. The tab bar names the file by its absolute path, and a path that
// changes per run would make the golden untestable — the layout is the
// contract, not the directory the test happened to use.
func sanitizeScreen(s, dir string) string {
	if dir == "" {
		return s
	}
	s = strings.ReplaceAll(s, filepath.ToSlash(dir), "<dir>")
	s = strings.ReplaceAll(s, dir, "<dir>")
	return s
}

func goldenScreen(t *testing.T, base, name, got string) {
	t.Helper()
	path := filepath.Join(base, "testdata", "screens", name+".golden")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s (run with -update to create it): %v", path, err)
	}
	// Git's autocrlf hands a Windows checkout CRLF, while the file is committed
	// with LF. Comparing bytes would fail every screen on a Windows box for a
	// reason that has nothing to do with the editor, so the checkout is
	// normalized before it is compared.
	wantText := strings.TrimRight(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n")
	if got != wantText {
		os.WriteFile(filepath.Join(os.TempDir(), "dmed-screen-"+name+".got"), []byte(got), 0o644)
		t.Errorf("screen %s differs from the golden.\n--- got ---\n%s\n--- want ---\n%s", name, got, wantText)
	}
}

// isolateEditor points the model at an empty home directory, so a developer's
// ~/.dmed.conf (a language, a theme, a plugin) cannot repaint a golden screen.
// The pty harness has the same problem and solves it the same way.
func isolateEditor(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	for _, k := range []string{"DMED_LANG", "DMED_AI_CONSENT", "DMED_PROVIDER", "DMED_MODEL", "DMED_API_KEY", "DMED_OLLAMA_URL"} {
		t.Setenv(k, "")
	}
}

func TestGoldenScreens(t *testing.T) {
	isolateEditor(t)
	base, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeTemp(t, dir, "hello.go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n")
	// The model names a tab by the path it was handed, so the screens are built
	// inside the temp directory with a bare file name: a random absolute path
	// would be truncated at a different cell on every run, and a golden that
	// depends on the length of TempDir is not a golden.
	t.Chdir(dir)

	cases := []struct {
		name  string
		build func() Model
		msgs  []tea.Msg
	}{
		{
			name:  "empty-80x24",
			build: func() Model { return New() },
			msgs:  []tea.Msg{tea.WindowSizeMsg{Width: 80, Height: 24}},
		},
		{
			name:  "file-100x30",
			build: func() Model { return New("hello.go") },
			msgs: []tea.Msg{
				tea.WindowSizeMsg{Width: 100, Height: 30},
				// Down into the function body: the breadcrumb strip has nothing
				// to name on the `package` line, and the point of the screen is
				// the chain it paints once the caret is inside a declaration.
				tea.KeyPressMsg{Code: tea.KeyDown},
				tea.KeyPressMsg{Code: tea.KeyDown},
				tea.KeyPressMsg{Code: tea.KeyDown},
			},
		},
		{
			name:  "narrow-40x14",
			build: func() Model { return New("hello.go") },
			msgs:  []tea.Msg{tea.WindowSizeMsg{Width: 40, Height: 14}},
		},
		{
			name:  "palette-80x24",
			build: func() Model { return New() },
			msgs:  []tea.Msg{tea.WindowSizeMsg{Width: 80, Height: 24}, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := sanitizeScreen(screenText(screenModel(c.build(), c.msgs...)), dir)
			if got == "" {
				t.Fatal("the model painted nothing")
			}
			goldenScreen(t, base, c.name, got)
		})
	}
}

// TestScreenAnswersEveryEncodingOfCtrlP is the capability matrix a pty cannot
// fake: the same chord arrives from a Kitty-protocol terminal as a key code
// with a modifier, from a Windows console as a bundled Text control byte, and
// from a bare terminal as the control byte itself. The model normalizes all
// three through keyOf, so the painted answer must be the same palette.
func TestScreenAnswersEveryEncodingOfCtrlP(t *testing.T) {
	isolateEditor(t)
	encodings := map[string]tea.KeyPressMsg{
		"kitty":       {Code: 'p', Mod: tea.ModCtrl},
		"win32-text":  {Code: 'p', Text: "\x10"},
		"raw-control": {Code: tea.KeyEscape, Text: "\x10"},
	}
	for name, msg := range encodings {
		m := screenModel(New(), tea.WindowSizeMsg{Width: 80, Height: 24}, msg)
		plain := screenText(m)
		if !strings.Contains(plain, " > ") {
			t.Errorf("%s: Ctrl+P did not open the palette:\n%s", name, plain)
		}
	}
}
