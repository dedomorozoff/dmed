package editor

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/ai"
	"dmed/internal/config"
)

// First-run AI consent. On a fresh install the editor asks once where AI
// requests may go — local, the user's own provider, or the keyless public
// demo — before any request leaves the machine. The answer is stored as
// `[ai] consent` in the global config and stays visible as a boundary marker
// on the status bar (AI:LOCAL / AI:CLOUD), not only as a badge inside the chat
// panel the user may never have opened.
//
// The question is asked by MaybeAskAIConsent, which main.go calls after
// editor.New. New() itself never opens the modal: model tests, golden screens
// and the chaos fuzzer construct a Model directly and know nothing of a first
// launch.
const (
	aiConsentLocal = iota
	aiConsentOwn
	aiConsentDemo
	aiConsentChoices = 3
)

// MaybeAskAIConsent opens the first-run AI consent question when the editor
// has no effective boundary yet: nothing is configured and the user has never
// answered. A user who already configured a provider is not asked — their
// config is the answer — and the env override DMED_AI_CONSENT skips the modal
// for scripted runs.
func (m *Model) MaybeAskAIConsent() {
	if m.cfg.AI.EffectiveConsent() != "" {
		return
	}
	m.openAIConsent()
}

// openAIConsent opens the question, preselecting the boundary already in
// force when there is one (the palette command reopens it to change a decision).
func (m *Model) openAIConsent() {
	m.aiConsentOpen = true
	switch m.cfg.AI.EffectiveConsent() {
	case config.ConsentOwn:
		m.aiConsentSel = aiConsentOwn
	case config.ConsentDemo:
		m.aiConsentSel = aiConsentDemo
	default:
		// Local is the privacy-safe default: Enter without reading sends
		// nothing off the machine, and the description names the requirement.
		m.aiConsentSel = aiConsentLocal
	}
}

// aiConsentBlocked enforces the effective privacy boundary before a request is
// launched. When the boundary is unanswered it reopens the first-run question
// instead of sending silently, and says why on the status line. It returns
// true when the caller must stop.
func (m *Model) aiConsentBlocked() bool {
	if m.cfg.AI.RequestAllowed() {
		return false
	}
	if m.cfg.AI.EffectiveConsent() == "" {
		m.openAIConsent()
	}
	m.msg = m.t("ai.consent_required")
	return true
}

// handleAIConsent owns the keyboard while the first-run question is open.
// Escape is deliberately not a close key: the question has to be answered
// (Ctrl+C still quits through the global bindings), because dismissing it
// silently would leave the boundary undecided.
func (m *Model) handleAIConsent(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("ai-consent", s) {
	case "ai-consent.prev":
		m.aiConsentSel = (m.aiConsentSel + aiConsentChoices - 1) % aiConsentChoices
	case "ai-consent.next":
		m.aiConsentSel = (m.aiConsentSel + 1) % aiConsentChoices
	case "ai-consent.pick-local":
		m.aiConsentSel = aiConsentLocal
	case "ai-consent.pick-own":
		m.aiConsentSel = aiConsentOwn
	case "ai-consent.pick-demo":
		m.aiConsentSel = aiConsentDemo
	case "ai-consent.confirm":
		return m.confirmAIConsent()
	}
	return nil
}

// confirmAIConsent applies the highlighted choice, writes the decision to the
// global config and closes the modal. Choosing "own provider" also opens the
// AI preferences wizard, since the user still has to name the provider and
// type the key.
func (m *Model) confirmAIConsent() tea.Cmd {
	path := config.ConfigPath()
	var err error
	own := false
	switch m.aiConsentSel {
	case aiConsentLocal:
		p := config.ResolvePreset("Ollama (local)")
		m.cfg.AI.Provider = p.Name
		m.cfg.AI.OllamaURL = p.BaseURL
		m.cfg.AI.Model = ""
		m.cfg.AI.APIKey = ""
		m.cfg.AI.APIPath = p.APIPath
		m.cfg.AI.ModelsPath = p.ModelsPath
		m.cfg.AI.FreeFallback = false
		m.cfg.AI.Consent = config.ConsentLocal
		if _, err = config.WriteAI(path, m.cfg.AI); err == nil {
			err = config.WriteAIConsent(path, config.ConsentLocal)
		}
	case aiConsentOwn:
		own = true
		// No provider is written yet: the wizard the user is about to see
		// owns those keys. Only the boundary is persisted, and it disables
		// the keyless fallback in this session and every later one.
		m.cfg.AI.FreeFallback = false
		m.cfg.AI.Consent = config.ConsentOwn
		err = config.WriteAIConsent(path, config.ConsentOwn)
	default:
		p := config.PollinationsPreset()
		m.cfg.AI.Provider = p.Name
		m.cfg.AI.OllamaURL = p.BaseURL
		m.cfg.AI.Model = ""
		m.cfg.AI.APIKey = ""
		m.cfg.AI.APIPath = p.APIPath
		m.cfg.AI.ModelsPath = p.ModelsPath
		m.cfg.AI.FreeFallback = true
		m.cfg.AI.Consent = config.ConsentDemo
		if _, err = config.WriteAI(path, m.cfg.AI); err == nil {
			err = config.WriteAIConsent(path, config.ConsentDemo)
		}
	}
	m.aiConsentOpen = false
	m.ai = m.aiProvider(m.cfg.AI.Model)
	if err != nil {
		m.msg = m.t("ai.consent_save_failed", err.Error())
	} else {
		m.msg = m.t("ai.consent_saved")
	}
	if own {
		return m.startAISettings()
	}
	return nil
}

// aiConsentPanel paints the full-screen question: a title, a short intro, and
// the three choices, each with its own description. It fills h rows like the
// other full-screen panels.
func (m Model) aiConsentPanel(h int) []string {
	rows := make([]string, 0, h)
	rows = append(rows, statusHiStyle.Render(m.t("ai.consent_title")))
	rows = append(rows, "")
	for _, line := range strings.Split(m.t("ai.consent_intro"), "\n") {
		rows = append(rows, statusStyle.Render(" "+line))
	}
	rows = append(rows, "")
	options := []struct {
		num, title, desc string
	}{
		{"1", "ai.consent_local_t", "ai.consent_local_d"},
		{"2", "ai.consent_own_t", "ai.consent_own_d"},
		{"3", "ai.consent_demo_t", "ai.consent_demo_d"},
	}
	selStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)
	for i, o := range options {
		marker := " "
		if i == m.aiConsentSel {
			marker = ">"
		}
		line := " " + statusHiStyle.Render(marker) + " " + selStyle.Render(o.num+". ") + m.t(o.title)
		if i == m.aiConsentSel {
			line = selStyle.Render(" " + marker + " " + o.num + ". " + m.t(o.title))
		}
		rows = append(rows, line)
		rows = append(rows, hintStyle.Render("      "+m.t(o.desc)))
	}
	return rows
}

// aiConsentBottom is the hint row under the question, in the same shape as the
// other full-screen panels' bottom lines.
func (m Model) aiConsentBottom() string {
	line := statusHiStyle.Render(m.t("ai.consent_title")) + statusStyle.Render(m.t("ai.consent_bottom"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// aiBoundaryLabel is the persistent status-bar mark of where AI requests go:
// LOCAL when the configured endpoint is on this machine (Ollama, or an
// OpenAI-compatible server on localhost/127.0.0.1/::1), CLOUD otherwise and
// always for the keyless fallback. It returns "" only while the boundary is
// unanswered (untouched config, no consent), which is the bare Model a unit
// test or golden screen builds; a real launch answers the question first.
func (m Model) aiBoundaryLabel() string {
	if m.cfg.AI.EffectiveConsent() == "" {
		return ""
	}
	if m.aiFallback {
		return m.t("status.ai_cloud")
	}
	if m.cfg.AI.LocalEndpoint() {
		return m.t("status.ai_local")
	}
	return m.t("status.ai_cloud")
}

// aiBoundaryMarker is the painted chip for the status bar.
func (m Model) aiBoundaryMarker() string {
	label := m.aiBoundaryLabel()
	if label == "" {
		return ""
	}
	return statusHiStyle.Render(" " + label + " ")
}

// consentProvider guards a provider that runs outside the UI-thread request
// paths (the background agent runner and its sub-agents): every Models call
// and every stream checks the configured boundary first, so a session whose
// consent forbids an endpoint cannot reach it through a queued task either.
// The body is the same check the chat, ghost and inline paths make with
// aiConsentBlocked.
type consentProvider struct {
	inner   ai.Provider
	allowed func() bool
	reason  string
}

func (p consentProvider) Models(ctx context.Context) ([]string, error) {
	if !p.allowed() {
		return nil, errors.New(p.reason)
	}
	return p.inner.Models(ctx)
}

func (p consentProvider) ChatStream(ctx context.Context, req ai.Request, h ai.Handler) error {
	if !p.allowed() {
		return errors.New(p.reason)
	}
	return p.inner.ChatStream(ctx, req, h)
}
