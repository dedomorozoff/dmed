package doctor

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"dmed/internal/config"
)

func fakeEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestPrintReportsTheMachine(t *testing.T) {
	var buf bytes.Buffer
	missing := Print(&buf, Options{
		Version: "1.2.3",
		GOOS:    "linux",
		GOARCH:  "amd64",
		Getenv: fakeEnv(map[string]string{
			"TERM": "xterm-256color", "TERM_PROGRAM": "WezTerm",
			"COLORTERM": "truecolor", "KITTY_WINDOW_ID": "1",
		}),
		LookPath: func(name string) (string, error) {
			if name == "gopls" || name == "dlv" || name == "python" {
				return "/usr/local/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		},
		RunCommand: func(context.Context, string, ...string) ([]byte, error) {
			return []byte("1.8.0\n"), nil
		},
		ConfigFiles: []string{"/home/u/.dmed.conf"},
		AICfg:       config.AIConfig{Provider: "OpenAI", Model: "gpt-4o-mini", APIKey: "sk-test"},
		AIProbe:     func(context.Context) ([]string, error) { return []string{"a", "b", "c"}, nil },
	})
	out := buf.String()
	for _, want := range []string{
		"dmed doctor 1.2.3 (linux/amd64)",
		"WezTerm",
		"truecolor",
		"Kitty keyboard protocol",
		"gopls",
		"/usr/local/bin/gopls",
		"pyright-langserver",
		"npm i -g pyright",
		"dlv",
		"debugpy module",
		"1.8.0",
		"endpoint",
		"gpt-4o-mini",
		"3 model(s)",
		"/home/u/.dmed.conf",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("report does not mention %q:\n%s", want, out)
		}
	}
	if missing == 0 {
		t.Error("missing count is zero, but most servers are absent")
	}
}

func TestAISectionWithoutConfiguration(t *testing.T) {
	var buf bytes.Buffer
	Print(&buf, Options{
		Version: "dev", GOOS: "windows", GOARCH: "amd64",
		Getenv:   fakeEnv(map[string]string{"TERM": "dumb"}),
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		AICfg:    config.Defaults().AI,
	})
	out := buf.String()
	if !strings.Contains(out, "keyless public fallback") {
		t.Errorf("an unconfigured AI must name the fallback:\n%s", out)
	}
	if !strings.Contains(out, "none (TERM is dumb)") {
		t.Errorf("a dumb terminal must be reported as colourless:\n%s", out)
	}
	if strings.Contains(out, "probe") {
		t.Errorf("an unconfigured AI must not be probed:\n%s", out)
	}
}

func TestAIProbeFailureIsARow(t *testing.T) {
	var buf bytes.Buffer
	Print(&buf, Options{
		Version:  "dev",
		Getenv:   fakeEnv(nil),
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		AICfg:    config.AIConfig{Provider: "Ollama (local)", Model: "llama3.2"},
		AIProbe: func(context.Context) ([]string, error) {
			return nil, errors.New("dial tcp 127.0.0.1:11434: connection refused")
		},
	})
	out := buf.String()
	if !strings.Contains(out, "connection refused") {
		t.Errorf("probe failure must be shown verbatim:\n%s", out)
	}
	if !strings.Contains(out, "missing") {
		t.Errorf("probe failure must be a missing row:\n%s", out)
	}
}

func TestConfigPathsOrder(t *testing.T) {
	paths := ConfigPaths("")
	if len(paths) != 1 || !strings.HasSuffix(paths[0], ".dmed.conf") {
		t.Fatalf("global-only paths = %v", paths)
	}
	paths = ConfigPaths("/tmp/project")
	if len(paths) != 2 || paths[1] == paths[0] {
		t.Fatalf("project paths = %v", paths)
	}
}
