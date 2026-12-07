package vcs

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/diff"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	httptransport "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/sergi/go-diff/diffmatchpatch"
)

// DiffType indicates the Git change status of a line in the buffer.
type DiffType int

const (
	DiffNone DiffType = iota
	DiffAdded
	DiffModified
	DiffDeleted
)

// Hunk represents a contiguous range of changed lines.
type Hunk struct {
	StartLine int
	EndLine   int
	Type      DiffType
}

// FileDiff contains line-by-line diff statuses and hunk ranges.
type FileDiff struct {
	Lines []DiffType
	Hunks []Hunk
}

// Repo wraps a Git repository and provides VCS queries and operations.
type Repo struct {
	Root string
	r    *git.Repository
}

// cleanAbs canonicalizes an absolute path against the filesystem: symlinks
// resolved, and what bites the GitHub Windows runners too — 8.3 short names
// (a %TEMP% like C:\Users\RUNNER~1\AppData\Local\Temp). go-git exposes the
// worktree root in its resolved (long) form, so a relative path computed
// between that and a short-form caller path grows a tower of ".." hops —
// and the worktree filesystem rejects paths containing ".." outright. The
// final component may not exist yet (a file about to be created): only the
// directory part is evaluated in that case.
func cleanAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if long, err := filepath.EvalSymlinks(abs); err == nil {
		return long
	}
	dir, base := filepath.Split(abs)
	if long, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
		return filepath.Join(long, base)
	}
	return abs
}

// relTo computes the worktree-relative form of path: it canonicalizes the
// caller's spelling first, so both sides of Rel are the same directory
// spelled the same way.
func (repo *Repo) relTo(path string) (string, error) {
	rel, err := filepath.Rel(repo.Root, cleanAbs(path))
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}

// Open finds and opens the Git repository containing path.
func Open(path string) (*Repo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}

	r, err := git.PlainOpenWithOptions(abs, &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return nil, err
	}

	wt, err := r.Worktree()
	if err != nil {
		return nil, err
	}

	return &Repo{
		Root: wt.Filesystem.Root(),
		r:    r,
	}, nil
}

// Init creates a new Git repository at path with a real "main" branch and
// returns it. The repository starts with an empty initial commit on main, so
// the branch exists immediately and files show up as untracked.
func Init(path string) (*Repo, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if fi, serr := os.Stat(abs); serr == nil && !fi.IsDir() {
		abs = filepath.Dir(abs)
	}
	r, err := git.PlainInitWithOptions(abs, &git.PlainInitOptions{
		InitOptions: git.InitOptions{
			DefaultBranch: plumbing.NewBranchReferenceName("main"),
		},
	})
	if err != nil {
		return nil, err
	}
	wt, err := r.Worktree()
	if err != nil {
		return nil, err
	}
	rp := &Repo{Root: wt.Filesystem.Root(), r: r}
	if err := rp.commitInitial(); err != nil {
		return nil, err
	}
	return rp, nil
}

// commitInitial makes an empty initial commit on the current branch so the
// branch becomes real and cannot be lost by later branch operations. It is
// used by Init and by CreateBranch on unborn repositories.
func (repo *Repo) commitInitial() error {
	wt, err := repo.r.Worktree()
	if err != nil {
		return err
	}
	_, err = wt.Commit("initial commit", &git.CommitOptions{
		Author:            &object.Signature{Name: "dmed", Email: "dmed@local", When: time.Now()},
		AllowEmptyCommits: true,
	})
	return err
}

// Branch returns the current branch name or short SHA.
func (repo *Repo) Branch() string {
	head, err := repo.r.Head()
	if err != nil {
		// Unborn branch (fresh repo with no commits yet): read the symbolic
		// HEAD target so the panel can show e.g. "main".
		if ref, rerr := repo.r.Reference(plumbing.HEAD, false); rerr == nil && ref.Type() == plumbing.SymbolicReference && ref.Target().IsBranch() {
			return ref.Target().Short()
		}
		return ""
	}
	if head.Name().IsBranch() {
		return head.Name().Short()
	}
	h := head.Hash().String()
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// Branches returns the sorted list of all local branch names, including the
// current one (which the panel marks separately). Keeping the current branch
// in the list lets the user navigate to it and always have something to move
// between, even with only a couple of branches.
func (repo *Repo) Branches() ([]string, error) {
	iter, err := repo.r.Branches()
	if err != nil {
		return nil, err
	}
	var names []string
	_ = iter.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().Short()
		if name != "HEAD" {
			names = append(names, name)
		}
		return nil
	})
	sort.Strings(names)
	return names, nil
}

// CreateBranch creates a new branch at the current HEAD and checks it out.
func (repo *Repo) CreateBranch(name string) error {
	head, err := repo.r.Head()
	if err == plumbing.ErrReferenceNotFound {
		// Unborn HEAD (repository with no commits yet, e.g. an externally
		// `git init`-ed folder). Repointing the symbolic reference would make
		// the current branch disappear, so materialize it with an initial
		// empty commit first: both branches then exist and can be switched
		// between.
		if _, rerr := repo.r.Reference(plumbing.NewBranchReferenceName(name), false); rerr == nil {
			return fmt.Errorf("branch already exists: %s", name)
		}
		if err := repo.commitInitial(); err != nil {
			return err
		}
		head, err = repo.r.Head()
		if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if _, err := repo.r.Reference(plumbing.NewBranchReferenceName(name), false); err == nil {
		return fmt.Errorf("branch already exists: %s", name)
	}
	wt, err := repo.r.Worktree()
	if err != nil {
		return err
	}
	return wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(name),
		Create: true,
		Hash:   head.Hash(),
	})
}

// SwitchBranch checks out an existing branch.
func (repo *Repo) SwitchBranch(name string) error {
	wt, err := repo.r.Worktree()
	if err != nil {
		return err
	}
	return wt.Checkout(&git.CheckoutOptions{
		Branch: plumbing.NewBranchReferenceName(name),
	})
}

// remote returns the default remote ("origin") when one is configured.
func (repo *Repo) remote() (*config.RemoteConfig, error) {
	remotes, err := repo.r.Remotes()
	if err != nil {
		return nil, err
	}
	for _, rm := range remotes {
		if rm.Config().Name == "origin" {
			return rm.Config(), nil
		}
	}
	return nil, fmt.Errorf("no remote configured")
}

// HasRemote reports whether a default remote ("origin") is configured, so the
// git panel can enable/disable fetch and push.
func (repo *Repo) HasRemote() bool {
	_, err := repo.remote()
	return err == nil
}

// remoteAuth builds an auth method from credentials embedded in the remote URL
// (https://user:pass@host/...). Public and local remotes need no auth.
func remoteAuth(remoteURL string) transport.AuthMethod {
	ep, err := transport.NewEndpoint(remoteURL)
	if err != nil || ep.User == "" {
		return nil
	}
	return &httptransport.BasicAuth{Username: ep.User, Password: ep.Password}
}

// Fetch downloads objects and refs from the default remote (origin).
func (repo *Repo) Fetch() error {
	rm, err := repo.remote()
	if err != nil {
		return err
	}
	err = repo.r.Fetch(&git.FetchOptions{
		RemoteName: "origin",
		Auth:       remoteAuth(rm.URLs[0]),
	})
	if err == git.NoErrAlreadyUpToDate {
		return nil
	}
	return err
}

// Push uploads the current branch to the default remote (origin).
func (repo *Repo) Push() error {
	rm, err := repo.remote()
	if err != nil {
		return err
	}
	err = repo.r.Push(&git.PushOptions{
		RemoteName: "origin",
		Auth:       remoteAuth(rm.URLs[0]),
	})
	if err == git.NoErrAlreadyUpToDate {
		return nil
	}
	return err
}

// FileStatusCode indicates the state of a file in the working tree / index.
type FileStatusCode rune

const (
	StatusUnmodified FileStatusCode = ' '
	StatusModified   FileStatusCode = 'M'
	StatusAdded      FileStatusCode = 'A'
	StatusDeleted    FileStatusCode = 'D'
	StatusUntracked  FileStatusCode = '?'
	StatusRenamed    FileStatusCode = 'R'
)

// FileStatus represents one file's staging and worktree status.
type FileStatus struct {
	Path     string
	Staging  FileStatusCode
	Worktree FileStatusCode
}

// IsClean returns true when there are no staging or worktree changes.
func (fs FileStatus) IsClean() bool {
	return (fs.Staging == StatusUnmodified || fs.Staging == 0) &&
		(fs.Worktree == StatusUnmodified || fs.Worktree == 0)
}

// IsStaged returns true when the file has staged changes.
func (fs FileStatus) IsStaged() bool {
	return fs.Staging != StatusUnmodified && fs.Staging != StatusUntracked && fs.Staging != 0
}

// HasWorktreeChange returns true when the working tree differs from the index.
// It is the complement of IsStaged rather than its negation: a file can be both
// (MM), and the two questions decide which section of the changes list a file
// is listed under — a file with both sides appears in both.
func (fs FileStatus) HasWorktreeChange() bool {
	return fs.Worktree != StatusUnmodified && fs.Worktree != 0
}

// StatusFiles returns all changed files in the working tree / index.
func (repo *Repo) StatusFiles() ([]FileStatus, error) {
	wt, err := repo.r.Worktree()
	if err != nil {
		return nil, err
	}
	st, err := wt.Status()
	if err != nil {
		return nil, err
	}

	var files []FileStatus
	for path, fs := range st {
		staging := FileStatusCode(fs.Staging)
		worktree := FileStatusCode(fs.Worktree)
		if staging == '?' {
			staging = StatusUnmodified
		}
		entry := FileStatus{
			Path:     path,
			Staging:  staging,
			Worktree: worktree,
		}
		if !entry.IsClean() {
			files = append(files, entry)
		}
	}
	// Sort for stable ordering
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	return files, nil
}

// Unstage removes a file from the index (git restore --staged).
func (repo *Repo) Unstage(path string) error {
	wt, err := repo.r.Worktree()
	if err != nil {
		return err
	}
	rel, err := repo.relTo(path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	return wt.Restore(&git.RestoreOptions{
		Staged: true,
		Files:  []string{rel},
	})
}

// StatusSummary returns a short string summarizing repository changes.
func (repo *Repo) StatusSummary() string {

	wt, err := repo.r.Worktree()
	if err != nil {
		return ""
	}
	st, err := wt.Status()
	if err != nil {
		return ""
	}

	modified := 0
	added := 0
	deleted := 0

	for _, fs := range st {
		if fs.Worktree == git.Modified || fs.Staging == git.Modified {
			modified++
		} else if fs.Worktree == git.Untracked || fs.Staging == git.Added {
			added++
		} else if fs.Worktree == git.Deleted || fs.Staging == git.Deleted {
			deleted++
		}
	}

	var parts []string
	if added > 0 {
		parts = append(parts, fmt.Sprintf("+%d", added))
	}
	if modified > 0 {
		parts = append(parts, fmt.Sprintf("~%d", modified))
	}
	if deleted > 0 {
		parts = append(parts, fmt.Sprintf("-%d", deleted))
	}
	if len(parts) == 0 {
		return "clean"
	}
	return strings.Join(parts, " ")
}

// HeadContent returns the content of the file at HEAD.
func (repo *Repo) HeadContent(absPath string) (string, error) {
	rel, err := repo.relTo(absPath)
	if err != nil {
		return "", err
	}

	head, err := repo.r.Head()
	if err != nil {
		return "", err
	}

	commit, err := repo.r.CommitObject(head.Hash())
	if err != nil {
		return "", err
	}

	file, err := commit.File(rel)
	if err != nil {
		return "", err
	}

	reader, err := file.Reader()
	if err != nil {
		return "", err
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// DiffBuffer computes line-by-line diff and hunks for buffer text against HEAD.
func (repo *Repo) DiffBuffer(absPath, bufText string) FileDiff {
	headText, err := repo.HeadContent(absPath)
	if err != nil {
		// New file not in HEAD: all lines are added
		lines := strings.Split(bufText, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		diffLines := make([]DiffType, len(lines))
		for i := range diffLines {
			diffLines[i] = DiffAdded
		}
		var hunks []Hunk
		if len(lines) > 0 {
			hunks = append(hunks, Hunk{StartLine: 0, EndLine: len(lines) - 1, Type: DiffAdded})
		}
		return FileDiff{Lines: diffLines, Hunks: hunks}
	}

	dmp := diffmatchpatch.New()
	a, b, lineArray := dmp.DiffLinesToRunes(headText, bufText)
	diffs := dmp.DiffMainRunes(a, b, false)
	diffs = dmp.DiffCharsToLines(diffs, lineArray)

	var resLines []DiffType
	hasPrevDelete := false

	for i := 0; i < len(diffs); i++ {
		d := diffs[i]
		count := strings.Count(d.Text, "\n")
		if count == 0 && len(d.Text) > 0 {
			count = 1
		}

		switch d.Type {
		case diffmatchpatch.DiffEqual:
			for k := 0; k < count; k++ {
				resLines = append(resLines, DiffNone)
			}
			hasPrevDelete = false
		case diffmatchpatch.DiffDelete:
			hasPrevDelete = true
		case diffmatchpatch.DiffInsert:
			dt := DiffAdded
			if hasPrevDelete {
				dt = DiffModified
			}
			for k := 0; k < count; k++ {
				resLines = append(resLines, dt)
			}
			hasPrevDelete = false
		}
	}

	// Compute hunks
	var hunks []Hunk
	inHunk := false
	hunkStart := 0
	hunkType := DiffNone

	for i, dt := range resLines {
		if dt != DiffNone {
			if !inHunk {
				inHunk = true
				hunkStart = i
				hunkType = dt
			} else if dt != hunkType {
				hunks = append(hunks, Hunk{StartLine: hunkStart, EndLine: i - 1, Type: hunkType})
				hunkStart = i
				hunkType = dt
			}
		} else {
			if inHunk {
				hunks = append(hunks, Hunk{StartLine: hunkStart, EndLine: i - 1, Type: hunkType})
				inHunk = false
			}
		}
	}
	if inHunk {
		hunks = append(hunks, Hunk{StartLine: hunkStart, EndLine: len(resLines) - 1, Type: hunkType})
	}

	return FileDiff{Lines: resLines, Hunks: hunks}
}

// DiffRow is one row of a side-by-side diff: line indices into the HEAD
// text and the buffer text, -1 when the line exists only on the other side.
type DiffRow struct {
	Left  int
	Right int
	Type  DiffType
}

// SideBySide pairs the lines of headText and bufText for a two-column diff.
// Delete blocks followed by inserts are zipped into Modified rows so changed
// lines appear side by side; pure additions/deletions get -1 on one side.
func SideBySide(headText, bufText string) []DiffRow {
	dmp := diffmatchpatch.New()
	a, b, _ := dmp.DiffLinesToRunes(headText, bufText)
	diffs := dmp.DiffMainRunes(a, b, false)

	var rows []DiffRow
	li, ri := 0, 0
	pendingDel := 0

	flushDel := func() {
		for k := 0; k < pendingDel; k++ {
			rows = append(rows, DiffRow{Left: li + k, Right: -1, Type: DiffDeleted})
		}
		li += pendingDel
		pendingDel = 0
	}

	for _, d := range diffs {
		// Each rune in d.Text encodes one whole line (see DiffLinesToRunes).
		n := len([]rune(d.Text))
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			flushDel()
			for k := 0; k < n; k++ {
				rows = append(rows, DiffRow{Left: li + k, Right: ri + k, Type: DiffNone})
			}
			li += n
			ri += n
		case diffmatchpatch.DiffDelete:
			pendingDel += n
		case diffmatchpatch.DiffInsert:
			mod := pendingDel
			if mod > n {
				mod = n
			}
			for k := 0; k < mod; k++ {
				rows = append(rows, DiffRow{Left: li + k, Right: ri + k, Type: DiffModified})
			}
			li += mod
			ri += mod
			pendingDel -= mod
			flushDel()
			for k := mod; k < n; k++ {
				rows = append(rows, DiffRow{Left: -1, Right: ri + (k - mod), Type: DiffAdded})
			}
			ri += n - mod
		}
	}
	flushDel()
	return rows
}

// Stage stages a file path relative to repo root or absolute.
func (repo *Repo) Stage(path string) error {
	wt, err := repo.r.Worktree()
	if err != nil {
		return err
	}
	rel, err := repo.relTo(path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	_, err = wt.Add(rel)
	return err
}

// Commit creates a commit with the given message.
func (repo *Repo) Commit(msg string) (plumbing.Hash, error) {
	wt, err := repo.r.Worktree()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return wt.Commit(msg, &git.CommitOptions{
		Author: &object.Signature{
			Name:  "dmed",
			Email: "dmed@local",
			When:  time.Now(),
		},
	})
}

// LogEntry represents one commit in the history.
type LogEntry struct {
	Hash     string // short hash (7 chars)
	FullHash plumbing.Hash
	Subject  string // first line of commit message
	Author   string
	When     time.Time
}

// Log returns the last n commits on the current branch.
func (repo *Repo) Log(n int) ([]LogEntry, error) {
	head, err := repo.r.Head()
	if err != nil {
		return nil, err
	}
	commitIter, err := repo.r.Log(&git.LogOptions{
		From:  head.Hash(),
		Order: git.LogOrderCommitterTime,
	})
	if err != nil {
		return nil, err
	}

	var entries []LogEntry
	err = commitIter.ForEach(func(c *object.Commit) error {
		if len(entries) >= n {
			return io.EOF
		}
		subject := c.Message
		if i := strings.IndexByte(subject, '\n'); i >= 0 {
			subject = subject[:i]
		}
		subject = strings.TrimSpace(subject)
		h := c.Hash.String()
		if len(h) > 7 {
			h = h[:7]
		}
		entries = append(entries, LogEntry{
			Hash:     h,
			FullHash: c.Hash,
			Subject:  subject,
			Author:   c.Author.Name,
			When:     c.Author.When,
		})
		return nil
	})
	if err != nil && err != io.EOF {
		return nil, err
	}
	return entries, nil
}

// BlameLine holds the authorship of one committed line.
type BlameLine struct {
	Author string    // author name
	Date   time.Time // when the line was last changed
	Hash   string    // short commit hash that introduced the line
}

// Blame returns the authorship of every line of the file at the current HEAD.
// Lines without a commit (new files, not yet committed) are absent.
func (repo *Repo) Blame(absPath string) ([]BlameLine, error) {
	rel, err := repo.relTo(absPath)
	if err != nil {
		rel = filepath.ToSlash(absPath)
	}
	head, err := repo.r.Head()
	if err != nil {
		return nil, err
	}
	commit, err := repo.r.CommitObject(head.Hash())
	if err != nil {
		return nil, err
	}
	result, err := git.Blame(commit, rel)
	if err != nil {
		return nil, err
	}
	out := make([]BlameLine, 0, len(result.Lines))
	for _, l := range result.Lines {
		h := l.Hash.String()
		if len(h) > 7 {
			h = h[:7]
		}
		out = append(out, BlameLine{Author: l.AuthorName, Date: l.Date, Hash: h})
	}
	return out, nil
}

// FileDiffView is the side-by-side diff for a single file at a given commit.
type FileDiffView struct {
	Path       string
	HeadLines  []string
	RightLines []string
	DiffRows   []DiffRow
}

// CommitDiff returns per-file side-by-side diffs for the given commit
// compared to its parent (or empty tree for the first commit).
// LastCommitWithSubject returns the most recent commit on the current branch
// whose subject starts with prefix, scanning up to n commits back.
// plumbing.ZeroHash means "not found".
func (repo *Repo) LastCommitWithSubject(prefix string, n int) (plumbing.Hash, error) {
	entries, err := repo.Log(n)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Subject, prefix) {
			return e.FullHash, nil
		}
	}
	return plumbing.ZeroHash, nil
}

// RevertCommit undoes the changes of one commit in the working tree: every
// file the commit touched is restored to its content before that commit and
// the restore is staged into a single "revert" commit. The touched worktree
// paths are returned.
//
// The restore is refuse-first about anything newer than the reverted commit:
// every working-tree file must still match exactly what the reverted commit
// produced, and a path the commit deleted must still be absent. One mismatch
// aborts the whole revert with an error before a single byte is written, so
// an undo either lands in full or does not touch the tree at all.
func (repo *Repo) RevertCommit(hash plumbing.Hash) ([]string, error) {
	commit, err := repo.r.CommitObject(hash)
	if err != nil {
		return nil, err
	}
	if commit.NumParents() == 0 {
		return nil, fmt.Errorf("cannot revert the initial commit")
	}
	parent, err := commit.Parent(0)
	if err != nil {
		return nil, err
	}
	childTree, err := commit.Tree()
	if err != nil {
		return nil, err
	}
	parentTree, err := parent.Tree()
	if err != nil {
		return nil, err
	}
	changes, err := object.DiffTree(parentTree, childTree)
	if err != nil {
		return nil, err
	}

	// blobContent reads one tree entry as bytes; a missing entry reads as nil.
	blobContent := func(t *object.Tree, path string) ([]byte, bool, error) {
		e, err := t.FindEntry(path)
		if err != nil {
			// Absence is a legitimate outcome for the caller: nil, ok=false.
			return nil, false, nil
		}
		blob, err := repo.r.BlobObject(e.Hash)
		if err != nil {
			return nil, false, err
		}
		rd, err := blob.Reader()
		if err != nil {
			return nil, false, err
		}
		defer rd.Close()
		data, err := io.ReadAll(rd)
		return data, true, err
	}

	// Pass 1 — decide every restore without touching the tree yet.
	type restore struct {
		rel string // worktree-slash-relative path, also the stage name
		new []byte // the content to write; nil means delete the file
	}
	var plan []restore
	for _, ch := range changes {
		r := restore{}
		switch {
		case ch.To.Name == "":
			// The commit deleted the file: reverting recreates it from the
			// parent. A file that reappeared since the agent commit is newer
			// work the revert must not overwrite.
			rel := ch.From.Name
			if _, err := os.Stat(filepath.Join(repo.Root, rel)); err == nil {
				return nil, fmt.Errorf("revert: %s changed after the commit, refusing", rel)
			}
			data, ok, err := blobContent(parentTree, rel)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, fmt.Errorf("revert: %s not found in the parent commit", rel)
			}
			r.rel, r.new = rel, data
		default:
			// The commit added or rewrote the file: the working tree must
			// still hold exactly what the commit wrote, then the revert puts
			// back the parent's content (or deletes the file the commit
			// created).
			rel := ch.To.Name
			cur, err := os.ReadFile(filepath.Join(repo.Root, rel))
			if err != nil {
				return nil, fmt.Errorf("revert: %s is missing, worktree moved on", rel)
			}
			want, ok, err := blobContent(childTree, rel)
			if err != nil {
				return nil, err
			}
			if !ok || !bytes.Equal(cur, want) {
				return nil, fmt.Errorf("revert: %s changed after the commit, refusing", rel)
			}
			prev, ok, perr := blobContent(parentTree, ch.From.Name)
			if perr != nil {
				return nil, perr
			}
			if ch.From.Name == "" || !ok {
				// Created by the commit: reverting removes it.
				r.rel, r.new = rel, nil
			} else {
				r.rel, r.new = rel, prev
			}
		}
		plan = append(plan, r)
	}

	// Pass 2 — write everything. Past refuse-first nothing may fail to be
	// decided, only to hit the disk.
	wt, err := repo.r.Worktree()
	if err != nil {
		return nil, err
	}
	short := hash.String()
	if len(short) > 7 {
		short = short[:7]
	}
	for _, r := range plan {
		if r.new == nil {
			if err := os.Remove(filepath.Join(repo.Root, r.rel)); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			if _, err := wt.Remove(r.rel); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			continue
		}
		full := filepath.Join(repo.Root, r.rel)
		if dir := filepath.Dir(full); dir != repo.Root {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
		}
		if err := os.WriteFile(full, r.new, 0o644); err != nil {
			return nil, err
		}
		if _, err := wt.Add(r.rel); err != nil {
			return nil, err
		}
	}
	if _, err := wt.Commit(fmt.Sprintf("agent: revert %s", short), &git.CommitOptions{
		Author: &object.Signature{
			Name:  "dmed",
			Email: "dmed@local",
			When:  time.Now(),
		},
	}); err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(plan))
	for _, r := range plan {
		paths = append(paths, r.rel)
	}
	sort.Strings(paths)
	return paths, nil
}

func (repo *Repo) CommitDiff(hash plumbing.Hash) ([]FileDiffView, error) {
	commit, err := repo.r.CommitObject(hash)
	if err != nil {
		return nil, err
	}

	var parentTree *object.Tree
	if commit.NumParents() > 0 {
		parent, perr := commit.Parent(0)
		if perr != nil {
			return nil, perr
		}
		pt, terr := parent.Tree()
		if terr != nil {
			return nil, terr
		}
		parentTree = pt
	} else {
		parentTree = &object.Tree{}
	}

	commitTree, err := commit.Tree()
	if err != nil {
		return nil, err
	}

	changes, err := object.DiffTree(parentTree, commitTree)
	if err != nil {
		return nil, err
	}

	var result []FileDiffView
	for _, ch := range changes {
		patch, perr := ch.Patch()
		if perr != nil {
			continue
		}

		for _, fp := range patch.FilePatches() {
			from, to := fp.Files()
			filePath := ""
			if to != nil {
				filePath = to.Path()
			} else if from != nil {
				filePath = from.Path()
			}

			var oldLines, newLines []string
			for _, chunk := range fp.Chunks() {
				lines := strings.Split(chunk.Content(), "\n")
				// Remove trailing empty string from split
				if len(lines) > 0 && lines[len(lines)-1] == "" {
					lines = lines[:len(lines)-1]
				}
				switch chunk.Type() {
				case diff.Equal:
					oldLines = append(oldLines, lines...)
					newLines = append(newLines, lines...)
				case diff.Delete:
					oldLines = append(oldLines, lines...)
				case diff.Add:
					newLines = append(newLines, lines...)
				}
			}

			headText := strings.Join(oldLines, "\n")
			rightText := strings.Join(newLines, "\n")
			result = append(result, FileDiffView{
				Path:       filePath,
				HeadLines:  oldLines,
				RightLines: newLines,
				DiffRows:   SideBySide(headText, rightText),
			})
		}
	}
	return result, nil
}
