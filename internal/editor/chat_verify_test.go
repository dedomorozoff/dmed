package editor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
	"dmed/internal/run"
	"dmed/internal/verify"
)

// selfCheckHarness is the chat edit harness with the pre-review compile check
// on. The checker itself is replaced by the test, so the assertions are about
// the editor's decision, not about go vet.
func selfCheckHarness(t *testing.T, dir string) Model {
	t.Helper()
	m := chatEditHarness(t, dir)
	m.cfg.AI.SelfCheck = true
	return m
}

func editChange(t *testing.T, m *Model, path, content string) tea.Cmd {
	t.Helper()
	args := fmt.Sprintf(`{"path":%q,"content":%q}`, path, content)
	return m.handleChatToolsDone("", []ai.ToolCall{{ID: "c1", Name: "EDIT", Args: args}})
}

func runVerifyCmd(t *testing.T, cmd tea.Cmd) chatVerifyMsg {
	t.Helper()
	if cmd == nil {
		t.Fatal("the self-check must return a command")
	}
	msg, ok := cmd().(chatVerifyMsg)
	if !ok {
		t.Fatalf("message = %T, want chatVerifyMsg", msg)
	}
	return msg
}

func TestSelfCheckPassesThenOpensReview(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)

	var got []verify.Change
	m.verifyProposal = func(_ context.Context, root string, changes []verify.Change) verify.Report {
		if root != dir {
			t.Fatalf("check root = %q, want %q", root, dir)
		}
		got = changes
		return verify.Report{Checked: 1}
	}

	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() {}\n")
	if m.chatReviewMode {
		t.Fatal("review must wait for the check")
	}
	m.applyChatVerify(runVerifyCmd(t, cmd))

	if len(got) != 1 || got[0].Path != filepath.Join(dir, "a.go") {
		t.Fatalf("checked changes = %+v", got)
	}
	if !m.chatReviewMode {
		t.Fatal("a clean check must open review")
	}
	if m.chatBusy || m.chatVerifyBusy {
		t.Fatalf("the chat must be idle after the check: busy=%v verify=%v", m.chatBusy, m.chatVerifyBusy)
	}
}

func TestSelfCheckFailureAsksTheModelToFix(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	m.chatSelfChecks = 0
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		return verify.Report{
			Checked: 1,
			Diagnostics: []verify.Diagnostic{{
				Path: filepath.Join(dir, "a.go"), Line: 4, Col: 2, Message: "undefined: nope",
			}},
		}
	}

	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() { return nope }\n")
	m.applyChatVerify(runVerifyCmd(t, cmd))

	if m.chatReviewMode {
		t.Fatal("a failed check must not hand the diff to the human yet")
	}
	if m.chatSelfChecks != 1 {
		t.Fatalf("self-checks = %d, want one correction granted", m.chatSelfChecks)
	}
	if len(m.chatPendingChanges) != 0 {
		t.Fatal("the rejected proposal must not linger in the pending series")
	}
	var check *ai.Message
	for i := range m.chatMsgs {
		if m.chatMsgs[i].Role == chatRoleCheck {
			check = &m.chatMsgs[i]
		}
	}
	if check == nil {
		t.Fatalf("no self-check message in the transcript: %+v", m.chatMsgs)
	}
	if !strings.Contains(check.Content, "a.go:4:2: undefined: nope") {
		t.Fatalf("check message = %q, want the compiler line", check.Content)
	}
	if !strings.Contains(check.Content, "send the corrected files again") {
		t.Fatalf("check message = %q, want the correction instruction", check.Content)
	}

	// The provider must read the report as a system message, never as the
	// editor-only role.
	wire := m.chatRequestMessages()
	var sawSystem bool
	for _, msg := range wire {
		if msg.Role == chatRoleCheck {
			t.Fatalf("editor-only role leaked to the provider: %+v", msg)
		}
		if msg.Role == "system" && strings.Contains(msg.Content, "undefined: nope") {
			sawSystem = true
		}
	}
	if !sawSystem {
		t.Fatal("the model must receive the check report as a system message")
	}
}

func TestSelfCheckGivesUpWithErrorsVisible(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	m.chatSelfChecks = maxChatSelfCheckRetries
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		return verify.Report{
			Checked:     1,
			Diagnostics: []verify.Diagnostic{{Path: filepath.Join(dir, "a.go"), Line: 2, Col: 1, Message: "still broken"}},
		}
	}

	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() { return nope }\n")
	m.applyChatVerify(runVerifyCmd(t, cmd))

	if !m.chatReviewMode {
		t.Fatal("after the correction budget the human still gets the diff")
	}
	if len(m.chatPendingChanges) != 1 {
		t.Fatalf("review changes = %d, want the proposal kept", len(m.chatPendingChanges))
	}
	last := m.chatPendingResults[len(m.chatPendingResults)-1]
	if last.Role != chatRoleCheck || !strings.Contains(last.Content, "still broken") {
		t.Fatalf("last pending result = %+v, want the check report beside the diff", last)
	}
	if !strings.Contains(m.msg, "still broken") {
		t.Fatalf("status = %q, want the first error visible while reviewing", m.msg)
	}

	// Ending the review commits the report with the round, so the model reads
	// it before its next turn.
	m.rejectChatReview()
	var found bool
	for _, msg := range m.chatMsgs {
		if msg.Role == chatRoleCheck && strings.Contains(msg.Content, "still broken") {
			found = true
		}
	}
	if !found {
		t.Fatalf("check report lost after review: %+v", m.chatMsgs)
	}
}

func TestSelfCheckSkipsNonGoProposal(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "README.md"), "old\n")
	m := selfCheckHarness(t, dir)
	called := false
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		called = true
		return verify.Report{}
	}

	cmd := editChange(t, &m, "README.md", "new\n")
	if cmd != nil || called {
		t.Fatal("a non-Go proposal has nothing the toolchain can answer")
	}
	if !m.chatReviewMode {
		t.Fatal("a non-Go proposal takes the plain review path")
	}
}

func TestSelfCheckOffKeepsThePlainReviewPath(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := chatEditHarness(t, dir) // SelfCheck is off here
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		t.Fatal("the checker must not run when self_check = false")
		return verify.Report{}
	}

	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() {}\n")
	if cmd != nil {
		t.Fatal("no command when the check is off")
	}
	if !m.chatReviewMode {
		t.Fatal("review opens directly when self_check = false")
	}
}

func TestChatStopCancelsTheSelfCheck(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	m.chatVerifyCancel = cancel
	m.chatVerifyBusy = true
	m.chatBusy = true
	m.chatSelfChecks = 1

	m.chatStop()

	if m.chatVerifyBusy || m.chatBusy {
		t.Fatalf("stop must leave the chat idle: verify=%v busy=%v", m.chatVerifyBusy, m.chatBusy)
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("stop must cancel the running check")
	}
}

func TestSelfCheckRerunsFailedTestsAgainstTheProposal(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "test", Command: "go test ./..."},
		Exit: 1,
		Tests: run.TestRun{Results: []run.TestResult{
			{Name: "TestFoo", Status: run.TestFailed, File: "a_test.go", Line: 12, Message: "got 1, want 2"},
		}},
	}
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		return verify.Report{Checked: 1}
	}
	called := false
	m.verifyTests = func(_ context.Context, _, command string, _ []verify.Change, failed []string) verify.Report {
		called = true
		if command != "go test ./..." || len(failed) != 1 || failed[0] != "TestFoo" {
			t.Fatalf("test rerun = %q %v", command, failed)
		}
		return verify.Report{Diagnostics: []verify.Diagnostic{{
			Path: filepath.Join(dir, "a_test.go"), Line: 12, Message: "got 1, want 2",
		}}}
	}

	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() {}\n")
	msg := runVerifyCmd(t, cmd)
	if !called {
		t.Fatal("a clean compile with a failed test on screen must rerun it")
	}
	if len(msg.report.Diagnostics) != 1 || msg.report.Diagnostics[0].Line != 12 {
		t.Fatalf("report = %+v", msg.report)
	}
}

func TestSelfCheckDoesNotRerunTestsAfterASkippedCompile(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	m.runSnap = run.Snapshot{
		Task: run.Task{Name: "test", Command: "go test ./..."},
		Exit: 1,
		Tests: run.TestRun{Results: []run.TestResult{
			{Name: "TestFoo", Status: run.TestFailed, File: "a_test.go", Line: 12},
		}},
	}
	// A note means the compiler never answered (no go, timeout, no module):
	// no diagnostics is then not a clean compile and earns no test rerun.
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		return verify.Report{Note: "go not found; only syntax was checked"}
	}
	called := false
	m.verifyTests = func(context.Context, string, string, []verify.Change, []string) verify.Report {
		called = true
		return verify.Report{}
	}
	_ = runVerifyCmd(t, editChange(t, &m, "a.go", "package a\n\nfunc A() {}\n"))
	if called {
		t.Fatal("a compile that did not run must not earn a test rerun")
	}
}

func TestSelfCheckDoesNotRewriteAFilteredTestCommand(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "a.go"), "package a\n")
	m := selfCheckHarness(t, dir)
	m.runSnap = run.Snapshot{
		Task:  run.Task{Name: "test", Command: "go test -run Foo ./..."},
		Exit:  1,
		Tests: run.TestRun{Results: []run.TestResult{{Name: "TestFoo", Status: run.TestFailed}}},
	}
	m.verifyProposal = func(context.Context, string, []verify.Change) verify.Report {
		return verify.Report{Checked: 1}
	}
	called := false
	m.verifyTests = func(context.Context, string, string, []verify.Change, []string) verify.Report {
		called = true
		return verify.Report{}
	}
	cmd := editChange(t, &m, "a.go", "package a\n\nfunc A() {}\n")
	_ = runVerifyCmd(t, cmd)
	if called {
		t.Fatal("a command the human filtered must not be rewritten")
	}
}

func TestStaleSelfCheckIsDropped(t *testing.T) {
	m := selfCheckHarness(t, t.TempDir())
	m.chatVerifyBusy = true
	m.chatVerifyCancel = func() {}
	msg := chatVerifyMsg{gen: m.chatGen + 1, report: verify.Report{Checked: 1}}
	if cmd := m.applyChatVerify(msg); cmd != nil || m.chatReviewMode {
		t.Fatal("a report from a superseded generation must be ignored")
	}
}

// TestSelfCheckRunsTheRealToolchain is the one end-to-end assertion: a real
// module, a real `go vet -overlay`, and the editor deciding not to show the
// diff. The unit tests above pin the branch; this pins the seam between them.
func TestSelfCheckRunsTheRealToolchain(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module probe\n\ngo 1.21\n")
	writeTestFile(t, filepath.Join(dir, "a.go"), "package probe\n\nfunc A() int { return 1 }\n")
	m := selfCheckHarness(t, dir)

	cmd := editChange(t, &m, "a.go", "package probe\n\nfunc A() int { return missingSymbol }\n")
	m.applyChatVerify(runVerifyCmd(t, cmd))

	if m.chatReviewMode {
		t.Fatal("the real compiler rejected the proposal; review must wait")
	}
	var check string
	for _, msg := range m.chatMsgs {
		if msg.Role == chatRoleCheck {
			check = msg.Content
		}
	}
	if !strings.Contains(check, "a.go:3") || !strings.Contains(check, "undefined: missingSymbol") {
		t.Fatalf("check report = %q, want the compiler position and message", check)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a.go")); err != nil || !strings.Contains(string(data), "return 1") {
		t.Fatalf("the check wrote the proposal to disk: %q err=%v", string(data), err)
	}
}
