package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/CLBRITTON2/perusal/internal/diff"
)

type Repository struct {
	Dir string // the working tree's top level
	// GitDir, when set, is the git directory git uses instead of the one it would find from Dir, so neither a linked
	// work tree's .git file nor git's upward search can redirect it. Empty lets git find it.
	GitDir string
}

type Commit struct {
	Hash      string
	ShortHash string
	// First parent first, which commitGraph relies on.
	Parents []string
	// Refs are the branch and tag names git log decorates the commit with, such as "HEAD -> master" or "tag: v1".
	Refs       []string
	Author     string
	AuthoredAt time.Time
	Summary    string
	Message    string
}

// git log spells fieldSeparator %x1f and for-each-ref spells it %1f.
const (
	fieldSeparator    = "\x1f"
	refFieldSeparator = "%1f"
)

// --no-ext-diff keeps a diff driver the repository configures from running.
var diffFlags = []string{"--no-color", "--no-ext-diff"}

var ErrCannotRewrite = errors.New("cannot rewrite")

var commitHash = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// Open resolves r.Dir to the top level of its working tree and keeps r.GitDir, or pins the git directory git finds
// when r.GitDir is empty.
func Open(ctx context.Context, r Repository) (Repository, error) {
	output, err := r.git(ctx, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return Repository{}, fmt.Errorf("open repository %s: %w", r.Dir, err)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 2 {
		return Repository{}, fmt.Errorf("open repository %s: git rev-parse printed %q, want the top level and the git "+
			"directory", r.Dir, output)
	}
	gitDir := r.GitDir
	if gitDir == "" {
		gitDir = filepath.FromSlash(lines[1])
	}
	return Repository{Dir: lines[0], GitDir: gitDir}, nil
}

func (r Repository) Status(ctx context.Context) (Status, error) {
	output, err := r.StatusOutput(ctx)
	if err != nil {
		return Status{}, err
	}
	return ParseStatus(output)
}

// StatusOutput is the git status output Status parses, for a caller that compares it with an earlier one.
func (r Repository) StatusOutput(ctx context.Context) ([]byte, error) {
	return r.git(ctx, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
}

// commitGraph needs --topo-order. Fails on an unborn branch.
func (r Repository) Log(ctx context.Context, limit int) ([]Commit, error) {
	return r.logRevisions(ctx, limit, []string{})
}

// LogAhead lists, newest first, at most limit of the commits HEAD has that ref lacks.
func (r Repository) LogAhead(ctx context.Context, ref string, limit int) ([]Commit, error) {
	return r.logRevisions(ctx, limit, []string{ref + "..HEAD"})
}

// LogBehind lists, newest first, at most limit of the commits ref has that HEAD lacks.
func (r Repository) LogBehind(ctx context.Context, ref string, limit int) ([]Commit, error) {
	return r.logRevisions(ctx, limit, []string{"HEAD.." + ref})
}

// LogOnNoRemote lists, newest first, at most limit of the commits in HEAD that no remote-tracking branch holds.
func (r Repository) LogOnNoRemote(ctx context.Context, limit int) ([]Commit, error) {
	return r.logRevisions(ctx, limit, []string{"HEAD", "--not", "--remotes"})
}

func (r Repository) HeadSubject(ctx context.Context) (string, error) {
	output, err := r.git(ctx, "log", "--max-count=1", "--format=%s", "HEAD", "--")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func (r Repository) logRevisions(ctx context.Context, limit int, revisions []string) ([]Commit, error) {
	format := strings.Join([]string{"%H", "%h", "%P", "%D", "%an", "%at", "%B"}, "%x1f")
	output, err := r.git(ctx, slices.Concat([]string{"log", "-z", "--topo-order", "--max-count=" + strconv.Itoa(limit),
		"--format=" + format}, revisions, []string{"--"})...)
	if err != nil {
		return nil, err
	}
	return parseLog(output)
}

// The message is the last field, so a separator inside it stays part of it.
func parseLog(output []byte) ([]Commit, error) {
	commits := []Commit{}
	for _, record := range bytes.Split(bytes.TrimSuffix(output, []byte{0}), []byte{0}) {
		if len(record) == 0 {
			continue
		}
		fields := strings.SplitN(string(record), fieldSeparator, 7)
		if len(fields) != 7 || !commitHash.MatchString(fields[0]) {
			return nil, fmt.Errorf("parse git log record %q: want a full hash and 6 more fields", record)
		}
		parents := strings.Fields(fields[2])
		for _, parent := range parents {
			if !commitHash.MatchString(parent) {
				return nil, fmt.Errorf("parse git log record %q: parent %q is not a full commit hash", record, parent)
			}
		}
		refs := []string{}
		if fields[3] != "" {
			refs = strings.Split(fields[3], ", ")
		}
		authoredUnix, err := strconv.ParseInt(fields[5], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse git log record %q: author time: %w", record, err)
		}
		message := strings.TrimSpace(fields[6])
		summary, _, _ := strings.Cut(message, "\n")
		commits = append(commits, Commit{
			Hash:       fields[0],
			ShortHash:  fields[1],
			Parents:    parents,
			Refs:       refs,
			Author:     fields[4],
			AuthoredAt: time.Unix(authoredUnix, 0),
			Summary:    summary,
			Message:    message,
		})
	}
	return commits, nil
}

// A merge is diffed against its first parent.
func (r Repository) CommitDiff(ctx context.Context, hash string, contextLines int) (string, error) {
	if !commitHash.MatchString(hash) {
		return "", fmt.Errorf("show commit %q in %s: not a full commit hash", hash, r.Dir)
	}
	output, err := r.git(ctx, slices.Concat([]string{"show", "--format="}, diffFlags, []string{"--find-renames",
		"--unified=" + strconv.Itoa(contextLines), "--diff-merges=first-parent", hash, "--"})...)
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// FileDiff diffs file against base, which DiffBase gives. An untracked file's diff always shows the whole file.
func (r Repository) FileDiff(ctx context.Context, base string, file FileStatus, contextLines int) (string, error) {
	if file.IsUntracked() {
		args := slices.Concat([]string{"diff", "--no-index"}, diffFlags, []string{"--", "/dev/null", file.Path})
		output, err := r.git(ctx, args...)
		// Exit code 1 means the files differ, the normal result for an untracked file.
		if err != nil && !isExitCodeOne(err) {
			return "", err
		}
		return string(output), nil
	}
	args := slices.Concat([]string{"diff", base}, diffFlags, []string{"--find-renames",
		"--unified=" + strconv.Itoa(contextLines), "--"}, file.pathspec())
	output, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// WorkTreeDiff diffs every tracked file, staged and unstaged changes alike, against base, which DiffBase gives.
// Untracked files are not in it.
func (r Repository) WorkTreeDiff(ctx context.Context, base string, contextLines int) (string, error) {
	args := slices.Concat([]string{"diff", base}, diffFlags, []string{"--find-renames",
		"--unified=" + strconv.Itoa(contextLines)})
	output, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return string(output), nil
}

// FilesDiff diffs two files anywhere on disk, inside a repository or not.
func FilesDiff(ctx context.Context, oldPath string, newPath string) (string, error) {
	args := slices.Concat([]string{"diff", "--no-index"}, diffFlags, []string{"--", oldPath, newPath})
	output, err := runGit(ctx, Repository{}, args, "", []string{})
	if err != nil && !isExitCodeOne(err) {
		return "", err
	}
	return string(output), nil
}

func (r Repository) StagedLineCounts(ctx context.Context) (diff.LineCounts, error) {
	args := slices.Concat([]string{"diff", "--cached", "--numstat"}, diffFlags, []string{"--find-renames"})
	output, err := r.git(ctx, args...)
	if err != nil {
		return diff.LineCounts{}, err
	}
	counts := diff.LineCounts{}
	for line := range strings.Lines(string(output)) {
		fields := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(fields) != 3 {
			return diff.LineCounts{}, fmt.Errorf("parse git diff --numstat line %q: want added, removed and a path", line)
		}
		// A binary file's counts are "-", which adds nothing.
		if fields[0] == "-" && fields[1] == "-" {
			continue
		}
		added, err := strconv.Atoi(fields[0])
		if err != nil {
			return diff.LineCounts{}, fmt.Errorf("parse git diff --numstat line %q: %w", line, err)
		}
		removed, err := strconv.Atoi(fields[1])
		if err != nil {
			return diff.LineCounts{}, fmt.Errorf("parse git diff --numstat line %q: %w", line, err)
		}
		counts.Added += added
		counts.Removed += removed
	}
	return counts, nil
}

// DefaultBranch is origin's default branch as of the last fetch, such as origin/main. It is the zero RemoteBranch when
// origin/HEAD is unset, as in a repository that was pushed to origin instead of cloned from it.
func (r Repository) DefaultBranch(ctx context.Context) (RemoteBranch, error) {
	return r.remoteDefaultBranch(ctx, "origin")
}

func (r Repository) remoteDefaultBranch(ctx context.Context, remote string) (RemoteBranch, error) {
	output, err := r.git(ctx, "symbolic-ref", "--quiet", "--short", "refs/remotes/"+remote+"/HEAD")
	switch {
	case isExitCodeOne(err):
		return RemoteBranch{}, nil
	case err != nil:
		return RemoteBranch{}, err
	}
	return remoteBranchNamed(r.Dir, remote, strings.TrimSpace(string(output)))
}

// remoteBranchNamed is the default branch refs/remotes/<remote>/HEAD in dir points to, ref in its short form.
func remoteBranchNamed(dir string, remote string, ref string) (RemoteBranch, error) {
	name, isRemotes := strings.CutPrefix(ref, remote+"/")
	if !isRemotes {
		return RemoteBranch{}, fmt.Errorf("read %s's default branch in %s: refs/remotes/%s/HEAD points to %s, "+
			"outside %s, git remote set-head %s --auto resets it", remote, dir, remote, ref, remote, remote)
	}
	return RemoteBranch{Ref: ref, Name: name}, nil
}

func (r Repository) CommitsBehind(ctx context.Context, ref string) (int, error) {
	return r.countCommits(ctx, []string{"HEAD.." + ref})
}

// CommitsOnNoRemote counts the commits in HEAD that no remote-tracking branch holds.
func (r Repository) CommitsOnNoRemote(ctx context.Context) (int, error) {
	return r.countCommits(ctx, []string{"HEAD", "--not", "--remotes"})
}

func (r Repository) countCommits(ctx context.Context, revisions []string) (int, error) {
	output, err := r.git(ctx, slices.Concat([]string{"rev-list", "--count"}, revisions)...)
	if err != nil {
		return 0, err
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil {
		return 0, fmt.Errorf("parse the commit count of %s in %s: %w", strings.Join(revisions, " "), r.Dir, err)
	}
	return count, nil
}

// MergedInto is true when merging revision into ref would change nothing, as after a merge or a squash merge. It
// compares trees, since ancestry misses a squash and patch-ids miss one whose context lines changed on ref first.
func (r Repository) MergedInto(ctx context.Context, revision string, ref string) (bool, error) {
	args := []string{"merge-tree", "--write-tree", "--no-messages", "--allow-unrelated-histories", ref, revision}
	mergedTree, err := r.git(ctx, args...)
	switch {
	case isExitCodeOne(err):
		return false, nil
	case err != nil:
		return false, err
	}
	refTree, err := r.git(ctx, "rev-parse", "--verify", ref+"^{tree}")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(mergedTree)) == strings.TrimSpace(string(refTree)), nil
}

func (r Repository) IsAncestor(ctx context.Context, revision string, ref string) (bool, error) {
	return r.gitSucceeds(ctx, "merge-base", "--is-ancestor", revision, ref)
}

func (r Repository) Stage(ctx context.Context, file FileStatus) error {
	return r.run(ctx, "add", "--all", "--", file.Path)
}

func (r Repository) StageAll(ctx context.Context) error {
	return r.run(ctx, "add", "--all")
}

func (r Repository) UnstageAll(ctx context.Context) error {
	base, err := r.headOrEmptyTree(ctx)
	if err != nil {
		return err
	}
	return r.run(ctx, "restore", "--source="+base, "--staged", "--", ".")
}

func (r Repository) Unstage(ctx context.Context, file FileStatus) error {
	base, err := r.headOrEmptyTree(ctx)
	if err != nil {
		return err
	}
	return r.run(ctx, slices.Concat([]string{"restore", "--source=" + base, "--staged", "--"}, file.pathspec())...)
}

// A renamed file gets its original path back.
func (r Repository) Discard(ctx context.Context, file FileStatus) error {
	if file.IsUntracked() {
		return r.run(ctx, "clean", "--force", "--", file.Path)
	}
	base, err := r.headOrEmptyTree(ctx)
	if err != nil {
		return err
	}
	return r.run(ctx, slices.Concat([]string{"restore", "--source=" + base, "--staged", "--worktree", "--"},
		file.pathspec())...)
}

// DiscardAll leaves the work tree as HEAD has it, except for ignored files and nested repositories.
func (r Repository) DiscardAll(ctx context.Context) error {
	base, err := r.headOrEmptyTree(ctx)
	if err != nil {
		return err
	}
	if err := r.run(ctx, "restore", "--source="+base, "--staged", "--worktree", "--", "."); err != nil {
		return err
	}
	return r.run(ctx, "clean", "--force", "-d", "--", ".")
}

// Fetch fetches the current branch's remote, or origin, and drops the remote-tracking branches it no longer has.
func (r Repository) Fetch(ctx context.Context) error {
	return r.run(ctx, "fetch", "--prune")
}

// FetchFrom fetches remote, drops the remote-tracking branches it no longer has, and returns the refs it moved.
func (r Repository) FetchFrom(ctx context.Context, remote string) ([]string, error) {
	output, err := r.git(ctx, "fetch", "--porcelain", "--prune", remote)
	if err != nil {
		return []string{}, err
	}
	return movedRefs(r.Dir, string(output))
}

func (r Repository) FetchUpstream(ctx context.Context) ([]string, error) {
	output, err := r.git(ctx, "fetch", "--porcelain")
	if err != nil {
		return []string{}, err
	}
	return movedRefs(r.Dir, string(output))
}

// movedRefs reads git fetch --porcelain, one "<flag> <old> <new> <ref>" line per ref the fetch created, moved or
// pruned. The flag of a fast forward is a space, and "=" marks a ref it left as it was.
func movedRefs(dir string, output string) ([]string, error) {
	refs := []string{}
	for line := range strings.Lines(output) {
		flag, rest, isCut := strings.Cut(line, " ")
		fields := strings.Fields(rest)
		if !isCut || len(flag) > 1 || len(fields) != 3 {
			return []string{}, fmt.Errorf("parse git fetch --porcelain line %q in %s: want a flag, two objects and "+
				"a ref", line, dir)
		}
		if flag != "=" {
			refs = append(refs, fields[2])
		}
	}
	return refs, nil
}

// FastForwardToUpstream moves the current branch to its upstream as last fetched, and fails unless that is a fast
// forward.
func (r Repository) FastForwardToUpstream(ctx context.Context) error {
	return r.run(ctx, "merge", "--ff-only", "@{upstream}")
}

// CherryPickBranch cherry-picks the commits on branch that HEAD lacks, skipping those already cherry-picked, onto HEAD,
// which must be origin's default branch with no uncommitted changes to tracked files, and returns how many it picked.
// It refuses a merge commit, and a cherry-pick that stops on a conflict is aborted, so HEAD stays as it was.
func (r Repository) CherryPickBranch(ctx context.Context, branch string) (int, error) {
	defaultBranch, err := r.DefaultBranch(ctx)
	if err != nil {
		return 0, err
	}
	if defaultBranch == (RemoteBranch{}) {
		return 0, fmt.Errorf("cherry-pick %s in %s: refs/remotes/origin/HEAD is unset, so origin's default branch is "+
			"unknown, git remote set-head origin --auto sets it", branch, r.Dir)
	}
	headOutput, err := r.git(ctx, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil && !isExitCodeOne(err) {
		return 0, err
	}
	head := strings.TrimSpace(string(headOutput))
	if head != defaultBranch.Name {
		return 0, fmt.Errorf("cherry-pick %s in %s: it has %q checked out, switch it to %s first", branch, r.Dir,
			head, defaultBranch.Name)
	}
	trackedChanges, err := r.git(ctx, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return 0, err
	}
	if len(trackedChanges) > 0 {
		return 0, fmt.Errorf("cherry-pick %s in %s: %s has uncommitted changes, commit or stash them first", branch,
			r.Dir, defaultBranch.Name)
	}
	merges, err := r.countCommits(ctx, []string{"--merges", "HEAD.." + branch})
	if err != nil {
		return 0, err
	}
	if merges > 0 {
		return 0, fmt.Errorf("cherry-pick %s in %s: it has %d merge commits %s lacks, merge it instead", branch, r.Dir,
			merges, defaultBranch.Name)
	}
	commitsOutput, err := r.git(ctx, "rev-list", "--reverse", "--right-only", "--cherry-pick", "HEAD..."+branch)
	if err != nil {
		return 0, err
	}
	commits := strings.Fields(string(commitsOutput))
	if len(commits) == 0 {
		return 0, fmt.Errorf("cherry-pick %s in %s: %s already has every commit on it", branch, r.Dir,
			defaultBranch.Name)
	}
	pickErr := r.run(ctx, slices.Concat([]string{"cherry-pick"}, commits)...)
	if pickErr == nil {
		return len(commits), nil
	}
	isStopped, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD")
	if err != nil {
		return 0, errors.Join(pickErr, err)
	}
	if !isStopped {
		return 0, pickErr
	}
	if err := r.run(ctx, "cherry-pick", "--abort"); err != nil {
		return 0, errors.Join(pickErr, err)
	}
	return 0, fmt.Errorf("aborted the cherry-pick of %s onto %s, so %s is as it was: %w", branch, defaultBranch.Name,
		defaultBranch.Name, pickErr)
}

// RebaseOntoDefault fetches upstream, the repository a fork was made from, or origin when there is no upstream remote,
// and rebases HEAD onto that remote's default branch, which it returns. A rebase that stops on a conflict is aborted,
// so the branch stays as it was.
func (r Repository) RebaseOntoDefault(ctx context.Context) (RemoteBranch, error) {
	remotesOutput, err := r.git(ctx, "remote")
	if err != nil {
		return RemoteBranch{}, err
	}
	var remote string
	if slices.Contains(strings.Fields(string(remotesOutput)), "upstream") {
		remote = "upstream"
	} else {
		remote = "origin"
	}
	if err := r.run(ctx, "fetch", "--prune", remote); err != nil {
		return RemoteBranch{}, err
	}
	base, err := r.remoteDefaultBranch(ctx, remote)
	if err != nil {
		return RemoteBranch{}, err
	}
	if base == (RemoteBranch{}) {
		return RemoteBranch{}, fmt.Errorf("rebase %s: refs/remotes/%s/HEAD is unset, so %s's default branch is "+
			"unknown, git remote set-head %s --auto sets it", r.Dir, remote, remote, remote)
	}
	// A rebase.autoStash config would otherwise carry along the uncommitted changes the overview refuses.
	rebaseErr := r.run(ctx, "rebase", "--no-autostash", base.Ref)
	if rebaseErr == nil {
		return base, nil
	}
	isStopped, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", "REBASE_HEAD")
	if err != nil {
		return RemoteBranch{}, errors.Join(rebaseErr, err)
	}
	if !isStopped {
		return RemoteBranch{}, rebaseErr
	}
	if err := r.run(ctx, "rebase", "--abort"); err != nil {
		return RemoteBranch{}, errors.Join(rebaseErr, err)
	}
	return RemoteBranch{}, fmt.Errorf("%w onto %s, so the branch is as it was: %w", ErrRebaseAborted, base.Ref,
		rebaseErr)
}

// Switch creates branch from the remote branch of that name when it exists only there.
func (r Repository) Switch(ctx context.Context, branch string) error {
	return r.run(ctx, "switch", branch)
}

// The message goes on stdin to keep it out of the error text.
func (r Repository) Commit(ctx context.Context, message string) (string, error) {
	output, err := runGit(ctx, r, []string{"commit", "--file", "-"}, message, []string{})
	if err != nil {
		return "", err
	}
	summary, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
	return summary, nil
}

func (r Repository) Push(ctx context.Context, branch string) error {
	return r.run(ctx, "push", "origin", sameNameRefspec(branch))
}

// Publish pushes branch to the same name on origin and makes that its upstream.
func (r Repository) Publish(ctx context.Context, branch string) error {
	return r.run(ctx, "push", "--set-upstream", "origin", sameNameRefspec(branch))
}

// git refuses unless the remote branch is still where it was last fetched and that tip is in the local reflog,
// so a force push replaces only commits this branch already rewrote.
func (r Repository) ForcePush(ctx context.Context, branch string) error {
	return r.run(ctx, "push", "--force-with-lease", "--force-if-includes", "origin", sameNameRefspec(branch))
}

// A refspec with no destination lets push.default=upstream send the branch to whatever it tracks, main included.
func sameNameRefspec(branch string) string {
	return "refs/heads/" + branch + ":refs/heads/" + branch
}

// Reword replaces the message of hash, which below HEAD must be an ancestor with no merge above it. Below HEAD it
// recreates hash and every commit above it with the same tree and author, signed when commit.gpgSign asks, so the
// index and the work tree stay as they are, and moves the branch only if HEAD has not moved meanwhile.
func (r Repository) Reword(ctx context.Context, hash string, message string) error {
	if !commitHash.MatchString(hash) {
		return fmt.Errorf("%w %q in %s: not a full commit hash", ErrCannotRewrite, hash, r.Dir)
	}
	head, err := r.revParse(ctx, "HEAD")
	if err != nil {
		return err
	}
	if hash == head {
		// --only with no paths leaves the staged changes out of the amended commit.
		_, err := runGit(ctx, r, []string{"commit", "--amend", "--only", "--file", "-"}, message, []string{})
		return err
	}
	if err := r.checkRewritable(ctx, hash); err != nil {
		return err
	}
	cleanMessage, err := runGit(ctx, r, []string{"stripspace"}, message, []string{})
	if err != nil {
		return err
	}
	gpgSign, err := r.git(ctx, "config", "--type=bool", "--default=false", "--get", "commit.gpgsign")
	if err != nil {
		return err
	}
	// commit-tree ignores commit.gpgSign, so it is passed on as -S.
	var signFlags []string
	if strings.TrimSpace(string(gpgSign)) == "true" {
		signFlags = []string{"-S"}
	} else {
		signFlags = []string{}
	}
	aboveOutput, err := r.git(ctx, "rev-list", "--reverse", hash+"..HEAD")
	if err != nil {
		return err
	}
	target, err := r.readCommit(ctx, hash)
	if err != nil {
		return err
	}
	target.message = string(cleanMessage)
	rewritten, err := r.commitTree(ctx, target, hash+"^", signFlags)
	if err != nil {
		return err
	}
	for _, above := range strings.Fields(string(aboveOutput)) {
		object, err := r.readCommit(ctx, above)
		if err != nil {
			return err
		}
		rewritten, err = r.commitTree(ctx, object, rewritten, signFlags)
		if err != nil {
			return err
		}
	}
	return r.run(ctx, "update-ref", "-m", "perusal: reword "+hash, "HEAD", rewritten, head)
}

type commitObject struct {
	tree string
	// author is the author header's value: name <email> unix-time zone.
	author  string
	message string
}

func (r Repository) readCommit(ctx context.Context, hash string) (commitObject, error) {
	output, err := r.git(ctx, "cat-file", "commit", hash)
	if err != nil {
		return commitObject{}, err
	}
	raw := string(output)
	headers, message, found := strings.Cut(raw, "\n\n")
	if !found {
		return commitObject{}, fmt.Errorf("parse commit object %q: no blank line ends the headers", raw)
	}
	var tree string
	var author string
	for line := range strings.SplitSeq(headers, "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch name {
		case "tree":
			tree = value
		case "author":
			author = value
		}
	}
	if tree == "" || author == "" {
		return commitObject{}, fmt.Errorf("parse commit object %q: want a tree and an author header", raw)
	}
	return commitObject{tree: tree, author: author, message: message}, nil
}

func (r Repository) commitTree(ctx context.Context, object commitObject, parent string, signFlags []string) (
	string, error,
) {
	name, rest, nameFound := strings.Cut(object.author, " <")
	email, date, emailFound := strings.Cut(rest, "> ")
	if !nameFound || !emailFound {
		return "", fmt.Errorf("parse author %q in %s: want name <email> time zone", object.author, r.Dir)
	}
	args := slices.Concat([]string{"commit-tree", object.tree, "-p", parent, "-F", "-"}, signFlags)
	output, err := runGit(ctx, r, args, object.message,
		[]string{"GIT_AUTHOR_NAME=" + name, "GIT_AUTHOR_EMAIL=" + email, "GIT_AUTHOR_DATE=" + date})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// Amend folds the staged changes into hash, which must be HEAD or an ancestor with no merge above it. Below HEAD it
// commits a fixup and autosquashes it in, and a rebase that stops is aborted and the fixup undone, so the staged
// changes stay staged.
func (r Repository) Amend(ctx context.Context, hash string) error {
	if !commitHash.MatchString(hash) {
		return fmt.Errorf("%w %q in %s: not a full commit hash", ErrCannotRewrite, hash, r.Dir)
	}
	nothingStaged, err := r.gitSucceeds(ctx, "diff", "--cached", "--quiet")
	if err != nil {
		return err
	}
	if nothingStaged {
		return fmt.Errorf("%w %s in %s: nothing is staged", ErrCannotRewrite, hash, r.Dir)
	}
	head, err := r.revParse(ctx, "HEAD")
	if err != nil {
		return err
	}
	if hash == head {
		return r.run(ctx, "commit", "--amend", "--no-edit")
	}
	if err := r.checkRewritable(ctx, hash); err != nil {
		return err
	}
	if err := r.run(ctx, "commit", "--fixup="+hash); err != nil {
		return err
	}
	fixup, err := r.revParse(ctx, "HEAD")
	if err != nil {
		return err
	}
	// ":" is the editor git skips, so the todo list runs as autosquash wrote it.
	rebaseErr := r.run(ctx, "-c", "sequence.editor=:", "rebase", "--interactive", "--autosquash",
		"--autostash", hash+"^")
	if rebaseErr == nil {
		return nil
	}
	abortErr := r.run(ctx, "rebase", "--abort")
	afterAbort, err := r.revParse(ctx, "HEAD")
	if err != nil {
		return errors.Join(rebaseErr, abortErr, err)
	}
	if afterAbort != fixup {
		return errors.Join(rebaseErr, abortErr, fmt.Errorf("HEAD in %s is %s after the rebase stopped, not the fixup "+
			"commit %s, so the fixup was left in place", r.Dir, afterAbort, fixup))
	}
	if err := r.run(ctx, "reset", "--soft", fixup+"^"); err != nil {
		return errors.Join(rebaseErr, abortErr, err)
	}
	return fmt.Errorf("undid the fixup commit, so the changes are staged again: %w", errors.Join(rebaseErr, abortErr))
}

// A rebase would drop a merge above hash and has no parent to start from below a root.
func (r Repository) checkRewritable(ctx context.Context, hash string) error {
	isAncestor, err := r.IsAncestor(ctx, hash, "HEAD")
	if err != nil {
		return err
	}
	if !isAncestor {
		return fmt.Errorf("%w %s in %s: not in the history of HEAD", ErrCannotRewrite, hash, r.Dir)
	}
	parentsOutput, err := r.git(ctx, "log", "--max-count=1", "--format=%P", hash)
	if err != nil {
		return err
	}
	if len(strings.Fields(string(parentsOutput))) != 1 {
		return fmt.Errorf("%w %s in %s: it is a merge or a root commit", ErrCannotRewrite, hash, r.Dir)
	}
	mergesOutput, err := r.git(ctx, "rev-list", "--min-parents=2", hash+"..HEAD")
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(mergesOutput)) != 0 {
		return fmt.Errorf("%w %s in %s: a merge sits between it and HEAD", ErrCannotRewrite, hash, r.Dir)
	}
	return nil
}

// headOrEmptyTree is HEAD, or the empty tree on an unborn branch, where git refuses HEAD as a revision.
func (r Repository) headOrEmptyTree(ctx context.Context) (string, error) {
	hasCommits, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if hasCommits {
		return "HEAD", nil
	}
	return r.emptyTree(ctx)
}

// DiffBase is what FileDiff and WorkTreeDiff diff against: HEAD, or the empty tree when status was read on an unborn
// branch. It reads HEAD's existence from status rather than starting git for it.
func (r Repository) DiffBase(ctx context.Context, status Status) (string, error) {
	if status.HasCommits {
		return "HEAD", nil
	}
	return r.emptyTree(ctx)
}

func (r Repository) emptyTree(ctx context.Context) (string, error) {
	// Hashed rather than hardcoded, since the empty tree's hash differs between SHA-1 and SHA-256 repositories.
	output, err := r.git(ctx, "hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

func (r Repository) revParse(ctx context.Context, revision string) (string, error) {
	output, err := r.git(ctx, "rev-parse", "--verify", revision+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(output)), nil
}

// For the git commands that answer with exit code 1 for no.
func (r Repository) gitSucceeds(ctx context.Context, args ...string) (bool, error) {
	err := r.run(ctx, args...)
	switch {
	case err == nil:
		return true, nil
	case isExitCodeOne(err):
		return false, nil
	}
	return false, err
}

func isExitCodeOne(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

func (r Repository) git(ctx context.Context, args ...string) ([]byte, error) {
	return runGit(ctx, r, args, "", []string{})
}

func (r Repository) run(ctx context.Context, args ...string) error {
	_, err := r.git(ctx, args...)
	return err
}

// environment adds to the inherited one.
func runGit(ctx context.Context, r Repository, args []string, input string, environment []string) ([]byte, error) {
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = r.Dir
	// A credential prompt would fight the TUI for the terminal, so git fails instead of asking.
	// Optional locks off: polling git status would otherwise take index.lock and fail the owner's own git add.
	var pinnedGitDir []string
	if r.GitDir == "" {
		pinnedGitDir = []string{}
	} else {
		pinnedGitDir = []string{"GIT_DIR=" + r.GitDir, "GIT_WORK_TREE=" + r.Dir}
	}
	command.Env = slices.Concat(os.Environ(), []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"},
		pinnedGitDir, environment)
	command.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		// Carries stdout too: git commit with nothing staged explains itself only there.
		return output, &CommandError{Args: args, Dir: r.Dir,
			Message: strings.TrimSpace(stderr.String() + "\n" + string(output)), Err: err}
	}
	return output, nil
}

// ErrRebaseAborted marks a rebase that stopped on a conflict and was aborted, which leaves the branch as it was.
var ErrRebaseAborted = errors.New("aborted the rebase")

// CommandError is a git run that failed. Message is git's stderr, then its stdout.
type CommandError struct {
	Args    []string
	Dir     string
	Message string
	Err     error
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("run git %s in %s: %v: %s", strings.Join(e.Args, " "), e.Dir, e.Err, e.Message)
}

func (e *CommandError) Unwrap() error {
	return e.Err
}
