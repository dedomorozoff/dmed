# dmed v0.12.0

A release about opening the right thing faster and reading more kinds of data
where it lives. `dmed` with no arguments now drops you into the current project
with the file tree focused; structured logs, Parquet files, and binary blobs
get real viewers; and the editor costs less to keep on screen while you type.

## Added

- **A structured log viewer for JSONL and journald.** `journalctl -o json`
  streams into a read-only panel with level/source/message columns, a filter,
  follow mode, and the same bounded ring as the run dock. Plain `-o short`
  output falls back to readable rows instead of being rejected, and JSONL
  parsing is shared with the table viewer.
- **Parquet in the table grid.** `.parquet` files open through the same paged
  columns/cells view as CSV/TSV/JSONL, so large columnar dumps are browsed
  without a separate tool.
- **Hex view byte editing through review.** `e` edits a byte in the hex grid,
  but the change is enqueued as a reviewed binary diff and applied atomically
  through the agent applier — the grid never writes the file directly.
- **`dmed ssh user@host`.** Detects the remote platform, uploads a matching
  `dmed` binary when needed, and attaches over SSH with the session config
  carried in memory instead of written remotely.
- **Self-check can rerun the last failed Go test.** Before diff review, a
  proposed Go change can be checked against the last failed `go test` over the
  same overlay, so a fix is measured against the failure it was meant to fix.

## Fixed

- **No-arg and folder launches land in the project tree.** `dmed` with no file
  opens the current directory as a project; opening a directory (or no file)
  focuses the tree so a file can be picked from the keyboard immediately.
  `Ctrl+B`/`F9` focuses a visible tree before hiding it; `Esc`/`Tab` returns to
  the editor.
- **Sidebars stay visible in special viewers.** Hex, SQLite, table, log, and
  diff views now compose with the left rail and chat rail and use the editor
  area width, so panels no longer disappear while those views are open.
- **Tab hit-testing and close affordance.** Hidden placeholder tabs no longer
  shift mouse hit-testing, the sole untitled tab is not hidden, and hovering a
  tab shows a close `×` target.
- **Large-buffer typing/render cost.** Fold ranges are cached by buffer change
  counter (empty results included) instead of re-scanning on every frame, and
  syntax highlighting no longer clears on every keystroke for newline-terminated
  files.
- **Windows/self-check reliability.** The self-check test rerun path works on
  Windows, and AI tests are unblocked under the first-run consent flow.

## Install

One-line install:

```sh
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmed/main/install.sh | sh
```

Prebuilt binaries are attached to this release (Linux, macOS, Windows, FreeBSD, OpenBSD, NetBSD; amd64/arm64). Packages: `.deb`, `.rpm`, Arch Linux, Homebrew, Scoop.
