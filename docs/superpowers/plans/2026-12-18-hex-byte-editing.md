# Hex Byte Editing Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a byte edit in the hex viewer become an `agent.Change`, open the existing agent diff review, and apply only through the atomic `agent.Applier` — never as a second write path.

**Architecture:** The hex pane gains a small edit mode (`e` to start/toggle, `x` to cancel) for the byte under the cursor. Completing it reads the file, builds one `agent.Change` whose `Orig` is the exact disk bytes and whose `New` differs in one byte, then enqueues it through the agent queue with `SetChanges` so the existing review/accept flow runs. Binary changes carry a `Binary` flag, and the agent review renders them as old/new byte rows instead of a text line diff.

**Tech Stack:** Go 1.26, standard library plus existing `internal/agent`, `internal/vcs`, `internal/editor` patterns; no new dependency.

**Spec:** `ROADMAP.md`, “Byte editing in the hex grid”.

## Global Constraints

- A hex byte edit must become an `agent.Change` with its `Orig`; it may not call `Applier` or write the file directly.
- `Change.Orig` must be the exact bytes on disk before the edit; `Change.New` is the same bytes with the chosen offset replaced.
- No `.editorconfig` whitespace policy may be applied to a binary `Change`; the policy belongs to text file edits.
- The edit must pass through the same queue → `StatusReview` → diff review → accept → `Applier.Apply` path as every other agent change.
- The hex view stays read-only until a change is accepted; rejecting or cancelling leaves the file and the hex view untouched.
- Binary review must not run `vcs.SideBySide` over raw binary strings; it must show byte-level old/new rows.
- Every new pane command must be declared in `panemap.go`, never as a literal chord in `handleHex`.

## Review Focus

- **Wrong byte offset:** the edit must use the cursor's absolute byte offset (`hexOff + row*perRow + col`), not a row/column pair from the rendered grid.
- **Incomplete hex input:** fewer or more than two hex digits must not enqueue a change.
- **Stale file:** if the file changed between snapshot and review, `Applier.Validate` must reject the whole task; the hex view must not silently apply a stale byte.
- **Reject:** rejecting the review must leave the file unchanged and the hex view open on the original bytes.
- **Binary rendering:** the review rows must name the offset and the old/new byte values, not split the binary into fake text lines.

---

### Task 1: Mark a change as binary

**Files:**
- Modify: `internal/agent/model.go`
- Test: `internal/agent/change_test.go`

**Interfaces:**
- Consumes: `Change{Path, Orig, New}`.
- Produces: `Change.Binary bool` — true for content that is not UTF-8 text and must not be diffed as lines.

- [x] **Step 1: Write a failing test that a binary change keeps its bytes and sets `Binary`**
  - Build a `Change` from two `[]byte` values containing `0x00` and `0xff`, set `Binary: true`, and assert the round-trip through `agent.Task`/`SetChanges` keeps the exact bytes and the flag.
- [x] **Step 2: Run `go test ./internal/agent -run TestChangeBinary -v` and confirm failure**
- [x] **Step 3: Add the `Binary bool` field to `Change`**
- [x] **Step 4: Run the package tests until green**

### Task 2: Binary change rows for the agent review

**Files:**
- Create: `internal/editor/binarydiff.go`
- Modify: `internal/editor/agent_panel.go` (`loadAgentChange`)
- Test: `internal/editor/binarydiff_test.go`

**Interfaces:**
- Consumes: `agent.Change` with `Binary == true`; `vcs.DiffRow`, `vcs.DiffModified`.
- Produces: `func binaryChangeRows(c agent.Change) (left, right []string, rows []vcs.DiffRow)`.

- [x] **Step 1: Write failing tests for a one-byte change and a two-byte change**
  - For each, assert the rows name the changed offsets and old/new byte values.
  - Assert the row type is `vcs.DiffModified`.
- [x] **Step 2: Run `go test ./internal/editor -run TestBinaryChangeRows -v` and confirm failure**
- [x] **Step 3: Implement `binaryChangeRows`**
  - Compare `c.Orig` and `c.New` byte by byte; emit one row per changed offset, grouping is not required.
- [x] **Step 4: Wire `loadAgentChange` to use it when `c.Binary` is true**
- [x] **Step 5: Run the editor tests until green**

### Task 3: Hex byte edit mode and Change construction

**Files:**
- Modify: `internal/editor/hex_view.go`
- Modify: `internal/editor/panemap.go`
- Modify: `internal/i18n/i18n.go`
- Test: `internal/editor/hex_edit_test.go`

**Interfaces:**
- Consumes: the hex cursor offset computation, `m.agentQueue`/`SetChanges`, `m.startAgentReview`, `m.relPath`.
- Produces:
  - `hexEditMode bool`, `hexEditDigits string` on `Model`.
  - `func (m *Model) beginHexEdit()`
  - `func (m *Model) hexEditHexDigit(s string)`
  - `func (m *Model) hexEditCommit() (agent.Task, bool)`
  - `func (m *Model) cancelHexEdit()`
  - `func hexByteChange(path string, offset int64, value byte) (agent.Change, error)`
  - pane commands `hex.edit` (chord `e`) and `hex.edit.cancel` (chord `x`).

- [x] **Step 1: Write failing tests for the interaction and Change construction**
  - `e` starts edit mode; hex digits fill exactly two; `x` cancels.
  - Commit requires exactly two hex digits; a short input enqueues nothing.
  - Commit with exactly two digits enqueues a task whose first change has the exact disk bytes as `Orig`, one byte changed at `offset`, and `Binary: true`.
- [x] **Step 2: Run `go test ./internal/editor -run TestHexByteEdit -v` and confirm failure**
- [x] **Step 3: Add the model state and handlers, declare the two pane commands, and consume hex digit keys while edit mode is active**
- [x] **Step 4: Add i18n strings for the edit mode**
- [x] **Step 5: Run the editor tests until green**

### Task 4: Refresh and documentation

**Files:**
- Modify: `internal/editor/hex_view.go` (refresh after accept)
- Modify: `README.md`, `ROADMAP.md`, `AGENTS.md`
- Test: `internal/editor/hex_edit_refresh_test.go`

**Interfaces:**
- Consumes: the task created in Task 3.

- [x] **Step 1: Write a failing test that accepting a hex edit reloads the hex view for that path and shows the new byte, while rejecting leaves it unchanged**
- [x] **Step 2: Run the targeted test and confirm failure**
- [x] **Step 3: Implement the refresh (reopen the hex view for the changed path, preserving its cursor offset)**
- [x] **Step 4: Update the hex keys hint and docs; mark the ROADMAP item done**
- [x] **Step 5: Run `git diff --check`, `make build`, `make vet`, `make test`, `make tui`**

## Self-Review

- Every ROADMAP sentence is covered: edit becomes a `Change`; `Orig` is exact; apply is atomic via `Applier`; review is the existing diff view; the hex grid gains the edit interaction.
- The change is not applied on reject or cancel; it is only enqueued for review.
- Binary review does not fall back to line splitting.
- The pane command migration is respected: `e` and `x` are declared, not literals in the handler.
