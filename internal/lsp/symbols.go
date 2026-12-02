package lsp

import (
	"encoding/json"
	"errors"
)

// Workspace symbols: the project-wide search behind "Symbols: Search Workspace".
// The request is cheap for a server that indexes the project and useless for one
// that does not, so the capability the server declared in `initialize` decides
// whether the editor asks at all — an empty list from a server that never
// supported the method reads exactly like "this project has no symbols".

// MaxWorkspaceSymbols caps one reply. A workspace query over a large project can
// return tens of thousands of hits; the picker deliberately shows the first page
// worth, and a cap is what keeps the parse and the panel bounded.
const MaxWorkspaceSymbols = 500

// ErrWorkspaceSymbolsUnsupported is the refusal for a server that never declared
// workspaceSymbolProvider. The editor turns it into a status message rather than
// an empty panel.
var ErrWorkspaceSymbolsUnsupported = errors.New("lsp: server does not support workspace symbols")

// WorkspaceSymbol is one hit. Unlike DocumentSymbol it lives in a file, so it
// carries the path it was found in.
type WorkspaceSymbol struct {
	Name   string
	Kind   int
	Detail string
	Path   string // host path, decoded from the file:// URI
	Line   int    // 0-indexed
	Col    int    // 0-indexed
}

// SupportsWorkspaceSymbols reports what the server declared during initialize.
// A server that has not answered yet answers false: the picker says so instead
// of hanging on a handshake that may never finish.
func (c *Client) SupportsWorkspaceSymbols() bool { return c.workspaceSymbols.Load() }

// WorkspaceSymbols asks the server for symbols matching query ("", the whole
// project). The caller bounds the wait; this method keeps the client's own
// timeout as the last resort.
func (c *Client) WorkspaceSymbols(query string) ([]WorkspaceSymbol, error) {
	if !c.SupportsWorkspaceSymbols() {
		return nil, ErrWorkspaceSymbolsUnsupported
	}
	res, err := c.call("workspace/symbol", map[string]interface{}{"query": query})
	if err != nil {
		return nil, err
	}
	return parseWorkspaceSymbols(res), nil
}

// parseWorkspaceSymbolCapability reads `capabilities.workspaceSymbolProvider`
// out of an initialize result. The capability is either a bool or an options
// object; both mean "supported".
func parseWorkspaceSymbolCapability(res json.RawMessage) bool {
	if len(res) == 0 {
		return false
	}
	var out struct {
		Capabilities struct {
			WorkspaceSymbolProvider json.RawMessage `json:"workspaceSymbolProvider"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return false
	}
	raw := out.Capabilities.WorkspaceSymbolProvider
	if len(raw) == 0 {
		return false
	}
	var enabled bool
	if err := json.Unmarshal(raw, &enabled); err == nil {
		return enabled
	}
	// An object of options: presence is the answer.
	var opts map[string]interface{}
	return json.Unmarshal(raw, &opts) == nil
}

// rawWorkspaceSymbol is the wire shape: flat SymbolInformation / WorkspaceSymbol
// entries with a location. `location` may be a Location object (uri + range) or,
// for a symbol with no file, absent — those rows cannot be jumped to and are
// dropped.
type rawWorkspaceSymbol struct {
	Name     string `json:"name"`
	Kind     int    `json:"kind"`
	Detail   string `json:"detail"`
	Location struct {
		URI   string `json:"uri"`
		Range struct {
			Start struct {
				Line      int `json:"line"`
				Character int `json:"character"`
			} `json:"start"`
		} `json:"range"`
	} `json:"location"`
}

// parseWorkspaceSymbols keeps the first MaxWorkspaceSymbols entries that name a
// file. A malformed reply is an empty list: the panel already knows how to say
// "nothing found".
func parseWorkspaceSymbols(res json.RawMessage) []WorkspaceSymbol {
	if len(res) == 0 {
		return nil
	}
	var raw []rawWorkspaceSymbol
	if err := json.Unmarshal(res, &raw); err != nil {
		return nil
	}
	out := make([]WorkspaceSymbol, 0, len(raw))
	for _, r := range raw {
		if len(out) >= MaxWorkspaceSymbols {
			break
		}
		if r.Location.URI == "" {
			continue
		}
		out = append(out, WorkspaceSymbol{
			Name:   r.Name,
			Kind:   r.Kind,
			Detail: r.Detail,
			Path:   uriToPath(r.Location.URI),
			Line:   r.Location.Range.Start.Line,
			Col:    r.Location.Range.Start.Character,
		})
	}
	return out
}
