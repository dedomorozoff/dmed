package editor

import (
	"sort"
	"strings"
	"testing"
)

// DumpPalette is what `exec "<title>"` in a script points at: a title copied by
// hand out of a running palette is easy to get wrong (and changes with the UI
// language), so the CLI prints the list instead. The test pins both that the
// list is sorted command titles and that it follows the configured language.
func TestDumpPaletteListsExecTitles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DMED_LANG", "en")

	out := DumpPalette()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) < 10 {
		t.Fatalf("DumpPalette returned %d titles:\n%s", len(lines), out)
	}
	if !sort.StringsAreSorted(lines) {
		t.Errorf("palette titles are not sorted:\n%s", out)
	}
	has := func(want string) bool {
		for _, line := range lines {
			if line == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"File: Save", "App: Quit Editor"} {
		if !has(want) {
			t.Errorf("DumpPalette does not list %q:\n%s", want, out)
		}
	}

	t.Setenv("DMED_LANG", "ru")
	out = DumpPalette()
	if !strings.Contains(out, "Файл: Сохранить") {
		t.Errorf("DumpPalette did not follow [ui] lang=ru:\n%s", out)
	}
}
