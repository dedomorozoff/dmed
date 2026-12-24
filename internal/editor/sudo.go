package editor

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/elevate"
)

// sudoSaveState is the save waiting on root: the path, the bytes the file
// held when the editor opened it (for the helper's stale check), and the
// exact text to write. It is kept while the password prompt is open and
// while the helper runs, so a retry writes the same snapshot.
type sudoSaveState struct {
	path       string
	orig       []byte
	origExists bool
	text       string
}

// sudoSaveMsg is the reply of the asynchronous privileged write.
type sudoSaveMsg struct {
	path string
	text string
	err  error
}

type saveOutcome int

const (
	saveOK saveOutcome = iota
	saveOKSudo
	savePending
	saveFailed
)

// writeSaveText writes text to path. A permission error is not the end of
// the save: dmed tries passwordless sudo (NOPASSWD or a cached credential)
// synchronously, and if sudo needs a password it arms the masked prompt so
// the human's next Enter runs the helper in a tea.Cmd. Other errors leave the
// status message set and return saveFailed.
func (m *Model) writeSaveText(path, text string) saveOutcome {
	write := m.writeFile
	if write == nil {
		write = os.WriteFile
	}
	err := write(path, []byte(text), 0o644)
	if err == nil {
		return saveOK
	}
	if !errors.Is(err, fs.ErrPermission) {
		m.msg = m.t("msg.save_failed", err.Error())
		return saveFailed
	}
	orig, origExists := []byte(nil), false
	if b, rerr := os.ReadFile(path); rerr == nil {
		orig, origExists = b, true
	} else if !os.IsNotExist(rerr) {
		m.msg = m.t("msg.save_failed", rerr.Error())
		return saveFailed
	}
	save := m.elevatedSave
	if save == nil {
		save = elevate.Save
	}
	if err := save(path, orig, origExists, []byte(text), ""); err != nil {
		if errors.Is(err, elevate.ErrPasswordRequired) {
			m.pendingSudo = &sudoSaveState{path: path, orig: orig, origExists: origExists, text: text}
			m.sudoOpen = true
			m.sudoBusy = false
			m.sudoIn = nil
			m.msg = ""
			return savePending
		}
		m.msg = m.t("msg.save_failed", err.Error())
		return saveFailed
	}
	return saveOKSudo
}

func (m *Model) hasPendingSudo() bool { return m.pendingSudo != nil }

func (m *Model) clearDeferredQuit() {
	m.deferQuit, m.deferCloseTab, m.deferClosePath = false, false, ""
}

// handleSudoPrompt reads the masked password field. The password is kept in
// the model only until Enter turns it into the helper command; it is never
// rendered and never written to a message.
func (m *Model) handleSudoPrompt(s string, msg tea.KeyPressMsg) tea.Cmd {
	if m.sudoBusy {
		return nil
	}
	switch m.paneCmd("sudo-prompt", s) {
	case "sudo-prompt.close":
		m.sudoOpen = false
		m.sudoIn = nil
		m.pendingSudo = nil
		m.pendingQuit = false
		m.clearDeferredQuit()
		m.msg = m.t("msg.sudo_cancelled")
	case "sudo-prompt.run":
		st := m.pendingSudo
		if st == nil {
			m.sudoOpen = false
			m.sudoIn = nil
			return nil
		}
		pass := string(m.sudoIn)
		m.sudoIn = nil
		m.sudoOpen = false
		m.sudoBusy = true
		save := m.elevatedSave
		if save == nil {
			save = elevate.Save
		}
		path, text := st.path, st.text
		orig, origExists := st.orig, st.origExists
		return func() tea.Msg {
			err := save(path, orig, origExists, []byte(text), pass)
			return sudoSaveMsg{path: path, text: text, err: err}
		}
	case "sudo-prompt.erase":
		if n := len(m.sudoIn); n > 0 {
			m.sudoIn = m.sudoIn[:n-1]
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			m.sudoIn = append(m.sudoIn, []rune(msg.Text)...)
		}
	}
	return nil
}

// handleSudoSaveMsg finishes the async helper run. A wrong password re-arms
// the prompt (the human may retry); any other failure drops the pending save
// and reports the helper's reason; success marks the tab saved and then
// finishes a quit that was waiting on it.
func (m *Model) handleSudoSaveMsg(msg sudoSaveMsg) tea.Cmd {
	m.sudoBusy = false
	m.sudoIn = nil
	if msg.err != nil {
		if elevate.IsAuthError(msg.err) {
			m.sudoOpen = true
			m.msg = m.t("msg.save_failed", msg.err.Error())
			return nil
		}
		m.pendingSudo = nil
		m.pendingQuit = false
		m.clearDeferredQuit()
		m.msg = m.t("msg.save_failed", msg.err.Error())
		return nil
	}
	m.pendingSudo = nil
	if i := m.tabIndexByPath(msg.path); i >= 0 {
		m.tabs[i].buf.MarkSaved()
	}
	m.msg = m.t("msg.saved_sudo")
	if m.plugins != nil {
		m.plugins.Emit(m, "save")
	}
	if m.pendingQuit {
		m.pendingQuit = false
		m.shutdown()
		return tea.Quit
	}
	return m.runDeferredQuit()
}

// sudoLine paints the masked password field, or the in-flight notice while
// the helper runs.
func (m Model) sudoLine() string {
	var line string
	if m.sudoBusy {
		line = statusHiStyle.Render(m.t("msg.sudo_saving"))
	} else if m.pendingSudo != nil {
		label := m.t("prompt.sudo_password", m.pendingSudo.path)
		line = statusHiStyle.Render(label) +
			statusStyle.Render(strings.Repeat("*", len(m.sudoIn))) +
			cursorStyle.Render(" ")
	}
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}
