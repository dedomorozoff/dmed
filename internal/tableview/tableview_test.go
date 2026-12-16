package tableview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func writeTable(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetect(t *testing.T) {
	for path, want := range map[string]Format{
		"dump.csv": CSV, "DUMP.CSV": CSV,
		"dump.tsv": TSV,
		"x.jsonl":  JSONL, "x.ndjson": JSONL,
		"x.parquet": PARQUET,
	} {
		got, ok := Detect(path)
		if !ok || got != want {
			t.Errorf("Detect(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
	for _, path := range []string{"a.txt", "a.db", "a", "a.csv.bak"} {
		if _, ok := Detect(path); ok {
			t.Errorf("Detect(%q) accepted a non-table path", path)
		}
	}
}

func TestCSVQuotingAndHeader(t *testing.T) {
	path := writeTable(t, "a.csv", "name,note\r\n\"a,b\",\"say \"\"hi\"\"\"\r\nplain,x\r\nodd\"quote,y\r\n")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Format() != CSV || r.Size() == 0 {
		t.Fatalf("format=%q size=%d", r.Format(), r.Size())
	}
	if got := strings.Join(r.Columns(), "|"); got != "name|note" {
		t.Fatalf("columns = %q", got)
	}
	rows, err := r.Page(0, 10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("page = %+v, %v", rows, err)
	}
	if rows[0].Cells[0] != "a,b" || rows[0].Cells[1] != `say "hi"` {
		t.Fatalf("quoted row = %+v", rows[0])
	}
	if rows[1].Cells[0] != "plain" || rows[1].Cells[1] != "x" {
		t.Fatalf("plain row = %+v", rows[1])
	}
	if rows[2].Cells[0] != `odd"quote` || rows[2].Cells[1] != "y" {
		t.Fatalf("a quote inside an unquoted field must not eat the record: %+v", rows[2])
	}
	if n, err := r.Count(); err != nil || n != 3 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestTSVPagingAndCheckpoints(t *testing.T) {
	var b strings.Builder
	b.WriteString("id\tvalue\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&b, "%d\tv%d\n", i, i)
	}
	path := writeTable(t, "a.tsv", b.String())
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	first, err := r.Page(0, 5)
	if err != nil || len(first) != 5 || first[0].Cells[1] != "v0" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	// A page far past the first checkpoint seeks to the nearest one and
	// scans forward; it must not read the file into memory.
	mid, err := r.Page(1500, 3)
	if err != nil || len(mid) != 3 || mid[0].Cells[0] != "1500" || mid[2].Cells[1] != "v1502" {
		t.Fatalf("mid page = %+v, %v", mid, err)
	}
	// Moving backwards re-seeks the sparse index.
	back, err := r.Page(10, 2)
	if err != nil || len(back) != 2 || back[0].Cells[0] != "10" {
		t.Fatalf("back page = %+v, %v", back, err)
	}
	if n, err := r.Count(); err != nil || n != 2000 {
		t.Fatalf("count = %d, %v", n, err)
	}
	if len(r.offsets) != 4 { // 2001 records -> checkpoints at 0, 512, 1024, 1536
		t.Fatalf("checkpoints = %d, want 4", len(r.offsets))
	}
}

func TestJSONLColumnsAndRawRows(t *testing.T) {
	lines := make([]string, 0, headerSample+4)
	for i := 0; i < headerSample+2; i++ {
		lines = append(lines, fmt.Sprintf(`{"b":%d,"a":"row%d"}`, i, i))
	}
	lines = append(lines, `{"a":"late","c":{"x":1}}`, `not json`)
	path := writeTable(t, "a.jsonl", strings.Join(lines, "\n"))
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := strings.Join(r.Columns(), "|"); got != "a|b" {
		t.Fatalf("columns = %q, want sorted union a|b", got)
	}
	rows, err := r.Page(0, len(lines))
	if err != nil || len(rows) != len(lines) {
		t.Fatalf("page = %d rows, err %v", len(rows), err)
	}
	if rows[0].Cells[0] != "row0" || rows[0].Cells[1] != "0" {
		t.Fatalf("first row = %+v", rows[0])
	}
	extra := rows[len(rows)-2]
	if !extra.Irregular || !strings.Contains(extra.Raw, `"c"`) {
		t.Fatalf("a later key must keep the raw object: %+v", extra)
	}
	bad := rows[len(rows)-1]
	if !bad.Irregular || bad.Raw != "not json" {
		t.Fatalf("a malformed line must keep the raw text: %+v", bad)
	}
	if n, err := r.Count(); err != nil || n != len(lines) {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestJSONLHeaderSampleIsBounded(t *testing.T) {
	var b strings.Builder
	for i := 0; i < headerSample; i++ {
		b.WriteString(`{"k0":0,"k1":1,"k2":2,"k3":3,"k4":4,"k5":5,"k6":6,"k7":7,`)
		b.WriteString(`"k8":8,"k9":9,"k10":10,"k11":11,"k12":12,"k13":13,"k14":14,"k15":15,`)
		b.WriteString(`"k16":16,"k17":17,"k18":18,"k19":19,"k20":20,"k21":21,"k22":22,"k23":23,`)
		b.WriteString(`"k24":24,"k25":25,"k26":26,"k27":27,"k28":28,"k29":29,"k30":30,"k31":31,`)
		b.WriteString(`"k32":32,"k33":33,"k34":34,"k35":35,"k36":36,"k37":37,"k38":38,"k39":39,`)
		b.WriteString(`"k40":40,"k41":41,"k42":42,"k43":43,"k44":44,"k45":45,"k46":46,"k47":47,`)
		b.WriteString(`"k48":48,"k49":49,"k50":50,"k51":51,"k52":52,"k53":53,"k54":54,"k55":55,`)
		b.WriteString(`"k56":56,"k57":57,"k58":58,"k59":59,"k60":60,"k61":61,"k62":62,"k63":63}` + "\n")
	}
	path := writeTable(t, "wide.jsonl", b.String())
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.Columns()) != maxColumns {
		t.Fatalf("columns = %d, capped at %d", len(r.Columns()), maxColumns)
	}
	if r.scanned != headerSample {
		t.Fatalf("open scanned %d records, want the bounded sample %d", r.scanned, headerSample)
	}
}

func TestEmptyTable(t *testing.T) {
	path := writeTable(t, "empty.csv", "")
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows, err := r.Page(0, 10)
	if err != nil || len(rows) != 0 {
		t.Fatalf("page = %+v, %v", rows, err)
	}
	if n, err := r.Count(); err != nil || n != 0 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

// Parquet goes through the same table shape: columns, cells and a page. The
// editor's grid does not need a second viewer for a second binary format.
func TestParquetUsesTheTableShape(t *testing.T) {
	type record struct {
		ID   int64
		Name string
	}
	path := filepath.Join(t.TempDir(), "data.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]record, 80)
	for i := range rows {
		rows[i] = record{ID: int64(i), Name: fmt.Sprintf("n%d", i)}
	}
	if err := parquet.Write(f, rows); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Format() != PARQUET || r.Size() == 0 {
		t.Fatalf("format=%q size=%d", r.Format(), r.Size())
	}
	if got := strings.Join(r.Columns(), "|"); got != "ID|Name" {
		t.Fatalf("columns = %q", got)
	}
	page, err := r.Page(70, 20)
	if err != nil || len(page) != 10 || page[0].Cells[1] != "n70" || page[9].Cells[0] != "79" {
		t.Fatalf("parquet page = %+v, err %v", page, err)
	}
	if n, err := r.Count(); err != nil || n != 80 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestOpenRefusesUnknownAndMissing(t *testing.T) {
	if _, err := Open("a.txt"); err == nil {
		t.Fatal("a non-table extension must be refused")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "gone.csv")); err == nil {
		t.Fatal("a missing table must be refused")
	}
}
