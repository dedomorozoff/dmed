// Package verify checks a proposed file series before it reaches diff review.
//
// It never writes into the project and never applies a change. Go files are
// parsed in memory, and the rest of the package is type-checked by the Go
// toolchain through `go vet -overlay`, which substitutes the proposed bytes
// for the files on disk without touching them. That is what lets a compile
// error go back to the model instead of to the human.
//
// The package is TUI-free on purpose: what a checker says is a value, and it
// is asserted by tests without an editor or a fake screen.
package verify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"dmed/internal/run"
)

const (
	// DefaultTimeout bounds one whole check. A proposal that makes the
	// toolchain spin is a check that did not answer, not a reason to keep the
	// chat waiting.
	DefaultTimeout = 20 * time.Second
	// maxDiagnostics caps what one check feeds back. A package that fails to
	// compile can produce a hundred errors; the first twenty are the ones the
	// model can act on, and the rest would only crowd the context window.
	maxDiagnostics = 20
	// maxPackages bounds one invocation. A proposal that touches fifty
	// packages is a refactor, and vetting all of them behind the chat is not a
	// verification step anymore.
	maxPackages = 8
)

// Change is one proposed file, already resolved to the path the editor will
// write. New is the complete proposed content.
type Change struct {
	Path string
	New  string
}

// Diagnostic is one error the check found, positioned in the *proposed* file.
type Diagnostic struct {
	Path    string
	Line    int // 1-based
	Col     int // 1-based
	Message string
}

// Report is what one check answered. Checked counts the files a checker
// actually looked at; Skipped counts the ones no checker covers (today every
// extension but .go). Note explains a check that could not run or could only
// run in part — a note is not an error.
type Report struct {
	Diagnostics []Diagnostic
	Checked     int
	Skipped     int
	Note        string
	Truncated   bool
}

// Options carries the seams a test needs. The zero value runs the real go
// command with DefaultTimeout.
type Options struct {
	GoBinary string
	Timeout  time.Duration
	LookPath func(string) (string, error)
	// Run executes one go command; nil uses os/exec with the editor's
	// environment plus GOPROXY=off. It is a seam, not a policy hook.
	Run func(ctx context.Context, dir, name string, args ...string) (string, error)
}

func (o Options) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return DefaultTimeout
}

func (o Options) lookPath(name string) (string, error) {
	if o.LookPath != nil {
		return o.LookPath(name)
	}
	return exec.LookPath(name)
}

func (o Options) run(ctx context.Context, dir, name string, args ...string) (string, error) {
	if o.Run != nil {
		return o.Run(ctx, dir, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	// A self-check is automatic; it must not reach the network or update the
	// module files. A module that is not in the cache yet is reported as a note
	// instead, and the next ordinary build (or a `[run]` task) populates it.
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOTOOLCHAIN=local")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Check parses every proposed Go file and type-checks the packages they belong
// to. It never returns an error: a check that could not run says so in Note.
func Check(ctx context.Context, root string, changes []Change, opts Options) Report {
	ctx, cancel := context.WithTimeout(ctx, opts.timeout())
	defer cancel()

	rep := Report{}
	contents := mergeChanges(root, changes)
	paths := make([]string, 0, len(contents))
	for p := range contents {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var goFiles []string
	for _, p := range paths {
		if !strings.EqualFold(filepath.Ext(p), ".go") {
			rep.Skipped++
			continue
		}
		rep.Checked++
		goFiles = append(goFiles, p)
		rep.Diagnostics = append(rep.Diagnostics, parseGo(p, contents[p])...)
	}

	switch {
	case len(goFiles) == 0:
		// Nothing this package can answer; a note here would be noise on every
		// Markdown edit.
	case len(rep.Diagnostics) > 0:
		// A syntax error is the first error the compiler would report too.
		// Running vet on it would only repeat the same line in different
		// words, and the model needs the position, not two spellings of it.
		rep.Note = "syntax errors; the compiler was not run"
	default:
		vet := vetPackages(ctx, root, contents, goFiles, opts)
		rep.Diagnostics = append(rep.Diagnostics, vet.Diagnostics...)
		rep.Note = vet.Note
	}

	if ctx.Err() != nil && rep.Note == "" {
		rep.Note = "timed out before the compiler answered"
	}

	rep.normalize()
	return rep
}

// CheckTests reruns the last failed plain `go test` task against the proposal,
// narrowed to the tests that failed. The overlay is the same one a compile
// check uses: the toolchain reads the proposed bytes while the working tree
// stays untouched. Anything but a plain, unfiltered `go test` is refused —
// rewriting a user's shell line would change what the task means without
// saying so. A check that cannot answer says why in Note, never in an error.
func CheckTests(ctx context.Context, root, command string, changes []Change, failed []string, opts Options) Report {
	rep := Report{}
	if len(failed) == 0 || !strings.HasPrefix(strings.TrimSpace(command), "go test") {
		rep.Note = "no plain Go test to rerun"
		return rep
	}
	argv, ok := run.RerunFailedArgv(command, failed)
	if !ok {
		rep.Note = "the last failed task is not a plain go test"
		return rep
	}
	contents := mergeChanges(root, changes)
	paths := make([]string, 0, len(contents))
	for p := range contents {
		if strings.EqualFold(filepath.Ext(p), ".go") {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		rep.Note = "no Go files in the proposal"
		return rep
	}
	sort.Strings(paths)

	tmp, err := os.MkdirTemp("", "dmed-verify-test-")
	if err != nil {
		rep.Note = "verification workspace: " + err.Error()
		return rep
	}
	defer os.RemoveAll(tmp)
	overlay, ovPath, err := writeOverlay(tmp, contents, paths)
	if err != nil {
		rep.Note = err.Error()
		return rep
	}

	// The overlay flag goes straight after `test`, before the narrowed
	// command's arguments. No shell here: a command string passed to `cmd /c`
	// cannot carry quotes (Go escapes them for CommandLineToArgvW, cmd.exe
	// parses the raw line its own way), so a quoted temp path reached go with
	// the quotes still in it and every Windows rerun was a silent no-op.
	// Each argument is handed to exec directly instead, spaces or not.
	bin := opts.GoBinary
	if bin == "" {
		bin = "go"
	}
	args := make([]string, 0, len(argv)+1)
	args = append(args, argv[0], "-overlay="+ovPath)
	args = append(args, argv[1:]...)
	out, runErr := opts.run(ctx, root, bin, args...)
	rep.Diagnostics = parseTestFailures(out, root, overlay)
	if runErr != nil && len(rep.Diagnostics) == 0 && rep.Note == "" {
		rep.Note = firstLine(out)
		if rep.Note == "" {
			rep.Note = runErr.Error()
		}
	}
	if ctx.Err() != nil && rep.Note == "" {
		rep.Note = "timed out before the tests answered"
	}
	rep.normalize()
	return rep
}

// parseTestFailures turns the failed results of a test run into diagnostics
// against the proposed paths. A location without a resolvable file is dropped:
// guessing which package a bare name came from would open the wrong file.
func parseTestFailures(out, root string, overlay map[string]string) []Diagnostic {
	tr := run.ParseTests(strings.Split(out, "\n"))
	module := moduleName(root)
	// overlay maps proposed -> staging. A diagnostic must name the proposed
	// file: the staging copy is deleted as soon as this check returns. Index
	// the proposed side case-insensitively so a path go echoes with different
	// case still resolves on Windows.
	proposed := make(map[string]string, len(overlay))
	for orig := range overlay {
		proposed[pathKey(orig)] = orig
	}
	var diags []Diagnostic
	for _, res := range tr.Results {
		if res.Status != run.TestFailed || res.File == "" {
			continue
		}
		path := resolveTestFile(root, module, res.File, res.Pkg, proposed)
		if path == "" {
			continue
		}
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			msg = "test failed: " + res.Name
		}
		line := res.Line
		if line < 1 {
			line = 1
		}
		diags = append(diags, Diagnostic{Path: path, Line: line, Col: 1, Message: msg})
	}
	return diags
}

func resolveTestFile(root, module, file, pkg string, proposed map[string]string) string {
	if module != "" && pkg != "" && (pkg == module || strings.HasPrefix(pkg, module+"/")) {
		rel := strings.TrimPrefix(strings.TrimPrefix(pkg, module), "/")
		p := filepath.Join(root, filepath.FromSlash(rel), filepath.FromSlash(file))
		if orig, ok := proposed[pathKey(p)]; ok {
			return orig
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	// A panic or a truncated summary can leave the package unnamed, or the
	// package may belong to a nested module. A unique base-name match among
	// the proposed files is still honest; two candidates are not, so say
	// nothing rather than point at one of them. The proposed side is used
	// here too: a new file has no bytes on disk for os.Stat to find.
	var matches []string
	for _, orig := range proposed {
		if strings.EqualFold(filepath.Base(orig), filepath.Base(file)) {
			matches = append(matches, orig)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

func moduleName(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module "))
		}
	}
	return ""
}

// mergeChanges folds repeated proposals for one path into the last one, which
// is what a review of that path would show. A relative path is resolved
// against the project root, never the process working directory.
func mergeChanges(root string, changes []Change) map[string]string {
	out := make(map[string]string, len(changes))
	for _, ch := range changes {
		p := ch.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		out[filepath.Clean(p)] = ch.New
	}
	return out
}

// parseGo is the cheap half: it answers "does this even parse" with positions,
// needs no toolchain and no module, and runs in microseconds.
func parseGo(path, src string) []Diagnostic {
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, path, src, parser.AllErrors)
	if err == nil {
		return nil
	}
	var out []Diagnostic
	var list scanner.ErrorList
	if errors.As(err, &list) {
		for _, e := range list {
			out = append(out, Diagnostic{Path: path, Line: e.Pos.Line, Col: e.Pos.Column, Message: e.Msg})
		}
	}
	if len(out) == 0 {
		out = append(out, Diagnostic{Path: path, Line: 1, Col: 1, Message: err.Error()})
	}
	return out
}

// writeOverlay stages the proposed bytes inside a temporary workspace and
// writes the JSON map the Go toolchain reads with -overlay. Both checks use it,
// so a compile check and a failed-test rerun see exactly the same proposal.
func writeOverlay(tmp string, contents map[string]string, paths []string) (map[string]string, string, error) {
	overlay := make(map[string]string, len(paths))
	for i, p := range paths {
		dir := filepath.Join(tmp, fmt.Sprintf("f%d", i))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, "", fmt.Errorf("verification workspace: %w", err)
		}
		dst := filepath.Join(dir, filepath.Base(p))
		if err := os.WriteFile(dst, []byte(contents[p]), 0o600); err != nil {
			return nil, "", fmt.Errorf("verification workspace: %w", err)
		}
		overlay[p] = dst
	}
	data, err := json.Marshal(map[string]any{"Replace": overlay})
	if err != nil {
		return nil, "", fmt.Errorf("overlay: %w", err)
	}
	ovPath := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(ovPath, data, 0o600); err != nil {
		return nil, "", fmt.Errorf("overlay: %w", err)
	}
	return overlay, ovPath, nil
}

// vetPackages runs one `go vet -overlay` per module that owns a changed file.
// The overlay is the whole trick: the toolchain sees the proposal as the
// package's source while every byte on disk stays what it was.
func vetPackages(ctx context.Context, root string, contents map[string]string, goFiles []string, opts Options) Report {
	rep := Report{}

	type group struct {
		root string
		dirs map[string]bool
	}
	groups := map[string]*group{}
	var order []string
	for _, p := range goFiles {
		dir := filepath.Dir(p)
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			rep.Note = "a new directory is not compiled: " + relTo(root, dir)
			continue
		}
		mr := moduleRoot(dir)
		if mr == "" {
			rep.Note = "no go.mod above " + relTo(root, dir)
			continue
		}
		g := groups[mr]
		if g == nil {
			g = &group{root: mr, dirs: map[string]bool{}}
			groups[mr] = g
			order = append(order, mr)
		}
		g.dirs[dir] = true
	}
	if len(groups) == 0 {
		if rep.Note == "" {
			rep.Note = "no existing Go package to compile"
		}
		return rep
	}

	bin := opts.GoBinary
	if bin == "" {
		bin = "go"
	}
	if _, err := opts.lookPath(bin); err != nil {
		rep.Note = "go not found; only syntax was checked"
		return rep
	}

	tmp, err := os.MkdirTemp("", "dmed-verify-")
	if err != nil {
		rep.Note = "verification workspace: " + err.Error()
		return rep
	}
	defer os.RemoveAll(tmp)

	overlay, ovPath, err := writeOverlay(tmp, contents, goFiles)
	if err != nil {
		rep.Note = err.Error()
		return rep
	}

	sort.Strings(order)
	for _, mr := range order {
		g := groups[mr]
		pkgs := make([]string, 0, len(g.dirs))
		for dir := range g.dirs {
			rel, err := filepath.Rel(mr, dir)
			if err != nil {
				continue
			}
			if rel == "." {
				pkgs = append(pkgs, ".")
			} else {
				pkgs = append(pkgs, "./"+filepath.ToSlash(rel))
			}
		}
		sort.Strings(pkgs)
		if len(pkgs) > maxPackages {
			rep.Note = fmt.Sprintf("checked %d of %d packages", maxPackages, len(pkgs))
			pkgs = pkgs[:maxPackages]
		}
		args := append([]string{"vet", "-mod=readonly", "-overlay=" + ovPath}, pkgs...)
		out, runErr := opts.run(ctx, mr, bin, args...)
		diags := parseVet(out, mr, overlay, g.dirs)
		rep.Diagnostics = append(rep.Diagnostics, diags...)
		if ctx.Err() != nil {
			if rep.Note == "" {
				rep.Note = "timed out before the compiler answered"
			}
			break
		}
		if runErr != nil && len(diags) == 0 && rep.Note == "" {
			rep.Note = firstLine(out)
			if rep.Note == "" {
				rep.Note = runErr.Error()
			}
		}
	}
	return rep
}

// parseVet turns the toolchain's output into diagnostics against the proposed
// paths. The compiler names the overlay's backing file, not the file the
// editor knows, so the mapping back is the whole job of this function.
func parseVet(out, moduleRoot string, overlay map[string]string, dirs map[string]bool) []Diagnostic {
	back := make(map[string]string, len(overlay))
	for orig, tmp := range overlay {
		back[pathKey(tmp)] = orig
	}
	inPackage := func(p string) bool {
		for dir := range dirs {
			if within(dir, p) {
				return true
			}
		}
		return false
	}

	var diags []Diagnostic
	for _, line := range strings.Split(out, "\n") {
		for _, loc := range run.ParseLocations(line) {
			p := loc.Path
			if !filepath.IsAbs(p) {
				p = filepath.Join(moduleRoot, filepath.FromSlash(p))
			}
			p = filepath.Clean(p)
			path, ok := back[pathKey(p)]
			if !ok {
				if !inPackage(p) {
					continue
				}
				path = p
			}
			msg := strings.TrimSpace(line[loc.End:])
			msg = strings.TrimSpace(strings.TrimPrefix(msg, ":"))
			if msg == "" {
				msg = "reported by go vet"
			}
			diags = append(diags, Diagnostic{Path: path, Line: loc.Line, Col: loc.Col, Message: msg})
			break // one diagnostic per line
		}
	}
	return diags
}

// normalize sorts, removes duplicates, and applies the cap. Deterministic
// output matters twice: the model reads it, and the tests assert it.
// Merge folds a second check into the first. Both notes are kept: a compile
// note and a test-run note explain different halves of one check, and dropping
// the second would hide why the tests did not answer. Diagnostics are
// normalized again so the order stays deterministic.
func (r *Report) Merge(other Report) {
	r.Diagnostics = append(r.Diagnostics, other.Diagnostics...)
	r.Truncated = r.Truncated || other.Truncated
	switch {
	case r.Note == "":
		r.Note = other.Note
	case other.Note != "" && other.Note != r.Note:
		r.Note += "; " + other.Note
	}
	r.normalize()
}

func (r *Report) normalize() {
	sort.SliceStable(r.Diagnostics, func(i, j int) bool {
		a, b := r.Diagnostics[i], r.Diagnostics[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.Message < b.Message
	})
	out := r.Diagnostics[:0]
	for _, d := range r.Diagnostics {
		if n := len(out); n > 0 {
			prev := out[n-1]
			if prev.Path == d.Path && prev.Line == d.Line && prev.Col == d.Col && prev.Message == d.Message {
				continue
			}
		}
		out = append(out, d)
	}
	r.Diagnostics = out
	if len(r.Diagnostics) > maxDiagnostics {
		r.Diagnostics = r.Diagnostics[:maxDiagnostics]
		r.Truncated = true
	}
}

// moduleRoot walks up to the directory that owns the module. A file outside
// any module can still be parsed, but it cannot be type-checked here.
func moduleRoot(dir string) string {
	for {
		if fi, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !fi.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return line
	}
	return ""
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func relTo(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(rel)
}

// pathKey makes path comparison case-insensitive where the filesystem is. The
// toolchain echoes the overlay key it was given, but a module root reached
// through a differently-cased drive must still map.
func pathKey(p string) string {
	p = filepath.Clean(p)
	if os.PathSeparator == '\\' {
		return strings.ToLower(p)
	}
	return p
}
