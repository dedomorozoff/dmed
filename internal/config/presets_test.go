package config

import (
	"strings"
	"testing"
)

func TestAIPresetsCoverBasics(t *testing.T) {
	ps := AIPresets()
	if len(ps) < 5 {
		t.Fatalf("too few presets: %d", len(ps))
	}
	if ps[0].Name != "Pollinations (free, no key)" || ps[0].Kind != "openai" || ps[0].APIKey {
		t.Fatalf("first preset must be the keyless default provider, got %+v", ps[0])
	}
	if ps[1].Name != "Ollama (local)" || ps[1].Kind != "ollama" || ps[1].APIKey {
		t.Fatalf("second preset must be keyless local ollama, got %+v", ps[1])
	}
	for _, p := range ps {
		switch p.Kind {
		case "ollama", "openai":
		default:
			t.Fatalf("preset %q bad kind %q", p.Name, p.Kind)
		}
		if p.BaseURL != "" && strings.HasSuffix(p.BaseURL, "/v1") {
			t.Fatalf("preset %q must use the bare origin, not a /v1 suffix", p.Name)
		}
	}
	for _, p := range ps {
		if p.Name == "Unsloth (local)" {
			if p.Kind != "openai" || !p.APIKey || p.BaseURL != "http://localhost:8000" {
				t.Fatalf("unsloth preset must speak openai with a key on localhost:8000, got %+v", p)
			}
		}
		if p.Name == "Coarena" {
			// The base stops at /api: the provider appends the default /v1,
			// giving Coarena's OpenAI-compatible /api/v1/chat/completions.
			if p.Kind != "openai" || !p.APIKey || p.BaseURL != "https://coarena.ai/api" {
				t.Fatalf("coarena preset must speak openai with a key at https://coarena.ai/api, got %+v", p)
			}
		}
	}
}

func TestResolvePreset(t *testing.T) {
	if got := ResolvePreset(""); got.Name != "Pollinations (free, no key)" {
		t.Fatalf("empty value must fall back to the default provider, got %q", got.Name)
	}
	if got := ResolvePreset("ollama"); got.Name != "Ollama (local)" {
		t.Fatalf("legacy config value must map to a preset, got %q", got.Name)
	}
	if got := ResolvePreset("DeepSeek"); got.Name != "DeepSeek" || got.Kind != "openai" {
		t.Fatalf("case-insensitive match failed: %+v", got)
	}
	if got := ResolvePreset("no-such-thing"); got.Name != "Pollinations (free, no key)" {
		t.Fatalf("unknown value must fall back to the default provider, got %q", got.Name)
	}
}
