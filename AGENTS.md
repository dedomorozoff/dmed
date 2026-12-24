# AGENTS.md

Guidance for AI coding agents working on this repository.

## Project

dmed is a terminal code editor (Bubbletea/TUI in Go) with AI agents as
first-class participants. It is well past the original "single-file skeleton":
milestones M0–M15 of [ROADMAP.md](ROADMAP.md) are done, and the Post-M15
strategy is mostly landed (version 0.11.1) — the
editor has splits, multi-cursor, rope-based buffers, syntax highlighting,
file watching, git integration, AI chat/inline/ghost, a background agent
queue with diff-review, LSP client (diagnostics, definition, rename, code
actions, formatting), autocompletion, Lua plugins, an AI
onboarding wizard, DAP debugging (Go/Delve by default, any DAP adapter
wired through `[debug]` config), a persistent terminal, a SQLite browser and
a debugger panel. Update ROADMAP checkboxes when you complete
work.

The architectural rule of the project — now implemented, not aspirational —
is that agent-proposed changes always pass through **diff review → atomic
apply** before touching buffers or files. Agents never write to a buffer
directly; they emit `Change`s that land through `internal/agent.Applier`
(see below). Keep this rule for all future AI-related code.

## Toolchain gotchas (this machine)

- Use plain `go` from PATH (1.26.0, installed at `D:\go\bin`). No special
  path needed; the old `/usr/lib/go/bin/go` (1.22) is gone. `go.mod` requires
  `go 1.26.0`.
- A stale `GOROOT` used to be exported pointing at Go 1.15; it is clean now,
  but the Makefile still does `GOROOT :=` plus a value-less `export GOROOT`
  as insurance — leave it. The exports and phony lists are written in a form
  that works under both GNU make and FreeBSD's bmake.
- Network fetches need explicit `GOPROXY=https://proxy.golang.org,direct`
  and `GOSUMDB=sum.golang.org` (system defaults are wiped). The Makefile and
  `.github/workflows/ci.yml` both set these.
- Dependencies live on `charm.land` (bubbletea **v2**, lipgloss **v2**):
  `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2`. Other notable deps:
  chroma/v2 (syntax), go-git/v5 (git), fsnotify (watching), atotto/clipboard
  (system clipboard), sergi/go-diff (diffs), yuin/gopher-lua (plugins).
  These are pinned in `go.mod`; only bump deliberately and re-run
  `make build && make vet && make test`.

## Commands

```sh
make build          # ./dmed binary
make test           # unit suite (the TUI harness excluded, see below)
make tui            # tests/tui: real pty, real frames (DMED_BIN names the binary)
make chaos          # seeded fuzz over the editor model (DMED_CHAOS_SEEDS/STEPS/SEED)
make vet            # go vet ./...
make cover          # the unit suite with a coverage profile + total
make cover-check    # the suite, then fail below COVERAGE_BASELINE - 1
make run FILE=path  # build + run editor on a file
```

Run `make build && make vet && make test` before considering any change done.
`make tui` is slower — it spawns the editor in a pseudo-terminal — so it runs as
its own CI step rather than inside the loop above; `go test ./...` still reaches
it when you want everything.

CI (`make vet` + `make cover-check` + `make tui` + native build + 8-platform
cross-build) runs on every push to `main`/`master` and every PR; keep it green.
`COVERAGE_BASELINE` in the Makefile is the recorded total — raise it when
coverage goes up, and only lower it deliberately.

## Branching

- Work happens on `dev`; changes are committed to `dev` by default, never
  directly to `main`. `main` moves only through a pull request from `dev`.
- Start a task by checking out `dev` (`git switch dev`); if you find the repo
  on `main`, switch to (or create) `dev` before editing. Do not make a
  separate feature branch unless the user asks for one — keep the work on
  `dev` so one PR ships it.
- Push to `origin dev` when asked, and open pull requests with `main` as the
  base.

## Architecture

The code is split into focused internal packages:

- `internal/buffer/` — pure text buffer. Rope-based document
  (`buffer.go`, `doc.go`, `internal/rope`) with cursor, sticky goal column,
  undo/redo with typing-run grouping, multi-cursor support
  (`multicursor.go`), the delimiter matcher (`match.go`: the pair highlight, the
  jump target and the inside-pair range — brackets by depth, quotes by line
  parity, escapes skipped, every walk bounded by `maxScanLines`, no TUI imports
  and no re-tokenizing) and the selection transformations
  (`transform.go`: case fold, block sort, trailing trim, indent alignment,
  list numbering). Line-range operations — these plus `IndentLines`,
  `ToggleComment`, `MoveLineUp/Down` — all take the same shape: `beginChange` +
  `pushUndo`, `linesCopy`, rewrite `mat[from..to]`, `setLines`, then clamp the
  caret and the selection anchor (`commitRange`). One undo step each, and an
  operation that changed nothing pushes nothing, so `Ctrl+Z` never "undoes" a
  no-op. Never rewrite text by replacing the buffer with `buffer.Load`: that
  drops the undo history, the caret and the selection along with the rope.
  A command that already knows both ends of a selection sets them with
  `SelectRange`, never `DragSelect`: the latter re-clamps the column through the
  sticky goal column and silently moves the end it was handed.
  Must stay free of TUI imports; behavior changes belong
  in the corresponding `_test.go`. `IndentLines`/`UnindentLines` take the indent
  *unit* as a string (a tab, or N spaces) rather than a width, which is what keeps
  per-file `.editorconfig` knowledge out of the buffer. Undo grouping: consecutive
  inserts at
  adjacent positions form one undo step; any other operation breaks the group
  (`beginChange`/`breakGroup`). `pushUndo` is also the only place that learns
  where text last changed: it stores the caret its snapshot takes, and `LastEdit`
  reports it, so every edit shape — typing runs, the line commands, the
  transformations, the multi-cursor edits, redo — is answered without a second
  implementation of "did this change text".
- `internal/editor/` — Bubbletea model and UI. `editor.go` holds the model;
  key handling is in `keys.go`: `keyOf` produces the one normalized key name
  bindings are matched on (control-byte re-encoding, Cyrillic→QWERTY, the
  physical key for layouts that table cannot translate, special keys named
  from the code when `Text` carries a raw control byte, bundled Text chords),
  then `globalBindings` (chords that always answer first: quit, copy, panels,
  debugging) → `dispatchPanes` (the pane/overlay that owns the keyboard) →
  `editorBindings` (the text pane) → `typingFallback`. An entry is a
  `bindingDef{act, fn, flags}`: the chord is the map key and the action id
  (`keyAct`, `"file.save"`) is in the value, so aliases are one identity, the
  F1 cheatsheet is generated from the tables (`keydoc.go`, `dmed --dump-keys
  md|roff|actions`) and a `[keys]` section addresses the command rather than the
  keystroke. `keymap.go`'s `ResolveKeys(cfg)` joins that section to the defaults
  into the map one model reads (`m.keys`, re-set on a `.dmed.conf` reload, so a
  remap re-keys macro playback too — a replay feeds the same `dispatchKey`); the
  package tables are immutable defaults, never a state. A resolver refuses a line
  rather than half-applying it and the refusals are reported on the status bar: a
  silent non-move is the failure mode nobody notices. Applying is two passes —
  every named action is cleared, then its chords are written — because one pass
  cannot express a swap. Two of the refusals are structural: a chord is protected
  (Esc, Enter, Tab, the movement keys, `ctrl+q`, the review `y`/`n`) or another
  action already owns it, *in either table*, and because a chord can only be
  claimed once the lines are applied in sorted order so a conflict resolves the
  same way every run. The claim that is *not* a conflict is a chord shipped in both
  tables under two actions — F6 and F7, the debug step-over and the split — which
  either owner may restate without taking the other's half away: the fallthrough
  between them is machinery rather than a preference, and it is what lets
  `dmed --dump-keys actions` round-trip back through the resolver unchanged (a test
  feeds the whole list in). `type binding func(m *Model, msg tea.KeyPressMsg) (tea.Cmd, bool)`;
  a `handled == false` return falls through to
  the next stage (this is how f6/f7 mean step-over in the debug panel and split
  outside it). Every pane handler takes
  that name as `handleX(s string, msg tea.KeyPressMsg)` and matches on `s`,
  never on `msg.String()`; text entry reads `msg.Text`, which `keyOf` hands
  back unrestored, so a typed character is never replaced by its binding name.
  A panel's own keys go through the same door, or `[keys]` reaches only the two
  tables: `switch m.paneCmd("<pane>", s)` dispatches on command names declared in
  `paneCommands` (`panemap.go`), and a chord literal left in such a switch is a key
  nobody can rebind — `TestPaneHandlersDispatchOnCommands` re-reads the package
  source and fails on one. Three rules hold that stage together: a pane command's
  name never equals a table action's (`find.next`, not the text pane's
  `search.next`), because one name is routed to exactly one stage; the `paneUnbound`
  arm answers ahead of `default:`, so a chord the user switched off is swallowed
  rather than typed into the field it was just removed from (the chat retry's
  `fallthrough` is why it is placed *first* in that switch — a fallthrough lands on
  the clause that physically follows); and protection there is per *command* (a
  panel's escape hatch, a review's `y`/`n`) where the tables protect a per-*chord*
  set. Which panel owns the keyboard (`dispatchPanes`) is runtime state, not a
  preference: making it rebindable can strand a user in a panel whose Esc moved, so
  only the chords inside a handler move. Three sites match literals on purpose: the
  ghost Tab/Esc in `handleTailBindings` (its `default` must keep falling through),
  the git panel's `switch keyL` family (it folds case, so a declared `G` could never
  fire), and `terminalKeyBytes` (bytes for a shell, not commands for a panel).
  A new binding is a table entry, not a `case` in a switch; a chord that means
  different things in different states returns `handled == false` to fall
  through to the next stage. The rest is split by concern: `view.go`
  (rendering), `fileopts.go` (the `.editorconfig` answer for one tab: the tab
  stop, the typed indent unit, the bytes `textForDisk` writes, and the cache
  invalidation a changed `.editorconfig` triggers), `tabs.go`
  (open/close/switch/save/quit confirmation, and the MRU
  `Ctrl+Tab` cycle over the pane's recency order — the walk freezes the order it
  derived on the first press and focuses through `setPaneTabQuiet`, because a walk
  that recorded each tab it left would reorder the list under itself and ping-pong
  between two tabs. Files shown in a full-screen viewer (hex, table, SQLite,
  log file) get an ordinary tab with an empty buffer: `viewerTab` creates or
  focuses it and records its `viewerKind`, so `syncViewerToActiveTab` closes a
  viewer when focus moves to another path and reopens the *same* viewer when
  that tab comes back (a `.jsonl` opened as a log stays a log, not a table) —
  a viewer is a way to paint a file, not a reason for the file to be absent
  from the tab bar. The git side-by-side diff is not a file tab: it is an
  overlay tied to the git panel's selection (the history diff names a commit,
  not a path) and closes when focus moves elsewhere.
  A save with `[editor] format_on_save` is two steps, not one:
  `saveActive` asks the formatter and records the tab in `formatSavePaths`, the
  reply applies the edits and `finishFormatSave` writes — because a file written
  first and formatted after would hold bytes nobody reviewed. The pending saves
  are a *set* and the reply names its own path: two tabs can be waiting at once,
  and one file's formatter answer must never finish another's save. A quit
  confirmed while that request is in flight is remembered in
  `deferQuit`/`deferCloseTab`/`deferClosePath` and runs once every pending write
  is on disk; a formatter that fails still saves, and
  `tab.Save` (the plugin API) writes at once, since Lua cannot wait for a
  `tea.Cmd`),
  `prompt.go` (bottom prompts, including go-to-line), `search.go` (in-file
  find/replace), `projectsearch.go` (Find in Project: the streamed scan, the
  generation stamp and the hit panel. `g` in the results opens `files:`/`skip:`
  glob fields on one prompt row — comma-separated, a pattern without a slash
  matches the base name and one with a slash the project-relative path (`**`
  as in GLOB) — and the filter is named beside the count, so an empty list says
  why. The fields survive a new query; `runProjectSearch` passes a `pathFilter`
  into the walk, never filters the hits afterwards), `projectreplace.go` (Replace in
  Project: the human's batch edit — a per-file preview, a side-by-side diff
  review and an atomic `agent.Applier` apply, with files an open tab still
  holds unsaved and non-UTF-8 files listed as excluded instead of written),
  `mergeconflict.go` (merge conflicts: the strict marker scan — column 0,
  exactly seven characters, the diff3 `|||||||` base always dropped, markers that
  never close refused rather than guessed at — and the ours/theirs/both
  resolutions, each one `buffer.ReplaceSpan` in the buffer, so there is no
  overlay, no new mode and nothing written to disk; `Alt+[` / `Alt+]` navigate
  conflicts while the file has any and fall back to Git hunks after the last
  one. `conflictOpen`/`handleConflict` is the watcher's external-change reload
  prompt, not this feature),
  `session.go` (save/restore of the session),
  `finder.go` (fuzzy file finder), `split.go` (the panes and their layout; a
  `pane` holds the tab index, the scroll offsets, word wrap, the two jump-list
  stacks — positions named by path, not by tab index, which every close
  renumbers — and the tab recency list the MRU cycle walks, which is index-based
  on purpose: unlike a back step it must never reopen a tab the user closed, and
  the untitled buffer has no path to resolve. `setActiveTab` is the one focus
  choke point that records it and `fixPaneTabsAfterClose` the one place that
  renumbers both), `tree.go`, `mouse.go`,
  `completion.go`, `palette.go`, `run_panel.go` (the run dock: the `[run]`
  task — config entries first, then `run.Detect` — streamed into a 12-row panel
  below the terminal and above the status bar, so the terminal's hit-testing
  keeps its rows. The task list *is* the palette (`openRunPalette` seeds it with
  the query; every task is a `Run: <name>` item) — a second picker would be a
  second list to learn. `runFocus` owns the keyboard only while the dock is
  focused, and the claim sits **last** in `dispatchPanes`, so every modal above
  it wins. Closing is refused while the task runs: the dock is where the exit
  code is reported, and a hidden failure is worse than a panel that must be
  stopped first. `stopRunOnExit` is `shutdown`'s half, or the task outlives the
  editor), `workspace_symbols.go` (the project-wide symbol picker behind
  `Ctrl+Alt+T`: one prompt, every printable key is query text, arrows choose,
  `Enter` jumps. Three rules keep it honest: the server's declared
  `workspaceSymbolProvider` decides whether the panel opens at all (an empty
  list would read as "this project has no symbols"); every keystroke re-arms a
  150 ms debounce and bumps `wsGen`, so a tick or a reply the query has moved
  past is dropped; and the request itself is bounded at 2 s, because a server
  still indexing is not an answer),
  `run/tests.go` (the test half of a run: `ParseTests` reads `go test`'s
  `--- PASS/FAIL/SKIP` lines — nested subtests included, each failure keeping
  the first location printed under it — and `RerunFailed` narrows a plain
  `go test` to `-run "^(…)$"`, refusing anything else and any command the human
  already filtered; a run that printed no result line stays a plain log, so a
  build's header never grows a test score. The parse runs once, in
  `Session.Snapshot` after the exit, not on every frame),
  `problems.go` (the problems panel: one list over two sources — the LSP
  diagnostics the editor already pools per open tab, and the `path:line` rows of
  the **last failed task** (a stopped task is the human's decision, not a
  failure; a successful run clears them because the list is derived from
  `runSnap`, not stored). A failing test is the third source and the reason
  `TestResult` carries `Pkg`: `go test ./...` prints `x_test.go:12` with no
  directory, so the package summary line is what `resolveTestPath` turns back
  into a path, and an unattributable result is dropped rather than guessed at. Sorted by file then position, deduped by
  `(path, line, message)` with the diagnostic winning the collision — it is the
  row that carries a severity. The filter field is its own pane id
  (`problems-input`), or `q` would close the panel instead of typing a letter;
  that is the same split the project-search prompt uses),
  `locations.go` (the clickable half of a `path:line` row: the parser is
  `run.ParseLocations`, and this file decides whether the path a row names is a
  real file of the project — parse and stat are memoized per row text, because
  the panel repaints at every keystroke. `openLocation` is the single jump:
  `pushJump` first, then `focusOrOpen`, the caret (`placeCaret`, which the
  `file:line[:col]` command-line argument also uses — same clamp, no jump and no
  message), `clampScroll`. A row whose
  file is missing stays plain text: underlining it would advertise a jump Enter
  cannot make. `Ctrl+Click` in the terminal panel and the palette's
  "Terminal: Open Location at Cursor" route through the same pair — a
  full-screen application that asked for the mouse keeps its clicks),
  `terminal.go` (the persistent shell; the reader
  feeds child output through `termquery.go`, whose `termResponder` answers the
  capability queries a program blocks on before it paints — fish waits ten
  seconds on its primary device attribute query without a reply), `chat.go`
  (AI chat: one turn at a time — Enter while a turn streams *queues* the text
  (`chatQueue`, capped, drained by `chatQueueNext` from the Done handler) instead
  of dropping it, so a follow-up typed ahead of the answer starts the next turn by
  itself; `Esc` stops the turn and drops the queue, because a message meant to
  build on a stopped answer is not what the user asked for. The transcript is a
  chat, not a log: a user message is a bordered bubble the panel draws from the
  row's `w` (inner width, so the rules and the lines agree) and the assistant
  speaks from a coloured gutter bar, so both speaker marks are row *kinds* — the
  mouse and the clipboard still map a row to its text, never to a label. A turn
  that dies is history too: `chatRoleError` messages are painted red, saved with
  the thread and stripped from the wire copy, because the status field they used
  to live in was wiped by the next send. A queue a failed turn left behind is
  served in order — a new prompt joins it instead of jumping the line — and Esc
  on the idle panel throws it away before it closes the panel),
  `chat_slash.go` (slash commands: `/name args` expands a template
  before submit — project `.dmed/templates` beats `~/.dmed/templates` beats the
  built-ins, scanned at submit because templates are edited in the very editor
  that reads them; a first `# ` line is the description and never ships;
  `{args}` is replaced, no arguments gets the model a line to ask; `.lua`
  templates run on a fresh VM under a 3 s budget with a global `args`, and
  their output is the final prompt), `ai_inline.go` (inline rewrite → diff
  review), `ghost.go`
  (Copilot-style ghost text: a fill-in-middle PREFIX/SUFFIX frame for model
  names holding a completion family — *coder*, codestral, starcoder, and
  deliberately not deepseek-chat — the old prose frame for the rest; the
  request fires when the typing pauses, with the debounce window (750/450/250
  ms) chosen by the median gap of the last keystrokes, all of it stamped with
  `ghostGen` so a tick or a delta arriving after the next edit is dropped.
  `[ai] ghost_auto` switches the typing trigger off), `signature.go`
  (LSP signature help: typing `(` or `,` asks the server and puts the active
  overload's label on the bottom prompt row, one row taken from the pane the
  same way the hover and the ghost text take theirs. The trigger is those two
  characters and nothing else — a `)` or a paste is not a call being written —
  and a server that answers nothing leaves the row alone rather than reporting
  a failure. Everything that ends a call ends the row (`closeSignature` bumps
  `sigGen`, so the reply already in flight is dropped instead of reopening it):
  any command key, any typing, a tab switch. It is a row rather than a popup
  over the caret because a popup covers the line being typed and a call at the
  top of the viewport has no room above it), `agent_panel.go` (agent task queue UI;
  `[agent] workers` goroutines drain the queue in parallel, each waiting on its
  own wake channel; `r` retries a finished task as a new one, sub tasks are
  refused — the chat waiting on them is gone), `agent_store.go`
  (`.dmed_agent.json`: the queue's durable shape — ids, statuses, errors, full
  Changes — rewritten only when that shape moves, so a progress tick writes
  nothing; a running/queued task is stored cancelled with the exit as its
  cause, and the quit path writes unconditionally),
  `git_panel.go` (its change list, history and inline diff preview share the
  application status line — one bottom row, never a second status bar; only the
  commit and branch inputs add a prompt row. The change list is **rows, not a
  file slice**: `gitRows` holds two section headers and the files under them
  (`Changes` first, `Staged` second), `gitSel` indexes that list and never rests
  on a header, and every row-counting thing — the scroll offset, the mouse hit
  test, the wheel — reads the same list the eye reads. A file with both sides
  changed is listed in both sections, which is how staging one half stays
  possible; the row then carries a single letter, because the section already
  says whether it is in the index. Clicking a header stages or unstages that
  whole section (`a`/`u` do it from the keys), and `buildGitRows` keeps the
  cursor on the same path as a file crosses over — staging a file must not send
  the selection back to the top. Every left rail — tree, git, agents — opens
  with `railTitle`: a band carrying the panel's glyph, its name and its count,
  and closes each row with `gitRailSep`, the same rule the tree draws, in the
  focus colour. That costs one row of list height: `treeEntryRows`,
  `gitListHeight`, `gitLogListHeight`, `gitBranchListHeight` and
  `agentListHeight` all subtract it, and every hit test counts rows from `y-2`
  instead of `y-1`. A rail with nothing to list says so through
  `railEmptyLine` ("working tree clean", "no tasks") rather than showing a
  blank column, which reads as a broken panel rather than an empty one),
  `diffview.go`, `sqlite_view.go` (SQLite browser: table
  strip + paged row grid, immediate cell edits through `internal/sqlitedb`),
  `imageview.go` (picture tabs: ASCII/half-block render via
  `internal/imgprev`, empty buffer + decoded frames, read-only key
  handling, scroll, GIF tick chain), `mdpreview.go` (the Markdown preview: a
  *display mode* of the tab, `t.md != nil`, not a second document — the buffer
  behind it is the real file, so a dirty README previews what the next save
  writes, `Ctrl+S` still writes it and nothing here can lose an edit. The
  renderer is a hand-rolled CommonMark subset over the same inline parser the
  chat transcript uses (`parseInlineMD` takes the style set, so one parser
  paints a message and a document), and fenced code goes through
  `syntax.HighlightFence` so the fence's own language name picks the lexer. Rows
  are cached on the tab keyed by the **buffer pointer plus its change counter**
  and the width — asking a 200 KB document for its text every frame allocates it
  every frame, and a replaced pointer is exactly what an external reload looks
  like. The preview keeps its own scroll offset (`mdView.off`) instead of the
  pane's `offsetY`, because one source line is several rendered rows; and it
  excludes itself from the breadcrumb strip and the sticky headers the way a
  picture does, since both are rows about a caret that is not on screen. Every
  key that would edit is answered here — as is a paste (`tea.PasteMsg`) and a
  click (`clickBuffer`) — because a preview paints text that looks editable; a
  `path:line` jump drops the preview instead, in `openLocation`. The
  `markdown preview` chip on the status line is a button, not just a label: a
  click inside its painted cell calls `toggleMarkdownPreview` and returns to
  the source (`mdPreviewButtonBox` reads the box back from the stripped row so
  the hit test cannot drift from the layout), the same way `Esc` does), `plugins.go`,
  `plugin_store.go`,
  `lsp.go` (server lifecycle: lazy spawn, the generation-stamped death report —
  a crash is announced with the server's own first stderr line and the respawn
  line after it carries the exit status, while a `Close` the editor asked for
  stays quiet; `showLspLog` opens the tail in the shared text panel under its
  own `hoverLabel`, and the panel is preferred live, because a wedged server
  explains itself before it exits. Never report a death only from a failed
  request: the callback is what makes it visible without one. The spawn itself
  is triggered by the first highlight pass of a file (`syntaxReadyMsg`), not by
  the first completion: the gutter marks and the squiggles are the reason a
  client exists, and a diagnostic you have to ask for is not a diagnostic), `view.go`'s
  shared text panel (`hoverPanel`) is the one panel for both the hover and the
  log — and it takes its rows out of the editor through `hoverExtraRows`,
  capped at `hoverBudget` (half the terminal), the way every other docked panel
  does; before that the overflow went off the bottom of the screen and took the
  status bar with it),
  `ai_settings.go`, `ai_consent.go` (first-run AI data boundary: on a fresh
  install `main.go` calls `MaybeAskAIConsent`, which opens one mandatory
  question — local / own key / public demo — before anything is sent. Stored
  as `[ai] consent` via `config.WriteAIConsent`, enforced by
  `AIConfig.EffectiveConsent`/`RequestAllowed` on every request path (chat,
  inline, fix, ghost, model pick, the agent runner's `consentProvider`),
  while an existing configured provider is its own answer. `DMED_AI_CONSENT`
  skips the modal for scripted runs; palette **AI: Data Boundary...** reopens
  it; a keyless fallback session marks itself in the chat header, not in the
  status bar),
  `model_pick.go` ("AI: Switch Model…": a generation-stamped
  provider list in the outline's panel shape; the pick lands on the chat model,
  `[ai] model` and the cached provider through the wizard's save, and a switch
  to the already-active model writes no file), `theme_picker.go` (the `[theme]` panel and `syntaxFor`: it rows
  are staged in the model's own map and painted over a fixed sample, synchronously —
  there is no server to probe, so no reply to stamp and no `tea.Cmd` a pick path
  cannot return — and only `Ctrl+S` writes, so `Esc` leaves the file untouched),
  `transform.go` (the selection-transformation commands pick
  the target — selection lines, or the whole buffer for a trim — and the
  status-bar message; the text work is the buffer's), `delimiter.go` (the
  bracket jump and select-inside commands: the same thin shape, and pure caret
  moves — no edit, no undo step, no dirty flag; the scanning is the buffer's),
  `jumplist.go` (the jump-list commands: `Ctrl+Alt+←`/`→` walk the pane's two
  stacks. `pushJump` is called by the discrete jumps — the definition reply,
  a project-search hit, go-to-line, the debugger's stop line and
  `lastedit.go`'s go-to-last-change — and in the handler
  that moves the caret, not where the request started, because the reply is async.
  Nothing else records a position: arrows, clicks, the in-file find moves and the
  chords that already walk back (`Alt+N`, `Alt+[`/`]`, `Ctrl+]`) would flood the
  history, and a tab switch is a non-producer on purpose — `Ctrl+Alt+←` answers
  *where the caret was*, `Ctrl+Tab` *which tab was in front*. Like the bracket
  commands these are caret and focus moves only),
  `lastedit.go` (`Ctrl+Shift+Backspace` lands the caret where this file was last
  changed: the position the buffer's `pushUndo` recorded, so no edit shape needs
  its own bookkeeping. Per file, never cross-file — the jump list already carries
  the caret across files. Both refusals (a file never edited, a caret already on
  the change) move nothing and push nothing, so a repeated press cannot spend a
  jump slot on a no-op),
  `fold.go` (the indentation fold ranges and the display-row list the whole
  pane renders from. The fold commands act on the block the cursor *belongs
  to* — `foldTargetAt`: the block starting on its line, the innermost one
  around it (the closing brace included, although the scan leaves that line
  visible), or the block whose lone brace sits on the line below an Allman
  signature. Folding from inside must then move the caret onto the block's
  start line: `clampScroll` forces any block hiding the caret open again, so a
  caret left inside would undo the fold it just made),
  `sticky.go` (the headers pinned above a scrolled viewport: the enclosing
  chain of the first visible line, capped at two rows and dimmed. The chain
  reuses the fold scan — `foldRanges` records each block's parent start, so a
  line resolves through one binary search and one link per nesting level — and
  the rows are painted, never inserted into `dispRows`: they take their height
  out of the pane through `clampPaneOffset`, `maxScrollOffset` and the click
  mapping. `[editor] sticky_scroll` is the startup value; the toggle is
  session-only, like word wrap),
  `breadcrumb.go` (the strip above the text naming the file and the
  declarations the caret is inside. The chain is `symbolChain` over a flattened
  range list — a span contains the caret when `Line ≤ caret ≤ EndLine`, and the
  walk keeps only spans nested in the previous one, so two siblings claiming a
  line cannot paint a chain that never existed. `breadChain` puts a method's
  receiver in front of it, because in a Go file the type and the method are
  sibling declarations; `localOutlineFor` is the source until a language server
  is up, and `DocumentSymbols` takes over after that. The cache is per tab
  (`breadSyms` + the buffer change counter it was read at), a request carries
  `breadGen` and a reply for a superseded one is dropped; nothing here spawns a
  server — the row is a hint, not a reason to start gopls. `layoutBreadcrumbs`
  drops whole segments from the left until the row fits and returns the hit
  boxes, so the mouse maps a cell to a segment without measuring ANSI. The row
  is `breadRows` of the pane's own height — taken out of the sticky budget and
  subtracted in `clickPosToLineCol` — which is what keeps the caret and the
  pointer on the same line. `[editor] breadcrumbs` is the startup value; the
  palette toggle is session-only),
  `tools.go` (agent tools:
  READ/SEARCH/LIST_DIR/GLOB/RUN/REPLACE/EDIT), `tools_fs.go` (shared project
  walk plus the LIST_DIR/GLOB tools), `tools_core.go` (`toolEnv`: the TUI-free
  tool bodies shared by the chat and by background sub-agents), `tools_plan.go`
  (TODO_* / ASK_USER / SWITCH_MODE tools and the question overlay),
  `park.go` (one presenter for every parked decision: the `[k/N]` badge over
  the shared queue — the pending diff review counted as one entry — the
  per-kind label with its answer hint, and `parkPeek` under Tab, which walks
  the stack to show what comes next but never moves it: the y/n arms read the
  head only, and the peek resets with every park transition),
  `tools_web.go` (WEB_SEARCH plus the plan/act modes),
  `tools_subagent.go` (SUB_AGENT: the tool, the tool surface a sub-agent gets,
  and the park that waits for it),
  `tools_mcp.go` (MCP servers: the stamped background spawn round, the flat-name
  tool defs joined to `activeChatToolDefs`, the per-call park beside RUN's, and
  the fingerprint branch that respawns on a moved `[ai] mcp.*` set — every MCP
  call counts for `toolBatchTouchesDisk`, and plan mode drops `mcp_` names by
  prefix because a server's declared capability is a claim, not a guarantee),
  `dap.go` (DAP session lifecycle: async adapter start, launch/attach,
  breakpoints, continue/step, panel state; a start or launch that fails keeps
  its explanation in `dapErrText` and the panel paints it in full above the
  columns, since the status bar cuts the install hints), `dap_cpp.go` (C/C++ debugging:
  the adapter probe — lldb-dap, CodeLLDB's codelldb, or `gdb -q -i dap` — the
  built-executable lookup, and the pre-launch build plan: a configured CMake
  tree, a Makefile, or a single-file `cc -g -O0`. `[debug] build` overrides it
  with a shell line. GDB answers `launch` only after `configurationDone`, which
  is why the DAP client has `LaunchNoWait` and this path uses it — the serial
  launch → breakpoints → configurationDone order deadlocked there), `dap_panel.go`
  (threads/stack/variables/console panel rendering), `debug_prompt.go` (`Ctrl+Alt+A`,
  "Debug: Ask AI about current state": one pure `dbgPromptContext` value — the stop,
  the frames with the selected one first, the variable rows the panel is showing,
  a source window with the stop line marked — rendered by `text()` and sent through
  `chatSend`, so the answer is an ordinary turn and any fix still lands as a
  reviewed diff. Nothing is fetched on the key press: a chord must not wait on an
  adapter, and what is on screen is what the human is asking about).
- `internal/run/` — TUI-free project tasks: `Detect` reads the markers
  (`go.mod`, `Cargo.toml`, `package.json`, `Makefile`, `pyproject.toml`) into a
  name → command list for the picker; `Start` runs a command through the shell
  with stdout and stderr on one pipe; `Snapshot` is the state a panel needs
  (lines, dropped-line count, running/stopped, exit code, elapsed);
  `ParseLocations` pulls `path:line[:col]` out of compiler output. The output
  ring is bounded (2000 lines / 1 MiB) and reports how many lines it dropped;
  `Updates` is a one-slot wake, so a burst of lines collapses into one repaint.
  Stopping kills the process *tree* (`Setpgid` + negative-pid kill on Unix,
  `taskkill /T /F` on Windows) — otherwise a stopped `go test` leaves its
  compiled children behind. `RingLines`/`RingBytes`/`MaxLineBytes` are exported
  aliases of those limits for the log viewer: one bound, not two numbers that
  drift apart.
- `internal/agent/` — background AI agents (the project-rule core).
  `queue.go` — thread-safe task queue with progress/cancel; each worker
  registers its own `Wake()` channel (one Enqueue signals all of them, so a
  pool of workers drains a burst) and `Restore` seeds a fresh queue from the
  persisted store, moving the order counter past every restored ID. Task IDs
  carry the date because they outlive the session. `runner.go` runs tasks;
  `apply.go` is the **atomic Applier**: it validates that every
  `Change.Orig` still matches on-disk content (stale patches reject the whole
  series) and writes all-or-nothing with rollback; `commit.go` turns an
  approved, applied series into a single git commit. See `model.go` for the
  `Task`/`Change`/`Status` lifecycle. `Change.Binary` marks a blob edit:
  `Applier.Validate` compares its bytes exactly (no whitespace tolerance), the
  diff review renders it as byte rows, and `Change.MarshalJSON`/`UnmarshalJSON`
  base64-encode `Orig`/`New` so `.dmed_agent.json` cannot corrupt invalid
  UTF-8. `Queue.EnqueueReview` adds an already-reviewed human change (the hex
  edit) in `StatusReview` without waking a worker. `subagent.go` adds a
  delegated task (`Task.Kind = sub`, `Queue.EnqueueSub`): its own tool loop
  driven by a `ToolExecutor` the editor supplies, reviewed through the very
  same panel and Applier, so delegation cannot become a back door around
  review.
- `internal/ai/` — LLM providers: `provider.go` interface, `ollama.go`
  (local), `openai.go` (OpenAI-compatible, SSE streaming). `[ai]` config.
  `Config.APIPath`/`ModelsPath` exist because "OpenAI-compatible" does not mean
  `/v1`: Pollinations serves the same protocol under `/openai` and lists models
  at `/models`. For a Pollinations host the chat endpoint is `/openai` itself
  (`chatPath`, not `/openai/chat/completions` — under `/openai` the worker
  treats the path tail as a prompt route); `/v1/chat/completions` is the other
  documented spelling. Anything adding a provider preset must carry those paths into
  both `NewProvider` and `WriteAI`, or the probe will 404 and be reported as a
  connection failure. A non-200 response is rendered from the provider's
  `error.message` (the free tier's quota notice carries a retry hint there),
  and a 402 is reported rather than retried — the quota is not a busy slot.
  `response_timeout` defaults to 0 ("provider default"), which is 120s on the
  keyless tier because its server may hold a stream up to 45s for the reply
  slot; a baked-in 30s cut that wait off and turned it into a retry and a 429.
  `Handler.Usage` reports each stream's token counts —
  Ollama's ride the final chunk, an OpenAI server sends a usage-only chunk
  *after* `finish_reason`, which is why the OpenAI reader drains to `[DONE]`
  instead of returning at the finish and why the request asks
  `stream_options.include_usage`. `Message.Usage` is display/history state:
  providers build their wire form from selected fields, so the card rides the
  transcript and never the API.
- `internal/config/` — INI `.dmed.conf` loader (`[editor]`, `[ai]`, `[agent]`,
  `[ui]`, `[plugins]`, `[debug]`, `[lsp]`, `[keys]`, `[theme]`); priority defaults <
  global < project < env vars; hot-reload on save; `WriteAI`/`WriteLang` merge
  helpers. `session.go` is the in-memory half: `EncodeSession` writes a versioned,
  checksummed base64 envelope into `DMED_SESSION_CONFIG`, and `Load` applies it
  *after* files and env vars, so `dmed ssh` can carry a whole resolved `Config` —
  keys, theme, LSP/MCP/run maps, AI secrets — without writing it remotely. A
  malformed, wrong-version or tampered envelope is ignored whole, never partially.
  `[keys]` maps an *action name* to chords and config deliberately does not check
  the spelling — only the editor knows which keys exist, so `ResolveKeys` validates
  and reports. `[theme]` is the same open-ended case one layer on: a key is a chroma
  token name and the value a chroma style entry, which only `internal/syntax` can
  read, so config keeps both as written and `ResolveTheme` reports what it refused.
  An unknown key in a section with an open-ended grammar (`lang.<id>`,
  `mcp.<name>`, an action) is kept, not dropped.
  `editorconfig.go` is the per-file half of the same job: `LoadEditorConfig(root,
  path, def)` walks from the file's directory to the root (nearest file wins, last
  matching section wins, `root = true` ends the walk, outside the root the walk is
  unbounded) into a `FileOpts` — tab stop, indent unit, trim, final newline — with
  whatever the file left unset answered by the caller's defaults, so a project with
  no `.editorconfig` behaves exactly as it did. Its glob (`ecglob.go`) is the
  editorconfig subset and must **not** be shared with or replaced by
  `tools_fs.go`'s `globMatchSegments`: a different grammar, no braces. A pattern
  that will not compile matches nothing, never everything.
  `WriteAI` deliberately does not write `tools_enabled`/`tools_disabled`: they
  are a hand-curated list and the wizard must not clobber it.
  `AIConfig.Unconfigured()` is the gate for the keyless fallback: only a
  genuinely untouched configuration may reach for a public provider, never one
  the user pointed at their own server.
- `internal/dap/` — own DAP client (no external deps): Content-Length framed
  JSON-RPC 2.0 over any stream, stdio and reverse-connect (`--client-addr`)
  launchers, initialize/launch/configurationDone, breakpoints,
  continue/next/stepIn/stepOut, threads/stackTrace/scopes/variables/evaluate,
  and event dispatch. The transport and protocol are adapter-agnostic; the
  Go/Delve wiring lives in `internal/editor/dap.go`. `LaunchNoWait` exists for
  GDB, which answers `launch` only after `configurationDone` — waiting in place
  there deadlocks the very sequence that completes the launch, so the editor
  sends it, pushes breakpoints, finishes configuration and collects the answer
  last.
- `internal/dbgp/` — own DBGp client for engines that do not speak DAP
  (Xdebug/PHP): NUL-framed XML over TCP, the `<init>` handshake, breakpoints,
  run/step, stack/context/property variables, and eval, all exposed through the
  same method surface as `internal/dap.Client` so the existing panel drives it.
  Wire details that each cost a real bug and are easy to get wrong: every
  engine → IDE document is framed `<byte length>\0<xml>\0`, documents declare
  `iso-8859-1`, `breakpoint_set` returns its id as a response attribute,
  failures arrive as an `<error>` child with no `success="0"`, and the `eval`
  expression must be sent base64-encoded. `TestRealXdebugSession` drives a real
  interpreter and skips when PHP/Xdebug is absent — keep it, the mock engine
  cannot catch this class of drift. Set `DMED_DBGP_DEBUG=1` to trace the wire.
- `internal/lsp/` — JSON-RPC 2.0 LSP client over stdin/stdout (diagnostics,
  definition, rename, code actions, formatting via textDocument/formatting and
  textDocument/rangeFormatting,
  signature help via textDocument/signatureHelp, didOpen/didChange); wired into
  autocompletion, the gutter, the palette and the Ctrl+Alt+Q/R/L chords. Reply
  shapes differ per method: rename and code actions return WorkspaceEdit maps,
  formatting a bare TextEdit array — `parseWorkspaceEdit` and
  `parseFormatEdits` cover them separately, the two format requests share it.
  Range formatting is gated on the server's declared
  `documentRangeFormattingProvider` (`capabilityPresent` reads the bool-or-
  options shape the protocol allows): a server without it would answer with an
  error, and the document formatter still lays the selection out. Signature help has its own two:
  a parameter label is a string or `[start,end]` offsets into the signature
  label, documentation is a string or a `{kind,value}` markup object, and
  `activeParameter` sits on the help *or* on one overload (the overload wins).
  A spanned label that names nothing is dropped rather than sliced, and an
  out-of-range `activeSignature` clamps to the first: both are answers a server
  is allowed to give, and neither may become an empty row or a panic.
  The process is supervised by three goroutines (`log.go`): the protocol reader,
  a stderr reader that keeps a bounded tail, and a reaper that calls `Wait`
  only after **both** readers hit EOF — `Wait` closes the pipes, so racing it
  against a reader truncates the very stderr the tail exists to keep. The exit
  report is a callback, not a side effect of the next request: a server that
  dies is a fact about the editor, and a `Close` the editor asked for is
  reported as `closed` rather than as a crash. The extension → command table
  lives in `servers.go`, not in the editor, because `dmed doctor` reports the
  same list; `ServerFor` and `InstallFor` are the two readers.
- `internal/sqlitedb/` — TUI-free SQLite data layer behind the browser
  (`modernc.org/sqlite`, pure Go — no CGO, the 8-platform cross build must
  stay green). `IsSQLite` checks the magic header (opening a candidate file
  never creates one); identifiers are double-quoted with "" escaping and
  user values always go in as bound parameters — never concatenate user text
  into SQL. Editing is immediate (one parameterized UPDATE/INSERT/DELETE per
  action); views and WITHOUT ROWID tables are read-only (no rowid address).
  A `.db`/`.sqlite` extension only earns the magic peek in `openPath`: the
  header decides.
- `internal/tableview/` — TUI-free paged reader for CSV/TSV/JSONL dumps: open
  samples only the header (a bounded first-records peek for JSONL), then a page
  seeks to the nearest byte checkpoint and scans forward. A sparse index of one
  offset per 512 records is what keeps a 2 GB dump opening as fast as a 2 KB one;
  the whole file is never materialized. Quoted fields are parsed, and a JSONL
  object with keys outside the discovered shape keeps its raw line rather than
  being guessed into columns. `DecodeJSONObject` is exported because the log
  viewer answers the same JSONL question with different semantics; both readers
  call it, so a value cannot mean one thing in a table and another in a log.
  The editor's `table_view.go` reuses the SQLite grid painter and shared status
  row. Enter edits the cursor cell (`table-edit` pane): `CellValue` returns the
  full unclipped value, and `CellChange` returns the whole file before and
  after (CSV/TSV re-encode only the edited record, quoting as needed and
  keeping its terminator; JSONL rewrites the object, keeping a typed valid
  JSON value as JSON and storing free text as a string). That pair becomes an
  ordinary text `agent.Change` enqueued with `EnqueueReview`, so the grid still
  never writes a file itself — the edit lands through the agent diff review and
  the atomic `Applier`, capped at `tableview.EditCap` (64 MiB) like the hex
  byte edit. Parquet and irregular JSONL rows are refused; after accept the
  grid reloads on the same cell. `Ctrl+N` (`InsertRowChange`) appends an
  all-empty row in the file's own EOL style — CSV/TSV one empty field per
  column, JSONL one empty-string key per column — and the grid jumps to the
  last row once the review accepts (`tblFocusLast`); `Ctrl+D`
  (`DeleteRowChange`) removes the cursor row's bytes including its terminator
  and keeps the cursor position (now the next row), and an irregular JSONL row
  can be deleted because removing a line never parses it. Both are ordinary
  reviewed Changes too.
- `internal/logview/` — TUI-free streaming half of the structured-log viewer:
  `Session` reads a JSONL file or `journalctl -o json` (executed directly with
  fixed argv, not through a shell — stderr is discarded so its diagnostics do
  not become log rows) and pushes parsed `Record`s into the run dock's bounded
  ring. `Filter` matches parsed field values and a substring; `Snapshot` is a
  fresh answer for the filter on screen, so changing a filter never discards
  history. `Updates`/`Done` are the same one-slot wake and completion channels
  the run dock uses, and `Stop` is safe twice. A file's unterminated tail is
  rewound in follow mode instead of being pushed on every poll; rotation starts
  over; an over-long line is clipped rather than ending the stream. `-o short`
  output becomes a short `Record` and `Backend` says so, while an unrecognised
  shape stays a raw row. The editor's `log_view.go` is a full-screen read-only
  panel with its own generation-stamped wake: a stale source cannot repaint a
  newer one, and its prompt is a separate pane so typed filter text never
  reaches the buffer.
- `internal/parquetview/` — TUI-free Parquet page reader: the footer is opened
  once, `SeekToRow` plus a bounded `Read` into a `map[string]any` answers one
  page, and top-level schema fields become the columns. Pure-Go parquet-go keeps
  CGO out of the eight-platform cross build. `internal/tableview` folds it into
  the same columns/cells shape as CSV/TSV/JSONL, so the editor has one grid and
  one set of chords for every table format.
- `internal/hexview/` — TUI-free `ReadAt` window behind the binary hex viewer:
  open is one `Stat` plus one page read, so a blob never loads whole. The
  editor's `hex_view.go` paints offsets, bytes and an ASCII gutter from that
  window; arrows walk bytes and wrap rows, paging seeks to an absolute row and
  End shows the last screen. `e` opens a two-digit byte editor on the cursor
  byte; Enter builds a binary `agent.Change` (whole-file `Orig`/`New`, capped
  at 64 MiB, project-relative path) and enqueues it with
  `Queue.EnqueueReview` — no worker is woken, nothing is sent to the model —
  then opens the existing agent diff review, which paints the change as
  offset/old/new byte rows. The grid never writes: accept goes through the
  atomic `Applier`, reloads the reader at the preserved cursor and keeps the
  grid in front; reject leaves both the file and the grid untouched.
- `internal/imgprev/` — TUI-free ASCII terminal preview of images (no TUI
  imports): decodes png/jpeg/gif, renders half-blocks (`▀`, two pixels per
  cell, box-average samples, terminal colour profile via charmbracelet, ASCII
  ramp fallback), frames an animation through `Animation.FrameDelay`, caps
  frames at MaxFrames. Consumed by the editor's picture tabs.
- `internal/plugin/` — gopher-lua plugin framework (`dmed.*` API); plugins
  load from `~/.dmed/plugins` and `<project>/.dmed/plugins` with hot-reload.
  Async Lua work runs through one pump (`plugin/async.go`): bus events and
  `dmed.spawn` completions queue in the manager from any goroutine and are
  drained on the editor's UI thread over a wake channel — Lua never runs on
  the calling goroutine, and a job for a since-closed LState (hot-reload,
  uninstall) is skipped. The bus events a plugin may follow are subscribed
  once in `New` (`wirePluginEvents`); `buffer:modified`'s publisher is the
  per-frame compare of `buffer.Changes`, a counter `pushUndo`/`Undo` bump,
  not a text compare.
- `internal/vcs/` — git via go-git (pure Go, no system git needed): status in
  the gutter, hunks, side-by-side diffs, stage/unstage, commit, history,
  branches, and `RevertCommit`/`LastCommitWithSubject` — the refusal-safe
  revert the editor's agent undo is built on (see Conventions). Paths returned
  by `RevertCommit` are worktree-relative; resolve them against `repo.Root`,
  not the editor's `baseDir()` (the two differ when `dmed file` runs outside
  the project). `internal/watcher/` — fsnotify external-change detection.
  `internal/events/` — pub/sub bus (`file:changed`, `buffer:modified`,
  `buffer:saved`, `git:updated`, `agent:updated`) linking buffers ← watchers
  ← agents.
- `internal/bundled/` — built-in plugins shipped with the binary (emmet,
  snippets). `internal/i18n/` — en/ru strings. `internal/session/` —
  save/restore open files across restarts. `internal/syntax/` — highlighting:
  a `Highlighter` is one chroma style plus a user's `[theme]` overrides, and the
  overrides are written once at construction (`NewWith`) so they are read without
  the style cache's lock. There is still no package-level default highlighter —
  the editor owns `m.syn` and `syntaxFor(cfg)` is the one place a config becomes
  colours. `theme.go` turns a written name into a style: `ResolveTheme` folds the
  three spellings one token has (`KeywordConstant`, `keyword.constant`,
  `keyword_constant`), refuses a name that styles an HTML/SVG wrapper no terminal
  paints, and lays the entry over what the style resolved *after* chroma's
  inheritance walk — which is what lets `nobold` outvote a bold the token
  inherited. `dmed --dump-tokens` prints the same table, usable names and refused
  ones. A style name the registry does not know falls back to monokai: `styles.Get`
  answers a typo with a built-in style and never returns nil, so the fallback has to
  be a registry lookup, not a nil check.
- `internal/outline/` — the language-server-free half of `Ctrl+Alt+O`, TUI-free:
  Go declarations through `go/parser` (functions, methods, types, consts, vars;
  a file with a syntax error still yields what parsed) and Markdown ATX
  headings outside fenced code. `Local(path, src)` is the extension switch; the
  editor converts `outline.Symbol` into `lsp.DocumentSymbol`, so the panel has
  one row shape and one glyph table (which follows the real LSP SymbolKind
  numbers: 6 is a method, 11 an interface). `startOutlineCmd` uses it when the
  extension has no server or the binary is not on PATH, and says "built-in
  scan" on the status bar. Every symbol carries an `EndLine` — a function's
  closing brace, a heading's last line before the next heading of the same
  level — because the breadcrumb strip asks which declarations *contain* a
  line, and the outline panel is the only reader that never needed the end.
- `internal/doctor/` — `dmed doctor`: terminal colour/input capabilities, LSP
  servers and DAP adapters on PATH, the config files in force, and an AI
  endpoint probe built with `ai.ConfigFor` (the same constructor the chat uses,
  so the endpoint named is the one the chat dials). Every external fact is an
  injected `Options` field (`LookPath`, `Getenv`, `RunCommand`, `AIProbe`), so
  the report is tested without the tools installed. The command prints plain
  text and exits zero when something is missing: a machine without `gopls` is
  normal.
- `internal/terminal/` — the persistent built-in terminal (`internal/ptyterm/`
  underneath is the per-OS pty plumbing: ConPTY on Windows, creack/pty
  elsewhere; platform tests split the two).
- `internal/setup/` — the CLI onboarding wizard (`dmed setup-ai`); it and the
  in-editor AI preferences write the same keys through `config.WriteAI`.
- `internal/debug/` — `CapturePanicReport`: every goroutine's panic lands in
  stderr as a report instead of killing the process.
- `internal/todo/` — the model's checklist (thread-safe, no TUI): `Replace`
  from TODO_WRITE, `Merge` from TODO_SET (ticks a known step instead of
  appending a duplicate), `Render` is the single text both the model and the
  chat panel show.
- `internal/run/` — the tasks the human runs (`[run]`), TUI-free: detection from
  the project's marker files, a streaming process runner whose output is a ring
  bounded by lines and bytes (the dropped count rides the snapshot, so a flood
  cannot block the shell), a process-tree stop per platform, and the
  `file:line[:col]` parser for output links (the dock and the terminal are its
  two callers). A `[run]`
  command is the user's own, so `allow_run` does not gate it; the model keeps
  its gated RUN tool and cannot start a task.
- `internal/ask/` — questions the model asks the user: `Queue.Next` pushes,
  `Answer`/`Cancel` resolve by id, so a round that asks twice keeps both.
- `internal/verify/` — the pre-review compile check, TUI-free: every proposed
  Go file is parsed with `go/parser`, and the packages they belong to are
  type-checked by `go vet -overlay`. The overlay is the point: the toolchain
  reads the proposal as the package's source while every byte on disk stays
  what it was, so verification never becomes a second write path. Diagnostics
  are mapped from the overlay's backing files back to the proposed paths, then
  sorted, deduped and capped. `GOPROXY=off` keeps an automatic step off the
  network; a project with no module or a missing `go` gets a `Note`, not a
  failed review. Only Go is covered today — a Markdown or Python proposal
  passes through to review untouched, which is why the editor gates the check
  on a `.go` file instead of pretending to verify everything.
- `internal/mcp/` — the MCP client (external tool servers): JSON-RPC 2.0 over an
  attached process's stdin/stdout, **newline framing** (the stdio transport is
  not Content-Length; do not "fix" it toward the DAP/LSP shape), the
  initialize → tools/list → tools/call round trip, a server request to the
  client answered `-32601` rather than left hanging, and a pending-call map that
  a dead stream wakes with an error instead of its deadline. `Manager` exposes
  server tools under flat `mcp_<server>_<tool>` names (over-long ones are
  reported, never sent — providers cap function names at 64). Editor-owned
  `[ai] mcp.<name> = command`; a genuinely empty map keeps `Unconfigured` true,
  so an attached server silences the keyless fallback. Tests drive the protocol
  over `net.Pipe` — a pipe endpoint pair, both halves on the *far* end from the
  peer, or the client reads back its own requests and deadlocks.
- `internal/websearch/` — the only component allowed to reach outside the
  workspace: DuckDuckGo HTML endpoint, own timeouts, `Parse` is pure so the
  fragile markup can be tested against a fixture. Opt-in (`web_search`), capped
  per session (`web_search_budget`), and when the budget is spent the tool is
  withdrawn from the model's list, not just rejected.
- `internal/keyseq/` — the name → bytes table for one chord (`ctrl+s`, `enter`,
  `alt+t`, the F-keys). It is the inverse of `keyOf` and lives outside
  `internal/editor` because its two callers need nothing from the TUI: the pty
  harness in `tests/tui` and the scripted driver. A chord with no single
  terminal encoding is refused, never guessed at — a silently wrong byte string
  makes a scenario (or a script) pass for the wrong reason. `EncodeFor` is the
  half a *terminal* owes rather than a keyboard: `Win32Input` follows the
  program's output for private mode 9001, and once the program has asked for
  win32 input mode an arrow has to travel as `CSI Vk;Sc;Uc;Kd;Cs;Rc _` instead
  of `\x1b[B` — ConPTY stops translating sequences at that point, and an escape
  sequence written anyway arrives as an Escape press plus the literal text of
  its tail, typed into the buffer. Single-byte chords (ctrl+letters, Enter, Esc)
  are sent as they are in either mode; only sequences change spelling.
  `ptyterm.InterpretsInput` is what tells a caller whether the platform's pty
  parses input at all (ConPTY does, a Unix pty does not). `Names()` is the
  sorted list of fixed chord names `Encode` accepts; `dmed --exec --help`
  prints it, so the reference cannot advertise a key the encoder refuses.
- `internal/execscript/` — `dmed --exec`: the script grammar (`key`, `type`,
  `exec "<palette title>"`, `wait-for`, `screenshot`, `sleep`, `quit`), the
  parser that refuses a bad script before an editor starts, and the runner that
  spawns this same binary in a pty and drives it. `exec` presses Esc before
  Ctrl+P because typing opens a completion popup that owns the keyboard, then
  proves the palette opened (a row starting with ` >`) before typing a title;
  a lone ESC is followed by a pause, because a terminal reads it plus the next
  byte as one escape sequence and loses both. Chords go through
  `keyseq.EncodeFor` with the input mode tracked from the editor's own output —
  see `internal/keyseq` above; without that, arrows and F-keys are typed into
  the buffer instead of being pressed. A failed step prints the frame it was
  reading — write the error before closing the pty, or the frame is gone with
  the alternate screen. `--listen` reuses the same session and step runner for
  one persistent editor: a script per TCP connection framed by the client's
  half-close, a status line plus the painted frame as the reply, and an empty
  script as a snapshot. It binds loopback by default and warns on a non-loopback
  address; requests are serial so the next script can be chosen from the frame
  just read, and a bad script is an answer rather than the end of the editor.
  The virtual screen is guarded by its own mutex because the reader writes it
  while the driver reads frames. `Help()` is the reference `dmed --exec --help`
  (and `--listen --help`) prints without starting an editor: the steps come
  from the grammar and the chord list from `keyseq.Names()`. The `exec` step
  matches a palette *title*, not an action name — `editor.DumpPalette`
  (`dmed --dump-palette`) prints the accepted titles in the configured UI
  language; `--dump-keys actions` is for `[keys]` action names and is not a
  list of `exec` commands.
- `internal/elevate/` — root-owned file saves: `Save` runs the binary's
  `--elevated-write` helper through `sudo` (passwordless `-n` first; a masked
  prompt feeds `-S` when a password is needed), and `Apply` is the helper's
  body — validates the original hash (stale files are refused), rewrites an
  existing file in place so owner, mode and extended attributes survive, and
  creates a missing one by temp-file rename. Non-Windows; the editor's
  `sudo.go` owns the prompt, the in-flight modal and deferred quit.
- `internal/sshcmd/` — `dmed ssh [-p port] user@host`: TUI-free remote attach.
  `Detect` asks one `ssh` call for `$HOME`, `uname -s` and `uname -m`, maps the
  answer to the Makefile's static-target allowlist and refuses anything else with
  the raw answer. `EnsureBinary` compares the remote `-v`, downloads the latest
  GitHub release binary for the detected platform through `update.Latest`
  (falling back to a `CGO_ENABLED=0` cross-build of the local source when the
  download fails), uploads to `~/.dmed/bin` with `scp` — unquoted on the remote
  side, because Windows `scp.exe` treats single quotes as literal filename
  characters — and makes it executable; `Launch` attaches with `ssh -t` so the
  remote editor owns the caller's terminal directly — `--listen` stays a local
  driver and is not dragged into the remote path. Every `ssh`/`scp`/`go` call
  goes through injected seams, so a test never dials a host. The config envelope
  is passed as `DMED_SESSION_CONFIG` in the remote command, not written to a
  file; `DMED_REMOTE_SESSION=1` stops a Windows client from asking for Win32
  input records on behalf of a process that never requested them.
- `main.go` — CLI entry only (`dmed [dir | files... | file:line[:col]]`, `ssh`,
  `-h`, `-v`, `--dump-keys`, `--dump-tokens`, `--dump-palette`,
  `--exec`/`--exec-file` (+ `--help`), `--listen` (+ `--help`), `setup-ai`,
  `update`). `printHelp` is the one help text the CLI prints and the
  tests read; `win32InputAllowed` gates the 9001 private mode for remote sessions.
- `internal/openpath/` — the one parse of `file[:line[:col]]`, TUI-free so both
  the CLI argument and a clicked `path:line` row can lean on it. It reads from
  the right and only a colon followed by a positive number is a position, which
  is what keeps `C:\src\a.go` and `weird:name.txt` whole; an argument whose
  suffix does not fit (`a.go:0`, `a.go:1:2:3`, `a.go::12`) is returned untouched
  rather than half-read into the wrong file. The editor places the caret with
  `placeCaret` and clamps a line past the end to the last line.
- `tests/tui/` — the regression harness: the built binary in a real pty, its
  frames read back through vt10x (`package tui_test`, test-only, so it adds no
  coverage and no dependency to the binary).

Conventions:

- Buffer state is the single source of truth; the view renders from it and
  holds no editable state of its own.
- No global mutable state; models are values, mutations happen through
  pointer receivers on small, named methods.
- Every goroutine spawned by the app runs its body under
  `debug.CapturePanicReport` (`internal/debug`), so a panic is logged to
  stderr instead of terminating the whole process with a Windows exit code 2.
- Files are stored with a trailing newline unless the file's `.editorconfig`
  says otherwise; dirty check compares against the normalized saved snapshot
  (`MarkSaved`/`Dirty`). The buffer *always* carries its final newline — whether
  the bytes on disk do is a property of the file being written, so it is decided
  at the save and not in the document. One `textForDisk` answers for Ctrl+S and
  Save As both, and the end-of-file newline is stripped **before** CRLF is
  re-written (after, a `insert_final_newline = false` file would end in a bare
  `\r`). Per-file settings are tab-owned, never package-owned: `m.tabStop(t)` and
  `m.indentUnit(t)` are the only ways the view and the edit commands ask for them,
  cached on the tab keyed by its **path** (Save As moves a file into another
  directory) and dropped by the watcher branch when a `.editorconfig` changes. The
  wrap and fold caches need no invalidation — both are keyed on the tab stop they
  were built with.
- Agent edits go through `internal/agent.Applier`: validate all
  `Change.Orig` against current content, then write atomically with rollback;
  an approved series becomes one git commit (`agent: <prompt first line>`).
  Do not bypass this for AI-produced edits. The file's own `.editorconfig` save
  policy is applied where a `Change` is **created** (`toolEnv.finishFile`), never
  inside the Applier: a rewrite after approval would make the reviewed diff a lie.
  Only the two whitespace rules go there — converting the indent unit would rewrite
  every line of a whole-file proposal, including the lines the model did not touch —
  and `Change.Orig` stays the raw bytes on disk, because that is what `Validate`
  compares against. Replace in Project is the human's
  use of the very same pipeline (preview, diff review, `Applier.Apply`), and
  its series is deliberately *not* committed: the `agent:` subject is what
  `undoLastAgentApply` looks for, and a bulk rename is ordinary working-tree
  work. Its bytes stay exact: no save policy, since appending a newline to 200
  files is a change nobody reviewed.
- A proposed Go series from the chat tool loop is compiled **before** the diff
  review (`internal/verify`, `[ai] self_check`): parse every file, then `go vet
  -overlay` the packages it touches, so a compile error goes back to the model
  for one correction instead of to the human. The overlay is not a shortcut to be replaced by a temporary
  write: verification must never touch the working tree, or the bytes the
  review shows and the bytes the compiler saw stop being the same bytes. The
  report joins the transcript as the editor-only `check` role, which
  `chatRequestMessages` maps to `system` on the wire (a provider never sees a
  role it does not know). After the one correction the diff still opens, with
  the first error on the status row and the full report in the transcript: a
  check that cannot fix is a warning, never a refusal to show the human the
  change. With `[ai] self_check_tests` (on by default) a last failed plain
  `go test` is also rerun against the same overlay, narrowed to the tests that
  failed; a hand-written `-run` filter or any other command is left alone, and
  a note (no go, no module, timeout) means the tests are not rerun. Generated
  flags go to `exec` as separate argv entries, never through `cmd /c`: Go
  quotes them for `CommandLineToArgvW` while cmd.exe parses the raw line with
  different rules, which put the quotes into `-overlay` on Windows.
  Diagnostics name the **proposed** side of the overlay — the staging file is
  deleted as soon as the check returns, and `Report.Merge` keeps both the
  compile and the test note.
- Chat tools return one `ToolResult` (text + optional `Change` + optional
  `Park`). Anything that needs a human decision *parks* the loop instead of
  writing a marker into the transcript: the result carries a readable
  placeholder and `resolveParkedResult` swaps in the real outcome once
  answered. Parks queue (`chatPark` active, `chatParks` waiting), so one round
  may need several approvals. A `ParkSubAgent` park is resolved by
  `pollSubAgentPark` when the queue task ends — never block the tool loop on a
  background task, it runs on the UI thread. Add new tool names to
  `legacyToolName` so the aliases models reach for keep working. Touched-file
  detection after a tool round costs two full project walks; the walks are
  gated by `toolBatchTouchesDisk` — a batch without RUN/EDIT/REPLACE walks
  nothing, keep that gate when new tools appear (a write-capable tool must be
  added there or its output will not open tabs).
- Accepted agent work is committed immediately, so the editor carries its own
  undo: `undoLastAgentApply` (palette "Agent: Undo Last Apply", `u` in the
  agent panel) reverts the newest `agent: …` commit via
  `vcs.RevertCommit` — refuse-first: a file the user edited after the apply
  aborts the whole revert, and the revert lands as its own
  `agent: revert <hash>` commit so history keeps telling the truth.
- Project walks (SEARCH/LIST_DIR/GLOB) go through `walkProject` +
  `newProjectSkip` in `internal/editor/tools_fs.go`; never re-implement the
  skip list. `globMayContain` prunes conservatively — a wrong prune hides a
  file from the model, so it only returns false when the pattern provably
  cannot match under that directory.
- The palette ranks a *title* hit above a description hit, whatever the fuzzy
  scores say. A tooltip is long and matches almost any subsequence: without this
  rule typing a command's own name loses to a line of prose that happens to hold
  the letters (the run dock's "Hide the run output …" outranked "View: Toggle
  Terminal" for `term`). `TestPaletteRanksTitleMatchesAboveDescriptions` pins it.
- Plan mode is enforced by *absence of tools*, not by a runtime check:
  `readOnlyToolDefs` removes RUN/EDIT/REPLACE/SWITCH_MODE from the request, so
  there is nothing to call. Leaving plan mode needs the human (`SWITCH_MODE`
  parks for y/n; the palette command is the human's other way in).
- Test seams must stay on the model, never in package globals: `aiFreeURLOverride`
  and `webSearchOverride` redirect the two network features to local servers so
  no unit test ever reaches the internet.
- Syntax highlighting never runs on the UI thread: `internal/editor/syntax.go`
  asks for a pass when the cached highlight no longer matches the buffer, the
  pass runs in a background goroutine and the result arrives as a
  `syntaxReadyMsg` through the `syntaxCh` channel (the waiter is armed in
  `Init` and re-arms itself). A pass for text the buffer moved away from is
  dropped; at most one pass per tab is in flight. Keep it that way — chroma
  re-tokenizes the whole buffer and blocks for seconds on a large file.
  The pass waits for the typing to settle first (`syntaxPassDelay`): the UI
  thread compares the text the wait was started for with the current one and
  restarts the wait while the user keeps typing.
- The cached highlight stores one syntax *token* per character, not a style:
  a lipgloss.Style per character cost ~800 bytes, a token 8. The styles are
  resolved through `Highlighter.StyleFor` when a line is painted (the tokens
  of a line come in runs, so the lookup happens once per run). It follows that
  a theme change invalidates nothing: a reload swaps the model's `Highlighter`
  and the next frame asks the new style for the same tokens — re-tokenizing a
  buffer to change a colour would be the slow way to do the one thing `[theme]`
  exists for.
- The git diff of the buffer (the gutter markers) is a whole-file job too and
  runs in the background as well — see `internal/editor/gdiff.go`. It follows
  the same shape as the highlighting: a wait for the typing to settle, a
  pass that is dropped when the text moved on.
- Lines are painted in runs of equal style, not character by character: a
  lipgloss render per character was thousands of calls per frame.
- The same rule decides how the diagnostic squiggle is drawn: **not**
  with a lipgloss underline, because lipgloss routes every rune of an
  underlined string through its own `Styled` call (it gives spaces a separate
  style), which is the per-character painting the run splitter exists to avoid.
  The painter wraps the marked run in two raw SGR sequences instead — `4:3`
  (curly; a terminal that knows only `4` draws a straight line) and `58;5;n` for
  the underline colour, which is not the token's foreground. It follows that
  `stripANSI` must accept colon sub-parameters in a CSI: a regex that stopped at
  the colon left half the sequence behind and pushed the text out of every
  stripped comparison.
- A docked panel must take its rows out of `viewHeight` before it paints them
  (`m10PanelExtraRows`, `hoverExtraRows`, …): `View` joins the rows and lets the
  terminal keep what fits, so a panel that forgets its reservation does not
  overflow — it silently pushes the status bar off the screen.
- The highlighting is streamed: `syntax.HighlightLines` hands the finished
  lines to a callback while the tokenizer is still running, and the editor
  publishes them in chunks (`syntaxChunkLines`). The whole token list is
  never materialized. The language tag of a file comes from the table in
  `internal/syntax` — asking chroma for it initializes its lexer registry
  (seconds), so `syntax.Warmup` does that in the background at startup.
- The AI wizard loads the provider's model list when it opens and after every
  provider change (`testAIConnection` serves both the Test row and the list).
  `AITestResultMsg.Gen` stamps the request so a late reply from the previous
  endpoint cannot repopulate the Model row. A pinned `[ai] model` is never
  overwritten; only an empty one is auto-filled.
- DAP adapter sessions are async: the adapter is spawned in the background
  (`dapStartCmd`) and results are stamped with a session generation
  (`dapGen`). Stale events/disconnects from superseded sessions are dropped so
  they never clobber a newer live session; keep that guard if you touch the
  DAP message flow.
- New packages get focused unit tests; TUI behavior is verified by the
  `tests/tui` harness and, for chords a pty cannot carry, manually.

## Verifying the TUI

Unit tests cover the buffer core, rope, agent applier/queue/commit, AI
providers, DAP client and editor debug flow, config, LSP, plugins, git, and
editor panels. On top of them sits `tests/tui` (`make tui`, and a CI step in the
ubuntu and windows jobs): it spawns the *built* binary in a real pseudo-terminal
— the editor's own `internal/ptyterm`, so ConPTY on Windows and creack/pty
elsewhere — writes keystrokes into it and reads the painted frames back through
`vt10x`, the same emulator the terminal panel uses. Typing, saving to disk, the
finder, the palette, a docked shell round-trip and "Ctrl+C does not kill the
editor" are all asserted on frames and files rather than on model internals.

`dmed --exec` is that transport offered as an interface: the same pty, the same
frame, driven by a script an agent can write (`internal/execscript`). It is how
a caller outside the module presses a chord and reads the screen; the harness
stays the way the module asserts on its own binary. `dmed --listen` is the
interactive twin: one editor, one script per connection, and the frame returned
before the caller decides the next step (`tests/tui/listen_test.go` drives it
against the built binary).

Two cheaper layers sit around that harness, and they cover what neither a pty
nor a unit test states well. `internal/editor/golden_test.go` drives `Update`
and compares `View()` with a golden under `testdata/screens` at fixed sizes
(`go test ./internal/editor -run TestGoldenScreens -update` rewrites them); one
test presses Ctrl+P as a Kitty key code, a win32 bundled text byte and a raw
control byte, because the model, not the terminal, decides what a chord means.
`make chaos` replays a seeded stream of keys, clicks, wheel events, pastes,
resizes and an allowlist of palette commands against the model and renders every
frame; a panic is reported with its seed and event log, and
`DMED_CHAOS_SEED=n` replays one. It is opt-in (`DMED_CHAOS=1`) so the unit suite
stays a loop, and its palette allowlist must stay an allowlist: a fuzz that can
start a run task, install a server or apply an update touches the network and
the disk outside its sandbox.

Four things this harness learned about driving a pty, all of which cost a
half-day of misreading a screen:

- The editor is not ready when the process is. Startup (plugins, session, the
  chroma registry) takes seconds, and a keystroke written before the console
  input exists is dropped, so `Start` waits for the status bar and for the frame
  to stop changing before any scenario types. Never sleep in a scenario: poll
  the screen (`WaitFor`, `WaitAbsent`, `WaitForAtLeast`, `WaitFile`).
- **Key records, not escape sequences.** dmed asks its console for win32 input
  mode at startup (private mode 9001, for double-Shift), and from that moment a
  ConPTY takes key records: an arrow or an F-key written as `\x1b[B` arrives as
  an Escape press followed by the literal text `[B`, typed into the file. That
  is why `Press` goes through `keyseq.EncodeFor` with the mode tracked from the
  editor's own output, and why a scenario that sends its own bytes is a bug
  waiting for its first arrow. `TestArrowKeysTypeNothingIntoTheBuffer` pins it.
- Control bytes (`Ctrl+S`, `Ctrl+K`, `Ctrl+E`) still arrive exactly as written,
  because a single byte is a single byte in either mode — but **the control bytes
  a console reads as a key, not a chord** do not: `Ctrl+N` and `Ctrl+A` arrive as
  a bare `leftctrl`, `Ctrl+I` as `tab`, `Ctrl+J`/`Ctrl+M` as `enter`. So a
  scenario picks a ctrl chord it has seen land, and a `[keys]` test that wants a
  chord nobody else owns swaps two that work (`Ctrl+S` ⇄ `Ctrl+K`) rather than
  inventing one. **Alt chords** are the one family with no record at all: ConPTY
  consumes `ESC`+letter as one unrecognized sequence and loses it, so an alt
  binding cannot be driven from this harness — the palette reaches the same
  action, and the unit tests (`internal/editor/key*_test.go`) cover the alt
  bindings themselves. A lone `Esc` is the same failure in slow motion: followed
  immediately by another byte it is read as the start of one sequence, so the
  driver pauses `escPause` after it, and so must a scenario that sends Esc and
  then a chord.
- `DMED_DEBUG_KEYS=1` must not be on for a scenario: its stderr trace shares the
  pty with the frame under test and scribbles over it. It is still how you find out
  what a chord actually resolved to — the same name also goes to the status bar as
  `k:<name>`, so one throwaway session with the flag set and a grep over the rows
  answers the question without a real terminal.
- Three-modifier chords have no portable encoding, so they stay manual. Headless
  ptys may also report a zero window size: the model guards against a
  non-positive `WindowSizeMsg` (keep that guard) and the harness always passes
  120x30.

The old cygwin recipe `printf ... | script -qec './dmed f' /dev/null` still does
not work with the native Windows binary, and the pywinpty recipe it was replaced
by mangles ctrl-chords (`\x02`→`b`) — the Go harness supersedes both. What
remains manual is exactly what a pty cannot carry: alt and ctrl+alt chords, and
the look of a theme.