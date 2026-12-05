package run

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// ModulePath reads the module line of dir/go.mod ("" when there is none).
// It is what turns a `go test` import path back into a directory: the location
// a failing test prints is relative to its package, not to the project root.
func ModulePath(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "module"); ok {
			rest = strings.TrimSpace(rest)
			rest = strings.Trim(rest, "\"")
			return rest
		}
	}
	return ""
}

// Detect proposes the tasks a project obviously has: the marker file is the
// evidence, the command is the convention. It reads the project root only,
// never executes anything and never looks above the root.
//
// A name is proposed once — the first marker wins — because two tasks called
// "test" in one picker is a choice the user cannot make. Config tasks are not
// merged here: the editor adds them ahead of this list and a config task with
// the same name shadows the detected one.
func Detect(root string) []Task {
	if root == "" {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	files := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			files[e.Name()] = true
		}
	}

	var out []Task
	seen := make(map[string]bool)
	add := func(name, command, source string) {
		if name == "" || command == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, Task{Name: name, Command: command, Source: source})
	}

	if files["go.mod"] {
		add("test", "go test ./...", "go.mod")
	}
	if files["Cargo.toml"] {
		add("test", "cargo test", "Cargo.toml")
	}
	if files["package.json"] {
		scripts := packageScripts(filepath.Join(root, "package.json"))
		if _, ok := scripts["test"]; ok {
			add("test", "npm test", "package.json")
		}
		if _, ok := scripts["build"]; ok {
			add("build", "npm run build", "package.json")
		}
	}
	for _, name := range []string{"GNUmakefile", "Makefile", "makefile"} {
		if files[name] {
			add("build", "make", name)
			break
		}
	}
	if files["pyproject.toml"] {
		add("test", "pytest", "pyproject.toml")
	}
	if files["setup.py"] {
		add("test", "pytest", "setup.py")
	}
	return out
}

// packageScripts returns the npm scripts of a package.json, or nil when the
// file cannot be read or parsed. A malformed manifest is not a project-wide
// failure: it just means npm offers no task.
func packageScripts(path string) map[string]string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil
	}
	return pkg.Scripts
}
