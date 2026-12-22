// Package tableview is the TUI-free, paged reader behind the editor's CSV,
// TSV and JSONL viewer. It opens a file without reading it: the header (or,
// for JSONL, the first records that define the columns) is all it looks at,
// and a page is read by seeking to a checkpoint and scanning forward.
//
// A table dump is a stream, not a slice. A two-gigabyte CSV has to open as
// fast as a two-kilobyte one, so the reader keeps a sparse index of byte
// offsets (one per checkpointEvery records) instead of materializing rows.
// Nothing here writes to the file: edit.go only proposes the file before and
// after a cell change, for the editor's reviewed Change path to apply.
package tableview

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"dmed/internal/parquetview"
)

// Format is one of the data shapes this reader understands.
type Format string

const (
	CSV     Format = "csv"
	TSV     Format = "tsv"
	JSONL   Format = "jsonl"
	PARQUET Format = "parquet"
)

const (
	// checkpointEvery bounds the sparse index: one int64 per that many
	// records, independent of the file's size.
	checkpointEvery = 512
	// headerSample is how many JSONL records are read at open to find the
	// columns. It is a bounded peek, not a scan of the file.
	headerSample = 50
	// maxColumns and maxCellRunes keep a pathological row from defining a
	// thousand columns or holding a megabyte in one cell.
	maxColumns   = 64
	maxCellRunes = 512
)

// Detect answers the cheap question from the path alone. The extension only
// earns a peek at the data: a file that cannot be parsed falls back to the
// plain text editor view.
func Detect(path string) (Format, bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".csv":
		return CSV, true
	case ".tsv":
		return TSV, true
	case ".jsonl", ".ndjson":
		return JSONL, true
	case ".parquet":
		return PARQUET, true
	}
	return "", false
}

// Row is one data record. Cells are aligned with Columns at the time of the
// read. An irregular JSONL record (keys outside the discovered shape) keeps
// its raw line instead of pretending to fit: the viewer shows it as such.
type Row struct {
	Cells     []string
	Raw       string
	Irregular bool
}

// Reader is one open table file. It is touched from the editor's UI thread;
// the file handle is released by Close.
type Reader struct {
	f      *os.File
	pq     *parquetview.Reader
	br     *bufio.Reader
	path   string
	format Format
	size   int64
	sep    byte

	columns   []string
	dataStart int // CSV/TSV spend their first record on the header; JSONL does not

	offsets []int64 // offsets[i] is the byte offset of record i*checkpointEvery
	scanned int     // records read so far
	scanOff int64   // byte offset of the next record
	count   int
	counted bool
}

// Open opens a table file, reads just enough to name the columns and returns.
func Open(path string) (*Reader, error) {
	format, ok := Detect(path)
	if !ok {
		return nil, fmt.Errorf("not a table file: %s", path)
	}
	var size int64
	if st, stErr := os.Stat(path); stErr == nil {
		size = st.Size()
	}
	if format == PARQUET {
		pq, err := parquetview.Open(path)
		if err != nil {
			return nil, err
		}
		return &Reader{
			pq: pq, path: path, format: format, size: size,
			columns: pq.Columns(), count: pq.NumRows(), counted: true,
		}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &Reader{
		f: f, br: bufio.NewReader(f), path: path,
		format: format, size: size,
		sep: ',', dataStart: 1,
	}
	if format == TSV {
		r.sep = '\t'
	}
	if format == JSONL {
		r.dataStart = 0
	}
	sample, err := r.scanRecords(0, headerSample)
	if err != nil && !errors.Is(err, io.EOF) {
		r.Close()
		return nil, err
	}
	if len(sample) == 0 {
		r.columns = []string{}
	} else if format == JSONL {
		r.columns = keysOf(sample)
	} else {
		r.columns = splitFields(stripBOM(sample[0]), r.sep)
	}
	return r, nil
}

// Close releases the file. Safe to call twice.
func (r *Reader) Close() error {
	if r == nil {
		return nil
	}
	if r.pq != nil {
		err := r.pq.Close()
		r.pq = nil
		return err
	}
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Format and Path name the file and the shape it was opened as.
func (r *Reader) Format() Format { return r.format }
func (r *Reader) Path() string   { return r.path }
func (r *Reader) Size() int64    { return r.size }

// Columns are the columns the viewer shows. JSONL discovers them from the
// first records; a later object with other keys is kept as a raw row.
func (r *Reader) Columns() []string {
	out := make([]string, len(r.columns))
	copy(out, r.columns)
	return out
}

// Page reads up to limit records starting at data row start (zero based).
// Reaching the end answers with the rows that fit and no error.
func (r *Reader) Page(start, limit int) ([]Row, error) {
	if start < 0 {
		start = 0
	}
	if limit <= 0 {
		return nil, nil
	}
	if r.pq != nil {
		rows, err := r.pq.Page(start, limit)
		out := make([]Row, len(rows))
		for i, row := range rows {
			out[i] = Row{Cells: row.Cells}
			if len(row.Cells) > 0 {
				out[i].Raw = row.Cells[0]
			}
		}
		return out, err
	}
	raw, err := r.scanRecords(start+r.dataStart, limit)
	out := make([]Row, 0, len(raw))
	for i, line := range raw {
		out = append(out, r.parse(start+r.dataStart+i, line))
	}
	return out, err
}

// Count scans the rest of the file once and caches the number of data rows.
// A viewer that only pages forward never pays for it; End asks for it.
func (r *Reader) Count() (int, error) {
	if r.counted {
		return max(0, r.count-r.dataStart), nil
	}
	if err := r.scanToEnd(); err != nil {
		return 0, err
	}
	return max(0, r.count-r.dataStart), nil
}

// scanRecords returns the records [start, start+want), seeking to the nearest
// checkpoint when the caller moves backwards. want <= 0 means "to EOF", used
// by Count.
func (r *Reader) scanRecords(start, want int) ([]string, error) {
	if r.f == nil {
		return nil, os.ErrClosed
	}
	if start < 0 {
		start = 0
	}
	if start < r.scanned {
		idx := start / checkpointEvery
		if idx < len(r.offsets) {
			r.seek(r.offsets[idx])
			r.scanned = idx * checkpointEvery
		} else {
			r.seek(0)
			r.scanned = 0
		}
	}
	stop := start + want
	if want <= 0 {
		stop = int(^uint(0) >> 1)
	}
	out := []string{}
	for r.scanned < stop {
		off := r.scanOff
		rec, err := r.nextRecord()
		if r.scanned%checkpointEvery == 0 {
			idx := r.scanned / checkpointEvery
			for len(r.offsets) <= idx {
				r.offsets = append(r.offsets, off)
			}
		}
		if rec != "" || err == nil {
			if r.scanned >= start {
				out = append(out, rec)
			}
			r.scanned++
		}
		if err != nil {
			r.count = r.scanned
			r.counted = true
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
	}
	return out, nil
}

func (r *Reader) scanToEnd() error {
	_, err := r.scanRecords(r.scanned, 0)
	return err
}

func (r *Reader) seek(off int64) {
	_, _ = r.f.Seek(off, io.SeekStart)
	r.br.Reset(r.f)
	r.scanOff = off
}

// nextRecord reads one record: a physical line for JSONL, or one possibly
// quoted field series for CSV/TSV. A trailing record without a newline still
// counts.
func (r *Reader) nextRecord() (string, error) {
	if r.format == JSONL {
		line, err := r.br.ReadString('\n')
		r.scanOff += int64(len(line))
		return strings.TrimRight(line, "\r\n"), err
	}
	var b []byte
	quoted, fieldStart := false, true
	for {
		c, err := r.br.ReadByte()
		if err != nil {
			if len(b) == 0 {
				return "", err
			}
			r.scanOff += int64(len(b))
			return strings.TrimSuffix(string(b), "\r"), nil
		}
		b = append(b, c)
		if c == '"' {
			if quoted {
				// A doubled quote is data inside a quoted field, not the end
				// of the record. Keep both bytes for splitFields to unescape.
				if next, pErr := r.br.Peek(1); pErr == nil && next[0] == '"' {
					_, _ = r.br.ReadByte()
					b = append(b, '"')
					continue
				}
				quoted = false
			} else if fieldStart {
				quoted = true
			}
			fieldStart = false
			continue
		}
		if c == r.sep && !quoted {
			fieldStart = true
			continue
		}
		if c == '\n' && !quoted {
			r.scanOff += int64(len(b))
			return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), nil
		}
		fieldStart = false
	}
}

func stripBOM(s string) string { return strings.TrimPrefix(s, "\ufeff") }

// splitFields reads one CSV/TSV record. Doubled quotes inside a quoted field
// are one literal quote; separators inside quotes stay in the field.
func splitFields(s string, sep byte) []string {
	var out []string
	var b strings.Builder
	quoted, fieldStart := false, true
	flush := func() {
		out = append(out, b.String())
		b.Reset()
		fieldStart = true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			if quoted && i+1 < len(s) && s[i+1] == '"' {
				b.WriteByte('"')
				i++
				continue
			}
			if !quoted && fieldStart {
				quoted = true
				fieldStart = false
				continue
			}
			if quoted {
				quoted = false
				fieldStart = false
				continue
			}
			// A quote in the middle of an unquoted field is data, not a
			// delimiter; dropping it would change the cell the viewer shows.
			b.WriteByte(c)
			fieldStart = false
			continue
		}
		if c == sep && !quoted {
			flush()
			continue
		}
		b.WriteByte(c)
		fieldStart = false
	}
	flush()
	return out
}

func keysOf(records []string) []string {
	seen := map[string]bool{}
	var keys []string
	for _, rec := range records {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(rec), &obj); err != nil {
			continue
		}
		for k := range obj {
			if seen[k] || len(keys) >= maxColumns {
				continue
			}
			seen[k] = true
			keys = append(keys, k)
		}
	}
	// Map iteration order is random; a stable order makes the header and the
	// tests agree about what the first column is.
	sortStrings(keys)
	return keys
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// parse turns one raw record into cells aligned with the reader's columns.
func (r *Reader) parse(index int, raw string) Row {
	if r.format == JSONL {
		return r.parseJSON(raw)
	}
	fields := splitFields(stripBOM(raw), r.sep)
	cells := make([]string, len(r.columns))
	for i := range cells {
		if i < len(fields) {
			cells[i] = clip(fields[i])
		}
	}
	return Row{Cells: cells, Raw: raw}
}

func (r *Reader) parseJSON(raw string) Row {
	cells := make([]string, len(r.columns))
	obj, ok := DecodeJSONObject(raw)
	if !ok {
		return Row{Cells: cells, Raw: raw, Irregular: true}
	}
	known := make(map[string]bool, len(r.columns))
	for _, k := range r.columns {
		known[k] = true
	}
	for k := range obj {
		if !known[k] {
			return Row{Cells: cells, Raw: raw, Irregular: true}
		}
	}
	for i, k := range r.columns {
		if v, ok := obj[k]; ok {
			cells[i] = clip(v)
		}
	}
	return Row{Cells: cells, Raw: raw}
}

// DecodeJSONObject is the one JSONL record decoder shared with the log
// viewer. A table reads the same fields as columns; a log keeps them as a map
// so a filter matches a value rather than a painted line. Values are raw text
// (strings unquoted), not clipped — clipping is the table's display choice.
func DecodeJSONObject(raw string) (map[string]string, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
		return nil, false
	}
	out := make(map[string]string, len(obj))
	for k, v := range obj {
		out[k] = jsonCell(v)
	}
	return out, true
}

func jsonCell(v json.RawMessage) string {
	if len(v) == 0 {
		return ""
	}
	if v[0] == '"' {
		var s string
		if err := json.Unmarshal(v, &s); err == nil {
			return s
		}
	}
	return string(v)
}

func clip(s string) string {
	r := []rune(s)
	if len(r) > maxCellRunes {
		return string(r[:maxCellRunes]) + "…"
	}
	return s
}
