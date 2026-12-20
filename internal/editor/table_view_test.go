package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/parquet-go/parquet-go"
)

func openTable(t *testing.T, name, content string) (Model, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(path)
	m.width, m.height = 100, 24
	t.Cleanup(func() {
		if m.tblReader != nil {
			_ = m.tblReader.Close()
		}
	})
	if !m.tblOpen {
		t.Fatalf("%s did not open the table viewer (msg=%q)", name, m.msg)
	}
	return m, path
}

func TestOpenPathOpensTableGrid(t *testing.T) {
	m, path := openTable(t, "people.csv", "name,age\nalex,30\nbob,40\n")
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("a table must open a viewer tab: %+v", m.tabs)
	}
	if got := strings.Join(m.tblCols, "|"); got != "name|age" {
		t.Fatalf("columns = %q", got)
	}
	if len(m.tblRows) != 2 || m.tblRows[0].Cells[0] != "alex" {
		t.Fatalf("rows = %+v", m.tblRows)
	}
	frame := plainRows(m.View().Content)
	if !strings.Contains(frame[1], "name") || !strings.Contains(strings.Join(frame, "\n"), "bob") {
		t.Fatalf("grid did not render header and data:\n%s", strings.Join(frame, "\n"))
	}
	for _, row := range frame {
		if len([]rune(row)) > m.width {
			t.Fatalf("row wider than screen: %q", row)
		}
	}
	bottom := stripANSI(m.tableBottom())
	if !strings.Contains(bottom, filepath.Base(path)) || !strings.Contains(bottom, "CSV") {
		t.Fatalf("bottom = %q", bottom)
	}
}

func TestTableNavigationPagingAndClose(t *testing.T) {
	var b strings.Builder
	b.WriteString("id\n")
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "%d\n", i)
	}
	m, _ := openTable(t, "big.csv", b.String())

	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown})
	m = press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.tblRow != 1 || m.tblCol != 0 {
		t.Fatalf("cursor = %d,%d; only one column exists", m.tblRow, m.tblCol)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.tblOff == 0 {
		t.Fatal("PgDn must load a later page")
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyHome})
	if m.tblOff != 0 || m.tblRow != 0 {
		t.Fatalf("Home: off=%d row=%d", m.tblOff, m.tblRow)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.tblTotal != 150 || m.tblOff != 120 || m.tblRow != 29 {
		t.Fatalf("End: total=%d off=%d row=%d", m.tblTotal, m.tblOff, m.tblRow)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.tblOpen {
		t.Fatal("Esc must close the grid")
	}
}

func TestTableWheelMovesRowsButClickDoesNotEdit(t *testing.T) {
	m, path := openTable(t, "x.tsv", "a\tb\n1\t2\n3\t4\n")
	before := m.tblRow
	if cmd := m.handleMouseWheel(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 40, Y: 5}); cmd != nil {
		t.Fatalf("wheel returned a command: %v", cmd)
	}
	if m.tblRow <= before {
		t.Fatalf("wheel did not move the row: %d -> %d", before, m.tblRow)
	}
	_ = m.handleMouseClick(tea.MouseClickMsg{X: 40, Y: 5})
	if m.tblRow <= before {
		t.Fatal("a click in the grid must not move the editor caret into a table")
	}
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("the table file must have a tab: %+v", m.tabs)
	}
}

func TestJSONLOpensWithRawRows(t *testing.T) {
	lines := make([]string, 0, 124)
	for i := 0; i < 52; i++ {
		lines = append(lines, fmt.Sprintf(`{"id":%d,"ok":true}`, i))
	}
	lines = append(lines, `{"id":52,"extra":1}`, `not json`)
	for i := 54; i < 124; i++ {
		lines = append(lines, fmt.Sprintf(`{"id":%d,"ok":true}`, i))
	}
	m, _ := openTable(t, "events.jsonl", strings.Join(lines, "\n"))
	if got := strings.Join(m.tblCols, "|"); got != "id|ok" {
		t.Fatalf("columns = %q", got)
	}
	var raw, bad bool
	for _, row := range m.tblRows {
		raw = raw || (row.Irregular && strings.Contains(row.Raw, "extra"))
		bad = bad || (row.Irregular && row.Raw == "not json")
	}
	if !raw || !bad {
		t.Fatalf("irregular rows must survive as raw text: %+v", m.tblRows)
	}
	m.tableGoto(52)
	frame := plainRows(m.View().Content)
	if !strings.Contains(strings.Join(frame, "\n"), "not json") {
		t.Fatalf("raw row missing from the frame:\n%s", strings.Join(frame, "\n"))
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if m.tblOff == 0 || len(m.tblRows) == 0 {
		t.Fatal("the second page must load")
	}
}

func TestParquetOpensInTheTableGrid(t *testing.T) {
	type record struct {
		ID   int64
		Name string
	}
	path := filepath.Join(t.TempDir(), "dump.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := parquet.Write(f, []record{{1, "alex"}, {2, "bob"}}); err != nil {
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
		t.Fatalf("a .parquet file must open the table grid (msg=%q)", m.msg)
	}
	if got := strings.Join(m.tblCols, "|"); got != "ID|Name" {
		t.Fatalf("columns = %q", got)
	}
	frame := strings.Join(plainRows(m.View().Content), "\n")
	if !strings.Contains(frame, "alex") || !strings.Contains(frame, "PARQUET") {
		t.Fatalf("parquet grid = %s", frame)
	}
}

func TestTableFallsBackToTextOnBadPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gone.csv")
	m := New(path)
	if m.tblOpen {
		t.Fatal("a missing file must not open the grid")
	}
	if len(m.tabs) != 1 || m.tabs[0].path != path {
		t.Fatalf("a missing .csv must fall through to a text tab: %+v", m.tabs)
	}
}

func TestStatusBarHidesIconsInTableViewer(t *testing.T) {
	m, _ := openTable(t, "a.csv", "a,b\n1,2\n")
	if m.statusIconsVisible() {
		t.Fatal("the table grid is a full-screen view; the icon strip must be hidden")
	}
	rows := plainRows(m.View().Content)
	if len(rows) != m.height {
		t.Fatalf("frame has %d rows, want %d", len(rows), m.height)
	}
	if got, want := stripANSI(rows[len(rows)-1]), stripANSI(m.statusBar()); got != want {
		t.Fatalf("last row = %q, want status bar %q", got, want)
	}
}
