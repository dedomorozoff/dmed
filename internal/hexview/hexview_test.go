package hexview

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func writeBlob(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blob.bin")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPageReadsAlignedRows(t *testing.T) {
	data := make([]byte, 300)
	for i := range data {
		data[i] = byte(i)
	}
	r, err := Open(writeBlob(t, data))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Size() != 300 {
		t.Fatalf("size = %d", r.Size())
	}
	rows, err := r.Page(0, 16, 4)
	if err != nil || len(rows) != 4 || len(rows[0]) != 16 || rows[1][0] != 16 {
		t.Fatalf("page = %d rows, err %v", len(rows), err)
	}
	rows, err = r.Page(288, 16, 4)
	if err != nil || len(rows) != 1 || !bytes.Equal(rows[0], data[288:300]) {
		t.Fatalf("tail page = %+v, err %v", rows, err)
	}
	rows, err = r.Page(300, 16, 4)
	if err != nil || len(rows) != 0 {
		t.Fatalf("page past end = %+v, err %v", rows, err)
	}
}

func TestEmptyAndMissing(t *testing.T) {
	r, err := Open(writeBlob(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows, err := r.Page(0, 16, 4)
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty page = %+v, err %v", rows, err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "gone.bin")); err == nil {
		t.Fatal("a missing file must be refused")
	}
}

func TestCloseTwice(t *testing.T) {
	r, err := Open(writeBlob(t, []byte("x")))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if _, err := r.Page(0, 16, 1); err == nil {
		t.Fatal("a closed reader must refuse to read")
	}
}
