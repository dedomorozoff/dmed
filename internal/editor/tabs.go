package editor

import (
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/buffer"
	"dmed/internal/tableview"
)

// closeFileViewers leaves whichever full-screen file viewer is open, so a
// file opened from the tree, finder or palette is not covered by the viewer
// of the file it replaces. Each viewer tears down its own reader, session or
// database handle; the status line is kept because the caller announces the
// file it is about to open.
func (m *Model) closeFileViewers() {
	if !m.diffViewOpen && !m.logOpen && !m.sqlOpen && !m.tblOpen && !(m.hexOpen && !m.agentReviewMode) {
		return
	}
	keepMsg := m.msg
	if m.diffViewOpen {
		m.closeDiffView()
	}
	if m.logOpen {
		m.closeLog()
	}
	if m.sqlOpen {
		m.closeSQLite()
	}
	if m.tblOpen {
		m.closeTable()
	}
	if m.hexOpen && !m.agentReviewMode {
		m.closeHex()
	}
	m.msg = keepMsg
}

// viewerTab gives a file opened in a full-screen viewer a real tab. The
// buffer stays empty: the viewer paints the file, but the tab is how a human
// finds it again, closes it, cycles back to it and sees it in a restored
// session. A tab with the same path is focused instead of duplicated, and the
// kind records which viewer paints it so returning reopens that viewer rather
// than whichever one the extension happens to suggest.
func (m *Model) viewerTab(path string, kind viewerKind) {
	for i := range m.tabs {
		if m.tabs[i].path == path {
			m.tabs[i].viewer = kind
			m.openingViewerTab = true
			m.setActiveTab(i)
			m.openingViewerTab = false
			return
		}
	}
	m.tabs = append(m.tabs, tab{path: path, buf: buffer.New(), lineEnding: "lf", encoding: "utf-8", viewer: kind})
	if len(m.panes) > 0 {
		m.openingViewerTab = true
		m.setActiveTab(len(m.tabs) - 1)
		m.openingViewerTab = false
	}
}

// syncViewerToActiveTab keeps the full-screen viewers honest about which file
// the editor is showing. A viewer is closed when the active tab moves to a
// different path and reopened when the tab comes back; a message a close
// helper wants to print is suppressed, because a focus change is not an event
// the human asked to be told about. It returns the command a reopened log
// session needs to wake on new rows, so callers that can return a command do.
func (m *Model) syncViewerToActiveTab() tea.Cmd {
	if m.openingViewerTab {
		return nil
	}
	path := ""
	kind := viewerNone
	if t := m.cur(); t != nil {
		path, kind = t.path, t.viewer
	}
	keep := m.msg
	defer func() { m.msg = keep }()

	if m.diffViewOpen && m.diffPath != "" && m.diffPath != path {
		m.closeDiffView()
	}
	if m.logOpen && m.logKind == logSourceFile && m.logPath != path {
		m.closeLog()
	}
	if m.sqlOpen && m.sqlPath != path {
		m.closeSQLite()
	}
	if m.tblOpen && m.tblPath != path {
		m.closeTable()
	}
	if m.hexOpen && !m.agentReviewMode && m.hexPath != path {
		m.closeHex()
	}
	if path == "" || m.diffViewOpen || m.logOpen || m.sqlOpen || m.tblOpen || m.hexOpen {
		return nil
	}
	// The tab is back: reopen the viewer it was opened with. A failed attempt
	// is silent, so a file that stopped being a table just shows its empty tab
	// instead of a status line nobody asked for.
	switch kind {
	case viewerTable:
		_ = m.tryOpenTable(path)
	case viewerSQLite:
		_ = m.tryOpenSQLite(path)
	case viewerHex:
		_ = m.tryOpenHex(path)
	case viewerLog:
		m.logKind = logSourceFile
		m.logPath = path
		m.logFollow = false
		m.logInput = logInputNone
		m.logErr = ""
		return m.startLogSession()
	}
	return nil
}

func (m *Model) openPath(rawPath string) {
	path := normalizePath(m.baseDir(), rawPath)
	m.closeFileViewers()
	// A table dump opens as a paged grid before anything reads it as text.
	// The extension is only the cheap question; tableview.Open is the real one
	// and a failure falls through to the ordinary text tab with the reason
	// left on the status line.
	if _, ok := tableview.Detect(path); ok {
		if err := m.tryOpenTable(path); err == nil {
			m.viewerTab(path, viewerTable)
			m.msg = m.t("msg.table_opened", filepath.Base(path))
			return
		} else if _, statErr := os.Stat(path); statErr == nil {
			m.msg = m.t("msg.table_failed", err.Error())
		}
	}
	// Refuse to load obvious binary/non-text files as text buffers: rendering
	// them as text corrupts the UI. Images and SQLite files have their own
	// dedicated open paths below.
	if !looksLikeImage(path) && !sqlitePathCandidate(path) {
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			ok, textErr := plausibleText(path)
			if textErr != nil {
				// An unreadable file is not a binary: say why it could not be
				// opened instead of sending the human to the hex grid.
				m.msg = m.t("msg.open_failed", textErr.Error())
				return
			}
			if !ok {
				// A blob is not "unsupported" any more: the byte grid is the
				// honest way to look at it. ReadAt keeps that cheap even for
				// a file far larger than memory.
				if hexErr := m.tryOpenHex(path); hexErr == nil {
					m.viewerTab(path, viewerHex)
					m.msg = m.t("msg.hex_opened", filepath.Base(path))
					return
				}
				m.msg = "binary file not supported"
				return
			}
		}
	}
	if sqlitePathCandidate(path) {
		if err := m.tryOpenSQLite(path); err == nil {
			m.viewerTab(path, viewerSQLite)
			m.msg = m.t("msg.sqlite_opened", filepath.Base(path))
			return
		}
		// Not (readable as) SQLite: fall through to the plain text open.
	}
	data, err := os.ReadFile(path)
	t := tab{path: path, buf: buffer.New(), lineEnding: "lf", encoding: "utf-8"}
	if err != nil {
		if os.IsNotExist(err) {
			m.msg = m.t("msg.new_file", path)
		} else {
			m.msg = m.t("msg.open_failed", err.Error())
		}
	} else {
		le, enc := detectFileInfo(data)
		t.lineEnding = le
		t.encoding = enc
		// A picture is opened as a picture, and only if the decoder agrees: a
		// .png that is not one falls through to the text view below with the
		// reason in the status line, because a tab full of mojibake and no
		// explanation is worse than either. The extension is the cheap first
		// question and the bytes are the real one, so a picture named without
		// a suffix still opens as text — attempting a decode on every file the
		// editor opens is the wrong question to ask of a log.
		if looksLikeImage(path) {
			if v, err2 := loadImage(data); err2 == nil {
				t.img = v
			} else {
				m.msg = m.t("msg.image_failed", err2.Error())
			}
		}
		if t.img == nil {
			t.buf = buffer.Load(normalizePaste(string(data)))
		}
	}
	if m.watcher != nil && path != "" {
		if err := m.watcher.Watch(path); err != nil {
			// Watching is best-effort, but say so: a silent failure here looks
			// exactly like "external changes are not detected".
			m.msg = m.t("msg.watch_failed", path, err.Error())
		}
	}
	m.tabs = append(m.tabs, t)
	// Only set active tab if panes are already initialized
	if len(m.panes) > 0 {
		m.setActiveTab(len(m.tabs) - 1)
	}
	if m.plugins != nil {
		m.plugins.Emit(m, "file_open")
	}
	// Hint when this file's language needs an LSP server that isn't installed.
	// A picture asks no LSP questions: the buffer behind it is empty by design.
	if err == nil && t.img == nil {
		if hint := m.lspMissingHintFor(t.path); hint != "" {
			m.msg = m.t("msg.lsp_missing", hint)
		}
		// Last on purpose: a file nobody can merge yet is more urgent than a
		// language server that is not installed, and this line is the only way
		// someone who merged in the built-in terminal learns the editor resolves
		// the markers.
		if hint := m.mergeConflictHint(t.buf); hint != "" {
			m.msg = hint
		}
	}
}

func (m *Model) switchTab(d int) tea.Cmd {
	n := len(m.tabs)
	if n == 0 {
		return nil
	}
	idx := m.activeTabIndex()
	return m.setActiveTab(((idx+d)%n + n) % n)
}

func (m *Model) jumpTab(n int) tea.Cmd {
	return m.setActiveTab(n)
}

// recency is the order the MRU chord cycles: the tab this pane shows, then the
// tabs it moved off (most recent first), then the tabs it never focused, in tab
// order. Derived when a walk starts, so a file opened since the last real focus
// change joins the cycle and an index that no longer names a tab is never
// reached.
func (m *Model) recency() []int {
	c := m.curPane()
	out := make([]int, 0, len(m.tabs))
	seen := make([]bool, len(m.tabs))
	add := func(i int) {
		if i >= 0 && i < len(m.tabs) && !seen[i] {
			seen[i] = true
			out = append(out, i)
		}
	}
	add(c.tabIdx)
	for _, v := range c.recent {
		add(v)
	}
	for i := range m.tabs {
		add(i)
	}
	return out
}

// mruTab cycles this pane's tabs by recency: one step per press, wrapping back
// through the tab the walk started on, so holding the chord walks the list.
//
// The order is frozen for the duration of the walk and the walk records nothing
// (setPaneTabQuiet). Either rule alone would break the cycle: the live order
// always starts with the tab the pane shows, so re-deriving it between presses
// would put the tab just left second and send the next press back to it, and
// recording each step would reorder the history the same way. A focus change by
// any other route is a real one, so it ends the walk and starts from the front.
func (m *Model) mruTab() tea.Cmd {
	c := m.curPane()
	list := c.recentWalk
	if list == nil {
		list = m.recency()
		c.recentIdx = 0
	}
	if len(list) < 2 {
		m.msg = m.t("msg.mru_none")
		return nil
	}
	c.recentIdx = (c.recentIdx + 1) % len(list)
	c.recentWalk = list
	cmd := m.setPaneTabQuiet(list[c.recentIdx])
	m.msg = ""
	return cmd
}

func (m *Model) closeTab() tea.Cmd {
	return m.closeTabAt(m.activeTabIndex())
}

// closeTabAt closes the tab at the given index (used by middle-click on the
// tab bar, which targets a specific tab rather than the active one).
func (m *Model) closeTabAt(idx int) tea.Cmd {
	if len(m.tabs) == 1 {
		return m.requestQuit()
	}
	if idx < 0 || idx >= len(m.tabs) {
		return nil
	}
	if m.layout != splitNone {
		// Closing a tab in a split also collapses the split.
		other := 1 - m.activePane
		m.panes = []pane{m.panes[other]}
		m.activePane = 0
		m.layout = splitNone
	}
	m.tabs = append(m.tabs[:idx], m.tabs[idx+1:]...)
	m.fixPaneTabsAfterClose(idx)
	return m.syncViewerToActiveTab()
}

func (m *Model) focusOrOpen(rawPath string) tea.Cmd {
	path := normalizePath(m.baseDir(), rawPath)
	m.closeFileViewers()
	for i := range m.tabs {
		if m.tabs[i].path == path {
			return m.setActiveTab(i)
		}
	}
	m.openPath(path)
	return nil
}

func (m Model) hasDirty() bool {
	for _, t := range m.tabs {
		if t.buf.Dirty() {
			return true
		}
	}
	return false
}

func (m *Model) handleQuitConfirm(s string, msg tea.KeyPressMsg) tea.Cmd {
	// keyOf names the physical key, so the y/n answer works in any keyboard
	// layout (н/т are the Y/N keys on ЙЦУКЕН).
	switch m.paneCmd("quit-confirm", s) {
	case "quit-confirm.close":
		m.quitConfirm = false
		m.pendingQuit = false
		m.quitTab = false
	case "quit-confirm.accept":
		t := m.cur()
		if t.path == "" {
			m.pendingQuit = true
			m.quitConfirm = false
			m.startSavePrompt()
			return nil
		}
		closeOnly := m.quitTab
		cmd := m.saveActive()
		if len(m.formatSavePaths) > 0 || m.hasPendingSudo() {
			// [editor] format_on_save or a root-owned save: the bytes are not
			// on disk yet, so the quit waits for the formatter/helper with
			// everything it owes remembered.
			m.deferQuit = !closeOnly
			m.deferCloseTab = closeOnly
			m.deferClosePath = t.path
			m.quitConfirm = false
			m.pendingQuit = false
			m.quitTab = false
			return cmd
		}
		if t.buf.Dirty() {
			m.quitConfirm = false
			m.pendingQuit = false
			m.quitTab = false
			m.msg = m.t("msg.save_failed_gen")
			return nil
		}
		m.quitConfirm = false
		m.pendingQuit = false
		m.quitTab = false
		if closeOnly {
			// Just close the tab after saving
			cmd := m.closeTab()
			if cmd == nil {
				return nil
			}
			m.shutdown()
			return cmd
		}
		m.shutdown()
		return tea.Quit
	case "quit-confirm.decline":
		closeOnly := m.quitTab
		m.quitConfirm = false
		m.pendingQuit = false
		m.quitTab = false
		if closeOnly {
			// Close the tab without saving
			cmd := m.closeTab()
			if cmd == nil {
				return nil
			}
			m.shutdown()
			return cmd
		}
		m.shutdown()
		return tea.Quit
	}
	return nil
}

func (m *Model) requestQuit() tea.Cmd {
	if m.hasDirty() {
		m.quitConfirm = true
		return nil
	}
	m.shutdown()
	return tea.Quit
}

// shutdown stops background processes and persists the session.
func (m *Model) shutdown() {
	m.cancelChat()
	m.killTerminal()
	m.stopRunOnExit()
	m.stopLogOnExit()
	if m.agentCancel != nil {
		m.agentCancel()
		m.agentCancel = nil
	}
	// In-flight tasks are written as cancelled-interrupted, then the panel
	// finds them there next session. Unconditional: the signature may lag a
	// progress-heavy last minute, and a lost review is the point of this file.
	m.forceSaveAgentStore()
	if m.watcher != nil {
		_ = m.watcher.Close()
	}
	if m.lspClient != nil {
		m.lspClient.Close()
	}
	if m.dapClient != nil {
		m.dapClient.Close()
	}
	m.mcpMgr.Close()
	m.saveSession()
}

// closeActiveTab closes the tab of the active pane; closing the last tab
// quits (with a save confirmation when the buffer is dirty).
func (m *Model) closeActiveTab() tea.Cmd {
	t := m.cur()
	if t == nil {
		return nil
	}

	// If this is the last tab, quit (with save prompt if dirty)
	if len(m.tabs) == 1 {
		if t.buf.Dirty() {
			m.quitConfirm = true
			m.pendingQuit = true
			m.quitTab = false // This is a quit, not a tab close
			return nil
		}
		m.shutdown()
		return tea.Quit
	}

	// Multiple tabs: check if the tab being closed is dirty
	if t.buf.Dirty() {
		m.quitTab = true
		m.pendingQuit = true
		m.quitConfirm = true
		return nil
	}

	// Tab is clean, just close it
	cmd := m.closeTab()
	if cmd == nil {
		return nil
	}
	m.shutdown()
	return cmd
}

// saveActive saves the active tab, running the language server's formatter
// first when [editor] format_on_save is on. The write waits for the formatter
// answer because a file written before the edits land would hold bytes the
// human never saw — and formatting afterwards would make Ctrl+S non-atomic.
// The returned command delivers that answer; with formatting off it is nil and
// the file is on disk when this returns.
func (m *Model) saveActive() tea.Cmd {
	t := m.cur()
	if t.path == "" {
		m.msg = m.t("msg.cannot_save")
		return nil
	}
	if m.cfg.Editor.FormatOnSave && t.buf.Dirty() {
		if cmd, ok := m.lspFormatRequest(t); ok {
			if m.formatSavePaths == nil {
				m.formatSavePaths = make(map[string]bool)
			}
			m.formatSavePaths[t.path] = true
			m.msg = m.t("msg.saving_formatted")
			return cmd
		}
	}
	m.saveTab(t)
	return nil
}

// saveTab writes one tab's bytes and marks it saved. A root-owned file runs
// through writeSaveText: passwordless sudo saves at once, otherwise the
// masked prompt opens and the tab stays dirty until the helper answers.
func (m *Model) saveTab(t *tab) {
	text := m.textForDisk(t)
	out := m.writeSaveText(t.path, text)
	switch out {
	case saveOK, saveOKSudo:
		t.buf.MarkSaved()
		if out == saveOKSudo {
			m.msg = m.t("msg.saved_sudo")
		} else {
			m.msg = m.t("msg.saved")
		}
		if m.plugins != nil {
			m.plugins.Emit(m, "save")
		}
	}
}

// finishFormatSave writes the tab the deferred save was waiting on, then runs
// the quit the human had already confirmed before the formatter answered. The
// tab is looked up by path: the reply can land after the human switched tabs,
// and writing through a stale pointer would save the wrong buffer — or another
// file's formatter answer would finish this save before its own edits arrived.
func (m *Model) finishFormatSave(path string) tea.Cmd {
	if !m.formatSavePaths[path] {
		return nil
	}
	delete(m.formatSavePaths, path)
	if path == "" {
		return nil
	}
	for i := range m.tabs {
		if m.tabs[i].path == path {
			m.saveTab(&m.tabs[i])
			break
		}
	}
	return m.runDeferredQuit()
}

// runDeferredQuit finishes a quit-confirm answer whose save was waiting on the
// formatter. It waits for every pending save to land first: quitting with a
// write still in flight loses exactly the edit the human just agreed to save.
// Without a deferred answer it does nothing.
func (m *Model) runDeferredQuit() tea.Cmd {
	if len(m.formatSavePaths) > 0 || m.hasPendingSudo() {
		return nil
	}
	quit, closeTab, path := m.deferQuit, m.deferCloseTab, m.deferClosePath
	m.deferQuit, m.deferCloseTab, m.deferClosePath = false, false, ""
	if closeTab {
		if idx := m.tabIndexByPath(path); idx >= 0 {
			m.setActiveTab(idx)
		}
		cmd := m.closeTab()
		if cmd == nil {
			return nil
		}
		m.shutdown()
		return cmd
	}
	if quit {
		m.shutdown()
		return tea.Quit
	}
	return nil
}

// tabIndexByPath finds an open tab by path, or -1.
func (m *Model) tabIndexByPath(path string) int {
	for i := range m.tabs {
		if m.tabs[i].path == path {
			return i
		}
	}
	return -1
}
