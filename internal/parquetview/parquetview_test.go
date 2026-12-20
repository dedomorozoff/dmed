package parquetview

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func writeParquet(t *testing.T, n int) string {
	t.Helper()
	type record struct {
		ID   int64
		Name string
	}
	rows := make([]record, n)
	for i := range rows {
		rows[i] = record{ID: int64(i), Name: fmt.Sprintf("name-%02d", i)}
	}
	path := filepath.Join(t.TempDir(), "data.parquet")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := parquet.Write(f, rows); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenColumnsAndPage(t *testing.T) {
	r, err := Open(writeParquet(t, 120))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := strings.Join(r.Columns(), "|"); got != "ID|Name" {
		t.Fatalf("columns = %q, want ID|Name", got)
	}
	if r.NumRows() != 120 {
		t.Fatalf("rows = %d", r.NumRows())
	}
	rows, err := r.Page(0, 5)
	if err != nil || len(rows) != 5 || rows[0].Cells[0] != "0" || rows[4].Cells[1] != "name-04" {
		t.Fatalf("first page = %+v, err %v", rows, err)
	}
	rows, err = r.Page(100, 50)
	if err != nil || len(rows) != 20 || rows[0].Cells[0] != "100" || rows[19].Cells[1] != "name-119" {
		t.Fatalf("tail page = %d rows, err %v: %+v", len(rows), err, rows)
	}
	rows, err = r.Page(120, 5)
	if err != nil || len(rows) != 0 {
		t.Fatalf("page past end = %+v, err %v", rows, err)
	}
}

func TestMissingAndClosed(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "gone.parquet")); err == nil {
		t.Fatal("a missing file must be refused")
	}
	r, err := Open(writeParquet(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if _, err := r.Page(0, 1); err == nil {
		t.Fatal("a closed reader must refuse to read")
	}
}
