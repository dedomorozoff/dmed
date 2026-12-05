# dmed v0.11.0

The editor can now run the project. This is the release where the daily loop —
edit → run → read the failure → jump to the line — closes inside dmed, plus
sticky context above the viewport and a project-wide symbol search over the
language server.

## Added

### Run tasks

- **A run dock** (`Ctrl+Alt+B`): one task runs with its output streamed into a
  docked panel, the exit code and elapsed time in the header. Tasks come from a
  new `[run]` section of `.dmed.conf` (`name = command`, open-ended) and from
  what the project markers already imply (`go.mod`, `Cargo.toml`,
  `package.json`, `Makefile`, `pyproject.toml`).
- `r` repeats, `Ctrl+Alt+S` stops the whole process tree, `j`/`k`/`PgUp`/`g`/`G`
  and the wheel move through the output ring. `Esc` gives the keyboard back to
  the editor and the task keeps running; closing is refused while it runs,
  because the dock is where the exit code is reported.
- The commands are the human's: a `[run]` task is not gated by
  `[ai] allow_run` and the model cannot start one.
- Tasks are also palette entries (`Run: <name>`), and the palette is the task
  picker — there is no second list to learn.

### Jumping from output

- A `file:line` (or `file:line:col`) row in the run dock's output or in the
  terminal's is underlined, and `Enter` — or `Ctrl+Click` in the terminal —
  opens that file at that line, recording a jump-list entry like every other
  discrete jump. Paths are resolved against the project, so a relative path the
  compiler printed means the file the compiler meant.
- The palette gained "Terminal: Open Location at Cursor" for the terminal's own
  output.

### Problems panel

- `Ctrl+Alt+E` opens one list over everything that is wrong right now: the LSP
  diagnostics of every open file, the locations printed by the last failed
  task, and the line each failing test reported. Sorted by file and position,
  deduped (an LSP diagnostic wins over a task row saying the same thing), `/`
  filters, `Enter` jumps.
- Only a *failed* task feeds it — a stopped task is the human's decision, and a
  successful run means there was nothing to fix.

### Test runs

- `go test` output is read, not just streamed: the passed/failed/skipped counts
  sit in the dock header, and `f` (or the palette's "Run: Rerun Failed Tests")
  narrows a plain `go test` to the tests that failed. Anything it cannot narrow
  — another command, or a command the human already filtered with `-run` — is
  refused with a status line rather than rewritten into a different run.
- A failing test reaches the problems panel at its own line. `go test ./...`
  prints `x_test.go:12` with no directory, so results are attributed through the
  package summary line and the module path from `go.mod`; a result that never
  named its package is dropped instead of resolved by a guess.

### Workspace symbols

- `Ctrl+Alt+T` searches a symbol by name across the project through the
  language server (`workspace/symbol`). The panel opens only when the server
  declared `workspaceSymbolProvider` — otherwise the status bar says so, rather
  than showing an empty list that would read as "this project has no symbols".
- Typing is debounced at 150 ms and every reply is stamped, so a slow server
  cannot repopulate a list the query has moved past; the request itself gives up
  after 2 s and the parse caps the reply at 500 symbols.

### Sticky context

- While a pane is scrolled into a block, its enclosing headers stay pinned above
  the viewport (up to two, outermost first), dimmed and marked with a pin
  glyph — the function or class never scrolls out of sight. Folding, wrapping,
  the gutter and every scroll path keep their meaning, because the rows are
  painted above the viewport rather than inserted into it. `Alt+V` and the
  palette toggle it; `[editor] sticky_scroll` sets the startup value.

## Changed

- The status bar, the help overlay and `dmed --dump-keys` carry the new chords;
  the man page gained a `[run]` section and the run, problems and symbols keys.
- README and AGENTS.md describe the run loop, the problems panel and the symbol
  picker; ROADMAP's M14 and M15 are closed.

## Fixed

- A palette title match ranks above a description-only hit. A long tooltip
  matches almost any subsequence of the tooltip's example, which used to bury
  the command whose own name matched.
- The run dock's cursor is separate from its scroll offset: the wheel moves the
  window, `j`/`k` move the cursor, and new output keeps the cursor row visible
  so following the tail never carries the line `Enter` opens off the screen.

## Install

One-line install:

```sh
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmed/main/install.sh | sh
```

Build from source:

```sh
git clone https://github.com/dedomorozoff/dmed.git && cd dmed && make build
```

**Full changelog**: https://github.com/dedomorozoff/dmed/compare/v0.10.3...v0.11.0
