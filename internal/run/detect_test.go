package run

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectReadsTheProjectMarkers(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module x\n")
	got := Detect(dir)
	if len(got) != 1 || got[0].Name != "test" || got[0].Command != "go test ./..." {
		t.Fatalf("Detect(go.mod) = %+v", got)
	}
	if got[0].Source != "go.mod" {
		t.Errorf("source = %q, want go.mod", got[0].Source)
	}
}

func TestDetectNpmScripts(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "package.json", `{"scripts":{"test":"jest","build":"tsc"}}`)
	got := Detect(dir)
	if len(got) != 2 {
		t.Fatalf("Detect = %+v, want test and build", got)
	}
	if got[0].Name != "test" || got[0].Command != "npm test" {
		t.Errorf("first task = %+v", got[0])
	}
	if got[1].Name != "build" || got[1].Command != "npm run build" {
		t.Errorf("second task = %+v", got[1])
	}
}

func TestDetectSkipsMissingScriptsAndBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "package.json", `{"scripts":{"lint":"eslint ."}}`)
	if got := Detect(dir); len(got) != 0 {
		t.Fatalf("Detect with no test/build script = %+v, want none", got)
	}
	writeFile(t, dir, "package.json", `{broken`)
	if got := Detect(dir); len(got) != 0 {
		t.Fatalf("Detect with broken JSON = %+v, want none", got)
	}
}

func TestDetectProposesANameOnce(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module x\n")
	writeFile(t, dir, "package.json", `{"scripts":{"test":"jest","build":"tsc"}}`)
	got := Detect(dir)
	seen := map[string]int{}
	for _, task := range got {
		seen[task.Name]++
	}
	if seen["test"] != 1 {
		t.Fatalf("test proposed %d times: %+v", seen["test"], got)
	}
	if seen["build"] != 1 {
		t.Fatalf("build proposed %d times: %+v", seen["build"], got)
	}
	if got[0].Source != "go.mod" {
		t.Errorf("first marker should win, got %+v", got[0])
	}
}

func TestDetectMakefileAndPython(t *testing.T) {
	mk := t.TempDir()
	writeFile(t, mk, "GNUmakefile", "all:\n\t@true\n")
	if got := Detect(mk); len(got) != 1 || got[0].Command != "make" || got[0].Source != "GNUmakefile" {
		t.Fatalf("Detect(GNUmakefile) = %+v", got)
	}

	py := t.TempDir()
	writeFile(t, py, "pyproject.toml", "[project]\nname='x'\n")
	if got := Detect(py); len(got) != 1 || got[0].Command != "pytest" {
		t.Fatalf("Detect(pyproject) = %+v", got)
	}
}

func TestDetectEmptyOrMissingRoot(t *testing.T) {
	if got := Detect(""); got != nil {
		t.Fatalf("Detect(\"\") = %+v", got)
	}
	if got := Detect(filepath.Join(t.TempDir(), "nope")); got != nil {
		t.Fatalf("Detect(missing) = %+v", got)
	}
	if got := Detect(t.TempDir()); len(got) != 0 {
		t.Fatalf("Detect(empty) = %+v", got)
	}
}
