package editor

import (
	"strings"
	"testing"

	"dmed/internal/agent"
	"dmed/internal/vcs"
)

func TestBinaryChangeRowsNamesOffsetAndBytes(t *testing.T) {
	c := agent.Change{
		Path:   "blob.bin",
		Orig:   string([]byte{0x00, 0x41, 0xff}),
		New:    string([]byte{0x00, 0x42, 0xff}),
		Binary: true,
	}
	left, right, rows := binaryChangeRows(c)
	if len(rows) != 1 || rows[0].Type != vcs.DiffModified {
		t.Fatalf("rows = %+v, want one modified row", rows)
	}
	if len(left) != 1 || len(right) != 1 {
		t.Fatalf("left/right = %q / %q", left, right)
	}
	l, r := left[rows[0].Left], right[rows[0].Right]
	if !strings.Contains(l, "00000001") || !strings.Contains(l, "41") || !strings.Contains(l, "A") {
		t.Fatalf("left row = %q, want offset 1 and old byte 41", l)
	}
	if !strings.Contains(r, "00000001") || !strings.Contains(r, "42") || !strings.Contains(r, "B") {
		t.Fatalf("right row = %q, want offset 1 and new byte 42", r)
	}
}

func TestBinaryChangeRowsTwoChanges(t *testing.T) {
	c := agent.Change{
		Path:   "blob.bin",
		Orig:   string([]byte{0x10, 0x20, 0x30, 0x40}),
		New:    string([]byte{0x11, 0x20, 0x33, 0x40}),
		Binary: true,
	}
	left, right, rows := binaryChangeRows(c)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want two", rows)
	}
	for _, dr := range rows {
		if dr.Type != vcs.DiffModified || dr.Left < 0 || dr.Right < 0 {
			t.Fatalf("row = %+v, want modified with both sides", dr)
		}
	}
	if !strings.Contains(left[rows[0].Left], "00000000") || !strings.Contains(right[rows[1].Right], "00000002") {
		t.Fatalf("left=%q right=%q", left, right)
	}
	// Equal bytes are skipped, not painted as fake lines.
	if len(left) != 2 || len(right) != 2 {
		t.Fatalf("equal bytes leaked into rows: left=%q right=%q", left, right)
	}
}

func TestBinaryReviewDoesNotSplitIntoLines(t *testing.T) {
	// A blob with newlines inside must not become text lines: one row, at the
	// changed offset, not three fake lines from SideBySide.
	orig := string([]byte{'\n', 'x', '\n'})
	next := string([]byte{'\n', 'y', '\n'})
	left, right, rows := binaryChangeRows(agent.Change{Path: "blob.bin", Orig: orig, New: next, Binary: true})
	if len(rows) != 1 || len(left) != 1 || len(right) != 1 {
		t.Fatalf("rows = %+v left=%q right=%q, want one row", rows, left, right)
	}
	if !strings.Contains(left[0], "00000001") || !strings.Contains(right[0], "79") {
		t.Fatalf("left=%q right=%q", left, right)
	}
}

func TestLoadAgentChangeUsesBinaryRows(t *testing.T) {
	m := Model{}
	m.agentQueue = agent.NewQueue(nil)
	task := m.agentQueue.EnqueueReview("hex edit", []agent.Change{{
		Path:   "blob.bin",
		Orig:   string([]byte{0x00, 0xaa, 0xff}),
		New:    string([]byte{0x00, 0xbb, 0xff}),
		Binary: true,
	}})
	m.agentReviewTaskID = task.ID
	m.loadAgentChange(0)
	if len(m.agentReviewRows) != 1 || m.agentReviewRows[0].Type != vcs.DiffModified {
		t.Fatalf("review rows = %+v, want one modified byte row", m.agentReviewRows)
	}
	if len(m.agentReviewLeft) != 1 || !strings.Contains(m.agentReviewLeft[0], "aa") ||
		!strings.Contains(m.agentReviewRight[0], "bb") {
		t.Fatalf("review lines = %q / %q", m.agentReviewLeft, m.agentReviewRight)
	}
}

func TestBinaryChangeRowsHandlesLengthChange(t *testing.T) {
	left, right, rows := binaryChangeRows(agent.Change{
		Path:   "blob.bin",
		Orig:   "ab",
		New:    "a",
		Binary: true,
	})
	if len(rows) != 1 || rows[0].Type != vcs.DiffDeleted || len(left) != 1 || len(right) != 0 {
		t.Fatalf("rows = %+v left=%q right=%q", rows, left, right)
	}
	left, right, rows = binaryChangeRows(agent.Change{Path: "blob.bin", Orig: "a", New: "ab", Binary: true})
	if len(rows) != 1 || rows[0].Type != vcs.DiffAdded || len(left) != 0 || len(right) != 1 {
		t.Fatalf("rows = %+v left=%q right=%q", rows, left, right)
	}
}
