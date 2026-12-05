package editor

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"dmed/internal/config"
)

// exeName is the file name a build leaves for stem on the host platform.
func exeName(stem string) string {
	if runtime.GOOS == "windows" {
		return stem + ".exe"
	}
	return stem
}

func TestDapCppExecCandidates(t *testing.T) {
	src := filepath.Join("proj", "src", "hello.cpp")
	win := dapCppExecCandidates(src, "windows")
	if got, want := win[0], filepath.Join("proj", "src", "hello.exe"); got != want {
		t.Errorf("windows first candidate = %q, want %q", got, want)
	}
	if !slices.Contains(win, filepath.Join("proj", "src", "build", "hello.exe")) {
		t.Errorf("windows candidates must include build/: %v", win)
	}
	if slices.Contains(win, filepath.Join("proj", "src", "a.out")) {
		t.Errorf("a.out is not a Windows program: %v", win)
	}

	lin := dapCppExecCandidates(src, "linux")
	if got, want := lin[0], filepath.Join("proj", "src", "hello"); got != want {
		t.Errorf("linux first candidate = %q, want %q", got, want)
	}
	if !slices.Contains(lin, filepath.Join("proj", "src", "a.out")) {
		t.Errorf("linux candidates must include a.out: %v", lin)
	}
	if slices.Contains(lin, filepath.Join("proj", "src", "build", "hello.exe")) {
		t.Errorf("no .exe candidates on linux: %v", lin)
	}
}

func TestDapCppExecFindsBuiltProgram(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "hello.cpp", "int main(){return 0;}\n")
	if got := dapCppExec(src); got != "" {
		t.Fatalf("dapCppExec() = %q before any build, want empty", got)
	}

	cands := dapCppExecCandidates(src, runtime.GOOS)
	// The program in a build/ tree is found even when nothing sits beside the
	// source — that is where CMake and IDE generators put it.
	built := filepath.Join(dir, "build", exeName("hello"))
	if err := os.MkdirAll(filepath.Dir(built), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(built, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := dapCppExec(src); got != built {
		t.Errorf("dapCppExec() = %q, want %q", got, built)
	}
	// Beside the source wins over build/: it is the single-file compile's own
	// output path, so a stale CMake binary must not shadow a fresh build.
	beside := cands[0]
	if err := os.WriteFile(beside, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := dapCppExec(src); got != beside {
		t.Errorf("dapCppExec() = %q, want the program beside the source %q", got, beside)
	}
	// A directory with the program's name is not a program.
	if err := os.Remove(beside); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := dapCppExec(src); got != built {
		t.Errorf("dapCppExec() = %q with a directory in the way, want %q", got, built)
	}
}

func TestCppBuildPlanCMake(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "CMakeLists.txt"), "project(demo)\n")
	mustWrite(t, filepath.Join(dir, "build", "CMakeCache.txt"), "")
	src := filepath.Join(dir, "src", "main.cpp")

	plan, ok := cppBuildPlan(src, dir, runtime.GOOS, func(string) bool { return false })
	if !ok {
		t.Fatal("a configured CMake tree is a build plan")
	}
	if plan.dir != dir {
		t.Errorf("plan.dir = %q, want the project root %q", plan.dir, dir)
	}
	if want := []string{"cmake", "--build", "build"}; !slices.Equal(plan.argv, want) {
		t.Errorf("plan.argv = %v, want %v", plan.argv, want)
	}
}

func TestCppBuildPlanCMakeUnconfigured(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "CMakeLists.txt"), "project(demo)\n")
	src := filepath.Join(dir, "main.cpp")

	// No CMakeCache: the configure step needs the user's cache variables, so
	// the single-file compiler is the honest fallback, not a blind configure.
	plan, ok := cppBuildPlan(src, dir, "linux", func(name string) bool { return name == "g++" })
	if !ok {
		t.Fatal("single-file fallback expected")
	}
	if len(plan.argv) == 0 || plan.argv[0] != "g++" {
		t.Errorf("plan.argv = %v, want a g++ compile", plan.argv)
	}
}

func TestCppBuildPlanMake(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "Makefile"), "all:\n")
	src := filepath.Join(dir, "src", "main.cpp")

	plan, ok := cppBuildPlan(src, dir, "linux", func(name string) bool { return name == "make" })
	if !ok || plan.dir != dir || !slices.Equal(plan.argv, []string{"make"}) {
		t.Fatalf("make plan = %+v ok=%v, want make in %q", plan, ok, dir)
	}

	// MinGW installs the GNU make as mingw32-make, which is the only one a
	// Windows box without MSYS has.
	plan, ok = cppBuildPlan(src, dir, "windows", func(name string) bool { return name == "mingw32-make" })
	if !ok || !slices.Equal(plan.argv, []string{"mingw32-make"}) {
		t.Fatalf("mingw plan = %+v ok=%v, want mingw32-make", plan, ok)
	}
}

func TestCppBuildPlanSingleFile(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "hello.c", "int main(void){return 0;}\n")

	plan, ok := cppBuildPlan(src, dir, "windows", func(name string) bool { return name == "gcc" })
	if !ok {
		t.Fatal("a lone C file is buildable")
	}
	want := []string{"gcc", "-g", "-O0", "-o", filepath.Join(dir, "hello.exe"), src}
	if !slices.Equal(plan.argv, want) {
		t.Errorf("plan.argv = %v, want %v", plan.argv, want)
	}
	if plan.dir != dir {
		t.Errorf("plan.dir = %q, want the source dir %q", plan.dir, dir)
	}

	// C++ picks a C++ compiler and the platform's naming, and the output path
	// is exactly the first executable candidate dapCppExec looks at.
	src2 := writeTemp(t, dir, "world.cpp", "int main(){return 0;}\n")
	plan, ok = cppBuildPlan(src2, dir, "linux", func(name string) bool { return name == "g++" })
	if !ok {
		t.Fatal("a lone C++ file is buildable")
	}
	if got, want := plan.argv[len(plan.argv)-2], filepath.Join(dir, "world"); got != want {
		t.Errorf("output path = %q, want %q", got, want)
	}
	if got := dapCppExecCandidates(src2, "linux")[0]; got != filepath.Join(dir, "world") {
		t.Errorf("compiled output %q is not the first candidate %q", filepath.Join(dir, "world"), got)
	}
}

func TestCppCompilerPicks(t *testing.T) {
	only := func(names ...string) func(string) bool {
		return func(n string) bool { return slices.Contains(names, n) }
	}
	if got, ok := cppCompiler(".c", only("clang")); !ok || got != "clang" {
		t.Errorf("C compiler = %q ok=%v, want clang", got, ok)
	}
	if got, ok := cppCompiler(".cpp", only("g++", "clang++")); !ok || got != "g++" {
		t.Errorf("C++ compiler = %q ok=%v, want g++ (c++ is absent)", got, ok)
	}
	if got, ok := cppCompiler(".cc", only("cc")); ok {
		t.Errorf("a C compiler must not build C++ (%q)", got)
	}
}

func TestDapAdapterCommandGdb(t *testing.T) {
	// GDB is a CLI debugger unless told to speak DAP; a pinned adapter_cmd
	// must not need the user to remember `-i dap`.
	_, argv := dapAdapterCommand("gdb", "")
	if want := []string{"-q", "-i", "dap"}; !slices.Equal(argv, want) {
		t.Fatalf("gdb default = %v, want %v", argv, want)
	}
	// Already asked for DAP mode: no duplicate flags, user args preserved.
	_, argv = dapAdapterCommand("gdb", "-i dap --cd=/tmp")
	if want := []string{"-i", "dap", "--cd=/tmp"}; !slices.Equal(argv, want) {
		t.Fatalf("gdb with args = %v, want %v", argv, want)
	}
	_, argv = dapAdapterCommand("gdb.exe", "--interpreter=dap")
	if want := []string{"--interpreter=dap"}; !slices.Equal(argv, want) {
		t.Fatalf("gdb --interpreter=dap = %v, want %v", argv, want)
	}
}

func TestDapCppPinnedDelveIsRefused(t *testing.T) {
	// A C file plus a pinned Delve adapter is the one mismatch a preset cannot
	// fix by itself: the error has to name the config keys, not fail inside dlv.
	if !isDlvAdapter(`C:\tools\dlv.exe`) || !isDlvAdapter("dlv") {
		t.Fatal("isDlvAdapter must recognise dlv and dlv.exe")
	}
	if isDlvAdapter("gdb") || isDlvAdapter("lldb-dap") {
		t.Fatal("isDlvAdapter must not claim other adapters")
	}
	err := dapCppDlvError(filepath.Join("proj", "main.c"))
	for _, want := range []string{"main.c", "adapter_cmd", "gdb", "adapter_mode"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must mention %q", err, want)
		}
	}
}

func TestDapLangPresetCpp(t *testing.T) {
	for _, name := range []string{"main.c", "main.cpp", "main.cc", "main.cxx"} {
		m := newEditorWithFile(t, name, "int main(void){return 0;}\n")
		dc, ok := m.dapLangPreset()
		if !ok {
			t.Fatalf("%s: C/C++ preset not detected", name)
		}
		if dc.AdapterMode != "stdio" {
			t.Errorf("%s: adapter_mode = %q, want stdio", name, dc.AdapterMode)
		}
		if dc.LaunchType != "lldb" {
			t.Errorf("%s: launch_type = %q, want lldb", name, dc.LaunchType)
		}
		if dc.Mode != "" {
			t.Errorf("%s: mode = %q, want none (lldb/gdb take no mode)", name, dc.Mode)
		}
		cmd, args := dapCppAdapter()
		if cmd == "" {
			if dc.AdapterCmd != "" {
				t.Errorf("%s: adapter_cmd = %q with no adapter installed, want empty", name, dc.AdapterCmd)
			}
			if !strings.Contains(dapCppAdapterError().Error(), "lldb-dap") {
				t.Errorf("%s: missing-adapter error is not actionable: %v", name, dapCppAdapterError())
			}
			continue
		}
		if dc.AdapterCmd != cmd {
			t.Errorf("%s: adapter_cmd = %q, want the probed %q", name, dc.AdapterCmd, cmd)
		}
		if dc.AdapterArgs != args {
			t.Errorf("%s: adapter_args = %q, want %q", name, dc.AdapterArgs, args)
		}
	}
}

func TestDapCppAdapterEnvOverride(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "gdb", "#!/bin/sh\n")
	t.Setenv("DMED_CPP_DAP", p)
	cmd, args := dapCppAdapter()
	if cmd != p {
		t.Fatalf("adapter = %q, want the DMED_CPP_DAP path %q", cmd, p)
	}
	// GDB needs its DAP mode switch even when pinned by hand.
	if args != "-q -i dap" {
		t.Errorf("args = %q, want -q -i dap", args)
	}
}

func TestDapProgramCppIsTheBuiltBinary(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	src := writeTemp(t, dir, "main.cpp", "int main(){return 0;}\n")
	exe := writeTemp(t, dir, exeName("main"), "bin")
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}

	m := New(src)
	m.width, m.height = 80, 24
	if got := m.dapProgram(); got != exe {
		t.Fatalf("dapProgram() = %q, want the executable %q", got, exe)
	}

	args, err := m.dapLaunchArgs()
	if err != nil {
		t.Fatal(err)
	}
	if args["program"] != exe {
		t.Errorf("launch program = %v, want %q", args["program"], exe)
	}

	// With the preset merged in, the launch request is the lldb shape: the
	// binary as program and no Delve-only "mode" field.
	dc := m.cfg.Debug
	dc.AdapterCmd, dc.AdapterMode, dc.LaunchType, dc.Mode = "lldb-dap", "stdio", "lldb", ""
	m.dapDeduced = &dc
	args, err = m.dapLaunchArgs()
	if err != nil {
		t.Fatal(err)
	}
	if args["type"] != "lldb" {
		t.Errorf("type = %v, want lldb", args["type"])
	}
	if _, ok := args["mode"]; ok {
		t.Errorf("mode must be omitted for lldb/gdb, got %v", args["mode"])
	}
	if args["program"] != exe {
		t.Errorf("program = %v, want %q", args["program"], exe)
	}
}

func TestDapCppExecErrorMentionsWhatToDo(t *testing.T) {
	err := dapCppExecError(filepath.Join("proj", "main.cpp"))
	for _, want := range []string{"main.cpp", "[debug] build", "[debug] program"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q must mention %q", err, want)
		}
	}
}

func TestDapBuildPlanConfiguredLine(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	m.root = t.TempDir()
	m.cfg.Debug.Build = "cmake --build build && ./build/app"

	plan, ok := m.dapBuildPlan(m.cfg.Debug, "", "")
	if !ok {
		t.Fatal("a configured [debug] build line is always a plan")
	}
	if plan.shell != m.cfg.Debug.Build || plan.dir != m.root {
		t.Errorf("plan = %+v, want the shell line in the project root", plan)
	}
	if len(plan.argv) != 0 {
		t.Errorf("a shell line must not be split into argv: %v", plan.argv)
	}
}

func TestDapBuildPlanPinnedProgram(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.c", "int main(void){return 0;}\n")
	m := New(src)
	m.width, m.height = 80, 24
	m.root = dir

	// A pinned program means the user builds it their own way: dmed must not
	// quietly compile something else beside the source.
	m.cfg.Debug.Program = filepath.Join(dir, "app")
	if _, ok := m.dapBuildPlan(m.cfg.Debug, "c", src); ok {
		t.Error("a pinned program must switch auto-build off")
	}
	// An explicit build line is the user's own instruction and still runs.
	m.cfg.Debug.Build = "make -j4"
	plan, ok := m.dapBuildPlan(m.cfg.Debug, "c", src)
	if !ok || plan.shell != "make -j4" {
		t.Errorf("explicit build = %+v ok=%v, want the make line", plan, ok)
	}
}

func TestRunDAPBuildStreamsLines(t *testing.T) {
	var lines []string
	err := runDAPBuild(dapBuildPlan{dir: t.TempDir(), shell: "echo one"}, func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(lines) != 1 || strings.TrimSpace(lines[0]) != "one" {
		t.Fatalf("lines = %q, want [one]", lines)
	}

	// A failing build is an error, and its output still reaches the console.
	lines = nil
	if err := runDAPBuild(dapBuildPlan{dir: t.TempDir(), shell: "exit 3"}, func(line string) {
		lines = append(lines, line)
	}); err == nil {
		t.Fatal("a non-zero exit must be reported")
	}
}

func TestBuildFailureSummary(t *testing.T) {
	lines := []string{"make: entering directory", "main.c:3:5: error: 'x' undeclared", "make: *** [all] Error 1"}
	if got := buildFailureSummary(lines, os.ErrInvalid); got != lines[1] {
		t.Errorf("summary = %q, want the compiler error line", got)
	}
	if got := buildFailureSummary(nil, os.ErrInvalid); got == "" {
		t.Error("summary must fall back to the error")
	}
}

func TestGdbVersion(t *testing.T) {
	cases := []struct {
		banner string
		major  int
		minor  int
		ok     bool
	}{
		{"GNU gdb (GDB) 16.3", 16, 3, true},
		{"GNU gdb (GDB) Red Hat Enterprise Linux 7.6.1-120.el7", 7, 6, true},
		{"gdb 9.2", 0, 0, false},
	}
	for _, c := range cases {
		major, minor, ok := gdbVersion(c.banner)
		if ok != c.ok || major != c.major || minor != c.minor {
			t.Errorf("gdbVersion(%q) = %d.%d,%v want %d.%d,%v", c.banner, major, minor, ok, c.major, c.minor, c.ok)
		}
	}
}

func TestDebugBuildConfigKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".dmed.conf")
	mustWrite(t, path, "[debug]\nbuild = make debug\n")
	cfg := config.Load(dir)
	if cfg.Debug.Build != "make debug" {
		t.Fatalf("build = %q, want \"make debug\"", cfg.Debug.Build)
	}
	if _, err := config.WriteDebug(path, cfg.Debug); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "build = make debug") {
		t.Errorf("written config lost the build line:\n%s", body)
	}
}
