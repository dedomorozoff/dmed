package editor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/agent"
	"dmed/internal/ai"
	"dmed/internal/buffer"
	"dmed/internal/debug"
	"dmed/internal/events"
	"dmed/internal/vcs"
)

// Background agent tasks panel (Alt+L). Lists tasks created from the palette
// with their status/progress; lets the user navigate, cancel, and review each
// task's changes before applying them atomically through the Applier.
// Follows the project rule: agents never write to buffers directly.

// AgentRefreshMsg signals that the agent queue changed and the panel should
// repaint.
type AgentRefreshMsg struct{}

func waitForAgentRefresh(ch <-chan struct{}) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		<-ch
		return AgentRefreshMsg{}
	}
}

// ensureAgent lazily wires the M4 agent core into the model and starts the
// background worker. It also starts the repaint chain. Safe to call multiple
// times.
func (m *Model) ensureAgent() tea.Cmd {
	if m.agentQueue != nil {
		return waitForAgentRefresh(m.agentCh)
	}

	if m.agentCtx == nil {
		m.agentCtx, m.agentCancel = context.WithCancel(context.Background())
	}

	prov := m.aiProvider(m.cfg.AI.Model)
	if prov != nil {
		// The background runner and the sub-agents it spawns are a second
		// door to the network: wrap the provider so the active data boundary
		// is enforced there too, not only on the chat/inline/ghost paths.
		prov = consentProvider{
			inner:   prov,
			allowed: func() bool { return m.cfg.AI.RequestAllowed() },
			reason:  m.t("ai.consent_required"),
		}
	}

	m.agentQueue = agent.NewQueue(m.bus)
	m.agentRunner = agent.NewRunner(prov, m.agentQueue)
	m.agentRunner.Base = m.baseDir()
	m.agentRunner.Options = m.aiRequestOptions()
	if sp := strings.TrimSpace(m.cfg.Agent.SystemPrompt); sp != "" {
		m.agentRunner.Prompt = func(prompt string, files []agent.TargetFile) ([]ai.Message, error) {
			var b strings.Builder
			b.WriteString(sp)
			b.WriteString("\n\nProduce the FULL new content of every file you change, each in a block:\n")
			b.WriteString("=== FILE: <relative-path> ===\n<complete new file content>\n\n")
			for _, f := range files {
				fmt.Fprintf(&b, "\n--- FILE %s ---\n%s\n", f.Path, f.Content)
			}
			return []ai.Message{
				{Role: "system", Content: b.String()},
				{Role: "user", Content: "Task: " + prompt},
			}, nil
		}
	}
	m.agentApplier = agent.NewApplier()
	// Enforce the project rule instead of merely intending it: an agent change
	// may not touch anything outside the project root, no matter what path the
	// model produced.
	m.agentApplier.Root = m.baseDir()
	m.agentCommit = &agent.Committer{Bus: m.bus}
	// A nil *vcs.Repo must not be stored in the interface field: a typed nil
	// is non-nil, and Commit would call Stage on it and panic in every
	// project that is not a git repository.
	if m.repo != nil {
		m.agentCommit.Repo = m.repo
	}
	m.agentCh = make(chan struct{}, 1)

	m.bus.Subscribe(events.EventAgentUpdated, func(e events.Event) {
		select {
		case m.agentCh <- struct{}{}:
		default:
		}
	})

	// Yesterday's tasks come back before today's worker starts: a review left
	// unfinished (or an exit that interrupted a run) is the reason the store
	// exists, and the panel must show it on the first open.
	m.loadAgentStore(m.agentQueue)

	// The worker pool: [agent] workers goroutines, each waiting on its own
	// wake channel, drain the queue. A task is mostly waiting on the model,
	// so a second worker turns two queued tasks from serial into parallel
	// for the price of one more request.
	n := m.cfg.Agent.Workers
	if n < 1 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	for range n {
		// Each worker owns a snapshot of the model. `Update` has a value
		// receiver, so the UI thread replaces the model value on every message;
		// a goroutine reading the live one races with that assignment (the race
		// detector flags it in the chat tests, which is the same shape the TUI
		// has). The copy is taken here, before the goroutine starts, so the
		// snapshot is safe; everything shared - the queue, the runner, the
		// context - is either thread-safe or read-only.
		w := *m
		go debug.CapturePanicReport(w.agentWorker)
	}

	return waitForAgentRefresh(m.agentCh)
}

// agentWorker drains the queue in a loop, running each task to completion.
// It waits on the wake channel it registered for itself — with more than one
// worker there is no single channel to share.
func (m *Model) agentWorker() {
	wake := m.agentQueue.Wake()
	for {
		if m.agentCtx != nil && m.agentCtx.Err() != nil {
			return
		}
		task, ok := m.agentQueue.Next()
		if !ok {
			select {
			case <-m.agentCtx.Done():
				return
			case <-wake:
			}
			continue
		}
		if task.Kind == agent.KindSubagent {
			// A delegated task runs its own tool loop; it must not go through
			// the block-format prompt of a main agent task.
			m.startSubAgent(task)
			continue
		}
		m.agentRunner.Run(m.agentCtx, task, m.agentTargets())
	}
}

// agentTargets gathers plausible source files under the project root as
// context for the agent, capped by size and count.
func (m *Model) agentTargets() []agent.TargetFile {
	base := m.baseDir()
	files := collectFiles(base, m.cfg.Editor.SkippedDirs)

	var targets []agent.TargetFile
	var budget int
	maxBudget := m.cfg.Agent.ContextMax
	if maxBudget <= 0 {
		maxBudget = 256 * 1024
	}
	for _, rel := range files {
		if len(targets) >= 40 {
			break
		}
		full := filepath.Join(base, filepath.FromSlash(rel))
		fi, err := os.Stat(full)
		if err != nil || fi.IsDir() || fi.Size() > int64(maxBudget/2) {
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		budget += len(data)
		if budget > maxBudget {
			break
		}
		targets = append(targets, agent.TargetFile{Path: rel, Content: string(data)})
	}
	return targets
}

// openAgentPanel opens the agent task panel and focuses it.
func (m *Model) openAgentPanel() tea.Cmd {
	cmd := m.ensureAgent()
	m.agentOpen = true
	m.agentFocus = true
	m.gitFocus = false
	m.chatFocus = false
	m.msg = ""
	return cmd
}

// toggleAgentPanel shows the panel if it is closed, and if it is already open
// moves the keyboard focus between the panel and the editor without collapsing
// it (Alt+L).
func (m *Model) toggleAgentPanel() tea.Cmd {
	cmd := m.ensureAgent()
	if m.agentOpen {
		m.agentFocus = !m.agentFocus
		if m.agentFocus {
			m.gitFocus = false
			m.chatFocus = false
			m.msg = ""
		}
		return cmd
	}
	m.agentOpen = true
	m.agentFocus = true
	m.gitFocus = false
	m.chatFocus = false
	m.msg = ""
	return cmd
}

func (m *Model) startAgentTaskPrompt() tea.Cmd {
	m.ensureAgent()
	m.agentOpen = true
	m.agentFocus = true
	m.gitFocus = false
	m.chatFocus = false
	m.agentPrompt = true
	m.agentPromptIn = nil
	m.msg = ""
	return nil
}

// handleAgentPrompt handles text entry for a new task prompt.
func (m *Model) handleAgentPrompt(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("agent-prompt", s) {
	case "agent-prompt.close":
		m.agentPrompt = false
		m.agentPromptIn = nil
	case "agent-prompt.run":
		prompt := strings.TrimSpace(string(m.agentPromptIn))
		if prompt == "" {
			m.agentPrompt = false
			return nil
		}
		m.agentQueue.Enqueue(prompt)
		m.agentPrompt = false
		m.agentPromptIn = nil
		m.msg = m.t("msg.agent_queued")
	case "agent-prompt.erase":
		if n := len(m.agentPromptIn); n > 0 {
			m.agentPromptIn = m.agentPromptIn[:n-1]
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			m.agentPromptIn = append(m.agentPromptIn, []rune(msg.Text)...)
		}
	}
	return nil
}

// handleAgent handles keys while the agent panel is focused.
func (m *Model) handleAgent(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("agent", s) {
	case "agent.close":
		m.agentOpen = false
		m.agentFocus = false
		m.msg = ""
	case "agent.blur":
		// Move focus back to the editor; the panel stays open in the sidebar.
		m.agentFocus = false
		m.msg = ""
	case "agent.down":
		m.agentSel++
		m.clampAgentSel()
	case "agent.up":
		m.agentSel--
		m.clampAgentSel()
	case "agent.top":
		m.agentSel = 0
	case "agent.bottom":
		m.agentSel = len(m.agentQueue.Snapshot()) - 1
		m.clampAgentSel()
	case "agent.cancel":
		m.cancelAgentSel()
	case "agent.review":
		m.reviewAgentSel()
	case "agent.new-task":
		m.agentPrompt = true
		m.agentPromptIn = nil
	case "agent.retry":
		m.retryAgentSel()
	case "agent.revert":
		m.undoLastAgentApply()
	}
	return nil
}

// reviewAgentSel opens the diff review for a selected task that is in review.
func (m *Model) reviewAgentSel() {
	tasks := m.agentQueue.Snapshot()
	if len(tasks) == 0 || m.agentSel < 0 || m.agentSel >= len(tasks) {
		return
	}
	m.startAgentReview(tasks[m.agentSel].ID)
}

func (m *Model) clampAgentSel() {
	tasks := m.agentQueue.Snapshot()
	if len(tasks) == 0 {
		m.agentSel = 0
		return
	}
	if m.agentSel < 0 {
		m.agentSel = 0
	}
	if m.agentSel >= len(tasks) {
		m.agentSel = len(tasks) - 1
	}
}

func (m *Model) cancelAgentSel() {
	tasks := m.agentQueue.Snapshot()
	if len(tasks) == 0 || m.agentSel < 0 || m.agentSel >= len(tasks) {
		return
	}
	id := tasks[m.agentSel].ID
	m.agentRunner.Cancel(id)
	m.msg = m.t("msg.agent_cancelled", id)
}

// retryAgentSel queues the same prompt again as a fresh task. A retry is a
// new task, not a resurrection: the interrupted one keeps its row, its error
// and its place in history, while the new one starts with a clean ID — the
// panel shows what happened, not one task edited into telling a different
// story. A delegated (sub) task is refused because its chat that waits on
// the result is long gone; running it as a plain agent would deliver changes
// nobody asked to see.
func (m *Model) retryAgentSel() {
	tasks := m.agentQueue.Snapshot()
	if len(tasks) == 0 || m.agentSel < 0 || m.agentSel >= len(tasks) {
		return
	}
	t := tasks[m.agentSel]
	if t.Kind == agent.KindSubagent {
		m.msg = m.t("msg.agent_retry_sub")
		return
	}
	if !t.Terminal() {
		m.msg = m.t("msg.agent_retry_busy")
		return
	}
	m.agentQueue.Enqueue(t.Prompt)
	m.agentSel = len(m.agentQueue.Snapshot()) - 1
	m.msg = m.t("msg.agent_retried", t.ID)
}

// agentListHeight is how many tasks fit on screen at once.
func (m Model) agentListHeight() int {
	h := m.paneViewHeight(m.activePane)
	if h < 1 {
		h = 1
	}
	// The title band takes the first row.
	return h - 1
}

// agentPanel renders the left sidebar rail with the task list.
func (m Model) agentPanel(h int) []string {
	tasks := m.agentQueue.Snapshot()

	// keep the selection on screen
	if m.agentOffset > m.agentSel {
		m.agentOffset = m.agentSel
	}
	if listH := m.agentListHeight(); m.agentOffset+listH <= m.agentSel {
		m.agentOffset = m.agentSel - listH + 1
	}
	if m.agentOffset < 0 {
		m.agentOffset = 0
	}

	rows := make([]string, 0, h)
	sep := m.gitRailSep()
	rows = append(rows, m.railTitle(gitPanelWidth, m.g.iconChat, m.t("agent.title"), len(tasks), m.agentFocus, sep))
	if len(tasks) == 0 && h > 1 {
		rows = append(rows, m.railEmptyLine(gitPanelWidth, m.t("agent.empty_tasks"), sep))
	}
	max := m.agentOffset + h - 1
	for i := m.agentOffset; i < len(tasks) && i < max; i++ {
		t := tasks[i]
		sel := i == m.agentSel

		label := m.agentStatusLabel(t.Status)
		if t.Kind == agent.KindSubagent {
			// Mark delegated work: the user must be able to tell at a glance
			// which tasks the chat started on its own.
			label += m.t("agent.sub_badge")
		}
		title := m.fitPath(t.Prompt, gitPanelWidth-10)
		line := " " + label + " " + title

		var progress string
		if t.Status == agent.StatusRunning {
			progress = " " + m.progressBar(t.Progress, 4)
		} else if t.Status == agent.StatusFailed {
			progress = " !"
		} else if t.Status == agent.StatusReview {
			progress = " " + m.g.stop
		}
		line += progress
		// The token card: what the task cost, once the server said. Empty
		// usage means the server measured nothing, and that reads as no
		// card, not as a free task.
		if !t.Usage.Empty() {
			line += "  " + formatUsage(t.Usage)
		}
		pad := gitPanelWidth - 1 - lipgloss.Width(line)
		if pad < 0 {
			pad = 0
		}
		line += strings.Repeat(" ", pad)
		if sel {
			rows = append(rows, statusHiStyle.Render(line)+sep)
		} else {
			rows = append(rows, line+sep)
		}
	}
	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", gitPanelWidth-1)+sep)
	}
	return rows
}

func (m Model) agentStatusLabel(s agent.Status) string {
	switch s {
	case agent.StatusQueued:
		return "Q"
	case agent.StatusRunning:
		return "R"
	case agent.StatusReview:
		return m.g.stop
	case agent.StatusApplied:
		return "A"
	case agent.StatusDone:
		return m.g.check
	case agent.StatusFailed:
		return "!"
	case agent.StatusCancelled:
		return m.g.cross
	}
	return "?"
}

func (m Model) progressBar(p float32, width int) string {
	if p < 0 {
		p = 0
	}
	if p > 1 {
		p = 1
	}
	filled := int(p * float32(width))
	return "[" + strings.Repeat(m.g.progFull, filled) + strings.Repeat(m.g.progEmpty, width-filled) + "]"
}

// agentPromptLine renders the bottom input line while entering a new task.
func (m Model) agentPromptLine() string {
	line := statusHiStyle.Render(m.t("agent.task_label")) + hintStyle.Render("  (Enter: queue, Esc: cancel)")
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) agentPromptExtraRows() int {
	if !m.agentPrompt {
		return 0
	}
	w := m.width - lipgloss.Width(m.t("agent.task_label")) - 1
	if w < 1 {
		w = 1
	}
	n := len(wrapRunes(string(m.agentPromptIn), w))
	if n < 1 {
		n = 1
	}
	return n
}

func (m Model) agentPromptInputRender() []string {
	labelW := lipgloss.Width(m.t("agent.task_label"))
	inputTextW := m.width - labelW - 1
	if inputTextW < 1 {
		inputTextW = 1
	}
	lines := wrapRunes(string(m.agentPromptIn), inputTextW)
	if len(lines) == 0 {
		lines = []string{""}
	}
	var out []string
	for i, line := range lines {
		var row string
		if i == 0 {
			row = statusHiStyle.Render(m.t("agent.task_label"))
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

// ---- Agent diff review (T6) ----

// startAgentReview opens the side-by-side review of a task that reached the
// review state. Enter on a review task triggers this.
func (m *Model) startAgentReview(id string) {
	task, ok := m.agentQueue.Find(id)
	if !ok || task.Status != agent.StatusReview || len(task.Changes) == 0 {
		m.msg = m.t("msg.agent_nothing")
		return
	}
	m.agentReviewMode = true
	m.agentReviewTaskID = id
	m.agentReviewChange = 0
	m.loadAgentChange(0)
	m.agentOpen = false
	m.agentFocus = false
}

// loadAgentChange loads the diff of the given change index into the review
// state.
func (m *Model) loadAgentChange(idx int) {
	task, ok := m.agentQueue.Find(m.agentReviewTaskID)
	if !ok || idx < 0 || idx >= len(task.Changes) {
		return
	}
	c := task.Changes[idx]
	if c.Binary {
		// A blob has no lines to split: show the changed bytes as offset rows.
		m.agentReviewLeft, m.agentReviewRight, m.agentReviewRows = binaryChangeRows(c)
		m.agentReviewOffY = 0
		m.agentReviewOffX = 0
		return
	}
	orig := c.Orig
	prop := c.New
	if !strings.HasSuffix(orig, "\n") {
		orig += "\n"
	}
	if !strings.HasSuffix(prop, "\n") {
		prop += "\n"
	}
	m.agentReviewRows = vcs.SideBySide(orig, prop)
	m.agentReviewLeft = strings.Split(strings.TrimRight(orig, "\n"), "\n")
	m.agentReviewRight = strings.Split(strings.TrimRight(prop, "\n"), "\n")
	m.agentReviewOffY = 0
	m.agentReviewOffX = 0
}

// handleAgentReview handles keys while the agent diff review is shown.
func (m *Model) handleAgentReview(s string, msg tea.KeyPressMsg) tea.Cmd {
	task, _ := m.agentQueue.Find(m.agentReviewTaskID)
	n := len(task.Changes)
	switch m.paneCmd("agent-review", s) {
	case "agent-review.accept":
		m.acceptAgentReview()
	case "agent-review.reject":
		m.rejectAgentReview()
	case "agent-review.next-change":
		if n > 0 {
			m.agentReviewChange = (m.agentReviewChange + 1) % n
			m.loadAgentChange(m.agentReviewChange)
			m.msg = ""
		}
	case "agent-review.prev-change":
		if n > 0 {
			m.agentReviewChange = (m.agentReviewChange - 1 + n) % n
			m.loadAgentChange(m.agentReviewChange)
			m.msg = ""
		}
	case "agent-review.up":
		if m.agentReviewOffY > 0 {
			m.agentReviewOffY--
		}
	case "agent-review.down":
		if m.agentReviewOffY < len(m.agentReviewRows)-1 {
			m.agentReviewOffY++
		}
	case "agent-review.page-up":
		m.agentReviewOffY -= m.paneViewHeight(m.activePane) / 2
		if m.agentReviewOffY < 0 {
			m.agentReviewOffY = 0
		}
	case "agent-review.page-down":
		m.agentReviewOffY += m.paneViewHeight(m.activePane) / 2
		maxOff := len(m.agentReviewRows) - 1
		if m.agentReviewOffY > maxOff {
			m.agentReviewOffY = maxOff
		}
	case "agent-review.top":
		m.agentReviewOffY = 0
	case "agent-review.bottom":
		m.agentReviewOffY = len(m.agentReviewRows) - 1
		if m.agentReviewOffY < 0 {
			m.agentReviewOffY = 0
		}
	case "agent-review.scroll-left":
		m.agentReviewOffX -= 8
		if m.agentReviewOffX < 0 {
			m.agentReviewOffX = 0
		}
	case "agent-review.scroll-right":
		m.agentReviewOffX += 8
	}
	return nil
}

// acceptAgentReview applies the task's changes atomically, commits them, and
// refreshes open buffers.
func (m *Model) acceptAgentReview() {
	task, ok := m.agentQueue.Find(m.agentReviewTaskID)
	if !ok {
		m.agentReviewMode = false
		return
	}

	paths := make([]string, len(task.Changes))
	created, modified := 0, 0
	for i := range task.Changes {
		p := task.Changes[i].Path
		paths[i] = p
		// Existence must be captured before apply (the applier writes files,
		// so after apply every target exists).
		if fileExists(agentFullPath(m.baseDir(), p)) {
			modified++
		} else {
			created++
		}
	}

	if err := m.agentApplier.Apply(task.Changes); err != nil {
		m.msg = m.t("msg.agent_apply_fail", err.Error())
		m.agentReviewMode = false
		m.tblFocusLast = false
		return
	}

	commitFailed := false
	if err := m.agentCommit.Commit(paths, task.Prompt); err != nil {
		commitFailed = true
		m.msg = m.t("msg.agent_commit_fail", err.Error())
	} else {
		m.msg = m.t("msg.agent_applied_files", created, modified)
	}
	// Refresh what was written whether or not the git commit landed: the
	// bytes are on disk already, and a stale view is a lie either way. Text
	// files still open in tabs only after a clean commit, as before.
	for _, p := range paths {
		full := agentFullPath(m.baseDir(), filepath.ToSlash(p))
		if m.hexOpen && sameHexPath(m.hexPath, full) {
			// A blob stays in the grid even if the edited byte made it look
			// like text: this is still the file the grid shows, not a reason
			// to open a second view of it.
			_ = m.tryOpenHex(m.hexPath)
			continue
		}
		if m.tblOpen && m.refreshTableViewer(full) {
			// The edited table stays in the grid, on the same cell.
			continue
		}
		if !commitFailed {
			m.openAiFile(filepath.ToSlash(p), true)
		}
	}

	m.agentQueue.SetStatus(task.ID, agent.StatusApplied)
	m.agentReviewMode = false
	if m.hexOpen || m.tblOpen {
		// The edited blob/table is reloaded in its grid; keep it in front
		// rather than moving focus to a panel that would paint over it.
		m.agentOpen = false
		m.agentFocus = false
	} else {
		m.restoreAgentPanel()
	}
}

// restoreAgentPanel brings the task list back on screen after a diff review
// ended, so the panel does not silently collapse.
func (m *Model) restoreAgentPanel() {
	m.agentOpen = true
	m.agentFocus = true
	m.msg = ""
}

// agentMsgKind marks what undoLastAgentApply delivered.
type agentUndoMsg struct {
	paths []string
	err   error
}

// undoLastAgentApply reverts the most recent `agent: …` commit from inside
// the editor: every file the agent touched goes back to its pre-agent content
// in a new "agent: revert <hash>" commit. Nothing is hidden: files the user
// edited after the apply abort the whole revert, and the reverted paths land
// in open tabs like any other applied series. It runs off the UI thread.
func (m *Model) undoLastAgentApply() tea.Cmd {
	if m.repo == nil {
		m.msg = m.t("msg.agent_undo_nogit")
		return nil
	}
	repo := m.repo
	return func() tea.Msg {
		h, err := repo.LastCommitWithSubject("agent: ", 500)
		if err != nil {
			return agentUndoMsg{err: err}
		}
		if h.IsZero() {
			return agentUndoMsg{}
		}
		paths, err := repo.RevertCommit(h)
		return agentUndoMsg{paths: paths, err: err}
	}
}

// handleAgentUndoMsg lands on the UI thread and merges the revert outcome.
// A nil path list means there was no agent commit to undo.
func (m *Model) handleAgentUndoMsg(msg agentUndoMsg) {
	switch {
	case msg.err != nil:
		m.msg = m.t("msg.agent_undo_fail", msg.err.Error())
	case msg.paths == nil:
		m.msg = m.t("msg.agent_undo_none")
	default:
		m.msg = m.t("msg.agent_undo_ok", len(msg.paths))
		for _, rel := range msg.paths {
			// Reload each reverted file like acceptAgentReview does, so open
			// buffers show what the revert put back. The reverted paths are
			// worktree-relative, resolved against the repository root (the
			// editor's baseDir can differ, e.g. `dmed file` from elsewhere).
			full := filepath.Join(m.repo.Root, filepath.FromSlash(rel))
			if m.refreshTableViewer(full) {
				continue
			}
			m.openAiFile(full, true)
		}
	}
	m.refreshGitFiles()
}

// agentFullPath resolves a change path (relative to the project root) to an
// absolute filesystem path.
func agentFullPath(base, rel string) string {
	full := rel
	if !filepath.IsAbs(full) {
		full = filepath.Join(base, filepath.FromSlash(rel))
	}
	return full
}

// rejectAgentReview discards a task's proposed changes (returns it to the list).
func (m *Model) rejectAgentReview() {
	m.agentQueue.SetStatus(m.agentReviewTaskID, agent.StatusDone)
	m.agentReviewMode = false
	m.tblFocusLast = false
	if m.hexOpen || m.tblOpen {
		// The grid is still on the original bytes; return to it directly.
		m.agentOpen = false
		m.agentFocus = false
	} else {
		m.restoreAgentPanel()
	}
	m.msg = m.t("msg.agent_discarded")
}

// agentReviewBottom renders the status line while reviewing a task's diff.
func (m Model) agentReviewBottom() string {
	task, found := m.agentQueue.Find(m.agentReviewTaskID)
	added, modified, deleted := 0, 0, 0
	for _, dr := range m.agentReviewRows {
		switch dr.Type {
		case vcs.DiffAdded:
			added++
		case vcs.DiffModified:
			modified++
		case vcs.DiffDeleted:
			deleted++
		}
	}
	var path string
	if found && m.agentReviewChange < len(task.Changes) {
		path = task.Changes[m.agentReviewChange].Path
	}
	title := " Agent diff: " + m.fitPath(path, 30)
	if found && len(task.Changes) > 1 {
		title += fmt.Sprintf(" (%d/%d)", m.agentReviewChange+1, len(task.Changes))
	}
	line := statusHiStyle.Render(title) +
		hintStyle.Render(fmt.Sprintf("  +%d ~%d -%d", added, modified, deleted)) +
		hintStyle.Render(m.t("agent.review_hint"))
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

// openAiFile opens a file that AI created or modified in a new tab (or focuses
// the already-open tab, never duplicating) and reloads any clean open buffer so
// the on-disk content shows immediately. dirty buffers are left untouched.
func (m *Model) openAiFile(path string, reloadClean bool) {
	m.focusOrOpen(path)
	if reloadClean {
		m.reloadChangedBuffer(path)
	}
}

// openAiResultFile opens a file produced by a tool run, skipping targets that
// turn out to be binaries/build artifacts (they print garbage in a text tab).
func (m *Model) openAiResultFile(full string) {
	if !isPlausibleText(full) {
		return
	}
	m.openAiFile(shortenPath(m.baseDir(), full), true)
}

// fileExists reports whether a path exists on disk.
func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// reloadChangedBuffer reloads a clean open buffer whose path matches, so an
// applied agent edit is reflected immediately. Both the given path and the
// open tab paths are compared in absolute form.
func (m *Model) reloadChangedBuffer(path string) {
	full := path
	if !filepath.IsAbs(full) {
		full = filepath.Join(m.baseDir(), filepath.FromSlash(path))
	}
	absFull, _ := filepath.Abs(full)
	absFull = filepath.Clean(absFull)
	baseFull := filepath.Base(absFull)
	for i := range m.tabs {
		t := &m.tabs[i]
		if t.path == "" || t.buf == nil || t.buf.Dirty() {
			continue
		}
		absT, _ := filepath.Abs(t.path)
		absT = filepath.Clean(absT)
		if absT != absFull && filepath.Base(absT) != baseFull {
			continue
		}
		if data, err := os.ReadFile(full); err == nil {
			t.buf = buffer.Load(normalizePaste(string(data)))
			t.syntaxCached = nil
			t.diffText = ""
		}
	}
}
