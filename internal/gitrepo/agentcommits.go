package gitrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/CLBRITTON2/perusal/internal/agenthost"
)

// A SHA-1 or SHA-256 object name, as git prints it in full.
var objectName = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// maximumTakenBytes caps the file content one take writes into the owner's work tree. A fetch of a few megabytes can
// hold gigabytes of repeated bytes, since git compresses them.
const maximumTakenBytes = 100 << 20

// ErrTakenCommitsTooLarge is a take refused because the files it writes hold over maximumTakenBytes.
var ErrTakenCommitsTooLarge = errors.New("the agent's commits write too much into the work tree")

// AgentHead is the commit the agent's copy has checked out and the ref HEAD points to there (empty when detached), or
// the error that stopped reading them.
type AgentHead struct {
	Commit string
	Branch string
	Err    error
}

// ReadAgentHeads reads the HEAD of each of dirs, the agent's copies, in one script run. One copy's failure goes in its
// AgentHead without stopping the others.
func ReadAgentHeads(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	dirs []string) ([]AgentHead, error) {
	if len(dirs) == 0 {
		return []AgentHead{}, nil
	}
	output, err := run(ctx, agentHeadsScript(dirs))
	if err != nil {
		return nil, fmt.Errorf("read the agent's HEADs: %w", err)
	}
	var outputs []agenthost.Head
	if err := json.Unmarshal(output, &outputs); err != nil {
		return nil, fmt.Errorf("read the agent's HEADs: read %q: %w", output, err)
	}
	if len(outputs) != len(dirs) {
		return nil, fmt.Errorf("read the agent's HEADs: got %d for %d copies: %q", len(outputs), len(dirs), output)
	}
	heads := make([]AgentHead, len(dirs))
	for index, dir := range dirs {
		if outputs[index].Dir != dir {
			return nil, fmt.Errorf("read the agent's HEADs: got %s in place of %s", outputs[index].Dir, dir)
		}
		heads[index] = CheckedAgentHead(outputs[index])
	}
	return heads, nil
}

// CheckedAgentHead is head, as read on the agent's host, once its commit is an object name and its branch is under
// refs/heads, or the error naming its copy and what is wrong.
func CheckedAgentHead(head agenthost.Head) AgentHead {
	switch {
	case head.Error != "":
		return AgentHead{Err: fmt.Errorf("read the agent's HEAD in %s: %s", head.Dir, head.Error)}
	case !objectName.MatchString(head.Commit):
		return AgentHead{Err: fmt.Errorf("read the agent's HEAD in %s: want a commit, got %q", head.Dir, head.Commit)}
	case head.Branch != "" && !strings.HasPrefix(head.Branch, "refs/heads/"):
		return AgentHead{Err: fmt.Errorf("read the agent's HEAD in %s: want a branch under refs/heads, got %q", head.Dir,
			head.Branch)}
	default:
		return AgentHead{Commit: head.Commit, Branch: head.Branch, Err: nil}
	}
}

func agentHeadsScript(dirs []string) string {
	quotedDirs := make([]string, len(dirs))
	for index, dir := range dirs {
		quotedDirs[index] = agenthost.QuotedString(dir)
	}
	// Exit codes are checked by hand: with $ErrorActionPreference Stop, PowerShell 5.1 turns git's warnings on a
	// redirected stderr into errors.
	return strings.Join([]string{
		"function Invoke-Git { $output = git -C $repoDir @args; if ($LASTEXITCODE -ne 0) " +
			"{ throw ('git ' + ($args -join ' ') + ' exited with ' + $LASTEXITCODE) }; $output }",
		"$heads = @(foreach ($repoDir in @(" + strings.Join(quotedDirs, ", ") + ")) { try { " +
			"$head = Invoke-Git rev-parse HEAD; $branch = [string](git -C $repoDir symbolic-ref --quiet HEAD); " +
			"[pscustomobject]@{ dir = $repoDir; commit = $head; branch = $branch; error = '' } " +
			"} catch { [pscustomobject]@{ dir = $repoDir; commit = ''; branch = ''; error = $_.Exception.Message } } })",
		"ConvertTo-Json -InputObject $heads -Compress",
	}, "; ")
}

// agentTakenRef holds the agent's commit on branch (empty when detached) whose changes r's work tree last took.
func agentTakenRef(branch string) string {
	if branch == "" {
		return "refs/perusal/taken/detached"
	}
	return "refs/perusal/taken/" + strings.TrimPrefix(branch, "refs/")
}

// TakeAgentCommits brings the agent's commits on head's branch into r's work tree as unstaged changes, leaving r's
// index and HEAD as they are. It fetches head's branch from remote, a git URL of the agent's copy, and moves r's work
// tree from the agent's commit it last took on that branch, or the first time from the merge base with r's HEAD, or
// the empty tree when r has no commits, to the fetched one.
// It reports whether the work tree changed. git refuses the whole move when a file it changes differs from the commit
// it moves from, as one the owner edited does, and the next call retries it.
func (r Repository) TakeAgentCommits(ctx context.Context, remote string, head AgentHead) (bool, error) {
	if head.Err != nil {
		return false, head.Err
	}
	// The agent writes its own HEAD, so its branch goes into a refspec and a ref name only once git accepts it.
	if head.Branch != "" {
		if err := r.run(ctx, "check-ref-format", head.Branch); err != nil {
			return false, fmt.Errorf("take the agent's commits into %s: its branch %q: %w", r.Dir, head.Branch, err)
		}
	}
	takenRef := agentTakenRef(head.Branch)
	lastTaken, err := r.optionalRevParse(ctx, takenRef)
	if err != nil || lastTaken == head.Commit {
		return false, err
	}
	commit := head.Commit
	hasCommit, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", commit+"^{commit}")
	if err != nil {
		return false, err
	}
	if !hasCommit {
		if commit, err = r.fetchAgentHead(ctx, remote, head.Branch); err != nil {
			return false, err
		}
	}
	from := lastTaken
	if from == "" {
		if from, err = r.headOrEmptyTree(ctx); err != nil {
			return false, err
		}
		if from == "HEAD" {
			output, err := r.git(ctx, "merge-base", "HEAD", commit)
			if err != nil {
				return false, fmt.Errorf("find where the agent's %s branched from %s: %w", headName(head.Branch), r.Dir,
					err)
			}
			from = strings.TrimSpace(string(output))
		}
	}
	diffOutput, err := r.git(ctx, "diff-tree", "-r", "-z", "--no-renames", from, commit)
	if err != nil {
		return false, err
	}
	// Without renames each change is two fields: ":<old mode> <new mode> <old object> <new object> <status>", then
	// its path.
	diffFields := strings.Split(strings.TrimSuffix(string(diffOutput), "\x00"), "\x00")
	var writtenBlobs strings.Builder
	changedPaths := []string{}
	for index := 0; index+1 < len(diffFields); index += 2 {
		change := strings.Fields(diffFields[index])
		if len(change) != 5 {
			return false, fmt.Errorf("size the agent's commit %s in %s: read diff-tree change %q", commit[:7], r.Dir,
				diffFields[index])
		}
		changedPaths = append(changedPaths, filepath.Join(r.Dir, filepath.FromSlash(diffFields[index+1])))
		// A deletion writes nothing, and a submodule's object is a commit in another repository.
		if change[4] != "D" && change[1] != "160000" {
			writtenBlobs.WriteString(change[3] + "\n")
		}
	}
	if err := r.moveWorkTreeToAgentCommit(ctx, head, takenRef, from, commit, writtenBlobs.String()); err != nil {
		return false, &TakeError{ChangedPaths: changedPaths, Err: err}
	}
	return from != commit, nil
}

// TakeError is a take that failed once it knew ChangedPaths, the files its move changes in the owner's work tree,
// which the owner's edits there can block.
type TakeError struct {
	ChangedPaths []string
	Err          error
}

func (e *TakeError) Error() string {
	return e.Err.Error()
}

func (e *TakeError) Unwrap() error {
	return e.Err
}

// writtenBlobs holds the object names the move writes, one per line.
func (r Repository) moveWorkTreeToAgentCommit(ctx context.Context, head AgentHead, takenRef string, from string,
	commit string, writtenBlobs string) error {
	sizesOutput, err := runGit(ctx, r, []string{"cat-file", "--batch-check=%(objectsize)"}, writtenBlobs, []string{})
	if err != nil {
		return err
	}
	var writtenBytes int64
	for _, sizeText := range strings.Fields(string(sizesOutput)) {
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil {
			return fmt.Errorf("size the agent's commit %s in %s: read cat-file size %q: %w", commit[:7], r.Dir,
				sizesOutput, err)
		}
		writtenBytes += size
	}
	if writtenBytes > maximumTakenBytes {
		return fmt.Errorf("take the agent's commit %s on %s into %s: %w: %d bytes, over %d", commit[:7],
			headName(head.Branch), r.Dir, ErrTakenCommitsTooLarge, writtenBytes, maximumTakenBytes)
	}
	if err := r.moveWorkTree(ctx, from, commit); err != nil {
		return fmt.Errorf("take the agent's commit %s on %s into %s: %w", commit[:7], headName(head.Branch),
			r.Dir, err)
	}
	return r.run(ctx, "update-ref", takenRef, commit)
}

// fetchAgentHead fetches branch, or HEAD when it is empty, from remote, a git URL of the agent's copy, and returns the
// fetched commit. branch must have passed check-ref-format.
func (r Repository) fetchAgentHead(ctx context.Context, remote string, branch string) (string, error) {
	source := branch
	if source == "" {
		source = "HEAD"
	}
	// fsck rejects a tree naming .git or another path git would refuse to check out.
	if err := r.run(ctx, "-c", "transfer.fsckObjects=true", "fetch", "--no-tags", "--no-write-fetch-head",
		"--no-recurse-submodules", remote, "+"+source+":refs/perusal/agent-head"); err != nil {
		return "", err
	}
	// The agent may have committed again since its HEAD was read.
	return r.revParse(ctx, "refs/perusal/agent-head")
}

// AddWorkTreeFromAgent adds a work tree of r at dir on a new branch named as head's, the agent's copy on remote, a git
// URL. The branch starts where the agent's branched from origin's default branch, a commit the owner already has from
// origin, and TakeAgentCommits then brings in the agent's commits. It returns that commit.
func (r Repository) AddWorkTreeFromAgent(ctx context.Context, remote string, head AgentHead, dir string) (string,
	error) {
	if head.Err != nil {
		return "", head.Err
	}
	if head.Branch == "" {
		return "", fmt.Errorf("add a work tree at %s: the agent's copy %s has a detached HEAD, so there is no branch "+
			"to name", dir, remote)
	}
	if err := r.run(ctx, "check-ref-format", head.Branch); err != nil {
		return "", fmt.Errorf("add a work tree at %s: the agent's branch %q: %w", dir, head.Branch, err)
	}
	if err := r.run(ctx, "fetch", "--prune", "origin"); err != nil {
		return "", err
	}
	defaultBranch, err := r.DefaultBranch(ctx)
	if err != nil {
		return "", err
	}
	if defaultBranch.Ref == "" {
		return "", fmt.Errorf("add a work tree at %s: origin's default branch is unset in %s, git remote set-head "+
			"origin --auto sets it", dir, r.Dir)
	}
	commit, err := r.fetchAgentHead(ctx, remote, head.Branch)
	if err != nil {
		return "", err
	}
	output, err := r.git(ctx, "merge-base", commit, defaultBranch.Ref)
	if err != nil {
		return "", fmt.Errorf("find where the agent's %s branched from %s in %s: %w", headName(head.Branch),
			defaultBranch.Ref, r.Dir, err)
	}
	base := strings.TrimSpace(string(output))
	if err := r.run(ctx, "worktree", "add", "-b", strings.TrimPrefix(head.Branch, "refs/heads/"), dir,
		base); err != nil {
		return "", err
	}
	return base, nil
}

// AgentWorkTree is the agent's copy of a work tree at Dir. Uncommitted and Head are read only when it exists.
type AgentWorkTree struct {
	Dir         string
	Exists      bool
	Uncommitted bool
	Head        AgentHead
}

func ReadAgentWorkTree(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	dir string) (AgentWorkTree, error) {
	quotedDir := agenthost.QuotedString(dir)
	output, err := run(ctx, "if (Test-Path -LiteralPath "+quotedDir+" -PathType Container) { "+
		"$changes = git --no-optional-locks -C "+quotedDir+" status --porcelain; "+
		"if ($LASTEXITCODE -ne 0) { throw ('git status exited with ' + $LASTEXITCODE) }; "+
		"if ($changes) { 'uncommitted' } else { 'clean' } } else { 'missing' }")
	if err != nil {
		return AgentWorkTree{}, fmt.Errorf("read the agent's work tree %s: %w", dir, err)
	}
	agentWorkTree := AgentWorkTree{Dir: dir, Exists: true, Uncommitted: false, Head: AgentHead{}}
	switch strings.TrimSpace(string(output)) {
	case "missing":
		agentWorkTree.Exists = false
		return agentWorkTree, nil
	case "uncommitted":
		agentWorkTree.Uncommitted = true
	case "clean":
	default:
		return AgentWorkTree{}, fmt.Errorf("read the agent's work tree %s: want missing, uncommitted or clean, got %q",
			dir, output)
	}
	heads, err := ReadAgentHeads(ctx, run, []string{dir})
	if err != nil {
		return AgentWorkTree{}, err
	}
	if heads[0].Err != nil {
		return AgentWorkTree{}, heads[0].Err
	}
	agentWorkTree.Head = heads[0]
	return agentWorkTree, nil
}

// HasTaken reports whether r holds head's commit: it is the commit the last take on its branch took, or it is in r's
// branch of the same name.
func (r Repository) HasTaken(ctx context.Context, head AgentHead) (bool, error) {
	lastTaken, err := r.optionalRevParse(ctx, agentTakenRef(head.Branch))
	if err != nil {
		return false, err
	}
	if lastTaken == head.Commit {
		return true, nil
	}
	hasCommit, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", head.Commit+"^{commit}")
	if err != nil || !hasCommit {
		return false, err
	}
	return r.IsAncestor(ctx, head.Commit, head.Branch)
}

// RemoveAgentWorkTree removes agentWorkTree from the agent's clone at clone and deletes its branch there. It refuses
// when the copy's HEAD moved since agentWorkTree was read, since the agent may have committed what was not taken.
func RemoveAgentWorkTree(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	clone string, agentWorkTree AgentWorkTree) error {
	quotedClone := agenthost.QuotedString(clone)
	quotedWorkTree := agenthost.QuotedString(agentWorkTree.Dir)
	quotedBranch := agenthost.QuotedString(strings.TrimPrefix(agentWorkTree.Head.Branch, "refs/heads/"))
	// Exit codes are checked by hand, as in agentHeadsScript. git's stderr reaches the error through the shell.
	script := strings.Join([]string{
		"$head = git -C " + quotedWorkTree + " rev-parse HEAD",
		"if ($head -ne " + agenthost.QuotedString(agentWorkTree.Head.Commit) + ") { throw ('HEAD moved to ' + $head) }",
		"git -C " + quotedClone + " worktree remove " + quotedWorkTree,
		"if ($LASTEXITCODE -ne 0) { throw ('git worktree remove exited with ' + $LASTEXITCODE) }",
		"git -C " + quotedClone + " branch --delete --force " + quotedBranch,
		"if ($LASTEXITCODE -ne 0) { throw ('git branch --delete exited with ' + $LASTEXITCODE) }",
	}, "; ")
	if _, err := run(ctx, script); err != nil {
		return fmt.Errorf("remove the agent's work tree %s from %s: %w", agentWorkTree.Dir, clone, err)
	}
	return nil
}

// AgentCopyTarget is the agent's copy at Dir and the commit its owner has checked out on Branch, a name under
// refs/heads (empty when detached).
type AgentCopyTarget struct {
	Dir    string
	Branch string
	Commit string
}

// Missing and AtCommit copies are left unfetched. Behind is a fetched copy that a fast-forward to its commit moves.
type AgentCopyFetch struct {
	Missing  bool
	AtCommit bool
	Behind   bool
	Err      error
}

type AgentCopyFastForward struct {
	Merged bool
	Err    error
}

// The JSON agentCopiesFetchScript and agentCopiesFastForwardScript print for each copy.
type agentCopyOutput struct {
	Dir   string `json:"dir"`
	State string `json:"state"`
	Error string `json:"error"`
}

// canFastForwardFunction defines perusalCanFastForward, which says whether merge --ff-only moves a copy from
// agentCopyObjects to its commit: it has its branch checked out, holds the commit with its HEAD as an ancestor, and has
// no uncommitted changes. Exit codes are checked by hand, as in agentHeadsScript. symbolic-ref --quiet, rev-parse
// --verify --quiet and merge-base --is-ancestor exit 1 for no and above 1 on an error.
const canFastForwardFunction = "function perusalCanFastForward($copy) { " +
	"$symbolic = [string](git -C $copy.dir symbolic-ref --quiet HEAD); " +
	"if ($LASTEXITCODE -gt 1) { throw ('git symbolic-ref exited with ' + $LASTEXITCODE) }; " +
	"if ($symbolic -cne ('refs/heads/' + $copy.branch)) { return $false }; " +
	"$null = git -C $copy.dir rev-parse --verify --quiet ($copy.commit + '^{commit}') 2>$null; " +
	"if ($LASTEXITCODE -eq 1) { return $false }; " +
	"if ($LASTEXITCODE -ne 0) { throw ('git rev-parse exited with ' + $LASTEXITCODE) }; " +
	"$null = git -C $copy.dir merge-base --is-ancestor HEAD $copy.commit; if ($LASTEXITCODE -eq 1) { return $false }; " +
	"if ($LASTEXITCODE -ne 0) { throw ('git merge-base exited with ' + $LASTEXITCODE) }; " +
	"$changes = git --no-optional-locks -C $copy.dir status --porcelain; " +
	"if ($LASTEXITCODE -ne 0) { throw ('git status exited with ' + $LASTEXITCODE) }; " +
	"-not $changes }"

// FetchAgentCopies fetches origin in each of targets' copies whose HEAD, read from its files, is not its commit, in one
// script run, and reports the fetched copies a fast-forward moves. It fetches once for the copies of one clone, since
// they share refs/remotes and git refuses a remote ref two fetches update at once ("cannot lock ref"), and the clones
// in parallel. One copy's failure goes in its AgentCopyFetch without stopping the others.
func FetchAgentCopies(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	targets []AgentCopyTarget) ([]AgentCopyFetch, error) {
	if len(targets) == 0 {
		return []AgentCopyFetch{}, nil
	}
	output, err := run(ctx, agentCopiesFetchScript(targets))
	if err != nil {
		return []AgentCopyFetch{}, fmt.Errorf("fetch origin in the agent's copies: %w", err)
	}
	outputs, err := agentCopyOutputs(output, targets)
	if err != nil {
		return []AgentCopyFetch{}, fmt.Errorf("fetch origin in the agent's copies: %w", err)
	}
	fetches := make([]AgentCopyFetch, len(targets))
	for index, target := range targets {
		fetchOutput := outputs[index]
		switch fetchOutput.State {
		case "missing":
			fetches[index] = AgentCopyFetch{Missing: true, AtCommit: false, Behind: false, Err: nil}
		case "atCommit":
			fetches[index] = AgentCopyFetch{Missing: false, AtCommit: true, Behind: false, Err: nil}
		case "behind":
			fetches[index] = AgentCopyFetch{Missing: false, AtCommit: false, Behind: true, Err: nil}
		case "kept":
			fetches[index] = AgentCopyFetch{Missing: false, AtCommit: false, Behind: false, Err: nil}
		case "failed":
			fetches[index] = AgentCopyFetch{Missing: false, AtCommit: false, Behind: false,
				Err: fmt.Errorf("fetch origin in the agent's copy %s: %s", target.Dir, fetchOutput.Error)}
		default:
			return []AgentCopyFetch{}, fmt.Errorf("fetch origin in the agent's copy %s: want missing, atCommit, "+
				"behind, kept or failed, got %q", target.Dir, fetchOutput.State)
		}
	}
	return fetches, nil
}

// FastForwardAgentCopies runs merge --ff-only in each of targets' copies to its commit, in one script run, when
// perusalCanFastForward still says it moves it. One copy's failure goes in its AgentCopyFastForward without stopping
// the others.
func FastForwardAgentCopies(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	targets []AgentCopyTarget) ([]AgentCopyFastForward, error) {
	if len(targets) == 0 {
		return []AgentCopyFastForward{}, nil
	}
	output, err := run(ctx, agentCopiesFastForwardScript(targets))
	if err != nil {
		return []AgentCopyFastForward{}, fmt.Errorf("fast-forward the agent's copies: %w", err)
	}
	outputs, err := agentCopyOutputs(output, targets)
	if err != nil {
		return []AgentCopyFastForward{}, fmt.Errorf("fast-forward the agent's copies: %w", err)
	}
	fastForwards := make([]AgentCopyFastForward, len(targets))
	for index, target := range targets {
		fastForwardOutput := outputs[index]
		switch fastForwardOutput.State {
		case "merged":
			fastForwards[index] = AgentCopyFastForward{Merged: true, Err: nil}
		case "skipped":
			fastForwards[index] = AgentCopyFastForward{Merged: false, Err: nil}
		case "failed":
			fastForwards[index] = AgentCopyFastForward{Merged: false,
				Err: fmt.Errorf("fast-forward the agent's copy %s to %s: %s", target.Dir, target.Commit,
					fastForwardOutput.Error)}
		default:
			return []AgentCopyFastForward{}, fmt.Errorf("fast-forward the agent's copy %s to %s: want merged, "+
				"skipped or failed, got %q", target.Dir, target.Commit, fastForwardOutput.State)
		}
	}
	return fastForwards, nil
}

// agentCopyOutputs reads the JSON a script printed for targets, one entry for each in the same order.
func agentCopyOutputs(output []byte, targets []AgentCopyTarget) ([]agentCopyOutput, error) {
	var outputs []agentCopyOutput
	if err := json.Unmarshal(output, &outputs); err != nil {
		return []agentCopyOutput{}, fmt.Errorf("read %q: %w", output, err)
	}
	if len(outputs) != len(targets) {
		return []agentCopyOutput{}, fmt.Errorf("got %d for %d copies: %q", len(outputs), len(targets), output)
	}
	for index, target := range targets {
		if outputs[index].Dir != target.Dir {
			return []agentCopyOutput{}, fmt.Errorf("got %s in place of %s", outputs[index].Dir, target.Dir)
		}
	}
	return outputs, nil
}

func agentCopyObjects(targets []AgentCopyTarget) string {
	copies := make([]string, len(targets))
	for index, target := range targets {
		copies[index] = "[pscustomobject]@{ dir = " + agenthost.QuotedString(target.Dir) + "; branch = " +
			agenthost.QuotedString(target.Branch) + "; commit = " + agenthost.QuotedString(target.Commit) +
			"; clone = ''; state = ''; error = '' }"
	}
	return "$copies = @(" + strings.Join(copies, ", ") + ")"
}

// ForEach-Object -Parallel needs PowerShell 7. Group-Object compares the clones' git dirs case-insensitively, as
// Windows compares paths.
func agentCopiesFetchScript(targets []AgentCopyTarget) string {
	// Exit codes are checked by hand, as in agentHeadsScript.
	return strings.Join([]string{
		agentCopyObjects(targets),
		agenthost.HeadFileFunctions,
		canFastForwardFunction,
		"foreach ($copy in $copies) { " +
			"if (-not (Test-Path -LiteralPath $copy.dir -PathType Container)) { $copy.state = 'missing'; continue }; " +
			"$files = perusalHeadFiles $copy.dir; if ($null -eq $files) { $copy.state = 'failed'; " +
			"$copy.error = 'it has no .git folder or file'; continue }; " +
			"$read = perusalReadHead ([pscustomobject]@{ dir = $copy.dir; gitDir = $files.gitDir; " +
			"commonDir = $files.commonDir }); " +
			"if ($read.error) { $copy.state = 'failed'; $copy.error = 'read its HEAD: ' + $read.error; continue }; " +
			"if ($read.commit -eq $copy.commit) { $copy.state = 'atCommit'; continue }; " +
			"$copy.clone = $files.commonDir; $copy.state = 'fetch' }",
		"$fetches = @($copies | Where-Object { $_.state -eq 'fetch' } | Group-Object -Property clone | " +
			"ForEach-Object -ThrottleLimit 16 -Parallel { " +
			"$fetchOutput = @(git -C $_.Group[0].dir fetch origin 2>&1); $fetchError = ''; " +
			"if ($LASTEXITCODE -ne 0) { $fetchError = 'git fetch origin exited with ' + $LASTEXITCODE + ': ' + " +
			"($fetchOutput -join ' ') }; " +
			"[pscustomobject]@{ clone = $_.Name; error = $fetchError } })",
		"foreach ($copy in $copies) { if ($copy.state -ne 'fetch') { continue }; " +
			"$fetch = @($fetches | Where-Object { $_.clone -eq $copy.clone })[0]; " +
			"if ($fetch.error) { $copy.state = 'failed'; $copy.error = $fetch.error; continue }; " +
			"try { if (perusalCanFastForward $copy) { $copy.state = 'behind' } else { $copy.state = 'kept' } } " +
			"catch { $copy.state = 'failed'; $copy.error = $_.Exception.Message } }",
		"ConvertTo-Json -Compress -InputObject @($copies | Select-Object -Property dir, state, error)",
	}, "; ")
}

func agentCopiesFastForwardScript(targets []AgentCopyTarget) string {
	return strings.Join([]string{
		agentCopyObjects(targets),
		canFastForwardFunction,
		"foreach ($copy in $copies) { try { " +
			"if (-not (perusalCanFastForward $copy)) { $copy.state = 'skipped'; continue }; " +
			"$null = git -C $copy.dir merge --ff-only $copy.commit; " +
			"if ($LASTEXITCODE -ne 0) { throw ('git merge --ff-only exited with ' + $LASTEXITCODE) }; " +
			"$copy.state = 'merged' } catch { $copy.state = 'failed'; $copy.error = $_.Exception.Message } }",
		"ConvertTo-Json -Compress -InputObject @($copies | Select-Object -Property dir, state, error)",
	}, "; ")
}

func headName(branch string) string {
	if branch == "" {
		return "detached HEAD"
	}
	return strings.TrimPrefix(branch, "refs/heads/")
}

// moveWorkTree moves r's work tree from commit from to commit to, leaving r's index as it is. A temporary index holds
// r's work tree, so read-tree updates a file that still matches from, keeps one that already matches to, as after the
// owner commits or pulls, and refuses one that matches neither. It starts as a copy of r's index, whose stat data
// spares add --all hashing the files that did not change. Its git calls run with fsmonitor, the sparse index and the
// split index off, so they read and write the copy as a plain full index, and write no shared index into r's git dir.
func (r Repository) moveWorkTree(ctx context.Context, from string, to string) (moveErr error) {
	if r.GitDir == "" {
		return fmt.Errorf("move the work tree of %s: its git directory is not pinned", r.Dir)
	}
	indexDir, err := os.MkdirTemp("", "perusal-take-")
	if err != nil {
		return fmt.Errorf("create a directory for the temporary index of %s: %w", r.Dir, err)
	}
	defer func() {
		if err := os.RemoveAll(indexDir); err != nil {
			moveErr = errors.Join(moveErr, fmt.Errorf("remove the temporary index of %s: %w", r.Dir, err))
		}
	}()
	temporaryIndexPath := filepath.Join(indexDir, "index")
	index, err := os.ReadFile(filepath.Join(r.GitDir, "index"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("read the index of %s: %w", r.Dir, err)
	default:
		if err := os.WriteFile(temporaryIndexPath, index, 0o600); err != nil {
			return fmt.Errorf("copy the index of %s: %w", r.Dir, err)
		}
	}
	temporaryIndex := []string{"GIT_INDEX_FILE=" + temporaryIndexPath}
	for _, args := range [][]string{
		{"read-tree", "--reset", from},
		{"add", "--all"},
		{"read-tree", "-m", "-u", from, to},
	} {
		flags := []string{"-c", "core.fsmonitor=false", "-c", "index.sparse=false", "-c", "core.splitIndex=false"}
		if _, err := runGit(ctx, r, slices.Concat(flags, args), "", temporaryIndex); err != nil {
			return err
		}
	}
	return nil
}

func (r Repository) TakenCommit(ctx context.Context, branch string) (string, error) {
	return r.optionalRevParse(ctx, agentTakenRef("refs/heads/"+branch))
}

func (r Repository) WriteTakenCommit(ctx context.Context, branch string, commit string) error {
	return r.run(ctx, "update-ref", agentTakenRef("refs/heads/"+branch), commit)
}

func (r Repository) DeleteTakenCommit(ctx context.Context, branch string) error {
	return r.run(ctx, "update-ref", "-d", agentTakenRef("refs/heads/"+branch))
}

// optionalRevParse is the commit ref names, or empty when ref does not exist.
func (r Repository) optionalRevParse(ctx context.Context, ref string) (string, error) {
	hasRef, err := r.gitSucceeds(ctx, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || !hasRef {
		return "", err
	}
	return r.revParse(ctx, ref)
}
