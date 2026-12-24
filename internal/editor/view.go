package editor

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/buffer"
	"dmed/internal/config"
	"dmed/internal/i18n"
	"dmed/internal/lsp"
	"dmed/internal/syntax"
	"dmed/internal/vcs"
)

var (
	gutterStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	curGutterStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("255")).Bold(true)
	cursorStyle       = lipgloss.NewStyle().Reverse(true)
	statusStyle       = lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("250"))
	statusHiStyle     = lipgloss.NewStyle().Background(lipgloss.Color("61")).Foreground(lipgloss.Color("255")).Bold(true)
	activeStyle       = lipgloss.NewStyle().Background(lipgloss.Color("61")).Foreground(lipgloss.Color("255")).Bold(true)
	langStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	hintStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	activePaneStyle   = lipgloss.NewStyle().Background(lipgloss.Color("235"))
	matchStyle        = lipgloss.NewStyle().Background(lipgloss.Color("214")).Foreground(lipgloss.Color("0"))
	curMatchStyle     = lipgloss.NewStyle().Background(lipgloss.Color("226")).Foreground(lipgloss.Color("0")).Bold(true)
	gitAddStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	gitModStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	railSectionStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Bold(true)
	gitDelStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	diagErrStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	diagWarnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	diagInfoStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("111"))
	bpStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("196")).Bold(true)
	bpDimStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("244"))
	bmStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("220")).Bold(true)
	stopStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	dapLineStyle      = lipgloss.NewStyle().Background(lipgloss.Color("236"))
	okTestStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	errTestStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	diffAddBg         = lipgloss.NewStyle().Background(lipgloss.Color("22"))
	diffDelBg         = lipgloss.NewStyle().Background(lipgloss.Color("52"))
	diffModBg         = lipgloss.NewStyle().Background(lipgloss.Color("58"))
	selectionStyle    = lipgloss.NewStyle().Background(lipgloss.Color("60")).Foreground(lipgloss.Color("255"))
	ghostStyle        = lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("243"))
	blameStyle        = lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("244"))
	foldStyle         = lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("110"))
	stickyGutterStyle = lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("244"))
	stickyPinStyle    = lipgloss.NewStyle().Faint(true).Foreground(lipgloss.Color("110"))
	bracketMatchStyle = lipgloss.NewStyle().Background(lipgloss.Color("239")).Foreground(lipgloss.Color("226")).Bold(true).Underline(true)
)

func (m Model) finderExtraRows() int {
	if !m.finderOpen {
		return 0
	}
	return len(m.finderHits) + 2
}

// dividerRow is the boundary between the editor/content stack and a docked
// panel. It is prepended to the panel, so it is not a trailing footer: the
// next panel or the final status bar remains the actual bottom boundary.
func (m Model) dividerRow() string {
	return statusStyle.Render(strings.Repeat(m.g.hline, m.width))
}

func (m Model) withDivider(rows []string) []string {
	return append([]string{m.dividerRow()}, rows...)
}

func (m Model) paletteExtraRows() int {
	if !m.paletteOpen {
		return 0
	}
	hits := m.filterPalette()
	if len(hits) > 8 {
		return 10
	}
	return len(hits) + 2
}

// folderExtraRows is how many rows the built-in folder picker occupies above
// the status bar, including its leading divider.
func (m Model) folderExtraRows() int {
	if !m.folderOpen {
		return 0
	}
	n := 4 // leading divider + header + parent row + hint
	if len(m.folderEntries) == 0 {
		n++ // — empty directory —
		return n
	}
	if len(m.folderEntries) > folderVisible {
		n += folderVisible
	} else {
		n += len(m.folderEntries)
	}
	return n
}

func (m Model) termPanelHeight() int {
	h := m.height / 3
	if h < 6 {
		h = 6
	}
	if h > 16 {
		h = 16
	}
	return h
}

func (m Model) terminalGeometry() (int, int) {
	w := m.width
	if w < 1 {
		w = 80
	}
	h := m.termPanelHeight()
	if m.termOpen {
		h = m.termPanelHeight()
	}
	return w, h
}

func (m Model) termExtraRows() int {
	if !m.termOpen {
		return 0
	}
	return m.termPanelHeight() + 1 // leading divider
}

// dapPanelMinRows is the smallest usable debug panel: header, column titles
// and a few entries. dapPanelAutoMax caps the height derived from the terminal;
// a height the user picked with +/- is only bounded by the terminal itself.
const (
	dapPanelMinRows = 6
	dapPanelAutoMax = 14
)

// debugPanelHeight is the height of the docked debug panel: a quarter of the
// terminal by default, or the height the user resized it to with +/-.
func (m Model) debugPanelHeight() int {
	if m.dapPanelRows > 0 {
		return m.clampDapPanelRows(m.dapPanelRows)
	}
	h := m.height / 4
	if h < dapPanelMinRows {
		h = dapPanelMinRows
	}
	if h > dapPanelAutoMax {
		h = dapPanelAutoMax
	}
	return h
}

// clampDapPanelRows keeps a requested panel height usable for the current
// terminal: at least dapPanelMinRows, at most the terminal minus those same
// rows, so the buffer and the status bar stay on screen.
func (m Model) clampDapPanelRows(h int) int {
	if max := m.height - dapPanelMinRows; h > max {
		h = max
	}
	if h < dapPanelMinRows {
		h = dapPanelMinRows
	}
	return h
}

// growDapPanel resizes the debug panel by d rows (positive grows). It starts
// from the height currently in effect, so the first press never jumps on a
// terminal whose automatic height differs from the default quarter.
func (m *Model) growDapPanel(d int) {
	m.dapPanelRows = m.clampDapPanelRows(m.debugPanelHeight() + d)
}

func (m Model) debugExtraRows() int {
	if !m.dapOpen {
		return 0
	}
	return m.debugPanelHeight() + 1 // leading divider
}

func (m Model) langChooserExtraRows() int {
	if !m.langChooserOpen {
		return 0
	}
	return len(i18n.Supported()) + 2 // leading divider + header/items
}

func (m Model) pluginStoreExtraRows() int {
	if !m.pluginStoreOpen {
		return 0
	}
	n := len(m.storeItems)
	if m.storeLoading || m.storeErr != "" {
		n++
	}
	return n + 2 // leading divider + title
}

func (m Model) contextBottomExtraRows() int {
	switch {
	case m.diffViewOpen,
		m.sqlOpen, m.tblOpen, m.logOpen, m.hexOpen,
		m.aiReviewMode, m.agentReviewMode, m.chatReviewMode, m.projReplReview, m.agentPrompt,
		m.askReq != nil,
		m.aiInlineOpen, m.aiInlineBusy, m.aiFixOpen, m.aiFixBusy,
		m.aiFixReviewMode, m.conflictOpen, m.treeConfirm != "", m.quitConfirm,
		m.aiConsentOpen, m.aiCfgOpen, m.sudoOpen, m.sudoBusy, m.promptSave, m.promptOpen,
		m.searchOpen, m.gotoOpen, m.lspRenameOpen, m.lspAddOpen, m.lspInstallConfirm, m.hoverOpen, m.sigOpen:
		return 1
	case m.gitInputMode():
		return 1
	default:
		return 0
	}
}

// gitInputMode reports whether the git panel is waiting for typed input — a
// commit message or a branch name — rather than listing files, history or a
// diff. Only those two modes need a prompt row of their own: the lists live on
// the single application status line (see gitStatusLine).
func (m Model) gitInputMode() bool {
	return m.gitOpen && (m.gitMode == gitModeCommit || m.gitMode == gitModeBranch)
}

func (m Model) viewHeight() int {
	h := m.height - 2 - m.contextBottomExtraRows() - m.finderExtraRows() - m.folderExtraRows() - m.paletteExtraRows() - m.langChooserExtraRows() - m.termExtraRows() - m.debugExtraRows() - m.pluginStoreExtraRows() - m.gitCommitExtraRows() - m.aiInlineExtraRows() - m.aiFixExtraRows() - m.agentPromptExtraRows() - m.askExtraRows() - m.projSearchExtraRows() - m.lspActionsExtraRows() - m.lspInstallPickExtraRows() - m.m10PanelExtraRows() - m.hoverExtraRows() - m.runExtraRows() - m.problemsExtraRows() - m.wsExtraRows()
	// A small terminal with a stack of open panels can ask for more rows than
	// it has. The panels get what is left, and "nothing left" is zero rows, not
	// a negative slice length.
	if h < 0 {
		h = 0
	}
	if h < 1 {
		h = 1
	}
	return h
}

func (m Model) contextBottomRow() string {
	if m.diffViewOpen {
		return m.diffBottom()
	} else if m.tblOpen && !m.agentReviewMode {
		if m.tblEdit != nil {
			return m.tableEditLine()
		}
		return m.tableBottom()
	} else if m.logOpen {
		if m.logInput != logInputNone {
			return m.logInputLine()
		}
		return m.logBottom()
	} else if m.hexOpen && !m.agentReviewMode {
		if m.hexEditMode {
			return m.hexEditBottom()
		}
		return m.hexBottom()
	} else if m.sqlOpen {
		switch {
		case m.sqlEdit != nil:
			return m.sqlEditLine()
		case m.sqlFilterIn:
			return m.sqlFilterLine()
		default:
			return m.sqlBottom()
		}
	} else if m.aiReviewMode {
		return m.aiReviewBottom()
	} else if m.agentReviewMode {
		return m.agentReviewBottom()
	} else if m.chatReviewMode {
		return m.chatReviewBottom()
	} else if m.projReplReview {
		return m.projReplReviewBottom()
	} else if m.agentPrompt {
		return m.agentPromptLine()
	} else if m.askReq != nil {
		return m.askLine()
	} else if m.aiInlineOpen {
		return m.aiInlinePrompt()
	} else if m.aiInlineBusy {
		return m.aiInlineBusyLine()
	} else if m.aiFixOpen {
		return m.aiFixPrompt()
	} else if m.aiFixBusy {
		return m.aiFixBusyLine()
	} else if m.aiFixReviewMode {
		return m.aiFixReviewBottom()
	} else if m.conflictOpen {
		return m.conflictLine()
	} else if m.treeConfirm != "" {
		return m.treeConfirmLine()
	} else if m.quitConfirm {
		return m.quitLine()
	} else if m.aiConsentOpen {
		return m.aiConsentBottom()
	} else if m.aiCfgOpen {
		if m.aiCfgEdit {
			return m.aiCfgEditLine()
		}
		return m.aiCfgBottom()
	} else if m.gitOpen && m.gitMode == gitModeCommit {
		return m.gitLine()
	} else if m.gitOpen && m.gitMode == gitModeBranch {
		return m.gitBranchLine()
	} else if m.sudoOpen || m.sudoBusy {
		return m.sudoLine()
	} else if m.promptSave {
		return m.saveLine()
	} else if m.promptOpen {
		return m.promptLine()
	} else if m.searchOpen {
		if m.replaceOpen {
			return m.replaceLine()
		}
		return m.searchLine()
	} else if m.gotoOpen {
		return m.gotoLine()
	} else if m.lspAddOpen {
		return m.lspAddLine()
	} else if m.lspInstallConfirm {
		return m.lspInstallConfirmLine()
	} else if m.sigOpen {
		return m.signatureRow()
	}
	return ""
}

func (m Model) gutterWidthForTab(t *tab) int {
	// A picture has no lines to number: numbering every row "1" of the empty
	// buffer behind it describes a document that does not exist.
	if t.img != nil {
		return 0
	}
	// Line number + one shared marker column (breakpoint ● / bookmark ◆).
	w := len(strconv.Itoa(t.buf.LineCount())) + 3
	if w < 6 {
		w = 6
	}
	// Folding code gains one chevron column (▾ open block / ▸ folded), click
	// and it expands/collapses the block.
	if t.hasFolds(m.tabStop(t)) {
		w++
	}
	return w
}

func (m Model) paneContentWidth(paneIdx int) int {
	t := &m.tabs[m.panes[paneIdx].tabIdx]
	return m.paneTotalWidth(paneIdx) - m.gutterWidthForTab(t)
}

func (m Model) View() tea.View {
	h := m.viewHeight()
	rows := make([]string, 0, h+2)
	rows = append(rows, m.tabBar())
	if m.aiConsentOpen {
		rows = append(rows, m.aiConsentPanel(h)...)
	} else if m.diffViewOpen {
		rows = append(rows, m.composeChatRail(m.composeSidebar(m.diffViewRows(h)))...)
	} else if m.sqlOpen {
		rows = append(rows, m.composeChatRail(m.composeSidebar(m.sqliteViewRows(h)))...)
	} else if m.tblOpen && !m.agentReviewMode {
		rows = append(rows, m.composeChatRail(m.composeSidebar(m.tableViewRows(h)))...)
	} else if m.logOpen {
		rows = append(rows, m.composeChatRail(m.composeSidebar(m.logViewRows(h)))...)
	} else if m.hexOpen && !m.agentReviewMode {
		rows = append(rows, m.composeChatRail(m.composeSidebar(m.hexViewRows(h)))...)
	} else if m.gitOpen && (m.gitMode == gitModeStatus || m.gitMode == gitModeLog) && len(m.diffRows) > 0 {
		// Inline diff preview: show side-by-side diff of selected file/commit
		// in the editor area while the git panel is open.
		diffRows := m.renderSideBySide(m.diffHeadLines, m.diffRightLines, m.diffRows, m.diffOffsetY, m.diffOffsetX, m.editorAreaWidth(), h, m.diffHeadSyntax, m.diffRightSyntax)
		rows = append(rows, m.composeChatRail(m.composeSidebar(diffRows))...)
	} else if m.aiReviewMode {
		rows = append(rows, m.renderSideBySide(m.aiReviewLeft, m.aiReviewRight, m.aiReviewRows, m.aiReviewOffY, m.aiReviewOffX, m.width, h, nil, nil)...)
	} else if m.aiFixReviewMode {
		rows = append(rows, m.renderSideBySide(m.aiFixReviewLeft, m.aiFixReviewRight, m.aiFixReviewRows, m.aiFixReviewOffY, m.aiFixReviewOffX, m.width, h, nil, nil)...)
	} else if m.agentReviewMode {
		rows = append(rows, m.renderSideBySide(m.agentReviewLeft, m.agentReviewRight, m.agentReviewRows, m.agentReviewOffY, m.agentReviewOffX, m.width, h, nil, nil)...)
	} else if m.chatReviewMode {
		rows = append(rows, m.renderSideBySide(m.chatReviewLeft, m.chatReviewRight, m.chatReviewRows, m.chatReviewOffY, m.chatReviewOffX, m.width, h, nil, nil)...)
	} else if m.projReplReview {
		rows = append(rows, m.renderSideBySide(m.projReplLeft, m.projReplRight, m.projReplRows, m.projReplOffY, m.projReplOffX, m.width, h, nil, nil)...)
	} else if m.conflictOpen && len(m.conflictRows) > 0 {
		rows = append(rows, m.renderSideBySide(m.conflictLeftLines, m.conflictRightLines, m.conflictRows, m.conflictOffY, m.conflictOffX, m.width, h, nil, nil)...)
	} else if m.aiCfgOpen {
		rows = append(rows, m.aiSettingsPanel(h)...)
	} else if m.dapCfgOpen {
		rows = append(rows, m.dapCfgPanel(h)...)
	} else if m.themeCfgOpen {
		rows = append(rows, m.themeCfgPanel(h)...)
	} else if m.helpOpen {
		rows = append(rows, m.helpPanel(h)...)
	} else {
		rows = append(rows, m.editorRows(h)...)
	}
	if m.dapOpen {
		// The debug panel docks between the content and the bottom overlays.
		rows = append(rows, m.withDivider(m.debugPanel())...)
	}
	// The bottom overlays keep the existing focused prompt/status line and
	// input rows together. The application-wide status bar is appended last,
	// after the terminal, so no bottom panel can hide it.
	if context := m.contextBottomRow(); context != "" {
		rows = append(rows, context)
	}
	if m.gitOpen && m.gitMode == gitModeCommit {
		rows = append(rows, m.gitCommitInputRender()...)
	}
	if m.aiInlineOpen {
		rows = append(rows, m.aiInlineInputRender()...)
	}
	if m.aiFixOpen {
		rows = append(rows, m.aiFixInputRender()...)
	}
	if m.lspRenameOpen {
		rows = append(rows, m.lspRenameInputRender())
	}
	if m.lspActionsOpen {
		rows = append(rows, m.withDivider(m.lspActionsPanel())...)
	}
	if m.hoverOpen {
		rows = append(rows, m.withDivider(m.hoverPanel())...)
	}
	if m.refsOpen {
		rows = append(rows, m.withDivider(m.refsPanel())...)
	}
	if m.outlineOpen {
		rows = append(rows, m.withDivider(m.outlinePanel())...)
	}
	if m.modelPickOpen {
		rows = append(rows, m.withDivider(m.modelPickPanel())...)
	}
	if m.lspInstallPickOpen {
		rows = append(rows, m.withDivider(m.lspInstallPickPanel())...)
	}
	if m.agentPrompt {
		rows = append(rows, m.agentPromptInputRender()...)
	}
	if m.askReq != nil {
		rows = append(rows, m.askOverlay()...)
	}
	if m.finderOpen {
		rows = append(rows, m.withDivider(m.finderPanel())...)
	}
	if m.folderOpen {
		rows = append(rows, m.withDivider(m.folderPanel())...)
	}
	if m.paletteOpen {
		rows = append(rows, m.withDivider(m.palettePanel())...)
	}
	if m.projSearchOpen {
		rows = append(rows, m.withDivider(m.projSearchPanel())...)
	}
	if m.langChooserOpen {
		rows = append(rows, m.withDivider(m.langChooserPanel())...)
	}
	if m.pluginStoreOpen {
		rows = append(rows, m.withDivider(m.pluginStorePanel())...)
	}
	if m.termOpen {
		rows = append(rows, m.withDivider(m.terminalPanel())...)
	}
	if m.runOpen {
		rows = append(rows, m.withDivider(m.runPanel())...)
	}
	if m.problemsOpen {
		rows = append(rows, m.withDivider(m.problemsPanel())...)
	}
	if m.wsOpen {
		rows = append(rows, m.withDivider(m.workspaceSymbolsPanel())...)
	}
	rows = append(rows, m.statusBar())
	// The completion popup floats under the edit line instead of being pinned
	// to the bottom of the screen.
	rows = m.overlayCompletion(rows)
	// The status-icon hover callout floats just above the status bar.
	rows = m.overlayStatusTooltip(rows)
	// The split-icon hover callout floats just under the tab bar.
	rows = m.overlaySplitTooltip(rows)
	// The chat button hover callout floats above the chat button strip.
	rows = m.overlayChatTooltip(rows)
	var v tea.View
	v.SetContent(lipgloss.NewStyle().MaxWidth(m.width).Render(strings.Join(rows, "\n")))
	v.AltScreen = true
	v.KeyboardEnhancements.ReportAllKeysAsEscapeCodes = true
	v.KeyboardEnhancements.ReportEventTypes = true
	if t := m.activeTab(); t != nil {
		v.WindowTitle = "dmed — " + t.name(m.baseDir())
	} else {
		v.WindowTitle = "dmed"
	}
	// All-motion mode is required so hover (no button held) reaches the app;
	// this powers the status-bar icon callout. Terminals without any-event
	// tracking simply never deliver hover.
	v.MouseMode = tea.MouseModeAllMotion

	// Request the Kitty keyboard protocol so the terminal reports bare
	// modifier presses and every physical key as an escape code. This is what
	// makes double-Shift (JetBrains-style palette) possible. Terminals without
	// support ignore the request, so this degrades gracefully.
	v.KeyboardEnhancements.ReportAllKeysAsEscapeCodes = true

	// The editor draws its own static reverse-video cursor at every caret
	// (including the main one), so the terminal cursor must be hidden. Otherwise
	// the blinking terminal block overlaps the static reverse cell and looks
	// like two cursors stacked on the same position.
	v.Cursor = nil

	return v
}

func (m Model) editorRows(h int) []string {
	var rows []string
	if m.layout == splitNone {
		rows = m.composeSidebar(m.renderPaneRows(0, h, m.paneTotalWidth(0)))
		return m.composeChatRail(rows)
	} else if m.layout == splitVert {
		w0 := m.paneTotalWidth(0)
		w1 := m.paneTotalWidth(1)
		ch := m.paneContentHeight(0)
		left := m.renderPaneRows(0, ch, w0)
		right := m.renderPaneRows(1, ch, w1)
		combined := make([]string, h)
		sepColor := "238"
		if m.activePane == 0 {
			sepColor = "61" // highlight left pane separator
		}
		sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(sepColor))
		sep := sepStyle.Render(m.g.vline)
		for row := 0; row < ch; row++ {
			combined[row] = padTo(left[row], w0) + sep + padTo(right[row], w1)
		}
		// The shared bottom row is the status bar of both panes, one per column.
		combined[ch] = padTo(m.paneStatusBar(0), w0) + sep + padTo(m.paneStatusBar(1), w1)
		rows = m.composeSidebar(combined)
		return m.composeChatRail(rows)
	}
	// splitHoriz
	h0 := m.paneViewHeight(0)
	h1 := m.paneViewHeight(1)
	w0 := m.paneTotalWidth(0)
	w1 := m.paneTotalWidth(1)
	top := m.renderPaneRows(0, m.paneContentHeight(0), w0)
	bottom := m.renderPaneRows(1, m.paneContentHeight(1), w1)
	for row := range top {
		top[row] = padTo(top[row], w0)
	}
	for row := range bottom {
		bottom[row] = padTo(bottom[row], w1)
	}
	sepColor := "238"
	if m.activePane == 0 {
		sepColor = "61" // highlight top pane separator
	}
	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(sepColor))
	sep := sepStyle.Render(strings.Repeat(m.g.hline, m.editorAreaWidth()))
	combined := make([]string, 0, h0+h1+1)
	combined = append(combined, top...)
	// Each pane docks its own status line at the bottom of its cell.
	combined = append(combined, padTo(m.paneStatusBar(0), w0))
	combined = append(combined, sep)
	combined = append(combined, bottom...)
	combined = append(combined, padTo(m.paneStatusBar(1), w1))
	rows = m.composeSidebar(combined)
	return m.composeChatRail(rows)
}

// composeChatRail appends the AI chat panel to the right of every editor
// row. It is a no-op while the panel is closed.
func (m Model) composeChatRail(editor []string) []string {
	if !m.chatOpen {
		return editor
	}
	w := m.chatPanelWidth()
	panel := m.chatPanel(len(editor))
	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	if m.chatFocus {
		sepStyle = sepStyle.Foreground(lipgloss.Color("61"))
	}
	sep := sepStyle.Render(m.g.vline)
	out := make([]string, len(editor))
	for row, line := range editor {
		out[row] = padTo(line, m.width-w-1) + sep + panel[row]
	}
	return out
}

func (m Model) composeSidebar(editor []string) []string {
	var rail []string
	switch {
	case m.agentOpen:
		rail = m.agentPanel(len(editor))
	case m.gitOpen:
		rail = m.gitPanel(len(editor))
	case m.sidebarOn():
		rail = m.treePanel(len(editor))
	default:
		return editor
	}
	out := make([]string, len(editor))
	for row := range editor {
		out[row] = rail[row] + editor[row]
	}
	return out
}

func (m Model) renderPaneRows(paneIdx, h, totalW int) []string {
	// The height and the width reach here from a layout that subtracts every
	// open panel. Both can be exhausted on a small terminal; a pane with no
	// cells is empty, and make() with a negative length is a crash.
	if h < 0 {
		h = 0
	}
	if totalW < 0 {
		totalW = 0
	}
	p := &m.panes[paneIdx]
	if p.tabIdx < 0 || p.tabIdx >= len(m.tabs) {
		rows := make([]string, h)
		for i := range rows {
			rows[i] = strings.Repeat(" ", totalW)
		}
		return rows
	}
	t := &m.tabs[p.tabIdx]
	// A picture replaces the buffer rows entirely: no gutter, no syntax, no
	// cursor — the art and a caption line. Everything assembled below starts
	// from the buffer, which a picture tab keeps deliberately empty.
	if t.img != nil {
		return m.imageRows(t, h, totalW)
	}
	// A Markdown preview replaces the rows the same way, but the buffer behind
	// it is the real document: the rows are rendered from it on demand and the
	// pane shows them instead of the source lines.
	if t.md != nil {
		return m.mdPreviewRows(t, h, totalW)
	}
	gw := m.gutterWidthForTab(t)
	contentW := totalW - gw
	if contentW < 0 {
		contentW = 0
	}
	cur := t.buf.CurLine()
	active := paneIdx == m.activePane
	rows := make([]string, h)

	if active && !t.buf.HasSelection() {
		t.delimMatch, t.hasDelimMatch = t.buf.MatchDelimiter(t.buf.CurLine(), t.buf.Col())
	} else {
		t.hasDelimMatch = false
	}

	syntaxLines := t.getSyntaxLines()
	diff := t.getDiff()
	diagPath, _ := filepath.Abs(t.path)
	tabDiags := m.diags[diagPath]
	bpSet := m.dapBreak[diagPath]
	bpVerifSet := m.dapBPVerif[diagPath]
	bmSet := m.bookmarks[diagPath]
	dapStoppedHere := m.dapRunState == dapStopped && m.dapCurPath == diagPath

	wrap := p.wordWrap && contentW > 0
	disp := m.dispRows(paneIdx, contentW)
	tabW := m.tabStop(t)
	// The painted gutter must be exactly gw cells wide: the line number block
	// (right-aligned before the markers), the three shared marker columns and
	// the optional fold chevron. The number block has to give the chevron its
	// cell back, otherwise the whole gutter is one cell wider than
	// gutterWidthForTab reports and every click lands one column right of the
	// glyph under the pointer (the fold chevron included).
	foldW := 0
	if t.hasFolds(tabW) {
		foldW = 1
	}
	// Sticky headers occupy the first rows of the pane and shift the content
	// down; they are computed from the same display-row list, so a folded or
	// wrapped top line names the right scope.
	pins := m.stickyLines(paneIdx, disp, h)
	// The breadcrumb strip is the pane's first row, above the pinned headers:
	// it names the file and the declarations the caret is inside, and it is
	// rebuilt from the tab's symbol cache rather than stored, so it follows a
	// caret that only moved. breadRows already took the row out of the sticky
	// budget, which is what keeps this row from pushing the text off the pane.
	top := 0
	if m.breadRows(paneIdx) > 0 && h > 0 {
		if text, _ := m.breadcrumbRow(paneIdx); text != "" {
			rows[0] = text
			top = 1
		}
	}

	for row := top; row < h; row++ {
		if row-top < len(pins) {
			rows[row] = m.renderStickyRow(p, t, pins[row-top], gw, foldW, contentW, syntaxLines)
			continue
		}
		var d dispRow
		if di := p.offsetY + row - top - len(pins); di >= 0 && di < len(disp) {
			d = disp[di]
		} else {
			// Beyond the displayed content: a blank row.
			if gw > 0 {
				rows[row] = strings.Repeat(" ", gw)
			}
			continue
		}
		ln, segStart, segEnd := d.ln, d.expStart, d.expEnd
		continuation := !d.summary && segStart > 0

		if d.summary {
			// The line count summary of the folded block under it: an empty
			// gutter with a folded chevron and the hint text. Expands on click.
			blank := strings.Repeat(" ", gw-1)
			gut := gutterStyle.Render(blank) + foldStyle.Render(m.g.expand)
			rows[row] = gut + foldStyle.Render(m.g.ellipsis+" "+m.t("fold.hidden", d.hidden))
			continue
		}

		if continuation {
			// Wrapped continuation row: blank gutter, content segment only.
			rows[row] = strings.Repeat(" ", gw) + m.renderLineWrap(p, t, ln, segStart, segEnd, active, syntaxLines, tabDiags)
			continue
		}

		num := strconv.Itoa(ln + 1)
		gitMark := " "
		gitMarkStyle := gutterStyle
		if ln < len(diff.Lines) {
			switch diff.Lines[ln] {
			case vcs.DiffAdded:
				gitMark = "+"
				gitMarkStyle = gitAddStyle
			case vcs.DiffModified:
				gitMark = "~"
				gitMarkStyle = gitModStyle
			case vcs.DiffDeleted:
				gitMark = "_"
				gitMarkStyle = gitDelStyle
			}
		}

		diagMark, diagSev := m.diagMarkFor(tabDiags, ln)
		diagMarkStyle := gutterStyle
		switch diagSev {
		case 1:
			diagMarkStyle = diagErrStyle
		case 2:
			diagMarkStyle = diagWarnStyle
		default:
			if diagMark != "" {
				diagMarkStyle = diagInfoStyle
			}
		}
		if diagMark == "" {
			diagMark = " "
		}

		// One shared marker column: the current stop marker ▶ and breakpoints
		// ● / ○ take precedence over a bookmark ◆ (their own columns used to
		// make gutter clicks depend on which sub-column was hit).
		mark := " "
		if bmSet[ln+1] {
			mark = m.g.bookmark
		}
		if bpSet[ln+1] {
			mark = m.g.breakpt
			// The adapter explicitly rejected this line after a session ran:
			// show it unverified instead of a solid breakpoint.
			if v, ok := bpVerifSet[ln+1]; ok && !v {
				mark = m.g.breakptO
			}
		}
		if dapStoppedHere && m.dapCurLine == ln+1 {
			mark = m.g.stop
		}
		markStyle := gutterStyle
		switch mark {
		case m.g.breakpt:
			markStyle = bpStyle
		case m.g.breakptO:
			markStyle = bpDimStyle
		case m.g.stop:
			markStyle = stopStyle
		case m.g.bookmark:
			markStyle = bmStyle
		}

		numPad := gw - 3 - foldW - len(num)
		if numPad < 0 {
			numPad = 0
		}
		numStr := strings.Repeat(" ", numPad) + num
		gutStr := numStr
		if active && ln == cur && ln < t.buf.LineCount() {
			gutStr = curGutterStyle.Render(numStr)
		} else if dapStoppedHere && m.dapCurLine == ln+1 {
			// The debuggee is stopped on this line: render its number like the
			// cursor line so the execution point stays easy to spot while
			// stepping through code far from the editing cursor.
			gutStr = curGutterStyle.Render(numStr)
		} else {
			gutStr = gutterStyle.Render(numStr)
		}
		gutStr += diagMarkStyle.Render(diagMark)
		gutStr += gitMarkStyle.Render(gitMark)
		gutStr += markStyle.Render(mark)
		if chev, hasCol := m.foldChevron(t, ln, tabW); hasCol {
			gutStr += foldStyle.Render(chev)
		}

		if active && !wrap && m.ghostVisible && len(m.ghostLines) > 1 && ln > m.ghostRow {
			// Multi-line ghost: subsequent ghost lines appear on their own rows.
			gidx := ln - m.ghostRow
			if gidx < len(m.ghostLines) {
				ghost := m.ghostLines[gidx]
				if ghost == "" {
					rows[row] = gutStr + ghostStyle.Render(strings.Repeat(" ", contentW))
				} else if ln >= t.buf.LineCount() || strings.TrimSpace(string(t.buf.LineAt(ln))) == "" {
					// Only overlay ghost on blank/gap rows to avoid obscuring real code.
					rows[row] = gutStr + ghostStyle.Render(ghost)
				} else {
					rows[row] = gutStr + m.renderLineDiags(p, t, ln, contentW, active, syntaxLines, false, tabDiags)
				}
				continue
			}
		}

		if ln >= t.buf.LineCount() {
			rows[row] = gutStr
			continue
		}
		if wrap {
			rows[row] = gutStr + m.renderLineWrap(p, t, ln, segStart, segEnd, active, syntaxLines, tabDiags)
		} else {
			rows[row] = gutStr + m.renderLineDiags(p, t, ln, contentW, active, syntaxLines, false, tabDiags)
			rows[row] = m.appendBlame(rows[row], t, diff, ln, contentW)
		}
	}
	return rows
}

// appendBlame right-aligns a "author · when" git blame annotation on a row.
// It only annotates unchanged lines (buffer line == HEAD line) so the label
// stays truthful, and only when there is room on the row.
func (m Model) appendBlame(row string, t *tab, diff vcs.FileDiff, ln, contentW int) string {
	if !m.blameOn || t.blame == nil {
		return row
	}
	if ln >= len(diff.Lines) || diff.Lines[ln] != vcs.DiffNone || ln >= len(t.blame) {
		return row
	}
	lab := m.blameLabel(t.blame[ln])
	labW := lipgloss.Width(lab)
	if labW < 1 {
		return row
	}
	rowW := lipgloss.Width(row)
	pad := contentW - rowW - labW
	if pad < 2 {
		return row
	}
	return row + strings.Repeat(" ", pad) + blameStyle.Render(lab)
}

// blameLabel formats one blame line as "author · when".
func (m Model) blameLabel(b vcs.BlameLine) string {
	author := b.Author
	if i := strings.IndexAny(author, "<"); i >= 0 {
		author = strings.TrimSpace(author[:i])
	}
	if author == "" {
		author = "?"
	}
	if len(author) > 12 {
		author = author[:12]
	}
	return author + " " + m.g.dotSep + " " + relWhen(b.Date)
}

// relWhen renders a time as a compact relative human string.
func relWhen(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 0:
		return "now"
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 365*24*time.Hour:
		return fmt.Sprintf("%dmo", int(d.Hours()/(24*30)))
	default:
		return fmt.Sprintf("%dy", int(d.Hours()/(24*365)))
	}
}

// renderLineWrap renders one wrap segment (expanded rune range [segStart,
// segEnd)) of a buffer line as its own screen row.
func (m Model) renderLineWrap(p *pane, t *tab, ln, segStart, segEnd int, activePane bool, syntaxLines []syntax.HighlightedLine, diags []lsp.Diagnostic) string {
	if ln < 0 || ln >= t.buf.LineCount() || segEnd <= segStart {
		return ""
	}
	pp := *p
	pp.offsetX = segStart
	return m.renderLineDiags(&pp, t, ln, segEnd-segStart, activePane, syntaxLines, false, diags)
}

// diagMarkFor returns the gutter marker for a line given the file's
// diagnostics, and its severity (1: Error, 2: Warning, else Info/Hint). Empty
// marker means the line has no diagnostics. Lower severity wins on overlap.
func (m Model) diagMarkFor(diags []lsp.Diagnostic, line int) (string, int) {
	mark, sev := "", 0
	for _, d := range diags {
		if d.Line != line {
			continue
		}
		if mark == "" || d.Severity < sev {
			if d.Severity == 1 || d.Severity == 2 {
				mark = "!"
			} else {
				mark = m.g.diagInfo
			}
			sev = d.Severity
		}
	}
	return mark, sev
}

// gitPanelWidth is the width of the left Git rail (like the project tree).
const gitPanelWidth = 30

func (m Model) sidebarWidth() int {
	if m.sidebarOn() {
		return m.cfg.UI.TreeWidth
	}
	return 0
}

// leftRailWidth is the width of the whole left column: the Git panel takes
// precedence over the project tree while it is open.
func (m Model) leftRailWidth() int {
	if m.gitOpen || m.agentOpen {
		return gitPanelWidth
	}
	return m.sidebarWidth()
}

// tabLabel is the text of one tab in the tab bar, shared by the renderer and
// the mouse hit-test so that clicks line up with painted tabs.
func (m Model) tabLabel(i int) string {
	t := &m.tabs[i]
	name := fmt.Sprintf(" %d:%s ", i+1, t.name(m.baseDir()))
	if t.buf.Dirty() {
		name += "*"
	}
	// The close affordance is shown on hover; the space is always reserved so
	// tabs do not shift when the pointer moves across the bar.
	if m.hoverTab == i {
		name += " × "
	} else {
		name += "   "
	}
	return name
}

// tabHidden reports whether a tab is omitted from the tab bar. The untitled
// placeholder is hidden when a project is open and a real tab exists beside
// it, but never when it is the only tab.
func (m Model) tabHidden(i int) bool {
	return m.root != "" && m.tabs[i].path == "" && len(m.tabs) > 1
}

func (m Model) tabBar() string {
	var parts []string
	activeTab := m.activeTabIndex()
	for i := range m.tabs {
		if m.tabHidden(i) {
			continue
		}
		name := m.tabLabel(i)
		if i == activeTab {
			parts = append(parts, statusHiStyle.Render(name))
		} else {
			parts = append(parts, statusStyle.Render(name))
		}
	}
	line := strings.Join(parts, "")
	icons := m.splitIconsString()
	fill := m.width - lipgloss.Width(line) - lipgloss.Width(icons)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line + icons
}

func (m Model) treePanel(h int) []string {
	inner := m.cfg.UI.TreeWidth - 1
	entryRows := m.treeEntryRows(h)
	if entryRows < 0 {
		entryRows = 0
	}
	off := m.clampedTreeOffset(entryRows)
	// The last column is a vertical rule drawing the panel's edge against the
	// editor. It takes the cell the rows used to leave blank, so the panel
	// stays exactly TreeWidth wide and the editor gutter does not shift.
	sepStyle := treeSepStyle
	if m.treeFocus {
		sepStyle = treeSepFocusStyle
	}
	sep := sepStyle.Render(m.g.vline)
	rows := []string{m.railTitle(m.cfg.UI.TreeWidth, m.g.iconTree, m.t("tree.title"), 0, m.treeFocus, sep)}
	if len(m.treeRows) == 0 && h > 1 {
		rows = append(rows, m.railEmptyLine(m.cfg.UI.TreeWidth, m.t("tree.empty"), sep))
	}
	for row := 0; row < entryRows && len(rows) < h; row++ {
		i := off + row
		var cell string
		if i < len(m.treeRows) {
			cell = m.treeEntryRow(m.treeRows[i], i == m.treeSel)
		} else {
			cell = strings.Repeat(" ", inner)
		}
		rows = append(rows, cell+sep)
	}
	return rows
}

// treeEntryRow renders one tree entry within the panel width (ready for the
// trailing cell the panel appends to every row). Deep nesting must not eat the
// file name: when the full ancestor gauge does not leave room for it, the
// gauge collapses to an ellipsis before the connector, and only when even the
// collapsed gauge is too wide is the name itself cut — from the head, so the
// tail (with the extension) stays visible.
func (m Model) treeEntryRow(e treeEntry, selected bool) string {
	inner := m.cfg.UI.TreeWidth - 1

	name := e.name
	style := treeFileStyle
	iconP, iconS := "", ""
	if e.isDir {
		iconP = m.g.expand + " "
		if m.expanded[e.rel] {
			iconP = m.g.collapse + " "
		}
		iconS = treeIconStyle.Render(iconP)
		style = treeDirStyle
	}

	gauge := func(full bool) (string, string) {
		var plain, styled strings.Builder
		if e.depth > 1 {
			if full {
				for _, isLast := range e.anc {
					seg := "    "
					if !isLast {
						seg = m.g.vline + "   "
					}
					plain.WriteString(seg)
					styled.WriteString(treeConnStyle.Render(seg))
				}
			} else {
				// Collapsed ancestors: an ellipsis takes the place of the
				// verticals, the final connector keeps its usual width so
				// siblings stay aligned.
				seg := m.g.ellipsis + "  "
				plain.WriteString(seg)
				styled.WriteString(treeConnStyle.Render(seg))
			}
			seg := m.g.tee + m.g.hline + m.g.hline + " "
			if e.last {
				seg = m.g.corner + m.g.hline + m.g.hline + " "
			}
			plain.WriteString(seg)
			styled.WriteString(treeConnStyle.Render(seg))
		}
		return plain.String(), styled.String()
	}

	fits := func(gaugeP string) bool {
		return inner-lipgloss.Width(gaugeP)-lipgloss.Width(iconP)-lipgloss.Width(name) >= 0
	}
	gaugeP, gaugeS := gauge(true)
	if !fits(gaugeP) {
		gaugeP, gaugeS = gauge(false)
	}
	if !fits(gaugeP) {
		// Last resort: strip the head of the name, keeping the tail.
		if avail := inner - lipgloss.Width(gaugeP) - lipgloss.Width(iconP) - 1; avail > 0 {
			name = m.fitStatusTail(name, avail)
		} else {
			// Nothing left but the connector itself: drop the collapsed
			// ancestors entirely rather than the whole name.
			gaugeP = ""
			gaugeS = ""
			if e.depth > 1 {
				seg := m.g.tee + m.g.hline + m.g.hline + " "
				if e.last {
					seg = m.g.corner + m.g.hline + m.g.hline + " "
				}
				gaugeP = seg
				gaugeS = treeConnStyle.Render(seg)
			}
			if !fits(gaugeP) {
				if avail := inner - lipgloss.Width(gaugeP) - lipgloss.Width(iconP) - 1; avail > 0 {
					name = m.fitStatusTail(name, avail)
				}
			}
		}
	}

	plainS := gaugeP + iconP + name
	line := gaugeS + iconS + style.Render(name)
	pad := inner - lipgloss.Width(line)
	if pad < 0 {
		// Safety net (e.g. names with double-width runes where rune counts
		// are not cell widths): any row wider than the panel shifts the whole
		// editor gutter, so it falls back to a plain trimmed row.
		rs := []rune(plainS)
		keep := min(max(inner-1, 1), len(rs))
		plainS = string(rs[:keep]) + m.g.ellipsis
		line = plainS
		pad = max(0, inner-lipgloss.Width(line))
	}
	fill := strings.Repeat(" ", pad)
	if selected && m.treeFocus {
		return statusHiStyle.Render(plainS + fill)
	}
	if selected {
		return statusStyle.Render(plainS + fill)
	}
	return line + fill
}

func padTo(s string, w int) string {
	if d := w - lipgloss.Width(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func (m Model) helpPanel(h int) []string {
	rows := m.helpRows()
	all := make([]string, 0, len(rows)+1)
	title := statusHiStyle.Render(m.t("help.title")) + " " + hintStyle.Render(m.t("help.close_hint"))
	if m.helpMaxScroll() > 0 {
		title += hintStyle.Render(m.t("help.scroll_hint"))
	}
	all = append(all, title)
	for _, e := range rows {
		if e.keys == "" {
			all = append(all, "")
			continue
		}
		key := e.keys
		if len(key) < 26 {
			key += strings.Repeat(" ", 26-len(key))
		}
		all = append(all, " "+statusStyle.Render(key)+m.t(e.desc))
	}
	// Window the list so it never overflows the terminal; j/k/PgUp/PgDn and
	// the mouse wheel scroll it.
	off := m.helpScroll
	if max := len(all) - h; off > max {
		off = max
	}
	if off < 0 {
		off = 0
	}
	end := off + h
	if end > len(all) {
		end = len(all)
	}
	out := all[off:end]
	for len(out) < h {
		out = append(out, "")
	}
	return out
}

func (m Model) promptLine() string {
	label := m.t("prompt.open_file")
	if m.promptRename {
		label = m.t("prompt.rename")
	} else if m.promptNewFile {
		label = m.t("prompt.new_file")
	} else if m.promptNewFolder {
		label = m.t("prompt.new_folder")
	}
	line := statusHiStyle.Render(label) + statusStyle.Render(string(m.promptIn)) + cursorStyle.Render(" ")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) lspAddLine() string {
	label := m.t("lsp.prompt_lang")
	hint := m.t("lsp.hint_step1")
	if m.lspAddStep == 1 {
		label = m.t("lsp.prompt_cmd", m.lspAddLang)
		hint = m.t("lsp.hint_step2")
	}
	line := statusHiStyle.Render(label) +
		statusStyle.Render(string(m.lspAddIn)) + cursorStyle.Render(" ") +
		hintStyle.Render(hint)
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) saveLine() string {
	line := statusHiStyle.Render(m.t("prompt.save_as")) + statusStyle.Render(string(m.promptSaveIn)) + cursorStyle.Render(" ")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) quitLine() string {
	line := statusHiStyle.Render(m.t("prompt.save_changes")) + statusStyle.Render(m.t("prompt.yes_no"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// treeConfirmLine renders the pending delete/trash confirmation at the bottom
// of the screen while the tree panel awaits Y/N/Esc.
func (m Model) treeConfirmLine() string {
	label := m.t("prompt.delete_q", m.treeConfirmRel)
	if m.treeConfirm == "trash" {
		label = m.t("prompt.trash_q", m.treeConfirmRel)
	}
	line := statusHiStyle.Render(label)
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) gitLine() string {
	line := statusHiStyle.Render(m.t("git.commit_line")) + cursorStyle.Render(" ")
	if m.repo != nil {
		branch := m.repo.Branch()
		if branch != "" {
			line += hintStyle.Render(fmt.Sprintf("(%s: %s)", branch, m.repo.StatusSummary()))
		}
	}
	line += hintStyle.Render("  " + m.t("git.commit_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// gitCommitInputRows returns the word-wrapped lines of the commit input.
func (m Model) gitCommitInputRows() []string {
	w := m.width - 4 // "Commit: " (8 but styled) + cursor (1) — approximate
	if w < 1 {
		w = 1
	}
	lines := wrapRunes(string(m.gitCommitIn), w)
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines
}

// gitCommitExtraRows returns the number of rows the commit input occupies
// (the status-bar line remains; the input renders below it).
func (m Model) gitCommitExtraRows() int {
	if !m.gitOpen || m.gitMode != gitModeCommit {
		return 0
	}
	n := len(m.gitCommitInputRows())
	if n < 1 {
		n = 1
	}
	return n
}

// gitCommitInputRows renders returns the multi-line commit input rows.
func (m Model) gitCommitInputRender() []string {
	w := m.width
	inputTextW := w - 8 // "Commit: " is 8 chars
	if inputTextW < 1 {
		inputTextW = 1
	}
	lines := wrapRunes(string(m.gitCommitIn), inputTextW)
	if len(lines) == 0 {
		lines = []string{""}
	}
	var out []string
	for i, line := range lines {
		row := statusHiStyle.Render("Commit: ") + statusStyle.Render(line)
		if i == len(lines)-1 {
			row += cursorStyle.Render(" ")
		}
		if fill := w - lipgloss.Width(row); fill > 0 {
			row += statusStyle.Render(strings.Repeat(" ", fill))
		}
		out = append(out, row)
	}
	return out
}

// gitStatusLine is the one bottom row while the git panel lists changes or
// history. The panel's summary and its key hints live on the application status
// line instead of in a footer row of their own, so opening the panel never
// pushes a second status bar onto the screen (which is what a footer row that
// repeated the icon strip looked like). The icon strip stays, because it is how
// the panel and its neighbours are toggled with the mouse, and a transient
// message keeps the place it has on every other status line.
func (m Model) gitStatusLine() string {
	left := m.statusIconsString()
	var info, hint string
	switch {
	case len(m.diffRows) > 0:
		// The inline diff preview says what is being diffed and how to act on
		// it: the same footer the full-screen diff viewer shows.
		info = m.diffInfo()
		hint = m.diffHint()
	case m.gitMode == gitModeLog:
		tag := statusHiStyle.Render(m.t("git.prefix_log"))
		if len(m.gitLogEntries) == 0 {
			info = tag + statusStyle.Render(m.t("git.no_commits"))
		} else {
			info = tag + hintStyle.Render(m.t("git.commit_count", len(m.gitLogEntries)))
		}
		hint = m.t("git.log_hint")
	default:
		r := m.repoForCur()
		if r == nil {
			info = statusHiStyle.Render(" git: ") + statusStyle.Render(m.t("git.no_repo"))
			hint = m.t("git.init_hint")
			break
		}
		staged := 0
		for _, fs := range m.gitFiles {
			if fs.IsStaged() {
				staged++
			}
		}
		info = statusHiStyle.Render(m.t("git.prefix_status")) +
			hintStyle.Render("("+r.Branch()+" "+r.StatusSummary()+")") +
			statusStyle.Render(fmt.Sprintf(" %s", m.t("git.status_count", len(m.gitFiles), staged)))
		hint = m.t("git.hints")
	}
	mid := ""
	if m.msg != "" {
		mid = statusStyle.Render("  " + m.msg)
	}
	// The hint is the discoverability of the panel, so it gets cut only when
	// nothing else can give: a slice of the summary always stays (its tail
	// carries the branch and the counts). Only when even that is not enough is
	// the summary itself shortened — keeping its tail. The hint keeps its head,
	// where the chords that matter are listed first.
	room := max(0, m.width-lipgloss.Width(left)-lipgloss.Width(mid))
	const gitSummaryMin = 24
	if lipgloss.Width(hint) > max(0, room-gitSummaryMin) {
		hint = m.fitStatusHead(hint, max(0, room-gitSummaryMin))
	}
	if lipgloss.Width(info) > room-lipgloss.Width(hint) {
		info = statusStyle.Render(m.fitStatusTail(info, max(0, room-lipgloss.Width(hint))))
	}
	line := left + info + mid
	if fill := m.width - lipgloss.Width(line) - lipgloss.Width(hint); fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line + hintStyle.Render(hint)
}

// fitStatusTail strips styling and keeps the tail of s within w visible columns.
func (m Model) fitStatusTail(s string, w int) string {
	r := []rune(stripANSI(s))
	if len(r) <= w {
		return s
	}
	if w < 1 {
		return ""
	}
	return m.g.ellipsis + string(r[len(r)-(w-1):])
}

// fitStatusHead is fitStatusTail's mirror: it keeps the head of s within w
// visible columns and marks the cut with the ellipsis.
func (m Model) fitStatusHead(s string, w int) string {
	r := []rune(stripANSI(s))
	if len(r) <= w {
		return s
	}
	if w < 1 {
		return ""
	}
	if w == 1 {
		return m.g.ellipsis
	}
	return string(r[:w-1]) + m.g.ellipsis
}

func (m Model) gitBranchLine() string {
	if m.gitBranchNew {
		line := statusHiStyle.Render(m.t("git.new_branch_label")) + statusStyle.Render(string(m.gitBranchIn)) + cursorStyle.Render(" ")
		line += hintStyle.Render("  " + m.t("git.branch_new_hint"))
		fill := m.width - lipgloss.Width(line)
		if fill > 0 {
			line += statusStyle.Render(strings.Repeat(" ", fill))
		}
		return line
	}
	var line string
	if r := m.repoForCur(); r != nil {
		line = statusHiStyle.Render(m.t("git.prefix_branch")) + statusStyle.Render(r.Branch())
	}
	hint := m.t("git.branch_hint")
	fill := m.width - lipgloss.Width(line) - lipgloss.Width(hint)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line + hintStyle.Render(hint)
}

// fitPath keeps the tail of long paths (the file name matters most).
func (m Model) fitPath(p string, w int) string {
	r := []rune(p)
	if len(r) <= w {
		return p
	}
	if w < 1 {
		return ""
	}
	return m.g.ellipsis + string(r[len(r)-(w-1):])
}

// gitRailSep is the rail's right edge, the same rule the project tree draws and
// in the same focus colour: a panel and its neighbour should read as two rooms
// of one house, not as a list that floated in from nowhere.
func (m Model) gitRailSep() string {
	style := treeSepStyle
	if m.gitFocus {
		style = treeSepFocusStyle
	}
	return style.Render(m.g.vline)
}

// railTitle paints the row every left rail starts with: the panel's glyph, its
// name, and what it is counting. It is a band, not a line of text — the same
// reverse of the tab strip the active tab wears — so the eye can tell where the
// panel begins without counting columns.
func (m Model) railTitle(w int, icon, label string, count int, focused bool, sep string) string {
	name := icon + " " + strings.ToUpper(label)
	if count > 0 {
		name += " " + fmt.Sprint(count)
	}
	room := w - 1 // the trailing rule
	if runes := []rune(name); len(runes) > room {
		name = string(runes[:room])
	}
	if pad := room - lipgloss.Width(name); pad > 0 {
		name += strings.Repeat(" ", pad)
	}
	style := statusStyle
	if focused {
		style = statusHiStyle
	}
	return style.Render(name) + sep
}

// railEmptyLine is what a panel says when it has nothing to list. An empty rail
// with a title reads as "nothing here yet"; without one it reads as broken.
func (m Model) railEmptyLine(w int, text, sep string) string {
	line := " " + text
	if pad := w - 1 - lipgloss.Width(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return hintStyle.Render(line) + sep
}

func (m Model) gitPanel(h int) []string {
	if m.gitMode == gitModeLog {
		return m.gitLogPanel(h)
	}
	if m.gitMode == gitModeBranch {
		return m.branchPanel(h)
	}
	sep := m.gitRailSep()
	rows := []string{m.railTitle(gitPanelWidth, m.g.iconGit, m.t("git.title"), len(m.gitFiles), m.gitFocus, sep)}
	if len(m.gitRows) == 0 {
		rows = append(rows, m.railEmptyLine(gitPanelWidth, m.t("git.clean"), sep))
	}
	start := m.gitOffset
	end := start + m.gitListHeight()
	for i := start; i < end && len(rows) < h; i++ {
		r := m.gitRows[i]
		if r.kind == gitRowSection {
			rows = append(rows, m.gitSectionHeader(r))
			continue
		}
		fs := r.fs
		// One letter, not the porcelain pair: the section already says whether
		// the change is in the index, so the row only has to say what kind it is.
		mark := fs.Worktree
		if r.staged {
			mark = fs.Staging
		}
		if mark == vcs.StatusUntracked {
			mark = 'U'
		}
		path := m.fitPath(fs.Path, gitPanelWidth-4)
		plain := " " + string(mark) + " " + path
		pad := gitPanelWidth - 1 - lipgloss.Width(plain)
		if pad < 0 {
			pad = 0
		}
		line := plain + strings.Repeat(" ", pad)
		var cell string
		switch {
		case i == m.gitSel:
			cell = statusHiStyle.Render(line)
		case r.staged:
			styled := " " + gitAddStyle.Render(string(mark)) + " " + path
			cell = styled + strings.Repeat(" ", max(0, gitPanelWidth-1-lipgloss.Width(styled)))
		case fs.Worktree == vcs.StatusUntracked:
			styled := " " + hintStyle.Render(string(mark)) + " " + path
			cell = styled + strings.Repeat(" ", max(0, gitPanelWidth-1-lipgloss.Width(styled)))
		default:
			styled := " " + gitModStyle.Render(string(mark)) + " " + path
			cell = styled + strings.Repeat(" ", max(0, gitPanelWidth-1-lipgloss.Width(styled)))
		}
		rows = append(rows, cell+sep)
	}
	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", gitPanelWidth-1)+sep)
	}
	return rows
}

// gitSectionHeader paints the "Changes"/"Staged" boundary with its count and
// the key that acts on the whole section, so the section is a place and not
// just a caption.
func (m Model) gitSectionHeader(r gitRow) string {
	key := m.t("git.section_changes")
	if r.staged {
		key = m.t("git.section_staged")
	}
	label := m.g.collapse + " " + key + " " + fmt.Sprint(r.count)
	room := gitPanelWidth - 2
	if runes := []rune(label); len(runes) > room {
		label = string(runes[:room])
	}
	if pad := room - lipgloss.Width(label); pad > 0 {
		label += strings.Repeat(" ", pad)
	}
	return " " + railSectionStyle.Render(label) + m.gitRailSep()
}

func (m Model) gitLogPanel(h int) []string {
	sep := m.gitRailSep()
	rows := []string{m.railTitle(gitPanelWidth, m.g.iconGit, m.t("git.log_title"), len(m.gitLogEntries), m.gitFocus, sep)}
	start := m.gitLogOffset
	end := min(start+m.gitLogListHeight(), len(m.gitLogEntries))
	for i := start; i < end && len(rows) < h; i++ {
		entry := m.gitLogEntries[i]
		// Two-line entry: " hash  subject" on first line, "         author time" on second
		hashStr := entry.Hash
		subject := m.fitPath(entry.Subject, gitPanelWidth-lipgloss.Width(hashStr)-3)
		first := " " + gitAddStyle.Render(hashStr) + " " + subject
		// Pad first line
		visW := lipgloss.Width(first)
		if pad := gitPanelWidth - 1 - visW; pad > 0 {
			first += strings.Repeat(" ", pad)
		}
		// Second line: relative time + author
		relTime := entry.When.Format("Jan 02 15:04")
		if len(entry.Author) > 10 {
			entry.Author = entry.Author[:10]
		}
		second := " " + hintStyle.Render(entry.Author+" "+relTime)
		visW2 := lipgloss.Width(second)
		if pad := gitPanelWidth - 1 - visW2; pad > 0 {
			second += strings.Repeat(" ", pad)
		}

		if i == m.gitLogSel {
			rows = append(rows, statusHiStyle.Render(first)+sep)
			rows = append(rows, statusHiStyle.Render(second)+sep)
		} else {
			rows = append(rows, first+sep)
			rows = append(rows, second+sep)
		}
	}
	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", gitPanelWidth-1)+sep)
	}
	return rows
}

// diffViewRows renders the side-by-side HEAD vs buffer view: left column is
// the old text, right column the current text.
func (m Model) diffViewRows(h int) []string {
	return m.renderSideBySide(m.diffHeadLines, m.diffRightLines, m.diffRows, m.diffOffsetY, m.diffOffsetX, m.editorAreaWidth(), h, m.diffHeadSyntax, m.diffRightSyntax)
}

// renderSideBySide renders a two-column diff view. Used by git diff, AI inline
// review, and conflict preview. Pass nil for leftSyntax/rightSyntax to disable
// syntax highlighting.
func (m Model) renderSideBySide(leftLines, rightLines []string, diffRows []vcs.DiffRow, offsetY, offsetX, w, h int, leftSyntax, rightSyntax []syntax.HighlightedLine) []string {
	// A window narrower than two columns (or shorter than the panel stack) is
	// legal: the diff gets what there is, and a half-column is zero cells, not
	// a negative Repeat count.
	if w < 1 {
		w = 1
	}
	if h < 0 {
		h = 0
	}
	half := (w - 1) / 2

	numW := len(strconv.Itoa(max(len(leftLines), len(rightLines)))) + 1
	if numW < 3 {
		numW = 3
	}
	contentW := half - numW - 2 // number, space, marker, space
	if contentW < 1 {
		contentW = 1
	}

	sepStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	sep := sepStyle.Render(m.g.vline)

	rows := make([]string, h)
	for row := 0; row < h; row++ {
		idx := offsetY + row
		var left, right string
		if idx < len(diffRows) {
			dr := diffRows[idx]
			var ls, rs syntax.HighlightedLine
			if leftSyntax != nil && idx < len(leftSyntax) {
				ls = leftSyntax[idx]
			}
			if rightSyntax != nil && idx < len(rightSyntax) {
				rs = rightSyntax[idx]
			}
			left = renderDiffCell(leftLines, dr.Left, dr.Type, false, numW, contentW, offsetX, ls, m.syn)
			right = renderDiffCell(rightLines, dr.Right, dr.Type, true, numW, contentW, offsetX, rs, m.syn)
		} else {
			left = strings.Repeat(" ", half)
			right = strings.Repeat(" ", half)
		}
		rows[row] = padTo(left+sep+right, w)
	}
	return rows
}

func renderDiffCell(lines []string, lineIdx int, dt vcs.DiffType, rightSide bool, numW, contentW, offsetX int, syntaxLine syntax.HighlightedLine, syn *syntax.Highlighter) string {
	half := numW + 2 + contentW
	if lineIdx < 0 {
		return strings.Repeat(" ", half)
	}
	text := ""
	var runes []rune
	if lineIdx < len(lines) {
		runes = []rune(lines[lineIdx])
		lo := offsetX
		if lo > len(runes) {
			lo = len(runes)
		}
		hi := lo + contentW
		if hi > len(runes) {
			hi = len(runes)
		}
		runes = runes[lo:hi]
		text = string(runes)
	}
	marker := ' '
	var bg *lipgloss.Style
	switch dt {
	case vcs.DiffAdded:
		if rightSide {
			marker = '+'
			bg = &diffAddBg
		}
	case vcs.DiffDeleted:
		if !rightSide {
			marker = '-'
			bg = &diffDelBg
		}
	case vcs.DiffModified:
		marker = '~'
		bg = &diffModBg
	}

	// Build the prefix: line number + marker + space
	prefix := fmt.Sprintf("%*d %c ", numW-1, lineIdx+1, marker)
	needed := half - lipgloss.Width(prefix)
	if needed < 0 {
		needed = 0
	}

	if syntaxLine != nil || bg != nil {
		var out strings.Builder
		out.WriteString(prefix)
		// The tokens of a line come in runs: one style lookup and one lipgloss
		// render per run instead of per character.
		var lastToken syntax.Token
		var lastStyle lipgloss.Style
		haveLast := false
		runStart := 0
		runStyle := lipgloss.Style{}
		runKey := 0
		end := len(runes)
		if needed < end {
			end = needed
		}
		for i := 0; i < end; i++ {
			var st lipgloss.Style
			key := 1000
			if syntaxLine != nil && i+offsetX < len(syntaxLine) {
				tok := syntaxLine[i+offsetX]
				if !haveLast || tok != lastToken {
					lastToken = tok
					lastStyle = syn.StyleFor(tok)
					haveLast = true
				}
				st = lastStyle
				key = int(tok) + 1000
			}
			if bg != nil {
				st = st.Background(bg.GetBackground())
				key = -4
			}
			if i == 0 {
				runStyle = st
				runKey = key
				continue
			}
			if key != runKey {
				out.WriteString(runStyle.Render(string(runes[runStart:i])))
				runStart = i
				runStyle = st
				runKey = key
			}
		}
		if end > 0 {
			out.WriteString(runStyle.Render(string(runes[runStart:end])))
		}
		// Pad remaining space
		visW := lipgloss.Width(out.String())
		if pad := half - visW; pad > 0 {
			if bg != nil {
				out.WriteString(bg.Render(strings.Repeat(" ", pad)))
			} else {
				out.WriteString(strings.Repeat(" ", pad))
			}
		}
		return out.String()
	}

	cell := prefix + text
	if pad := half - len([]rune(cell)); pad > 0 {
		cell += strings.Repeat(" ", pad)
	}
	return cell
}

// diffCounts tallies the rows of the diff currently on screen.
func (m Model) diffCounts() (added, modified, deleted int) {
	for _, dr := range m.diffRows {
		switch dr.Type {
		case vcs.DiffAdded:
			added++
		case vcs.DiffModified:
			modified++
		case vcs.DiffDeleted:
			deleted++
		}
	}
	return added, modified, deleted
}

// diffInfo is the labelled part of the diff footer: what is being diffed and
// the tally, in the order it reads best when the tail survives truncation.
func (m Model) diffInfo() string {
	added, modified, deleted := m.diffCounts()
	modeTag := ""
	if m.gitMode == gitModeLog {
		modeTag = statusHiStyle.Render(m.t("git.log_tag")) + " "
	}
	return modeTag + statusHiStyle.Render(m.t("git.diff_label")) + statusStyle.Render(m.diffPath) +
		hintStyle.Render(m.t("git.diff_stats", added, modified, deleted))
}

// diffHint is the key hint that pairs with diffInfo.
func (m Model) diffHint() string {
	if m.gitDiffFocused {
		return m.t("git.diff_focus")
	}
	if m.gitMode == gitModeLog {
		return m.t("git.log_hint2")
	}
	return m.t("git.diff_hint")
}

// diffBottom is the footer of the full-screen diff viewer: the editor's own
// bottom row there, while the git panel's inline preview puts the same text on
// the application status line (see gitStatusLine).
func (m Model) diffBottom() string {
	line := m.diffInfo() + hintStyle.Render(m.diffHint())
	if fill := m.width - lipgloss.Width(line); fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) terminalPanel() []string {
	h, w := m.termPanelHeight(), m.width
	rows := make([]string, 0, h)
	for y := 0; y < h; y++ {
		var row terminalRow
		if y < len(m.termRows) {
			row = m.termRows[y]
		}
		cursorX := -1
		if m.termCursorOK && m.termCursorY == y {
			cursorX = m.termCursorX
		}
		selStart, selEnd := -1, -1
		if m.termSelActive {
			if s, e, ok := m.termSelRange(y, len(row.cells)); ok {
				selStart, selEnd = s, e
			}
		}
		rows = append(rows, renderTerminalRow(row, w, cursorX, selStart, selEnd))
	}
	return rows
}

// chatPanel renders the right-side AI chat rail: header with the model
// name, scrolling transcript, key hint and input line at the bottom.
func (m Model) chatPanel(h int) []string {
	w := m.chatPanelWidth()
	rows := make([]string, 0, h)

	model := m.chatModel
	if model == "" {
		model = m.t("ai.no_model")
	}
	header := statusHiStyle.Render(fmt.Sprintf(" AI "+m.g.dotSep+" %s ", m.fitPath(model, w-6)))
	if m.aiFallback {
		// Never let the panel look local while the traffic is not: the model
		// name alone ("openai") would be misleading.
		header += statusHiStyle.Render(" " + m.t("chat.fallback_badge") + " ")
	}
	if m.cfg.AI.AgentMode() == config.ModePlan {
		header += statusHiStyle.Render(" " + m.t("ai.mode_plan") + " ")
	}
	if m.chatBusy {
		header += statusStyle.Render(m.t("ai.streaming"))
	}
	if n := len(m.chatQueue); n > 0 {
		header += statusStyle.Render(fmt.Sprintf(" %s%d %s", m.g.dotSep, n, m.t("chat.queued_short")))
	}
	if n := len(m.chatThreads); n > 0 {
		pos := "new"
		if m.chatThreadPos >= 0 {
			pos = fmt.Sprintf("%d", m.chatThreadPos+1)
		}
		header += statusStyle.Render(fmt.Sprintf(" %s/%d", pos, n))
	}
	if fill := w - lipgloss.Width(header); fill > 0 {
		header += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, header)

	showButtons := h >= 5
	total := len(m.chatRows)
	start, bodyH := m.chatBodyRange(total)
	// Scrollbar: a one-column track on the right edge of the body with a
	// thumb showing where the visible window sits inside the transcript.
	maxTop := total - bodyH
	sbOn := maxTop > 0
	thumbH, thumbTop := 0, 0
	if sbOn {
		thumbH = bodyH * bodyH / total
		if thumbH < 1 {
			thumbH = 1
		}
		thumbTop = start * (bodyH - thumbH) / maxTop
	}
	sbCell := func(rel int) string {
		if !sbOn {
			return " "
		}
		if rel >= thumbTop && rel < thumbTop+thumbH {
			return chatScrollThumbStyle.Render(m.g.progFull)
		}
		return hintStyle.Render(m.g.vline)
	}
	for i := start; i < start+bodyH; i++ {
		body := strings.Repeat(" ", w-1)
		if i >= 0 && i < total {
			var st lipgloss.Style
			switch m.chatRows[i].kind {
			case "label-you":
				st = chatUserLabelStyle
			case "user":
				st = chatUserTextStyle
			case "label-ai":
				st = chatAILabelStyle
			case "ai":
				st = chatAITextStyle
			case "ai-code":
				st = chatMDCodeStyle
			case "ai-head":
				st = chatMDHeadStyle
			case "ai-quote":
				st = chatMDQuoteStyle
			case "label-tool":
				st = chatToolLabelStyle
			case "tool":
				st = chatToolTextStyle
			case "label-todo":
				st = chatTodoLabelStyle
			case "todo":
				st = chatTodoTextStyle
			case "todo-done":
				st = chatTodoDoneStyle
			case "notice":
				st = chatNoticeStyle
			case "check-label":
				st = chatToolLabelStyle
			case "check":
				st = chatNoticeStyle
			case "err":
				st = gitDelStyle
			default:
				st = hintStyle
			}
			var line string
			if rich := m.chatRows[i].rich; len(rich) > 0 {
				for _, seg := range rich {
					line += seg.style.Render(seg.text)
				}
			} else {
				line = st.Render(m.chatRows[i].text)
			}
			if m.chatSelActive && m.chatRows[i].kind != "user" &&
				m.chatRows[i].kind != "user-top" && m.chatRows[i].kind != "user-bot" {
				// A selected row renders as plain text with the covered range
				// highlighted; styled segments give way for the duration.
				// User rows handle their own highlight inside the bubble.
				plain := []rune(chatRowPlain(m.chatRows[i]))
				if c0, c1, ok := m.chatSelRange(i, len(plain)); ok {
					line = st.Render(string(plain[:c0])) +
						chatSelStyle.Render(string(plain[c0:c1])) +
						st.Render(string(plain[c1:]))
				}
			}
			row := m.chatRows[i]
			switch row.kind {
			case "user-top", "user-bot":
				left, right := m.g.boxTL, m.g.boxTR
				if row.kind == "user-bot" {
					left, right = m.g.boxBL, m.g.boxBR
				}
				rule := chatUserBorderStyle.Render(left + strings.Repeat(m.g.hline, row.w+2) + right)
				body = strings.Repeat(" ", max(0, w-1-lipgloss.Width(rule))) + rule
			case "user":
				// Chat look: the message is a right-aligned bubble with a drawn
				// border, so it reads as a block even where a background colour
				// is invisible. The selection highlights inside the bubble.
				mid := append([]rune{' '}, []rune(row.text)...)
				for len(mid) < row.w+1 {
					mid = append(mid, ' ')
				}
				mid = append(mid, ' ')
				text := chatUserBubbleStyle.Render(string(mid))
				if m.chatSelActive {
					if c0, c1, ok := m.chatSelRange(i, len(mid)); ok {
						text = chatUserBubbleStyle.Render(string(mid[:c0])) +
							chatSelStyle.Render(string(mid[c0:c1])) +
							chatUserBubbleStyle.Render(string(mid[c1:]))
					}
				}
				box := chatUserBorderStyle.Render(m.g.vline) + text + chatUserBorderStyle.Render(m.g.vline)
				body = strings.Repeat(" ", max(0, w-1-(row.w+4))) + box
			default:
				if chatAIBarKind(row.kind) {
					// The assistant speaks from a coloured gutter bar rather than
					// under a per-message label row.
					bar := chatAIBarStyle.Render(m.g.chatBar) + " "
					body = strings.Repeat(" ", chatBodyPad) + bar + line +
						strings.Repeat(" ", max(0, w-1-chatBodyPad-chatAIBarWidth-lipgloss.Width(line)))
				} else {
					body = strings.Repeat(" ", chatBodyPad) + line +
						strings.Repeat(" ", max(0, w-1-chatBodyPad-lipgloss.Width(line)))
				}
			}
		}
		rows = append(rows, body+sbCell(i-start))
	}

	if showButtons {
		rows = append(rows, m.chatButtonsString())
	}

	inputTextW := w - 4 // " ❯ " (3) + cursor (1)
	if inputTextW < 1 {
		inputTextW = 1
	}
	inputLines := wrapRunes(string(m.chatIn), inputTextW)
	if len(inputLines) == 0 {
		inputLines = []string{""}
	}
	for i, line := range inputLines {
		var input string
		if i == 0 {
			input = statusHiStyle.Render(" " + m.g.iconTerm + " ")
		} else {
			input = statusHiStyle.Render("   ")
		}
		input += statusStyle.Render(line)
		if i == len(inputLines)-1 {
			input += cursorStyle.Render(" ")
			if m.chatBusy {
				input += hintStyle.Render("⋯")
			}
		}
		if fill := w - lipgloss.Width(input); fill > 0 {
			input += statusStyle.Render(strings.Repeat(" ", fill))
		}
		rows = append(rows, input)
	}
	return rows
}

func (m Model) conflictLine() string {
	fname := filepath.Base(m.conflictPath)
	line := statusHiStyle.Render(m.t("conflict.label")) + statusStyle.Render(fmt.Sprintf(m.t("conflict.msg"), fname))
	if len(m.conflictRows) > 0 {
		added, modified, deleted := 0, 0, 0
		for _, dr := range m.conflictRows {
			switch dr.Type {
			case vcs.DiffAdded:
				added++
			case vcs.DiffModified:
				modified++
			case vcs.DiffDeleted:
				deleted++
			}
		}
		line += hintStyle.Render(fmt.Sprintf("  +%d ~%d -%d", added, modified, deleted))
		line += hintStyle.Render(m.t("conflict.scroll"))
	}
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) searchLine() string {
	line := statusHiStyle.Render(m.t("search.label")) + statusStyle.Render(string(m.searchQuery)) + cursorStyle.Render(" ")
	if m.searchRegex {
		line += hintStyle.Render(m.t("search.regex_on"))
	}
	if m.searchRegexBad() {
		line += hintStyle.Render(m.t("search.bad_regex"))
	}
	if len(m.searchQuery) > 0 {
		if m.searchTotalMatches > 0 {
			line += hintStyle.Render(fmt.Sprintf(" [%d/%d]", m.searchMatchIdx+1, m.searchTotalMatches))
		} else {
			line += hintStyle.Render(m.t("search.none"))
		}
	}
	line += hintStyle.Render(m.t("search.hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) gotoLine() string {
	line := statusHiStyle.Render(m.t("goto.label")) + statusStyle.Render(string(m.gotoIn)) + cursorStyle.Render(" ")
	line += hintStyle.Render(m.t("goto.hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) replaceLine() string {
	findPart := statusHiStyle.Render(m.t("replace.find")) + statusStyle.Render(string(m.searchQuery))
	if m.replaceFocusFind {
		findPart += cursorStyle.Render(" ")
	} else {
		findPart += " "
	}

	repPart := statusHiStyle.Render(m.t("replace.with")) + statusStyle.Render(string(m.replaceWith))
	if !m.replaceFocusFind {
		repPart += cursorStyle.Render(" ")
	} else {
		repPart += " "
	}

	line := findPart + repPart
	if len(m.searchQuery) > 0 {
		if m.searchTotalMatches > 0 {
			line += hintStyle.Render(fmt.Sprintf(" [%d/%d]", m.searchMatchIdx+1, m.searchTotalMatches))
		} else {
			line += hintStyle.Render(m.t("search.none"))
		}
	}
	line += hintStyle.Render(m.t("replace.hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) aiInlinePrompt() string {
	label := m.t("ai.instr")
	line := statusHiStyle.Render(label) + hintStyle.Render(m.t("ai.instr_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) aiInlineExtraRows() int {
	if !m.aiInlineOpen {
		return 0
	}
	w := m.width - lipgloss.Width(m.t("ai.instr")) - 1
	if w < 1 {
		w = 1
	}
	n := len(wrapRunes(string(m.aiInlineInput), w))
	if n < 1 {
		n = 1
	}
	return n
}

func (m Model) aiInlineInputRender() []string {
	labelW := lipgloss.Width(m.t("ai.instr"))
	inputTextW := m.width - labelW - 1
	if inputTextW < 1 {
		inputTextW = 1
	}
	lines := wrapRunes(string(m.aiInlineInput), inputTextW)
	if len(lines) == 0 {
		lines = []string{""}
	}
	var out []string
	for i, line := range lines {
		var row string
		if i == 0 {
			row = statusHiStyle.Render(m.t("ai.instr"))
		} else {
			row = statusHiStyle.Render(strings.Repeat(" ", labelW))
		}
		row += statusStyle.Render(line)
		if i == len(lines)-1 {
			row += cursorStyle.Render(" ")
		}
		if fill := m.width - lipgloss.Width(row); fill > 0 {
			row += statusStyle.Render(strings.Repeat(" ", fill))
		}
		out = append(out, row)
	}
	return out
}

// aiFixPrompt renders the input bar for the LSP/AI fix instruction prompt.
func (m Model) aiFixPrompt() string {
	line := statusHiStyle.Render(m.t("ai.fix_instr")) + hintStyle.Render(m.t("ai.fix_instr_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) aiFixExtraRows() int {
	if !m.aiFixOpen {
		return 0
	}
	w := m.width - lipgloss.Width(m.t("ai.fix_instr")) - 1
	if w < 1 {
		w = 1
	}
	n := len(wrapRunes(string(m.aiFixInput), w))
	if n < 1 {
		n = 1
	}
	return n
}

func (m Model) aiFixInputRender() []string {
	labelW := lipgloss.Width(m.t("ai.fix_instr"))
	inputTextW := m.width - labelW - 1
	if inputTextW < 1 {
		inputTextW = 1
	}
	lines := wrapRunes(string(m.aiFixInput), inputTextW)
	if len(lines) == 0 {
		lines = []string{""}
	}
	var out []string
	for i, line := range lines {
		var row string
		if i == 0 {
			row = statusHiStyle.Render(m.t("ai.fix_instr"))
		} else {
			row = statusHiStyle.Render(strings.Repeat(" ", labelW))
		}
		row += statusStyle.Render(line)
		if i == len(lines)-1 {
			row += cursorStyle.Render(" ")
		}
		if fill := m.width - lipgloss.Width(row); fill > 0 {
			row += statusStyle.Render(strings.Repeat(" ", fill))
		}
		out = append(out, row)
	}
	return out
}

// aiFixBusyLine renders the streaming status while the AI is fixing the file.
func (m Model) aiFixBusyLine() string {
	preview := m.aiFixProposal
	if len(preview) > 60 {
		preview = preview[:60] + "..."
	}
	line := statusHiStyle.Render(m.t("ai.fix_streaming")) + hintStyle.Render(preview)
	hint := "  (Esc to cancel)"
	line += hintStyle.Render(hint)
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// aiFixReviewBottom renders the diff-review hint bar for the AI fix.
func (m Model) aiFixReviewBottom() string {
	added, modified, deleted := 0, 0, 0
	for _, dr := range m.aiFixReviewRows {
		switch dr.Type {
		case vcs.DiffAdded:
			added++
		case vcs.DiffModified:
			modified++
		case vcs.DiffDeleted:
			deleted++
		}
	}
	line := statusHiStyle.Render(m.t("ai.diff")) +
		hintStyle.Render(fmt.Sprintf("  +%d ~%d -%d", added, modified, deleted)) +
		hintStyle.Render(m.t("ai.fix_review_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) aiInlineBusyLine() string {
	preview := m.aiInlineProposal
	if len(preview) > 60 {
		preview = preview[:60] + "..."
	}
	line := statusHiStyle.Render(m.t("ai.thinking")) + hintStyle.Render(preview)
	hint := "  (Esc to cancel)"
	line += hintStyle.Render(hint)
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) aiReviewBottom() string {
	added, modified, deleted := 0, 0, 0
	for _, dr := range m.aiReviewRows {
		switch dr.Type {
		case vcs.DiffAdded:
			added++
		case vcs.DiffModified:
			modified++
		case vcs.DiffDeleted:
			deleted++
		}
	}
	line := statusHiStyle.Render(m.t("ai.diff")) +
		hintStyle.Render(fmt.Sprintf("  +%d ~%d -%d", added, modified, deleted)) +
		hintStyle.Render(m.t("ai.review_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) finderPanel() []string {
	rows := make([]string, 0, len(m.finderHits)+1)
	for i, hit := range m.finderHits {
		label := " " + hit + " "
		if i == m.finderSel {
			rows = append(rows, statusHiStyle.Render(label))
		} else {
			rows = append(rows, statusStyle.Render(label))
		}
	}
	line := statusHiStyle.Render(m.t("finder.prompt")) + statusStyle.Render(string(m.finderQ)) + cursorStyle.Render(" ")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, line)
	return rows
}

func (m Model) lspActionsExtraRows() int {
	if !m.lspActionsOpen {
		return 0
	}
	n := len(m.lspActions)
	if n > lspActionsVisible {
		n = lspActionsVisible
	}
	return n + 2 // divider + title
}

// m10PanelExtraRows is the height the references and outline panels add —
// the same shape as lspActionsExtraRows (divider + title + the visible
// window). The hover panel is a one-row overlay handled by contextBottomRow.
func (m Model) m10PanelExtraRows() int {
	const visible = 10
	if m.refsOpen {
		n := len(m.refs)
		if n > visible {
			n = visible
		}
		return n + 2
	}
	if m.outlineOpen {
		n := len(m.outline)
		if n > 12 {
			n = 12
		}
		return n + 2
	}
	if m.modelPickOpen {
		n := len(m.modelPick)
		if n > 12 {
			n = 12
		}
		return n + 2
	}
	return 0
}

// lspRenameInputRender is the rename prompt line (Enter fires, Esc cancels).
func (m Model) lspRenameInputRender() string {
	line := statusHiStyle.Render(m.t("rename.prompt")) +
		statusStyle.Render(string(m.lspRenameIn)) + cursorStyle.Render(" ") +
		hintStyle.Render(m.t("rename.hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// lspActionsPanel renders the code actions list: a title plus the visible
// window of actions.
func (m Model) lspActionsPanel() []string {
	rows := make([]string, 0, len(m.lspActions)+1)
	title := statusHiStyle.Render(" " + m.t("actions.title"))
	fill := m.width - lipgloss.Width(title)
	if fill > 0 {
		title += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, title)
	n := len(m.lspActions)
	end := m.lspActionsOff + lspActionsVisible
	for i := m.lspActionsOff; i < end && i < n; i++ {
		label := padTo(" "+m.lspActions[i].Title+" ", m.width)
		if i == m.lspActionsSel {
			rows = append(rows, statusHiStyle.Render(label))
		} else {
			rows = append(rows, statusStyle.Render(label))
		}
	}
	return rows
}

// hoverPanel renders the shared text panel — the server's markdown for a hover,
// the stderr tail for the language server's log — as plain lines clipped to the
// pane width, with a hint row naming the close key. One panel, two titles: the
// shape is the same, and a second overlay would be a second set of keys for the
// reader to learn.
func (m Model) hoverPanel() []string {
	rows := make([]string, 0, len(m.hoverText)+2)
	titleKey := "hover.title"
	if m.hoverLabel != "" {
		titleKey = m.hoverLabel
	}
	title := statusHiStyle.Render(" " + m.t(titleKey))
	fill := m.width - lipgloss.Width(title)
	if fill > 0 {
		title += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, title)
	body := m.hoverWrappedLines()
	if max := m.hoverBodyRows(); len(body) > max {
		// A text that does not fit is cut and says so: the panel has no
		// scroll, and a silent cut is indistinguishable from a short answer.
		body = append(body[:max-1], m.t("hover.more"))
	}
	for _, ln := range body {
		rows = append(rows, statusStyle.Render(" "+ln))
	}
	hint := hintStyle.Render(" " + m.t("hover.hint"))
	fill = m.width - lipgloss.Width(hint)
	if fill > 0 {
		hint += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, hint)
	return rows
}

// hoverWrappedLines is the panel's body wrapped to the pane width. The height
// reservation and the paint both read it, so the panel can never draw more rows
// than the editor gave it — the overflow used to go off the bottom of the
// screen, taking the status bar with it.
func (m Model) hoverWrappedLines() []string {
	w := m.width - 2
	if w < 8 {
		w = 8
	}
	out := make([]string, 0, len(m.hoverText))
	for _, ln := range m.hoverText {
		r := []rune(ln)
		if len(r) == 0 {
			out = append(out, "")
			continue
		}
		for len(r) > 0 {
			cut := len(r)
			if cut > w {
				cut = w
			}
			out = append(out, string(r[:cut]))
			r = r[cut:]
		}
	}
	return out
}

// hoverBudget is the most rows the panel may take: half the terminal, so the
// buffer it explains stays visible, and never less than a title and one line.
func (m Model) hoverBudget() int {
	b := m.height / 2
	if b < 4 {
		b = 4
	}
	return b
}

// hoverBodyRows is the room left for the body once the title and the hint have
// their two rows.
func (m Model) hoverBodyRows() int {
	b := m.hoverBudget() - 2
	if b < 1 {
		b = 1
	}
	return b
}

// hoverExtraRows is what the panel takes out of the editor area, in the shape
// viewHeight subtracts: title, body and hint, capped at the budget.
func (m Model) hoverExtraRows() int {
	if !m.hoverOpen {
		return 0
	}
	n := len(m.hoverWrappedLines()) + 2
	if b := m.hoverBudget(); n > b {
		n = b
	}
	return n
}

// symKindGlyph renders a symbol kind as a one-cell glyph (the common kinds)
// or "·" for the rest. The numbers are the LSP SymbolKind values: 6 is a
// method and 11 an interface, which is the pair the outline meets most often
// and the pair a shifted table gets wrong without anything failing loudly.
func (m Model) symKindGlyph(kind int) string {
	switch kind {
	case 2: // Module
		return "M"
	case 3: // Namespace
		return "n"
	case 5: // Class
		return "C"
	case 6: // Method
		return "m"
	case 8: // Field
		return "F"
	case 9: // Constructor
		return "c"
	case 10: // Enum
		return "E"
	case 11: // Interface
		return "I"
	case 12: // Function
		return "f"
	case 13: // Variable
		return "v"
	case 14: // Constant
		return "k"
	case 23: // Struct
		return "S"
	}
	return "·"
}

// refsPanel renders the references list: one row per usage, path:line prefix
// kept narrow so the code line reads first.
func (m Model) refsPanel() []string {
	rows := make([]string, 0, len(m.refs)+1)
	title := statusHiStyle.Render(" " + m.t("refs.title"))
	fill := m.width - lipgloss.Width(title)
	if fill > 0 {
		title += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, title)
	const visible = 10
	n := len(m.refs)
	end := m.refsOff + visible
	for i := m.refsOff; i < end && i < n; i++ {
		loc := m.refs[i]
		where := loc.Path + ":" + itoa(loc.Line+1)
		label := " " + where + "  "
		if i == m.refsSel {
			rows = append(rows, statusHiStyle.Render(padTo(label, m.width)))
		} else {
			rows = append(rows, statusStyle.Render(padTo(label, m.width)))
		}
	}
	return rows
}

// outlinePanel renders the symbol list: kind glyph, name, and the line number.
func (m Model) outlinePanel() []string {
	rows := make([]string, 0, len(m.outline)+1)
	title := statusHiStyle.Render(" " + m.t("outline.title"))
	fill := m.width - lipgloss.Width(title)
	if fill > 0 {
		title += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, title)
	const visible = 12
	n := len(m.outline)
	end := m.outlineOff + visible
	for i := m.outlineOff; i < end && i < n; i++ {
		sym := m.outline[i]
		label := " " + m.symKindGlyph(sym.Kind) + " " + sym.Name + "  :" + itoa(sym.Line+1)
		if sym.Detail != "" {
			label += " " + sym.Detail
		}
		if i == m.outlineSel {
			rows = append(rows, statusHiStyle.Render(padTo(label, m.width)))
		} else {
			rows = append(rows, statusStyle.Render(padTo(label, m.width)))
		}
	}
	return rows
}

// itoa is a tiny strconv.Itoa alias for the panel formatters.
func itoa(n int) string { return strconv.Itoa(n) }

// projListRow renders row i of the panel list: a hit in Find in Project, a
// previewed file in Replace in Project.
func (m Model) projListRow(i int) string {
	if m.projSearchRepl {
		return m.projReplRow(i)
	}
	return m.projSearchRow(i)
}

// projReplPromptRows is the extra prompt line Replace in Project adds for the
// replacement text.
func (m Model) projReplPromptRows() int {
	if m.projSearchRepl {
		return 1
	}
	return 0
}

func (m Model) projSearchExtraRows() int {
	if !m.projSearchOpen {
		return 0
	}
	n := m.projListLen()
	if n > projSearchVisible {
		n = projSearchVisible
	}
	extra := 0
	if m.projGlobOpen {
		extra = 1
	}
	return n + 3 + extra + m.projReplPromptRows() // divider + prompt row(s) + hint row
}

func (m Model) projSearchPanel() []string {
	rows := make([]string, 0, projSearchVisible+4)
	n := m.projListLen()
	if n > 0 {
		end := m.projSearchOff + projSearchVisible
		for i := m.projSearchOff; i < end && i < n; i++ {
			rows = append(rows, m.projListRow(i))
		}
	} else if len(m.projSearchQ) > 0 {
		rows = append(rows, statusStyle.Render(padTo(" "+m.projSearchStatus()+" ", m.width)))
	}
	rows = append(rows, m.projSearchPromptLine())
	if m.projSearchRepl {
		rows = append(rows, m.projReplPromptLine())
	}
	if m.projGlobOpen {
		rows = append(rows, m.projGlobPromptLine())
	}
	rows = append(rows, hintStyle.Render(padTo(m.projSearchHint(), m.width)))
	return rows
}

// projGlobPromptLine is the include/exclude pair. Both fields share one row so
// the panel grows by a single line; the focused one carries the cursor block
// the query prompt already uses.
func (m Model) projGlobPromptLine() string {
	field := func(label string, text []rune, focused bool) string {
		line := statusHiStyle.Render(m.t(label)) + statusStyle.Render(string(text))
		if focused {
			line += cursorStyle.Render(" ")
		} else {
			line += statusStyle.Render(" ")
		}
		return line
	}
	line := field("psearch.glob_files", m.projSearchInc, m.projGlobField == 0) +
		field("psearch.glob_skip", m.projSearchExc, m.projGlobField == 1)
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) projSearchPromptLine() string {
	label := "psearch.prompt"
	if m.projSearchRepl {
		label = "psearch.repl_prompt"
	}
	line := statusHiStyle.Render(m.t(label)) + statusStyle.Render(string(m.projSearchQ))
	if m.projSearchInput && !(m.projSearchRepl && m.projReplStep == 1) {
		line += cursorStyle.Render(" ")
	} else {
		line += statusStyle.Render(" ")
	}
	if m.projSearchRegex {
		line += hintStyle.Render(m.t("search.regex_on"))
	}
	line += hintStyle.Render(m.projSearchStatus())
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) projSearchRow(i int) string {
	h := m.projSearchHits[i]
	prefix := fmt.Sprintf(" %s:%d: ", h.path, h.line+1)
	avail := m.width - lipgloss.Width(prefix) - 1
	runes := []rune(strings.TrimRight(h.text, "\r\n"))
	if avail < 1 {
		avail = 1
	}
	if lipgloss.Width(string(runes)) > avail {
		// Rune-typed cut: the list is plain left-to-right text, and the
		// prefix already accounts for its own double width.
		for len(runes) > 0 && lipgloss.Width(string(runes)) > avail {
			runes = runes[:len(runes)-1]
		}
	}
	label := padTo(prefix+string(runes)+" ", m.width)
	if i == m.projSearchSel {
		return statusHiStyle.Render(label)
	}
	return statusStyle.Render(label)
}

// folderPanel renders the built-in folder picker: a path header, the
// directory listing (row 0 is always the parent), and a hint line.
func (m Model) folderPanel() []string {
	rows := make([]string, 0, folderVisible+2)
	head := statusHiStyle.Render(" " + m.t("folder.title") + m.folderPath + " ")
	fill := m.width - lipgloss.Width(head)
	if fill > 0 {
		head += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, head)

	// Row 0: parent directory.
	upLabel := m.t("folder.up")
	if m.folderSel == 0 {
		rows = append(rows, statusHiStyle.Render(padTo(" "+upLabel+" ", m.width)))
	} else {
		rows = append(rows, statusStyle.Render(padTo(" "+upLabel+" ", m.width)))
	}

	// Rows 1+: entries from the current directory.
	if len(m.folderEntries) == 0 {
		rows = append(rows, statusStyle.Render(padTo(" "+m.t("folder.empty")+" ", m.width)))
	} else {
		end := m.folderOffset + folderVisible
		if start := m.folderOffset; start < len(m.folderEntries) {
			if end > len(m.folderEntries) {
				end = len(m.folderEntries)
			}
			for i := start; i < end; i++ {
				e := m.folderEntries[i]
				label := " " + m.g.expand + " " + e.name + "/"
				if !e.dir {
					label = "   " + e.name
				}
				label = padTo(label+" ", m.width)
				if m.folderSel == i+1 {
					rows = append(rows, statusHiStyle.Render(label))
				} else if e.dir {
					rows = append(rows, statusStyle.Render(label))
				} else {
					rows = append(rows, hintStyle.Render(label))
				}
			}
		}
	}

	// Hint line.
	hint := statusStyle.Render(m.t("folder.hint"))
	fill = m.width - lipgloss.Width(hint)
	if fill > 0 {
		hint += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, hint)
	return rows
}

// Run keys for the line painting. The syntax tokens are non-negative, the
// overrides use negative keys, so a run of equal key always has one style.
const (
	matchStyleKey        = -1
	selectionStyleKey    = -2
	cursorStyleKey       = -3
	bracketMatchStyleKey = -4
)

// styleKey returns the run key of an expanded position: the syntax token of
// the character, shifted so it cannot collide with the override keys.
func styleKey(tokens []syntax.Token, i int) int {
	if i < len(tokens) {
		return int(tokens[i]) + 1000
	}
	return 1000
}

// diagSpan is one diagnostic's range on one display line, in expanded-cell
// coordinates, with the severity that decides the colour of the underline.
type diagSpan struct {
	start int
	end   int
	sev   int
}

// diagSpans maps a file's diagnostics onto one line. A range that spans
// several lines is clamped to the ones this row covers, and a zero-width range
// (a caret between two tokens, which servers send for "here is the problem")
// still marks one cell: an underline of nothing is the one thing a reader
// cannot see.
func diagSpans(diags []lsp.Diagnostic, ln int, rawToExp []int, rawLen int) []diagSpan {
	if len(diags) == 0 || len(rawToExp) == 0 {
		return nil
	}
	var out []diagSpan
	for _, d := range diags {
		startLine, endLine := d.Line, d.EndLine
		if endLine < startLine {
			// A server that leaves EndLine out means a single line.
			endLine = startLine
		}
		if ln < startLine || ln > endLine {
			continue
		}
		c0, c1 := 0, rawLen
		if ln == startLine {
			c0 = d.Col
		}
		if ln == endLine {
			c1 = d.EndCol
		}
		if c0 < 0 {
			c0 = 0
		}
		if c0 > rawLen {
			c0 = rawLen
		}
		if c1 < c0 {
			c1 = c0
		}
		if c1 > rawLen {
			c1 = rawLen
		}
		if c0 == c1 {
			// Zero width: mark the character the position points at.
			if c1 < rawLen {
				c1++
			} else if c0 > 0 {
				c0--
			}
		}
		if c0 == c1 {
			continue // an empty line has no cell to mark
		}
		sev := d.Severity
		if sev < 1 || sev > 4 {
			// The LSP makes severity optional; a diagnostic with none is still
			// a complaint, and drawing it as a hint would undersell it.
			sev = 1
		}
		out = append(out, diagSpan{start: rawToExp[c0], end: rawToExp[c1], sev: sev})
	}
	return out
}

// diagSpansForCell reports the worst severity covering a cell, 0 when none
// does. "Worst" is the lowest number: an error under a warning keeps its red.
func diagSpansForCell(spans []diagSpan, i int) int {
	sev := 0
	for _, s := range spans {
		if i < s.start || i >= s.end {
			continue
		}
		if sev == 0 || s.sev < sev {
			sev = s.sev
		}
	}
	return sev
}

// squiggleColorIndex is the urgency colour shared by the gutter mark and the
// in-line underline, so the same error is one red in both places.
func squiggleColorIndex(sev int) string {
	switch sev {
	case 2:
		return "214"
	case 3, 4:
		return "111"
	}
	return "196"
}

// The squiggle is two raw SGR sequences wrapped around an already-rendered run,
// not a lipgloss underline: a lipgloss style with an underline set routes every
// *rune* of the string through its own Styled call (it has to, to give spaces a
// separate style), which is exactly the per-character painting the run
// splitter exists to avoid. 4:3 is a curly underline — terminals that know only
// SGR 4 draw a straight one, and the colour is what carries the meaning there.
// 58 is the underline's own colour, so a red squiggle under a green string
// stays red instead of borrowing the token's foreground.
const (
	squiggleUnderline = "\x1b[4:3m"
	squiggleAxisReset = "\x1b[24m"
)

func squiggleOn(sev int) string {
	return squiggleUnderline + "\x1b[58;5;" + squiggleColorIndex(sev) + "m"
}

func squiggleOff() string { return "\x1b[59m" + squiggleAxisReset }

// renderLine paints one buffer line with the squiggles its file's diagnostics
// ask for. The pane loop has the diagnostics already and calls renderLineDiags
// directly, so a screen of forty rows does not resolve the same path forty
// times.
func (m Model) renderLine(p *pane, t *tab, ln, w int, activePane bool, syntaxLines []syntax.HighlightedLine, pinned bool) string {
	return m.renderLineDiags(p, t, ln, w, activePane, syntaxLines, pinned, m.diagsForTab(t))
}

// diagsForTab is the diagnostics list of one file, keyed by its absolute path
// the way the diagnostic channel stores it.
func (m Model) diagsForTab(t *tab) []lsp.Diagnostic {
	if t == nil || t.path == "" {
		return nil
	}
	abs, err := filepath.Abs(t.path)
	if err != nil {
		return nil
	}
	return m.diags[abs]
}

func (m Model) renderLineDiags(p *pane, t *tab, ln, w int, activePane bool, syntaxLines []syntax.HighlightedLine, pinned bool, diags []lsp.Diagnostic) string {
	if w <= 0 || ln >= t.buf.LineCount() {
		return ""
	}
	raw := t.buf.LineAt(ln)
	var rawTokens syntax.HighlightedLine
	if ln < len(syntaxLines) {
		rawTokens = syntaxLines[ln]
	}

	// Highlight the line the debuggee is stopped on, so the execution point is
	// visible at a glance (not just the ▶ gutter mark). dapCurLine is 1-based.
	isDebugLine := activePane && m.dapRunState == dapStopped && m.dapCurPath != "" &&
		m.dapCurPath == t.path && m.dapCurLine > 0 && ln == m.dapCurLine-1

	// Expand tabs
	tabW := m.tabStop(t)
	exp := make([]rune, 0, len(raw))
	expStyles := make([]lipgloss.Style, 0, len(raw))
	expTokens := make([]syntax.Token, 0, len(raw))
	rawToExp := make([]int, len(raw)+1)

	// The tokens of a line come in runs, so the style of a run is looked up
	// once instead of once per character.
	var lastToken syntax.Token
	var lastStyle lipgloss.Style
	haveLast := false

	for i, r := range raw {
		rawToExp[i] = len(exp)
		if r == '\r' {
			continue
		}
		var st lipgloss.Style
		var tok syntax.Token
		if i < len(rawTokens) {
			tok = rawTokens[i]
			if !haveLast || tok != lastToken {
				lastToken = tok
				lastStyle = m.syn.StyleFor(tok)
				haveLast = true
			}
			st = lastStyle
		}
		if r == '\t' {
			for k := 0; k < tabW; k++ {
				exp = append(exp, ' ')
				expStyles = append(expStyles, st)
				expTokens = append(expTokens, tok)
			}
		} else {
			exp = append(exp, r)
			expStyles = append(expStyles, st)
			expTokens = append(expTokens, tok)
		}
	}
	rawToExp[len(raw)] = len(exp)

	// The squiggles are computed once per row, in expanded coordinates, and
	// then looked up per cell: a diagnostic range is a span of the buffer, not
	// of the screen, so the window below does not have to reconsider it.
	var spans []diagSpan
	if !pinned && len(diags) > 0 {
		spans = diagSpans(diags, ln, rawToExp, len(raw))
	}

	// Apply the execution-point line highlight under the existing syntax
	// foreground so the stopped line glows without muting its colors.
	if isDebugLine {
		for i := range expStyles {
			expStyles[i] = dapLineStyle.Inherit(expStyles[i])
		}
	}

	// Search match highlighting
	type matchInfo struct {
		start int
		end   int
		isCur bool
	}
	var matches []matchInfo
	if !pinned && len(m.searchQuery) > 0 {
		curCol := t.buf.Col()
		for _, sm := range m.matchRanges(raw) {
			expStart := rawToExp[sm.col]
			expEnd := rawToExp[sm.col+sm.length]
			// The current match is the one the cursor sits anywhere inside,
			// not only at its first rune.
			isCur := ln == t.buf.CurLine() && sm.col <= curCol && curCol < sm.col+sm.length
			matches = append(matches, matchInfo{start: expStart, end: expEnd, isCur: isCur})
		}
	}

	// All cursor positions and per-cursor selections on this line (active pane
	// only). Secondary cursors render as reverse cells; their selections use
	// the normal selection style.
	var carets []int
	var selRanges [][2]int
	if activePane {
		for _, c := range t.buf.Cursors() {
			if c.Line != ln {
				continue
			}
			if c.Col <= len(raw) {
				carets = append(carets, rawToExp[c.Col])
			} else if len(raw) >= 0 {
				carets = append(carets, rawToExp[len(raw)])
			}
			if c.From != c.To {
				cf, ct := c.From, c.To
				if cf > len(raw) {
					cf = len(raw)
				}
				if ct > len(raw) {
					ct = len(raw)
				}
				selRanges = append(selRanges, [2]int{rawToExp[cf], rawToExp[ct]})
			}
		}
	}

	// Visible window
	start := p.offsetX
	if start > len(exp) {
		start = len(exp)
	}
	end := start + w
	if end > len(exp) {
		end = len(exp)
	}

	// Selection range. A pinned context row is not part of the editable view:
	// it carries no selection and no caret, only the line's syntax.
	selStart := -1
	selEnd := -1
	if !pinned && t.buf.HasSelection() {
		if t.buf.IsColumnSelection() {
			// A rectangle highlights one cell per row, not the span between its
			// corners — ColumnCell clamps to this row and says when it is empty.
			if f, to, ok := t.buf.ColumnCell(ln); ok {
				selStart = rawToExp[f]
				selEnd = rawToExp[to]
			}
		} else {
			sl, sc, el, ec := t.buf.SelectionRange()
			if ln >= sl && ln <= el {
				if ln == sl {
					if sc <= len(raw) {
						selStart = rawToExp[sc]
					}
				} else {
					selStart = 0
				}

				if ln == el {
					if ec <= len(raw) {
						selEnd = rawToExp[ec]
					}
				} else {
					selEnd = len(exp)
				}
			}
		}
	}

	var bracketCols []int
	if activePane && t.hasDelimMatch {
		if ln == t.delimMatch.FromLine && t.delimMatch.FromCol < len(rawToExp) {
			bracketCols = append(bracketCols, rawToExp[t.delimMatch.FromCol])
		}
		if ln == t.delimMatch.ToLine && t.delimMatch.ToCol < len(rawToExp) {
			bracketCols = append(bracketCols, rawToExp[t.delimMatch.ToCol])
		}
	}

	// Paint the line in runs of equal style: a lipgloss render per character
	// costs thousands of calls per frame, a render per run a handful.
	var out strings.Builder
	// writeRun paints one run of equal style, with the squiggle wrapped around
	// it when the run carries a diagnostic.
	writeRun := func(from, to, sev int, st lipgloss.Style) {
		if to <= from {
			return
		}
		if sev > 0 {
			out.WriteString(squiggleOn(sev))
		}
		out.WriteString(st.Render(string(exp[from:to])))
		if sev > 0 {
			out.WriteString(squiggleOff())
		}
	}
	runStart := start
	runStyle := lipgloss.Style{}
	runKey := 0
	runSev := 0
	for i := start; i < end; i++ {
		st := expStyles[i]
		key := styleKey(expTokens, i)
		// A squiggle is its own run break: two cells of one token are not one
		// run when only one of them is marked.
		sev := diagSpansForCell(spans, i)

		for _, mi := range matches {
			if i >= mi.start && i < mi.end {
				if mi.isCur {
					st = curMatchStyle
				} else {
					st = matchStyle
				}
				key = matchStyleKey
				break
			}
		}

		isBracket := false
		for _, bcol := range bracketCols {
			if i == bcol {
				st = bracketMatchStyle
				key = bracketMatchStyleKey
				isBracket = true
				break
			}
		}

		if selStart >= 0 && i >= selStart && i < selEnd {
			st = selectionStyle
			key = selectionStyleKey
		} else {
			for _, rng := range selRanges {
				if i >= rng[0] && i < rng[1] {
					st = selectionStyle
					key = selectionStyleKey
					break
				}
			}
		}
		// Pinned rows are context, not code you can touch: dim the syntax so
		// the boundary between them and the buffer below is unmistakable.
		if pinned {
			st = st.Faint(true)
		}

		for _, cc := range carets {
			if i == cc {
				if isBracket {
					st = bracketMatchStyle.Reverse(true)
				} else {
					st = cursorStyle
				}
				key = cursorStyleKey
				break
			}
		}

		if i == start {
			runStyle = st
			runKey = key
			runSev = sev
			continue
		}
		if key != runKey || sev != runSev {
			writeRun(runStart, i, runSev, runStyle)
			runStart = i
			runStyle = st
			runKey = key
			runSev = sev
		}
	}
	if end > start {
		writeRun(runStart, end, runSev, runStyle)
	}

	// Cursor(s) at end of line
	drawn := false
	for _, cc := range carets {
		if cc == len(exp) && cc >= start && cc < start+w {
			if !drawn {
				out.WriteString(cursorStyle.Render(" "))
			}
			drawn = true
		}
	}

	// Ghost text that continues the *current* line: the first ghost line is a
	// continuation of the ghost start line and renders right after its content.
	if m.ghostVisible && activePane && ln == m.ghostRow && len(m.ghostLines) > 0 {
		g0 := m.ghostLines[0]
		// Strip the part of the ghost that duplicates the already-typed prefix.
		prefixLen := len(raw)
		rem := g0
		if m.ghostCol <= prefixLen && m.ghostCol <= len(g0) {
			rem = g0[m.ghostCol:]
		}
		// Show ghost only when the cursor is at the end of the ghost start line.
		if t.buf.CurLine() == ln && t.buf.Col() == prefixLen && rem != "" {
			out.WriteString(ghostStyle.Render(rem))
		}
	}

	// Extend the execution-point highlight to the full row width so the glow
	// isn't clipped on short lines; search/selection/cursor overrides still win
	// for their respective cells above.
	if isDebugLine && w > 0 {
		written := end - start
		if written < w {
			out.WriteString(dapLineStyle.Render(strings.Repeat(" ", w-written)))
		}
	}

	return out.String()
}

func (m Model) langChooserPanel() []string {
	langs := i18n.Supported()
	rows := make([]string, 0, len(langs)+1)
	rows = append(rows, statusHiStyle.Render(m.t("lang.choose")))
	for i, l := range langs {
		label := " " + l.Native
		if l.Code == m.cfg.UI.Lang {
			label += m.t("lang.current")
		}
		label += "  "
		pad := m.width - lipgloss.Width(label)
		if pad < 0 {
			pad = 0
		}
		label += strings.Repeat(" ", pad)
		if i == m.langChooserSel {
			rows = append(rows, statusHiStyle.Render(label))
		} else {
			rows = append(rows, statusStyle.Render(label))
		}
	}
	return rows
}

func (m Model) pluginStorePanel() []string {
	rows := make([]string, 0, len(m.storeItems)+2)
	rows = append(rows, statusHiStyle.Render(m.t("plugin.store_title")))
	for i, p := range m.storeItems {
		status := m.t("plugin.not_installed")
		if m.pluginInstalled(p.File) {
			status = m.t("plugin.installed")
		}
		src := ""
		if p.Remote {
			src = " [github]"
		}
		label := fmt.Sprintf(" %s — %s%s [%s] ", p.Name, p.Desc, src, status)
		pad := m.width - lipgloss.Width(label)
		if pad < 0 {
			pad = 0
		}
		label += strings.Repeat(" ", pad)
		if i == m.pluginStoreSel {
			rows = append(rows, statusHiStyle.Render(label))
		} else {
			rows = append(rows, statusStyle.Render(label))
		}
	}
	if m.storeLoading {
		rows = append(rows, statusStyle.Render(m.t("plugin.loading")))
	} else if m.storeErr != "" {
		rows = append(rows, statusStyle.Render("plugin store: "+m.storeErr))
	}
	return rows
}

func (m Model) palettePanel() []string {
	const paletteVisible = 8
	hits := m.filterPalette()
	displayHits := hits
	total := len(displayHits)
	if total > paletteVisible {
		if m.paletteOffset > total-paletteVisible {
			m.paletteOffset = total - paletteVisible
		}
		if m.paletteOffset < 0 {
			m.paletteOffset = 0
		}
		displayHits = displayHits[m.paletteOffset : m.paletteOffset+paletteVisible]
	}
	rows := make([]string, 0, len(displayHits)+1)
	for i, hit := range displayHits {
		title := m.cmdTitle(hit)
		desc := m.cmdDesc(hit)
		label := " " + title + " "
		if desc != "" {
			label = " " + title + " — " + desc + " "
		}
		switch hit.kind {
		case paletteKindFile:
			label = "[" + m.t("palette.file") + "] " + label
		case paletteKindSetting:
			label = "[" + m.t("palette.setting") + "] " + label
		}
		if m.paletteOffset+i == m.paletteSel {
			rows = append(rows, statusHiStyle.Render(label))
		} else {
			rows = append(rows, statusStyle.Render(label))
		}
	}
	prompt := " > "
	if m.paletteAll {
		prompt = " " + m.t("palette.everywhere") + " > "
	}
	line := statusHiStyle.Render(prompt) + statusStyle.Render(string(m.paletteQ)) + cursorStyle.Render(" ")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	rows = append(rows, line)
	return rows
}

func (m Model) statusBar() string {
	// The git panel's lists and its inline diff preview put their summary and
	// hints here rather than in a footer row of their own: one status line is
	// the bottom of the screen, whichever panel happens to be open.
	if m.gitOpen && (m.gitMode == gitModeStatus || m.gitMode == gitModeLog) {
		return m.gitStatusLine()
	}
	t := m.activeTab()
	if t == nil {
		// no open file (e.g. directory opened without an untitled tab)
		t = &tab{buf: buffer.New(), lineEnding: "lf", encoding: "utf-8"}
	}
	// In a split each pane draws its own status line (name, Ln/Col, file
	// format) at the bottom of its cell, so the app-wide line must not repeat
	// that per-file state.
	perPane := m.layout != splitNone
	branchSuffix := ""
	if m.repo != nil {
		if b := m.repo.Branch(); b != "" {
			branchSuffix = " (" + b + ")"
		}
	}

	mid := ""
	if m.msg != "" {
		mid = statusStyle.Render("  " + m.msg)
	}
	right := ""
	rightStyle := statusStyle
	if !perPane {
		if t.md != nil {
			// A preview draws no caret: the source's line and column are still
			// there, but nothing on screen shows them, so the row says what the
			// pane is showing instead of a position nobody can check. The chip
			// is also the button back to the source: a click on it is matched
			// by mdPreviewButtonBox, the same way Esc returns from the keys.
			right = " " + m.t("status.md_preview") + " "
			rightStyle = statusHiStyle
		} else {
			right = m.t("status.lncol", t.buf.CurLine()+1, t.buf.Col()+1)
		}
	}
	fileInfo := ""
	langTag := ""
	if !perPane && t.path != "" {
		endings := map[string]string{"lf": "LF", "crlf": "CRLF"}
		enc := strings.ToUpper(t.encoding)
		fileInfo = " " + endings[t.lineEnding] + " " + enc + " "
		if lang := t.lang(); lang != "" {
			langTag = lang
		}
	}
	hint := ""
	if !m.promptOpen && !m.promptSave && !m.sudoOpen && !m.sudoBusy && !m.quitConfirm && !m.finderOpen && !m.searchOpen && !m.gotoOpen && !m.gitOpen && !m.conflictOpen && !m.diffViewOpen && !m.sqlOpen && !m.tblOpen && !m.logOpen && !m.hexOpen && !m.termOpen && !m.chatOpen && !m.aiInlineOpen && !m.aiInlineBusy && !m.aiReviewMode && !m.aiFixOpen && !m.aiFixBusy && !m.aiFixReviewMode && !m.aiConsentOpen && !m.aiCfgOpen && !m.helpOpen && !m.projSearchOpen && !m.lspRenameOpen && !m.lspAddOpen && !m.lspInstallConfirm && !m.lspInstallPickOpen && !m.lspActionsOpen && !m.hoverOpen && !m.refsOpen && !m.outlineOpen && !(m.agentOpen && m.agentFocus) && !m.agentReviewMode {
		hint = m.t("")
		// A Markdown tab shown as source carries its own affordance: the file is
		// prose displayed as bytes, and the chord that renders it belongs beside
		// the file format the reader already looks at. Without it the preview is
		// a command nobody discovers from the file itself — which is the one
		// problem a view mode has that an editing command does not.
		if t.md == nil && looksLikeMarkdown(t.path) {
			hint = m.t("status.md_hint")
		}
		if m.layout != splitNone {
			hint += m.t("status.f8_pane")
		}
	}
	rightBar := hintStyle.Render(hint) + langStyle.Render(langTag) + statusStyle.Render(fileInfo) + rightStyle.Render(right)

	// The active file name already lives in the tab bar, so the status line
	// only carries the icon strip, the split marker and the git branch.
	left := m.statusIconsString()
	if m.layout != splitNone {
		left += statusHiStyle.Render(fmt.Sprintf(" [%d] ", m.activePane+1))
	}
	if !perPane && branchSuffix != "" {
		left += hintStyle.Render(branchSuffix)
	}

	fill := m.width - lipgloss.Width(left) - lipgloss.Width(mid) - lipgloss.Width(rightBar)
	if fill > 0 {
		return left + mid + statusStyle.Render(strings.Repeat(" ", fill)) + rightBar
	}
	return left + mid + rightBar
}

func expandTabs(l []rune, tw int) []rune {
	out := make([]rune, 0, len(l))
	for _, r := range l {
		if r == '\t' {
			for i := 0; i < tw; i++ {
				out = append(out, ' ')
			}
		} else {
			out = append(out, r)
		}
	}
	return out
}

func visCol(l []rune, col int, tw int) int {
	x := 0
	for _, r := range l[:col] {
		if r == '\t' {
			x += tw
		} else {
			x++
		}
	}
	return x
}
