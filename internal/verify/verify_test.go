package verify

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func goModule(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, dir, "go.mod", "module probe\n\ngo 1.21\n")
}

func TestCheckTestsNarrowsAndMapsFailures(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	test := writeFile(t, root, "a_test.go", "package probe\n\nfunc TestFoo(t *testing.T) {}\n")

	var gotArgs []string
	out := "--- FAIL: TestFoo (0.00s)\n    a_test.go:12: got 1, want 2\nFAIL\tprobe\t0.01s\n"
	rep := CheckTests(context.Background(), root, "go test ./...",
		[]Change{{Path: test, New: "package probe\n"}}, []string{"TestFoo"}, Options{
			Run: func(_ context.Context, _, _ string, args ...string) (string, error) {
				gotArgs = args
				return out, nil
			},
		})
	joined := strings.Join(gotArgs, " ")
	if !strings.Contains(joined, "-run") || !strings.Contains(joined, "-overlay=") {
		t.Fatalf("the rerun must narrow and use the overlay: %v", gotArgs)
	}
	if len(rep.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v, note %q", rep.Diagnostics, rep.Note)
	}
	d := rep.Diagnostics[0]
	if d.Path != test || d.Line != 12 || !strings.Contains(d.Message, "got 1, want 2") {
		t.Fatalf("diagnostic = %+v, want %s line 12", d, test)
	}
	disk, _ := os.ReadFile(test)
	if !strings.Contains(string(disk), "TestFoo") {
		t.Fatalf("the rerun changed the working tree: %q", disk)
	}
}

func TestCheckTestsRefusesAFilteredCommand(t *testing.T) {
	called := false
	rep := CheckTests(context.Background(), t.TempDir(), "go test -run Foo ./...", nil, []string{"Foo"}, Options{
		Run: func(context.Context, string, string, ...string) (string, error) {
			called = true
			return "", nil
		},
	})
	if called {
		t.Fatal("a command the human already filtered must not be rewritten")
	}
	if !strings.Contains(rep.Note, "not a plain go test") {
		t.Fatalf("note = %q", rep.Note)
	}
}

func TestCheckTestsWithoutFailuresSaysSo(t *testing.T) {
	rep := CheckTests(context.Background(), t.TempDir(), "go test ./...", nil, nil, Options{})
	if !strings.Contains(rep.Note, "no plain Go test") {
		t.Fatalf("note = %q", rep.Note)
	}
}

func TestCheckReportsSyntaxError(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.go")
	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n\nfunc A( {\n"}}, Options{})

	if rep.Checked != 1 || rep.Skipped != 0 {
		t.Fatalf("checked=%d skipped=%d, want 1/0", rep.Checked, rep.Skipped)
	}
	if len(rep.Diagnostics) == 0 {
		t.Fatal("a broken file must produce a syntax diagnostic")
	}
	d := rep.Diagnostics[0]
	if d.Path != path || d.Line != 3 {
		t.Fatalf("diagnostic = %+v, want %s line 3", d, path)
	}
	if !strings.Contains(rep.Note, "compiler was not run") {
		t.Fatalf("note = %q, want the skipped-compiler explanation", rep.Note)
	}
}

func TestCheckNonGoIsSkipped(t *testing.T) {
	root := t.TempDir()
	rep := Check(context.Background(), root, []Change{{Path: filepath.Join(root, "README.md"), New: "# hi\n"}}, Options{})
	if rep.Checked != 0 || rep.Skipped != 1 || len(rep.Diagnostics) != 0 {
		t.Fatalf("report = %+v, want one skipped file and no diagnostics", rep)
	}
	if rep.Note != "" {
		t.Fatalf("note = %q, want silence for a file no checker covers", rep.Note)
	}
}

func TestCheckTypeErrorThroughOverlay(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	path := writeFile(t, root, "a.go", "package probe\n\nfunc A() int { return 1 }\n")

	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n\nfunc A() int { return undefinedThing }\n"}}, Options{})

	if len(rep.Diagnostics) == 0 {
		t.Fatalf("no diagnostic for an undefined symbol; report=%+v", rep)
	}
	d := rep.Diagnostics[0]
	if d.Path != path {
		t.Fatalf("diagnostic path = %q, want the proposed path %q", d.Path, path)
	}
	if d.Line != 3 || !strings.Contains(d.Message, "undefined: undefinedThing") {
		t.Fatalf("diagnostic = %+v, want line 3 with the undefined symbol", d)
	}
	// The project must still hold the original byte-for-byte: the check is a
	// preview, not an apply.
	disk, err := os.ReadFile(path)
	if err != nil || string(disk) != "package probe\n\nfunc A() int { return 1 }\n" {
		t.Fatalf("disk changed by the check: %q err=%v", string(disk), err)
	}
}

func TestCheckNewFileThroughOverlay(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	writeFile(t, root, "a.go", "package probe\n\nfunc A() int { return 1 }\n")
	added := filepath.Join(root, "b.go")

	rep := Check(context.Background(), root, []Change{{Path: added, New: "package probe\n\nfunc B() int { return missingSymbol }\n"}}, Options{})

	if len(rep.Diagnostics) == 0 {
		t.Fatalf("a new broken file must be checked; report=%+v", rep)
	}
	if got := rep.Diagnostics[0].Path; got != added {
		t.Fatalf("diagnostic path = %q, want %q", got, added)
	}
	if _, err := os.Stat(added); !os.IsNotExist(err) {
		t.Fatalf("the checker created the proposed file on disk: %v", err)
	}
}

func TestCheckWithoutGoFallsBackToSyntax(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	path := filepath.Join(root, "a.go")

	called := false
	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n"}}, Options{
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Run: func(context.Context, string, string, ...string) (string, error) {
			called = true
			return "", nil
		},
	})
	if called {
		t.Fatal("the toolchain must not run when go is not on PATH")
	}
	if !strings.Contains(rep.Note, "go not found") {
		t.Fatalf("note = %q, want the missing-toolchain explanation", rep.Note)
	}
	if len(rep.Diagnostics) != 0 {
		t.Fatalf("a clean file must have no diagnostics: %+v", rep.Diagnostics)
	}
}

func TestCheckWithoutModuleSaysWhy(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.go")
	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n"}}, Options{})
	if !strings.Contains(rep.Note, "go.mod") {
		t.Fatalf("note = %q, want the missing-module explanation", rep.Note)
	}
}

// TestVetOutputMapsBackingFileToProposal pins the one detail that makes overlay
// output usable: the compiler names the temporary backing file, and the editor
// must present the path the human proposed.
func TestVetOutputMapsBackingFileToProposal(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	path := writeFile(t, root, "a.go", "package probe\n")

	var overlayPath string
	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n\nvar X = 1\n"}}, Options{
		LookPath: func(string) (string, error) { return "go", nil },
		Run: func(_ context.Context, dir, name string, args ...string) (string, error) {
			if dir != root {
				t.Fatalf("go ran in %q, want the module root %q", dir, root)
			}
			for _, a := range args {
				if strings.HasPrefix(a, "-overlay=") {
					overlayPath = strings.TrimPrefix(a, "-overlay=")
				}
			}
			if overlayPath == "" {
				t.Fatalf("no -overlay flag in %v", args)
			}
			data, err := os.ReadFile(overlayPath)
			if err != nil {
				t.Fatal(err)
			}
			var ov struct{ Replace map[string]string }
			if err := json.Unmarshal(data, &ov); err != nil {
				t.Fatal(err)
			}
			tmp := ov.Replace[path]
			if tmp == "" {
				t.Fatalf("overlay does not map %q: %+v", path, ov.Replace)
			}
			return "vet.exe: " + tmp + ":7:4: undefined: nope\n", os.ErrInvalid
		},
	})

	if len(rep.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v, want one", rep.Diagnostics)
	}
	d := rep.Diagnostics[0]
	if d.Path != path || d.Line != 7 || d.Col != 4 || d.Message != "undefined: nope" {
		t.Fatalf("diagnostic = %+v, want %s:7:4 undefined: nope", d, path)
	}
}

func TestCheckTimeoutIsANoteNotAHang(t *testing.T) {
	root := t.TempDir()
	goModule(t, root)
	path := writeFile(t, root, "a.go", "package probe\n")

	rep := Check(context.Background(), root, []Change{{Path: path, New: "package probe\n"}}, Options{
		Timeout:  20 * time.Millisecond,
		LookPath: func(string) (string, error) { return "go", nil },
		Run: func(ctx context.Context, _, _ string, _ ...string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		},
	})
	if !strings.Contains(rep.Note, "timed out") {
		t.Fatalf("note = %q, want the timeout explanation", rep.Note)
	}
}

func TestDiagnosticsSortDedupeAndCap(t *testing.T) {
	rep := Report{}
	for i := 25; i >= 1; i-- {
		rep.Diagnostics = append(rep.Diagnostics, Diagnostic{Path: "b.go", Line: i, Col: 1, Message: "boom"})
	}
	rep.Diagnostics = append(rep.Diagnostics, Diagnostic{Path: "b.go", Line: 25, Col: 1, Message: "boom"})
	rep.normalize()

	if len(rep.Diagnostics) != maxDiagnostics || !rep.Truncated {
		t.Fatalf("got %d diags truncated=%v, want %d/true", len(rep.Diagnostics), rep.Truncated, maxDiagnostics)
	}
	for i := 1; i < len(rep.Diagnostics); i++ {
		if rep.Diagnostics[i-1].Line >= rep.Diagnostics[i].Line {
			t.Fatalf("diagnostics not sorted/deduped: %+v", rep.Diagnostics)
		}
	}
}
