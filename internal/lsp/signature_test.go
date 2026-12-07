package lsp

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Signature help arrives in shapes that differ between servers, and each of
// them is a place the row would come out empty: a parameter label as a string
// or as offsets, documentation as a string or as {kind,value}, and
// activeParameter on the help or on one overload.
func TestParseSignatureHelp(t *testing.T) {
	res := json.RawMessage(`{
		"signatures": [
			{"label": "Println(a ...any) (n int, err error)",
			 "documentation": "Println formats using the default formats.",
			 "parameters": [{"label": "a ...any"}]},
			{"label": "Println(a ...any)",
			 "parameters": [{"label": "a ...any"}]}
		],
		"activeSignature": 1,
		"activeParameter": 0
	}`)
	h, err := parseSignatureHelp(res)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if h == nil || len(h.Signatures) != 2 {
		t.Fatalf("help = %+v, want two signatures", h)
	}
	if h.Active != 1 {
		t.Fatalf("active signature = %d, want 1", h.Active)
	}
	if got := h.Signatures[0].Doc; !strings.Contains(got, "Println formats") {
		t.Fatalf("documentation = %q", got)
	}
	if got := h.Signatures[1].Params; len(got) != 1 || got[0] != "a ...any" {
		t.Fatalf("params = %q", got)
	}
	if got := h.Signatures[1].Active; got != 0 {
		t.Fatalf("active parameter = %d, want 0 from the help level", got)
	}
}

func TestParseSignatureHelpOffsetsAndOverride(t *testing.T) {
	// A parameter label given as [start,end] offsets into the signature label,
	// a MarkupContent documentation, and an activeParameter that overrides the
	// help-level index on its own overload.
	res := json.RawMessage(`{
		"signatures": [
			{"label": "F(x int, y string)",
			 "documentation": {"kind": "markdown", "value": "**F** does it"},
			 "parameters": [{"label": [2, 7]}, {"label": [9, 17]}],
			 "activeParameter": 1}
		],
		"activeSignature": 0
	}`)
	h, err := parseSignatureHelp(res)
	if err != nil || h == nil {
		t.Fatalf("parse: %v %+v", err, h)
	}
	sig := h.Signatures[0]
	if len(sig.Params) != 2 || sig.Params[0] != "x int" || sig.Params[1] != "y string" {
		t.Fatalf("params = %q, want the label slices", sig.Params)
	}
	if sig.Active != 1 {
		t.Fatalf("active parameter = %d, want the overload's 1", sig.Active)
	}
	if sig.Doc != "**F** does it" {
		t.Fatalf("doc = %q", sig.Doc)
	}
}

func TestParseSignatureHelpEmpty(t *testing.T) {
	for _, res := range []string{`{}`, `{"signatures": []}`, `null`} {
		h, err := parseSignatureHelp(json.RawMessage(res))
		if err != nil || h != nil {
			t.Errorf("parseSignatureHelp(%s) = %+v, %v; want nil, nil", res, h, err)
		}
	}
}

func TestParseSignatureHelpClampsActive(t *testing.T) {
	res := json.RawMessage(`{"signatures":[{"label":"F()"}],"activeSignature":9}`)
	h, err := parseSignatureHelp(res)
	if err != nil || h == nil {
		t.Fatalf("parse: %v %+v", err, h)
	}
	if h.Active != 0 {
		t.Fatalf("active = %d, an out-of-range index must clamp to the first", h.Active)
	}
}

func TestParamLabelRefusesBadSpan(t *testing.T) {
	// A span that names nothing is dropped rather than sliced into a panic.
	if got := paramLabel(json.RawMessage(`[5, 2]`), "F(a)"); got != "" {
		t.Fatalf("paramLabel = %q, want empty", got)
	}
	if got := paramLabel(json.RawMessage(`[2, 99]`), "F(a)"); got != "a)" {
		t.Fatalf("paramLabel = %q, want the clamped slice", got)
	}
}

// TestSignatureHelpWire pins the request as well as the reply: the trigger
// character is what tells a server this is a call being typed, and a
// signatureHelp sent without it is the request a server may answer with
// nothing.
func TestSignatureHelpWire(t *testing.T) {
	r := &RecWriter{}
	c := clientWithWriter(r)

	res := json.RawMessage(`{"signatures":[{"label":"G(n int)","parameters":[{"label":"n int"}]}],"activeSignature":0,"activeParameter":0}`)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- res
				delete(c.pending, id)
			}
			c.mu.Unlock()
			time.Sleep(2 * time.Millisecond)
		}
	}()

	h, err := c.SignatureHelp("/tmp/x.go", 3, 7, "(")
	if err != nil {
		t.Fatalf("SignatureHelp: %v", err)
	}
	if h == nil || len(h.Signatures) != 1 || h.Signatures[0].Label != "G(n int)" {
		t.Fatalf("help = %+v", h)
	}
	wire := r.Buf.String()
	for _, want := range []string{
		`"textDocument/signatureHelp"`,
		`"triggerKind":2`,
		`"triggerCharacter":"("`,
		`"line":3`,
		`"character":7`,
	} {
		if !strings.Contains(wire, want) {
			t.Fatalf("the request is missing %s:\n%s", want, wire)
		}
	}
}

// A call with no trigger character still sends a context: some servers answer
// invoked-only requests and ignore one with no context at all.
func TestSignatureHelpInvokedContext(t *testing.T) {
	r := &RecWriter{}
	c := clientWithWriter(r)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			c.mu.Lock()
			for id, ch := range c.pending {
				ch <- json.RawMessage(`null`)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			time.Sleep(2 * time.Millisecond)
		}
	}()
	if _, err := c.SignatureHelp("/tmp/x.go", 0, 0, ""); err != nil {
		t.Fatalf("SignatureHelp: %v", err)
	}
	if wire := r.Buf.String(); !strings.Contains(wire, `"triggerKind":1`) {
		t.Fatalf("an invoked request must carry triggerKind 1:\n%s", wire)
	}
}
