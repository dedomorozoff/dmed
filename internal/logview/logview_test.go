package logview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseSharedJSONAndShortFallback(t *testing.T) {
	raw := `{"PRIORITY":"3","MESSAGE":"disk full","SYSLOG_IDENTIFIER":"kernel","_PID":"42","__REALTIME_TIMESTAMP":"1766150000000000"}`
	r := Parse(raw)
	if !r.json {
		t.Fatal("a JSON object must be parsed by the shared decoder")
	}
	if r.Level != LevelError || r.Message != "disk full" || r.Source != "kernel" {
		t.Fatalf("json record = %+v", r)
	}
	if r.Fields["_PID"] != "42" || r.Fields["__REALTIME_TIMESTAMP"] != "1766150000000000" {
		t.Fatalf("json fields = %v", r.Fields)
	}

	short := Parse("Dec 19 12:34:56 host sshd[123]: error: bad key")
	if short.json || short.Level != LevelError {
		t.Fatalf("short record = %+v", short)
	}
	if short.Source != "sshd" || short.Fields["_PID"] != "123" || short.Message != "error: bad key" {
		t.Fatalf("short fields = %v", short.Fields)
	}

	plain := Parse("not a journal line")
	if plain.json || plain.Message != "not a journal line" || plain.Level != LevelAny {
		t.Fatalf("plain fallback = %+v", plain)
	}
}

func TestFilterMatchesValuesNotPaint(t *testing.T) {
	rows := []Record{
		Parse(`{"PRIORITY":"3","MESSAGE":"disk full","UNIT":"storage","_COMM":"kernel"}`),
		Parse(`{"PRIORITY":"6","MESSAGE":"storage ready","UNIT":"api","_COMM":"api"}`),
		Parse("Dec 19 12:00:00 host sshd[7]: warning: storage slow"),
	}
	f := Filter{Level: LevelError, Fields: "UNIT=storage", Query: ""}
	c := f.compile()
	if !c.match(rows[0]) {
		t.Fatal("the error row with UNIT=storage must pass")
	}
	if c.match(rows[1]) {
		t.Fatal("an info row must not pass an error-level filter")
	}
	if c.match(rows[2]) {
		t.Fatal("a row without the UNIT field must not pass a field filter")
	}

	f = Filter{Level: LevelAny, Fields: "", Query: "StoRage"}
	c = f.compile()
	if !c.match(rows[0]) || !c.match(rows[1]) || !c.match(rows[2]) {
		t.Fatal("a substring query must search every field and the raw text")
	}
}

func TestRingBoundsAndFilteredSnapshot(t *testing.T) {
	s := StartReader("test", strings.NewReader(strings.Repeat("line\n", 2500)))
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("one-shot reader did not finish")
	}
	snap := s.Snapshot(Filter{})
	if len(snap.Rows) != ringLines || snap.Dropped != 500 || snap.Total != 2500 {
		t.Fatalf("snapshot: rows=%d dropped=%d total=%d", len(snap.Rows), snap.Dropped, snap.Total)
	}
	if snap.Running || snap.Source != "test" {
		t.Fatalf("snapshot state = %+v", snap)
	}
	filtered := s.Snapshot(Filter{Query: "nothing matches"})
	if len(filtered.Rows) != 0 || filtered.Dropped != snap.Dropped {
		t.Fatal("a filter must not lose the ring history")
	}
	back := s.Snapshot(Filter{})
	if len(back.Rows) != ringLines {
		t.Fatal("clearing the filter must restore every kept row")
	}
}

func TestFileFollowAppendsAsItGrows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.jsonl")
	if err := os.WriteFile(path, []byte(`{"MESSAGE":"first"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := StartFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	waitForRows(t, s, 1)
	if got := s.Snapshot(Filter{}).Rows[0].Message; got != "first" {
		t.Fatalf("first row = %q", got)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"MESSAGE":"second"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	waitForRows(t, s, 2)
}

func TestLongLineIsTruncatedNotFatal(t *testing.T) {
	input := strings.Repeat("x", maxLineBytes+500) + "\nafter\n"
	s := StartReader("long", strings.NewReader(input))
	select {
	case <-s.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("a long line ended the stream instead of being clipped")
	}
	snap := s.Snapshot(Filter{})
	if len(snap.Rows) != 2 || snap.Rows[1].Message != "after" {
		t.Fatalf("rows after long line: %d (%+v)", len(snap.Rows), snap.Rows)
	}
	if got := len(snap.Rows[0].Raw); got != maxLineBytes {
		t.Fatalf("long row was clipped to %d bytes, want %d", got, maxLineBytes)
	}
}

func TestFollowWaitsForUnterminatedTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.jsonl")
	if err := os.WriteFile(path, []byte(`{"MESSAGE":"par`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := StartFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	deadline := time.After(time.Second)
	for {
		if n := len(s.Snapshot(Filter{}).Rows); n != 0 {
			t.Fatalf("an unfinished line was pushed %d times", n)
		}
		select {
		case <-s.Updates():
		case <-deadline:
		}
		break
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`tial"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	waitForRows(t, s, 1)
	if got := s.Snapshot(Filter{}).Rows[0].Message; got != "partial" {
		t.Fatalf("completed row = %q", got)
	}
}

func TestBackendNamesTheShapeThatArrived(t *testing.T) {
	short := StartReader("short", strings.NewReader("Dec 19 12:34:56 host sshd[1]: error: bad key\n"))
	select {
	case <-short.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("short source did not finish")
	}
	if got := short.Snapshot(Filter{}).Backend; got != "short" {
		t.Fatalf("short backend = %q", got)
	}

	raw := StartReader("raw", strings.NewReader("nothing structured here\n"))
	select {
	case <-raw.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("raw source did not finish")
	}
	if got := raw.Snapshot(Filter{}).Backend; got != "raw" {
		t.Fatalf("raw backend = %q", got)
	}
}

func waitForRows(t *testing.T, s *Session, want int) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		if n := len(s.Snapshot(Filter{}).Rows); n >= want {
			return
		}
		select {
		case <-s.Updates():
		case <-deadline:
			t.Fatalf("timed out waiting for %d rows, have %d", want, len(s.Snapshot(Filter{}).Rows))
		}
	}
}
