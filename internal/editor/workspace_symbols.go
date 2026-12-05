package editor

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/lsp"
)

// Workspace symbols: one prompt over every file the language server indexes.
// The editor already has the document outline (one file, synchronous); this is
// the project-wide half, so it answers asynchronously, debounces the typing and
// drops a reply the query has moved past.
const (
	wsVisible  = 12
	wsDebounce = 150 * time.Millisecond
	wsDeadline = 2 * time.Second
)

// wsDebounceMsg fires after the typing settles. gen stamps it: a tick that
// arrives after another keystroke is not the query any more.
type wsDebounceMsg struct {
	gen int
	q   string
}

// wsResultMsg carries one server answer, stamped the same way.
type wsResultMsg struct {
	gen  int
	syms []lsp.WorkspaceSymbol
	err  error
}

func (m *Model) workspaceSymbolsOpen() bool { return m.wsOpen }

// openWorkspaceSymbols opens the picker and asks for the whole project. A
// server that never declared the capability is refused with a status message:
// an empty panel would read as "no symbols here", which is a different answer.
func (m *Model) openWorkspaceSymbols() tea.Cmd {
	t := m.cur()
	if t == nil || t.path == "" {
		m.msg = m.t("msg.no_lsp")
		return nil
	}
	if cmd, _, _ := m.lspResolve(strings.ToLower(filepath.Ext(t.path))); cmd == "" {
		m.msg = m.t("msg.no_lsp")
		return nil
	}
	m.ensureLSP()
	if m.lspClient == nil {
		m.msg = m.t("msg.no_lsp")
		return nil
	}
	if !m.lspClient.SupportsWorkspaceSymbols() {
		m.msg = m.t("msg.ws_unsupported")
		return nil
	}
	m.wsOpen = true
	m.wsQ = nil
	m.wsSyms = nil
	m.wsSel, m.wsOff = 0, 0
	m.wsLoading = true
	m.msg = ""
	return m.requestWorkspaceSymbols()
}

func (m *Model) closeWorkspaceSymbols() {
	m.wsOpen = false
	m.wsLoading = false
	m.msg = ""
	// A reply that arrives after this is dropped by the generation.
	m.wsGen++
}

// requestWorkspaceSymbols starts one query. The command blocks for at most
// wsDeadline: a server that indexes slowly must not leave the panel spinning
// forever, and the timeout is reported like any other answer.
func (m *Model) requestWorkspaceSymbols() tea.Cmd {
	if m.lspClient == nil {
		return nil
	}
	c := m.lspClient
	q := string(m.wsQ)
	m.wsGen++
	gen := m.wsGen
	m.wsLoading = true
	return func() tea.Msg {
		type reply struct {
			syms []lsp.WorkspaceSymbol
			err  error
		}
		ch := make(chan reply, 1)
		go func() {
			syms, err := c.WorkspaceSymbols(q)
			ch <- reply{syms: syms, err: err}
		}()
		select {
		case r := <-ch:
			return wsResultMsg{gen: gen, syms: r.syms, err: r.err}
		case <-time.After(wsDeadline):
			return wsResultMsg{gen: gen, err: errWorkspaceTimeout}
		}
	}
}

// handleWorkspaceResult installs a reply the query still wants.
func (m *Model) handleWorkspaceResult(msg wsResultMsg) tea.Cmd {
	if !m.wsOpen || msg.gen != m.wsGen {
		return nil
	}
	m.wsLoading = false
	if msg.err != nil {
		m.msg = m.t("msg.ws_err", msg.err.Error())
		m.wsSyms = nil
		return nil
	}
	m.wsSyms = msg.syms
	m.wsSel, m.wsOff = 0, 0
	if len(msg.syms) == 0 && len(m.wsQ) > 0 {
		m.msg = m.t("msg.ws_none")
	}
	return nil
}

// handleWorkspaceSymbols drives the picker. Every printable key is query text:
// the prompt is the whole point, so there are no single-letter commands here.
func (m *Model) handleWorkspaceSymbols(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("symbols", s) {
	case "symbols.close":
		m.closeWorkspaceSymbols()
	case "symbols.enter":
		m.openWorkspaceSymbol()
	case "symbols.up":
		if n := len(m.wsSyms); n > 0 {
			m.wsSel = (m.wsSel - 1 + n) % n
			m.clampWorkspaceWindow()
		}
	case "symbols.down":
		if n := len(m.wsSyms); n > 0 {
			m.wsSel = (m.wsSel + 1) % n
			m.clampWorkspaceWindow()
		}
	case "symbols.page-up":
		m.wsSel -= wsVisible
		m.clampWorkspaceWindow()
	case "symbols.page-down":
		m.wsSel += wsVisible
		m.clampWorkspaceWindow()
	case "symbols.top":
		m.wsSel = 0
		m.clampWorkspaceWindow()
	case "symbols.bottom":
		m.wsSel = len(m.wsSyms) - 1
		m.clampWorkspaceWindow()
	case "symbols.erase":
		if n := len(m.wsQ); n > 0 {
			m.wsQ = m.wsQ[:n-1]
			m.wsSel, m.wsOff = 0, 0
			return m.scheduleWorkspaceQuery()
		}
	case paneUnbound:
		return nil
	default:
		if msg.Text != "" {
			m.wsQ = append(m.wsQ, []rune(msg.Text)...)
			m.wsSel, m.wsOff = 0, 0
			return m.scheduleWorkspaceQuery()
		}
	}
	return nil
}

// scheduleWorkspaceQuery arms the debounce. The tick carries the generation it
// was armed with, so a keystroke that lands first makes it a no-op.
func (m *Model) scheduleWorkspaceQuery() tea.Cmd {
	m.wsGen++
	gen := m.wsGen
	q := string(m.wsQ)
	m.wsLoading = true
	return tea.Tick(wsDebounce, func(time.Time) tea.Msg {
		return wsDebounceMsg{gen: gen, q: q}
	})
}

func (m *Model) handleWsDebounce(msg wsDebounceMsg) tea.Cmd {
	if !m.wsOpen || msg.gen != m.wsGen || msg.q != string(m.wsQ) {
		return nil
	}
	return m.requestWorkspaceSymbols()
}

// openWorkspaceSymbol jumps to the symbol under the cursor.
func (m *Model) openWorkspaceSymbol() {
	if len(m.wsSyms) == 0 || m.wsSel >= len(m.wsSyms) {
		return
	}
	sym := m.wsSyms[m.wsSel]
	m.wsOpen = false
	m.wsLoading = false
	m.wsGen++
	m.openLocation(sym.Path, sym.Line+1, sym.Col+1)
}

func (m *Model) clampWorkspaceWindow() {
	n := len(m.wsSyms)
	if n == 0 {
		m.wsSel, m.wsOff = 0, 0
		return
	}
	if m.wsSel < 0 {
		m.wsSel = 0
	}
	if m.wsSel > n-1 {
		m.wsSel = n - 1
	}
	if m.wsSel < m.wsOff {
		m.wsOff = m.wsSel
	}
	if m.wsSel >= m.wsOff+wsVisible {
		m.wsOff = m.wsSel - wsVisible + 1
	}
	if m.wsOff < 0 {
		m.wsOff = 0
	}
	if maxOff := n - wsVisible; m.wsOff > maxOff {
		m.wsOff = maxOff
		if m.wsOff < 0 {
			m.wsOff = 0
		}
	}
}

func (m Model) wsPanelRows() int {
	n := len(m.wsSyms)
	if n > wsVisible {
		n = wsVisible
	}
	if n < 1 {
		n = 1
	}
	return n + 2 // prompt row + hint row
}

func (m Model) wsExtraRows() int {
	if !m.wsOpen {
		return 0
	}
	return m.wsPanelRows() + 1 // divider
}

// workspaceSymbolsPanel renders the picker under the editor.
func (m Model) workspaceSymbolsPanel() []string {
	rows := make([]string, 0, m.wsPanelRows())
	prompt := statusHiStyle.Render(" "+m.t("ws.prompt")+" ") + string(m.wsQ)
	if m.wsLoading {
		prompt += hintStyle.Render(" …")
	}
	prompt += cursorStyle.Render(" ")
	rows = append(rows, padTo(prompt, m.width))

	n := len(m.wsSyms)
	if n == 0 {
		rows = append(rows, statusStyle.Render(padTo(" "+m.t("ws.empty"), m.width)))
	} else {
		end := m.wsOff + wsVisible
		if end > n {
			end = n
		}
		for i := m.wsOff; i < end; i++ {
			rows = append(rows, m.wsRow(m.wsSyms[i], i == m.wsSel))
		}
	}
	rows = append(rows, hintStyle.Render(padTo(" "+m.t("ws.hint"), m.width)))
	return rows
}

func (m Model) wsRow(sym lsp.WorkspaceSymbol, selected bool) string {
	loc := m.relPath(sym.Path) + ":" + itoa(sym.Line+1)
	label := " " + m.symKindGlyph(sym.Kind) + " " + sym.Name
	if sym.Detail != "" {
		label += "  " + sym.Detail
	}
	right := hintStyle.Render(loc)
	// The name runs long and the location is what tells two same-named
	// symbols apart: clip the left half, keep the right one.
	avail := m.width - lipgloss.Width(right) - 4
	if avail < 8 {
		avail = 8
	}
	if lipgloss.Width(label) > avail {
		label = clipRunLine(label, avail)
	}
	gap := m.width - lipgloss.Width(label) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := label + strings.Repeat(" ", gap) + right
	if selected {
		return statusHiStyle.Reverse(true).Render(padTo(line, m.width))
	}
	return padTo(line, m.width)
}

// errWorkspaceTimeout is the panel's own bound, so a slow server is reported as
// a timeout the reader can understand rather than as a client error.
var errWorkspaceTimeout = wsTimeoutError{}

type wsTimeoutError struct{}

func (wsTimeoutError) Error() string { return "timed out" }
