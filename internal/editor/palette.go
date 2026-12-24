package editor

import (
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"dmed/internal/config"
)

// The kinds of things the palette can offer. The commands are the default;
// the "search everywhere" mode adds the project files and the settings.
const (
	paletteKindCommand = ""
	paletteKindFile    = "file"
	paletteKindSetting = "setting"
)

type commandItem struct {
	id     string
	kind   string
	title  string
	desc   string
	action func(m *Model) tea.Cmd
}

func (m *Model) getPaletteCommands() []commandItem {
	cmds := []commandItem{
		{id: "symbols", title: "cmd.symbols_t", desc: "cmd.symbols_d", action: func(m *Model) tea.Cmd { return m.openWorkspaceSymbols() }},
		{id: "save", title: "cmd.save_t", desc: "cmd.save_d", action: func(m *Model) tea.Cmd { return m.saveActive() }},
		{id: "save_as", title: "cmd.save_as_t", desc: "cmd.save_as_d", action: func(m *Model) tea.Cmd { m.startSavePrompt(); return nil }},
		{id: "close_tab", title: "cmd.close_tab_t", desc: "cmd.close_tab_d", action: func(m *Model) tea.Cmd { return m.closeTab() }},
		{id: "open", title: "cmd.open_t", desc: "cmd.open_d", action: func(m *Model) tea.Cmd { m.startPrompt(); return nil }},
		{id: "open_folder", title: "cmd.open_folder_t", desc: "cmd.open_folder_d", action: func(m *Model) tea.Cmd { m.startFolderBrowser(); return nil }},
		{id: "new_file", title: "cmd.new_file_t", desc: "cmd.new_file_d", action: func(m *Model) tea.Cmd { m.startNewFilePrompt(); return nil }},
		{id: "new_folder", title: "cmd.new_folder_t", desc: "cmd.new_folder_d", action: func(m *Model) tea.Cmd { m.startNewFolderPrompt(); return nil }},
		{id: "finder", title: "cmd.finder_t", desc: "cmd.finder_d", action: func(m *Model) tea.Cmd { m.startFinder(); return nil }},
		{id: "search", title: "cmd.search_t", desc: "cmd.search_d", action: func(m *Model) tea.Cmd { m.startSearch(); return nil }},
		{id: "proj_search", title: "cmd.proj_search_t", desc: "cmd.proj_search_d", action: func(m *Model) tea.Cmd { m.startProjectSearch(); return nil }},
		{id: "proj_replace", title: "cmd.proj_replace_t", desc: "cmd.proj_replace_d", action: func(m *Model) tea.Cmd { m.startProjectReplace(); return nil }},
		{id: "merge_ours", title: "cmd.merge_ours_t", desc: "cmd.merge_ours_d", action: func(m *Model) tea.Cmd { m.resolveMergeConflict(conflictOurs); return nil }},
		{id: "merge_theirs", title: "cmd.merge_theirs_t", desc: "cmd.merge_theirs_d", action: func(m *Model) tea.Cmd { m.resolveMergeConflict(conflictTheirs); return nil }},
		{id: "merge_both", title: "cmd.merge_both_t", desc: "cmd.merge_both_d", action: func(m *Model) tea.Cmd { m.resolveMergeConflict(conflictBoth); return nil }},
		{id: "lsp_rename", title: "cmd.lsp_rename_t", desc: "cmd.lsp_rename_d", action: func(m *Model) tea.Cmd { m.startLspRename(); return nil }},
		{id: "lsp_actions", title: "cmd.lsp_actions_t", desc: "cmd.lsp_actions_d", action: func(m *Model) tea.Cmd { return m.startLspActions() }},
		{id: "lsp_format", title: "cmd.lsp_format_t", desc: "cmd.lsp_format_d", action: func(m *Model) tea.Cmd { return m.lspFormatCmd() }}, // Ctrl+Alt+L (and the legacy Ctrl+Alt+F)
		{id: "lsp_add", title: "cmd.lsp_add_t", desc: "cmd.lsp_add_d", action: func(m *Model) tea.Cmd { m.startLspAddPrompt(); return nil }},
		{id: "lsp_install", title: "cmd.lsp_install_t", desc: "cmd.lsp_install_d", action: func(m *Model) tea.Cmd { return m.openLspInstall() }},
		{id: "lsp_log", title: "cmd.lsp_log_t", desc: "cmd.lsp_log_d", action: func(m *Model) tea.Cmd { m.showLspLog(); return nil }},
		{id: "replace", title: "cmd.replace_t", desc: "cmd.replace_d", action: func(m *Model) tea.Cmd { m.startReplace(); return nil }},
		{id: "goto_line", title: "cmd.goto_line_t", desc: "cmd.goto_line_d", action: func(m *Model) tea.Cmd { m.startGotoPrompt(); return nil }},
		{id: "word_wrap", title: "cmd.word_wrap_t", desc: "cmd.word_wrap_d", action: func(m *Model) tea.Cmd { m.toggleWordWrap(); return nil }},
		{id: "sticky", title: "cmd.sticky_t", desc: "cmd.sticky_d", action: func(m *Model) tea.Cmd { m.toggleSticky(); return nil }},
		{id: "breadcrumbs", title: "cmd.breadcrumbs_t", desc: "cmd.breadcrumbs_d", action: func(m *Model) tea.Cmd { return m.toggleBreadcrumbs() }},
		{id: "markdown_preview", title: "cmd.md_preview_t", desc: "cmd.md_preview_d", action: func(m *Model) tea.Cmd { m.toggleMarkdownPreview(); return nil }},
		{id: "run_task", title: "cmd.run_t", desc: "cmd.run_d", action: func(m *Model) tea.Cmd { m.openRunPalette(); return nil }},
		{id: "run_stop", title: "cmd.run_stop_t", desc: "cmd.run_stop_d", action: func(m *Model) tea.Cmd { m.stopRun(); return nil }},
		{id: "run_close", title: "cmd.run_close_t", desc: "cmd.run_close_d", action: func(m *Model) tea.Cmd { m.closeRun(); return nil }},
		{id: "run_open_loc", title: "cmd.run_loc_t", desc: "cmd.run_loc_d", action: func(m *Model) tea.Cmd { m.openRunLocation(); return nil }},
		{id: "log_file", title: "cmd.log_file_t", desc: "cmd.log_file_d", action: func(m *Model) tea.Cmd { m.startLogPathPrompt(); return nil }},
		{id: "log_journal", title: "cmd.log_journal_t", desc: "cmd.log_journal_d", action: func(m *Model) tea.Cmd { return m.openLogJournal(true) }},
		{id: "log_journal_snap", title: "cmd.log_journal_snap_t", desc: "cmd.log_journal_snap_d", action: func(m *Model) tea.Cmd { return m.openLogJournal(false) }},
		{id: "term_open_loc", title: "cmd.term_loc_t", desc: "cmd.term_loc_d", action: func(m *Model) tea.Cmd { m.openTerminalLocationAtCursor(); return nil }},
		{id: "problems", title: "cmd.problems_t", desc: "cmd.problems_d", action: func(m *Model) tea.Cmd {
			if m.problemsOpen {
				m.closeProblems()
			} else {
				m.openProblems()
			}
			return nil
		}},
		{id: "undo", title: "cmd.undo_t", desc: "cmd.undo_d", action: func(m *Model) tea.Cmd { m.cur().buf.Undo(); return nil }},
		{id: "redo", title: "cmd.redo_t", desc: "cmd.redo_d", action: func(m *Model) tea.Cmd { m.cur().buf.Redo(); return nil }},
		{id: "uppercase", title: "cmd.uppercase_t", desc: "cmd.uppercase_d", action: func(m *Model) tea.Cmd { m.uppercaseActive(); return nil }},
		{id: "lowercase", title: "cmd.lowercase_t", desc: "cmd.lowercase_d", action: func(m *Model) tea.Cmd { m.lowercaseActive(); return nil }},
		{id: "sort_lines", title: "cmd.sort_lines_t", desc: "cmd.sort_lines_d", action: func(m *Model) tea.Cmd { m.sortLinesActive(); return nil }},
		{id: "trim_lines", title: "cmd.trim_lines_t", desc: "cmd.trim_lines_d", action: func(m *Model) tea.Cmd { m.trimTrailingActive(); return nil }},
		{id: "align_indent", title: "cmd.align_indent_t", desc: "cmd.align_indent_d", action: func(m *Model) tea.Cmd { m.alignIndentActive(); return nil }},
		{id: "number_lines", title: "cmd.number_lines_t", desc: "cmd.number_lines_d", action: func(m *Model) tea.Cmd { m.numberLinesActive(); return nil }},
		{id: "duplicate_line", title: "cmd.duplicate_line_t", desc: "cmd.duplicate_line_d", action: func(m *Model) tea.Cmd { m.cur().buf.DuplicateLine(); return nil }},
		{id: "delete_line", title: "cmd.delete_line_t", desc: "cmd.delete_line_d", action: func(m *Model) tea.Cmd { m.cur().buf.DeleteLine(); return nil }},
		{id: "move_line_up", title: "cmd.move_line_up_t", desc: "cmd.move_line_up_d", action: func(m *Model) tea.Cmd { m.cur().buf.MoveLineUp(); return nil }},
		{id: "move_line_down", title: "cmd.move_line_down_t", desc: "cmd.move_line_down_d", action: func(m *Model) tea.Cmd { m.cur().buf.MoveLineDown(); return nil }},
		{id: "toggle_comment", title: "cmd.toggle_comment_t", desc: "cmd.toggle_comment_d", action: func(m *Model) tea.Cmd { m.toggleComment(); return nil }},
		{id: "toggle_bookmark", title: "cmd.toggle_bookmark_t", desc: "cmd.toggle_bookmark_d", action: func(m *Model) tea.Cmd { m.toggleBookmarkAt(m.cur().buf.CurLine()); return nil }},
		{id: "fold_toggle", title: "cmd.fold_toggle_t", desc: "cmd.fold_toggle_d", action: func(m *Model) tea.Cmd { m.toggleFoldAtCursor(); return nil }},
		{id: "fold_all", title: "cmd.fold_all_t", desc: "cmd.fold_all_d", action: func(m *Model) tea.Cmd { m.toggleFoldAll(); return nil }},
		{id: "toggle_breakpoint", title: "cmd.toggle_breakpoint_t", desc: "cmd.toggle_breakpoint_d", action: func(m *Model) tea.Cmd { return m.toggleDebugBreakpoint() }},
		{id: "goto_definition", title: "cmd.goto_definition_t", desc: "cmd.goto_definition_d", action: func(m *Model) tea.Cmd { return m.gotoDefinition() }},
		{id: "jump_bracket", title: "cmd.jump_bracket_t", desc: "cmd.jump_bracket_d", action: func(m *Model) tea.Cmd { m.jumpToMatchingDelimiterActive(); return nil }},
		{id: "col_select_toggle", title: "cmd.col_select_t", desc: "cmd.col_select_d", action: func(m *Model) tea.Cmd { m.toggleColumnSelectionActive(); return nil }},
		{id: "select_inside_brackets", title: "cmd.select_inside_t", desc: "cmd.select_inside_d", action: func(m *Model) tea.Cmd { m.selectInsideBracketsActive(); return nil }},
		{id: "diag_next", title: "cmd.diag_next_t", desc: "cmd.diag_next_d", action: func(m *Model) tea.Cmd { m.nextDiagnostic(1); return nil }},
		{id: "hover", title: "cmd.hover_t", desc: "cmd.hover_d", action: func(m *Model) tea.Cmd { return m.startHoverCmd() }},
		{id: "refs", title: "cmd.refs_t", desc: "cmd.refs_d", action: func(m *Model) tea.Cmd { return m.startRefsCmd() }},
		{id: "outline", title: "cmd.outline_t", desc: "cmd.outline_d", action: func(m *Model) tea.Cmd { return m.startOutlineCmd() }},
		{id: "jump_back", title: "cmd.jump_back_t", desc: "cmd.jump_back_d", action: func(m *Model) tea.Cmd { m.jumpBack(); return nil }},
		{id: "jump_forward", title: "cmd.jump_forward_t", desc: "cmd.jump_forward_d", action: func(m *Model) tea.Cmd { m.jumpForward(); return nil }},
		{id: "tab_mru", title: "cmd.tab_mru_t", desc: "cmd.tab_mru_d", action: func(m *Model) tea.Cmd { return m.mruTab() }},
		{id: "last_edit", title: "cmd.last_edit_t", desc: "cmd.last_edit_d", action: func(m *Model) tea.Cmd { m.goToLastEdit(); return nil }},
		{id: "git_commit", title: "cmd.git_commit_t", desc: "cmd.git_commit_d", action: func(m *Model) tea.Cmd { m.openGitPanel(); return nil }},
		{id: "git_diff", title: "cmd.git_diff_t", desc: "cmd.git_diff_d", action: func(m *Model) tea.Cmd { m.openDiffView(); return nil }},
		{id: "git_next", title: "cmd.git_next_t", desc: "cmd.git_next_d", action: func(m *Model) tea.Cmd { m.jumpChange(1); return nil }},
		{id: "git_prev", title: "cmd.git_prev_t", desc: "cmd.git_prev_d", action: func(m *Model) tea.Cmd { m.jumpChange(-1); return nil }},
		{id: "git_blame", title: "cmd.git_blame_t", desc: "cmd.git_blame_d", action: func(m *Model) tea.Cmd { return m.toggleBlame() }},
		{id: "split_v", title: "cmd.split_v_t", desc: "cmd.split_v_d", action: func(m *Model) tea.Cmd { return m.splitVert() }},
		{id: "split_h", title: "cmd.split_h_t", desc: "cmd.split_h_d", action: func(m *Model) tea.Cmd { return m.splitHoriz() }},
		{id: "pane_focus", title: "cmd.pane_focus_t", desc: "cmd.pane_focus_d", action: func(m *Model) tea.Cmd { return m.focusOtherPane() }},
		{id: "pane_close", title: "cmd.pane_close_t", desc: "cmd.pane_close_d", action: func(m *Model) tea.Cmd { m.closePane(); return nil }},
		{id: "tree_toggle", title: "cmd.tree_toggle_t", desc: "cmd.tree_toggle_d", action: func(m *Model) tea.Cmd { m.toggleTree(); return nil }},
		{id: "tree_rename", title: "cmd.tree_rename_t", desc: "cmd.tree_rename_d", action: func(m *Model) tea.Cmd {
			if rel, ok := m.treeSelectedRel(); ok {
				m.startTreeRenamePrompt(rel)
			} else {
				m.msg = m.t("tree.no_selection")
			}
			return nil
		}},
		{id: "tree_duplicate", title: "cmd.tree_duplicate_t", desc: "cmd.tree_duplicate_d", action: func(m *Model) tea.Cmd {
			if rel, ok := m.treeSelectedRel(); ok {
				m.duplicateTreeEntry(rel)
				m.rebuildTree()
				m.refreshGitFiles()
			} else {
				m.msg = m.t("tree.no_selection")
			}
			return nil
		}},
		{id: "tree_delete", title: "cmd.tree_delete_t", desc: "cmd.tree_delete_d", action: func(m *Model) tea.Cmd {
			if rel, ok := m.treeSelectedRel(); ok {
				m.beginTreeConfirm("delete", rel)
			} else {
				m.msg = m.t("tree.no_selection")
			}
			return nil
		}},
		{id: "terminal", title: "cmd.terminal_t", desc: "cmd.terminal_d", action: func(m *Model) tea.Cmd { return m.toggleTerminal() }},
		{id: "debug", title: "cmd.debug_t", desc: "cmd.debug_d", action: func(m *Model) tea.Cmd {
			m.dapOpen = !m.dapOpen
			if m.dapOpen {
				m.termOpen = false
			}
			return nil
		}},
		{id: "ai_chat", title: "cmd.ai_chat_t", desc: "cmd.ai_chat_d", action: func(m *Model) tea.Cmd { m.toggleChat(); return nil }},
		{id: "debug_ask_ai", title: "cmd.debug_ask_ai_t", desc: "cmd.debug_ask_ai_d", action: func(m *Model) tea.Cmd { return m.askAIAboutStop() }},
		{id: "ai_inline", title: "cmd.ai_inline_t", desc: "cmd.ai_inline_d", action: func(m *Model) tea.Cmd { m.startInlineRequest(); return nil }},
		{id: "ai_settings", title: "cmd.ai_settings_t", desc: "cmd.ai_settings_d", action: func(m *Model) tea.Cmd { return m.startAISettings() }},
		{id: "ai_consent", title: "cmd.ai_consent_t", desc: "cmd.ai_consent_d", action: func(m *Model) tea.Cmd { m.openAIConsent(); return nil }},
		{id: "model_pick", title: "cmd.model_pick_t", desc: "cmd.model_pick_d", action: func(m *Model) tea.Cmd { return m.openModelPick() }},
		{id: "ai_mode", title: "cmd.ai_mode_t", desc: "cmd.ai_mode_d", action: func(m *Model) tea.Cmd { m.toggleMode(); return nil }},
		{id: "dap_settings", title: "cmd.dap_settings_t", desc: "cmd.dap_settings_d", action: func(m *Model) tea.Cmd { m.startDAPCfg(); return nil }},
		{id: "agent_tasks", title: "cmd.agent_tasks_t", desc: "cmd.agent_tasks_d", action: func(m *Model) tea.Cmd { return m.openAgentPanel() }},
		{id: "agent_new", title: "cmd.agent_new_t", desc: "cmd.agent_new_d", action: func(m *Model) tea.Cmd { return m.startAgentTaskPrompt() }},
		{id: "agent_undo", title: "cmd.agent_undo_t", desc: "cmd.agent_undo_d", action: func(m *Model) tea.Cmd { m.undoLastAgentApply(); return nil }},
		{id: "version", kind: "version", title: "Version", desc: "Show dmed version", action: func(m *Model) tea.Cmd { m.msg = "dmed " + m.Version; return nil }},
		{id: "update_check", title: "cmd.update_check_t", desc: "cmd.update_check_d", action: func(m *Model) tea.Cmd { return m.checkUpdateNow() }},
		{id: "update_apply", title: "cmd.update_apply_t", desc: "cmd.update_apply_d", action: func(m *Model) tea.Cmd { return m.applyUpdate() }},
		{id: "settings", title: "cmd.settings_t", desc: "cmd.settings_d", action: func(m *Model) tea.Cmd { m.openConfigFile(); return nil }},
		{id: "search_everywhere", title: "cmd.search_everywhere_t", desc: "cmd.search_everywhere_d", action: func(m *Model) tea.Cmd { m.startSearchEverywhere(); return nil }},
		{id: "help", title: "cmd.help_t", desc: "cmd.help_d", action: func(m *Model) tea.Cmd { m.helpOpen = true; m.helpScroll = 0; return nil }},
		{id: "quit", title: "cmd.quit_t", desc: "cmd.quit_d", action: func(m *Model) tea.Cmd { return m.requestQuit() }},
		{id: "lang_select", title: "cmd.lang_select_t", desc: "cmd.lang_select_d", action: func(m *Model) tea.Cmd { m.openLangChooser(); return nil }},
		{id: "theme_settings", title: "cmd.theme_settings_t", desc: "cmd.theme_settings_d", action: func(m *Model) tea.Cmd { m.startThemeCfg(); return nil }},
		{id: "plugin_store", title: "cmd.plugin_store_t", desc: "cmd.plugin_store_d", action: func(m *Model) tea.Cmd { return m.openPluginStore() }},
	}
	for _, c := range m.plugins.Commands() {
		id := c.ID
		cmds = append(cmds, commandItem{id: id, title: c.Title, desc: c.Desc, action: func(m *Model) tea.Cmd { m.plugins.RunCommand(m, id); return nil }})
	}
	return cmds
}

// cmdTitle returns the localized command title. Files and settings carry
// their own text, so only the commands go through the translator.
func (m Model) cmdTitle(c commandItem) string {
	if c.kind == paletteKindCommand {
		return m.t(c.title)
	}
	return c.title
}

// cmdDesc returns the localized command description.
func (m Model) cmdDesc(c commandItem) string {
	if c.kind == paletteKindCommand {
		return m.t(c.desc)
	}
	return c.desc
}

// DumpPalette lists the palette command titles, one per line and sorted, in
// the language the loaded config selects — the exact strings `dmed --exec`
// passes to its `exec` step. A script cannot guess a title from an action
// name (`file.save` is "File: Save" on screen, and localized), so the list is
// printed rather than left to be copied by eye out of a running palette.
// Plugin commands and run tasks are included because the palette on screen
// offers them too; a title offered twice is printed once.
func DumpPalette() string {
	m := New()
	items := m.paletteItems()
	seen := make(map[string]bool, len(items))
	titles := make([]string, 0, len(items))
	for _, c := range items {
		t := m.cmdTitle(c)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		titles = append(titles, t)
	}
	sort.Strings(titles)
	if len(titles) == 0 {
		return ""
	}
	return strings.Join(titles, "\n") + "\n"
}

// paletteItems returns everything the palette can offer: the commands, and in
// the "search everywhere" mode the project files and the settings too.
func (m *Model) paletteItems() []commandItem {
	items := m.getPaletteCommands()
	// The run tasks are offered in both modes: they are commands the user
	// writes in a config file, not project files to open.
	items = append(items, m.paletteRunItems()...)
	if !m.paletteAll {
		return items
	}
	items = append(items, m.paletteFileItems()...)
	items = append(items, m.paletteSettingItems()...)
	return items
}

// paletteFileItems offers the project files, ready to be opened.
func (m *Model) paletteFileItems() []commandItem {
	base := m.baseDir()
	out := make([]commandItem, 0, len(m.paletteFiles))
	for _, rel := range m.paletteFiles {
		rel := rel
		out = append(out, commandItem{
			id:    "file:" + rel,
			kind:  paletteKindFile,
			title: rel,
			action: func(m *Model) tea.Cmd {
				m.openPath(filepath.Join(base, filepath.FromSlash(rel)))
				return nil
			},
		})
	}
	return out
}

// paletteSettingItems offers the configuration keys with their current
// values; picking one opens the configuration file.
func (m *Model) paletteSettingItems() []commandItem {
	settings := config.Settings(m.cfg)
	out := make([]commandItem, 0, len(settings))
	for _, s := range settings {
		s := s
		out = append(out, commandItem{
			id:    "setting:" + s.Section + "." + s.Key,
			kind:  paletteKindSetting,
			title: s.Section + "." + s.Key,
			desc:  s.Value,
			action: func(m *Model) tea.Cmd {
				m.openConfigFile()
				return nil
			},
		})
	}
	return out
}

// filterPalette ranks commands the fuzzy way, reusing the file finder's
// scorer: the palette stays consistent with Ctrl+O and subsequence matches
// ("nv f" finds "File: New File...") still work. A score of 0 from
// strings.Contains is not comparable to subsequence priorities, so the title
// and description are scored and the better hit wins.
func (m *Model) filterPalette() []commandItem {
	all := m.paletteItems()
	if len(m.paletteQ) == 0 {
		return all
	}
	q := string(m.paletteQ)
	type hit struct {
		item    commandItem
		score   int
		inTitle bool
	}
	hits := make([]hit, 0, len(all))
	for _, c := range all {
		best := -1
		inTitle := false
		// The title matters most: users name the command, not its tooltip.
		if sc := fuzzyScore(q, m.cmdTitle(c)); sc >= 0 {
			best = sc
			inTitle = true
		}
		if sc := fuzzyScore(q, m.cmdDesc(c)); sc > best {
			best = sc
		}
		if best >= 0 {
			hits = append(hits, hit{c, best, inTitle})
		}
	}
	// A title hit always outranks a description hit: a long tooltip is easy
	// to match as a subsequence, and without this rule typing a command's
	// name loses to a line of prose that happens to contain the letters.
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].inTitle != hits[j].inTitle {
			return hits[i].inTitle
		}
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return m.cmdTitle(hits[i].item) < m.cmdTitle(hits[j].item)
	})
	res := make([]commandItem, 0, len(hits))
	for _, h := range hits {
		res = append(res, h.item)
	}
	return res
}

func (m *Model) handlePalette(s string, msg tea.KeyPressMsg) tea.Cmd {
	hits := m.filterPalette()
	switch m.paneCmd("palette", s) {
	case "palette.close":
		m.paletteOpen = false
		m.paletteSel = 0
		m.paletteOffset = 0
		m.msg = ""
	case "palette.run":
		if len(hits) > 0 {
			if m.paletteSel >= len(hits) {
				m.paletteSel = 0
				m.paletteOffset = 0
			}
			sel := hits[m.paletteSel]
			m.paletteOpen = false
			m.paletteSel = 0
			m.paletteOffset = 0
			return sel.action(m)
		}
		m.paletteOpen = false
	case "palette.up":
		if len(hits) > 0 {
			m.paletteSel = (m.paletteSel - 1 + len(hits)) % len(hits)
			m.clampPalette(hits)
		}
	case "palette.down":
		if len(hits) > 0 {
			m.paletteSel = (m.paletteSel + 1) % len(hits)
			m.clampPalette(hits)
		}
	case "palette.erase":
		if len(m.paletteQ) > 0 {
			m.paletteQ = m.paletteQ[:len(m.paletteQ)-1]
			m.paletteSel = 0
			m.paletteOffset = 0
		}
	case paneUnbound:
		return nil
	default:
		if len(msg.Text) > 0 {
			m.paletteQ = append(m.paletteQ, []rune(msg.Text)...)
			m.paletteSel = 0
			m.paletteOffset = 0
		}
	}
	return nil
}

// clampPalette keeps the palette viewport scrolled so paletteSel stays visible.
func (m *Model) clampPalette(hits []commandItem) {
	const paletteVisible = 8
	if len(hits) <= paletteVisible {
		m.paletteOffset = 0
		return
	}
	// Jump straight to the End when wrapping past the last item.
	if m.paletteSel > len(hits)-paletteVisible {
		m.paletteOffset = len(hits) - paletteVisible
		return
	}
	if m.paletteSel < m.paletteOffset {
		m.paletteOffset = m.paletteSel
	}
	if m.paletteSel >= m.paletteOffset+paletteVisible {
		m.paletteOffset = m.paletteSel - paletteVisible + 1
	}
}
