package editor

import (
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"dmed/internal/debug"
	"dmed/internal/vcs"
)

// gitPanelMode controls what the Git panel is showing.
type gitPanelMode int

const (
	gitModeStatus gitPanelMode = iota // file list
	gitModeCommit                     // commit message input
	gitModeLog                        // commit history list
	gitModeBranch                     // branch input / switch
)

// t returns the translated UI string for key, formatted with args.
func (m Model) t(key string, args ...any) string { return m.tr.T(key, args...) }

// --- The changes list: sections, not one flat file slice ---

// gitRowKind is what one painted line of the changes list is. A section header
// is a row too, because everything that counts rows — the scroll offset, the
// mouse hit test, the wheel — must see the same list the eye sees.
type gitRowKind int

const (
	gitRowFile gitRowKind = iota
	gitRowSection
)

// gitRow is one line of the changes list. The two sections answer the question
// a commit asks — "what goes in?" — with a boundary instead of a colour: the
// porcelain pair (M , MM, ??, A ) was precise and unreadable, and it made the
// reader decode a code to know whether a row was already staged. A file changed
// on both sides is listed under both, which is also the only honest way to
// offer staging the half that is not in the index yet.
type gitRow struct {
	kind   gitRowKind
	fs     vcs.FileStatus // gitRowFile only
	staged bool           // gitRowFile: which section; gitRowSection: which header
	count  int            // gitRowSection: files under it
}

// buildGitRows rebuilds the list from gitFiles and keeps the cursor on the file
// it was on — the same path in the same section when that still exists, the same
// path in the other section when the file just crossed over (staging a file must
// not move the selection to the top of the list), and the first file otherwise.
func (m *Model) buildGitRows() {
	prevPath, prevStaged, had := "", false, false
	if fs, staged, ok := m.gitSelFile(); ok {
		prevPath, prevStaged, had = fs.Path, staged, true
	}

	stagedN, changesN := 0, 0
	for _, fs := range m.gitFiles {
		if fs.HasWorktreeChange() {
			changesN++
		}
		if fs.IsStaged() {
			stagedN++
		}
	}

	rows := make([]gitRow, 0, len(m.gitFiles)+2)
	if changesN > 0 {
		rows = append(rows, gitRow{kind: gitRowSection, count: changesN})
		for _, fs := range m.gitFiles {
			if fs.HasWorktreeChange() {
				rows = append(rows, gitRow{fs: fs})
			}
		}
	}
	if stagedN > 0 {
		rows = append(rows, gitRow{kind: gitRowSection, staged: true, count: stagedN})
		for _, fs := range m.gitFiles {
			if fs.IsStaged() {
				rows = append(rows, gitRow{fs: fs, staged: true})
			}
		}
	}
	m.gitRows = rows

	switch {
	case had && m.indexOfGitRow(prevPath, prevStaged) >= 0:
		m.gitSel = m.indexOfGitRow(prevPath, prevStaged)
	case had && m.indexOfGitRowInAnySection(prevPath) >= 0:
		m.gitSel = m.indexOfGitRowInAnySection(prevPath)
	default:
		m.gitSel = m.firstGitFileRow()
	}
	m.clampGitScroll()
}

// indexOfGitRow finds one file row by path and section, or -1.
func (m *Model) indexOfGitRow(path string, staged bool) int {
	for i, r := range m.gitRows {
		if r.kind == gitRowFile && r.fs.Path == path && r.staged == staged {
			return i
		}
	}
	return -1
}

// indexOfGitRowInAnySection finds a file row by path whatever section it is
// listed under, or -1.
func (m *Model) indexOfGitRowInAnySection(path string) int {
	for i, r := range m.gitRows {
		if r.kind == gitRowFile && r.fs.Path == path {
			return i
		}
	}
	return -1
}

// firstGitFileRow is where the cursor lands when there is nothing to restore.
func (m *Model) firstGitFileRow() int {
	for i, r := range m.gitRows {
		if r.kind == gitRowFile {
			return i
		}
	}
	return 0
}

// gitSelFile is the file under the cursor. ok is false when the list is empty
// or the cursor sits on a section header.
func (m *Model) gitSelFile() (fs vcs.FileStatus, staged bool, ok bool) {
	if m.gitSel < 0 || m.gitSel >= len(m.gitRows) {
		return vcs.FileStatus{}, false, false
	}
	r := m.gitRows[m.gitSel]
	if r.kind != gitRowFile {
		return vcs.FileStatus{}, false, false
	}
	return r.fs, r.staged, true
}

// gitMoveSel moves the cursor by delta rows, past section headers: a header is
// never a selection, so a keystroke that lands on one continues in the same
// direction.
func (m *Model) gitMoveSel(delta int) {
	for i := m.gitSel + delta; i >= 0 && i < len(m.gitRows); i += delta {
		if m.gitRows[i].kind == gitRowFile {
			m.gitSel = i
			return
		}
	}
}

// stageAll stages every file with worktree changes and reports how many moved.
func (m *Model) stageAll() int {
	r := m.repoForCur()
	if r == nil {
		return 0
	}
	n := 0
	for _, fs := range m.gitFiles {
		if !fs.HasWorktreeChange() {
			continue
		}
		if err := r.Stage(filepath.Join(r.Root, filepath.FromSlash(fs.Path))); err == nil {
			n++
		}
	}
	return n
}

// unstageAll empties the index, leaving the working tree alone.
func (m *Model) unstageAll() int {
	r := m.repoForCur()
	if r == nil {
		return 0
	}
	n := 0
	for _, fs := range m.gitFiles {
		if !fs.IsStaged() {
			continue
		}
		if err := r.Unstage(filepath.Join(r.Root, filepath.FromSlash(fs.Path))); err == nil {
			n++
		}
	}
	return n
}

func (m *Model) openGitPanel() {
	m.gitOpen = true
	m.gitFocus = true
	m.gitMode = gitModeStatus
	m.gitCommitIn = nil
	m.gitDiffFocused = false
	m.treeFocus = false
	m.chatFocus = false
	m.refreshGitFiles()
	m.refreshGitDiffPreview()
}

func (m *Model) refreshGitFiles() {
	r := m.repoForCur()
	if r == nil {
		m.gitFiles = nil
		m.buildGitRows()
		return
	}
	files, err := r.StatusFiles()
	if err != nil {
		m.gitFiles = nil
		m.buildGitRows()
		m.msg = m.t("git.status_error", err.Error())
		return
	}
	m.gitFiles = files
	m.buildGitRows()
}

func (m *Model) repoForCur() *vcs.Repo {
	t := m.cur()
	r := m.repo
	if t.path == "" {
		return r
	}
	if r != nil && strings.HasPrefix(t.path, r.Root) {
		return r
	}
	if found, err := vcs.Open(filepath.Dir(t.path)); err == nil {
		return found
	}
	return nil
}

func (m Model) gitListHeight() int {
	n := len(m.gitRows)
	if room := m.viewHeight() - 1; n > room {
		n = room
	}
	if n < 0 {
		n = 0
	}
	return n
}

func (m *Model) clampGitScroll() {
	w := m.gitListHeight()
	if w <= 0 {
		m.gitOffset = 0
		return
	}
	if m.gitSel < m.gitOffset {
		m.gitOffset = m.gitSel
	}
	if m.gitSel >= m.gitOffset+w {
		m.gitOffset = m.gitSel - w + 1
	}
	if off := len(m.gitRows) - w; m.gitOffset > off {
		m.gitOffset = off
	}
	if m.gitOffset < 0 {
		m.gitOffset = 0
	}
}

// refreshGitDiffPreview computes the side-by-side diff for the currently
// selected file in the git panel so it can be shown inline.
func (m *Model) refreshGitDiffPreview() {
	fs, _, ok := m.gitSelFile()
	if !ok {
		m.diffRows = nil
		m.diffHeadLines = nil
		m.diffRightLines = nil
		m.diffPath = ""
		return
	}
	r := m.repoForCur()
	if r == nil {
		m.diffRows = nil
		return
	}
	abs := filepath.Join(r.Root, filepath.FromSlash(fs.Path))

	headText, err := r.HeadContent(abs)
	if err != nil {
		headText = "" // untracked
	}

	right := ""
	if t := m.tabByPath(abs); t != nil {
		right = t.buf.Text()
	} else if data, rerr := os.ReadFile(abs); rerr == nil {
		right = strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	}

	m.diffPath = fs.Path
	m.diffHeadLines = splitLines(headText)
	m.diffRightLines = splitLines(right)
	m.diffRows = vcs.SideBySide(headText, right)
	m.diffOffsetY = 0
	m.diffOffsetX = 0
	m.diffHeadSyntax = m.syn.HighlightBuffer(fs.Path, headText)
	m.diffRightSyntax = m.syn.HighlightBuffer(fs.Path, right)
}

func (m *Model) showTree() {
	m.treeVisible = true
	m.treeFocus = true
	m.rebuildTree()
}

// --- Git log ---

func (m *Model) refreshGitLog() {
	r := m.repoForCur()
	if r == nil {
		m.gitLogEntries = nil
		return
	}
	entries, err := r.Log(50)
	if err != nil {
		m.gitLogEntries = nil
		m.msg = m.t("git.log_error", err.Error())
		return
	}
	m.gitLogEntries = entries
	if m.gitLogSel >= len(m.gitLogEntries) {
		m.gitLogSel = max(0, len(m.gitLogEntries)-1)
	}
	m.clampGitLogScroll()
}

func (m Model) gitLogListHeight() int {
	// Each log entry takes 2 rows (hash+subject + author+time)
	n := len(m.gitLogEntries) * 2
	if room := m.viewHeight() - 1; n > room {
		n = room
	}
	if n < 0 {
		n = 0
	}
	return n
}

func (m *Model) clampGitLogScroll() {
	maxRows := m.gitLogListHeight()
	if maxRows <= 0 {
		m.gitLogOffset = 0
		return
	}
	// Each entry is 2 rows; selected entry's top row = sel*2
	selRow := m.gitLogSel * 2
	if selRow < m.gitLogOffset {
		m.gitLogOffset = selRow
	}
	if selRow+1 >= m.gitLogOffset+maxRows {
		m.gitLogOffset = selRow + 2 - maxRows
	}
	totalRows := len(m.gitLogEntries) * 2
	maxOff := totalRows - maxRows
	if maxOff < 0 {
		maxOff = 0
	}
	if m.gitLogOffset > maxOff {
		m.gitLogOffset = maxOff
	}
	if m.gitLogOffset < 0 {
		m.gitLogOffset = 0
	}
}

func (m *Model) openLogView() {
	m.gitMode = gitModeLog
	m.gitLogSel = 0
	m.gitLogOffset = 0
	m.gitDiffFocused = false
	m.refreshGitLog()
	m.showLogDiff()
}

func (m *Model) showLogDiff() {
	if m.gitLogSel >= len(m.gitLogEntries) {
		m.diffRows = nil
		return
	}
	r := m.repoForCur()
	if r == nil {
		m.diffRows = nil
		return
	}
	entry := m.gitLogEntries[m.gitLogSel]
	diffs, err := r.CommitDiff(entry.FullHash)
	if err != nil {
		m.diffRows = nil
		m.msg = m.t("git.diff_error", err.Error())
		return
	}
	// Build concatenated diff with file separator lines.
	var headAll, rightAll []string
	var rowsAll []vcs.DiffRow
	for fi, d := range diffs {
		if fi > 0 {
			// Empty separator line between files
			headAll = append(headAll, "")
			rightAll = append(rightAll, "")
			rowsAll = append(rowsAll, vcs.DiffRow{Left: len(headAll) - 1, Right: len(rightAll) - 1, Type: vcs.DiffNone})
		}
		// File header line
		header := m.g.hline + m.g.hline + " " + d.Path + " " + m.g.hline + m.g.hline
		headAll = append(headAll, header)
		rightAll = append(rightAll, "")
		rowsAll = append(rowsAll, vcs.DiffRow{Left: len(headAll) - 1, Right: -1, Type: vcs.DiffNone})

		offsetL := len(headAll)
		offsetR := len(rightAll)
		for _, dr := range d.DiffRows {
			nr := dr
			if dr.Left >= 0 {
				nr.Left = dr.Left + offsetL
			}
			if dr.Right >= 0 {
				nr.Right = dr.Right + offsetR
			}
			rowsAll = append(rowsAll, nr)
		}
		headAll = append(headAll, d.HeadLines...)
		rightAll = append(rightAll, d.RightLines...)
	}
	m.diffPath = entry.Hash + " " + entry.Subject
	m.diffHeadLines = headAll
	m.diffRightLines = rightAll
	m.diffRows = rowsAll
	m.diffOffsetY = 0
	m.diffOffsetX = 0
}

// --- Branch management ---

func (m *Model) openBranchView() {
	m.gitMode = gitModeBranch
	m.gitBranchNew = false
	m.gitBranchIn = nil
	m.gitBranchSel = 0
	m.gitBranchOffset = 0
	m.gitDiffFocused = false
	m.refreshGitBranches()
}

func (m *Model) refreshGitBranches() {
	r := m.repoForCur()
	if r == nil {
		m.gitBranchList = nil
		return
	}
	branches, err := r.Branches()
	if err != nil {
		m.gitBranchList = nil
		m.msg = m.t("git.branches_error", err.Error())
		return
	}
	m.gitBranchList = branches
	m.clampGitBranchScroll()
}

func (m Model) gitBranchListHeight() int {
	n := len(m.gitBranchList)
	if n == 0 {
		n = 1 // at least one blank row
	}
	if room := m.viewHeight() - 1; n > room {
		n = room
	}
	if n < 0 {
		n = 0
	}
	return n
}

func (m *Model) clampGitBranchScroll() {
	w := m.gitBranchListHeight()
	if w <= 0 {
		m.gitBranchOffset = 0
		return
	}
	if m.gitBranchSel < m.gitBranchOffset {
		m.gitBranchOffset = m.gitBranchSel
	}
	if m.gitBranchSel >= m.gitBranchOffset+w {
		m.gitBranchOffset = m.gitBranchSel - w + 1
	}
	if off := len(m.gitBranchList) - w; m.gitBranchOffset > off {
		m.gitBranchOffset = off
	}
	if m.gitBranchOffset < 0 {
		m.gitBranchOffset = 0
	}
}

func (m *Model) branchPanel(h int) []string {
	sep := m.gitRailSep()
	rows := []string{m.railTitle(gitPanelWidth, m.g.iconGit, m.t("git.branches_title"), len(m.gitBranchList), m.gitFocus, sep)}
	cur := ""
	if r := m.repoForCur(); r != nil {
		cur = r.Branch()
	}
	start := m.gitBranchOffset
	end := start + m.gitBranchListHeight()
	for i := start; i < end && len(rows) < h; i++ {
		var name string
		if i < len(m.gitBranchList) {
			name = m.gitBranchList[i]
		}
		isCur := name != "" && name == cur
		prefix := "  "
		if isCur {
			prefix = m.g.stop + " "
		}
		plain := " " + prefix + name
		pad := gitPanelWidth - 1 - lipgloss.Width(plain)
		if pad < 0 {
			pad = 0
		}
		line := plain + strings.Repeat(" ", pad)
		var cell string
		switch {
		case i == m.gitBranchSel:
			cell = statusHiStyle.Render(line)
		case isCur:
			styled := " " + gitAddStyle.Render(prefix) + name
			cell = styled + strings.Repeat(" ", max(0, gitPanelWidth-1-lipgloss.Width(styled)))
		default:
			cell = line
		}
		rows = append(rows, cell+sep)
	}
	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", gitPanelWidth-1)+sep)
	}
	return rows
}

func (m *Model) handleGitBranch(s string, msg tea.KeyPressMsg) tea.Cmd {
	key := s
	keyL := strings.ToLower(key)
	r := m.repoForCur()

	// While naming a new branch, every key belongs to the name input.
	if m.gitBranchNew {
		switch key {
		case "enter":
			if len(m.gitBranchIn) > 0 {
				if r == nil {
					m.msg = m.t("git.norepo_msg")
					break
				}
				if err := r.CreateBranch(string(m.gitBranchIn)); err != nil {
					m.msg = m.t("git.create_error", err.Error())
				} else {
					m.msg = m.t("git.created", string(m.gitBranchIn))
					m.gitBranchNew = false
					m.gitBranchIn = nil
					m.gitMode = gitModeStatus
					m.refreshGitFiles()
					m.refreshGitDiffPreview()
				}
			}
		case "esc":
			m.gitBranchNew = false
			m.gitBranchIn = nil
			m.msg = ""
		case "backspace":
			if n := len(m.gitBranchIn); n > 0 {
				m.gitBranchIn = m.gitBranchIn[:n-1]
			}
		default:
			if len(msg.Text) > 0 {
				m.gitBranchIn = append(m.gitBranchIn, []rune(msg.Text)...)
			}
		}
		return nil
	}

	switch keyL {
	case "esc":
		m.gitMode = gitModeStatus
		m.gitDiffFocused = false
		m.msg = ""
	case "q":
		m.gitMode = gitModeStatus
		m.gitDiffFocused = false
		m.msg = ""
	case "n":
		// Create a new branch (enter name)
		m.gitBranchNew = true
		m.gitBranchIn = nil
		m.msg = m.t("git.new_branch_name")
	case "enter":
		// Switch to selected branch
		if r == nil || len(m.gitBranchList) == 0 {
			break
		}
		name := m.gitBranchList[m.gitBranchSel]
		if name == r.Branch() {
			m.msg = m.t("git.already_on", name)
			break
		}
		if err := r.SwitchBranch(name); err != nil {
			m.msg = m.t("git.switch_error", err.Error())
		} else {
			m.msg = m.t("git.switched", name)
			m.gitMode = gitModeStatus
			m.refreshGitFiles()
			m.refreshGitDiffPreview()
		}
	case "up", "k":
		if m.gitBranchSel > 0 {
			m.gitBranchSel--
			m.clampGitBranchScroll()
		}
	case "down", "j":
		if m.gitBranchSel < len(m.gitBranchList)-1 {
			m.gitBranchSel++
			m.clampGitBranchScroll()
		}
	case "r":
		m.refreshGitBranches()
		m.msg = m.t("git.refreshed")
	}
	return nil
}

// --- Dispatch ---

func (m *Model) handleGit(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("git", s) {
	case "git.close":
		m.gitOpen = false
		m.gitFocus = false
		m.msg = ""
		m.showTree()
		return nil
	}
	switch m.gitMode {
	case gitModeStatus:
		return m.handleGitStatus(s, msg)
	case gitModeCommit:
		return m.handleGitCommit(s, msg)
	case gitModeLog:
		return m.handleGitLog(s, msg)
	case gitModeBranch:
		return m.handleGitBranch(s, msg)
	}
	return nil
}

// --- Status mode ---

func (m *Model) handleGitStatus(s string, msg tea.KeyPressMsg) tea.Cmd {
	key := s
	// Letter commands are case-insensitive so the "D:diff"-style hints work
	// whether the user types 'd' or 'D'. The diff-focus block below still uses
	// the raw key to keep 'g' (top) and 'G' (bottom) distinct.
	keyL := strings.ToLower(key)

	// Global keys
	switch keyL {
	case "esc", "ctrl+g":
		m.gitOpen = false
		m.gitFocus = false
		m.gitDiffFocused = false
		m.msg = ""
		return nil
	case "q":
		if m.gitDiffFocused {
			m.gitDiffFocused = false
			return nil
		}
		m.gitOpen = false
		m.gitFocus = false
		m.gitDiffFocused = false
		m.msg = ""
		return nil
	}

	// Diff area has focus — scroll
	if m.gitDiffFocused {
		h := m.viewHeight()
		switch key {
		case "left", "tab":
			m.gitDiffFocused = false
			return nil
		case "up", "k":
			m.diffOffsetY--
		case "down", "j":
			m.diffOffsetY++
		case "pgup":
			m.diffOffsetY -= h
		case "pgdown":
			m.diffOffsetY += h
		case "home", "g":
			m.diffOffsetY = 0
		case "end", "G":
			m.diffOffsetY = len(m.diffRows)
		case "h":
			m.diffOffsetX -= 8
		case "right", "l":
			m.diffOffsetX += 8
		}
		m.clampDiffScroll(h)
		return nil
	}

	// File list has focus
	switch keyL {
	case "right", "tab":
		if len(m.diffRows) > 0 {
			m.gitDiffFocused = true
		}
		return nil
	case "up", "k":
		m.gitMoveSel(-1)
		m.clampGitScroll()
		m.refreshGitDiffPreview()
	case "down", "j":
		m.gitMoveSel(1)
		m.clampGitScroll()
		m.refreshGitDiffPreview()
	case "space":
		fs, staged, ok := m.gitSelFile()
		if !ok {
			break
		}
		r := m.repoForCur()
		if r == nil {
			break
		}
		absPath := filepath.Join(r.Root, filepath.FromSlash(fs.Path))
		if staged {
			if err := r.Unstage(absPath); err != nil {
				m.msg = m.t("git.unstage_error", err.Error())
			} else {
				m.msg = m.t("git.unstaged", fs.Path)
			}
		} else {
			if err := r.Stage(absPath); err != nil {
				m.msg = m.t("git.stage_error", err.Error())
			} else {
				m.msg = m.t("git.staged", fs.Path)
			}
		}
		m.refreshGitFiles()
		m.refreshGitDiffPreview()
	case "enter":
		fs, _, ok := m.gitSelFile()
		if !ok {
			break
		}
		r := m.repoForCur()
		if r != nil {
			absPath := filepath.Join(r.Root, filepath.FromSlash(fs.Path))
			return m.focusOrOpen(absPath)
		}
	case "d":
		m.openDiffView()
	case "l":
		m.openLogView()
	case "b":
		m.openBranchView()
	case "c":
		m.gitMode = gitModeCommit
		m.gitCommitIn = nil
		m.msg = ""
	case "r":
		m.refreshGitFiles()
		m.refreshGitDiffPreview()
		m.msg = m.t("git.refreshed")
	case "a":
		n := m.stageAll()
		m.refreshGitFiles()
		m.refreshGitDiffPreview()
		m.msg = m.t("git.staged_all", n)
	case "u":
		n := m.unstageAll()
		m.refreshGitFiles()
		m.refreshGitDiffPreview()
		m.msg = m.t("git.unstaged_all", n)
	case "i":
		if m.repoForCur() != nil {
			m.msg = m.t("git.already_repo")
			break
		}
		m.gitInit()
	case "f":
		return m.gitTransfer("fetch")
	case "p":
		return m.gitTransfer("push")
	}
	return nil
}

// gitTransferMsg reports the outcome of a background fetch/push (gitTransfer).
type gitTransferMsg struct {
	op  string // "fetch" | "push"
	err string // non-empty on failure
}

// gitBlameMsg delivers the computed line blame for one file (requestBlame).
type gitBlameMsg struct {
	path  string // absolute file path
	lines []vcs.BlameLine
	err   string
}

// gitTransfer runs a fetch or push in the background so a slow network call
// never blocks the editor, and reports the result through gitTransferMsg.
func (m *Model) gitTransfer(op string) tea.Cmd {
	r := m.repoForCur()
	if r == nil {
		m.msg = m.t("git.norepo_msg")
		return nil
	}
	if !r.HasRemote() {
		m.msg = m.t("git.no_remote")
		return nil
	}
	m.msg = m.t("git.transferring", m.t("git.op_"+op))
	return func() tea.Msg {
		defer debug.CapturePanicReport(func() {
			// nothing to do; errors are reported through the message
		})
		var err error
		if op == "fetch" {
			err = r.Fetch()
		} else {
			err = r.Push()
		}
		if err != nil {
			return gitTransferMsg{op: op, err: err.Error()}
		}
		return gitTransferMsg{op: op}
	}
}

// toggleBlame switches the inline git blame annotations for the active file.
func (m *Model) toggleBlame() tea.Cmd {
	m.blameOn = !m.blameOn
	if !m.blameOn {
		for i := range m.tabs {
			m.tabs[i].blame = nil
		}
		m.msg = m.t("msg.blame_off")
		return nil
	}
	return m.requestBlame()
}

// requestBlame computes the blame of the active file's HEAD version in the
// background and delivers gitBlameMsg. It matches tabs by absolute path, so
// tabs opened with relative paths still receive their annotation.
func (m *Model) requestBlame() tea.Cmd {
	t := m.cur()
	if t == nil || t.path == "" {
		m.blameOn = false
		return nil
	}
	r := m.repoForCur()
	if r == nil {
		m.blameOn = false
		m.msg = m.t("git.norepo_msg")
		return nil
	}
	abs, err := filepath.Abs(t.path)
	if err != nil {
		abs = t.path
	}
	t.blame = nil
	m.msg = m.t("msg.blame_loading")
	return func() tea.Msg {
		defer debug.CapturePanicReport(func() {})
		lines, berr := r.Blame(abs)
		if berr != nil {
			return gitBlameMsg{path: abs, err: berr.Error()}
		}
		return gitBlameMsg{path: abs, lines: lines}
	}
}

// gitInit initializes a git repository at the current file's directory.
func (m *Model) gitInit() {
	dir := m.root
	if dir == "" {
		t := m.cur()
		if t.path != "" {
			dir = filepath.Dir(t.path)
		}
	}
	if dir == "" {
		m.msg = m.t("git.no_dir")
		return
	}
	repo, err := vcs.Init(dir)
	if err != nil {
		m.msg = m.t("git.init_failed", err.Error())
		return
	}
	m.repo = repo
	m.msg = m.t("git.init_ok", repo.Root)
	m.refreshGitFiles()
	m.refreshGitDiffPreview()
}

// --- Commit mode ---

func (m *Model) handleGitCommit(s string, msg tea.KeyPressMsg) tea.Cmd {
	r := m.repoForCur()
	key := s
	switch key {
	case "esc":
		m.gitMode = gitModeStatus
		m.gitCommitIn = nil
		m.msg = ""
	case "enter":
		if len(m.gitCommitIn) == 0 {
			break
		}
		if r == nil {
			m.msg = m.t("git.norepo_msg")
			break
		}
		hash, err := r.Commit(string(m.gitCommitIn))
		if err != nil {
			m.msg = m.t("git.commit_failed", err.Error())
		} else {
			m.msg = m.t("git.committed", hash.String()[:7])
			m.gitCommitIn = nil
			m.gitMode = gitModeStatus
			m.gitOpen = false
			m.gitFocus = false
			for i := range m.tabs {
				m.tabs[i].diffText = ""
			}
			m.refreshGitFiles()
		}
	case "backspace":
		if n := len(m.gitCommitIn); n > 0 {
			m.gitCommitIn = m.gitCommitIn[:n-1]
		}
	default:
		if len(msg.Text) > 0 {
			m.gitCommitIn = append(m.gitCommitIn, []rune(msg.Text)...)
		}
	}
	return nil
}

// --- Log mode ---

func (m *Model) handleGitLog(s string, msg tea.KeyPressMsg) tea.Cmd {
	key := s
	keyL := strings.ToLower(key)

	// Global keys
	switch keyL {
	case "esc", "ctrl+g":
		m.gitMode = gitModeStatus
		m.gitDiffFocused = false
		m.msg = ""
		return nil
	case "q":
		if m.gitDiffFocused {
			m.gitDiffFocused = false
			return nil
		}
		m.gitMode = gitModeStatus
		m.gitDiffFocused = false
		m.msg = ""
		return nil
	}

	// Diff area has focus — scroll
	if m.gitDiffFocused {
		h := m.viewHeight()
		switch key {
		case "left", "tab":
			m.gitDiffFocused = false
			return nil
		case "up", "k":
			m.diffOffsetY--
		case "down", "j":
			m.diffOffsetY++
		case "pgup":
			m.diffOffsetY -= h
		case "pgdown":
			m.diffOffsetY += h
		case "home", "g":
			m.diffOffsetY = 0
		case "end", "G":
			m.diffOffsetY = len(m.diffRows)
		case "h":
			m.diffOffsetX -= 8
		case "right", "l":
			m.diffOffsetX += 8
		}
		m.clampDiffScroll(h)
		return nil
	}

	// Commit list has focus
	switch keyL {
	case "right", "tab":
		if len(m.diffRows) > 0 {
			m.gitDiffFocused = true
		}
		return nil
	case "up", "k":
		if m.gitLogSel > 0 {
			m.gitLogSel--
			m.clampGitLogScroll()
			m.showLogDiff()
		}
	case "down", "j":
		if m.gitLogSel < len(m.gitLogEntries)-1 {
			m.gitLogSel++
			m.clampGitLogScroll()
			m.showLogDiff()
		}
	case "pgup":
		m.gitLogSel -= m.viewHeight()
		if m.gitLogSel < 0 {
			m.gitLogSel = 0
		}
		m.clampGitLogScroll()
		m.showLogDiff()
	case "pgdown":
		m.gitLogSel += m.viewHeight()
		if m.gitLogSel >= len(m.gitLogEntries) {
			m.gitLogSel = max(0, len(m.gitLogEntries)-1)
		}
		m.clampGitLogScroll()
		m.showLogDiff()
	case "home":
		m.gitLogSel = 0
		m.clampGitLogScroll()
		m.showLogDiff()
	case "end":
		m.gitLogSel = max(0, len(m.gitLogEntries)-1)
		m.clampGitLogScroll()
		m.showLogDiff()
	case "r":
		m.refreshGitLog()
		m.showLogDiff()
		m.msg = m.t("git.refreshed")
	}
	return nil
}
