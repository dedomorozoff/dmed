package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/parquet-go/parquet-go"

	"dmed/internal/agent"
	"dmed/internal/vcs"
)

// openTableEdit opens a table whose directory is the project root, so the
// edit's project-relative path and the Applier root agree.
func openTableEdit(t *testing.T, name, content string) (Model, string) {
	t.Helper()
	m, path := openTable(t, name, content)
	m.root = filepath.Dir(path)
	m.repo = nil // a project without git: the apply path is what is under test
	return m, path
}

func TestTableEditStartsAndCancels(t *testing.T) {
	m, _ := openTableEdit(t, "people.csv", "name,age\nalex,30\nbob,40\n")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tblEdit == nil {
		t.Fatal("Enter must start the cell editor")
	}
	if got := string(m.tblEdit.buf); got != "alex" {
		t.Fatalf("edit buffer = %q, want alex", got)
	}
	bottom := stripANSI(m.tableEditLine())
	if !strings.Contains(bottom, "name") || !strings.Contains(bottom, "alex") {
		t.Fatalf("edit line = %q", bottom)
	}
	// The grid paints the typed value in place while the editor is open.
	m = typeStr(m, "X")
	frame := strings.Join(plainRows(m.View().Content), "\n")
	if !strings.Contains(frame, "alexX") {
		t.Fatalf("live preview missing:\n%s", frame)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := string(m.tblEdit.buf); got != "alex" {
		t.Fatalf("buffer after backspace = %q", got)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.tblEdit != nil || !m.tblOpen {
		t.Fatalf("Esc must cancel the edit only: edit=%v open=%v", m.tblEdit != nil, m.tblOpen)
	}
	// Typing while editing must reach the cell, not the table's commands.
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeStr(m, "q")
	if m.tblEdit == nil || string(m.tblEdit.buf) != "alexq" {
		t.Fatalf("q did not type into the cell: %+v", m.tblEdit)
	}
}

func TestTableEditCommitOpensReviewAndAcceptApplies(t *testing.T) {
	content := "name,age\nalex,30\nbob,40\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeStr(m, "X")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("Enter must open the agent review (msg=%q)", m.msg)
	}
	if m.tblEdit != nil {
		t.Fatal("the cell editor must close once the review opens")
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("the file was written before the review accepted: %q", disk)
	}
	task, ok := m.agentQueue.Find(m.agentReviewTaskID)
	if !ok || task.Status != agent.StatusReview || len(task.Changes) != 1 {
		t.Fatalf("review task = %+v ok=%v", task, ok)
	}
	ch := task.Changes[0]
	if ch.Path != "people.csv" || ch.Binary {
		t.Fatalf("change = %+v", ch)
	}
	if ch.Orig != content {
		t.Fatalf("Orig = %q, want exact disk content", ch.Orig)
	}
	if want := "name,age\nalexX,30\nbob,40\n"; ch.New != want {
		t.Fatalf("New = %q, want %q", ch.New, want)
	}
	modified := false
	for _, r := range m.agentReviewRows {
		if r.Type == vcs.DiffModified {
			modified = true
		}
	}
	if !modified {
		t.Fatalf("review has no modified row: %+v", m.agentReviewRows)
	}
	// While the review is up it owns the keyboard and the screen, not the
	// grid behind it.
	row := m.tblRow
	m = typeStr(m, "j")
	if m.tblRow != row {
		t.Fatalf("j scrolled the grid under the review: row %d -> %d", row, m.tblRow)
	}
	plain := strings.Join(plainRows(m.View().Content), "\n")
	if !strings.Contains(plain, "alexX") || !strings.Contains(plain, "30") {
		t.Fatalf("review does not paint the change:\n%s", plain)
	}

	// Accept: the change lands through the Applier, the grid stays open on the
	// same cell and shows the new value.
	m = typeStr(m, "y")
	newReader := m.tblReader
	if newReader != nil {
		t.Cleanup(func() { _ = newReader.Close() })
	}
	if m.agentReviewMode || !m.tblOpen {
		t.Fatalf("after accept: review=%v tblOpen=%v (msg=%q)", m.agentReviewMode, m.tblOpen, m.msg)
	}
	disk, _ = os.ReadFile(path)
	if string(disk) != "name,age\nalexX,30\nbob,40\n" {
		t.Fatalf("disk = %q", disk)
	}
	got, _ := m.agentQueue.Find(task.ID)
	if got.Status != agent.StatusApplied {
		t.Fatalf("task status = %s", got.Status)
	}
	if len(m.tblRows) == 0 || m.tblRows[0].Cells[0] != "alexX" {
		t.Fatalf("grid not reloaded with the accepted value: %+v", m.tblRows)
	}
	if m.tblRow != 0 || m.tblCol != 0 {
		t.Fatalf("cursor moved after accept: row=%d col=%d", m.tblRow, m.tblCol)
	}
	if m.agentOpen || m.agentFocus {
		t.Fatal("the agent panel must not paint over the grid after accept")
	}
}

func TestTableEditRejectLeavesFileAndGridUntouched(t *testing.T) {
	content := "name,age\nalex,30\nbob,40\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeStr(m, "X")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("review did not open (msg=%q)", m.msg)
	}
	m = typeStr(m, "n")
	if m.agentReviewMode || !m.tblOpen {
		t.Fatalf("after reject: review=%v tblOpen=%v", m.agentReviewMode, m.tblOpen)
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("reject wrote the file: %q", disk)
	}
	if len(m.tblRows) == 0 || m.tblRows[0].Cells[0] != "alex" {
		t.Fatalf("grid changed after reject: %+v", m.tblRows)
	}
	if m.tblRow != 0 || m.tblCol != 0 {
		t.Fatalf("cursor moved after reject: row=%d col=%d", m.tblRow, m.tblCol)
	}
}

func TestTableEditRefusesANoOpValue(t *testing.T) {
	content := "name,age\nalex,30\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentReviewMode || m.tblEdit != nil {
		t.Fatalf("no-op edit: review=%v edit=%v", m.agentReviewMode, m.tblEdit != nil)
	}
	if !strings.Contains(stripANSI(m.msg), "unchanged") {
		t.Fatalf("msg = %q", m.msg)
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("no-op edit touched the file: %q", disk)
	}
}

func TestTableEditSecondColumnAndMultiPageRow(t *testing.T) {
	var b strings.Builder
	b.WriteString("id,value\n")
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, "%d,v%d\n", i, i)
	}
	m, _ := openTableEdit(t, "big.csv", b.String())
	// Row 65 lives on the second page (offset 60): the edit must address the
	// absolute row, not the page-relative cursor.
	m.tableGoto(65)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyRight}) // column "value"
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = typeStr(m, "X")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("review did not open (msg=%q)", m.msg)
	}
	task, _ := m.agentQueue.Find(m.agentReviewTaskID)
	if len(task.Changes) != 1 {
		t.Fatalf("changes = %+v", task.Changes)
	}
	lines := strings.Split(task.Changes[0].New, "\n")
	if len(lines) != 72 || lines[66] != "65,v65X" || lines[65] != "64,v64" || lines[67] != "66,v66" {
		t.Fatalf("wrong row edited: %q", lines[65:68])
	}
}

func TestTableEditRefusesIrregularJSONLRow(t *testing.T) {
	lines := make([]string, 0, 54)
	for i := 0; i < 52; i++ {
		lines = append(lines, fmt.Sprintf(`{"id":%d,"ok":true}`, i))
	}
	lines = append(lines, `{"id":52,"extra":1}`, `not json`)
	m, _ := openTableEdit(t, "events.jsonl", strings.Join(lines, "\n"))
	m.tableGoto(52)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tblEdit != nil {
		t.Fatalf("an irregular row must not open the editor: %+v", m.tblEdit)
	}
	if !strings.Contains(stripANSI(m.msg), "does not match") {
		t.Fatalf("msg = %q", m.msg)
	}
}

func TestTableEditRefusesParquet(t *testing.T) {
	type record struct {
		ID   int64
		Name string
	}
	path := filepath.Join(t.TempDir(), "dump.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := parquet.Write(f, []record{{1, "alex"}}); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	m := New(path)
	m.width, m.height = 100, 24
	t.Cleanup(func() {
		if m.tblReader != nil {
			_ = m.tblReader.Close()
		}
	})
	if !m.tblOpen {
		t.Fatalf("parquet did not open the grid (msg=%q)", m.msg)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.tblEdit != nil {
		t.Fatalf("parquet must not open the cell editor: %+v", m.tblEdit)
	}
	if !strings.Contains(stripANSI(m.msg), "read-only") {
		t.Fatalf("msg = %q", m.msg)
	}
	for _, code := range []rune{'n', 'd'} {
		m.msg = ""
		m = press(m, tea.KeyPressMsg{Code: code, Mod: tea.ModCtrl})
		if m.agentReviewMode || !strings.Contains(stripANSI(m.msg), "read-only") {
			t.Fatalf("ctrl+%c on parquet: review=%v msg=%q", code, m.agentReviewMode, m.msg)
		}
	}
}

func TestTableInsertRowReviewAcceptJumpsToNewRow(t *testing.T) {
	content := "name,age\nalex,30\nbob,40\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("Ctrl+N must open the review (msg=%q)", m.msg)
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("insert wrote the file before accept: %q", disk)
	}
	task, ok := m.agentQueue.Find(m.agentReviewTaskID)
	if !ok || task.Status != agent.StatusReview || len(task.Changes) != 1 {
		t.Fatalf("review task = %+v ok=%v", task, ok)
	}
	if want := content + ",\n"; task.Changes[0].New != want || task.Changes[0].Orig != content {
		t.Fatalf("change = %+v", task.Changes[0])
	}
	m = typeStr(m, "y")
	newReader := m.tblReader
	if newReader != nil {
		t.Cleanup(func() { _ = newReader.Close() })
	}
	if m.agentReviewMode || !m.tblOpen {
		t.Fatalf("after accept: review=%v tblOpen=%v (msg=%q)", m.agentReviewMode, m.tblOpen, m.msg)
	}
	disk, _ = os.ReadFile(path)
	if string(disk) != content+",\n" {
		t.Fatalf("disk = %q", disk)
	}
	if m.tblTotal != 3 || m.tblOff+m.tblRow != 2 {
		t.Fatalf("cursor not on the appended row: total=%d off=%d row=%d", m.tblTotal, m.tblOff, m.tblRow)
	}
	if len(m.tblRows) < 3 || m.tblRows[2].Cells[0] != "" {
		t.Fatalf("grid rows = %+v", m.tblRows)
	}
}

func TestTableInsertRowRejectLeavesTheFileAlone(t *testing.T) {
	content := "name,age\nalex,30\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("review did not open (msg=%q)", m.msg)
	}
	m = typeStr(m, "n")
	if m.agentReviewMode || !m.tblOpen || m.tblFocusLast {
		t.Fatalf("after reject: review=%v tblOpen=%v focusLast=%v", m.agentReviewMode, m.tblOpen, m.tblFocusLast)
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("reject wrote the file: %q", disk)
	}
	if m.tblRow != 0 || len(m.tblRows) != 1 {
		t.Fatalf("grid moved after reject: row=%d rows=%+v", m.tblRow, m.tblRows)
	}
}

func TestTableDeleteRowReviewAcceptKeepsCursorPosition(t *testing.T) {
	content := "name,age\nalex,30\nbob,40\ncid,50\n"
	m, path := openTableEdit(t, "people.csv", content)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown}) // cursor on bob
	m = press(m, tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("Ctrl+D must open the review (msg=%q)", m.msg)
	}
	disk, _ := os.ReadFile(path)
	if string(disk) != content {
		t.Fatalf("delete wrote the file before accept: %q", disk)
	}
	task, _ := m.agentQueue.Find(m.agentReviewTaskID)
	if len(task.Changes) != 1 {
		t.Fatalf("changes = %+v", task.Changes)
	}
	if want := "name,age\nalex,30\ncid,50\n"; task.Changes[0].New != want || task.Changes[0].Orig != content {
		t.Fatalf("change = %+v", task.Changes[0])
	}
	m = typeStr(m, "y")
	newReader := m.tblReader
	if newReader != nil {
		t.Cleanup(func() { _ = newReader.Close() })
	}
	if m.agentReviewMode || !m.tblOpen {
		t.Fatalf("after accept: review=%v tblOpen=%v (msg=%q)", m.agentReviewMode, m.tblOpen, m.msg)
	}
	disk, _ = os.ReadFile(path)
	if string(disk) != "name,age\nalex,30\ncid,50\n" {
		t.Fatalf("disk = %q", disk)
	}
	if m.tblRow != 1 || len(m.tblRows) != 2 || m.tblRows[1].Cells[0] != "cid" {
		t.Fatalf("cursor/grid after delete: row=%d rows=%+v", m.tblRow, m.tblRows)
	}
}
