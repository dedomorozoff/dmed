package tableview

// Cell edits: the grid is still a viewer, but it can propose a replacement
// for one cell. The replacement is returned as the whole file before and
// after, because that is what the editor's reviewed Change carries: the
// Applier validates Orig against the bytes on disk and writes New atomically.
// Nothing in this package writes to the file.
//
// Editing reads the whole file (up to EditCap) — a page-at-a-time reader is
// what keeps viewing cheap, while a reviewed rewrite has to name every byte it
// replaces. Past the cap the grid stays a viewer rather than turning one
// keystroke into a multi-gigabyte load.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// EditCap bounds a reviewed table edit: a Change carries the whole file as
// Orig and New. The editor uses the same number to refuse the edit before
// building the Change.
const EditCap = 64 << 20

// Editable reports whether a format has a cell-edit path. Parquet is a
// columnar binary shape with no writer here; it stays read-only.
func Editable(format Format) bool {
	return format == CSV || format == TSV || format == JSONL
}

// recordSpan is one physical record in the file: start is its first byte,
// end the byte just past its terminator (or the end of the file).
type recordSpan struct{ start, end int }

// recordSpans splits the raw file the same way nextRecord reads it: a quoted
// CSV/TSV field may hold separators and newlines, a JSONL record is one line,
// and a final record without a newline still counts.
func recordSpans(data []byte, format Format, sep byte) []recordSpan {
	var spans []recordSpan
	if len(data) == 0 {
		return spans
	}
	if format == JSONL {
		start := 0
		for i, c := range data {
			if c == '\n' {
				spans = append(spans, recordSpan{start, i + 1})
				start = i + 1
			}
		}
		if start < len(data) {
			spans = append(spans, recordSpan{start, len(data)})
		}
		return spans
	}
	start := 0
	quoted, fieldStart := false, true
	for i := 0; i < len(data); i++ {
		c := data[i]
		if c == '"' {
			if quoted {
				if i+1 < len(data) && data[i+1] == '"' {
					i++
					continue
				}
				quoted = false
			} else if fieldStart {
				quoted = true
			}
			fieldStart = false
			continue
		}
		if c == sep && !quoted {
			fieldStart = true
			continue
		}
		if c == '\n' && !quoted {
			spans = append(spans, recordSpan{start, i + 1})
			start = i + 1
			fieldStart = true
			continue
		}
		fieldStart = false
	}
	if start < len(data) {
		spans = append(spans, recordSpan{start, len(data)})
	}
	return spans
}

// splitRecordTerm separates a raw record from its terminator the way
// nextRecord strips it, so the terminator (LF, CRLF, or none at EOF) survives
// an edit unchanged.
func splitRecordTerm(raw []byte, format Format) (content, term []byte) {
	if format == JSONL {
		end := len(raw)
		for end > 0 && (raw[end-1] == '\n' || raw[end-1] == '\r') {
			end--
		}
		return raw[:end], raw[end:]
	}
	if bytes.HasSuffix(raw, []byte("\r\n")) {
		return raw[:len(raw)-2], raw[len(raw)-2:]
	}
	if bytes.HasSuffix(raw, []byte("\n")) {
		return raw[:len(raw)-1], raw[len(raw)-1:]
	}
	if bytes.HasSuffix(raw, []byte("\r")) {
		return raw[:len(raw)-1], raw[len(raw)-1:]
	}
	return raw, nil
}

// recordAt returns the parsed cells of one raw record, unclipped. It mirrors
// parse for records that are actually editable (irregular JSONL rows are
// rejected before this point).
func (r *Reader) recordFields(raw string) []string {
	if r.format == JSONL {
		return nil
	}
	return splitFields(stripBOM(raw), r.sep)
}

// CellValue returns the full, unclipped text of one data cell, read from the
// file through the same sparse scan as Page. The grid displays cells clipped
// at maxCellRunes; editing must start from the real value or one keystroke
// would truncate it.
func (r *Reader) CellValue(row, col int) (string, error) {
	if r.format == PARQUET {
		return "", fmt.Errorf("parquet is read-only")
	}
	if row < 0 || col < 0 || col >= len(r.columns) {
		return "", fmt.Errorf("cell %d,%d out of range", row, col)
	}
	raw, err := r.scanRecords(row+r.dataStart, 1)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 {
		return "", fmt.Errorf("row %d out of range", row)
	}
	if r.format == JSONL {
		obj, ok := DecodeJSONObject(raw[0])
		if !ok {
			return "", fmt.Errorf("row %d is not a JSON object", row+1)
		}
		return obj[r.columns[col]], nil
	}
	fields := r.recordFields(raw[0])
	if col >= len(fields) {
		return "", nil
	}
	return fields[col], nil
}

// readForEdit reads the whole file for a reviewed rewrite, enforcing the
// EditCap every change pays for.
func (r *Reader) readForEdit() ([]byte, error) {
	info, err := os.Stat(r.path)
	if err != nil {
		return nil, err
	}
	if info.Size() > EditCap {
		return nil, fmt.Errorf("file is %d bytes (cap %d)", info.Size(), EditCap)
	}
	return os.ReadFile(r.path)
}

// fileEOL names the line ending the file already uses, so an appended row
// does not mix CRLF and LF in the same table.
func fileEOL(data []byte) string {
	if i := bytes.IndexByte(data, '\n'); i > 0 && data[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// encodeJSONObject writes one compact JSON object with HTML escaping off, the
// one wire shape CellChange and InsertRowChange share.
func encodeJSONObject(obj map[string]json.RawMessage) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// CellChange returns the whole file before and after replacing one cell of a
// data row. CSV/TSV re-encode only the edited record (quoting as needed,
// terminator preserved); JSONL rewrites the object as compact JSON with the
// edited key replaced. The header and every other record stay byte-identical.
func (r *Reader) CellChange(row, col int, value string) (orig, next string, err error) {
	if !Editable(r.format) {
		return "", "", fmt.Errorf("%s is read-only", r.format)
	}
	if row < 0 || col < 0 || col >= len(r.columns) {
		return "", "", fmt.Errorf("cell %d,%d out of range", row, col)
	}
	data, err := r.readForEdit()
	if err != nil {
		return "", "", err
	}
	orig = string(data)
	spans := recordSpans(data, r.format, r.sep)
	idx := row + r.dataStart
	if idx < 0 || idx >= len(spans) {
		return "", "", fmt.Errorf("row %d out of range", row)
	}
	sp := spans[idx]
	content, term := splitRecordTerm(data[sp.start:sp.end], r.format)
	raw := string(content)
	var newContent string
	if r.format == JSONL {
		var obj map[string]json.RawMessage
		if uErr := json.Unmarshal([]byte(raw), &obj); uErr != nil || obj == nil {
			return "", "", fmt.Errorf("row %d is not a JSON object", row+1)
		}
		known := make(map[string]bool, len(r.columns))
		for _, k := range r.columns {
			known[k] = true
		}
		for k := range obj {
			if !known[k] {
				return "", "", fmt.Errorf("row %d does not match the columns", row+1)
			}
		}
		obj[r.columns[col]] = jsonValueForEdit(value)
		newContent, err = encodeJSONObject(obj)
		if err != nil {
			return "", "", err
		}
	} else {
		fields := splitFields(raw, r.sep)
		for len(fields) <= col {
			fields = append(fields, "")
		}
		fields[col] = value
		newContent = encodeFields(fields, r.sep)
	}
	var out bytes.Buffer
	out.Grow(len(data) - len(content) + len(newContent))
	out.Write(data[:sp.start])
	out.WriteString(newContent)
	out.Write(term)
	out.Write(data[sp.end:])
	return orig, out.String(), nil
}

// InsertRowChange returns the whole file before and after appending an empty
// data row: one all-empty record for CSV/TSV, an object with every discovered
// column as an empty string for JSONL. The file's line-ending style is kept,
// and a missing final newline is added before the new record.
func (r *Reader) InsertRowChange() (orig, next string, err error) {
	if !Editable(r.format) {
		return "", "", fmt.Errorf("%s is read-only", r.format)
	}
	if len(r.columns) == 0 {
		return "", "", fmt.Errorf("table has no columns")
	}
	data, err := r.readForEdit()
	if err != nil {
		return "", "", err
	}
	orig = string(data)
	var newContent string
	if r.format == JSONL {
		obj := make(map[string]json.RawMessage, len(r.columns))
		for _, k := range r.columns {
			obj[k] = json.RawMessage(`""`)
		}
		newContent, err = encodeJSONObject(obj)
		if err != nil {
			return "", "", err
		}
	} else {
		newContent = encodeFields(make([]string, len(r.columns)), r.sep)
	}
	eol := fileEOL(data)
	var out bytes.Buffer
	out.Grow(len(data) + len(newContent) + 2*len(eol))
	out.Write(data)
	if len(data) > 0 && data[len(data)-1] != '\n' {
		out.WriteString(eol)
	}
	out.WriteString(newContent)
	out.WriteString(eol)
	return orig, out.String(), nil
}

// DeleteRowChange returns the whole file before and after removing one data
// row. The record's bytes, terminator included, disappear; every other byte
// stays where it was. An irregular JSONL row can be deleted too — removing a
// line never needs to parse it.
func (r *Reader) DeleteRowChange(row int) (orig, next string, err error) {
	if !Editable(r.format) {
		return "", "", fmt.Errorf("%s is read-only", r.format)
	}
	if row < 0 {
		return "", "", fmt.Errorf("row %d out of range", row)
	}
	data, err := r.readForEdit()
	if err != nil {
		return "", "", err
	}
	orig = string(data)
	spans := recordSpans(data, r.format, r.sep)
	idx := row + r.dataStart
	if idx < 0 || idx >= len(spans) {
		return "", "", fmt.Errorf("row %d out of range", row)
	}
	sp := spans[idx]
	var out bytes.Buffer
	out.Grow(len(data) - (sp.end - sp.start))
	out.Write(data[:sp.start])
	out.Write(data[sp.end:])
	return orig, out.String(), nil
}

// encodeFields serializes CSV/TSV fields, quoting a field that would
// otherwise be split or misread (separator, quote, CR, LF).
func encodeFields(fields []string, sep byte) string {
	var b strings.Builder
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(sep)
		}
		if strings.ContainsAny(f, "\""+string(sep)+"\r\n") {
			b.WriteByte('"')
			b.WriteString(strings.ReplaceAll(f, `"`, `""`))
			b.WriteByte('"')
		} else {
			b.WriteString(f)
		}
	}
	return b.String()
}

// jsonValueForEdit turns typed text into a JSON value: an object, array or
// scalar the human typed as valid JSON stays that JSON; anything else becomes
// a JSON string. That keeps `{"age": 30}` numeric when 30 is edited to 31,
// while editing a name still stores a string.
func jsonValueForEdit(s string) json.RawMessage {
	trimmed := strings.TrimSpace(s)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		var buf bytes.Buffer
		if json.Compact(&buf, []byte(trimmed)) == nil {
			return json.RawMessage(buf.Bytes())
		}
	}
	b, err := json.Marshal(s)
	if err != nil {
		// A string always marshals; keep the fallback honest anyway.
		return json.RawMessage(`""`)
	}
	return json.RawMessage(b)
}
