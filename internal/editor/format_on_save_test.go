package editor

import (
	"errors"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/lsp"
)

// formatOnSaveModel is a model whose save waits for a language server, with a
// stub client standing in for the server: the request is built but never run,
// so the test drives the reply itself. The file has no built-in language, so
// the [lsp] entry is what gives it one.
func formatOnSaveModel(t *testing.T, dir, name, content string) Model {
	t.Helper()
	f := writeTemp(t, dir, name, content)
	m := New(f)
	m.width, m.height = 80, 24
	m.cfg.Editor.FormatOnSave = true
	m.cfg.LSP.Languages = map[string]string{"txt": "stub-lsp"}
	m.lspClient = &lsp.Client{}
	return m
}

// wholeLineEdit replaces the buffer with newText, the way a formatter's
// full-document reply does.
func wholeLineEdit(m Model, newText string) *lsp.WorkspaceEdit {
	buf := m.cur().buf
	return &lsp.WorkspaceEdit{Files: map[string][]lsp.TextEdit{
		m.cur().path: {{
			StartLine: 0, StartCol: 0,
			EndLine: buf.LineCount() - 1, EndCol: len(buf.LineAt(buf.LineCount() - 1)),
			NewText: newText,
		}},
	}}
}

// A save with format_on_save on does not write before the formatter answers:
// the bytes on disk must be the bytes the human is about to see, not the
// unformatted ones that happened to be in the buffer when Ctrl+S was pressed.
func TestFormatOnSaveDefersTheWrite(t *testing.T) {
	dir := t.TempDir()
	m := formatOnSaveModel(t, dir, "notes.txt", "one\n")
	typeStr(m, "two")

	cmd := m.saveActive()
	if cmd == nil {
		t.Fatal("the save must wait for the formatter")
	}
	if !m.formatSavePaths[m.cur().path] {
		t.Fatalf("formatSavePaths = %v, want %q pending", m.formatSavePaths, m.cur().path)
	}
	if data, err := os.ReadFile(m.cur().path); err != nil || string(data) != "one\n" {
		t.Fatalf("the file was written before the formatter answered: %q (%v)", data, err)
	}

	next, _ := m.Update(lspFormatMsg{path: m.cur().path, edit: wholeLineEdit(m, "formatted")})
	nm := next.(Model)
	if len(nm.formatSavePaths) != 0 {
		t.Fatal("the deferred save was not finished")
	}
	if nm.cur().buf.Dirty() {
		t.Fatal("the buffer must be clean once the deferred save landed")
	}
	data, err := os.ReadFile(nm.cur().path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "formatted\n" {
		t.Fatalf("saved = %q, want the formatted text", data)
	}
}

// A formatter that fails must not eat the save: the human asked for the bytes
// to be on disk, and the error belongs on the status line, not in place of the
// write.
func TestFormatOnSaveFailureStillWrites(t *testing.T) {
	dir := t.TempDir()
	m := formatOnSaveModel(t, dir, "notes.txt", "one\n")
	typeStr(m, "two")

	if cmd := m.saveActive(); cmd == nil {
		t.Fatal("the save must wait for the formatter")
	}
	next, _ := m.Update(lspFormatMsg{path: m.cur().path, err: errors.New("boom")})
	nm := next.(Model)

	if nm.cur().buf.Dirty() {
		t.Fatal("the buffer must be clean: a failed formatter still saves")
	}
	data, err := os.ReadFile(nm.cur().path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "twoone\n" {
		t.Fatalf("saved = %q, want the buffer's own text", data)
	}
	if !strings.Contains(nm.msg, "boom") {
		t.Fatalf("the formatter's failure is not on the status line: %q", nm.msg)
	}
}

// Two tabs saving while the formatter is still thinking must not finish each
// other's save: the answer names its own file, and the pending set is keyed by
// path for exactly that reason.
func TestFormatOnSaveKeepsTwoSavesApart(t *testing.T) {
	dir := t.TempDir()
	a := formatOnSaveModel(t, dir, "a.txt", "alpha\n")
	b := formatOnSaveModel(t, dir, "b.txt", "bravo\n")
	m := a
	m.tabs = append(m.tabs, b.tabs...)
	m.setActiveTab(0)
	typeStr(m, "A")
	m.setActiveTab(1)
	typeStr(m, "B")

	if cmd := m.saveActive(); cmd == nil {
		t.Fatal("the save must wait for the formatter")
	}
	m.setActiveTab(0)
	if cmd := m.saveActive(); cmd == nil {
		t.Fatal("the second save must wait for the formatter too")
	}
	if len(m.formatSavePaths) != 2 {
		t.Fatalf("pending = %v, want both files", m.formatSavePaths)
	}

	// The second tab answers first. It must write the second file, not the
	// active one.
	next, _ := m.Update(lspFormatMsg{path: b.cur().path, edit: wholeLineEdit(b, "BRAVO")})
	nm := next.(Model)
	if data, err := os.ReadFile(b.cur().path); err != nil || string(data) != "BRAVO\n" {
		t.Fatalf("b was not written by its own answer: %q (%v)", data, err)
	}
	if data, err := os.ReadFile(a.cur().path); err != nil || string(data) != "alpha\n" {
		t.Fatalf("a was written before its answer: %q (%v)", data, err)
	}
	if !nm.formatSavePaths[a.cur().path] {
		t.Fatal("the first save must still be pending")
	}

	next, _ = nm.Update(lspFormatMsg{path: a.cur().path, edit: wholeLineEdit(nm, "ALPHA")})
	nm = next.(Model)
	if data, err := os.ReadFile(a.cur().path); err != nil || string(data) != "ALPHA\n" {
		t.Fatalf("a = %q (%v), want its own formatted text", data, err)
	}
	if len(nm.formatSavePaths) != 0 {
		t.Fatalf("pending = %v, want none left", nm.formatSavePaths)
	}
}

// With no server for the language, format_on_save must not turn every Ctrl+S
// into a message about a missing language server: the file is written at once.
func TestFormatOnSaveWithoutAServerWritesAtOnce(t *testing.T) {
	dir := t.TempDir()
	f := writeTemp(t, dir, "plain.txt", "")
	m := New(f)
	m.width, m.height = 80, 24
	m.cfg.Editor.FormatOnSave = true
	typeStr(m, "hello")

	if cmd := m.saveActive(); cmd != nil {
		t.Fatal("a language with no server must save synchronously")
	}
	if len(m.formatSavePaths) != 0 {
		t.Fatal("nothing can be waiting on a server that does not exist")
	}
	data, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello\n" {
		t.Fatalf("saved = %q", data)
	}
}

// A ranged format names what it laid out, so a selection format is not
// reported as if the whole file had been rewritten.
func TestRangedFormatSaysWhatItFormatted(t *testing.T) {
	dir := t.TempDir()
	f := writeTemp(t, dir, "notes.txt", "one\ntwo\n")
	m := New(f)
	m.width, m.height = 80, 24
	m.lspClient = &lsp.Client{} // stub: DidChange with a nil transport is a no-op

	m.handleLspFormatMsg(lspFormatMsg{edit: wholeLineEdit(m, "formatted"), ranged: true})
	if !strings.Contains(m.msg, "selection") {
		t.Fatalf("status = %q, want the selection named", m.msg)
	}
}

// Closing a tab and answering "save" saves that tab and closes it — it must not
// take the whole editor down with it, the way the reset flags used to.
func TestQuitConfirmSavesAndClosesOnlyTheTab(t *testing.T) {
	dir := t.TempDir()
	a := writeTemp(t, dir, "a.txt", "alpha\n")
	b := writeTemp(t, dir, "b.txt", "bravo\n")
	m := New(a, b)
	m.width, m.height = 80, 24
	typeStr(m, "X")
	m.quitConfirm, m.quitTab, m.pendingQuit = true, true, true

	next, cmd := m.Update(tea.KeyPressMsg{Text: "y"})
	nm := next.(Model)
	if cmd != nil {
		t.Fatalf("closing one of two tabs must not quit the editor (cmd = %v)", cmd)
	}
	if len(nm.tabs) != 1 {
		t.Fatalf("%d tabs left, want the saved one closed", len(nm.tabs))
	}
	data, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Xbravo\n" {
		t.Fatalf("the closed tab was not saved: %q", data)
	}
	if nm.quitConfirm || nm.pendingQuit || nm.quitTab {
		t.Fatal("the confirm flags must be cleared")
	}
}

// Declining the save while closing one tab closes that tab and leaves the
// editor running: the same flag reset guarded this arm too.
func TestQuitConfirmDeclineClosesOnlyTheTab(t *testing.T) {
	dir := t.TempDir()
	a := writeTemp(t, dir, "a.txt", "alpha\n")
	b := writeTemp(t, dir, "b.txt", "bravo\n")
	m := New(a, b)
	m.width, m.height = 80, 24
	typeStr(m, "X")
	m.quitConfirm, m.quitTab, m.pendingQuit = true, true, true

	next, cmd := m.Update(tea.KeyPressMsg{Text: "n"})
	nm := next.(Model)
	if cmd != nil {
		t.Fatalf("discarding one tab's edits must not quit the editor (cmd = %v)", cmd)
	}
	if len(nm.tabs) != 1 {
		t.Fatalf("%d tabs left, want the unsaved one closed", len(nm.tabs))
	}
	data, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "bravo\n" {
		t.Fatalf("declining the save must not write: %q", data)
	}
}

// A quit confirmed while the formatter is still running has to wait for the
// write: quitting on a dirty buffer loses exactly the edit the human just
// agreed to save.
func TestQuitConfirmWaitsForTheFormatter(t *testing.T) {
	dir := t.TempDir()
	a := writeTemp(t, dir, "a.txt", "alpha\n")
	b := writeTemp(t, dir, "b.txt", "bravo\n")
	m := New(a, b)
	m.width, m.height = 80, 24
	m.cfg.Editor.FormatOnSave = true
	m.cfg.LSP.Languages = map[string]string{"txt": "stub-lsp"}
	m.lspClient = &lsp.Client{}
	typeStr(m, "X")
	m.quitConfirm, m.quitTab, m.pendingQuit = true, true, true

	next, cmd := m.Update(tea.KeyPressMsg{Text: "y"})
	nm := next.(Model)
	if cmd == nil {
		t.Fatal("the save must wait for the formatter")
	}
	if !nm.deferCloseTab || nm.deferQuit {
		t.Fatalf("deferred answer = close:%v quit:%v, want the tab close", nm.deferCloseTab, nm.deferQuit)
	}
	if len(nm.tabs) != 2 {
		t.Fatal("the tab was closed before its bytes were on disk")
	}
	if nm.quitConfirm || nm.pendingQuit || nm.quitTab {
		t.Fatal("the confirm must not stay open while the formatter runs")
	}

	next, _ = nm.Update(lspFormatMsg{path: b})
	nm = next.(Model)
	if len(nm.tabs) != 1 {
		t.Fatalf("%d tabs left, want the deferred close to have run", len(nm.tabs))
	}
	if nm.deferCloseTab || nm.deferQuit {
		t.Fatal("the deferred answer must be consumed once")
	}
	data, err := os.ReadFile(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "Xbravo\n" {
		t.Fatalf("the deferred save wrote %q", data)
	}
}
