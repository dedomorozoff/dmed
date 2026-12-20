# Journald and Structured-Log Viewer

**Goal:** one read-only streaming viewer for `journalctl -o json` and JSONL files,
with level/field/substring filters, follow mode and the run dock's bounded ring.

**Spec:** `ROADMAP.md`, “journald and structured-log viewer”.
**Status:** implemented 2026-12-19.

## Architecture as built

- `internal/logview` is TUI-free. `Parse` sends JSON objects through
  `tableview.DecodeJSONObject` — the same decoder the table viewer uses — and
  falls back to the `journalctl -o short` shape. A line that is neither stays a
  raw row; nothing is guessed from the painted text.
- `Session` reads a file or a fixed-argv `journalctl -o json [--no-pager] [-f]`
  process. The command is executed directly rather than through `internal/run`:
  the argv has no user input, stderr is discarded so a diagnostic cannot become
  a log row, and `Stop` kills that one process. `internal/run` still owns the
  *bounds*: `logview` uses its exported `RingLines`, `RingBytes` and
  `MaxLineBytes` aliases, so the two panels cannot drift apart.
- The ring keeps 2000 records / 1 MiB, reports drops, and answers snapshots for
  a `Filter`. A filter rebuilds only the visible answer; history is never
  discarded. `LevelAny` is zero, so a zero-value `Filter` matches every row;
  journald `PRIORITY=0..7` maps to `LevelEmergency..LevelDebug`.
- `Updates` is a one-slot wake, `Done` closes at completion or stop. A file's
  unterminated tail is rewound in follow mode (no duplicated half-record), a
  truncated/rotated file restarts from zero, and an over-long line is clipped
  rather than ending the stream.
- `internal/editor/log_view.go` is a full-screen read-only panel. Each wake
  carries the generation of the source that armed it; a stale wake is dropped.
  Its input row is a separate pane (`log-input`), so typed filter text goes to
  the field instead of the buffer. `Esc` closes, `f` restarts the source with
  follow toggled, `r` reloads, `o` opens a path, `/` and `=` edit filters, `l`
  cycles the severity ceiling, `x` clears filters and `d` shows the raw line.
- Palette: **Log: Open File…**, **Log: Follow Journal**, **Log: Journal
  Snapshot**. en/ru titles and the viewer's rows live in `internal/i18n`.

## Work completed

- [x] One JSONL parser shared with the table viewer; `-o short` and raw fallback
  with a `Backend` label saying which shape arrived.
- [x] Level, field (`key=value`, comma separated) and case-insensitive substring
  filters over parsed fields and raw text.
- [x] Bounded ring with a drop count and a fresh filtered snapshot.
- [x] Follow mode for both journal and file sources; safe stop and rearm.
- [x] Editor panel, pane commands, palette commands, localization and docs.
- [x] Unit coverage: `internal/logview` (parse, filters, ring, follow, short
  backend, long lines) and `internal/editor/log_view_test.go` (open through the
  palette, each filter, keyboard ownership, stale wake, close).

## Verification

`make build && make vet && make test`, plus the targeted packages
`go test ./internal/logview ./internal/tableview ./internal/editor -count=1`.
`make tui` remains the slower frame-level check for the editor as a whole.
