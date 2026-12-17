package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionEnvelopeRoundTrip(t *testing.T) {
	want := Defaults()
	want.AI.Provider = "openai"
	want.AI.Model = "gpt-test"
	want.AI.APIKey = "sk-session-secret"
	want.AI.Consent = ConsentOwn
	want.AI.MCPServers = map[string]string{"notes": "notes-server --stdio"}
	want.AI.ToolsDisabled = []string{"WEB_SEARCH"}
	want.Keys.Overrides = map[string][]string{"file.save": {"ctrl+shift+s"}}
	want.Theme.Tokens = map[string]string{"Keyword": "#ff79c6 bold"}
	want.Run.Tasks = map[string]string{"test": "go test ./..."}
	want.Agent.SystemPrompt = "session agent prompt"

	payload, err := EncodeSession(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Config
	applySession(&got, payload)
	if got.AI.APIKey != want.AI.APIKey || got.AI.Model != want.AI.Model || got.AI.Consent != want.AI.Consent {
		t.Fatalf("carried AI settings = %+v", got.AI)
	}
	if got.AI.MCPServers["notes"] != "notes-server --stdio" {
		t.Fatalf("carried MCP servers = %v", got.AI.MCPServers)
	}
	if len(got.AI.ToolsDisabled) != 1 || got.AI.ToolsDisabled[0] != "WEB_SEARCH" {
		t.Fatalf("carried tool list = %v", got.AI.ToolsDisabled)
	}
	if stringsOf(got.Keys.Overrides["file.save"]) != "ctrl+shift+s" {
		t.Fatalf("carried keys = %v", got.Keys.Overrides)
	}
	if got.Theme.Tokens["Keyword"] != "#ff79c6 bold" {
		t.Fatalf("carried theme = %v", got.Theme.Tokens)
	}
	if got.Run.Tasks["test"] != "go test ./..." {
		t.Fatalf("carried tasks = %v", got.Run.Tasks)
	}
	if got.Agent.SystemPrompt != want.Agent.SystemPrompt {
		t.Fatalf("carried agent prompt = %q", got.Agent.SystemPrompt)
	}
}

func TestSessionEnvelopeMalformedIsIgnored(t *testing.T) {
	before := Defaults()
	before.AI.APIKey = "keep-this"
	before.UI.Lang = "ru"
	bad := []string{
		"!!!not base64!!!",
		base64.StdEncoding.EncodeToString([]byte("not json")),
		base64.StdEncoding.EncodeToString([]byte(`{"version":2,"config":{}}`)),
		base64.StdEncoding.EncodeToString([]byte(`{"version":1,"config":{"AI":{"api_key":"wrong"}}}`)),
	}
	for _, payload := range bad {
		got := before
		applySession(&got, payload)
		if got.AI.APIKey != before.AI.APIKey || got.UI.Lang != before.UI.Lang {
			t.Fatalf("malformed payload %q half-applied: %+v", payload, got)
		}
	}
}

func TestLoadSessionEnvelopeWinsOverFilesAndEnv(t *testing.T) {
	dir := isolateSessionEnv(t)
	conf := filepath.Join(dir, ".dmed.conf")
	if err := os.WriteFile(conf, []byte("[ai]\napi_key = file-key\nmodel = file-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	carried := Defaults()
	carried.AI.APIKey = "carried-key"
	carried.AI.Model = "carried-model"
	carried.AI.Consent = ConsentOwn
	payload, err := EncodeSession(carried)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(SessionEnv, payload)
	t.Setenv("DMED_API_KEY", "env-key")

	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := Load(dir)
	if got.AI.APIKey != "carried-key" || got.AI.Model != "carried-model" || got.AI.Consent != ConsentOwn {
		t.Fatalf("Load ignored the session envelope: %+v", got.AI)
	}
	after, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Fatalf("the session wrote to disk: before=%v after=%v", before, after)
	}
}

func isolateSessionEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	for _, key := range []string{
		SessionEnv, "DMED_PROVIDER", "DMED_MODEL", "DMED_OLLAMA_URL", "DMED_API_KEY",
		"DMED_LANG", "DMED_PLUGIN_REPO", "DMED_TEMPERATURE", "DMED_NUM_CTX",
		"DMED_NUM_PREDICT", "DMED_TOOL_ROUNDS", "DMED_RESPONSE_TIMEOUT",
		"DMED_ALLOW_RUN", "DMED_AI_CONSENT",
	} {
		t.Setenv(key, "")
	}
	return dir
}

func stringsOf(in []string) string {
	if len(in) == 0 {
		return ""
	}
	return in[0]
}
