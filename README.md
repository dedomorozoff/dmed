# dmEd (Developer-Machine Editor)

![GitHub Release](https://img.shields.io/github/v/release/dedomorozoff/dmed)
[![Go Version](https://img.shields.io/github/go-mod/go-version/dedomorozoff/dmed)](https://github.com/dedomorozoff/dmed)
[![License](https://img.shields.io/github/license/dedomorozoff/dmed)](https://github.com/dedomorozoff/dmed/blob/main/LICENSE)
[![Last Commit](https://img.shields.io/github/last-commit/dedomorozoff/dmed)](https://github.com/dedomorozoff/dmed)
![GitHub Downloads (all assets, all releases)](https://img.shields.io/github/downloads/dedomorozoff/dmed/total)

**A single-binary, zero-dependency terminal IDE with a built-in debugger (DAP)
and AI agents that never write without a review.** Editor, LSP client, debugger,
git (pure Go), SQLite browser, terminal and AI chat in one static file — nothing
to install to run it: no `git`, no Python, no Node, no CGO. `scp` it to a bare
server, work over SSH, debug there exactly as you do locally.

AI is part of the workflow, not the point of it: agents read, propose and run — but **every diff is reviewed by a human before anything is written**, and accepted work can be undone from the editor itself.

## Why dmEd? (vs Vim/Neovim & TUI editors)

Vim and Neovim can be built into all of this. The difference is what ships in the
binary and what has to already exist on the machine — and the machine you SSH
into is exactly where you cannot `apt install` a toolchain.

| | dmEd | Neovim + plugins | Helix |
|---|---|---|---|
| What you install | one static binary | editor, plugin manager, and the providers those plugins need | one binary |
| Runtimes on the target machine | none — no `git`, no Python, no Node, no CGO | Node/Python providers for LSP, DAP and treesitter; system `git` for git plugins | none, but servers and adapters come from outside |
| Git | in the binary (go-git): gutter, diffs, stage, commit, branches, fetch/push | `fugitive`/`neogit` on top of the git CLI | — |
| Debugger | DAP client and panel in the binary; the adapter is detected (Delve, lldb-dap, GDB 14+, Xdebug over DBGp) | `nvim-dap` plus a plugin and an adapter per language | built-in DAP |
| AI | chat, inline rewrite, ghost text and background agents in the same process | external plugins and CLIs | — |
| What AI may change | a diff you approve, applied atomically, undoable from the editor | whatever the plugin decides | n/a |
| Language servers | client built in; the server is the one your toolchain already has (`gopls`, `clangd`, `pyright`) | same, wired through plugins | built in |

**What that buys you day to day:**

- **Built for the keyboard.** Every feature has a chord and a palette entry; nothing is mouse-only, and the mouse support that exists (gutter fold clicks, panel clicks, the debug tree) works on the same state the keys drive.
- **Fast by construction.** Syntax highlighting, git diff and language servers all run off the UI thread; a keystroke on a 60k-line file paints in milliseconds.
- **One process, one set of buffers.** The editor, the language server client, the debugger and the agent are the same program: the agent works on the file the debugger is stopped in, and its fix lands through the same review gate — no second copy of the project, no daemon to keep in sync.
- **AI with a hard stop.** Chat, inline rewrite, ghost suggestions and background agents — all ending in the same diff-review → atomic-apply pipeline.

## Features

### Editor Core

- Rope-backed buffer with full **undo/redo** (`Ctrl+Z`/`Ctrl+R`), cheap on large files
- **Multi-cursor**: `Alt+D` adds a cursor at the next word occurrence, `Alt+Click` anywhere, `Esc` exits
- **Tabs and splits** (vertical `Ctrl+\`/`F6`, horizontal `Ctrl+Alt+H`/`F7`, focus/paste across panes)
- **Syntax highlighting** (Chroma) for 100+ languages, styles configurable (`syntax_theme`)
  and recolourable token by token (`[theme]`, with a live preview), streamed in the background
- **Code folding** (`Alt+C`/`Alt+O`, gutter chevrons, mouse-driven, hidden-line counts)
- **Sticky context** (`Alt+V`, `[editor] sticky_scroll`): the headers of the
  blocks around the viewport stay pinned above it — the function, the loop, the
  class you are inside never scroll out of sight. Click a pinned header to jump
  to it.
- **Find & replace** in file (`Ctrl+F`/`Ctrl+H`) with regex; `F3`/`Shift+F3` walk matches
- **Breadcrumbs** (`[editor] breadcrumbs`): one dim row above the text naming the
  file and the declarations the caret is inside — `main.go › Queue › Push` — from
  the language server, or from the built-in Go/Markdown scan before it is up.
  Click a segment to jump; a narrow pane drops the left end, never the name
  you are in. Toggle from the palette.
- **Markdown preview** (`Ctrl+Alt+M`, palette "View: Markdown Preview"): the tab renders instead of showing its source — headings, bullet/numbered/task lists under a hanging indent, fenced code in the colours of its own language, quotes, tables and links. Rendered from the *buffer*, so a dirty README previews what `Ctrl+S` is about to write; the tab and the buffer stay the same tab and the same buffer, `Esc` returns to the source, the `markdown preview` chip in the status bar is a click back to the source, and every key that would edit (a click and a paste included) is dropped with a line saying the preview is read-only. Its scrolling is its own, so the wheel walks the rendered page and stops at its end.
- **Word wrap** (`Alt+Z`), sticky goal column, move lines (`Alt+↑/↓`), duplicate/delete line, `Ctrl+/` toggle comment
- **Fuzzy file finder** (`Ctrl+O`/`F3`) over the project tree
- **Find & replace in the project** (`Ctrl+Shift+F`, `Ctrl+Shift+R` to replace): a streamed scan with smart case and regex. `g` in the results opens two glob fields on one row — `files:` and `skip:` — comma-separated, `*.go` matching the base name and `internal/**` the path, `**` as in GLOB; the active filter is named beside the count, so an empty list says why. Replace previews each file, reviews the combined diff, and writes through the same atomic `agent.Applier` the AI uses (files with unsaved edits and non-UTF-8 files are listed as excluded, never written).
- **Search everywhere** (`Alt+P`, `Ctrl+Shift+P`, double `Shift`): commands, project files *and* settings in one JetBrains-style list; `Ctrl+P` searches commands alone
- Files are stored with a trailing newline unless the file's `.editorconfig` says otherwise; dirty state is exact (normalized snapshots)

### Files & Project

- **Project tree** (`Ctrl+B`/`F9`): the rail opens with its own title band, and every rail (tree, git, agents) is closed against the editor by a rule that brightens with focus; when a panel has nothing to list it says so ("working tree clean", "no tasks") instead of showing a blank column. Fold/unfold dirs, new file/folder (`n`/`N`), rename (`r`), duplicate (`d`), delete/trash (`Delete`/`t`), file names stay readable at any depth or panel width
- **fsnotify watcher**: external changes offer reload/auto-merge; renamed files keep tabs
- **Sessions**: open files restore across restarts
- **Open at a position**: `dmed file.go:42:7` (the form a compiler, a failing test or a CI log row prints) opens the file with the caret there and the view scrolled to it; the same clamp serves a clicked `path:line` row in the run dock, the problems panel and the terminal
- Config wired through `.dmed.conf` (INI, hot-reload on save)
- **`.editorconfig`**: per-file indent style and width, trailing-whitespace trim and final newline — read on the save path and on an agent's proposal, hot-reloaded too

### Git (pure Go — no git binary)

- Gutter indicators: added `+`, modified `~`, deleted `_`
- **Side-by-side diff** vs HEAD; per-line **inline blame** (`Alt+B`)
- Stage/unstage/commit from the Git panel (`Ctrl+G`): the change list is split into **Changes** and **Staged** sections with their counts, one letter per row, a file changed on both sides listed in both. `a`/`u` stage or unstage everything (clicking a section header does the same), `space` moves the file under the cursor across the boundary and the cursor follows it; fetch/push to `origin` (`f`/`p`)
- Branches: create/switch; **history and per-commit diffs**
- Hunk navigation (`Alt+[`/`Alt+]`)
- **Merge conflicts**: opening a conflicted file reports how many blocks it has;
  `Alt+[`/`Alt+]` jump between them (and back to hunks once none are left),
  `Ctrl+Shift+O`/`T`/`B` (or the palette) take ours / theirs / both under the
  cursor. One resolution is one undo step; markers that do not form a complete
  block are never edited, and nothing is saved or staged by the action

### Databases & Pictures

- **SQLite browser**: a `.sqlite`/`.db` file (magic-header checked, so a text-only `.db` stays a text tab) opens a paged table browser — substring filter over every column (`/`), sorting (`o`), the CREATE statement (`s`), immediate cell editing (`Enter`, empty = NULL), row insert (`Ctrl+N`)/delete (`Ctrl+D`). Views and `WITHOUT ROWID` tables open read-only.
- **Table viewer**: `.csv`, `.tsv`, `.jsonl`, `.ndjson` and `.parquet` open as a read-only paged grid — quoted CSV fields and CR/LF are parsed, JSONL's first records define the columns and an object with other keys keeps its raw line, and Parquet's top-level columns are read through pure-Go parquet-go. The text readers seek through a sparse byte index instead of loading the file, so a 2 GB dump opens as fast as a small one; arrows move, PgUp/PgDn page, Home/End jump, `End` counts the rows once on demand, `Esc` closes.
- **Structured-log viewer** (palette **Log: Open File…**, **Log: Follow Journal**, **Log: Journal Snapshot**): `journalctl -o json` and JSONL files are read as a *stream*, not a table — `f` follows the tail, `/` filters by substring, `=` by `field=value`, `l` cycles the severity ceiling, `x` clears the filters, `d` shows the raw record, `o` opens another path and `r` restarts the source. Rows keep the parsed fields, so a filter matches values rather than the painted line; a journal that answers `-o short` is parsed and labelled as such, and malformed lines stay readable raw rows. The ring is the run dock's 2000 lines / 1 MiB and reports how many it dropped, so following a chatty unit cannot eat the editor.
- **Hex viewer & byte edit**: a file that is not plausible text opens as an offset/hex/ASCII grid instead of showing mojibake or being refused. `ReadAt` loads one screenful, so opening a large blob costs one stat and one page; arrows move byte by byte, PgUp/PgDn page, Home/End jump, `e` edits the byte under the cursor (two hex digits, Enter) and `Esc` closes. A byte edit never writes directly: it becomes a binary `Change` with the exact `Orig` bytes, opens the existing agent diff review as old/new byte rows, and is applied atomically by the `Applier` — accept commits it, reject leaves the file and the grid untouched. Files over 64 MiB stay read-only.
- **ASCII picture preview**: png/jpg/jpeg/gif/bmp render as half-block art with the terminal's colour profile (graceful ANSI/ASCII fallback), GIFs animate, tall pictures scroll (wheel included), tabs are read-only, the watcher re-decodes changes.

### Developer Tools

- **Persistent built-in terminal** (`Alt+T`): ConPTY/PTY shell with ANSI colors, resize, paste, mouse forwarding and full-screen TUI support; `Ctrl+Click` on a printed `file:line` opens it (palette: "Terminal: Open Location at Cursor")
- **Run tasks** (`Ctrl+Alt+B`): a docked panel that runs a project task and streams its output — `[run]` entries from `.dmed.conf` first, then what the project markers suggest (`go test ./...`, `npm test`, `make`, `pytest`, …). Exit code and elapsed time in the header, a test run's passed/failed/skipped counts beside them, output ring in the body (`j`/`k`/`PgUp`/`g`/`G` move a cursor, the wheel scrolls), `r` repeats, `f` reruns only the failed tests (a plain `go test` is narrowed to `-run "^(TestA|TestB)$"`; any other command is refused with a status line rather than rewritten), `Ctrl+Alt+S` stops the whole process tree. A row with a `file:line` the project really has is underlined and `Enter` opens it — the run → read → jump loop without leaving the editor. The palette lists every task as `Run: <name>`, plus `Run: Rerun Failed Tests` while the last run has failures the command can be narrowed to; the docked shell keeps running while you edit.
- **LSP**: diagnostics in the gutter **and underlined in the line where they are** (a curly underline in the severity's colour, starting on its own once a file has been open for a moment — no keystroke needed), **hover** (`Ctrl+K`), **signature help** while typing `(` or `,` (the overload's parameter list on the bottom row), **find references** (`Shift+F12`), **document outline** (`Ctrl+Alt+O`; when the file type has no server, or its binary is not on PATH, the outline is a built-in Go/Markdown scan and says so), completion, go-to-definition (`F12`/`Ctrl+Click`), **rename** (`Ctrl+Alt+R`), **code actions** (`Ctrl+Alt+Q`), **format** (`Ctrl+Alt+L` — the language server lays the document out, or only the selection when there is one, `gofmt` via gopls, `prettier` via the TS server; the result lands in the buffer unsaved, `Ctrl+S` keeps it. `[editor] format_on_save = true` formats before every save, and the write waits for the formatter so the file on disk is the file you saw); `Alt+E`/`Alt+Shift+E` walk the diagnostics of the current file. Missing servers print their install hint; a server that crashes says how it exited and what it wrote on stderr, and **LSP: Server Log** in the palette shows that tail live.
- **Autocompletion** (`Ctrl+Space`, auto-trigger): buffer words + LSP for Go, Python, TS/JS, Rust, C/C++, Lua, Ruby, PHP, Zig, JSON, YAML, CSS, HTML
- **Problems panel** (`Ctrl+Alt+E`): every diagnostic of the open files plus the locations printed by the last failed task and its failing tests, in one list sorted by file and position — severity letter, `file:line:col`, message, source. `j`/`k`/`PgUp`/`g`/`G` move, `/` filters, `Enter` opens the row and records a jump-list entry; `Alt+E`/`Alt+Shift+E` stay the quick walk of the active file.
- **Debugger** (`Ctrl+Alt+D`): DAP-based — gutter breakpoints (`F4` or left-click, bookmarks on middle-click), run/continue (`F5`), steps (`F6`/`F7`/`Shift+F7`), stop (`Shift+F5`), **`Ctrl+Alt+A` to hand the stopped frame to the AI**; a threads/stack/variables/console panel that is fully mouse-driven with expression eval. Go/Delve, C/C++ (lldb-dap, CodeLLDB or GDB 14+) and PHP/Xdebug (own DBGp client) out of the box; any other adapter (debugpy, node/js-debug) via `[debug]` config.
- **Lua plugins**: keybindings, palette commands and events; hot-reload; built-in plugin store
- **`dmed doctor`**: one command that reports what this machine actually has — the terminal's colour and input capabilities (truecolor, Kitty protocol, win32 input records), every language server and debug adapter on PATH with the install line for a missing one, the config files in force, and whether the configured AI endpoint answers. The AI probe dials the same endpoint the chat would.
- **`dmed ssh [-p port] user@host`**: attach to a bare server — detect its OS/arch, upload a matching static binary if it is missing or stale, and open the remote editor in this terminal. The caller's `.dmed.conf`, key bindings, theme and AI settings travel with the session in an in-memory envelope; no config or API key is written on the remote host
- **Root-owned files**: `Ctrl+S` on a file you can read but not write tries passwordless sudo first, then a masked password prompt on the bottom row. The write runs through `dmed --elevated-write` under sudo: it re-checks the file is still the revision you opened (refusing a stale change), rewrites it in place to keep owner, mode and labels, and works over `dmed ssh` because the helper is the remote binary.
- **Localization** en/ru, switchable from the palette
- **Command palette** (`Ctrl+P`/`F2`) — everything above is reachable, searchable and documented there

### AI (second to the editor, wired to the same review gate)

- **Chat** (`Alt+A`): streaming conversation with project context; **inline rewrite** (`Alt+I`) rolls a selected region through a model, **ghost suggestions** (`Alt+G`) autocomplete inside the editor. Keep typing while the answer streams — Enter queues the message (up to 8), the next turn starts by itself when this one ends, and the header shows how many are waiting; `Esc` stops the turn and drops the queue
- **Works with zero setup**: on first launch the editor asks once where AI requests may go — local (Ollama), your own provider and key, or the keyless public demo (Pollinations). Nothing is sent anywhere until you answer; the choice is kept in `[ai] consent` and `Ctrl+P → AI: Data Boundary...` changes it later (a keyless fallback session marks itself in the chat header). The demo answers one request at a time per IP, so its first-token budget is 120 s and a `429 "still answering the previous request"` is waited out instead of failing the turn; `response_timeout` overrides the wait, `Esc` cancels it
- **Tools the model can call**: `READ`, `SEARCH` (regex), `LIST_DIR`, `GLOB`, `RUN`, `REPLACE`, `EDIT`, `TODO_*` (a visible plan), `ASK_USER` (the loop waits for your answer), `SWITCH_MODE`, `WEB_SEARCH` (opt-in DuckDuckGo) and `SUB_AGENT` (a delegated task whose diff waits in the same review panel). Read-only tools need no confirmation; every proposed change arrives as a diff to accept or reject. Before a chat proposal reaches that diff, dmed compiles it: the files are parsed and their packages type-checked by `go vet` through an overlay, so nothing is written — a compile error goes back to the model for one correction first, and the status row says so while it tries (`self_check = false` turns this off). If the last `[run]` task was a failed plain `go test`, the same overlay is used to rerun only the failed tests before the diff opens; a hand-written filter or any other command is left alone (`self_check_tests = false` turns this half off)
- **Plan mode**: the model gets read-only tools and has to ask you before it may edit anything
- **Background agents** (`Alt+L`): queue a refactoring task, watch progress, review the multi-file diff, cancel; **accept is committed to git, and `u` in the panel reverts it** — the undo refuses files you edited after the apply and lands as its own `agent: revert <hash>` commit
- **Provider presets** (wizard cycles with `←`/`→`): **Ollama** (local), **OpenAI**, **DeepSeek**, **Groq**, **Coarena**, **LM Studio**, **vLLM**, **Unsloth** or any OpenAI-compatible server; the model list is fetched live from the server as soon as the panel opens
- **First-time setup, three ways**: `dmed setup-ai` (CLI wizard), `Ctrl+P → AI: Preferences...` (test with `t`, save with `Ctrl+S`), or environment variables (`DMED_PROVIDER`, `DMED_API_KEY`, `DMED_MODEL`, `DMED_OLLAMA_URL`):

```sh
DMED_PROVIDER=DeepSeek DMED_API_KEY=sk-... DMED_MODEL=deepseek-chat dmed
```

## Install

One-liner (installs a prebuilt binary, no Go needed):

```sh
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmed/main/install.sh | sh
```

Every release ships ready binaries for **linux amd64/arm64, macOS amd64/arm64, FreeBSD, OpenBSD, NetBSD and Windows amd64**, plus packages: `.deb` (Debian/Ubuntu), `.rpm` (Fedora), `.pkg.tar.zst` (Arch), a Termux `.deb` and a Windows `.zip` — see the [Releases page](https://github.com/dedomorozoff/dmed/releases).

Package managers (sources and publishing steps in [packaging/](packaging/)):

```sh
# macOS / Linux — Homebrew (tap: dedomorozoff/homebrew-tap)
brew install dedomorozoff/tap/dmed

# Windows — Scoop (bucket: dedomorozoff/scoop-bucket)
scoop bucket add dedomorozoff https://github.com/dedomorozoff/scoop-bucket
scoop install dmed

# Windows — Winget (manifest in packaging/winget)
winget install --id dedomorozoff.dmed -e
```

Build from source:

```sh
git clone https://github.com/dedomorozoff/dmed.git && cd dmed && make build
```

Or with Go directly:

```sh
go install github.com/dedomorozoff/dmed@latest
```

> Requires Go **>= 1.26** to build; the one-liner installs to `~/.local/bin`
> (Linux/macOS/BSD) or `%LOCALAPPDATA%\dmed` (Windows) — add it to `PATH` if
> needed.

## Usage

```sh
dmed path/to/file.txt          # open file (creates if missing)
dmed dir/                      # open folder — shows project tree
dmed a.txt b.txt               # multiple files → tabs
dmed src/main.go:42:7          # open at a place a log or test row named
dmed ssh [-p port] user@host [dir] # attach a remote editor in this terminal
dmed setup-ai                  # AI provider setup wizard, writes ~/.dmed.conf
dmed doctor                    # terminal, LSP, DAP and AI support on this machine
dmed --dump-keys md            # the key cheat sheet the editor shows (md|roff|actions)
dmed --dump-tokens             # the syntax token names a [theme] rule may name
dmed --dump-palette            # the palette command titles a script passes to exec
dmed --exec "key ctrl+p; ..."  # drive the editor from a script and exit
dmed --exec --help             # the script language: steps, chords, examples
dmed --listen [host:port]      # keep one editor running, serve scripts over TCP
```

Open a file (`Ctrl+O` fuzzy finder or `Ctrl+T`), edit, `Ctrl+S` to save. `Ctrl+G` for git, `Alt+T` for the terminal, `Alt+A` for AI, `Ctrl+P` for everything else.

### Remote sessions

`dmed ssh [-p port] user@host [dir | files...]` needs `ssh` and `scp` on your PATH (use `-p` for a non-default SSH port; ssh-config aliases also work). It asks the host for `$HOME`, `uname -s` and `uname -m` in one call; an unsupported pair is refused with the raw answer rather than guessed at. If the matching binary is missing or its `-v` differs from yours, dmed downloads the latest GitHub release binary for that OS/arch (falling back to a CGO-free cross-build of the local source when the download is unavailable), uploads it to `~/.dmed/bin/dmed-<os>-<arch>`, and marks it executable. The editor then runs with `ssh -t` inside your current terminal — there is no second UI or local driver to learn.

Your already-resolved configuration, including the API key, `[keys]`, `[theme]`, LSP, MCP and `[run]` settings, is carried in `DMED_SESSION_CONFIG` as a checksummed in-memory envelope. On the remote it is applied after `.dmed.conf` and `DMED_*` overrides, so nothing secret is written to disk there (including on a config reload during the session). A malformed envelope is ignored as a whole. Endpoints such as `localhost` are interpreted on the remote host, as they would be for any process started there; Win32 input records are disabled for the remote session.

Saving a root-owned file over `dmed ssh` (for example `/etc/nginx/nginx.conf`) uses sudo on the remote host: `Ctrl+S` asks for the password in the editor when passwordless sudo is not configured, and the uploaded binary writes the file.

### Scripting the editor

`dmed --exec "<script>" [dir | files...]` runs the shipped editor in a
pseudo-terminal, presses what the script says and exits — the same program a
human opens, not a model of it. Steps are separated by `;` or newlines, a `#`
statement is a comment, and an argument may be quoted to hold a separator:

| Step | Does |
|------|------|
| `key ctrl+s` | press one chord (`ctrl+…`, `alt+letter`, arrows, Enter, Esc, F-keys) |
| `type "text"` | write literal text into the focused field or buffer |
| `exec "File: Save"` | run a palette command **by title**, closing any popup first |
| `wait-for "text"` | wait (up to 15 s) until the screen shows text |
| `screenshot file.txt` | save the visible frame, `-` prints it |
| `sleep 250ms` | wait, for a task the panel is streaming |
| `quit` | `Ctrl+Q`; a dirty buffer is closed, not saved |

```sh
dmed --exec 'wait-for "func main"; type "// reviewed"; exec "File: Save"; quit' main.go
```

A step that cannot be performed stops the script and prints the frame it was
looking at, because the following steps were written against a screen that
does not exist. A chord with no single terminal encoding — three modifiers, a
multi-key `alt+…`, an unknown name — is refused at parse time, before an
editor starts, rather than sent as a guess. `dmed --exec-file script.txt`
reads the same script from a file; `dmed --exec --help` prints the full
reference — steps, quoting rules, and the chord list generated from the key
table. The `exec` step matches the title the `Ctrl+P` palette shows in the
editor's UI language, not the action names `dmed --dump-keys actions` lists
for `[keys]`: `dmed --dump-palette` prints the accepted titles.

### Driving a live editor

`dmed --listen [host:port] [dir | files...]` keeps one editor running in a
pseudo-terminal and accepts one script per TCP connection. It binds loopback
(`127.0.0.1:0`, an ephemeral port) unless an address is given; the first line on
stdout is `dmed: listening on <addr>`, so a caller can find the port. A
non-loopback bind is allowed but warned about on stderr, because any script
that can drive the editor can read what is on screen.

Send a script and half-close the write side (EOF ends the request — no escaping
for semicolons or multi-line text). The reply is one status line followed by
the painted frame; a connection without a script is just a snapshot:

```
ok
<screen>
```

An invalid script answers `error: …` with the frame and leaves the editor
running for the next connection. Requests are served one at a time against the
same editor, so the next script can be chosen from the frame just received. A
`quit` step (or anything else that exits the editor) ends the listener too.
A local client in one line:

```sh
printf 'type "X"\nexec "File: Save"\n' | nc 127.0.0.1 43117
```

## Keybindings

`F1` in the editor lists these, and that list is generated from the binding
tables themselves — a chord is decided in one place, so a table below cannot
quietly disagree with the running editor. `dmed --dump-keys md` (or `roff`)
prints the same list for a document. The descriptions below stay hand-written
because they explain behaviour, not just keys.

### Navigation

| Keys | Action |
|------|--------|
| `Arrows`, `Home`/`End`, `PgUp`/`PgDn` | Cursor / line / page |
| `Ctrl+↑/↓` | Scroll without moving cursor |
| `Ctrl+L` | Go to line (`N`, `N:C`, or `+N`/`-N` relative) |
| `Ctrl+Alt+←` / `Ctrl+Alt+→` | Jump back / forward in the jump list (definition, search hit, go-to-line, debugger stop, last change; per pane, palette commands on terminals that collapse the chord) |
| `Ctrl+Shift+Backspace` | Go to where this file was last changed (per file; `Edit: Go to Last Change` where the chord collapses into `Ctrl+H`) |
| `Alt+←` / `Alt+→` | Switch tabs |
| `Alt+1..9` | Jump to tab N |
| `Ctrl+Tab` / Alt+backquote | Cycle this pane's tabs in most-recently-used order, one step per press, wrapping back through where the walk started (holding it walks the list; `View: Cycle Recent Tabs` where the chord is taken by the terminal) |

### Editing

| Keys | Action |
|------|--------|
| `Shift+Arrows` | Select text |
| `Ctrl+C` / `Ctrl+X` / `Ctrl+V` | Copy / cut / paste (`Ctrl+X` closes the tab when nothing is selected) |
| `Ctrl+Z` / `Ctrl+R` | Undo / redo |
| `Ctrl+Y` / `Ctrl+D` | Delete / duplicate line |
| `Ctrl+/` | Toggle comment |
| `Alt+Z` | Toggle word wrap |
| `Alt+B` | Toggle inline git blame |
| `Alt+↑` / `Alt+↓` | Move line up / down |
| `Alt+D` / `Alt+Click` | Multi-cursor (next word / at click), `Esc` exits |
| `Alt+C` / `Alt+O` | Fold / unfold the block around the cursor |
| `Ctrl+Shift+O` / `T` / `B` | Merge conflict: take ours / theirs / both under the cursor |
| `Ctrl+]` | Jump to the matching bracket or quote; from inside a pair, to its closer |
| `Ctrl+Shift+]` | Select the text inside the surrounding pair (delimiters excluded) |
| `Ctrl+U` / `Ctrl+Shift+U` | Uppercase / lowercase selection (or whole buffer) |
| `Alt+Shift+S` | Sort selected lines (blank lines last) |
| `Alt+Shift+T` | Trim trailing whitespace (whole file when nothing is selected) |
| `Ctrl+Alt+J` | Align selected lines to the deepest indent column in the block |
| `Ctrl+Alt+N` | Number selected lines `1.`, `2.`, … |
| `Ctrl+Space` | Autocomplete (word + LSP) |
| `Enter` / `Backspace` / `Delete` | Standard editing |

### Files & Tabs

| Keys | Action |
|------|--------|
| `Ctrl+S` | Save (untitled: Save As) |
| `Ctrl+T` | Open file by path |
| `Ctrl+O` / `F3` | Fuzzy file finder |
| `Ctrl+W` / `Ctrl+X` | Close tab (last quits; `Ctrl+X` cuts a selection instead) |

### Splits & Panels

| Keys | Action |
|------|--------|
| `Ctrl+\` / `F6` | Split vertical |
| `Ctrl+Alt+H` / `F7` | Split horizontal |
| `Ctrl+Alt+P` / `F8` | Focus other pane |
| `Ctrl+Alt+W` | Close pane |
| `Ctrl+B` / `F9` | Toggle project tree |
| `Ctrl+G` | Git panel |
| `Alt+T` | Terminal |
| `Ctrl+Alt+B` | Run a task (picker: `[run]` tasks and detected ones) |
| `Ctrl+Alt+S` | Stop the running task |
| `Alt+A` / `Alt+L` | AI chat / Agent panel |

The status bar icons (`▤` tree, `⎇` git, `✦` AI, `◉` debug, `❯` terminal) are clickable and show their shortcut on hover.

### Debug (`Ctrl+Alt+D` opens the panel)

| Keys | Action |
|------|--------|
| `F4` | Toggle breakpoint at cursor (left-click gutter; middle-click = bookmark) |
| `F5` | Run / continue / pause a running debuggee |
| `Shift+F5` | Stop session |
| `F6` / `F7` / `Shift+F7` | Step over / in / out (while the panel is open) |
| `Tab` (in panel) | Cycle threads / stack / variables / eval input |
| Click / wheel (in panel) | Select thread, frame or variable; `▸` expands |
| `Ctrl+Alt+A` | Ask AI about the stopped frame — locals, stack and source go to the chat as one prompt |

### LSP | Search | General

| Keys | Action |
|------|--------|
| `F12` / `Ctrl+Click` | Go to definition |
| `Ctrl+Alt+R` | Rename symbol (LSP, across files) |
| `Ctrl+Alt+Q` | Code actions (quick fixes, refactors) |
| `Ctrl+Alt+F` | Format document (LSP; buffer stays unsaved until `Ctrl+S`) |
| `Ctrl+F` / `F3` / `Shift+F3` | Find / next / previous match |
| `Ctrl+H` | Find & replace |
| `Ctrl+P` / `F2` | Command palette |
| `Alt+P` / `Ctrl+Shift+P` | Search everywhere (double `Shift` works where the terminal reports it) |
| `F1` / `Ctrl+E` | Help overlay |
| `Ctrl+Q` | Quit (a dirty buffer asks first) |
| `Ctrl+C` | Copy the selection (never quits) |

### Remapping

Every chord above is a name, so `.dmed.conf` can address the command instead of
the keystroke:

```ini
[keys]
file.save = ctrl+s, ctrl+1   # an action may answer to several chords
palette.open = f2            # the default Ctrl+P is freed by the move
debug.panel =                # empty value unbinds it
```

`dmed --dump-keys actions` lists the action names with the chords they ship with.
A value replaces the action's chords rather than adding to them, so dropping one
alias means not writing it, and two lines that name each other's chord are a swap
(`file.save = ctrl+k`, `lsp.hover = ctrl+s`). Copying the dumped defaults back is a
no-op: a chord the editor ships with two meanings — `F6` steps in the debug panel
and splits outside it — keeps both when either half restates it. A refused line —
an unknown action, a chord that cannot arrive as written, or a chord an action
outside the section still owns — is reported on the status bar rather than applied
in silence.
Esc, Enter, Tab, Backspace, Delete, the arrow and page keys, Home/End and `Ctrl+Q`
are protected and stay where they are: the escape hatch, the guaranteed exit and
the movement keys are what the rest of the editor is built around. A remap applies
to macro playback too, since a replay runs the same dispatch chain as a live key.

The panels are named as well, and the prefix is the panel: `find.next` is Enter in
the `Ctrl+F` prompt, `tree.open` is Enter in the file tree, `agent-review.accept`
is `y` in the diff review, `dap.grow` is `+` in the debug panel. They appear in the
same `--dump-keys actions` list, so there is one place to look for a name. A chord a
panel no longer answers is swallowed rather than typed — unbinding `finder.erase`
leaves Backspace doing nothing in the finder, not writing a backspace into the
query the way an unhandled key would. Each panel's own escape hatch and the `y`/`n`
a review is answered with are protected like the chords above.

## Configuration

`.dmed.conf` in your home directory (global) or project root (project wins), hot-reload on save.

```ini
[editor]
tab_width = 4
syntax_theme = monokai      # any chroma style name
line_numbers = true
word_wrap = false           # wrap long lines to pane width (Alt+Z toggles)
sticky_scroll = true        # pin enclosing block headers above the viewport (Alt+V toggles)
breadcrumbs = true          # the file and enclosing declarations, one row above the text
format_on_save = false      # run the language server's formatter before Ctrl+S writes the file
skipped_dirs = .git,node_modules,vendor

[ai]                        # everything below defaults sensibly; the wizard writes it
provider = Pollinations (free, no key)   # wizard presets: Ollama (local) | OpenAI | DeepSeek | Groq | Coarena | LM Studio (local) | vLLM (local) | Unsloth (local) | Custom
model =                      # empty = first model reported by the server
ollama_url = https://text.pollinations.ai   # base URL, no /v1 or /openai suffix (it is appended automatically)
api_key =
api_path =                   # endpoint prefix; /v1 by default, /openai for Pollinations (set by the wizard)
models_path =                # /v1/models by default, /models for Pollinations
context_max = 6000           # max runes sent as file context
temperature = 0              # tenths (7 => 0.7); 0 = provider default
tool_rounds = 0              # chat tool-loop cap; 0 = built-in (6)
response_timeout = 30        # seconds to wait for response headers (DMED_RESPONSE_TIMEOUT); the keyless tier defaults to 120
allow_run = ask              # always | never | ask — ask (default) confirms each shell command
restrict_to_root = true      # keeps READ/EDIT/REPLACE inside the project root
mode = act                   # act | plan — plan exposes read-only tools only
web_search = false           # true enables WEB_SEARCH (DuckDuckGo), budgeted per session
web_search_budget = 20
free_fallback = true         # keyless demo when nothing is configured and consent = demo (a CLOUD badge marks it)
consent =                    # local | own | demo — first-run boundary (asked once; DMED_AI_CONSENT overrides)
self_check = true            # compile a proposed Go change (go vet through an overlay) before its diff is shown
self_check_tests = true      # rerun the last failed plain go test against the same overlay, narrowed to failures
system_prompt =

[agent]                      # background agent tasks
system_prompt =
context_max = 262144
subagent_prompt =
subagent_rounds = 0

[ui]
tree_width = 25
chat_width_pct = 40
lang = en                    # en | ru

[plugins]
repo = dedomorozoff/dmed
dir = plugins
branch = main

[keys]                       # rebind a command by its action name (see Remapping)
# file.save = ctrl+s, ctrl+1
# debug.panel =

[theme]                      # colours over the chroma style (see Syntax colours)
# keyword = #ff79c6 bold
# comment = #6272a4 noitalic

[debug]                      # DAP debugger (Go/Delve by default)
mode = debug                 # launch mode passed to the adapter (debug/test/exec for Delve)
program =                    # package dir / executable; empty = active file dir
args =
build =                      # command run before launch (C/C++ auto-detects one)
adapter_cmd = dlv            # adapter binary (dlv, debugpy-adapter, lldb-dap, node, ...)
adapter_mode = reverse       # reverse (adapter dials us back) | stdio
launch_type = go
launch_request = launch      # launch | attach
launch_json =                # raw JSON merged into the launch body
```

Example — debug a Python module through debugpy (a stdio DAP adapter):

```ini
[debug]
adapter_cmd = debugpy-adapter
adapter_mode = stdio
launch_type = python
program = /path/to/app
launch_json = {"justMyCode": false}
```

The VS Code "JavaScript Debugger" (`ms-vscode.js-debug`, adapter script `src/dap.js`) is auto-detected for `.js/.ts` files from `~/.vscode*/extensions`, `~/.cursor/extensions` and `~/node_modules`; `DMED_JS_DEBUG` pins it explicitly. Attaching to `node --inspect-brk app.js`: `launch_request = attach`, `launch_json = {"port": 9229}`.

C and C++ need no adapter of their own in the config: `F5` on a `.c`/`.cpp` file picks the first one it finds — `lldb-dap`/`lldb-vscode` (on `PATH`, in LLVM's usual install directories, or inside a CodeLLDB VS Code extension) or GDB 14+ in its DAP mode (`gdb -q -i dap`, the usual MinGW setup); `DMED_CPP_DAP=/path/to/adapter` pins one. Since those debug a compiled program rather than the source, a build runs before the adapter starts: `cmake --build <dir>` when a configured CMake tree exists, `make` when there is a Makefile, otherwise a single-file `cc -g -O0`/`g++ -g -O0`. Its output goes to the debug console, and a failed build opens the panel on the compiler's first error. `build =` overrides the whole step with a shell command of your own, and `program =` still pins the binary:

```ini
[debug]
build = cmake -S . -B build && cmake --build build
```

### `.editorconfig`

A `.editorconfig` next to a file answers for that file, and wins over `[editor]`:

```ini
root = true

[*]
indent_style = space
indent_size = 2
tab_width = 2
trim_trailing_whitespace = true
insert_final_newline = false

[Makefile]
indent_style = tab
```

The nearest file wins, and inside it the last section that matches. `tab_width`
and `indent_size` default each other, so a space file with only a tab stop
indents to that stop and a tab file with only an indent size displays its tabs
that wide. `indent_style = space` makes Tab type spaces and Shift+Tab take them
back; the tab stop is what every column calculation uses, so wrapping, folds and
a click to a column follow the file too. `trim_trailing_whitespace` and
`insert_final_newline` are applied when the file is written — the trim is one
undo step, so `Ctrl+Z` after a save puts the spaces back — and to an agent's
proposal before it is reviewed, so the diff you approve is the file you get.
Patterns use the editorconfig glob (`* ? [seq] ** {a,b} {1..9}`); one with no
`/` matches the basename. `end_of_line`, `charset` and `max_line_length` are
left alone: dmed writes the endings and the encoding a file already uses, and
wrapping is a display property of the pane.

### Syntax colours

`[editor] syntax_theme` picks a whole chroma style; `[theme]` changes one token at a
time and wins over it:

```ini
[theme]
keyword = #ff79c6
generic.strong = nobold          # un-bolds what the style bolded
comment = #6272a4 italic bg=#101014
literal.string =                 # empty switches the rule off, the line stays
```

The grammar is chroma's own: a `#rrggbb`, `bg:#rrggbb` (`bg:` alone clears the
background), and `bold`/`nobold`, `italic`/`noitalic`, `underline`/`nounderline`. A
short hex is padded, so `#f00` is red. `dmed --dump-tokens` lists the names, which
are read in any spelling you have met — `KeywordConstant`, `keyword.constant`,
`keyword_constant`. A `nobold` here outvotes the bold a style inherited, because the
rule is laid over the resolved answer rather than into the table it came from.
Names that style an HTML or SVG wrapper (`Background`, `LineNumbersTable`, `Pre…`)
are refused with the reason, and the count of refused lines is on the status bar —
a colour that silently did nothing reads as a bug in the palette.

Palette → **Theme: Syntax Colours…** is the same thing with a preview: ←/→ walk the
bundled styles, the token and the style entry are typed, and the sample under the
rows is painted from what the rows say, so nothing is written until `Ctrl+S`.
`Esc` leaves the file untouched, and saving the config from an editor changes the
colours without a restart — the caches hold token *kinds*, so no buffer is
re-tokenized to recolour it.

## Documentation

- [Plugins (Lua)](docs/PLUGINS.md) — write keybindings, palette commands, events
- [Autocompletion & LSP](docs/AUTOCOMPLETION.md) — completion popup + language servers
- [M4 Agents](docs/M4-AGENTS.md) — background agent tasks, queue, diff-review apply
- [ROADMAP.md](ROADMAP.md) — design notes: why each feature is built the way it is
- [docs/RELEASE-v0.10.0.md](docs/RELEASE-v0.10.0.md) — the latest release notes

## Known Limitations

Worth knowing before you file a bug:

- **Keybindings are checked in a real terminal, and the harness covers the rest.** `make tui` presses chords into the built binary and reads the painted frame back, F-keys included; what a pty cannot carry — `Alt+…` and `Ctrl+Alt+…` chords, and the look of a theme — is verified by hand (Windows Terminal / mintty). dmed keeps a Windows-native binary, not a cygwin one — msys/pty follow the usual windows caveats.
- **The public demo (Pollinations) is a choice, not a surprise.** A fresh install asks before sending anything: pick **Local (Ollama)** to keep every request on the machine, or **My own provider and key** to configure OpenAI/DeepSeek/Groq/LM Studio/etc. The choice lives in `[ai] consent` and can be revisited with `Ctrl+P → AI: Data Boundary...`. The free tier is rate-limited (roughly one request per 15 s).
- **`web_search` is off by default** — it is the only tool that reaches outside the workspace; enable it deliberately and watch the budget.
- **Small local models pick tools worse as the list grows.** Trim the surface with `tools_enabled` (whitelist) or `tools_disabled` (blacklist); the names accept common aliases (`read_file`, `grep`, `run_command`, `write_file`, `edit_file`).
- **The TUI is tested in a real pty, not every flow is.** `tests/tui` spawns the built binary in a pseudo-terminal, types, saves and asserts on frames and files (CI runs it on Linux and Windows); the parts a pty cannot express stay manual. The core (buffer, rope, applier, providers, git, debug clients) is unit-tested. The real-interpreter debug tests (`TestRealXdebugSession`, real Delve) skip when the engine is absent and generate their own scripts in `t.TempDir()`.

## Architecture

```
internal/buffer/     pure text buffer + undo/redo (no TUI deps)
internal/rope/       persistent line-rope backing the buffer (O(1) undo)
internal/editor/     Bubbletea model: keys, tabs, splits, rendering
internal/agent/      background agents: queue, runner, atomic applier, git commit
internal/ai/         provider interface: Ollama + OpenAI-compatible (streaming)
internal/config/     INI parser, hot-reload, defaults, env overrides, session envelope
internal/sshcmd/     dmed ssh: remote platform detection, static binary upload, attach
internal/lsp/        JSON-RPC 2.0 LSP client (diagnostics, def, rename, actions, format)
internal/outline/    language-server-free outline scan (Go, Markdown)
internal/doctor/     the `dmed doctor` report (testable probes, text output)
internal/dap/        DAP client (framing, stdio/reverse launchers)
internal/dbgp/       DBGp client for Xdebug (PHP): NUL-framed XML protocol
internal/sqlitedb/   TUI-free SQLite data layer (modernc.org/sqlite, pure Go)
internal/tableview/  TUI-free paged CSV/TSV/JSONL/Parquet reader
internal/parquetview/ TUI-free Parquet page reader (pure-Go parquet-go)
internal/hexview/    TUI-free ReadAt window behind the binary hex viewer
internal/imgprev/    TUI-free ASCII terminal preview of images
internal/plugin/     Lua plugin framework (gopher-lua)
internal/bundled/    embedded official plugins for the plugin store
internal/i18n/       en/ru localization catalogs
internal/syntax/     Chroma-based highlighting (streamed)
internal/vcs/        pure-Go git operations (go-git)
internal/watcher/    fsnotify file watcher
internal/events/     internal event bus
internal/todo/       the model's task checklist
internal/ask/        questions the model asks the user
internal/websearch/  opt-in DuckDuckGo search for WEB_SEARCH
internal/session/    save/restore of open files across restarts
internal/terminal/   persistent built-in terminal (ConPTY/PTY + ANSI)
internal/ptyterm/    low-level pty plumbing behind the terminal
internal/keyseq/     binding name -> the bytes a terminal sends for it
internal/openpath/   the file[:line[:col]] argument form, one parse
internal/execscript/ --exec/--listen scripts: parser, pty driver, screenshots
internal/mcp/        MCP client (stdio JSON-RPC) for external tool servers
internal/run/        project tasks: detect, stream, stop, file:line parsing
internal/debug/      panic-capture reporting for background goroutines
main.go              CLI entry point
```

## License

BSD 3-Clause. See [LICENSE](LICENSE).
