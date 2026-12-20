package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/agent"
	"dmed/internal/vcs"
)

// openHexEdit opens a blob whose directory is the project root, so the edit's
// project-relative path and the Applier root agree. The data carries a NUL
// byte so the file opens as the hex grid rather than a text tab.
func openHexEdit(t *testing.T, data []byte) (Model, string) {
	t.Helper()
	m, path := openHex(t, data)
	m.root = filepath.Dir(path)
	m.repo = nil // a project without git: the apply path is what is under test
	return m, path
}

func TestHexEditModeStartsAndCancels(t *testing.T) {
	m, _ := openHexEdit(t, []byte{0x10, 0x00, 0x30})
	m = typeStr(m, "e")
	if !m.hexEditMode {
		t.Fatal("e must start the byte editor")
	}
	if bottom := stripANSI(m.hexEditBottom()); !strings.Contains(bottom, "10") || !strings.Contains(bottom, "__") {
		t.Fatalf("edit line = %q", bottom)
	}
	m = typeStr(m, "4")
	if m.hexEditDigits != "4" {
		t.Fatalf("digits = %q", m.hexEditDigits)
	}
	m = typeStr(m, "x")
	if m.hexEditMode || m.hexEditDigits != "" {
		t.Fatal("x must cancel the byte editor")
	}
	if !m.hexOpen {
		t.Fatal("cancelling the edit must leave the grid open")
	}
	// Esc cancels the edit instead of closing the viewer.
	m = typeStr(m, "e")
	m = typeStr(m, "4")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.hexEditMode || !m.hexOpen {
		t.Fatalf("Esc must cancel the edit only: edit=%v open=%v", m.hexEditMode, m.hexOpen)
	}
	// Upper-case hex and Backspace.
	m = typeStr(m, "e")
	m = typeStr(m, "4F")
	if m.hexEditDigits != "4f" {
		t.Fatalf("digits = %q, want lower-case 4f", m.hexEditDigits)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if m.hexEditDigits != "4" {
		t.Fatalf("digits after backspace = %q", m.hexEditDigits)
	}
}

func TestHexEditShortInputEnqueuesNothing(t *testing.T) {
	m, path := openHexEdit(t, []byte{0x10, 0x00})
	before, _ := os.ReadFile(path)
	m = typeStr(m, "e")
	m = typeStr(m, "4")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentReviewMode || m.agentQueue != nil {
		t.Fatal("a one-digit value must not enqueue a review task")
	}
	if !strings.Contains(stripANSI(m.msg), "two hex digits") {
		t.Fatalf("msg = %q", m.msg)
	}
	if !m.hexEditMode {
		t.Fatal("the editor must stay open after a short input")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("short input touched the file")
	}
}

func TestHexEditCommitBuildsAChangeAndOpensReview(t *testing.T) {
	data := []byte{0x10, 0x00, 0x30}
	m, path := openHexEdit(t, data)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyRight}) // cursor on offset 1
	m = typeStr(m, "e")
	m = typeStr(m, "42")
	frame := strings.Join(plainRows(m.View().Content), "\n")
	if !strings.Contains(frame, "42") {
		t.Fatalf("the edit preview is not painted:\n%s", frame)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("Enter must open the agent review (msg=%q)", m.msg)
	}
	if m.hexEditMode || m.hexEditDigits != "" {
		t.Fatal("the byte editor must close once the review opens")
	}
	disk, _ := os.ReadFile(path)
	if !bytes.Equal(disk, data) {
		t.Fatalf("the file was written before the review accepted: %v", disk)
	}
	task, ok := m.agentQueue.Find(m.agentReviewTaskID)
	if !ok || task.Status != agent.StatusReview || len(task.Changes) != 1 {
		t.Fatalf("review task = %+v ok=%v", task, ok)
	}
	ch := task.Changes[0]
	if !ch.Binary || ch.Path != "blob.bin" {
		t.Fatalf("change = %+v", ch)
	}
	if ch.Orig != string(data) {
		t.Fatalf("Orig = %x, want exact disk bytes %x", []byte(ch.Orig), data)
	}
	want := []byte{0x10, 0x42, 0x30}
	if ch.New != string(want) {
		t.Fatalf("New = %x, want %x", []byte(ch.New), want)
	}
	if len(m.agentReviewRows) != 1 || m.agentReviewRows[0].Type != vcs.DiffModified {
		t.Fatalf("review rows = %+v", m.agentReviewRows)
	}
	if !strings.Contains(m.agentReviewRight[0], "42") || !strings.Contains(m.agentReviewLeft[0], "00") {
		t.Fatalf("review lines = %q / %q", m.agentReviewLeft, m.agentReviewRight)
	}
	// While the review is up it owns the screen, not the grid behind it.
	plain := strings.Join(plainRows(m.View().Content), "\n")
	if strings.Contains(plain, "OFFSET") || !strings.Contains(plain, "42") {
		t.Fatalf("review does not paint over the grid:\n%s", plain)
	}

	// Accept: applies atomically through the Applier, keeps the grid open on
	// the new byte and the cursor on the same offset.
	m = typeStr(m, "y")
	if m.hexReader != nil {
		rd := m.hexReader
		t.Cleanup(func() { _ = rd.Close() })
	}
	if m.agentReviewMode || !m.hexOpen {
		t.Fatalf("after accept: review=%v hexOpen=%v", m.agentReviewMode, m.hexOpen)
	}
	disk, _ = os.ReadFile(path)
	if !bytes.Equal(disk, want) {
		t.Fatalf("disk = %x, want %x", disk, want)
	}
	got, _ := m.agentQueue.Find(task.ID)
	if got.Status != agent.StatusApplied {
		t.Fatalf("task status = %s", got.Status)
	}
	if len(m.hexRows) == 0 || len(m.hexRows[0]) < 2 || m.hexRows[0][1] != 0x42 {
		t.Fatalf("hex view not reloaded at the accepted byte: %v", m.hexRows)
	}
	if m.hexRow != 0 || m.hexCol != 1 {
		t.Fatalf("cursor moved after accept: row=%d col=%d", m.hexRow, m.hexCol)
	}
}

func TestHexEditRejectLeavesTheFileAndGridUntouched(t *testing.T) {
	data := []byte{0x10, 0x00, 0x30}
	m, path := openHexEdit(t, data)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyRight})
	m = typeStr(m, "e")
	m = typeStr(m, "42")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("review did not open (msg=%q)", m.msg)
	}
	m = typeStr(m, "n")
	if m.agentReviewMode || !m.hexOpen {
		t.Fatalf("after reject: review=%v hexOpen=%v", m.agentReviewMode, m.hexOpen)
	}
	disk, _ := os.ReadFile(path)
	if !bytes.Equal(disk, data) {
		t.Fatalf("reject wrote the file: %v", disk)
	}
	if len(m.hexRows) == 0 || m.hexRows[0][1] != 0x00 {
		t.Fatalf("grid bytes changed after reject: %v", m.hexRows)
	}
	if m.hexRow != 0 || m.hexCol != 1 {
		t.Fatalf("cursor moved after reject: row=%d col=%d", m.hexRow, m.hexCol)
	}
}

func TestHexEditRefusesANoOpByte(t *testing.T) {
	m, path := openHexEdit(t, []byte{'A', 0x00})
	m = typeStr(m, "e")
	m = typeStr(m, "41")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentReviewMode || m.hexEditMode {
		t.Fatalf("no-op edit: review=%v edit=%v", m.agentReviewMode, m.hexEditMode)
	}
	if !strings.Contains(stripANSI(m.msg), "already") {
		t.Fatalf("msg = %q", m.msg)
	}
	if !m.hexOpen {
		t.Fatal("the grid must stay open")
	}
	disk, _ := os.ReadFile(path)
	if !bytes.Equal(disk, []byte{'A', 0x00}) {
		t.Fatalf("no-op edit touched the file: %v", disk)
	}
}

// 'e' is both the command that starts the editor and a hex digit. Once the
// editor is open, the digit wins.
func TestHexEditEIsADigitInsideTheEditor(t *testing.T) {
	m, _ := openHexEdit(t, []byte{0x00, 'A'})
	m = typeStr(m, "e")
	m = typeStr(m, "ef")
	if m.hexEditDigits != "ef" {
		t.Fatalf("digits = %q, want ef", m.hexEditDigits)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.agentCancel != nil {
		t.Cleanup(m.agentCancel)
	}
	if !m.agentReviewMode {
		t.Fatalf("review did not open (msg=%q)", m.msg)
	}
	task, _ := m.agentQueue.Find(m.agentReviewTaskID)
	if len(task.Changes) != 1 || task.Changes[0].New[0] != 0xef || task.Changes[0].New[1] != 'A' {
		t.Fatalf("change = %+v", task.Changes)
	}
}

func TestHexByteChangeExactBytesAndBounds(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "b.bin")
	data := []byte{0x00, 0xff, '\n'}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	ch, err := hexByteChange(path, 1, 0x7f)
	if err != nil {
		t.Fatal(err)
	}
	want := string([]byte{0x00, 0x7f, '\n'})
	if !ch.Binary || ch.Orig != string(data) || ch.New != want {
		t.Fatalf("change = %+v", ch)
	}
	if _, err := hexByteChange(path, 99, 1); err == nil {
		t.Fatal("an offset past the end must fail")
	}
	if _, err := hexByteChange(filepath.Join(dir, "missing.bin"), 0, 1); err == nil {
		t.Fatal("a missing file must fail")
	}
}

func TestHexDigit(t *testing.T) {
	for in, want := range map[string]string{"0": "0", "9": "9", "a": "a", "f": "f", "A": "a", "F": "f"} {
		got, ok := hexDigit(in)
		if !ok || got != want {
			t.Errorf("hexDigit(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "g", "x", "enter", "10", "ж"} {
		if _, ok := hexDigit(in); ok {
			t.Errorf("hexDigit(%q) must refuse", in)
		}
	}
}
