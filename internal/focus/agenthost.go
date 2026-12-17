//go:build windows

package focus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/CLBRITTON2/perusal/internal/agenthost"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

// FollowAgentHost waits through session, up to waitTimeout at a time, for a change to the focus file on rules.AgentHost
// or to the agent's copy of a paired work tree, then reads the focus file and sends a Result when what it reads
// changed. It takes the agent's new commits into each paired work tree whose agent copy changed. A paired work tree is
// one under rules.OwnerDir whose agent copy exists at the same path under rules.AgentDir, found again when the focus
// changes and every 15 seconds. When the failed takes and refused paired work trees change, it sends their errors
// joined on the second channel, and nil once every take succeeds again. While a focused path has no owner
// copy, it resolves the focus file every poll, so a worktree the owner adds, by hand or with CreateWorkTree, is picked
// up with no change to the focus file. Each take holds takeLock. The owner state carries lastSyncAll as it is at each
// write. Every channel closes when ctx ends.
func FollowAgentHost(ctx context.Context, rules Rules, session *agenthost.Session, waitTimeout time.Duration,
	readOwnerWorkTree OwnerWorkTreeReader, takeLock *sync.Mutex,
	lastSyncAll *LastSyncAll) (<-chan Result, <-chan error, <-chan string) {
	results := make(chan Result)
	takeFailures := make(chan error)
	ownerStateFailures := make(chan string)
	go pollAgentHost(ctx, rules, session, waitTimeout, readOwnerWorkTree, takeLock, lastSyncAll, results, takeFailures,
		ownerStateFailures)
	return results, takeFailures, ownerStateFailures
}

// lacksOwnerCopy reports whether a focused path resolved to no owner work tree, which the owner can fix without the
// focus file changing.
func lacksOwnerCopy(resolved Focus, resolveErr error) bool {
	return len(resolved.MissingWorkTrees) > 0 || errors.Is(resolveErr, ErrNotWorkTree) ||
		slices.ContainsFunc(resolved.Refusals, func(refusal error) bool { return errors.Is(refusal, ErrNotWorkTree) })
}

// isSameResult reports whether two resolves found the same, so a repeated resolve sends nothing that would reset the
// footer.
func isSameResult(previous Result, next Result) bool {
	return slices.Equal(previous.Focus.Repositories, next.Focus.Repositories) &&
		slices.Equal(previous.Focus.MissingWorkTrees, next.Focus.MissingWorkTrees) &&
		slices.EqualFunc(previous.Focus.Refusals, next.Focus.Refusals, isSameError) &&
		isSameError(previous.Err, next.Err)
}

func isSameError(previous error, next error) bool {
	if previous == nil || next == nil {
		return previous == next
	}
	return previous.Error() == next.Error()
}

// CreateWorkTree adds the owner's copy of missing at missing.Dir, on the branch the agent's copy has checked out, and
// returns the commit that branch starts at.
func CreateWorkTree(ctx context.Context, rules Rules, session *agenthost.Session, missing MissingWorkTree) (string,
	error) {
	heads, err := gitrepo.ReadAgentHeads(ctx, session.Run, []string{missing.AgentDir})
	if err != nil {
		return "", err
	}
	return missing.Clone.AddWorkTreeFromAgent(ctx, rules.AgentHost+":"+missing.AgentDir, heads[0], missing.Dir)
}

// ReadAgentWorkTree reads the agent's copy of the owner's work tree at ownerWorkTree.
func ReadAgentWorkTree(ctx context.Context, rules Rules, session *agenthost.Session,
	ownerWorkTree string) (gitrepo.AgentWorkTree, error) {
	agentDirs, err := agentCopyDirs(rules, []gitrepo.Repository{{Dir: ownerWorkTree}})
	if err != nil {
		return gitrepo.AgentWorkTree{}, err
	}
	return gitrepo.ReadAgentWorkTree(ctx, session.Run, agentDirs[0])
}

// RemoveAgentWorkTree removes agentWorkTree from the agent's copy of the owner's clone at ownerClone.
func RemoveAgentWorkTree(ctx context.Context, rules Rules, session *agenthost.Session, ownerClone string,
	agentWorkTree gitrepo.AgentWorkTree) error {
	agentDirs, err := agentCopyDirs(rules, []gitrepo.Repository{{Dir: ownerClone}})
	if err != nil {
		return err
	}
	return gitrepo.RemoveAgentWorkTree(ctx, session.Run, agentDirs[0], agentWorkTree)
}

// Only a copy a fast-forward moves gets a taken ref write: a missing copy, one whose HEAD already is its owner's commit,
// and one that is not clean, on its owner's branch and behind are left as they are.
func MoveAgentCopiesToOwnerHeads(ctx context.Context, rules Rules, session *agenthost.Session, takeLock *sync.Mutex,
	heads []OwnerHead) ([]error, error) {
	workTrees := make([]gitrepo.Repository, len(heads))
	for index, head := range heads {
		workTrees[index] = head.WorkTree
	}
	agentDirs, err := agentCopyDirs(rules, workTrees)
	if err != nil {
		return []error{}, err
	}
	targets := make([]gitrepo.AgentCopyTarget, len(heads))
	for index, head := range heads {
		targets[index] = gitrepo.AgentCopyTarget{Dir: agentDirs[index], Branch: head.Branch, Commit: head.Commit}
	}
	fetches, err := gitrepo.FetchAgentCopies(ctx, session.Run, targets)
	if err != nil {
		return []error{}, err
	}
	moveErrs := make([]error, len(heads))
	behindIndexes := []int{}
	for index, fetch := range fetches {
		moveErrs[index] = fetch.Err
		if fetch.Behind {
			behindIndexes = append(behindIndexes, index)
		}
	}
	fastForwardErrs := fastForwardAgentCopiesToOwnerHeads(ctx, session, takeLock, targets, heads, behindIndexes)
	for position, index := range behindIndexes {
		moveErrs[index] = fastForwardErrs[position]
	}
	return moveErrs, nil
}

// The taken ref names the commit before the copy moves and gets its old value back when it does not, so the next take
// sees no new agent commits. takeLock keeps a take that read the copy's old HEAD from taking it back after the ref
// moves.
func fastForwardAgentCopiesToOwnerHeads(ctx context.Context, session *agenthost.Session, takeLock *sync.Mutex,
	targets []gitrepo.AgentCopyTarget, heads []OwnerHead, behindIndexes []int) []error {
	errs := make([]error, len(behindIndexes))
	if len(behindIndexes) == 0 {
		return errs
	}
	takeLock.Lock()
	defer takeLock.Unlock()
	previousTakens := make([]string, len(behindIndexes))
	writtenPositions := []int{}
	writtenTargets := []gitrepo.AgentCopyTarget{}
	for position, index := range behindIndexes {
		head := heads[index]
		previousTaken, err := head.WorkTree.TakenCommit(ctx, head.Branch)
		if err != nil {
			errs[position] = err
			continue
		}
		if err := head.WorkTree.WriteTakenCommit(ctx, head.Branch, head.Commit); err != nil {
			errs[position] = err
			continue
		}
		previousTakens[position] = previousTaken
		writtenPositions = append(writtenPositions, position)
		writtenTargets = append(writtenTargets, targets[index])
	}
	fastForwards, fastForwardErr := gitrepo.FastForwardAgentCopies(ctx, session.Run, writtenTargets)
	for written, position := range writtenPositions {
		fastForward := gitrepo.AgentCopyFastForward{Merged: false, Err: fastForwardErr}
		if fastForwardErr == nil {
			fastForward = fastForwards[written]
		}
		if fastForward.Merged {
			continue
		}
		head := heads[behindIndexes[position]]
		var restoreErr error
		if previousTakens[position] == "" {
			restoreErr = head.WorkTree.DeleteTakenCommit(ctx, head.Branch)
		} else {
			restoreErr = head.WorkTree.WriteTakenCommit(ctx, head.Branch, previousTakens[position])
		}
		errs[position] = errors.Join(fastForward.Err, restoreErr)
	}
	return errs
}

// existingOnAgentHost keeps the missing worktrees whose agent copy is still on the agent host, since the focus file
// keeps listing a worktree after it was removed there, and offering to copy it would fail. It runs nothing when
// missingWorkTrees is empty.
func existingOnAgentHost(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	missingWorkTrees []MissingWorkTree) ([]MissingWorkTree, error) {
	if len(missingWorkTrees) == 0 {
		return []MissingWorkTree{}, nil
	}
	agentDirs := make([]string, len(missingWorkTrees))
	for index, missing := range missingWorkTrees {
		agentDirs[index] = missing.AgentDir
	}
	existingDirs, err := existingAgentDirs(ctx, run, agentDirs)
	if err != nil {
		return []MissingWorkTree{}, err
	}
	existing := []MissingWorkTree{}
	for _, missing := range missingWorkTrees {
		if slices.Contains(existingDirs, missing.AgentDir) {
			existing = append(existing, missing)
		}
	}
	return existing, nil
}

func existingAgentDirs(ctx context.Context, run func(ctx context.Context, script string) ([]byte, error),
	agentDirs []string) ([]string, error) {
	if len(agentDirs) == 0 {
		return []string{}, nil
	}
	quotedDirs := make([]string, len(agentDirs))
	for index, dir := range agentDirs {
		quotedDirs[index] = agenthost.QuotedString(dir)
	}
	script := "ConvertTo-Json -Compress -InputObject @(foreach ($dir in @(" + strings.Join(quotedDirs, ", ") +
		")) { Test-Path -LiteralPath $dir -PathType Container })"
	output, err := run(ctx, script)
	if err != nil {
		return []string{}, fmt.Errorf("check which of the agent host's folders %s exist: %w",
			strings.Join(quotedDirs, ", "), err)
	}
	var exists []bool
	if err := json.Unmarshal(output, &exists); err != nil || len(exists) != len(agentDirs) {
		return []string{}, fmt.Errorf("check which of the agent host's folders %s exist: want %d booleans, "+
			"got %q: %v", strings.Join(quotedDirs, ", "), len(agentDirs), output, err)
	}
	existing := []string{}
	for index, dir := range agentDirs {
		if exists[index] {
			existing = append(existing, dir)
		}
	}
	return existing, nil
}

func pollAgentHost(ctx context.Context, rules Rules, session *agenthost.Session, waitTimeout time.Duration,
	readOwnerWorkTree OwnerWorkTreeReader, takeLock *sync.Mutex, lastSyncAll *LastSyncAll, results chan<- Result,
	takeFailures chan<- error, ownerStateFailures chan<- string) {
	defer close(results)
	defer close(takeFailures)
	defer close(ownerStateFailures)
	readScript := "[IO.File]::ReadAllText(" + agenthost.QuotedString(rules.FocusFile) + ")"
	lastContent := ""
	lastReadFailure := ""
	lastResult := Result{}
	resolvesEachPoll := false
	focused := Focus{Repositories: []gitrepo.Repository{}, Refusals: []error{}}
	lastResolved := Focus{}
	scan := emptyOwnerScan()
	var scanErr error
	scannedAt := time.Time{}
	paired := scan.paired()
	failedTakes := map[string]failedTake{}
	readHeads := map[string]agenthost.Head{}
	// A save in the agent's copy moves neither its branch nor its commit, so it starts no take. The user may move a
	// taken ref by hand, so the take is keyed on the HEAD it took, not on that ref.
	takenHeads := map[string]agenthost.Head{}
	lastTakeFailure := ""
	lastOwnerStateFailure := ""
	cachedOwnerWorkTrees := map[string]stampedOwnerWorkTree{}
	for {
		changedHeads, waitErr := session.WaitForChangedHeads(ctx, paired.agentDirs, rules.FocusFile, waitTimeout)
		if ctx.Err() != nil {
			return
		}
		for _, head := range changedHeads {
			readHeads[head.Dir] = head
		}
		focusChanged := false
		output, err := session.Run(ctx, readScript)
		var readErr error
		switch {
		case err != nil:
			readErr = fmt.Errorf("read focus file %s: %w", rules.FocusFile, err)
		case len(output) > maximumPointerFileBytes:
			readErr = fmt.Errorf("%w: %s on %s is over %d bytes", ErrMalformedFocusFile, rules.FocusFile, rules.AgentHost,
				maximumPointerFileBytes)
		}
		if readErr != nil {
			lastContent = ""
			focused = Focus{Repositories: []gitrepo.Repository{}, Refusals: []error{}}
			if readErr.Error() != lastReadFailure && !sendResult(ctx, results, Result{Err: readErr}) {
				return
			}
			lastReadFailure = readErr.Error()
		} else if string(output) != lastContent || resolvesEachPoll {
			contentChanged := string(output) != lastContent
			lastContent = string(output)
			lastReadFailure = ""
			resolvedPaths, resolveErr := resolveContent(ctx, rules, lastContent, lastResolved)
			lastResolved = resolvedPaths
			offeredWorkTrees, offeredErr := existingOnAgentHost(ctx, session.Run, resolvedPaths.MissingWorkTrees)
			focused = Focus{Repositories: resolvedPaths.Repositories, Refusals: resolvedPaths.Refusals,
				MissingWorkTrees: offeredWorkTrees}
			resolvesEachPoll = lacksOwnerCopy(focused, resolveErr)
			resolvedResult := Result{Focus: focused, Err: errors.Join(resolveErr, offeredErr)}
			if contentChanged || !isSameResult(lastResult, resolvedResult) {
				focusChanged = true
				if !sendResult(ctx, results, resolvedResult) {
					return
				}
			}
			lastResult = resolvedResult
		}
		scanDue := focusChanged || time.Since(scannedAt) >= 15*time.Second
		if scanDue {
			scannedAt = time.Now()
			nextScan, err := scanOwnerDir(ctx, rules, session.Run, scan)
			scanErr = err
			// A failed scan keeps the last paired work trees.
			if err == nil {
				scan = nextScan
				paired = scan.paired()
				maps.DeleteFunc(failedTakes, func(agentDir string, failed failedTake) bool {
					return !slices.Contains(paired.agentDirs, agentDir)
				})
				maps.DeleteFunc(readHeads, func(agentDir string, head agenthost.Head) bool {
					return !slices.Contains(paired.agentDirs, agentDir)
				})
				maps.DeleteFunc(takenHeads, func(agentDir string, head agenthost.Head) bool {
					return !slices.Contains(paired.agentDirs, agentDir)
				})
			}
		}
		takenRepositories := []gitrepo.Repository{}
		takenAgentHeads := []agenthost.Head{}
		for index, agentDir := range paired.agentDirs {
			head, read := readHeads[agentDir]
			if !read || head == takenHeads[agentDir] {
				continue
			}
			// Something the take does not read, as a fetch that failed on the network, may change too, so the owner
			// scan retries every failed take.
			failed, hasFailed := failedTakes[agentDir]
			if hasFailed && !scanDue && failed.stamps.isCurrent(paired.repositories[index], head) {
				continue
			}
			takenRepositories = append(takenRepositories, paired.repositories[index])
			takenAgentHeads = append(takenAgentHeads, head)
		}
		takeLock.Lock()
		takeErrs, movedWorkTree := takeAgentCommits(ctx, rules, takenRepositories, takenAgentHeads)
		takeLock.Unlock()
		for index, head := range takenAgentHeads {
			if takeErrs[index] == nil {
				delete(failedTakes, head.Dir)
				takenHeads[head.Dir] = head
			} else {
				failedTakes[head.Dir] = newFailedTake(takenRepositories[index], head, takeErrs[index])
			}
		}
		failures := []error{}
		for _, refusal := range paired.refusals {
			failures = append(failures, errors.New(refusal))
		}
		if waitErr != nil {
			failures = append(failures, waitErr)
		}
		if scanErr != nil {
			failures = append(failures, scanErr)
		}
		for _, agentDir := range paired.agentDirs {
			if failed, hasFailed := failedTakes[agentDir]; hasFailed {
				failures = append(failures, failed.err)
			}
		}
		failureTexts := []string{}
		for _, failure := range failures {
			failureTexts = append(failureTexts, failure.Error())
		}
		takeFailure := strings.Join(failureTexts, ", ")
		if takeFailure != lastTakeFailure {
			select {
			case <-ctx.Done():
				return
			case takeFailures <- errors.Join(failures...):
			}
			lastTakeFailure = takeFailure
		}
		if rules.OwnerStateFile != "" && (movedWorkTree || scanDue) {
			ownerStateErr := scanErr
			if scanErr == nil {
				var state OwnerState
				state, cachedOwnerWorkTrees = readOwnerState(ctx, readOwnerWorkTree, scan, focused.Repositories,
					lastTakeFailure, cachedOwnerWorkTrees)
				state.SyncAll = lastSyncAll.Result()
				ownerStateErr = writeOwnerState(ctx, session.Run, rules.OwnerStateFile, state)
			}
			ownerStateFailure := ""
			if ownerStateErr != nil {
				ownerStateFailure = "owner state not written: " + ownerStateErr.Error()
			}
			if ownerStateFailure != lastOwnerStateFailure {
				select {
				case <-ctx.Done():
					return
				case ownerStateFailures <- ownerStateFailure:
				}
				lastOwnerStateFailure = ownerStateFailure
			}
		}
		if waitErr != nil {
			// The failed wait returned at once.
			select {
			case <-ctx.Done():
				return
			case <-time.After(waitTimeout):
			}
		}
	}
}

// failedTake is a take's failure and what the take read, so it is retried only once one of those changes.
type failedTake struct {
	err    error
	stamps takeStamps
}

// When the stamps cannot be read, the empty stamps it keeps never match, and the error joins the failure.
func newFailedTake(repository gitrepo.Repository, head agenthost.Head, takeErr error) failedTake {
	changedPaths := []string{}
	var typedTakeErr *gitrepo.TakeError
	if errors.As(takeErr, &typedTakeErr) {
		changedPaths = typedTakeErr.ChangedPaths
	}
	stamps, err := readTakeStamps(repository, head, changedPaths)
	if err != nil {
		return failedTake{err: fmt.Errorf("%w, %w", takeErr, err), stamps: takeStamps{}}
	}
	return failedTake{err: takeErr, stamps: stamps}
}

// takeStamps is what a take reads: the agent's HEAD, the owner's git state files, which hold the commit the last
// take on that branch took, and the files the take's move changes in the owner's work tree.
type takeStamps struct {
	head         agenthost.Head
	stateStamps  []gitrepo.FileStamp
	changedPaths []string
	pathStamps   []gitrepo.FileStamp
}

func readTakeStamps(repository gitrepo.Repository, head agenthost.Head, changedPaths []string) (takeStamps, error) {
	stateStamps, err := repository.StateFileStamps()
	if err != nil {
		return takeStamps{}, err
	}
	pathStamps, err := gitrepo.FileStamps(changedPaths)
	if err != nil {
		return takeStamps{}, err
	}
	return takeStamps{head: head, stateStamps: stateStamps, changedPaths: changedPaths, pathStamps: pathStamps}, nil
}

// isCurrent reports whether a take of head into repository would read what the failed take read. One whose
// stamps cannot be read now is not, so its take runs and reports why.
func (stamps takeStamps) isCurrent(repository gitrepo.Repository, head agenthost.Head) bool {
	current, err := readTakeStamps(repository, head, stamps.changedPaths)
	return err == nil && current.head == stamps.head &&
		slices.Equal(current.stateStamps, stamps.stateStamps) &&
		slices.Equal(current.pathStamps, stamps.pathStamps)
}

// takeAgentCommits brings the agent's new commits in each of repositories into the owner's, from the agent's copy
// whose HEAD is the same index of heads, leaving that copy as it is, and returns each one's error, and whether any work
// tree moved.
func takeAgentCommits(ctx context.Context, rules Rules, repositories []gitrepo.Repository,
	heads []agenthost.Head) ([]error, bool) {
	takeErrs := make([]error, len(repositories))
	moved := make([]bool, len(repositories))
	var group sync.WaitGroup
	for index, repository := range repositories {
		group.Go(func() {
			moved[index], takeErrs[index] = repository.TakeAgentCommits(ctx, rules.AgentHost+":"+heads[index].Dir,
				gitrepo.CheckedAgentHead(heads[index]))
		})
	}
	group.Wait()
	return takeErrs, slices.Contains(moved, true)
}

// agentCopyDirs are the agent's copies of repositories on the agent host, each at the same path under rules.AgentDir as
// the repository under rules.OwnerDir.
func agentCopyDirs(rules Rules, repositories []gitrepo.Repository) ([]string, error) {
	dirs := make([]string, len(repositories))
	for index, repository := range repositories {
		relativePath, err := filepath.Rel(rules.OwnerDir, repository.Dir)
		if err != nil {
			return nil, fmt.Errorf("map repository %s from %s to %s: %w", repository.Dir, rules.OwnerDir,
				rules.AgentDir, err)
		}
		if relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s is not under %s", repository.Dir, rules.OwnerDir)
		}
		dirs[index] = filepath.Join(rules.AgentDir, relativePath)
	}
	return dirs, nil
}
