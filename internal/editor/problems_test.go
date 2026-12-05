package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/lsp"
	"dmed/internal/run"
)

func TestProblemListMergesDiagsAndTheFailedTask(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc main() {\n\tboom()\n}\n")
	m := New(src)
	m.root = dir
	abs := normalizePath(dir, src)
	m.diags[abs] = []lsp.Diagnostic{
		{Line: 3, Col: 1, Severity: 1, Message: "undefined: boom", Source: "gopls"},
		{Line: 1, Col: 0, Severity: 2, Message: "unused", Source: "gopls"},
	}
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "test"},
		Exit: 1,
		Lines: []string{
			"ok  example.com/x",
			"main.go:3:2: some other complaint",
		},
	}

	list := m.problemList()
	if len(list) != 3 {
		t.Fatalf("problems = %+v", list)
	}
	// Sorted by line inside one file.
	if list[0].line != 1 || list[1].line != 2 || list[2].line != 3 {
		t.Fatalf("order = %+v", list)
	}
	if list[0].message != "unused" {
		t.Fatalf("warning first = %+v", list[0])
	}
	if list[2].message != "undefined: boom" {
		t.Fatalf("diagnostic sorted after the task row: %+v", list[2])
	}
	// The task row is an error and carries the task name as its source.
	mid := list[1]
	if mid.severity != 1 || mid.source != "test" {
		t.Fatalf("task row = %+v", mid)
	}
	if !strings.Contains(mid.message, "some other complaint") {
		t.Fatalf("task row message = %q", mid.message)
	}
	if mid.line != 2 || mid.col != 1 {
		t.Fatalf("task row position = %d:%d", mid.line, mid.col)
	}
}

func TestProblemListSkipsStoppedAndRunningTasks(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "a.go", "package a\n")
	m := New(src)
	m.root = dir
	m.runSnap = run.Snapshot{Task: run.Task{Name: "test"}, Exit: 1, Running: true,
		Lines: []string{"a.go:1:1: boom"}}
	if got := m.problemList(); len(got) != 0 {
		t.Fatalf("a running task reported problems: %+v", got)
	}
	m.runSnap.Running = false
	m.runSnap.Stopped = true
	if got := m.problemList(); len(got) != 0 {
		t.Fatalf("a stopped task reported problems: %+v", got)
	}
	m.runSnap.Stopped = false
	if got := m.problemList(); len(got) != 1 {
		t.Fatalf("a failed task must report: %+v", got)
	}
}

func TestProblemListDropsTheDuplicate(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nvar x = nope\n")
	m := New(src)
	m.root = dir
	abs := normalizePath(dir, src)
	m.diags[abs] = []lsp.Diagnostic{
		{Line: 2, Col: 8, Severity: 1, Message: "undefined: nope", Source: "gopls"},
	}
	m.runSnap = run.Snapshot{Task: run.Task{Name: "build"}, Exit: 2,
		Lines: []string{"undefined: nope"}}
	m.runSnap.Lines = []string{"main.go:3:9: undefined: nope"}

	list := m.problemList()
	// The task row says the same thing, but its message carries the path, so
	// the identity differs; what must never happen is one row listed twice
	// with the same words at the same line.
	seen := map[string]bool{}
	for _, p := range list {
		k := problemKey(p)
		if seen[k] {
			t.Fatalf("duplicate row %q", p.message)
		}
		seen[k] = true
	}
	if len(list) != 2 {
		t.Fatalf("problems = %+v", list)
	}
	if list[0].severity != 1 || list[0].source != "gopls" {
		t.Fatalf("the diagnostic did not win the first row: %+v", list[0])
	}
}

func TestProblemsFilterAndErase(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc main() {}\n")
	m := New(src)
	m.root = dir
	abs := normalizePath(dir, src)
	m.diags[abs] = []lsp.Diagnostic{
		{Line: 0, Col: 0, Severity: 1, Message: "first"},
		{Line: 2, Col: 0, Severity: 1, Message: "second"},
	}
	m.openProblems()
	m.handleProblems("/", tea.KeyPressMsg{Text: "/"})
	if !m.problemsInput {
		t.Fatal("/ must open the filter field")
	}
	for _, r := range "second" {
		m.handleProblems(string(r), tea.KeyPressMsg{Text: string(r)})
	}
	// A letter typed into the field is text even when the panel binds it: "s"
	// is not a command, and neither is the "q" of the next query.
	for _, r := range " q" {
		m.handleProblems(string(r), tea.KeyPressMsg{Text: string(r)})
	}
	if !m.problemsOpen || !m.problemsInput {
		t.Fatalf("typing left the panel in a bad state: open=%v input=%v", m.problemsOpen, m.problemsInput)
	}
	if got := string(m.problemsQ); got != "second q" {
		t.Fatalf("query = %q", got)
	}
	if len(m.problemsFiltered()) != 0 {
		t.Fatalf("a query with no match still found rows: %+v", m.problemsFiltered())
	}
	// Backspace widens it again, and Enter leaves the field keeping the query.
	m.handleProblems("backspace", tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.handleProblems("backspace", tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := string(m.problemsQ); got != "second" {
		t.Fatalf("query after erase = %q", got)
	}
	m.handleProblems("enter", tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.problemsInput {
		t.Fatal("Enter must leave the field")
	}
	if len(m.problemsFiltered()) != 1 {
		t.Fatalf("filter did not narrow: %+v", m.problemsFiltered())
	}
	// Esc in the field clears the query and keeps the panel.
	m.handleProblems("/", tea.KeyPressMsg{Text: "/"})
	m.handleProblems("esc", tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.problemsOpen || m.problemsInput {
		t.Fatalf("Esc in the field must only close the field: open=%v input=%v", m.problemsOpen, m.problemsInput)
	}
	if len(m.problemsQ) != 0 || len(m.problemsFiltered()) != 2 {
		t.Fatalf("Esc left the filter: %q %+v", string(m.problemsQ), m.problemsFiltered())
	}
}

func TestProblemsEnterOpensTheRow(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc main() {\n\tboom()\n}\n")
	m := New(src)
	m.root = dir
	abs := normalizePath(dir, src)
	m.diags[abs] = []lsp.Diagnostic{
		{Line: 3, Col: 1, Severity: 1, Message: "undefined: boom"},
	}
	m.openProblems()
	m.handleProblems("enter", tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.activeTab().path; got != abs {
		t.Fatalf("opened %q", got)
	}
	if ln := m.cur().buf.CurLine(); ln != 3 {
		t.Fatalf("caret line = %d", ln)
	}
	if col := m.cur().buf.Col(); col != 1 {
		t.Fatalf("caret col = %d", col)
	}
}

func TestProblemsPanelCountsAndRows(t *testing.T) {
	dir := t.TempDir()
	src := writeTemp(t, dir, "main.go", "package main\n\nfunc main() {}\n")
	m := New(src)
	m.root = dir
	abs := normalizePath(dir, src)
	m.diags[abs] = []lsp.Diagnostic{
		{Line: 0, Col: 0, Severity: 1, Message: "an error"},
		{Line: 1, Col: 0, Severity: 2, Message: "a warning"},
		{Line: 2, Col: 0, Severity: 4, Message: "a hint"},
	}
	m.openProblems()
	rows := m.problemsPanel()
	if len(rows) != m.problemsPanelHeight() {
		t.Fatalf("rows = %d, want %d", len(rows), m.problemsPanelHeight())
	}
	header := strings.Join(rows[:1], "")
	if !strings.Contains(header, "1") || !strings.Contains(header, "PROBLEMS") {
		t.Fatalf("header = %q", header)
	}
	body := strings.Join(rows[1:], "\n")
	for _, want := range []string{"an error", "a warning", "a hint", "main.go:1:1"} {
		if !strings.Contains(body, want) {
			t.Fatalf("row %q missing:\n%s", want, body)
		}
	}
	// The selected row is the first one and is reversed, so the body of the
	// row still reads as text.
	if !strings.Contains(rows[1], "an error") {
		t.Fatalf("first row = %q", rows[1])
	}
}

func TestProblemsEmptyPanelSaysSo(t *testing.T) {
	m := New()
	m.root = t.TempDir()
	m.openProblems()
	rows := m.problemsPanel()
	if !strings.Contains(strings.Join(rows, "\n"), m.t("problems.empty")) {
		t.Fatalf("no empty state:\n%s", strings.Join(rows, "\n"))
	}
}

func TestProblemsExtraRowsOnlyWhenOpen(t *testing.T) {
	m := New()
	if m.problemsExtraRows() != 0 {
		t.Fatal("a closed panel must take no rows")
	}
	m.openProblems()
	if got, want := m.problemsExtraRows(), m.problemsPanelHeight()+1; got != want {
		t.Fatalf("extra rows = %d, want %d", got, want)
	}
}
