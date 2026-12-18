package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChangeBinaryRoundTrip(t *testing.T) {
	orig := string([]byte{0x00, 0xff, 'A', 0x80, 0x0a})
	next := string([]byte{0x00, 0x42, 'A', 0x80, 0x0a})
	ch := Change{Path: "blob.bin", Orig: orig, New: next, Binary: true}

	q := NewQueue(nil)
	task := q.Enqueue("hex edit")
	q.SetChanges(task.ID, []Change{ch})
	got, ok := q.Find(task.ID)
	if !ok || len(got.Changes) != 1 {
		t.Fatalf("task = %+v ok=%v", got, ok)
	}
	if !got.Changes[0].Binary || got.Changes[0].Orig != orig || got.Changes[0].New != next {
		t.Fatalf("queue round trip lost the binary bytes or flag: %+v", got.Changes[0])
	}

	data, err := json.Marshal(ch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"OrigB64"`) || strings.Contains(string(data), "0xff") {
		t.Fatalf("binary change JSON = %s", data)
	}
	var back Change
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !back.Binary || back.Path != ch.Path || back.Orig != orig || back.New != next {
		t.Fatalf("json round trip = %+v", back)
	}
}

func TestChangeTextJSONKeepsItsShape(t *testing.T) {
	data, err := json.Marshal(Change{Path: "a.go", Orig: "old", New: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"Path":"a.go","Orig":"old","New":"new"}` {
		t.Fatalf("text change JSON = %s", data)
	}
	var back Change
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Binary || back.Orig != "old" || back.New != "new" {
		t.Fatalf("text change decode = %+v", back)
	}
}

func TestEnqueueReviewNeverReachesAWorker(t *testing.T) {
	q := NewQueue(nil)
	wake := q.Wake()
	ch := Change{Path: "blob.bin", Orig: "a", New: "b", Binary: true}
	task := q.EnqueueReview("hex edit: blob.bin", []Change{ch})
	if task.Status != StatusReview || len(task.Changes) != 1 || !task.Changes[0].Binary {
		t.Fatalf("task = %+v", task)
	}
	if _, ok := q.Next(); ok {
		t.Fatal("a review task must never be handed to a worker")
	}
	select {
	case <-wake:
		t.Fatal("EnqueueReview woke a worker: a human hex edit is not a model request")
	default:
	}
	// The queue still owns its own copy of the changes.
	ch.New = "mutated"
	task.Changes[0].New = "mutated"
	stored, _ := q.Find(task.ID)
	if stored.Changes[0].New != "b" {
		t.Fatalf("changes alias caller memory: %q", stored.Changes[0].New)
	}
}

func TestApplierValidatesBinaryBytesExactly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blob.bin")
	orig := []byte{0x00, 0x01, 0xff, '\n'}
	if err := os.WriteFile(path, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	a := NewApplier()
	a.Root = dir

	// The file differs from Orig only by a trailing newline. Text changes
	// tolerate that; a binary change must not — writing New would silently
	// drop the difference the human never reviewed.
	stale := Change{Path: "blob.bin", Orig: string([]byte{0x00, 0x01, 0xff}), New: "x", Binary: true}
	if err := a.Validate([]Change{stale}); err == nil || !strings.Contains(err.Error(), "stale patch") {
		t.Fatalf("a binary patch against different bytes must be rejected, err=%v", err)
	}
	text := Change{Path: "blob.bin", Orig: "hello", New: "x"}
	if err := os.WriteFile(path, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Validate([]Change{text}); err != nil {
		t.Fatalf("a text patch keeps its whitespace tolerance: %v", err)
	}

	if err := os.WriteFile(path, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	next := []byte{0x00, 0x02, 0xff, '\n'}
	if err := a.Apply([]Change{{Path: "blob.bin", Orig: string(orig), New: string(next), Binary: true}}); err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(disk, next) {
		t.Fatalf("disk = %v err=%v, want %v", disk, err, next)
	}
}
