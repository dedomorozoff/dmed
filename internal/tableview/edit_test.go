package tableview

import (
	"os"
	"strings"
	"testing"
)

func TestCellChangeCSVQuotesAndKeepsOtherBytes(t *testing.T) {
	content := "name,note\r\nalex,\"a,b\"\r\nbob,plain\r\n"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := r.CellValue(0, 1); err != nil || got != "a,b" {
		t.Fatalf("CellValue = %q, %v", got, err)
	}
	orig, next, err := r.CellChange(1, 0, "bob, jr")
	if err != nil {
		t.Fatal(err)
	}
	if orig != content {
		t.Fatalf("Orig = %q, want exact disk content", orig)
	}
	want := "name,note\r\nalex,\"a,b\"\r\n\"bob, jr\",plain\r\n"
	if next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
	_, next, err = r.CellChange(0, 1, `say "hi"`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, "\nalex,\"say \"\"hi\"\"\"\r\n") {
		t.Fatalf("quoted value not escaped: %q", next)
	}
}

func TestCellChangeCSVMultilineRecordAndNoFinalNewline(t *testing.T) {
	content := "a,b\n\"multi\nline\",2\nx,y"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := r.CellValue(0, 0); err != nil || got != "multi\nline" {
		t.Fatalf("multiline CellValue = %q, %v", got, err)
	}
	_, next, err := r.CellChange(0, 1, "3")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a,b\n\"multi\nline\",3\nx,y"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
	// The last record has no terminator and a short row: editing a later
	// column extends it without inventing a trailing newline.
	_, next, err = r.CellChange(1, 1, "z")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a,b\n\"multi\nline\",2\nx,z"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
}

func TestCellChangeCSVShortRowAndExtension(t *testing.T) {
	content := "a,b,c\n1\n2,3,4"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := r.CellValue(0, 2); err != nil || got != "" {
		t.Fatalf("missing cell = %q, %v", got, err)
	}
	_, next, err := r.CellChange(0, 2, "x")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a,b,c\n1,,x\n2,3,4"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
}

func TestCellChangeTSVQuotesSeparators(t *testing.T) {
	content := "a\tb\n1\t2\n"
	path := writeTable(t, "a.tsv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, next, err := r.CellChange(0, 1, "has\ttab")
	if err != nil {
		t.Fatal(err)
	}
	if want := "a\tb\n1\t\"has\ttab\"\n"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
	// The re-encoded record parses back to the same cell.
	round := writeTable(t, "round.tsv", next)
	rr, err := Open(round)
	if err != nil {
		t.Fatal(err)
	}
	defer rr.Close()
	rows, err := rr.Page(0, 5)
	if err != nil || len(rows) != 1 || rows[0].Cells[1] != "has\ttab" {
		t.Fatalf("round trip = %+v, %v", rows, err)
	}
}

func TestCellChangeJSONLKeepsTypesAndRewritesObject(t *testing.T) {
	content := "{\"id\":1,\"name\":\"alex\"}\n{\"id\":2,\"name\":\"bob\"}\n"
	path := writeTable(t, "a.jsonl", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := strings.Join(r.Columns(), "|"); got != "id|name" {
		t.Fatalf("columns = %q", got)
	}
	if got, err := r.CellValue(0, 1); err != nil || got != "alex" {
		t.Fatalf("CellValue = %q, %v", got, err)
	}
	_, next, err := r.CellChange(0, 1, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"id\":1,\"name\":\"alice\"}\n{\"id\":2,\"name\":\"bob\"}\n"; next != want {
		t.Fatalf("string edit New = %q, want %q", next, want)
	}
	// Typed valid JSON stays JSON: a number cell stays numeric.
	_, next, err = r.CellChange(1, 0, "42")
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"id\":1,\"name\":\"alex\"}\n{\"id\":42,\"name\":\"bob\"}\n"; next != want {
		t.Fatalf("number edit New = %q, want %q", next, want)
	}
	// Text that is not valid JSON becomes a JSON string.
	_, next, err = r.CellChange(1, 1, "true or false")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(next, `"name":"true or false"`) {
		t.Fatalf("free text must be a JSON string: %q", next)
	}
}

func TestCellChangeJSONLRefusesIrregularRow(t *testing.T) {
	lines := make([]string, 0, 54)
	for i := 0; i < 52; i++ {
		lines = append(lines, `{"id":1,"ok":true}`)
	}
	lines = append(lines, `{"id":52,"extra":1}`, `not json`)
	path := writeTable(t, "a.jsonl", strings.Join(lines, "\n"))
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, _, err := r.CellChange(52, 0, "x"); err == nil {
		t.Fatal("an irregular JSONL row must not be editable")
	}
	if _, err := r.CellValue(53, 0); err == nil {
		t.Fatal("a non-JSON row has no cell value")
	}
}

func TestCellValueIsNotClipped(t *testing.T) {
	long := strings.Repeat("x", maxCellRunes+50)
	content := "a,b\n" + long + ",2\n"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows, err := r.Page(0, 1)
	if err != nil || len(rows) != 1 || !strings.HasSuffix(rows[0].Cells[0], "…") {
		t.Fatalf("display cell should be clipped: %+v, %v", rows, err)
	}
	got, err := r.CellValue(0, 0)
	if err != nil || got != long {
		t.Fatalf("CellValue clipped or failed: len=%d err=%v", len([]rune(got)), err)
	}
}

func TestParquetIsNotEditable(t *testing.T) {
	if Editable(PARQUET) {
		t.Fatal("parquet must stay read-only")
	}
	r := &Reader{format: PARQUET, columns: []string{"ID"}}
	if _, _, err := r.CellChange(0, 0, "1"); err == nil {
		t.Fatal("a parquet change must be refused")
	}
	if _, err := r.CellValue(0, 0); err == nil {
		t.Fatal("a parquet cell value must be refused")
	}
	if _, _, err := r.InsertRowChange(); err == nil {
		t.Fatal("a parquet row insert must be refused")
	}
	if _, _, err := r.DeleteRowChange(0); err == nil {
		t.Fatal("a parquet row delete must be refused")
	}
}

func TestInsertRowChangeCSVKeepsEOLAndColumns(t *testing.T) {
	content := "name,age\r\nalex,30\r\n"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	orig, next, err := r.InsertRowChange()
	if err != nil {
		t.Fatal(err)
	}
	if orig != content {
		t.Fatalf("Orig = %q, want exact disk content", orig)
	}
	if want := "name,age\r\nalex,30\r\n,\r\n"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
	// A header without a trailing newline gets one before the new record.
	path2 := writeTable(t, "b.csv", "a,b,c")
	r2, err := Open(path2)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	_, next, err = r2.InsertRowChange()
	if err != nil {
		t.Fatal(err)
	}
	if want := "a,b,c\n,,\n"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
}

func TestInsertRowChangeJSONLUsesColumns(t *testing.T) {
	content := "{\"id\":1,\"name\":\"alex\"}\n"
	path := writeTable(t, "a.jsonl", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, next, err := r.InsertRowChange()
	if err != nil {
		t.Fatal(err)
	}
	if want := content + "{\"id\":\"\",\"name\":\"\"}\n"; next != want {
		t.Fatalf("New = %q, want %q", next, want)
	}
}

func TestDeleteRowChangeCSV(t *testing.T) {
	content := "a,b\n1,2\n3,4\n5,6\n"
	path := writeTable(t, "a.csv", content)
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, next, err := r.DeleteRowChange(1); err != nil || next != "a,b\n1,2\n5,6\n" {
		t.Fatalf("middle delete = %q, %v", next, err)
	}
	if _, next, err := r.DeleteRowChange(2); err != nil || next != "a,b\n1,2\n3,4\n" {
		t.Fatalf("last delete = %q, %v", next, err)
	}
	// The final record without a newline disappears whole.
	path2 := writeTable(t, "b.csv", "a,b\n1,2\n3,4")
	r2, err := Open(path2)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	if _, next, err := r2.DeleteRowChange(1); err != nil || next != "a,b\n1,2\n" {
		t.Fatalf("unterminated delete = %q, %v", next, err)
	}
	// A quoted record spanning a newline is removed as one record.
	path3 := writeTable(t, "c.csv", "a,b\n\"x\ny\",2\n3,4\n")
	r3, err := Open(path3)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Close()
	if _, next, err := r3.DeleteRowChange(0); err != nil || next != "a,b\n3,4\n" {
		t.Fatalf("multiline delete = %q, %v", next, err)
	}
	if _, _, err := r3.DeleteRowChange(9); err == nil {
		t.Fatal("deleting past the last row must fail")
	}
}

func TestDeleteRowChangeAllowsIrregularJSONL(t *testing.T) {
	lines := make([]string, 0, 54)
	for i := 0; i < 52; i++ {
		lines = append(lines, `{"id":1,"ok":true}`)
	}
	lines = append(lines, `{"id":52,"extra":1}`, `not json`)
	path := writeTable(t, "a.jsonl", strings.Join(lines, "\n")+"\n")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	_, next, err := r.DeleteRowChange(52)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(next, "extra") || !strings.Contains(next, "not json") {
		t.Fatalf("irregular row was not the one deleted: %q", next)
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	_, next, err = r.DeleteRowChange(52) // now the "not json" line
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(next, "not json") {
		t.Fatalf("raw line survived delete: %q", next)
	}
}
