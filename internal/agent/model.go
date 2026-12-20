// Package agent implements background AI tasks that produce a series of
// changes. Following the project rule, agents never write to buffers
// directly: they emit Changes which pass through diff-review and an
// atomic apply step somewhere else.
package agent

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"dmed/internal/ai"
)

// Status is the lifecycle state of a Task.
type Status string

const (
	StatusQueued    Status = "queued"    // waiting in the queue
	StatusRunning   Status = "running"   // agent goroutine executing
	StatusReview    Status = "review"    // changes produced, awaiting human review
	StatusApplied   Status = "applied"   // series applied atomically to buffers
	StatusDone      Status = "done"      // finished successfully
	StatusFailed    Status = "failed"    // errored during execution
	StatusCancelled Status = "cancelled" // aborted by the user
)

// Change is one proposed edit from an agent. It carries the original and
// proposed file content so a diff/preview can be rendered, and an optional
// context marker used to validate the patch still applies.
type Change struct {
	Path string // file path relative to the task/target
	Orig string // original content
	New  string // proposed content
	// Binary marks content that is not UTF-8 text (a byte edited in the hex
	// grid). The diff review renders it as byte rows instead of splitting it
	// into lines, the Applier compares its bytes exactly rather than with the
	// text path's whitespace tolerance, and the task store carries it
	// base64-encoded: encoding/json would otherwise replace every invalid
	// UTF-8 byte of a blob with U+FFFD.
	Binary bool
}

// MarshalJSON keeps a binary change's bytes intact on their way to
// .dmed_agent.json. A text change keeps the historical field names so a store
// written before Binary existed still loads.
func (c Change) MarshalJSON() ([]byte, error) {
	if c.Binary {
		return json.Marshal(struct {
			Path    string
			Binary  bool
			OrigB64 string
			NewB64  string
		}{
			Path:    c.Path,
			Binary:  true,
			OrigB64: base64.StdEncoding.EncodeToString([]byte(c.Orig)),
			NewB64:  base64.StdEncoding.EncodeToString([]byte(c.New)),
		})
	}
	return json.Marshal(struct {
		Path string
		Orig string
		New  string
	}{c.Path, c.Orig, c.New})
}

// UnmarshalJSON reads either shape back.
func (c *Change) UnmarshalJSON(data []byte) error {
	var raw struct {
		Path    string
		Orig    string
		New     string
		Binary  bool
		OrigB64 string
		NewB64  string
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Path = raw.Path
	c.Binary = raw.Binary
	if !raw.Binary {
		c.Orig, c.New = raw.Orig, raw.New
		return nil
	}
	orig, err := base64.StdEncoding.DecodeString(raw.OrigB64)
	if err != nil {
		return fmt.Errorf("change %s: orig base64: %w", raw.Path, err)
	}
	next, err := base64.StdEncoding.DecodeString(raw.NewB64)
	if err != nil {
		return fmt.Errorf("change %s: new base64: %w", raw.Path, err)
	}
	c.Orig, c.New = string(orig), string(next)
	return nil
}

// TaskKind distinguishes how a task is executed: the built-in agent (a single
// prompt answered with file blocks) or a sub-agent delegated by the chat, which
// runs its own tool loop. The queue stays a plain queue; the worker dispatches.
type TaskKind string

const (
	// KindAgent is the default background task (M4).
	KindAgent TaskKind = ""
	// KindSubagent is a task the chat delegated with SUB_AGENT. It is reviewed
	// exactly like any other agent task, so delegation cannot bypass the
	// diff-review rule.
	KindSubagent TaskKind = "sub"
)

// Task is a single background agent assignment.
type Task struct {
	ID       string
	Prompt   string
	Kind     TaskKind
	Status   Status
	Parent   string  // chat thread or tool call that delegated the task (KindSubagent)
	Progress float32 // 0..1; >0 only while running/streaming
	Changes  []Change
	// Usage is what the model reported for this task; empty means the
	// server measured nothing, which is not the same as zero.
	Usage   ai.Usage
	Error   string
	Created time.Time
	Updated time.Time
}

// IsFinished reports whether the task reached a terminal state.
func (t Task) IsFinished() bool {
	switch t.Status {
	case StatusDone, StatusFailed, StatusCancelled:
		return true
	}
	return false
}

// Terminal reports whether no further work will occur (finished or applied).
func (t Task) Terminal() bool {
	return t.IsFinished() || t.Status == StatusApplied
}

// clone returns a deep-enough copy for handing a task to a caller: the
// Changes slice is reallocated so the caller can never reach into the
// queue's own storage. This is what lets Queue hand out values instead of
// pointers while a runner goroutine keeps mutating tasks in the background.
func (t Task) clone() Task {
	out := t
	if t.Changes != nil {
		out.Changes = make([]Change, len(t.Changes))
		copy(out.Changes, t.Changes)
	}
	return out
}
