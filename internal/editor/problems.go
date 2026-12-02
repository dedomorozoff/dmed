package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"dmed/internal/run"
)

// The problems panel: one list over everything that is wrong right now. Two
// sources feed it and nothing else duplicates their storage — the LSP
// diagnostics the editor already pools per open tab, and the locations of the
// last failed task, which is the half of "run → problems" a language server
// cannot know. Alt+E still walks the active file's diagnostics; this panel is
// the overview across files.
const problemsVisible = 12

type problem struct {
	path     string // absolute
	line     int    // 0-indexed
	col      int    // 0-indexed
	severity int    // 1 error … 4 hint; a task location is an error
	message  string
	source   string
}

// problemList builds the sorted list. Order is by file, then position: the
// reader fixes a file's problems together, and that is the order the header's
// counts are read in too.
func (m *Model) problemList() []problem {
	out := make([]problem, 0, 16)
	seen := make(map[string]bool, 16)

	for _, t := range m.tabs {
		if t.path == "" {
			continue
		}
		for _, d := range m.diags[t.path] {
			p := problem{
				path:     t.path,
				line:     d.Line,
				col:      d.Col,
				severity: d.Severity,
				message:  strings.TrimSpace(d.Message),
				source:   d.Source,
			}
			key := problemKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}

	// A stopped task is the human's own decision, not a failure to report.
	snap := m.runSnap
	if !snap.Running && !snap.Stopped && snap.Exit != 0 && snap.Task.Name != "" {
		for _, line := range snap.Lines {
			for _, loc := range run.ParseLocations(line) {
				path, ok := m.resolveTaskPath(loc.Path)
				if !ok {
					continue
				}
				p := problem{
					path:     path,
					line:     loc.Line - 1,
					col:      loc.Col - 1,
					severity: 1,
					message:  strings.TrimSpace(line),
					source:   snap.Task.Name,
				}
				if p.line < 0 {
					p.line = 0
				}
				if p.col < 0 {
					p.col = 0
				}
				key := problemKey(p)
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, p)
			}
		}
		// A failing test knows the line it failed on even when the log says it
		// in a shape the location parser does not read (the location block of a
		// `go test` failure is package-relative; the parser attributes it).
		for _, p := range m.testProblems() {
			key := problemKey(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, p)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].col < out[j].col
	})
	return out
}

// resolveTestPath turns a package-relative location a `go test` failure printed
// into an absolute path under the project. The package's import path is the
// only thing that says which directory `math_test.go` was in — `go test ./...`
// prints bare file names, one block per package — so a result that came with no
// package (a stopped run, a cut-off block) is refused rather than guessed at.
func (m *Model) resolveTestPath(pkg, file string) (string, bool) {
	file = strings.TrimSpace(file)
	if file == "" || pkg == "" {
		return "", false
	}
	dir := ""
	if mod := run.ModulePath(m.baseDir()); mod != "" {
		switch {
		case pkg == mod:
			dir = m.baseDir()
		case strings.HasPrefix(pkg, mod+"/"):
			dir = filepath.Join(m.baseDir(), filepath.FromSlash(strings.TrimPrefix(pkg, mod+"/")))
		}
	}
	if dir == "" {
		return "", false
	}
	cand := filepath.Join(dir, filepath.FromSlash(file))
	if st, err := os.Stat(cand); err == nil && st.Mode().IsRegular() {
		return normalizePath(m.baseDir(), cand), true
	}
	return "", false
}

// testProblems is the failed tests of the last run as problem rows. It is
// computed once when the task finishes, not per frame: the panel re-reads the
// list on every keystroke.
func (m *Model) testProblems() []problem {
	snap := m.runSnap
	if snap.Running || snap.Stopped || snap.Exit == 0 || snap.Task.Name == "" {
		return nil
	}
	var out []problem
	for _, r := range snap.Tests.Results {
		if r.Status != run.TestFailed || r.File == "" {
			continue
		}
		path, ok := m.resolveTestPath(r.Pkg, r.File)
		if !ok {
			continue
		}
		msg := r.Name + ": " + r.Message
		if r.Message == "" {
			msg = r.Name + " failed"
		}
		out = append(out, problem{
			path:     path,
			line:     r.Line - 1,
			col:      0,
			severity: 1,
			message:  msg,
			source:   snap.Task.Name,
		})
	}
	return out
}

// problemKey is the dedupe identity the plan pins: an LSP diagnostic and a
// task location saying the same thing in the same place are one row, and the
// diagnostic — the one that carries a severity — is the one that stayed.
func problemKey(p problem) string {
	return fmt.Sprintf("%s\x00%d\x00%s", p.path, p.line, p.message)
}

// problemsFiltered applies the `/` substring filter. Matching is
// case-insensitive over the whole row, because a reader remembers "boom", not
// which column it was in.
func (m *Model) problemsFiltered() []problem {
	all := m.problemList()
	if len(m.problemsQ) == 0 {
		return all
	}
	q := strings.ToLower(string(m.problemsQ))
	out := make([]problem, 0, len(all))
	for _, p := range all {
		hay := strings.ToLower(p.message + " " + p.source + " " + m.relPath(p.path))
		if strings.Contains(hay, q) {
			out = append(out, p)
		}
	}
	return out
}

func (m Model) problemsPanelHeight() int {
	n := len(m.problemsFiltered())
	if n > problemsVisible {
		n = problemsVisible
	}
	if n < 1 {
		n = 1
	}
	return n + 3 // header, filter row, hint row
}

func (m Model) problemsExtraRows() int {
	if !m.problemsOpen {
		return 0
	}
	return m.problemsPanelHeight() + 1 // divider
}

// clampProblems keeps the cursor and the window inside the filtered list.
func (m *Model) clampProblems() {
	n := len(m.problemsFiltered())
	visible := m.problemsPanelHeight() - 3
	if n == 0 {
		m.problemsSel, m.problemsOff = 0, 0
		return
	}
	if m.problemsSel > n-1 {
		m.problemsSel = n - 1
	}
	if m.problemsSel < 0 {
		m.problemsSel = 0
	}
	if m.problemsSel < m.problemsOff {
		m.problemsOff = m.problemsSel
	}
	if m.problemsSel >= m.problemsOff+visible {
		m.problemsOff = m.problemsSel - visible + 1
	}
	if m.problemsOff < 0 {
		m.problemsOff = 0
	}
	if maxOff := n - visible; m.problemsOff > maxOff {
		m.problemsOff = maxOff
		if m.problemsOff < 0 {
			m.problemsOff = 0
		}
	}
}

// openProblems shows the panel. Re-opening keeps the filter but starts the
// cursor at the top: the list is rebuilt on every frame, and a remembered index
// into a list that may have shrunk is a bug waiting for a slow server.
func (m *Model) openProblems() {
	m.problemsOpen = true
	m.problemsInput = false
	m.problemsSel = 0
	m.problemsOff = 0
	m.msg = ""
	m.clampProblems()
}

func (m *Model) closeProblems() {
	m.problemsOpen = false
	m.problemsInput = false
	m.msg = ""
}

// openSelectedProblem opens the row under the cursor.
func (m *Model) openSelectedProblem() {
	list := m.problemsFiltered()
	if len(list) == 0 {
		m.msg = m.t("msg.problems_none")
		return
	}
	if m.problemsSel >= len(list) {
		m.problemsSel = len(list) - 1
	}
	p := list[m.problemsSel]
	m.openLocation(p.path, p.line+1, p.col+1)
}

// handleProblems drives the panel. The filter field takes the keyboard first
// while it is open: `/` is a command, the characters after it are text.
func (m *Model) handleProblems(s string, msg tea.KeyPressMsg) tea.Cmd {
	if m.problemsInput {
		switch m.paneCmd("problems-input", s) {
		case "problems-input.cancel":
			m.problemsInput = false
			m.problemsQ = nil
			m.problemsSel, m.problemsOff = 0, 0
			m.clampProblems()
		case "problems-input.apply":
			m.problemsInput = false
			m.clampProblems()
		case "problems-input.erase":
			if len(m.problemsQ) > 0 {
				m.problemsQ = m.problemsQ[:len(m.problemsQ)-1]
				m.problemsSel, m.problemsOff = 0, 0
				m.clampProblems()
			}
		case paneUnbound:
			return nil
		default:
			if msg.Text != "" {
				m.problemsQ = append(m.problemsQ, []rune(msg.Text)...)
				m.problemsSel, m.problemsOff = 0, 0
				m.clampProblems()
			}
		}
		return nil
	}
	step := m.problemsPanelHeight() - 3
	switch m.paneCmd("problems", s) {
	case "problems.close":
		m.closeProblems()
		return nil
	case "problems.filter":
		m.problemsInput = true
		return nil
	case "problems.enter":
		m.openSelectedProblem()
		return nil
	case "problems.up":
		m.problemsSel--
	case "problems.down":
		m.problemsSel++
	case "problems.page-up":
		m.problemsSel -= step
	case "problems.page-down":
		m.problemsSel += step
	case "problems.top":
		m.problemsSel = 0
	case "problems.bottom":
		m.problemsSel = len(m.problemsFiltered()) - 1
	case paneUnbound:
		return nil
	default:
		return nil
	}
	m.clampProblems()
	return nil
}

// problemSeverity is the letter and colour of one row. A task location is an
// error by definition: it came from a run that failed.
func problemSeverity(sev int) (string, lipgloss.Style) {
	switch sev {
	case 1:
		return "E", diagErrStyle
	case 2:
		return "W", diagWarnStyle
	case 3:
		return "I", diagInfoStyle
	default:
		return "H", diagInfoStyle
	}
}

// problemsPanel renders the dock: counts in the header, the rows, the filter
// line and the key hint.
func (m Model) problemsPanel() []string {
	rows := make([]string, 0, m.problemsPanelHeight())
	rows = append(rows, m.problemsHeader())

	list := m.problemsFiltered()
	visible := m.problemsPanelHeight() - 3
	if len(list) == 0 {
		rows = append(rows, statusStyle.Render(padTo(" "+m.t("problems.empty"), m.width)))
	} else {
		end := m.problemsOff + visible
		if end > len(list) {
			end = len(list)
		}
		for i := m.problemsOff; i < end; i++ {
			rows = append(rows, m.problemRow(list[i], i == m.problemsSel))
		}
	}
	rows = append(rows, m.problemsFilterLine())
	rows = append(rows, hintStyle.Render(padTo(" "+m.t("problems.hint"), m.width)))
	return rows
}

func (m Model) problemsHeader() string {
	list := m.problemList()
	var errors, warnings, others int
	for _, p := range list {
		switch p.severity {
		case 1:
			errors++
		case 2:
			warnings++
		default:
			others++
		}
	}
	title := statusHiStyle.Render(" " + m.t("problems.title") + " ")
	counts := statusStyle.Render(fmt.Sprintf(m.t("problems.counts"), errors, warnings, others))
	line := title + " " + counts
	if q := string(m.problemsQ); q != "" {
		line += statusStyle.Render("  /" + q)
	}
	fill := m.width - lipgloss.Width(line)
	if fill > 0 {
		line += statusStyle.Render(strings.Repeat(" ", fill))
	}
	return line
}

func (m Model) problemRow(p problem, selected bool) string {
	letter, style := problemSeverity(p.severity)
	loc := fmt.Sprintf("%s:%d:%d", m.relPath(p.path), p.line+1, p.col+1)
	suffix := ""
	if p.source != "" {
		suffix = "  " + p.source
	}
	// The source is the last column and the first thing a wide message would
	// eat: reserve its width before clipping the message, or a failed task's
	// row loses the name that says where the complaint came from.
	avail := m.width - len([]rune(loc)) - lipgloss.Width(suffix) - 5
	msg := clipRunLine(strings.ReplaceAll(p.message, "\n", " "), avail)
	label := " " + style.Render(letter) + " " + loc + "  " + msg
	if suffix != "" {
		label += hintStyle.Render(suffix)
	}
	if selected {
		return statusHiStyle.Reverse(true).Render(padTo(label, m.width))
	}
	return padTo(label, m.width)
}

func (m Model) problemsFilterLine() string {
	line := hintStyle.Render(" "+m.t("problems.filter")) + string(m.problemsQ)
	if m.problemsInput {
		line += cursorStyle.Render(" ")
	}
	return padTo(line, m.width)
}
