package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/lsp"
)

// The three rules the row lives by, driven through Update the way a reply and
// a keystroke actually arrive: a stale reply is dropped, a matching one opens
// the row, and any command key takes it away again. A dismissed row must also
// stay dismissed — a reply still in flight cannot reopen it.
func TestSignatureRowThroughUpdate(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	help := &lsp.SignatureHelp{Signatures: []lsp.Signature{{
		Label: "F(a int, b string)", Params: []string{"a int", "b string"}, Active: 1,
	}}}

	m.sigGen = 7
	next, _ := m.Update(lspSigMsg{gen: 6, help: help})
	m = next.(Model)
	if m.sigOpen {
		t.Fatal("a stale reply opened the row")
	}

	next, _ = m.Update(lspSigMsg{gen: 7, help: help})
	m = next.(Model)
	if !m.sigOpen {
		t.Fatal("the reply did not open the row")
	}
	if got := m.contextBottomExtraRows(); got != 1 {
		t.Fatalf("bottom rows = %d, the row must take exactly one", got)
	}
	if row := m.contextBottomRow(); !strings.Contains(row, "F(a int, ") {
		t.Fatalf("bottom row = %q, want the signature", row)
	}

	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.sigOpen {
		t.Fatal("Esc did not dismiss the row")
	}
	// The generation moved with the dismissal, so the reply that was already
	// on its way finds a row that is no longer wanted.
	next, _ = m.Update(lspSigMsg{gen: 7, help: help})
	m = next.(Model)
	if m.sigOpen {
		t.Fatal("a reply for a dismissed row reopened it")
	}
}

// An empty answer means "not inside a call": the row closes, and nothing is
// reported on the status bar — that is the normal answer, not a failure.
func TestSignatureEmptyReplyIsSilent(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	m.sigOpen = true
	next, _ := m.Update(lspSigMsg{gen: m.sigGen})
	m = next.(Model)
	if m.sigOpen {
		t.Fatal("an empty answer left the row open")
	}
	if m.msg != "" {
		t.Fatalf("an empty answer wrote %q to the status bar", m.msg)
	}
}

// Only "(" and "," ask for a signature: a paste, a letter or an arrow must not
// start a request, and with no server configured there is nothing to ask.
func TestSignatureTriggerRule(t *testing.T) {
	m := New()
	m.width, m.height = 80, 24
	for _, text := range []string{"", "a", "()", "x(", " "} {
		if cmd := m.triggerSignature(text); cmd != nil {
			t.Errorf("triggerSignature(%q) started a request", text)
		}
	}
	// The trigger characters are accepted by the rule and stop there, because
	// this model has no file and no server: no message, no panic.
	for _, text := range []string{"(", ","} {
		if cmd := m.triggerSignature(text); cmd != nil {
			t.Errorf("triggerSignature(%q) without a server returned a command", text)
		}
	}
	if m.sigOpen {
		t.Fatal("a trigger without a server opened the row")
	}
}
