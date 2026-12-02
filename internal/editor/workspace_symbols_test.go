package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/lsp"
)

func TestWorkspaceResultInstallsAndDropsStaleReplies(t *testing.T) {
	m := New()
	m.wsOpen = true
	m.wsGen = 7

	stale := wsResultMsg{gen: 6, syms: []lsp.WorkspaceSymbol{{Name: "old"}}}
	m.handleWorkspaceResult(stale)
	if len(m.wsSyms) != 0 {
		t.Fatalf("a stale reply repopulated the list: %+v", m.wsSyms)
	}

	fresh := wsResultMsg{gen: 7, syms: []lsp.WorkspaceSymbol{{Name: "new"}}}
	m.handleWorkspaceResult(fresh)
	if len(m.wsSyms) != 1 || m.wsSyms[0].Name != "new" {
		t.Fatalf("fresh reply dropped: %+v", m.wsSyms)
	}
	if m.wsLoading {
		t.Fatal("the picker still says it is loading")
	}

	// A reply after the panel closed must not resurrect it.
	m.closeWorkspaceSymbols()
	m.handleWorkspaceResult(wsResultMsg{gen: m.wsGen, syms: []lsp.WorkspaceSymbol{{Name: "late"}}})
	if len(m.wsSyms) != 1 {
		t.Fatalf("a closed picker took a reply: %+v", m.wsSyms)
	}
}

func TestWorkspaceTypingSchedulesAStampedQuery(t *testing.T) {
	m := New()
	m.wsOpen = true

	cmd := m.handleWorkspaceSymbols("a", tea.KeyPressMsg{Text: "a"})
	if cmd == nil {
		t.Fatal("typing must arm the debounce")
	}
	m.handleWorkspaceSymbols("b", tea.KeyPressMsg{Text: "b"})
	if got := string(m.wsQ); got != "ab" {
		t.Fatalf("query = %q", got)
	}
	gen := m.wsGen

	// The older tick is stale and must not reach the server.
	if msg := cmd(); msg != nil {
		if d, ok := msg.(wsDebounceMsg); ok {
			if d.gen == gen {
				t.Fatalf("the first tick still carries the current generation: %+v", d)
			}
			if m.handleWsDebounce(d) != nil {
				t.Fatal("a stale tick started a request")
			}
		}
	}

	// The current one asks for the current text.
	cur := m.scheduleWorkspaceQuery()
	msg, ok := cur().(wsDebounceMsg)
	if !ok {
		t.Fatal("the debounce tick did not produce its message")
	}
	if msg.q != "ab" || msg.gen != m.wsGen {
		t.Fatalf("tick = %+v (gen %d)", msg, m.wsGen)
	}
}

func TestWorkspaceBackspaceWidensTheQuery(t *testing.T) {
	m := New()
	m.wsOpen = true
	m.wsQ = []rune("abc")
	m.handleWorkspaceSymbols("backspace", tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := string(m.wsQ); got != "ab" {
		t.Fatalf("query = %q", got)
	}
}

func TestWorkspaceEnterOpensTheSymbol(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc Alpha() {}\n")
	m := New()
	m.root = dir
	m.wsOpen = true
	m.wsSyms = []lsp.WorkspaceSymbol{
		{Name: "Alpha", Kind: 12, Path: src, Line: 2, Col: 5},
		{Name: "Beta", Kind: 12, Path: src, Line: 0, Col: 0},
	}

	m.handleWorkspaceSymbols("enter", tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.wsOpen {
		t.Fatal("picking a symbol must close the picker")
	}
	if got := m.activeTab().path; got != normalizePath(dir, src) {
		t.Fatalf("opened %q", got)
	}
	if ln := m.cur().buf.CurLine(); ln != 2 {
		t.Fatalf("caret line = %d", ln)
	}
	if col := m.cur().buf.Col(); col != 5 {
		t.Fatalf("caret col = %d", col)
	}
	if !strings.Contains(m.msg, "main.go:3") {
		t.Fatalf("status = %q", m.msg)
	}
}

func TestWorkspacePanelRendersHintAndEmptyState(t *testing.T) {
	m := New()
	m.wsOpen = true
	rows := m.workspaceSymbolsPanel()
	if len(rows) != m.wsPanelRows() {
		t.Fatalf("rows = %d, want %d", len(rows), m.wsPanelRows())
	}
	if !strings.Contains(rows[0], m.t("ws.prompt")) {
		t.Fatalf("prompt row = %q", rows[0])
	}
	if !strings.Contains(strings.Join(rows, "\n"), m.t("ws.empty")) {
		t.Fatalf("no empty state:\n%s", strings.Join(rows, "\n"))
	}

	m.wsSyms = []lsp.WorkspaceSymbol{{Name: "Alpha", Kind: 12, Path: "/p/main.go", Line: 4, Col: 0}}
	rows = m.workspaceSymbolsPanel()
	body := strings.Join(rows, "\n")
	if !strings.Contains(body, "Alpha") || !strings.Contains(body, "main.go:5") {
		t.Fatalf("symbol row missing:\n%s", body)
	}
	if !strings.Contains(body, m.t("ws.hint")) {
		t.Fatalf("hint row missing:\n%s", body)
	}
}

func TestWorkspaceExtraRowsOnlyWhenOpen(t *testing.T) {
	m := New()
	if m.wsExtraRows() != 0 {
		t.Fatal("a closed picker must take no rows")
	}
	m.wsOpen = true
	if got, want := m.wsExtraRows(), m.wsPanelRows()+1; got != want {
		t.Fatalf("extra rows = %d, want %d", got, want)
	}
}

func TestWorkspacePickerWithoutLanguageServerSaysSo(t *testing.T) {
	dir := t.TempDir()
	p := writeTemp(t, dir, "notes.txt", "hello\n")
	m := New(p)
	m.root = dir
	// A .txt tab has no language server in the table, so the refusal is the
	// first thing that happens.
	m.openWorkspaceSymbols()
	if m.wsOpen {
		t.Fatal("the picker opened without a server")
	}
	if m.msg == "" {
		t.Fatal("no status message for the refusal")
	}
}
