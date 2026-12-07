package editor

import (
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/lsp"
)

// Signature help is the parameter list of the call the caret is inside. It
// appears when a "(" opens a call or a "," moves to the next argument, and it
// is gone as soon as anything else happens — the row is a reading aid, not a
// mode. The request carries sigGen, so a reply that arrives after the caret
// moved on is dropped: the same rule completion and the ghost text follow.
//
// The row sits on the one line above the status bar (contextBottomRow), which
// is the row every prompt uses. A floating box over the buffer would either
// cover the line the caret is on or vanish when the call starts at the top of
// the viewport; a fixed row is always in the same place.

type lspSigMsg struct {
	gen  int
	help *lsp.SignatureHelp
}

// closeSignature hides the row and re-arms the generation stamp, so a reply
// still in flight cannot open what the user just dismissed.
func (m *Model) closeSignature() {
	m.sigOpen = false
	m.sigHelp = nil
	m.sigGen++
}

// triggerSignature asks the server for the signature of the call the caret has
// just opened or advanced. Only a single typed character is a trigger: a paste
// is not a keystroke, and a "(" in the middle of one is not a call opening.
//
// No server is silence, not an error: most files in a project have no language
// server, and a message on every bracket would be noise.
func (m *Model) triggerSignature(text string) tea.Cmd {
	if len(text) != 1 || (text != "(" && text != ",") {
		return nil
	}
	t := m.cur()
	if t == nil || t.path == "" {
		return nil
	}
	cmd, _, lang := m.lspResolve(strings.ToLower(filepath.Ext(t.path)))
	if cmd == "" {
		return nil
	}
	if m.lspClient == nil {
		m.ensureLSP()
	}
	if m.lspClient == nil {
		return nil
	}
	c := m.lspClient
	path := t.path
	line, col := t.buf.CurLine(), t.buf.Col()
	btext := t.buf.Text()
	trigger := text
	m.sigGen++
	gen := m.sigGen
	return func() tea.Msg {
		_ = c.EnsureOpened(path, lang, btext)
		c.DidChange(path, btext, 1)
		h, err := c.SignatureHelp(path, line, col, trigger)
		if err != nil {
			return lspSigMsg{gen: gen}
		}
		return lspSigMsg{gen: gen, help: h}
	}
}

// signatureText is the row's plain text and the parameter inside it that the
// caret is in. Pure, so the formatting is tested without a server.
func signatureText(h *lsp.SignatureHelp) (label, active string) {
	if h == nil || len(h.Signatures) == 0 {
		return "", ""
	}
	sig := h.Signatures[h.Active]
	label = strings.TrimSpace(sig.Label)
	if sig.Active >= 0 && sig.Active < len(sig.Params) {
		active = sig.Params[sig.Active]
	}
	return label, active
}

// signatureRow paints the active overload on the bottom row. A signature wider
// than the screen is cut with the terminal's own ellipsis glyph, and the active
// parameter is highlighted only when it survived the cut.
func (m Model) signatureRow() string {
	if !m.sigOpen {
		return ""
	}
	label, active := signatureText(m.sigHelp)
	if label == "" {
		return ""
	}
	room := m.width - 2 // one leading space, one trailing
	if room < 8 {
		room = 8
	}
	if runes := []rune(label); len(runes) > room {
		label = string(runes[:room-len([]rune(m.g.ellipsis))]) + m.g.ellipsis
	}
	var line string
	if i := strings.Index(label, active); active != "" && i >= 0 {
		line = statusStyle.Render(" "+label[:i]) + statusHiStyle.Render(active) + statusStyle.Render(label[i+len(active):])
	} else {
		line = statusStyle.Render(" " + label)
	}
	if fill := m.width - lipgloss.Width(line); fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}
