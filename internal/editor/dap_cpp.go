package editor

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"dmed/internal/config"
)

// cppLang reports whether a chroma language tag names C or C++.
func cppLang(tag string) bool { return tag == "c" || tag == "cpp" }

// dapCppAdapter picks the C/C++ debug adapter this machine has, returning the
// executable and the arguments it needs. There is no single reference adapter
// the way Go has Delve: LLVM ships lldb-dap, the CodeLLDB VS Code extension
// bundles codelldb, and GDB 14+ speaks DAP itself (`gdb -i dap`) — which is
// what a MinGW-only Windows box usually has. An empty command means none was
// found, and the start then fails with an install hint rather than spawning
// nothing.
func dapCppAdapter() (cmd, args string) {
	if p := strings.TrimSpace(os.Getenv("DMED_CPP_DAP")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, cppAdapterArgs(p)
		}
	}
	for _, name := range []string{"lldb-dap", "lldb-vscode"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, ""
		}
	}
	for _, dir := range cppAdapterDirs() {
		for _, name := range []string{"lldb-dap", "lldb-dap.exe", "lldb-vscode", "lldb-vscode.exe"} {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, ""
			}
		}
	}
	if p := codelldbPath(); p != "" {
		return p, ""
	}
	if p, err := exec.LookPath("gdb"); err == nil {
		return p, "-q -i dap"
	}
	return "", ""
}

// cppAdapterArgs is the CLI an adapter binary needs. Only GDB has a mode
// switch: `-i dap` is what turns it from a CLI debugger into a DAP server.
func cppAdapterArgs(path string) string {
	switch strings.ToLower(filepath.Base(path)) {
	case "gdb", "gdb.exe":
		return "-q -i dap"
	}
	return ""
}

// cppAdapterDirs are the LLVM install locations that are usually not on PATH
// (Homebrew's llvm is keg-only, Windows installs under Program Files, Linux
// distributions version the directory). lldb-dap sits next to clang there.
func cppAdapterDirs() []string {
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		dirs = []string{`C:\Program Files\LLVM\bin`, `C:\Program Files (x86)\LLVM\bin`}
	case "darwin":
		dirs = []string{"/opt/homebrew/opt/llvm/bin", "/usr/local/opt/llvm/bin", "/usr/local/bin"}
	default:
		dirs = []string{"/usr/bin", "/usr/local/bin", "/usr/lib/llvm/bin"}
		if matches, _ := filepath.Glob("/usr/lib/llvm-*/bin"); len(matches) > 0 {
			dirs = append(dirs, matches...)
		}
	}
	return dirs
}

// codelldbPath locates CodeLLDB's adapter inside a VS Code-family extension
// install — the same scan the JS adapter does, and the fastest way for a
// user who already debugs C++ in VS Code to get a working adapter here.
func codelldbPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	names := []string{"codelldb"}
	if runtime.GOOS == "windows" {
		names = []string{"codelldb.exe"}
	}
	for _, base := range []string{
		filepath.Join(home, ".vscode", "extensions"),
		filepath.Join(home, ".vscode-insiders", "extensions"),
		filepath.Join(home, ".vscode-server", "extensions"),
		filepath.Join(home, ".vscodium", "extensions"),
		filepath.Join(home, ".cursor", "extensions"),
	} {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "vadimcn.vscode-lldb") {
				continue
			}
			for _, n := range names {
				p := filepath.Join(base, e.Name(), "adapter", n)
				if st, err := os.Stat(p); err == nil && !st.IsDir() {
					return p
				}
			}
		}
	}
	return ""
}

// isGDBAdapter reports whether the adapter is GDB, whose DAP mode is spoken
// by `gdb -i dap` and whose launch request is answered asynchronously.
func isGDBAdapter(path string) bool {
	switch strings.ToLower(filepath.Base(path)) {
	case "gdb", "gdb.exe":
		return true
	}
	return false
}

// isDlvAdapter reports whether the adapter is Delve. Delve debugs Go only;
// a C/C++ file that still resolves to it means [debug] was pinned by hand (or
// auto_detect is off), and the session would fail deep inside dlv.
func isDlvAdapter(path string) bool {
	// Split on both separators: filepath.Base follows the host OS, so on Linux
	// it keeps "C:\\tools\\dlv.exe" whole, and a [debug] section copied from a
	// Windows machine would slip past the refusal and fail inside dlv instead
	// of naming the config keys to change.
	if i := strings.LastIndexAny(path, `\/`); i >= 0 {
		path = path[i+1:]
	}
	switch strings.ToLower(path) {
	case "dlv", "dlv.exe":
		return true
	}
	return false
}

// dapCppDlvError explains the pinned-Delve case in the terms of the config
// keys the user has to change.
func dapCppDlvError(src string) error {
	return fmt.Errorf("debug: [debug] still points at Delve, which cannot debug C/C++ (%s) — set adapter_cmd = gdb with adapter_mode = stdio (the -q -i dap flags are added for you), point it at lldb-dap, or delete the [debug] section to let auto-detect choose", filepath.Base(src))
}

// dapCppAdapterError explains why a C/C++ session could not start when no
// adapter was found at preset time.
func dapCppAdapterError() error {
	return fmt.Errorf("debug: no C/C++ adapter found — install LLVM (lldb-dap) or GDB 14+, or set [debug] adapter_cmd to codelldb/lldb-dap")
}

// dapCppExecCandidates lists the paths a C/C++ build is expected to leave the
// program at, most specific first: beside the source, then the directories
// CMake and IDE generators use by default. goos is a parameter so the shape
// is testable for both naming conventions.
func dapCppExecCandidates(src, goos string) []string {
	dir := filepath.Dir(src)
	stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	names := []string{stem}
	if goos == "windows" {
		names = []string{stem + ".exe", stem}
	}
	dirs := []string{
		dir,
		filepath.Join(dir, "build"),
		filepath.Join(dir, "bin"),
		filepath.Join(dir, "out"),
		filepath.Join(dir, "cmake-build-debug"),
		filepath.Join(dir, "cmake-build-release"),
		filepath.Join(dir, "Debug"),
		filepath.Join(dir, "x64", "Debug"),
	}
	out := make([]string, 0, len(dirs)*len(names)+1)
	for _, d := range dirs {
		for _, n := range names {
			out = append(out, filepath.Join(d, n))
		}
	}
	if goos != "windows" {
		out = append(out, filepath.Join(dir, "a.out"))
	}
	return out
}

// dapCppExec returns the built program for src, or "" when nothing has been
// built at a path dmed can predict.
func dapCppExec(src string) string {
	for _, p := range dapCppExecCandidates(src, runtime.GOOS) {
		if runnableFile(p) {
			return p
		}
	}
	return ""
}

// runnableFile reports whether path is a file dmed can hand an adapter. On
// Unix an executable bit is required: a stray non-executable file with the
// program's name is not what the user built.
func runnableFile(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode()&0o111 != 0
}

// dapCppExecError is the actionable failure for "the source is open but there
// is nothing to run": the user needs a build (with symbols) or a pinned path.
func dapCppExecError(src string) error {
	return fmt.Errorf("debug: no executable for %s — set [debug] build to build it, or set [debug] program to the binary (looked beside the source and in build/, bin/, out/, cmake-build-*/)", filepath.Base(src))
}

// dapBuildPlan is the pre-launch build. Auto-detected build systems are an
// argument vector run directly, so a path with spaces needs no shell quoting;
// a [debug] build line is a shell command the user wrote themselves.
type dapBuildPlan struct {
	dir   string
	argv  []string
	shell string
}

// dapBuildPlan picks the build step for the file being debugged: an explicit
// [debug] build line wins, C/C++ then auto-detects one so F5 works on a fresh
// project. A pinned program means the user builds the binary their own way, so
// auto-detection stays out of it; attach sessions never build at all.
func (m Model) dapBuildPlan(dc config.DebugConfig, lang, src string) (dapBuildPlan, bool) {
	if line := strings.TrimSpace(dc.Build); line != "" {
		return dapBuildPlan{dir: m.buildDir(), shell: line}, true
	}
	if src == "" || dc.Program != "" || !cppLang(lang) {
		return dapBuildPlan{}, false
	}
	return cppBuildPlan(src, m.buildDir(), runtime.GOOS, toolOnPATH)
}

// buildDir is where a configured or auto-detected build runs: the project
// root, or the file's directory when dmed was pointed straight at a file.
func (m Model) buildDir() string {
	if m.root != "" {
		return m.root
	}
	if t := m.cur(); t != nil && t.path != "" {
		return filepath.Dir(t.path)
	}
	return "."
}

func toolOnPATH(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// cppBuildPlan answers how to build src: a configured CMake build tree, a
// Makefile, or the single-file compile that makes F5 work on a lone
// hello.c/hello.cpp. ok=false when the project offers none of those.
func cppBuildPlan(src, root, goos string, has func(string) bool) (dapBuildPlan, bool) {
	srcDir := filepath.Dir(src)
	dirs := uniqueDirs(root, srcDir)
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "CMakeLists.txt")); err == nil {
			if bd := cmakeBuildDir(dir); bd != "" {
				return dapBuildPlan{dir: dir, argv: []string{"cmake", "--build", bd}}, true
			}
		}
	}
	for _, dir := range dirs {
		if hasMakefile(dir) {
			makeCmd := "make"
			if !has("make") && has("mingw32-make") {
				makeCmd = "mingw32-make"
			}
			return dapBuildPlan{dir: dir, argv: []string{makeCmd}}, true
		}
	}
	cc, ok := cppCompiler(filepath.Ext(src), has)
	if !ok {
		return dapBuildPlan{}, false
	}
	out := strings.TrimSuffix(filepath.Join(srcDir, filepath.Base(src)), filepath.Ext(src))
	if goos == "windows" {
		out += ".exe"
	}
	return dapBuildPlan{dir: srcDir, argv: []string{cc, "-g", "-O0", "-o", out, src}}, true
}

// uniqueDirs is root first, then the source directory, without duplicates.
func uniqueDirs(root, srcDir string) []string {
	var out []string
	for _, d := range []string{root, srcDir} {
		if d == "" {
			continue
		}
		dup := false
		for _, seen := range out {
			if seen == d {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, d)
		}
	}
	return out
}

// cmakeBuildDir returns the configured build tree under root, if there is one.
// A CMakeLists.txt without a configured tree is not a build dmed can run: the
// configure step needs the user's cache vars, so the single-file compiler is
// tried instead of a blind `cmake -S . -B build`.
func cmakeBuildDir(root string) string {
	for _, name := range []string{"build", "cmake-build-debug", "cmake-build-release", "cmake-build-relwithdebinfo", "out"} {
		if _, err := os.Stat(filepath.Join(root, name, "CMakeCache.txt")); err == nil {
			return name
		}
	}
	return ""
}

func hasMakefile(dir string) bool {
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// cppCompiler picks the compiler for a source extension: cc/gcc/clang for C,
// c++/g++/clang++ for everything else (a C++ header is never built directly).
func cppCompiler(ext string, has func(string) bool) (string, bool) {
	names := []string{"c++", "g++", "clang++"}
	if strings.EqualFold(ext, ".c") {
		names = []string{"cc", "gcc", "clang"}
	}
	for _, n := range names {
		if has(n) {
			return n, true
		}
	}
	return "", false
}

// runDAPBuild runs one build plan, streaming every output line to emit. It
// runs inside the debugger's start command, on its own goroutine, so the
// editor never waits on a compiler.
func runDAPBuild(plan dapBuildPlan, emit func(string)) error {
	var cmd *exec.Cmd
	switch {
	case plan.shell != "":
		if runtime.GOOS == "windows" {
			cmd = exec.Command("cmd", "/c", plan.shell)
		} else {
			cmd = exec.Command("sh", "-c", plan.shell)
		}
	case len(plan.argv) > 0:
		cmd = exec.Command(plan.argv[0], plan.argv[1:]...)
	default:
		return nil
	}
	cmd.Dir = plan.dir
	w := &buildLineWriter{emit: emit}
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	w.Flush()
	return err
}

// buildLineWriter turns a byte stream into whole lines for the debug console.
// Both stdout and stderr share one writer, so a compiler's error lines arrive
// in the order it wrote them.
type buildLineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *buildLineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		w.emitLine(line)
	}
	return len(p), nil
}

// Flush emits a trailing line the program wrote without a newline.
func (w *buildLineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emitLine(string(w.buf))
		w.buf = nil
	}
}

func (w *buildLineWriter) emitLine(line string) {
	if w.emit == nil || strings.TrimSpace(line) == "" {
		return
	}
	w.emit(line)
}

// buildFailureSummary is the one line of build output worth putting in the
// status bar: the first error the compiler reported, else the last line.
func buildFailureSummary(lines []string, err error) string {
	for _, l := range lines {
		low := strings.ToLower(l)
		if strings.Contains(low, "error") || strings.Contains(low, "cannot find") || strings.Contains(low, "no such file") {
			return l
		}
	}
	if n := len(lines); n > 0 {
		return lines[n-1]
	}
	return err.Error()
}

var gdbVersionRe = regexp.MustCompile(`GNU gdb.*?(\d+)\.(\d+)`)

// gdbVersion pulls the major/minor pair out of a `gdb --version` banner.
// Distributors put their own name between "GNU gdb" and the number, hence the
// lazy match rather than expecting the number right after the bracket.
func gdbVersion(banner string) (major, minor int, ok bool) {
	m := gdbVersionRe.FindStringSubmatch(banner)
	if len(m) < 3 {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, true
}

// dapAdapterSanityCheck refuses an adapter that cannot speak DAP at all: GDB
// only grew its DAP mode in 14, and an older one would sit silent until the
// request deadline. The probe is a cheap `--version` in the start goroutine;
// every other adapter either speaks DAP or fails loudly on its own.
func dapAdapterSanityCheck(path string) error {
	if !isGDBAdapter(path) {
		return nil
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		return nil // let the adapter itself report why it would not start
	}
	major, minor, ok := gdbVersion(string(out))
	if !ok {
		return nil
	}
	if major < 14 {
		return fmt.Errorf("debug: %s is GDB %d.%d — DAP mode needs GDB 14+; install a newer GDB or set [debug] adapter_cmd to lldb-dap", filepath.Base(path), major, minor)
	}
	return nil
}
