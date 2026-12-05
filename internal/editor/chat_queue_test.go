package editor

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/ai"
)

// TestChatQueueDrainsInOrder: a follow-up typed while a turn is streaming is
// parked, and the end of the turn starts it by itself — first in, first out.
func TestChatQueueDrainsInOrder(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatModel = "test-model"
	m.ai = &fakeProvider{}
	m.chatBusy = true

	m.chatIn = []rune("first")
	m.handleChat(keyPair(tea.KeyPressMsg{Code: tea.KeyEnter}))
	m.chatIn = []rune("second")
	m.handleChat(keyPair(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if got := strings.Join(m.chatQueue, "|"); got != "first|second" {
		t.Fatalf("queue = %q, want first|second", got)
	}

	// The stream ends without tool calls: the head of the queue becomes the
	// next user message, and the turn is streaming again.
	nm, cmd := m.Update(ChatOutputMsg{Done: true, Gen: m.chatGen})
	m = nm.(Model)
	if cmd == nil {
		t.Fatal("a queued message must start the next turn on Done")
	}
	if !m.chatBusy {
		t.Fatal("the queued turn must be streaming")
	}
	if len(m.chatQueue) != 1 || m.chatQueue[0] != "second" {
		t.Fatalf("queue after drain = %v, want [second]", m.chatQueue)
	}
	last := m.chatMsgs[len(m.chatMsgs)-1]
	if last.Role != "user" || last.Content != "first" {
		t.Fatalf("last message = %+v, want the queued prompt", last)
	}
}

// TestChatStopDropsTheQueue: Esc means "not this", so the follow-ups that were
// meant to build on the stopped answer are dropped instead of sent.
func TestChatStopDropsTheQueue(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatBusy = true
	m.chatQueue = []string{"a", "b"}

	m.chatStop()
	if len(m.chatQueue) != 0 {
		t.Fatalf("queue after stop = %v, want empty", m.chatQueue)
	}
	if !strings.Contains(m.msg, "2") {
		t.Fatalf("status %q must say how many queued messages were dropped", m.msg)
	}
}

// TestChatQueueCap: the cap keeps a stuck key from building a transcript, and
// the text that did not fit stays in the input rather than being lost.
func TestChatQueueCap(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatBusy = true
	m.chatQueue = make([]string, chatQueueMax)

	m.chatIn = []rune("one more")
	m.handleChat(keyPair(tea.KeyPressMsg{Code: tea.KeyEnter}))
	if len(m.chatQueue) != chatQueueMax {
		t.Fatalf("queue length = %d, want the cap %d", len(m.chatQueue), chatQueueMax)
	}
	if string(m.chatIn) != "one more" {
		t.Fatalf("input = %q, want the text kept when the queue is full", string(m.chatIn))
	}
	if !strings.Contains(m.msg, "full") {
		t.Fatalf("status %q must explain the full queue", m.msg)
	}
}

// TestChatQueueBadgeInHeader: the panel header says how many messages are
// waiting, so a queued follow-up is visible without opening anything.
func TestChatQueueBadgeInHeader(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatBusy = true
	m.chatQueue = []string{"a", "b"}
	if got := m.View().Content; !strings.Contains(got, "2 queued") && !strings.Contains(got, "2 "+m.t("chat.queued_short")) {
		t.Fatalf("header must show the queue length, got:\n%s", got)
	}
}

// TestChatErrorKeepsTheQueue: a failed turn drops nothing — the parked
// messages are still there and Enter sends the first one.
func TestChatErrorKeepsTheQueue(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatModel = "test-model"
	m.chatBusy = true
	m.chatQueue = []string{"try again"}

	nm, _ := m.Update(ChatOutputMsg{Err: errors.New("stream failed"), Gen: m.chatGen})
	m = nm.(Model)
	if len(m.chatQueue) != 1 {
		t.Fatalf("queue after a failed turn = %v, want it kept", m.chatQueue)
	}
	if m.chatBusy {
		t.Fatal("a failed turn must release the stream state")
	}
}

// TestChatQueueKeepsTheReplyBeforeTheNextPrompt: the queued message is a new
// turn, so the answer that just finished must sit *above* it in the transcript —
// an ordering bug here reads as the model ignoring the previous question.
func TestChatQueueKeepsTheReplyBeforeTheNextPrompt(t *testing.T) {
	m := newChatModel()
	m.toggleChat()
	m.chatModel = "test-model"
	m.ai = &fakeProvider{}
	m.chatMsgs = []ai.Message{{Role: "user", Content: "hi"}}
	m.chatReply = "hello"
	m.chatBusy = true
	m.chatQueue = []string{"next"}

	nm, _ := m.Update(ChatOutputMsg{Done: true, Gen: m.chatGen})
	m = nm.(Model)
	want := []struct{ role, content string }{{"user", "hi"}, {"assistant", "hello"}, {"user", "next"}}
	if len(m.chatMsgs) != len(want) {
		t.Fatalf("transcript = %+v", m.chatMsgs)
	}
	for i, w := range want {
		if m.chatMsgs[i].Role != w.role || m.chatMsgs[i].Content != w.content {
			t.Fatalf("message %d = %+v, want %s %q", i, m.chatMsgs[i], w.role, w.content)
		}
	}
}

// TestNewThreadDropsTheQueue: a queued message belongs to the conversation it
// was typed in; resetting that conversation must not send it into the next one.
func TestNewThreadDropsTheQueue(t *testing.T) {
	m := newChatModel()
	m.chatQueue = []string{"belongs to the old thread"}
	m.resetChatConversation()
	if len(m.chatQueue) != 0 {
		t.Fatalf("queue after reset = %v, want empty", m.chatQueue)
	}
}
