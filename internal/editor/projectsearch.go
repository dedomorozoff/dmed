package editor

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/debug"
)

// Shared search machinery: one matcher for the in-file search (Ctrl+F) and
// for Find in Project (Ctrl+Shift+F), so smart case and regex mode behave
// identically in both. A literal query with no uppercase rune matches
// case-insensitively (smart case, like grep --smart-case); regex mode is
// toggled in the search prompt with Tab and follows the same rule by
// embedding (?i). An invalid regex pattern matches nothing — the hint says
// so — because silently degrading to a literal match would make the model
// (or the human) click through matches that are not there.

// searchMatcher is the TUI-free matcher used by the buffer search and the
// project walk.

// hasUpper reports whether the query contains an uppercase rune. Find in
// Project and the in-file search share the smart-case rule: a no-uppercase
// query is matched case-insensitively.
func hasUpper(query []rune) bool {
	for _, r := range query {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

// foldEqual is the per-rune case-folding comparison of strings.EqualFold
// without folding the line into a new slice, so match columns stay valid.
func foldEqual(a, b rune) bool {
	if a == b {
		return true
	}
	for fa := unicode.SimpleFold(a); fa != a; fa = unicode.SimpleFold(fa) {
		if fa == b {
			return true
		}
	}
	return false
}

// matchLiteral finds every occurrence of query on one line, case-folded or not.
func matchLiteral(line, query []rune, insensitive bool) []searchMatch {
	if len(query) == 0 || len(line) < len(query) {
		return nil
	}
	var out []searchMatch
	for i := 0; i <= len(line)-len(query); i++ {
		matched := true
		for j, q := range query {
			r := line[i+j]
			if insensitive {
				if !foldEqual(r, q) {
					matched = false
					break
				}
			} else if r != q {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, searchMatch{col: i, length: len(query)})
			i += len(query) - 1
		}
	}
	return out
}

// matchRegexpLine converts the regexp's byte offsets into rune columns, which
// is what cursor/highlight code uses everywhere else.
func matchRegexpLine(re *regexp.Regexp, line string) []searchMatch {
	locs := re.FindAllStringIndex(line, -1)
	if len(locs) == 0 {
		return nil
	}
	out := make([]searchMatch, 0, len(locs))
	prevByte, prevRune := 0, 0
	for _, loc := range locs {
		if loc[0] > prevByte {
			prevRune += utf8.RuneCountInString(line[prevByte:loc[0]])
		}
		// A zero-width match (e.g. `a*`) would highlight nothing; anchor
		// patterns silently produce those, so skip them.
		if loc[1] > loc[0] {
			out = append(out, searchMatch{
				col:    prevRune,
				length: utf8.RuneCountInString(line[loc[0]:loc[1]]),
			})
		}
		prevByte = loc[0]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// searchMatcher is the TUI-free matcher used by the buffer search and the
// project walk.
type searchMatcher struct {
	query   []rune
	insens  bool
	re      *regexp.Regexp // non-nil in regex mode with a valid pattern
	invalid bool           // regex mode with an un-compilable pattern
}

// newSearchMatcher builds the matcher for one query. In regex mode with an
// invalid pattern the matcher matches nothing and reports the reason.
func newSearchMatcher(query []rune, regex bool) *searchMatcher {
	sm := &searchMatcher{query: query, insens: !hasUpper(query)}
	if regex {
		pattern := string(query)
		if sm.insens {
			pattern = "(?i)" + pattern
		}
		if re, err := regexp.Compile(pattern); err == nil {
			sm.re = re
		} else {
			sm.invalid = true
		}
	}
	return sm
}

// match returns every match on one line (without a line number; callers add it).
func (sm *searchMatcher) match(line []rune) []searchMatch {
	if len(sm.query) == 0 || sm.invalid {
		return nil
	}
	if sm.re != nil {
		return matchRegexpLine(sm.re, string(line))
	}
	return matchLiteral(line, sm.query, sm.insens)
}

// substitute replaces every match on one line and reports how many occurrences
// landed. It is the replace counterpart of match, on purpose: the project-wide
// replace must change exactly the occurrences the Find panel listed, so a
// literal query honours smart case here too, and a regex skips the zero-width
// matches matchRegexpLine skips (replacing those would append the replacement
// everywhere and still count them as hits).
func (sm *searchMatcher) substitute(line, repl string) (string, int) {
	if len(sm.query) == 0 || sm.invalid {
		return line, 0
	}
	if sm.re != nil {
		// Byte offsets, spliced right to left so an earlier replacement never
		// moves the offsets of the ones after it. re.Expand is what gives $1 /
		// ${name} the same meaning as in the in-file replace, and it needs the
		// submatch indices of the whole match, not just its bounds.
		locs := sm.re.FindAllStringSubmatchIndex(line, -1)
		out := line
		n := 0
		for i := len(locs) - 1; i >= 0; i-- {
			loc := locs[i]
			if loc[1] <= loc[0] {
				continue
			}
			newest := sm.re.Expand(nil, []byte(repl), []byte(line), loc)
			out = line[:loc[0]] + string(newest) + out[loc[1]:]
			n++
		}
		return out, n
	}
	runes := []rune(line)
	hits := matchLiteral(runes, sm.query, sm.insens)
	if len(hits) == 0 {
		return line, 0
	}
	rep := []rune(repl)
	out := runes
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		spliced := make([]rune, 0, len(out)-h.length+len(rep))
		spliced = append(spliced, out[:h.col]...)
		spliced = append(spliced, rep...)
		spliced = append(spliced, out[h.col+h.length:]...)
		out = spliced
	}
	return string(out), len(hits)
}

// countIn counts the occurrences in raw file bytes, one line at a time with the
// terminator left out of the match. It is the same rule match() applies, so a
// preview row for a file that stays out of the series can still tell the user how
// many matches it holds.
func (sm *searchMatcher) countIn(data []byte) int {
	total := 0
	for _, chunk := range splitKeepEndings(data) {
		body, _ := splitEnding(chunk)
		total += len(sm.match([]rune(body)))
	}
	return total
}

// matchRanges is the in-file searcher's view of one line: it uses the memoized
// regex (a regexp compiles once per query, not per rendered line).
func (m *Model) matchRanges(line []rune) []searchMatch {
	if len(m.searchQuery) == 0 {
		return nil
	}
	if m.searchRegex {
		if re := m.searchRegexCompiled(); re != nil {
			return matchRegexpLine(re, string(line))
		}
		return nil
	}
	return matchLiteral(line, m.searchQuery, !hasUpper(m.searchQuery))
}

// searchRegexCompiled memoizes the compiled query regex. It was worth the two
// fields: rendering compiles free of per-line regexp.Compile calls even inside
// a 10k-line find-in-file scan.
func (m *Model) searchRegexCompiled() *regexp.Regexp {
	q := string(m.searchQuery)
	if q == "" {
		return nil
	}
	if m.searchReQuery == q {
		return m.searchRe
	}
	pattern := q
	if !hasUpper(m.searchQuery) {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	m.searchReQuery = q
	if err != nil {
		m.searchRe = nil
	} else {
		m.searchRe = re
	}
	return m.searchRe
}

// searchRegexBad reports whether regex mode is on with an un-compilable
// pattern, so the hint can say why nothing matches.
func (m Model) searchRegexBad() bool {
	return m.searchRegex && len(m.searchQuery) > 0 && m.searchRegexCompiled() == nil
}

// ---------- Find in Project ----------

const (
	// projSearchMaxHits caps the total result set: past that the panel stops
	// being human-navigable and the model cannot read it either.
	projSearchMaxHits = 500
	// projSearchBatchSz is how many hits one streamed message may carry.
	projSearchBatchSz = 60
	// projSearchVisible is the top of the results list shown at once.
	projSearchVisible = 10
	// projSearchMaxLine bounds one scanned line (bufio.Scanner needs an upper
	// buffer size; 1 MiB generously covers generated code).
	projSearchMaxLine = 1 << 20
)

// projSearchStop is only a stop sentinel for searchProject (filepath.Walk
// propagates fn errors); searchProject callers ignore it.
var projSearchStop = errors.New("project search: hit cap reached")

type projHit struct {
	path string // slash-separated path relative to the project root
	line int    // 0-based
	col  int    // rune column of the first match
	text string // the full matching line (truncated at render time)
}

// projSearchMsg streams one batch of hits to the model; done closes the scan.
type projSearchMsg struct {
	gen  int
	hits []projHit
	done bool
}

// startProjectSearch opens the panel in prompt mode, keeping any previous
// results visible until Enter re-runs them.
func (m *Model) startProjectSearch() {
	m.projSearchOpen = true
	m.projSearchInput = true
	// Switching flavours orphans whatever scan is in flight: both lists answer to
	// the same generation, so a late replace batch must not append rows to a find
	// panel (and the row renderer would index the wrong list).
	m.projSearchRepl = false
	m.projReplStep = 0
	m.projReplCh = nil
	m.projReplScan = false
	m.projReplFiles = nil
	m.projReplOrder = nil
	m.projReplStats = projReplStats{}
	m.projSearchSel = 0
	m.projSearchOff = 0
}

// runProjectSearch scans the project tree in the background and streams hits
// through projSearchCh. It never blocks the UI thread; a second search bumps
// the generation and orphans the first one, whose late batches are dropped.
func (m *Model) runProjectSearch() tea.Cmd {
	if len(m.projSearchQ) == 0 {
		return nil
	}
	m.projSearchGen++
	gen := m.projSearchGen
	m.projSearchHits = nil
	m.projSearchSel = 0
	m.projSearchOff = 0
	m.projSearchInput = false
	m.projSearchScan = true
	query := string(m.projSearchQ)
	regex := m.projSearchRegex
	filter := newPathFilter(string(m.projSearchInc), string(m.projSearchExc))
	skip := m.newProjectSkip()
	base := m.baseDir()
	ch := make(chan projSearchMsg, 8)
	m.projSearchCh = ch
	go debug.CapturePanicReport(func() {
		sm := newSearchMatcher([]rune(query), regex)
		var batch []projHit
		count := 0
		flush := func(done bool) {
			select {
			case ch <- projSearchMsg{gen: gen, hits: batch, done: done}:
			case <-time.After(2 * time.Second):
			}
			batch = nil
		}
		_ = searchProject(base, skip, filter, sm, func(rel string, ln int, line []rune, hits []searchMatch) bool {
			for _, hit := range hits {
				batch = append(batch, projHit{
					path: rel,
					line: ln,
					col:  hit.col,
					text: string(line),
				})
				count++
			}
			if len(batch) >= projSearchBatchSz {
				flush(false)
			}
			return count < projSearchMaxHits
		})
		flush(true)
	})
	return waitForProjSearch(ch)
}

func waitForProjSearch(ch <-chan projSearchMsg) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg { return <-ch }
}

func (m *Model) handleProjSearchMessage(msg projSearchMsg) {
	// Resending projSearchMsg without a generation guard would leave two
	// minutes of UI churn after Ctrl+Shift+F one query apart.
	if msg.gen != m.projSearchGen {
		return
	}
	m.projSearchHits = append(m.projSearchHits, msg.hits...)
	if msg.done {
		m.projSearchScan = false
		// Stop re-arming the reader on a finished channel: a later
		// waitForProjSearch(m.projSearchCh) would block forever on nothing.
		m.projSearchCh = nil
	}
}

// pathFilter narrows a project walk by file globs: the `-g` half of rg, with
// the file-finder's pattern language (`**`, `?`, character classes). A pattern
// without a slash matches the base name, so `*.go` means "every Go file" and
// not only the ones at the root; a pattern with one matches the path relative to
// the project root, so `internal/**` works as it reads. Patterns are separated
// by commas, because the prompt is one line and a comma cannot be part of a
// path on any platform the editor runs on. An un-compilable pattern matches
// nothing rather than everything: the editorconfig rule, and the only one a
// search can state honestly.
type pathFilter struct {
	include []string
	exclude []string
}

func newPathFilter(include, exclude string) pathFilter {
	return pathFilter{include: splitGlobList(include), exclude: splitGlobList(exclude)}
}

func splitGlobList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if part = strings.TrimSpace(filepath.ToSlash(part)); part != "" {
			out = append(out, strings.TrimPrefix(part, "./"))
		}
	}
	return out
}

// empty reports whether the filter lets everything through.
func (f pathFilter) empty() bool { return len(f.include) == 0 && len(f.exclude) == 0 }

// allow reports whether rel (slash-separated, relative to the root) is in the
// set the user asked to search.
func (f pathFilter) allow(rel string) bool {
	rel = filepath.ToSlash(rel)
	if len(f.include) > 0 && !matchAnyGlob(f.include, rel) {
		return false
	}
	return !matchAnyGlob(f.exclude, rel)
}

func matchAnyGlob(pats []string, rel string) bool {
	for _, pat := range pats {
		target := rel
		if !strings.Contains(pat, "/") {
			target = path.Base(rel)
		}
		if matchGlob(pat, target) {
			return true
		}
	}
	return false
}

// describe is the status-line form: what is being searched and what is not.
func (f pathFilter) describe() string {
	var parts []string
	if len(f.include) > 0 {
		parts = append(parts, strings.Join(f.include, ","))
	}
	if len(f.exclude) > 0 {
		parts = append(parts, "−"+strings.Join(f.exclude, ","))
	}
	return strings.Join(parts, " ")
}

// searchProject scans every readable file under root with the matcher, calling
// visit per matching line. It shares the walk and skip rules with the AI
// filesystem tools (walkProject + projectSkip). visit returns false to stop
// the scan; the stop reason is surfaced as the error, matching how
// filepath.Walk carries fn errors.
func searchProject(base string, skip projectSkip, filter pathFilter, sm *searchMatcher, visit func(rel string, ln int, line []rune, hits []searchMatch) bool) error {
	var stop error
	_ = walkProject(base, skip, func(p string, info os.FileInfo) error {
		rel, rerr := filepath.Rel(base, p)
		if rerr != nil {
			return nil
		}
		if !filter.allow(rel) {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return nil // unreadable: skip, keep walking
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), projSearchMaxLine)
		ln := 0
		for sc.Scan() {
			text := sc.Text()
			line := []rune(text)
			hits := sm.match(line)
			if len(hits) > 0 {
				if !visit(filepath.ToSlash(rel), ln, line, hits) {
					stop = projSearchStop
					return projSearchStop
				}
			}
			ln++
		}
		return nil
	})
	return stop
}

func (m *Model) handleProjSearch(s string, msg tea.KeyPressMsg) tea.Cmd {
	// Replace in Project shares this panel and its keys, but the prompt has two
	// steps and the list holds files instead of hits.
	if m.projSearchRepl {
		if m.projSearchInput {
			return m.handleProjReplInput(s, msg)
		}
		return m.handleProjReplList(s, msg)
	}
	if m.projGlobOpen {
		return m.handleProjGlobs(s, msg)
	}
	if m.projSearchInput {
		return m.handleProjSearchInput(s, msg)
	}
	switch m.paneCmd("proj-search", s) {
	case "proj-search.close":
		m.stopProjectSearch()
	case "proj-search.up":
		if n := len(m.projSearchHits); n > 0 {
			m.jumpProjSel((m.projSearchSel - 1 + n) % n)
		}
	case "proj-search.page-up":
		m.jumpProjSel(m.projSearchSel - projSearchVisible)
	case "proj-search.page-down":
		m.jumpProjSel(m.projSearchSel + projSearchVisible)
	case "proj-search.down":
		if n := len(m.projSearchHits); n > 0 {
			m.jumpProjSel((m.projSearchSel + 1) % n)
		}
	case "proj-search.open":
		if i := m.projSearchSel; len(m.projSearchHits) > 0 && i < len(m.projSearchHits) {
			m.openProjHit(m.projSearchHits[i])
		}
	case "proj-search.globs":
		// Two glob fields share one prompt line: a third input box in the
		// results list would be a form to learn, while `g` is one key the hint
		// row names and Tab moves between the two halves.
		m.projGlobOpen = true
		m.projGlobField = 0
	case paneUnbound:
		return nil
	default:
		// Typing over the results goes back into the prompt with the query.
		if len(msg.Text) > 0 {
			m.projSearchInput = true
			m.projSearchQ = append(m.projSearchQ, []rune(msg.Text)...)
		}
	}
	return nil
}

func (m *Model) handleProjSearchInput(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("proj-search-input", s) {
	case "proj-search-input.close":
		m.stopProjectSearch()
	case "proj-search-input.toggle-regex":
		m.projSearchRegex = !m.projSearchRegex
	case "proj-search-input.run":
		return m.runProjectSearch()
	case "proj-search-input.erase":
		if n := len(m.projSearchQ); n > 0 {
			m.projSearchQ = m.projSearchQ[:n-1]
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			m.projSearchQ = append(m.projSearchQ, []rune(msg.Text)...)
		}
	}
	return nil
}

// stopProjectSearch closes the panel. An in-flight scan is orphaned (its
// generation) rather than cancelled: the sweep is cheap and the model does not
// need to sit around waiting on a goroutine address.
// handleProjGlobs drives the file-glob prompt: Tab moves between the include
// and exclude fields, Enter re-runs the search with them, Esc goes back to the
// results without touching them. The filters are stored separately from the
// query, so running a new query keeps the file type the user narrowed to.
func (m *Model) handleProjGlobs(s string, msg tea.KeyPressMsg) tea.Cmd {
	switch m.paneCmd("proj-glob", s) {
	case "proj-glob.close":
		m.projGlobOpen = false
	case "proj-glob.apply":
		m.projGlobOpen = false
		if len(m.projSearchQ) == 0 {
			return nil
		}
		return m.runProjectSearch()
	case "proj-glob.next":
		m.projGlobField = (m.projGlobField + 1) % 2
	case "proj-glob.erase":
		if f := m.projGlobFieldRunes(); len(*f) > 0 {
			*f = (*f)[:len(*f)-1]
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			f := m.projGlobFieldRunes()
			*f = append(*f, []rune(msg.Text)...)
		}
	}
	return nil
}

// projGlobFieldRunes points at the field Tab last focused.
func (m *Model) projGlobFieldRunes() *[]rune {
	if m.projGlobField == 1 {
		return &m.projSearchExc
	}
	return &m.projSearchInc
}

func (m *Model) stopProjectSearch() {
	m.projSearchOpen = false
	m.projSearchGen++
	m.projSearchCh = nil
	m.projSearchScan = false
	// The replace half goes with it: a preview the user closed is not a series
	// that may still be applied, and the review overlay reads from it.
	m.projSearchRepl = false
	m.projReplStep = 0
	m.projReplCh = nil
	m.projReplScan = false
	m.projReplFiles = nil
	m.projReplOrder = nil
	m.projReplStats = projReplStats{}
	m.projReplReview = false
	m.projReplRows = nil
	m.projReplLeft = nil
	m.projReplRight = nil
}

// projListLen is how many rows the panel's list holds right now: hits in Find in
// Project, files in Replace in Project. Selection and scrolling are shared, so
// everything that bounds them asks here instead of reaching for one of the lists.
func (m Model) projListLen() int {
	if m.projSearchRepl {
		return len(m.projReplFiles)
	}
	return len(m.projSearchHits)
}

// jumpProjSel moves the selection to sel and scrolls the visible window so it
// stays in view.
func (m *Model) jumpProjSel(sel int) {
	n := m.projListLen()
	if sel < 0 {
		sel = 0
	} else if sel >= n {
		sel = n - 1
	}
	m.projSearchSel = sel
	if n == 0 {
		m.projSearchSel = 0
		m.projSearchOff = 0
		return
	}
	if n <= projSearchVisible {
		m.projSearchOff = 0
		return
	}
	if m.projSearchSel > n-projSearchVisible {
		m.projSearchOff = n - projSearchVisible
	}
	if m.projSearchSel < m.projSearchOff {
		m.projSearchOff = m.projSearchSel
	}
	if m.projSearchSel >= m.projSearchOff+projSearchVisible {
		m.projSearchOff = m.projSearchSel - projSearchVisible + 1
	}
}

// openProjHit puts the cursor on the match and leaves the panel open: the
// next hit stays one Enter away.
func (m *Model) openProjHit(h projHit) {
	full := normalizePath(m.baseDir(), filepath.FromSlash(h.path))
	m.pushJump()
	m.focusOrOpen(full)
	if t := m.cur(); t != nil {
		t.buf.SetCursor(h.line, h.col)
		t.buf.Deselect()
	}
	m.clampScroll()
}

// statusHint is the prompt-row suffix showing why the list looks as it does.
func (m Model) projSearchStatus() string {
	if m.projSearchRepl {
		return m.projReplStatus()
	}
	if m.projSearchScan {
		return m.t("psearch.scanning")
	}
	status := ""
	if len(m.projSearchHits) > 0 {
		status = fmt.Sprintf(" [%d]", len(m.projSearchHits))
	} else {
		status = m.t("psearch.no_matches")
	}
	// The filter is part of the answer to "why is this list empty": a query
	// that finds nothing because `*.go` is still on from a previous search
	// must say so rather than look broken.
	if d := newPathFilter(string(m.projSearchInc), string(m.projSearchExc)).describe(); d != "" {
		status += " · " + d
	}
	return status
}

func (m Model) projSearchHint() string {
	if m.projSearchRepl {
		return m.projReplHint()
	}
	if m.projGlobOpen {
		return m.t("psearch.hint_globs")
	}
	if m.projSearchInput {
		return m.t("psearch.hint_input")
	}
	return m.t("psearch.hint_results")
}
