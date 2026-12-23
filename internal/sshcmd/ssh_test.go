package sshcmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type call struct {
	env  []string
	dir  string
	name string
	args []string
}

func fakeLookPath(missing ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, m := range missing {
			if name == m {
				return "", errors.New(name + " not found")
			}
		}
		return name, nil
	}
}

func TestParseArgs(t *testing.T) {
	target, port, rest, err := ParseArgs([]string{"user@host", "src", "a.go:12"})
	if err != nil || target != "user@host" || port != "" || strings.Join(rest, ",") != "src,a.go:12" {
		t.Fatalf("parse = %q %q %q %v", target, port, rest, err)
	}
	for _, args := range [][]string{nil, {""}, {"user host"}, {"-p"}, {"-p", "abc", "host"}, {"-p", "0", "host"}, {"-p", "70000", "host"}, {"-z", "host"}} {
		if _, _, _, err := ParseArgs(args); err == nil {
			t.Fatalf("accepted a bad ssh target: %q", args)
		}
	}
}

func TestParseArgsPort(t *testing.T) {
	cases := []struct {
		args []string
		host string
		port string
		rest string
	}{
		{[]string{"-p", "2222", "user@host", "src"}, "user@host", "2222", "src"},
		{[]string{"-p2222", "user@host"}, "user@host", "2222", ""},
		{[]string{"-p", "22", "user@host"}, "user@host", "22", ""},
		{[]string{"--", "user@host"}, "user@host", "", ""},
	}
	for _, tc := range cases {
		target, port, rest, err := ParseArgs(tc.args)
		if err != nil || target != tc.host || port != tc.port || strings.Join(rest, ",") != tc.rest {
			t.Fatalf("parse %q = %q %q %q %v", tc.args, target, port, rest, err)
		}
	}
}

func TestDetectMapsRemotePlatform(t *testing.T) {
	var calls []call
	o := Options{
		LookPath: fakeLookPath(),
		Runner: func(_ context.Context, env []string, dir, name string, args ...string) (string, error) {
			calls = append(calls, call{env, dir, name, args})
			return "/home/alex\nLinux\nx86_64\n", nil
		},
	}
	got, err := Detect(context.Background(), o, "user@host", "")
	if err != nil {
		t.Fatal(err)
	}
	want := Platform{GOOS: "linux", GOARCH: "amd64", Home: "/home/alex"}
	if got != want {
		t.Fatalf("platform = %+v, want %+v", got, want)
	}
	if len(calls) != 1 || calls[0].name != "ssh" || calls[0].args[0] != "user@host" {
		t.Fatalf("ssh call = %+v", calls)
	}
	if len(calls[0].args) < 2 || !strings.Contains(calls[0].args[len(calls[0].args)-1], "uname -s") {
		t.Fatalf("detect command = %q", calls[0].args)
	}
}

func TestDetectPassesPort(t *testing.T) {
	var calls []call
	o := Options{
		LookPath: fakeLookPath(),
		Runner: func(_ context.Context, _ []string, _ string, name string, args ...string) (string, error) {
			calls = append(calls, call{name: name, args: args})
			return "/home/alex\nLinux\nx86_64\n", nil
		},
	}
	if _, err := Detect(context.Background(), o, "user@host", "2222"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || !hasArg(calls[0].args, "-p") || !hasArg(calls[0].args, "2222") {
		t.Fatalf("ssh call = %+v", calls)
	}
}

func TestDetectRefusesUnknownPlatform(t *testing.T) {
	o := Options{
		LookPath: fakeLookPath(),
		Runner: func(context.Context, []string, string, string, ...string) (string, error) {
			return "/home/alex\nPlan9\nmips\n", nil
		},
	}
	if _, err := Detect(context.Background(), o, "host", ""); err == nil || !strings.Contains(err.Error(), "Plan9 mips") {
		t.Fatalf("error = %v, want the raw uname answer", err)
	}
}

func TestBinaryPath(t *testing.T) {
	p := Platform{GOOS: "darwin", GOARCH: "arm64", Home: "/Users/alex"}
	got := BinaryPath(p)
	if want := "/Users/alex/.dmed/bin/dmed-darwin-arm64"; got != want {
		t.Fatalf("binary = %q, want %q", got, want)
	}
	p.GOOS, p.GOARCH = "windows", "amd64"
	if got := BinaryPath(p); !strings.HasSuffix(got, ".exe") {
		t.Fatalf("windows binary = %q", got)
	}
}

func TestEnsureBinaryKeepsMatchingVersion(t *testing.T) {
	var calls []call
	o := Options{
		Version:  "0.11.1",
		LookPath: fakeLookPath(),
		Runner: func(_ context.Context, env []string, dir, name string, args ...string) (string, error) {
			calls = append(calls, call{env, dir, name, args})
			return "dmed 0.11.1\n", nil
		},
	}
	p := Platform{GOOS: "linux", GOARCH: "amd64", Home: "/home/alex"}
	got, err := EnsureBinary(context.Background(), o, "user@host", "", p)
	if err != nil || got != BinaryPath(p) {
		t.Fatalf("path = %q err=%v", got, err)
	}
	if len(calls) != 1 || strings.Contains(calls[0].args[1], "mkdir") {
		t.Fatalf("a matching binary must not be rebuilt: %+v", calls)
	}
}

func TestEnsureBinaryDownloadsLatestRelease(t *testing.T) {
	var calls []call
	var fetched Platform
	var destContent []byte
	o := Options{
		Version:  "dev",
		LookPath: fakeLookPath(),
		FetchRelease: func(_ context.Context, _ Options, p Platform, dest string) (string, error) {
			fetched = p
			if err := os.WriteFile(dest, []byte("release binary"), 0755); err != nil {
				return "", err
			}
			destContent, _ = os.ReadFile(dest)
			return "0.12.0", nil
		},
		Runner: func(_ context.Context, _ []string, _ string, name string, args ...string) (string, error) {
			calls = append(calls, call{name: name, args: args})
			return "", nil
		},
	}
	p := Platform{GOOS: "linux", GOARCH: "amd64", Home: "/home/alex"}
	got, err := EnsureBinary(context.Background(), o, "user@host", "", p)
	if err != nil {
		t.Fatal(err)
	}
	if got != BinaryPath(p) || fetched != p || string(destContent) != "release binary" {
		t.Fatalf("path=%q fetched=%+v content=%q", got, fetched, destContent)
	}
	for _, c := range calls {
		if c.name == "go" {
			t.Fatalf("a downloaded release must not cross-build: %+v", calls)
		}
	}
	var upload *call
	for i := range calls {
		if calls[i].name == "scp" {
			upload = &calls[i]
		}
	}
	// Windows scp.exe treats single quotes as literal filename characters.
	if upload == nil || len(upload.args) != 2 || upload.args[1] != "user@host:"+BinaryPath(p) {
		t.Fatalf("upload = %+v", upload)
	}
}

func TestFetchReleaseDownloadsMatchingPlatformAsset(t *testing.T) {
	payload := []byte("fake-linux-arm64-binary")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/releases/latest") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.12.0",
				"assets": []map[string]any{
					{"name": "dmed-linux-amd64", "browser_download_url": srv.URL + "/wrong"},
					{"name": "dmed-linux-arm64", "browser_download_url": srv.URL + "/asset"},
				},
			})
			return
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	t.Setenv("DMED_UPDATE_URL", srv.URL+"/releases/latest")

	dir := t.TempDir()
	dest := filepath.Join(dir, "dmed-linux-arm64")
	got, err := fetchRelease(context.Background(), Options{
		Version:    "dev",
		HTTPClient: srv.Client(),
	}, Platform{GOOS: "linux", GOARCH: "arm64"}, dest)
	if err != nil || got != "0.12.0" {
		t.Fatalf("version=%q err=%v", got, err)
	}
	b, err := os.ReadFile(dest)
	if err != nil || string(b) != string(payload) {
		t.Fatalf("binary=%q err=%v", b, err)
	}
}

func TestEnsureBinaryUploadsStaticBuild(t *testing.T) {
	root := t.TempDir()
	var calls []call
	o := Options{
		Version:      "0.11.1",
		ModuleRoot:   root,
		LookPath:     fakeLookPath(),
		FetchRelease: func(context.Context, Options, Platform, string) (string, error) { return "", errors.New("offline") },
		Runner: func(_ context.Context, env []string, dir, name string, args ...string) (string, error) {
			calls = append(calls, call{env, dir, name, args})
			if name == "ssh" && strings.Contains(args[1], "test -x") {
				return "dmed 0.11.0\n", nil
			}
			return "", nil
		},
	}
	p := Platform{GOOS: "linux", GOARCH: "arm64", Home: "/home/alex"}
	got, err := EnsureBinary(context.Background(), o, "user@host", "", p)
	if err != nil {
		t.Fatal(err)
	}
	if got != BinaryPath(p) {
		t.Fatalf("path = %q, want %q", got, BinaryPath(p))
	}
	var build, upload *call
	for i := range calls {
		switch calls[i].name {
		case "go":
			build = &calls[i]
		case "scp":
			upload = &calls[i]
		}
	}
	if build == nil {
		t.Fatalf("no cross-build: %+v", calls)
	}
	if build.dir != root || !hasEnv(build.env, "CGO_ENABLED=0") || !hasEnv(build.env, "GOOS=linux") || !hasEnv(build.env, "GOARCH=arm64") {
		t.Fatalf("build = %+v", build)
	}
	if !hasArg(build.args, "-ldflags") || !hasArg(build.args, "-o") {
		t.Fatalf("build args = %q", build.args)
	}
	if upload == nil || len(upload.args) != 2 || upload.args[1] != "user@host:"+BinaryPath(p) {
		t.Fatalf("upload = %+v", upload)
	}
}

func TestEnsureBinaryPassesPortToSSHAndSCP(t *testing.T) {
	root := t.TempDir()
	var calls []call
	o := Options{
		Version:      "0.11.1",
		ModuleRoot:   root,
		LookPath:     fakeLookPath(),
		FetchRelease: func(context.Context, Options, Platform, string) (string, error) { return "", errors.New("offline") },
		Runner: func(_ context.Context, _ []string, _ string, name string, args ...string) (string, error) {
			calls = append(calls, call{name: name, args: args})
			if name == "ssh" && strings.Contains(args[len(args)-1], "test -x") {
				return "dmed 0.11.0\n", nil
			}
			return "", nil
		},
	}
	p := Platform{GOOS: "linux", GOARCH: "amd64", Home: "/home/alex"}
	if _, err := EnsureBinary(context.Background(), o, "user@host", "2222", p); err != nil {
		t.Fatal(err)
	}
	var sawSSHPort, sawSCPPort bool
	for _, c := range calls {
		switch c.name {
		case "ssh":
			if !hasArg(c.args, "-p") || !hasArg(c.args, "2222") {
				t.Fatalf("ssh call missing port: %+v", c)
			}
			sawSSHPort = true
		case "scp":
			if !hasArg(c.args, "-P") || !hasArg(c.args, "2222") {
				t.Fatalf("scp call missing port: %+v", c)
			}
			sawSCPPort = true
		}
	}
	if !sawSSHPort || !sawSCPPort {
		t.Fatalf("missing ssh/scp calls: %+v", calls)
	}
}

func TestLaunchQuotesPayloadAndEditorArgs(t *testing.T) {
	var got call
	o := Options{
		LookPath: fakeLookPath(),
		Attacher: func(_ context.Context, name string, args ...string) error {
			got = call{nil, "", name, args}
			return nil
		},
	}
	binary := "/home/alex/.dmed/bin/dmed-linux-amd64"
	if err := Launch(context.Background(), o, "user@host", "", binary, "carried payload", []string{"my file", "it's here"}); err != nil {
		t.Fatal(err)
	}
	if got.name != "ssh" || len(got.args) != 3 || got.args[0] != "-t" || got.args[1] != "user@host" {
		t.Fatalf("launch = %+v", got)
	}
	remote := got.args[2]
	for _, want := range []string{
		"env DMED_SESSION_CONFIG='carried payload'",
		"DMED_REMOTE_SESSION=1",
		"'/home/alex/.dmed/bin/dmed-linux-amd64'",
		"'my file'",
		`'it'\''s here'`,
	} {
		if !strings.Contains(remote, want) {
			t.Fatalf("remote command %q lacks %q", remote, want)
		}
	}
}

func TestLaunchPassesPort(t *testing.T) {
	var got call
	o := Options{
		LookPath: fakeLookPath(),
		Attacher: func(_ context.Context, name string, args ...string) error {
			got = call{name: name, args: args}
			return nil
		},
	}
	if err := Launch(context.Background(), o, "user@host", "2222", "/bin/dmed", "p", nil); err != nil {
		t.Fatal(err)
	}
	if got.name != "ssh" {
		t.Fatalf("launch = %+v", got)
	}
	// Expect: -t -p 2222 user@host <remote>
	if len(got.args) != 5 || got.args[0] != "-t" || got.args[1] != "-p" || got.args[2] != "2222" || got.args[3] != "user@host" {
		t.Fatalf("launch args = %q", got.args)
	}
}

func TestRunRefusesMissingToolsBeforeAnyCommand(t *testing.T) {
	for _, missing := range []string{"ssh", "scp"} {
		calls := 0
		o := Options{
			LookPath: fakeLookPath(missing),
			Runner: func(context.Context, []string, string, string, ...string) (string, error) {
				calls++
				return "", nil
			},
			Attacher: func(context.Context, string, ...string) error {
				calls++
				return nil
			},
		}
		err := Run(context.Background(), o, []string{"user@host"})
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("%s missing: error = %v", missing, err)
		}
		if calls != 0 {
			t.Fatalf("%s missing but %d commands ran", missing, calls)
		}
	}
}

func TestRunCarriesSessionPayload(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	for _, key := range []string{
		"DMED_API_KEY", "DMED_PROVIDER", "DMED_MODEL", "DMED_AI_CONSENT", "DMED_SESSION_CONFIG",
	} {
		t.Setenv(key, "")
	}
	var remote string
	o := Options{
		Version:  "0.11.1",
		LookPath: fakeLookPath(),
		Runner: func(_ context.Context, _ []string, _ string, name string, args ...string) (string, error) {
			if name == "ssh" && strings.Contains(args[1], "test -x") {
				return "dmed 0.11.1\n", nil
			}
			if name == "ssh" {
				return "/home/alex\nLinux\namd64\n", nil
			}
			return "", nil
		},
		Attacher: func(_ context.Context, _ string, args ...string) error {
			remote = args[2]
			return nil
		},
	}
	if err := Run(context.Background(), o, []string{"user@host"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(remote, "DMED_SESSION_CONFIG=") {
		t.Fatalf("launch did not carry the session: %q", remote)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "conf") {
			t.Fatalf("the session wrote a config file: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".dmed.conf")); err == nil {
		t.Fatal("unexpected config file")
	}
}

func hasEnv(env []string, want string) bool {
	for _, e := range env {
		if e == want {
			return true
		}
	}
	return false
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
