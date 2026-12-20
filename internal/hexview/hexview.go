// Package hexview is the TUI-free reader behind the editor's hexadecimal
// viewer. It reads a file with ReadAt, one screenful at a time, so a blob is
// never loaded whole: opening a multi-gigabyte image costs one stat and one
// page read. There is no write path here — the first half of the feature is
// read-only, and a byte edit will still have to pass through diff review.
package hexview

import (
	"fmt"
	"io"
	"os"
)

// Reader is one open file. The editor's UI thread owns it; Close releases the
// handle. Safe to Close twice.
type Reader struct {
	f    *os.File
	path string
	size int64
}

// Open opens an existing file for reading. It never creates one.
func Open(path string) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	var size int64
	if st, stErr := f.Stat(); stErr == nil {
		size = st.Size()
	}
	return &Reader{f: f, path: path, size: size}, nil
}

// Close releases the file.
func (r *Reader) Close() error {
	if r == nil || r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Path and Size name the file and its length in bytes.
func (r *Reader) Path() string { return r.path }
func (r *Reader) Size() int64  { return r.size }

// Page reads up to rows*perRow bytes starting at off. The last row may be
// short at end of file; a short read there is not an error. off is expected to
// be a multiple of perRow (the editor keeps its page aligned), but ReadAt does
// not care, so a caller may start anywhere.
func (r *Reader) Page(off int64, perRow, rows int) ([][]byte, error) {
	if r == nil || r.f == nil {
		return nil, os.ErrClosed
	}
	if perRow <= 0 || rows <= 0 {
		return nil, nil
	}
	if off < 0 {
		off = 0
	}
	want := int64(perRow) * int64(rows)
	if off >= r.size {
		return nil, nil
	}
	if remaining := r.size - off; remaining < want {
		want = remaining
	}
	buf := make([]byte, want)
	n, err := r.f.ReadAt(buf, off)
	out := make([][]byte, 0, (n+perRow-1)/perRow)
	for start := 0; start < n; start += perRow {
		end := min(start+perRow, n)
		out = append(out, buf[start:end])
	}
	if err != nil && err != io.EOF {
		return out, err
	}
	return out, nil
}
