package editor

import (
	"strings"
	"testing"

	"dmed/internal/lsp"
)

// The row is one line: the active overload's label with the parameter the
// caret is in called out. These are the shapes a server can answer with, and
// the two ways the row goes wrong — no highlight, or no text at all.
func TestSignatureText(t *testing.T) {
	h := &lsp.SignatureHelp{Active: 1, Signatures: []lsp.Signature{
		{Label: "F(a int)", Params: []string{"a int"}, Active: 0},
		{Label: "F(a int, b string)", Params: []string{"a int", "b string"}, Active: 1},
	}}
	label, active := signatureText(h)
	if label != "F(a int, b string)" {
		t.Fatalf("label = %q, want the active overload", label)
	}
	if active != "b string" {
		t.Fatalf("active = %q, want the second parameter", active)
	}

	// A server that names no parameter: the label is still worth showing.
	h.Signatures[1].Active = -1
	if label, active := signatureText(h); label == "" || active != "" {
		t.Fatalf("no-parameter reply = %q / %q", label, active)
	}

	// An index past the parameter list is not a highlight and not a panic.
	h.Signatures[1].Active = 7
	if label, active := signatureText(h); label == "" || active != "" {
		t.Fatalf("out-of-range parameter = %q / %q", label, active)
	}

	if label, active := signatureText(nil); label != "" || active != "" {
		t.Fatalf("nil help = %q / %q, want an empty row", label, active)
	}
}

// A signature wider than the screen is cut, with the terminal's own ellipsis;
// the parameter that survived the cut is still the one highlighted.
func TestSignatureRowClips(t *testing.T) {
	m := Model{width: 24}
	m.g = unicodeGlyphs
	m.sigOpen = true
	m.sigHelp = &lsp.SignatureHelp{Signatures: []lsp.Signature{{
		Label:  "SomeVeryLongFunctionName(first int, second string)",
		Params: []string{"first int", "second string"},
		Active: 0,
	}}}
	row := m.signatureRow()
	if !strings.Contains(row, "…") {
		t.Fatalf("a long signature must be cut with an ellipsis: %q", row)
	}
	if strings.Contains(row, "second string") {
		t.Fatalf("the cut row still carries the tail: %q", row)
	}

	// A parameter the cut removed is not highlighted: the text and the style
	// have to describe the same string. Once the row fits, the active parameter
	// is the styled run.
	m.width = 70
	m.sigHelp.Signatures[0].Active = 1
	row = m.signatureRow()
	if !strings.Contains(row, statusHiStyle.Render("second string")) {
		t.Fatalf("the active parameter is not the highlighted run: %q", row)
	}

	// Closed means no row, so the bottom line keeps showing whatever it did.
	m.sigOpen = false
	if row := m.signatureRow(); row != "" {
		t.Fatalf("a closed signature painted %q", row)
	}
}
