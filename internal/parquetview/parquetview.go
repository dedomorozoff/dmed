// Package parquetview is the TUI-free page reader for Parquet files. It is
// used by internal/tableview so the editor's table grid has one shape for
// CSV/TSV/JSONL and Parquet: columns, a page of cells, and a row count.
//
// Parquet-go is pure Go (no CGO), so the editor's eight-platform cross build
// stays green. Opening reads the footer metadata and seeking to a page reads
// only that page; the file is never materialized as a slice of rows.
package parquetview

import (
	"fmt"
	"io"
	"os"

	"github.com/parquet-go/parquet-go"
)

// Row is one decoded record. Cells are aligned with Columns at open time.
type Row struct {
	Cells []string
}

// Reader is one open Parquet file. The editor's UI thread owns it; Close
// releases the handle. Safe to call twice.
type Reader struct {
	f       *os.File
	pf      *parquet.File
	r       *parquet.Reader
	path    string
	columns []string
	rows    int
}

// Open opens an existing Parquet file. It never creates one.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	st, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		return nil, statErr
	}
	pf, err := parquet.OpenFile(f, st.Size())
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("read parquet footer: %w", err)
	}
	fields := pf.Schema().Fields()
	columns := make([]string, 0, len(fields))
	for _, field := range fields {
		columns = append(columns, field.Name())
	}
	return &Reader{
		f: f, pf: pf, r: parquet.NewReader(f), path: path,
		columns: columns, rows: int(pf.NumRows()),
	}, nil
}

// Close releases the file and the decoder.
func (r *Reader) Close() error {
	if r == nil || r.f == nil {
		return nil
	}
	if r.r != nil {
		_ = r.r.Close()
		r.r = nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Path, Columns and NumRows describe the file without reading its rows.
func (r *Reader) Path() string { return r.path }
func (r *Reader) Columns() []string {
	out := make([]string, len(r.columns))
	copy(out, r.columns)
	return out
}
func (r *Reader) NumRows() int { return r.rows }

// Page seeks to start and decodes up to limit records. Each record is decoded
// into a map so a file whose schema the editor has never seen still shows
// every top-level column.
func (r *Reader) Page(start, limit int) ([]Row, error) {
	if r == nil || r.f == nil {
		return nil, os.ErrClosed
	}
	if start < 0 {
		start = 0
	}
	if limit <= 0 || start >= r.rows {
		return nil, nil
	}
	if err := r.r.SeekToRow(int64(start)); err != nil {
		return nil, fmt.Errorf("seek to parquet row %d: %w", start, err)
	}
	out := make([]Row, 0, min(limit, r.rows-start))
	for i := 0; i < limit && start+i < r.rows; i++ {
		var record map[string]any
		if err := r.r.Read(&record); err != nil {
			if err == io.EOF {
				break
			}
			return out, fmt.Errorf("decode parquet row %d: %w", start+i, err)
		}
		cells := make([]string, len(r.columns))
		for c, name := range r.columns {
			cells[c] = cellText(record[name])
		}
		out = append(out, Row{Cells: cells})
	}
	return out, nil
}

func cellText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return truncate(x)
	case []byte:
		return truncate(string(x))
	case fmt.Stringer:
		return truncate(x.String())
	default:
		return truncate(fmt.Sprint(x))
	}
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) > 512 {
		return string(r[:512]) + "…"
	}
	return s
}
