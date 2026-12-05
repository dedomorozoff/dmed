package editor

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
)

// TestChatTurnErrorLandsInTranscript: a failed turn is history, not a status
// field. The next send must not wipe it, the panel keeps it as an [error] row,
// and the model never sees it (the wire copy drops the row).
func TestChatTurnErrorLandsInTranscript(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatModel = "test-model"
	m.ai = &fakeProvider{}
	m.chatBusy = true
	m.chatMsgs = []ai.Message{{Role: "user", Content: "hi"}}

	nm, _ := m.Update(ChatOutputMsg{Err: errors.New("timeout awaiting response headers"), Gen: m.chatGen})
	m = nm.(Model)
	last := m.chatMsgs[len(m.chatMsgs)-1]
	if last.Role != chatRoleError || !strings.Contains(last.Content, "timeout") {
		t.Fatalf("last message = %+v, want an error row", last)
	}
	if m.chatErr != "" {
		t.Fatalf("chatErr = %q; the failure now lives in the transcript", m.chatErr)
	}

	// Sending the next prompt keeps it.
	m.chatIn = []rune("try again")
	m.chatSubmit()
	if !strings.Contains(m.chatMsgs[1].Content, "timeout") {
		t.Fatalf("the error row must survive the next send: %+v", m.chatMsgs)
	}

	// The panel paints it red, the provider never gets it.
	found := false
	for _, row := range m.chatPanel(20) {
		if strings.Contains(stripANSI(row), "[error]") {
			found = true
		}
	}
	if !found {
		t.Fatal("panel must show the failed turn")
	}
	for _, msg := range m.trimChatHistory() {
		if msg.Role == chatRoleError {
			t.Fatalf("an error row reached the wire history: %+v", msg)
		}
	}
}

// TestChatSubmitJoinsTheWaitingQueue: a message typed while a queue is parked
// (a failed turn left it) goes behind what is already waiting instead of
// jumping the line.
func TestChatSubmitJoinsTheWaitingQueue(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatModel = "test-model"
	m.ai = &fakeProvider{}
	m.chatQueue = []string{"first"}

	m.chatIn = []rune("second")
	if cmd := m.chatSubmit(); cmd == nil {
		t.Fatal("idle with a parked queue: the head must be sent")
	}
	if len(m.chatQueue) != 1 || m.chatQueue[0] != "second" {
		t.Fatalf("queue = %v, want [second]", m.chatQueue)
	}
	last := m.chatMsgs[len(m.chatMsgs)-1]
	if last.Role != "user" || last.Content != "first" {
		t.Fatalf("sent message = %+v, want the waiting head", last)
	}
}

// TestChatEscDropsParkedQueue: Esc on an idle panel with a queue behind it
// throws the queue away (and says so) instead of closing the panel and hiding
// the problem.
func TestChatEscDropsParkedQueue(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatQueue = []string{"a", "b"}

	m.handleChat(keyPair(tea.KeyPressMsg{Code: tea.KeyEscape}))
	if len(m.chatQueue) != 0 {
		t.Fatalf("queue = %v, want empty", m.chatQueue)
	}
	if !m.chatOpen {
		t.Fatal("the panel must stay open after dropping the queue")
	}
	if !strings.Contains(m.msg, "2") {
		t.Fatalf("status = %q, want the dropped count", m.msg)
	}

	// A second Esc has nothing left to drop, so it closes as usual.
	m.handleChat(keyPair(tea.KeyPressMsg{Code: tea.KeyEscape}))
	if m.chatOpen {
		t.Fatal("Esc with an empty queue must close the panel")
	}
}

// TestDapErrorShownInPanel: an adapter that will not start explains itself in
// the panel, not only in a truncated status line.
func TestDapErrorShownInPanel(t *testing.T) {
	m := New()
	m.width = 120
	m.height = 30
	m.dapOpen = true
	m.dapErrText = "debug: [debug] still points at Delve, which cannot debug C/C++"

	panel := stripANSI(strings.Join(m.debugPanel(), "\n"))
	if !strings.Contains(panel, "cannot debug C/C++") {
		t.Fatalf("panel must carry the start failure, got:\n%s", panel)
	}

	// A stop retires it.
	m.stopDebugging()
	if m.dapErrText != "" {
		t.Fatalf("dapErrText = %q, want cleared by stop", m.dapErrText)
	}
}
