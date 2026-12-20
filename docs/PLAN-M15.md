# dmed — M15: the run → problems → jump loop

Status: **implemented** (2026-12-02): `internal/run`, the `[run]` section, the
run dock, the clickable `file:line` rows, the problems panel and workspace
symbols all exist and are tested. ROADMAP.md carries the boxes.

## Why this milestone

dmed can edit, navigate, review, debug and talk to agents, but it cannot *run*
anything a human asked for. `RUN` is a model tool: 30 seconds, 8 KiB of output,
one blocking call, no panel (internal/editor/tools.go, `runCommand`). The daily
loop of a terminal editor is edit → run tests → read the failure → jump to the
line, and today the "run" and "jump" halves happen outside the editor.

A terminal editor is the natural home for that loop: there is no build server to
talk to, the shell already exists, and the compiler's output is text with
`file:line:col` in it. Closing the loop needs no new dependency and no CGO.

## What exists today (verified 2026-12-02)

- `RUN` tool: `sh -c` / `cmd /c` in the project root, 30 s timeout, 8 KiB cap,
  `allow_run` gate, no streaming, no history. Model-only.
- Diagnostics: `Model.diags map[path][]lsp.Diagnostic`, gutter marks,
  `Alt+E`/`Alt+Shift+E` walk the active tab (`m10.go`). No list of all problems.
- LSP: hover (`Ctrl+K`), references (`Shift+F12`), document outline
  (`Ctrl+Alt+O`), definition, rename, code actions, formatting. No workspace
  symbols, no signature help.
- Terminal: a persistent PTY panel on a vt10x screen; output is not parsed for
  paths or links.
- Git: file-level stage/unstage (hunk staging is a different milestone).

## Shape

1. `[run]` section plus project autodetection.
2. A runner and a bottom dock that streams output.
3. `file:line[:col]` locations, clickable in the dock and in the terminal.
4. A Problems panel over LSP diagnostics and failed task output.
5. Workspace symbols (`workspace/symbol`) in a picker.
6. Documentation truth-up.

## 1. Configuration and detection

`[run]` is an open-ended section: the key is a task name, the value is the shell
command to run in the project root.

```ini
[run]
test = go test ./...
lint = go vet ./...
```

The loader keeps every key as written (the same rule as `[keys]`, `[lang.*]`
and `[ai] mcp.*`): whether a name is sensible is not config's business. No
`[run]` section is required.

Detection (`internal/run.Detect(root)`) reads the project root only and proposes
the obvious task per marker; a config task with the same name wins, the rest are
appended with their source shown in the UI ("detected: go.mod"):

| marker | task | command |
|---|---|---|
| `go.mod` | test | `go test ./...` |
| `Cargo.toml` | test | `cargo test` |
| `package.json` | test | `npm test`, when `scripts.test` exists |
| `package.json` | build | `npm run build`, when `scripts.build` exists |
| `Makefile` / `makefile` / `GNUmakefile` | build | `make` |
| `pyproject.toml` / `setup.py` | test | `pytest` |

Detection is a pure function over a directory listing plus one JSON decode for
`package.json`; it never executes anything.

**Decision — these commands are the human's.** Unlike `RUN`, a `[run]` task is
not gated by `allow_run` and does not park: the command comes from the user's own
config file, the same trust as typing `make` into the terminal. The model cannot
start a task; it keeps its gated `RUN`. README says so in one line.

## 2. Runner and dock

New package `internal/run`, TUI-free (`internal/todo` is the model):

```go
type Task struct{ Name, Command, Source string }
func Detect(root string) []Task

type Location struct{ Path string; Line, Col int; Start, End int }
func ParseLocations(line string) []Location

type Result struct{ Exit int; Err error; Took time.Duration }

type Session struct{ /* ... */ }
func Start(dir string, t Task) (*Session, error)
func (s *Session) Snapshot() Snapshot // lines, dropped, running, result
func (s *Session) Updates() <-chan struct{} // coalesced "output changed"
func (s *Session) Stop()
```

- `sh -c` on Unix, `cmd /c` on Windows (the same split `runCommand` uses).
- stdout and stderr share one `io.Pipe` writer and one scanner, so the order the
  program wrote is the order the panel shows.
- Output goes into a ring buffer capped at 2 000 lines / 1 MiB; the number of
  lines dropped off the top is part of the snapshot, so the header can say
  "2 000+ lines". The UI never blocks the shell: `Updates` is a one-slot wake
  channel, the dock re-reads `Snapshot` (the same coalescing the terminal uses).
- `Stop` kills the process tree and `Wait` records the exit code:
  `Setpgid` + `kill(-pid)` on Unix; `taskkill /T /F /PID` on Windows (build-tagged
  files, the pattern `internal/ptyterm` already follows).
- Every goroutine runs under `debug.CapturePanicReport` (project rule).

UI: a bottom dock, the terminal's shape (`runOpen` + `runFocus`), not a modal
panel — tests keep running while the user edits.

- Header row: task name, command, spinner/exit code, elapsed time, line count.
- Output rows: the ring, scrolled with `j`/`k`/`PgUp`/`PgDn`/`g`/`G`, `Enter`
  opens the location on the selected row, `r` runs the same task again,
  `Ctrl+Alt+S`/`Ctrl+C` stops it, `Esc` returns the keyboard to the editor and
  leaves the dock visible.
- Chords: `Ctrl+Alt+B` opens the task picker and runs the chosen task;
  `Ctrl+Alt+S` stops the running one. Both are free today (the resolver refuses
  a duplicate, and `keys_test.go` will catch one) and they live in
  `globalBindings` so they work from any pane. Palette: "Run: Task…",
  "Run: Repeat Last", "Run: Stop", "Run: Close Panel".
- One task at a time per editor: starting another asks to stop the running one
  (status message; no queue, no parallel output interleaving).

## 3. Locations

`ParseLocations` is pure and conservative. It finds `path:line[:col]` candidates
and returns them left to right; it does not touch the filesystem. The caller
resolves each path against the project root and only highlights one that exists,
so `20:30` in a timestamp and `http://host:80` in a log line never become links.

Cases pinned by tests: `main.go:12:5: undefined: x`, `./internal/x/y.go:3:`,
`/home/u/x.go:3:1:`, `C:\src\main.go:12:5:` (the drive colon is part of the
path), a quoted path with spaces, and noise that must not match.

In the dock, a row with a location is underlined and `Enter` jumps
(`pushJump` + open the file + `SetCursor`). The terminal gets the same parser:
`Ctrl+Click` on a row opens the location, the status line says "open <path>"
while the modifier is held. While a full-screen application owns the alternate
screen, clicks keep being forwarded to it; the palette offers
"Terminal: Open Location at Cursor" as the keyboard path.

## 4. Problems

`problems.go` aggregates two sources into one list:

- LSP diagnostics of every open tab (`Model.diags`, severity as reported);
- locations parsed from the output of a **failed** task (the model has no
  severity there, so they are shown as errors with the task name as the source).

Rows sort by path, then line; `j`/`k` move, `Enter` jumps, `/` filters by
substring, `g`/`G` are the ends, `Esc` closes. The count per severity rides the
panel header. `Alt+E`/`Alt+Shift+E` stay the quick walk over the active tab —
the panel is for the overview, not a replacement.

Deduplication is by `(path, line, message)`; an LSP diagnostic wins over a task
location saying the same thing, because it carries a severity.

## 5. Workspace symbols

`lsp.Client.WorkspaceSymbols(query)` (`workspace/symbol`, flat
`SymbolInformation[]` or hierarchical, one parse for both), gated on the
server's `workspaceSymbolProvider` capability. The picker opens on
`Ctrl+Alt+T` (`Ctrl+T` is the open-file prompt), debounces typing by 150 ms,
stamps replies with a generation so a slow server cannot repopulate a closed
list, caps at 500 symbols, and gives up after 2 s. `Enter` opens the file at the
symbol's selection range. A server without the capability gets a status message,
not an empty panel.

Document symbols already exist (outline); this adds the project-wide search that
the outline cannot answer.

## 6. Documentation and tests

- README: the LSP bullet gains hover, references, outline and the diagnostic
  walk (all shipped, currently undocumented), plus a Run section; the man page
  gets the same chords.
- ROADMAP: M15 boxes ticked as the steps land; AGENTS.md gains `internal/run`
  and the dock rules (one task at a time, output is a ring, commands are the
  human's).
- Tests: `internal/run` detection table, parser table, ring buffer, a helper
  process (`os.Args[0] -test.run=TestHelperProcess`) for streaming/exit/stop;
  config load/merge for `[run]`; editor tests for the picker, the dock keys and
  the problems aggregation; a `tests/tui` scenario that runs `[run] ok = echo
  ready` from the palette, reads `ready` off the frame, then jumps on a
  `code.go:3:1: boom` line and asserts `Ln 3`.

Acceptance for the whole milestone: `make build && make vet && make test`,
`make tui`, coverage not below the baseline; no new dependency, no CGO, the
8-platform cross-build stays green.

## Order of work

| step | deliverable | done when |
|---|---|---|
| 1 | `internal/run`: detect, parse, runner | **done** — unit tests green, no TUI imports |
| 2 | `[run]` in config | **done** — load/merge tests, `Settings` untouched |
| 3 | dock + picker + chords | **done** — editor tests, pty runs a task |
| 4 | locations in dock and terminal | **done** — pty jumps to a reported line |
| 5 | Problems panel | **done** — aggregation tests, pty |
| 6 | workspace symbols | **done** — fake client test, capability refusal |
| 7 | docs | **done** — README/man/AGENTS/ROADMAP |

## Out of scope

- A test explorer tree (`go test -json` parsing), persistent task history,
  searching the output buffer, per-task environment editing, remote tasks.
- Hunk-level staging and stash — a separate Git milestone.
- Letting the model start a `[run]` task; `RUN` stays the model's gated tool.

## Risks

- **Killing a process tree** differs per OS; build-tagged and covered by a test
  that starts a child which spawns another child.
- **Output floods** (a test that prints forever): the ring cap plus the dropped
  counter, and `Stop` on quit.
- **False links** in terminal output: parse conservatively and require the file
  to exist; never rewrite the screen from the parser.
- **Chord collisions**: the resolver already refuses duplicates; the new chords
  are asserted in `keys_test.go`.
- **LSP latency** on `workspace/symbol`: generation stamp, 2 s cap, 500 rows.

## After M15

This milestone is closed; nothing below it is a remaining task. The next one is
chosen from [`ROADMAP.md`](../ROADMAP.md#post-m15-strategy-proposed-2026-12-07)
— the four-phase proposal and the sibling check against `eugenioenko/ttt`.
Two items that touched this milestone's surface come from there: `dmed
file:line[:col]` (the run dock's own location parser, one argument) and
driving the editor from a script (`dmed --exec`), so the run → problems → jump
loop can be asserted by something that is not a Go test.
