package run

import (
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sh returns a shell one-liner for the platform the tests run on. Start goes
// through the platform shell, so the test speaks its syntax rather than
// assuming a Unix one.
func sh(unix, windows string) string {
	if runtime.GOOS == "windows" {
		return windows
	}
	return unix
}

func waitDone(t *testing.T, s *Session) Snapshot {
	t.Helper()
	select {
	case <-s.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the task did not finish")
	}
	return s.Snapshot()
}

func TestSessionStreamsOutputAndExitCode(t *testing.T) {
	s, err := Start(t.TempDir(), Task{
		Name:    "echo",
		Command: sh("printf 'one\\ntwo\\n'; exit 3", "echo one & echo two & exit 3"),
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := waitDone(t, s)
	if snap.Running {
		t.Error("Running = true after Done")
	}
	if snap.Exit != 3 {
		t.Errorf("Exit = %d, want 3 (err=%v)", snap.Exit, snap.Err)
	}
	if snap.Err == nil {
		t.Error("Err = nil, want the non-zero exit error")
	}
	joined := strings.Join(snap.Lines, "\n")
	if !strings.Contains(joined, "one") || !strings.Contains(joined, "two") {
		t.Fatalf("output = %q", joined)
	}
	if snap.Dropped != 0 {
		t.Errorf("Dropped = %d, want 0", snap.Dropped)
	}
	if snap.Took <= 0 {
		t.Errorf("Took = %v", snap.Took)
	}
}

func TestSessionStopKillsTheRunningCommand(t *testing.T) {
	s, err := Start(t.TempDir(), Task{
		Name:    "sleep",
		Command: sh("sleep 30", "ping -n 30 127.0.0.1 >nul"),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Wait until the process is actually running before stopping it.
	deadline := time.Now().Add(5 * time.Second)
	for !s.Snapshot().Running {
		if time.Now().After(deadline) {
			t.Fatal("the session never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.Stop()
	snap := waitDone(t, s)
	if snap.Running {
		t.Error("Running = true after Stop")
	}
	if !snap.Stopped {
		t.Error("Stopped = false, want the stop recorded")
	}
	if snap.Exit == 0 {
		t.Errorf("Exit = 0, want a killed process to report a failure")
	}
}

func TestSessionRefusesAnEmptyCommand(t *testing.T) {
	if _, err := Start(t.TempDir(), Task{Name: "empty"}); err == nil {
		t.Fatal("Start accepted an empty command")
	}
}

func TestStopAfterFinishIsANoOp(t *testing.T) {
	s, err := Start(t.TempDir(), Task{Name: "true", Command: sh("true", "exit 0")})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, s)
	s.Stop() // must not panic or block
	if s.Snapshot().Stopped {
		t.Error("Stopped = true for a task that already exited")
	}
}

func TestRingDropsTheOldestLines(t *testing.T) {
	var r ring
	for i := 0; i < ringLines+100; i++ {
		r.push("line " + strconv.Itoa(i))
	}
	snap := r.snapshot()
	if len(snap) != ringLines {
		t.Fatalf("ring kept %d lines, want %d", len(snap), ringLines)
	}
	if r.dropped != 100 {
		t.Fatalf("dropped = %d, want 100", r.dropped)
	}
	if snap[0] != "line 100" {
		t.Fatalf("first kept = %q, want line 100", snap[0])
	}
	if last := snap[len(snap)-1]; last != "line "+strconv.Itoa(ringLines+99) {
		t.Fatalf("last kept = %q", last)
	}
}

func TestRingHonoursTheByteBudget(t *testing.T) {
	var r ring
	line := strings.Repeat("x", 1000)
	for i := 0; i < ringLines; i++ {
		r.push(line)
	}
	if r.bytes > ringBytes {
		t.Fatalf("ring holds %d bytes, budget %d", r.bytes, ringBytes)
	}
	if r.dropped == 0 {
		t.Fatal("the byte budget never dropped a line")
	}
}
