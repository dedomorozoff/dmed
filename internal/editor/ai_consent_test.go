package editor

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
	"dmed/internal/config"
)

// freshConsentModel returns a model whose global config is an empty temp home,
// so Load() sees the untouched defaults: no provider, no key, no consent.
func freshConsentModel(t *testing.T) (Model, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("DMED_AI_CONSENT", "")
	t.Setenv("DMED_PROVIDER", "")
	t.Setenv("DMED_MODEL", "")
	t.Setenv("DMED_API_KEY", "")
	t.Setenv("DMED_OLLAMA_URL", "")
	m := New()
	m.width, m.height = 120, 30
	return m, home
}

// TestFirstRunConsentOpensOnlyOnAFreshInstall pins the three entry states:
// untouched config asks, an already configured provider is its own answer,
// and a stored consent (or DMED_AI_CONSENT) is remembered across launches.
func TestFirstRunConsentOpensOnlyOnAFreshInstall(t *testing.T) {
	m, home := freshConsentModel(t)
	if m.cfg.AI.EffectiveConsent() != "" {
		t.Fatalf("fresh config effective consent = %q, want empty", m.cfg.AI.EffectiveConsent())
	}
	m.MaybeAskAIConsent()
	if !m.aiConsentOpen {
		t.Fatal("a fresh install must open the first-run AI consent question")
	}
	if m.aiConsentSel != aiConsentLocal {
		t.Fatalf("default selection = %d, want local (privacy-safe)", m.aiConsentSel)
	}

	// An existing configured provider is not asked again.
	configured, _ := freshConsentModel(t)
	configured.cfg.AI.Provider = "Ollama (local)"
	configured.cfg.AI.OllamaURL = config.DefaultOllamaURL
	configured.MaybeAskAIConsent()
	if configured.aiConsentOpen {
		t.Fatal("an already configured provider must not be asked for consent")
	}

	// A stored answer survives a restart: written to the global config, read
	// by the next Load().
	if err := config.WriteAIConsent(filepath.Join(home, ".dmed.conf"), config.ConsentDemo); err != nil {
		t.Fatal(err)
	}
	again, _ := freshConsentModel(t)
	again.cfg = config.Load(home)
	again.MaybeAskAIConsent()
	if again.aiConsentOpen {
		t.Fatal("stored consent must not ask again")
	}
	if again.cfg.AI.Consent != config.ConsentDemo {
		t.Fatalf("stored consent = %q, want demo", again.cfg.AI.Consent)
	}

	// The env override is the scripted path (the TUI harness pins it).
	t.Setenv("DMED_AI_CONSENT", config.ConsentOwn)
	envModel := New()
	if got := envModel.cfg.AI.Consent; got != config.ConsentOwn {
		t.Fatalf("env consent = %q, want own", got)
	}
}

// TestConsentKeyboardPicksAndConfirms drives the pane commands the way the key
// dispatcher does: arrows move, 1/2/3 pick, Enter confirms and writes the
// answer. Escape is not a close key for this modal.
func TestConsentKeyboardPicksAndConfirms(t *testing.T) {
	m, home := freshConsentModel(t)
	m.MaybeAskAIConsent()

	m.handleAIConsent("down", tea.KeyPressMsg{})
	if m.aiConsentSel != aiConsentOwn {
		t.Fatalf("down selection = %d, want own", m.aiConsentSel)
	}
	m.handleAIConsent("up", tea.KeyPressMsg{})
	if m.aiConsentSel != aiConsentLocal {
		t.Fatalf("up selection = %d, want local", m.aiConsentSel)
	}
	m.handleAIConsent("esc", tea.KeyPressMsg{})
	if !m.aiConsentOpen {
		t.Fatal("Escape must not dismiss the mandatory first-run question")
	}
	m.handleAIConsent("3", tea.KeyPressMsg{})
	if m.aiConsentSel != aiConsentDemo {
		t.Fatalf("3 selection = %d, want demo", m.aiConsentSel)
	}
	cmd := m.handleAIConsent("enter", tea.KeyPressMsg{})
	if cmd != nil {
		t.Fatal("confirming the demo choice starts no probe")
	}
	if m.aiConsentOpen {
		t.Fatal("confirm must close the modal")
	}
	cfg := config.Load(home)
	if cfg.AI.Consent != config.ConsentDemo {
		t.Fatalf("written consent = %q, want demo", cfg.AI.Consent)
	}
	if cfg.AI.Provider != config.PollinationsPreset().Name || cfg.AI.OllamaURL != config.PollinationsPreset().BaseURL {
		t.Fatalf("demo provider = %q @ %q", cfg.AI.Provider, cfg.AI.OllamaURL)
	}
	if !cfg.AI.RequestAllowed() {
		t.Fatal("demo consent must allow requests")
	}
}

func TestConsentLocalPinsOllamaAndBlocksCloud(t *testing.T) {
	m, home := freshConsentModel(t)
	m.MaybeAskAIConsent()
	m.handleAIConsent("enter", tea.KeyPressMsg{}) // local is preselected
	if m.aiConsentOpen {
		t.Fatal("confirm must close the modal")
	}
	cfg := config.Load(home)
	if cfg.AI.Consent != config.ConsentLocal {
		t.Fatalf("written consent = %q, want local", cfg.AI.Consent)
	}
	if cfg.AI.Provider != "Ollama (local)" || cfg.AI.OllamaURL != config.DefaultOllamaURL {
		t.Fatalf("local provider = %q @ %q", cfg.AI.Provider, cfg.AI.OllamaURL)
	}
	if !cfg.AI.LocalEndpoint() || !cfg.AI.RequestAllowed() {
		t.Fatal("local consent must point at loopback and allow requests")
	}
	if m.cfg.AI.FreeFallback {
		t.Fatal("local boundary must disable the keyless fallback in the session")
	}
	if m.tryFreeFallback() {
		t.Fatal("local boundary must never engage the public keyless fallback")
	}
	if got := stripANSI(m.statusBar()); !strings.Contains(got, "AI:LOCAL") {
		t.Fatalf("status bar missing local boundary marker: %q", got)
	}
}

func TestConsentOwnOpensPreferencesAndStaysBlockedUntilConfigured(t *testing.T) {
	m, home := freshConsentModel(t)
	m.MaybeAskAIConsent()
	m.handleAIConsent("2", tea.KeyPressMsg{})
	_ = m.handleAIConsent("enter", tea.KeyPressMsg{})
	if m.aiConsentOpen {
		t.Fatal("confirm must close the consent modal")
	}
	if !m.aiCfgOpen {
		t.Fatal("own-key choice must open the AI preferences wizard")
	}
	cfg := config.Load(home)
	if cfg.AI.Consent != config.ConsentOwn {
		t.Fatalf("written consent = %q, want own", cfg.AI.Consent)
	}
	// The untouched default provider is the free demo, which an own-key
	// boundary refuses: nothing goes out until the wizard saves a provider.
	if cfg.AI.RequestAllowed() {
		t.Fatal("own consent with the public demo endpoint must block requests")
	}
	if m.tryFreeFallback() {
		t.Fatal("own consent must block the keyless fallback")
	}
	// Once a real provider is configured, own consent allows it.
	cfg.AI.Provider = "OpenAI"
	cfg.AI.OllamaURL = "https://api.openai.com"
	cfg.AI.APIKey = "sk-test"
	cfg.AI.APIPath = ""
	cfg.AI.ModelsPath = ""
	if !cfg.AI.RequestAllowed() {
		t.Fatal("own consent with a configured cloud provider must be allowed")
	}
}

// TestUnansweredConsentBlocksRequests: before the first-run question is
// answered no request may leave the editor, and trying to send reopens the
// question without dropping the typed text.
func TestUnansweredConsentBlocksRequests(t *testing.T) {
	m, _ := freshConsentModel(t)
	m.ai = &fakeProvider{}
	m.chatModel = "test-model"
	m.chatIn = []rune("hello")
	if cmd := m.chatSubmit(); cmd != nil {
		t.Fatal("an unanswered boundary must not start a chat turn")
	}
	if !m.aiConsentOpen {
		t.Fatal("a blocked send must reopen the first-run question")
	}
	if string(m.chatIn) != "hello" {
		t.Fatalf("chat input = %q, want it kept for after the question", string(m.chatIn))
	}
	if cmd := m.ghostTrigger(); cmd != nil {
		t.Fatal("ghost text must not request before consent")
	}

	// Demo consent opens the door again.
	m.aiConsentOpen = false
	m.cfg.AI.Consent = config.ConsentDemo
	if m.aiConsentBlocked() {
		t.Fatal("demo consent must allow requests")
	}
}

func TestBoundaryMarkerOnStatusBar(t *testing.T) {
	m, _ := freshConsentModel(t)
	if got := stripANSI(m.statusBar()); strings.Contains(got, "AI:LOCAL") || strings.Contains(got, "AI:CLOUD") {
		t.Fatalf("unanswered boundary must show no marker: %q", got)
	}

	m.cfg.AI.Consent = config.ConsentDemo
	m.cfg.AI.Provider = config.PollinationsPreset().Name
	m.cfg.AI.OllamaURL = config.PollinationsPreset().BaseURL
	if got := stripANSI(m.statusBar()); !strings.Contains(got, "AI:CLOUD") {
		t.Fatalf("demo boundary marker missing: %q", got)
	}

	m.cfg.AI.Consent = config.ConsentLocal
	m.cfg.AI.Provider = "Ollama (local)"
	m.cfg.AI.OllamaURL = config.DefaultOllamaURL
	if got := stripANSI(m.statusBar()); !strings.Contains(got, "AI:LOCAL") {
		t.Fatalf("local boundary marker missing: %q", got)
	}

	// The fallback is always cloud, whatever the configured provider says.
	m.aiFallback = true
	if got := stripANSI(m.statusBar()); !strings.Contains(got, "AI:CLOUD") {
		t.Fatalf("fallback session must show the cloud marker: %q", got)
	}
}

func TestConsentPanelRendersChoices(t *testing.T) {
	m, _ := freshConsentModel(t)
	m.MaybeAskAIConsent()
	view := stripANSI(m.View().Content)
	for _, want := range []string{"Where may AI requests go?", "Local (Ollama)", "My own provider and key", "Public demo"} {
		if !strings.Contains(view, want) {
			t.Errorf("consent view missing %q", want)
		}
	}
	if strings.Contains(view, "AI:LOCAL") || strings.Contains(view, "AI:CLOUD") {
		t.Error("status boundary marker must stay hidden behind the modal")
	}
}

// TestConsentProviderGuardsBackgroundRunner: the agent runner (and its
// sub-agents) must enforce the same boundary as the UI paths.
func TestConsentProviderGuardsBackgroundRunner(t *testing.T) {
	inner := &fakeProvider{pieces: []string{"ok"}}
	blocked := consentProvider{inner: inner, allowed: func() bool { return false }, reason: "blocked by boundary"}
	if _, err := blocked.Models(context.Background()); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("blocked Models err = %v", err)
	}
	if err := blocked.ChatStream(context.Background(), ai.Request{}, ai.Handler{}); err == nil {
		t.Fatal("blocked ChatStream must not reach the provider")
	}
	allowed := consentProvider{inner: inner, allowed: func() bool { return true }, reason: "blocked"}
	if err := allowed.ChatStream(context.Background(), ai.Request{}, ai.Handler{}); err != nil {
		t.Fatalf("allowed stream: %v", err)
	}
}
