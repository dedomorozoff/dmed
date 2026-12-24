package editor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/elevate"
)

// newSudoTestModel opens a normal temp file and arms the write seam to fail
// with permission denied for it, so the sudo path is exercised the same way
// on every OS (chmod denial differs on Windows and when tests run as root).
func newSudoTestModel(t *testing.T) (Model, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "nginx.conf")
	content := "worker_processes 1;" + string(rune(10))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(path)
	m.writeFile = func(p string, data []byte, perm os.FileMode) error {
		if samePath(p, path) {
			return &os.PathError{Op: "open", Path: p, Err: fs.ErrPermission}
		}
		return os.WriteFile(p, data, perm)
	}
	return m, path
}

func samePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		return a == b
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return a == b
	}
	return aa == bb
}

func TestSudoSavePromptsThenWrites(t *testing.T) {
	m, path := newSudoTestModel(t)
	typeStr(m, "X")

	var calls int
	var gotPath, gotPass string
	var gotOrig, gotNew []byte
	var gotExists bool
	m.elevatedSave = func(p string, orig []byte, exists bool, data []byte, password string) error {
		calls++
		gotPath, gotOrig, gotExists, gotNew, gotPass = p, orig, exists, append([]byte(nil), data...), password
		if calls == 1 {
			if password != "" {
				t.Errorf("first attempt must be passwordless, got %q", password)
			}
			return elevate.ErrPasswordRequired
		}
		return nil
	}

	m.saveActive()
	if !m.sudoOpen || m.sudoBusy || m.pendingSudo == nil {
		t.Fatalf("want password prompt open, sudoOpen=%v busy=%v pending=%v", m.sudoOpen, m.sudoBusy, m.pendingSudo != nil)
	}
	if !m.cur().buf.Dirty() {
		t.Fatal("tab must stay dirty until the helper succeeds")
	}
	if m.pendingSudo.path != path || string(m.pendingSudo.orig) != "worker_processes 1;\n" || !m.pendingSudo.origExists {
		t.Fatalf("pending state = %+v", m.pendingSudo)
	}

	// Typing goes to the masked field, not the buffer, and a global chord is
	// swallowed by the modal prompt.
	before := m.cur().buf.Text()
	m = typeStr(m, "s3cret")
	if got := string(m.sudoIn); got != "s3cret" {
		t.Fatalf("sudoIn = %q", got)
	}
	if m.cur().buf.Text() != before {
		t.Fatalf("password typed into buffer: %q", m.cur().buf.Text())
	}
	m = press(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.paletteOpen || !m.sudoOpen {
		t.Fatal("global chords must not open panels over the password prompt")
	}
	m.width = 100
	line := m.sudoLine()
	if !strings.Contains(line, "sudo password") || strings.Contains(line, "s3cret") {
		t.Fatalf("prompt line = %q", line)
	}
	if !strings.Contains(line, "******") {
		t.Fatalf("password must be masked: %q", line)
	}

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("Enter must return the helper command")
	}
	if m.sudoOpen || !m.sudoBusy {
		t.Fatalf("after Enter: open=%v busy=%v", m.sudoOpen, m.sudoBusy)
	}
	// Keys during the in-flight helper are swallowed too.
	m = typeStr(m, "zz")
	if got := m.cur().buf.Text(); got != before {
		t.Fatalf("typing during sudo save reached the buffer: %q", got)
	}
	next, _ = m.Update(cmd())
	m = next.(Model)
	if m.sudoOpen || m.sudoBusy || m.pendingSudo != nil {
		t.Fatal("successful reply must clear the sudo state")
	}
	if calls != 2 || gotPass != "s3cret" || gotPath != path || !gotExists {
		t.Fatalf("calls=%d pass=%q path=%q exists=%v", calls, gotPass, gotPath, gotExists)
	}
	if string(gotOrig) != "worker_processes 1;\n" {
		t.Fatalf("orig = %q", gotOrig)
	}
	if string(gotNew) != "Xworker_processes 1;\n" {
		t.Fatalf("new = %q", gotNew)
	}
	if m.cur().buf.Dirty() {
		t.Fatal("tab must be marked saved after the helper succeeds")
	}
	if m.msg != "saved with sudo" {
		t.Fatalf("msg = %q", m.msg)
	}
}

func TestSudoSaveWrongPasswordKeepsPrompt(t *testing.T) {
	m, _ := newSudoTestModel(t)
	typeStr(m, "X")

	var calls int
	var passes []string
	m.elevatedSave = func(p string, orig []byte, exists bool, data []byte, password string) error {
		calls++
		passes = append(passes, password)
		switch calls {
		case 1:
			return elevate.ErrPasswordRequired
		case 2:
			return &elevate.AuthError{Detail: "Sorry, try again."}
		default:
			return nil
		}
	}
	m.saveActive()
	m = typeStr(m, "bad")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	next, _ = m.Update(cmd())
	m = next.(Model)
	if !m.sudoOpen || m.sudoBusy || m.pendingSudo == nil {
		t.Fatalf("auth failure must re-arm prompt: open=%v busy=%v pending=%v", m.sudoOpen, m.sudoBusy, m.pendingSudo != nil)
	}
	if !strings.Contains(m.msg, "save failed") || !strings.Contains(m.msg, "Sorry") {
		t.Fatalf("msg = %q, want an auth failure", m.msg)
	}
	if !m.cur().buf.Dirty() {
		t.Fatal("failed auth must leave the tab dirty")
	}
	if len(m.sudoIn) != 0 {
		t.Fatalf("retry field must start empty, got %q", string(m.sudoIn))
	}

	m = typeStr(m, "good")
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	next, _ = m.Update(cmd())
	m = next.(Model)
	if m.sudoOpen || m.sudoBusy || m.pendingSudo != nil {
		t.Fatal("success after retry must clear sudo state")
	}
	if m.cur().buf.Dirty() {
		t.Fatal("tab must be saved after the retry")
	}
	if len(passes) != 3 || passes[0] != "" || passes[1] != "bad" || passes[2] != "good" {
		t.Fatalf("passes = %q", passes)
	}
}

func TestSudoSaveCancelLeavesDirty(t *testing.T) {
	m, _ := newSudoTestModel(t)
	typeStr(m, "X")
	m.elevatedSave = func(string, []byte, bool, []byte, string) error {
		return elevate.ErrPasswordRequired
	}
	m.saveActive()
	if !m.sudoOpen {
		t.Fatal("prompt must open")
	}
	m = typeStr(m, "abc")
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.sudoOpen || m.sudoBusy || m.pendingSudo != nil {
		t.Fatal("Esc must cancel the pending save")
	}
	if !m.cur().buf.Dirty() {
		t.Fatal("cancel must leave the tab dirty")
	}
	if len(m.sudoIn) != 0 {
		t.Fatalf("password must be forgotten on cancel, got %q", string(m.sudoIn))
	}
}

func TestSudoPasswordlessSavesImmediately(t *testing.T) {
	m, _ := newSudoTestModel(t)
	typeStr(m, "X")
	called := false
	m.elevatedSave = func(p string, orig []byte, exists bool, data []byte, password string) error {
		called = true
		if password != "" {
			t.Fatalf("passwordless save got password %q", password)
		}
		return nil
	}
	m.saveActive()
	if !called || m.sudoOpen || m.pendingSudo != nil {
		t.Fatalf("called=%v open=%v pending=%v", called, m.sudoOpen, m.pendingSudo != nil)
	}
	if m.cur().buf.Dirty() || m.msg != "saved with sudo" {
		t.Fatalf("dirty=%v msg=%q", m.cur().buf.Dirty(), m.msg)
	}
}

func TestSaveFailureThatIsNotPermissionDoesNotPrompt(t *testing.T) {
	dir := t.TempDir()
	path := writeTemp(t, dir, "a.txt", "one\n")
	m := New(path)
	typeStr(m, "X")
	m.cur().path = filepath.Join(dir, "missing-dir", "a.txt")
	called := false
	m.elevatedSave = func(string, []byte, bool, []byte, string) error {
		called = true
		return nil
	}
	m.saveActive()
	if called || m.sudoOpen || m.pendingSudo != nil {
		t.Fatalf("non-permission error must not try sudo: called=%v open=%v", called, m.sudoOpen)
	}
	if !strings.Contains(m.msg, "save failed") {
		t.Fatalf("msg = %q", m.msg)
	}
	if !m.cur().buf.Dirty() {
		t.Fatal("failed save must leave the tab dirty")
	}
}
