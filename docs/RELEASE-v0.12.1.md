# dmed v0.12.1

A maintenance release that makes remote sessions and full-screen viewers behave
the way their tabs promise. `dmed ssh` now takes a custom port, reports what it
is doing, and installs the matching release binary for the remote machine;
viewer files keep real tabs that remember which viewer they belong to; and an
unreadable file says why it could not be opened instead of calling it binary.

## Added

- **`dmed ssh [-p port] user@host`.** Non-default SSH ports work (`-p 2222` and
  `-p2222`), with numeric range validation and no shell interpolation of the
  port. Connection progress and `ssh`/`scp` stderr stream to the terminal, so a
  hang, a prompt or an auth failure is visible instead of a silent wait.
- **`dmed ssh` installs the latest GitHub release binary.** When the remote
  platform has no matching binary, dmed downloads the release asset for the
  detected OS/arch through `update.Latest` (the same endpoint and asset naming
  as `dmed update`) and uploads it to `~/.dmed/bin/dmed-<os>-<arch>`; a
  `CGO_ENABLED=0` cross-build of the local source is the fallback when the
  download is unavailable. A local `dev` build accepts an already-installed
  released binary on the remote host.
- **Table cell, row insert and row delete edits through diff review.** `Enter`
  edits the cursor cell in CSV/TSV/JSONL/Parquet grids, `Ctrl+N` appends a row,
  and `Ctrl+D` removes one; every edit becomes an ordinary reviewed `agent.Change`
  applied atomically, never a direct write.
- **Coarena provider preset** in the AI settings, alongside the existing
  OpenAI-compatible presets.

## Fixed

- **Viewer files keep their tabs across focus changes.** Hex, table, SQLite and
  log tabs record which viewer painted them, so returning to a tab reopens the
  *same* viewer: a `.jsonl` opened as a log stays a log, not a table. Reopening
  a log tab returns the session's wake command so streaming resumes; switching
  tabs, splits and pane focus all route that command through the model. The git
  side-by-side diff stays an overlay tied to the git panel's selection.
- **Unreadable files report the real error.** A permission-denied YAML or config
  file used to be mistaken for a binary and answered "binary file not
  supported"; `plausibleText` now returns the underlying error so the status bar
  shows `open failed: permission denied` and no empty tab is created.
- **Windows `scp` upload.** The remote path is passed unquoted, because Windows
  `scp.exe` treats single quotes as literal filename characters.
- **`Ctrl+B` from full-screen viewers** focuses the project tree instead of
  letting the viewer keep consuming arrow keys.
- **Pollinations default endpoint.** The default keyless provider now uses the
  Classic text endpoint, fixing chat requests that were answered with a model
  error by the new text gateway.

## Install

One-line install:

```sh
curl -fsSL https://raw.githubusercontent.com/dedomorozoff/dmed/main/install.sh | sh
```

Prebuilt binaries are attached to this release (Linux, macOS, Windows, FreeBSD, OpenBSD, NetBSD; amd64/arm64). Packages: `.deb`, `.rpm`, Arch Linux, Homebrew, Scoop.

**Full changelog**: https://github.com/dedomorozoff/dmed/compare/v0.12.0...v0.12.1
