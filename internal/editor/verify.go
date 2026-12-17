package editor

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
	"dmed/internal/debug"
	"dmed/internal/run"
	"dmed/internal/verify"
)

// chatRoleCheck marks the editor's own self-check report in the transcript.
// The panel paints it as a notice; the wire copy turns it into a system
// message, so the model reads the compiler's answer without the role becoming
// something a provider has to understand.
const chatRoleCheck = "check"

const (
	// maxChatSelfCheckRetries is one correction round. A model that still
	// cannot compile after reading its own errors is not helped by a third
	// round; the human gets the diff and the errors together.
	maxChatSelfCheckRetries = 1
)

// chatVerifyMsg carries one finished check back to the UI thread. The gen is
// the conversation generation, so a check the user stopped (or a new turn that
// superseded it) is dropped rather than reopening a review nobody asked for.
type chatVerifyMsg struct {
	gen    uint64
	report verify.Report
}

// startChatSelfCheck compiles the pending proposal before it reaches diff
// review. It reports false when there is nothing this build can check (a
// non-Go proposal, the feature is off), in which case the caller reviews as
// before.
func (m *Model) startChatSelfCheck() (tea.Cmd, bool) {
	if !m.cfg.AI.SelfCheck || len(m.chatPendingChanges) == 0 || m.chatVerifyBusy {
		return nil, false
	}
	var changes []verify.Change
	hasGo := false
	for _, c := range m.chatPendingChanges {
		changes = append(changes, verify.Change{Path: c.Path, New: c.New})
		if strings.EqualFold(filepath.Ext(c.Path), ".go") {
			hasGo = true
		}
	}
	if !hasGo {
		// Nothing the Go toolchain can answer. A Markdown or Python edit keeps
		// the plain review path; pretending to check it would be a lie the
		// status bar tells every time.
		return nil, false
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.chatVerifyCancel = cancel
	m.chatVerifyBusy = true
	m.chatBusy = true
	command, failed := m.chatFailedTestRun()
	if command != "" {
		m.msg = m.t("chat.self_check_tests_running")
	} else {
		m.msg = m.t("chat.self_check_running")
	}
	m.rebuildChatRows()

	root := m.root
	gen := m.chatGen
	run := m.verifyProposal
	runTests := m.verifyTests
	return func() tea.Msg {
		var rep verify.Report
		debug.CapturePanicReport(func() {
			if run != nil {
				rep = run(ctx, root, changes)
			} else {
				rep = verify.Check(ctx, root, changes, verify.Options{})
			}
			// Only a clean compile earns a test rerun: broken code cannot be
			// tested, and a compile that never ran (a note, not a clean pass)
			// says nothing about whether the proposal is testable.
			if command != "" && len(rep.Diagnostics) == 0 && rep.Note == "" {
				var tests verify.Report
				if runTests != nil {
					tests = runTests(ctx, root, command, changes, failed)
				} else {
					tests = verify.CheckTests(ctx, root, command, changes, failed, verify.Options{})
				}
				rep.Merge(tests)
			}
		})
		return chatVerifyMsg{gen: gen, report: rep}
	}, true
}

// chatFailedTestRun is the narrow second opinion: the last failed [run] task,
// if it is a plain `go test` with named failures. A hand-written filter, a
// stopped task or any other command is left alone — rewriting what the human
// ran would change the meaning of the check without saying so.
func (m Model) chatFailedTestRun() (string, []string) {
	if !m.cfg.AI.SelfCheckTests || m.runSnap.Running || m.runSnap.Stopped || m.runSnap.Exit == 0 {
		return "", nil
	}
	command := strings.TrimSpace(m.runSnap.Task.Command)
	if !strings.HasPrefix(command, "go test") {
		return "", nil
	}
	failed := m.runSnap.Tests.FailedTests()
	if len(failed) == 0 {
		return "", nil
	}
	// The same narrowness CheckTests applies: a hand-written -run is a
	// decision, not something the self-check may rewrite.
	if _, ok := run.RerunFailed(command, failed); !ok {
		return "", nil
	}
	return command, failed
}

// cancelChatVerify stops an in-flight self-check. The generation guard would
// drop its reply anyway; this stops the go process instead of leaving it to
// time out, and clears the busy flag the chat is holding.
func (m *Model) cancelChatVerify() {
	if m.chatVerifyCancel != nil {
		m.chatVerifyCancel()
		m.chatVerifyCancel = nil
	}
	m.chatVerifyBusy = false
}

// applyChatVerify folds one check into the turn. Clean: review opens. Errors
// with a correction left: the proposal and its tool results are committed, the
// errors go to the model as a system message, and a fresh tool turn starts.
// Errors with no correction left: the same message joins the transcript and
// review opens with the errors in front of the human.
func (m *Model) applyChatVerify(msg chatVerifyMsg) tea.Cmd {
	if !m.chatVerifyBusy || msg.gen != m.chatGen {
		return nil
	}
	m.chatVerifyBusy = false
	m.chatBusy = false
	if m.chatVerifyCancel != nil {
		m.chatVerifyCancel()
		m.chatVerifyCancel = nil
	}

	rep := msg.report
	if len(rep.Diagnostics) > 0 {
		if m.chatSelfChecks < maxChatSelfCheckRetries {
			m.chatSelfChecks++
			m.commitChatPending(ai.Message{Role: chatRoleCheck, Content: m.chatVerifyText(rep, true)})
			m.msg = fmt.Sprintf(m.t("chat.self_check_failed"), len(rep.Diagnostics))
			return m.nextChatToolTurn()
		}
		// The budget is spent: the report joins the pending tool results, so it
		// is committed with the round when the review is decided. The diff is
		// still the human's to judge, and the first error is on the status row
		// while they judge it.
		m.chatPendingResults = append(m.chatPendingResults, ai.Message{Role: chatRoleCheck, Content: m.chatVerifyText(rep, false)})
		m.msg = fmt.Sprintf(m.t("chat.self_check_gave_up"), len(rep.Diagnostics))
		d := rep.Diagnostics[0]
		m.msg += fmt.Sprintf(" — %s:%d: %s", shortenPath(m.baseDir(), d.Path), d.Line, d.Message)
		m.rebuildChatRows()
		m.startChatReview()
		return nil
	}

	if rep.Note != "" {
		m.msg = fmt.Sprintf(m.t("chat.self_check_skipped"), rep.Note)
	} else {
		m.msg = m.t("chat.self_check_ok")
	}
	m.startChatReview()
	return nil
}

// chatVerifyText is the message the model reads and the human sees: the
// proposal's own paths and positions, then the one instruction that turns a
// compile error into a corrected proposal rather than an apology. With retry
// false the report is a record after the correction budget, not an order: the
// human has already seen the diff, and the model learns what they saw.
func (m *Model) chatVerifyText(rep verify.Report, retry bool) string {
	var b strings.Builder
	b.WriteString("Self-check found errors in the proposal.\n")
	for _, d := range rep.Diagnostics {
		fmt.Fprintf(&b, "%s:%d:%d: %s\n", shortenPath(m.baseDir(), d.Path), d.Line, d.Col, d.Message)
	}
	if rep.Truncated {
		b.WriteString("(further errors were truncated)\n")
	}
	if rep.Note != "" {
		b.WriteString("Note: " + rep.Note + "\n")
	}
	b.WriteString("\n")
	if retry {
		b.WriteString("Fix these errors and send the corrected files again with EDIT or REPLACE — ")
		b.WriteString("every file the task changes, not only the ones named above. ")
		b.WriteString("Do not explain the errors back to the user; correct the proposal.")
	} else {
		b.WriteString("The diff was shown to the human with these errors.")
	}
	return b.String()
}
