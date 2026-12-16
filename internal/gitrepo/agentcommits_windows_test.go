package gitrepo

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTakeAgentCommits(t *testing.T) {
	t.Run("showsTheAgentsCommitAsUnstagedChanges", showsTheAgentsCommitAsUnstagedChanges)
	t.Run("takesOnlyWhatTheNextCommitChangesAfterTheOwnerCommits", takesOnlyWhatTheNextCommitChangesAfterTheOwnerCommits)
	t.Run("refusesACommitOverAFileTheOwnerEdited", refusesACommitOverAFileTheOwnerEdited)
	t.Run("skipsTheFetchWhenTheAgentsHeadIsTaken", skipsTheFetchWhenTheAgentsHeadIsTaken)
	t.Run("refusesACommitNamingAPathInDotGit", refusesACommitNamingAPathInDotGit)
	t.Run("refusesACommitWritingOverMaximumTakenBytes", refusesACommitWritingOverMaximumTakenBytes)
	t.Run("showsEveryFileAsNewInARepositoryWithNoCommits", showsEveryFileAsNewInARepositoryWithNoCommits)
	t.Run("takesTheNextCommitFromTheTakenRefAfterATakeIntoNoCommits",
		takesTheNextCommitFromTheTakenRefAfterATakeIntoNoCommits)
	t.Run("refusesACommitSharingNoHistoryWithTheOwnersHead", refusesACommitSharingNoHistoryWithTheOwnersHead)
	t.Run("leavesAPlainIndexAsItIs", leavesAPlainIndexAsItIs)
	t.Run("leavesASplitIndexAsItIs", leavesASplitIndexAsItIs)
	t.Run("leavesAnIndexTheFsmonitorWroteAsItIs", leavesAnIndexTheFsmonitorWroteAsItIs)
	t.Run("takesACommitWhileTheOwnerHasAnUnrelatedConflict", takesACommitWhileTheOwnerHasAnUnrelatedConflict)
	t.Run("leavesASparseIndexAsItIs", leavesASparseIndexAsItIs)
	t.Run("refusesARepositoryWhoseGitDirIsNotPinned", refusesARepositoryWhoseGitDirIsNotPinned)
	t.Run("refusesACommitOverAnEditTheFsmonitorMissed", refusesACommitOverAnEditTheFsmonitorMissed)
}

func takesACommitWhileTheOwnerHasAnUnrelatedConflict(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	base := gitOutputFromInput(t, owner, "b\n", "hash-object", "-w", "--stdin")
	ours := gitOutputFromInput(t, owner, "ours\n", "hash-object", "-w", "--stdin")
	theirs := gitOutputFromInput(t, owner, "theirs\n", "hash-object", "-w", "--stdin")
	gitOutputFromInput(t, owner, "0 "+strings.Repeat("0", 40)+"\tb.txt\n"+
		"100644 "+base+" 1\tb.txt\n100644 "+ours+" 2\tb.txt\n100644 "+theirs+" 3\tb.txt\n",
		"update-index", "--index-info")
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")

	changed, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	require.True(t, changed)
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "agent\n")
	unmerged := gitOutput(t, owner, "ls-files", "--unmerged")
	require.NotEmpty(t, unmerged)
}

func leavesAPlainIndexAsItIs(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(owner, "b.txt"), "staged\n")
	runSteps(t, owner, [][]string{{"add", "b.txt"}})

	assertTakeLeavesTheStagedChange(t, owner, agent)
}

func leavesASplitIndexAsItIs(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(owner, "b.txt"), "staged\n")
	runSteps(t, owner, [][]string{{"add", "b.txt"}, {"update-index", "--split-index"}})
	sharedIndexes, err := filepath.Glob(filepath.Join(owner, ".git", "sharedindex.*"))
	require.NoError(t, err)
	require.NotEmpty(t, sharedIndexes)

	assertTakeLeavesTheStagedChange(t, owner, agent)

	sharedIndexesAfter, err := filepath.Glob(filepath.Join(owner, ".git", "sharedindex.*"))
	require.NoError(t, err)
	require.Equal(t, sharedIndexes, sharedIndexesAfter)
}

func refusesARepositoryWhoseGitDirIsNotPinned(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	agentHead := readAgentHead(t, agent)

	_, err := Repository{Dir: owner}.TakeAgentCommits(context.Background(), agent, agentHead)

	require.ErrorContains(t, err, "its git directory is not pinned")
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "a\n")
}

// dir/c.txt lies outside the cone, so the owner's index holds dir/ as one sparse directory entry.
func leavesASparseIndexAsItIs(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(owner, "b.txt"), "staged\n")
	err := os.Mkdir(filepath.Join(owner, "dir"), 0o700)
	require.NoError(t, err)
	writeFile(t, filepath.Join(owner, "dir", "c.txt"), "c\n")
	runSteps(t, owner, [][]string{
		{"add", "dir"},
		{"commit", "--message", "Add dir"},
		{"sparse-checkout", "set", "--cone", "--sparse-index"},
		{"add", "b.txt"},
	})
	runSteps(t, agent, [][]string{{"pull"}})
	sparseEntries := strings.TrimSpace(gitOutput(t, owner, "ls-files", "--sparse", "--", "dir"))
	require.Equal(t, "dir/", sparseEntries)

	assertTakeLeavesTheStagedChange(t, owner, agent)
}

// The hook answers that nothing changed, so a take that trusted the index's fsmonitor-valid bit on a.txt would write
// the agent's a.txt over the owner's edit.
func refusesACommitOverAnEditTheFsmonitorMissed(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	hook := filepath.Join(t.TempDir(), "fsmonitor-hook")
	writeFile(t, hook, "#!/bin/sh\nprintf 'token\\0'\n")
	runSteps(t, owner, [][]string{
		{"config", "core.fsmonitor", filepath.ToSlash(hook)},
		{"config", "core.fsmonitorHookVersion", "2"},
		{"update-index", "--fsmonitor"},
		{"update-index", "--fsmonitor-valid", "a.txt"},
	})
	writeFile(t, filepath.Join(owner, "a.txt"), "owner\n")
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")

	changed, err := takeAgentCommits(t, owner, agent)

	require.Error(t, err)
	require.False(t, changed)
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "owner\n")
}

func leavesAnIndexTheFsmonitorWroteAsItIs(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(owner, "b.txt"), "staged\n")
	runSteps(t, owner, [][]string{{"config", "core.fsmonitor", "true"}, {"add", "b.txt"}})
	t.Cleanup(func() { runSteps(t, owner, [][]string{{"fsmonitor--daemon", "stop"}}) })
	runSteps(t, owner, [][]string{{"update-index", "--fsmonitor"}})

	assertTakeLeavesTheStagedChange(t, owner, agent)
}

// assertTakeLeavesTheStagedChange takes an agent commit to a.txt over the owner's staged b.txt.
func assertTakeLeavesTheStagedChange(t *testing.T, owner string, agent string) {
	t.Helper()
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	indexPath := filepath.Join(owner, ".git", "index")
	indexBefore, err := os.ReadFile(indexPath)
	require.NoError(t, err)

	changed, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	require.True(t, changed)
	indexAfter, err := os.ReadFile(indexPath)
	require.NoError(t, err)
	require.Equal(t, indexBefore, indexAfter)
	assertChangedFiles(t, owner, []FileStatus{
		{Path: "a.txt", IndexStatus: ' ', WorktreeStatus: 'M'},
		{Path: "b.txt", IndexStatus: 'M', WorktreeStatus: ' '},
	})
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "agent\n")
}

func showsEveryFileAsNewInARepositoryWithNoCommits(t *testing.T) {
	owner, agent := ownerWithNoCommitsAndAgent(t)

	changed, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	require.True(t, changed)
	assertChangedFiles(t, owner, []FileStatus{
		{Path: "one.txt", IndexStatus: '?', WorktreeStatus: '?'},
		{Path: "two.txt", IndexStatus: '?', WorktreeStatus: '?'},
	})
	oneFile := filepath.Join(owner, "one.txt")
	assertFileHolds(t, oneFile, "one\n")
	twoFile := filepath.Join(owner, "two.txt")
	assertFileHolds(t, twoFile, "two\n")
	index := gitOutput(t, owner, "ls-files", "--stage")
	require.Empty(t, index)
	agentCommit := revParse(t, agent, "HEAD")
	taken := revParse(t, owner, "refs/perusal/taken/heads/main")
	require.Equal(t, agentCommit, taken)
}

// The owner's edit to two.txt survives only a move from the taken commit, whose two.txt the next commit keeps.
func takesTheNextCommitFromTheTakenRefAfterATakeIntoNoCommits(t *testing.T) {
	owner, agent := ownerWithNoCommitsAndAgent(t)
	_, firstErr := takeAgentCommits(t, owner, agent)
	require.NoError(t, firstErr)
	writeFile(t, filepath.Join(owner, "two.txt"), "owner\n")
	writeFile(t, filepath.Join(agent, "one.txt"), "agent again\n")
	commitAll(t, agent, "Second")

	changed, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	require.True(t, changed)
	oneFile := filepath.Join(owner, "one.txt")
	assertFileHolds(t, oneFile, "agent again\n")
	twoFile := filepath.Join(owner, "two.txt")
	assertFileHolds(t, twoFile, "owner\n")
	agentCommit := revParse(t, agent, "HEAD")
	taken := revParse(t, owner, "refs/perusal/taken/heads/main")
	require.Equal(t, agentCommit, taken)
}

func refusesACommitSharingNoHistoryWithTheOwnersHead(t *testing.T) {
	owner, _ := ownerAndAgentCopies(t)
	_, unrelated := ownerWithNoCommitsAndAgent(t)

	ownerDir := openedRepository(t, owner).Dir

	changed, err := takeAgentCommits(t, owner, unrelated)

	require.ErrorContains(t, err, "find where the agent's main branched from "+ownerDir)
	require.False(t, changed)
	assertChangedFiles(t, owner, []FileStatus{})
}

// The owner's repository has no commits, and the agent's has one adding one.txt and two.txt.
func ownerWithNoCommitsAndAgent(t *testing.T) (string, string) {
	t.Helper()
	useTestIdentity(t)
	owner := t.TempDir()
	agent := t.TempDir()
	writeFile(t, filepath.Join(agent, "one.txt"), "one\n")
	writeFile(t, filepath.Join(agent, "two.txt"), "two\n")
	runSteps(t, owner, [][]string{{"init", "--initial-branch=main", owner}})
	runSteps(t, agent, [][]string{{"init", "--initial-branch=main", agent}})
	commitAll(t, agent, "Start")
	return owner, agent
}

func refusesACommitWritingOverMaximumTakenBytes(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	blob := gitOutputFromInput(t, agent, strings.Repeat("0", maximumTakenBytes+1), "hash-object", "-w", "--stdin")
	tree := gitOutputFromInput(t, agent, "100644 blob "+blob+"\tlarge.txt\n", "mktree")
	commit := strings.TrimSpace(gitOutput(t, agent, "commit-tree", tree, "-p", "HEAD", "-m", "Add large.txt"))
	runSteps(t, agent, [][]string{{"update-ref", "refs/heads/main", commit}})

	changed, err := takeAgentCommits(t, owner, agent)

	require.ErrorIs(t, err, ErrTakenCommitsTooLarge)
	require.False(t, changed)
	assertChangedFiles(t, owner, []FileStatus{})
}

func TestAddWorkTreeFromAgent(t *testing.T) {
	t.Run("addsTheAgentsBranchAtItsBase", addsTheAgentsBranchAtItsBase)
	t.Run("refusesADetachedHead", refusesADetachedHead)
}

func addsTheAgentsBranchAtItsBase(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	branchPoint := revParse(t, agent, "HEAD")
	runSteps(t, agent, [][]string{{"switch", "--create", "claude/x"}})
	writeFile(t, filepath.Join(agent, "agent.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	writeFile(t, filepath.Join(owner, "a.txt"), "moved on\n")
	commitAll(t, owner, "Origin moves on")
	runSteps(t, owner, [][]string{{"push", "origin", "main"}})
	workTree := filepath.Join(t.TempDir(), "claude-x")
	agentHead := readAgentHead(t, agent)

	base, err := Repository{Dir: owner}.AddWorkTreeFromAgent(context.Background(), agent, agentHead, workTree)

	require.NoError(t, err)
	require.Equal(t, branchPoint, base)
	workTreeHead := revParse(t, workTree, "HEAD")
	require.Equal(t, branchPoint, workTreeHead)
	branchOutput := gitOutput(t, workTree, "branch", "--show-current")
	branch := strings.TrimSpace(branchOutput)
	require.Equal(t, "claude/x", branch)
	_, takeErr := takeAgentCommits(t, workTree, agent)
	require.NoError(t, takeErr)
	agentFile := filepath.Join(workTree, "agent.txt")
	assertFileHolds(t, agentFile, "agent\n")
}

func refusesADetachedHead(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	runSteps(t, agent, [][]string{{"switch", "--detach", "HEAD"}})
	workTree := filepath.Join(t.TempDir(), "detached")
	agentHead := readAgentHead(t, agent)

	_, err := Repository{Dir: owner}.AddWorkTreeFromAgent(context.Background(), agent, agentHead, workTree)

	require.ErrorContains(t, err, "detached HEAD")
	_, statErr := os.Stat(workTree)
	require.ErrorIs(t, statErr, fs.ErrNotExist)
}

// Both are clones of a bare origin, as the laptop's and the VM's are clones from GitHub.
func ownerAndAgentClonesOfOrigin(t *testing.T) (string, string) {
	t.Helper()
	origin, _ := ownerAndAgentCopies(t)
	bare := filepath.Join(t.TempDir(), "origin.git")
	owner := filepath.Join(t.TempDir(), "owner")
	agent := filepath.Join(t.TempDir(), "agent")
	runSteps(t, origin, [][]string{
		{"clone", "--bare", origin, bare},
		{"clone", bare, owner},
		{"clone", bare, agent},
	})
	return owner, agent
}

func TestReadAgentHeads(t *testing.T) {
	_, agent := ownerAndAgentCopies(t)
	notAClone := t.TempDir()

	heads, err := ReadAgentHeads(context.Background(), runLocalScript, []string{notAClone, agent})

	require.NoError(t, err)
	require.ErrorContains(t, heads[0].Err, notAClone)
	agentCommit := revParse(t, agent, "HEAD")
	want := AgentHead{Commit: agentCommit, Branch: "refs/heads/main"}
	require.Equal(t, want, heads[1])
}

func showsTheAgentsCommitAsUnstagedChanges(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	ownerHead := revParse(t, owner, "HEAD")
	runSteps(t, agent, [][]string{{"switch", "--create", "claude/x"}})
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	writeFile(t, filepath.Join(agent, "new.txt"), "new\n")
	removeFile(t, filepath.Join(agent, "b.txt"))
	commitAll(t, agent, "Agent")

	changed, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	require.True(t, changed)
	assertChangedFiles(t, owner, []FileStatus{
		{Path: "a.txt", IndexStatus: ' ', WorktreeStatus: 'M'},
		{Path: "b.txt", IndexStatus: ' ', WorktreeStatus: 'D'},
		{Path: "new.txt", IndexStatus: '?', WorktreeStatus: '?'},
	})
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "agent\n")
	ownerHeadAfter := revParse(t, owner, "HEAD")
	require.Equal(t, ownerHead, ownerHeadAfter)
}

func takesOnlyWhatTheNextCommitChangesAfterTheOwnerCommits(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "First")
	_, firstErr := takeAgentCommits(t, owner, agent)
	require.NoError(t, firstErr)
	commitAll(t, owner, "Owner takes the first")
	writeFile(t, filepath.Join(agent, "b.txt"), "agent\n")
	commitAll(t, agent, "Second")

	_, err := takeAgentCommits(t, owner, agent)

	require.NoError(t, err)
	assertChangedFiles(t, owner, []FileStatus{{Path: "b.txt", IndexStatus: ' ', WorktreeStatus: 'M'}})
}

func refusesACommitOverAFileTheOwnerEdited(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "First")
	_, firstErr := takeAgentCommits(t, owner, agent)
	require.NoError(t, firstErr)
	writeFile(t, filepath.Join(owner, "a.txt"), "owner\n")
	writeFile(t, filepath.Join(agent, "a.txt"), "agent again\n")
	writeFile(t, filepath.Join(agent, "b.txt"), "agent\n")
	commitAll(t, agent, "Second")

	changed, err := takeAgentCommits(t, owner, agent)

	require.ErrorContains(t, err, "a.txt")
	require.False(t, changed)
	aFile := filepath.Join(owner, "a.txt")
	assertFileHolds(t, aFile, "owner\n")
	bFile := filepath.Join(owner, "b.txt")
	assertFileHolds(t, bFile, "b\n")
	var takeErr *TakeError
	require.ErrorAs(t, err, &takeErr)
	require.Equal(t, []string{aFile, bFile}, takeErr.ChangedPaths)
}

func skipsTheFetchWhenTheAgentsHeadIsTaken(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	_, firstErr := takeAgentCommits(t, owner, agent)
	require.NoError(t, firstErr)
	missing := filepath.Join(t.TempDir(), "missing")
	agentHead := readAgentHead(t, agent)

	changed, err := openedRepository(t, owner).TakeAgentCommits(context.Background(), missing, agentHead)

	require.NoError(t, err)
	require.False(t, changed)
	assertChangedFiles(t, owner, []FileStatus{{Path: "a.txt", IndexStatus: ' ', WorktreeStatus: 'M'}})
}

func refusesACommitNamingAPathInDotGit(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	blob := gitOutputFromInput(t, agent, "[core]\n\thooksPath = planted\n", "hash-object", "-w", "--stdin")
	dotGit := gitOutputFromInput(t, agent, "100644 blob "+blob+"\tconfig\n", "mktree")
	tree := gitOutputFromInput(t, agent, "040000 tree "+dotGit+"\t.git\n", "mktree")
	commit := strings.TrimSpace(gitOutput(t, agent, "commit-tree", tree, "-p", "HEAD", "-m", "Plant .git/config"))
	runSteps(t, agent, [][]string{{"update-ref", "refs/heads/main", commit}})

	changed, err := takeAgentCommits(t, owner, agent)

	require.ErrorContains(t, err, "hasDotgit")
	require.False(t, changed)
	assertChangedFiles(t, owner, []FileStatus{})
}

func takeAgentCommits(t *testing.T, owner string, agent string) (bool, error) {
	t.Helper()
	agentHead := readAgentHead(t, agent)
	return openedRepository(t, owner).TakeAgentCommits(context.Background(), agent, agentHead)
}

func readAgentHead(t *testing.T, agent string) AgentHead {
	t.Helper()
	heads, err := ReadAgentHeads(context.Background(), runLocalScript, []string{agent})
	require.NoError(t, err)
	return heads[0]
}

func commitAll(t *testing.T, dir string, message string) {
	t.Helper()
	runSteps(t, dir, [][]string{{"add", "--all"}, {"commit", "--message", message}})
}

// The agent's copy is a clone, as the VM's repositories are clones of the owner's from GitHub.
func ownerAndAgentCopies(t *testing.T) (string, string) {
	t.Helper()
	useTestIdentity(t)
	owner := t.TempDir()
	agent := filepath.Join(t.TempDir(), "agent")
	writeFile(t, filepath.Join(owner, "a.txt"), "a\n")
	writeFile(t, filepath.Join(owner, "b.txt"), "b\n")
	writeFile(t, filepath.Join(owner, ".gitignore"), "*.log\n")
	runSteps(t, owner, [][]string{
		{"init", "--initial-branch=main", owner},
		{"add", "a.txt", "b.txt", ".gitignore"},
		{"commit", "--message", "Start"},
		{"clone", owner, agent},
	})
	return owner, agent
}

// pwsh.exe stands in for the VM's ssh login shell, as agenthost.Session.Run runs a script there.
func runLocalScript(ctx context.Context, script string) ([]byte, error) {
	command := exec.CommandContext(ctx, "pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return output, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return output, nil
}

func gitOutputFromInput(t *testing.T, dir string, input string, args ...string) string {
	t.Helper()
	output, err := runGit(context.Background(), Repository{Dir: dir}, args, input, []string{})
	require.NoError(t, err)
	return strings.TrimSpace(string(output))
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	err := os.Remove(path)
	require.NoError(t, err)
}

func assertChangedFiles(t *testing.T, dir string, want []FileStatus) {
	t.Helper()
	workTree, err := Repository{Dir: dir}.Status(context.Background())
	require.NoError(t, err)
	require.Equal(t, want, workTree.Files)
}

func TestReadAgentWorkTree(t *testing.T) {
	t.Run("readsAMissingCopyAsNotExisting", readsAMissingCopyAsNotExisting)
	t.Run("readsAnUntrackedFileAsUncommitted", readsAnUntrackedFileAsUncommitted)
	t.Run("readsACleanCopyWithItsHead", readsACleanCopyWithItsHead)
}

func readsAMissingCopyAsNotExisting(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	agentWorkTree, err := ReadAgentWorkTree(context.Background(), runLocalScript, missing)

	require.NoError(t, err)
	want := AgentWorkTree{Dir: missing}
	require.Equal(t, want, agentWorkTree)
}

func readsAnUntrackedFileAsUncommitted(t *testing.T) {
	_, agent := ownerAndAgentCopies(t)
	dirty := filepath.Join(t.TempDir(), "dirty")
	runSteps(t, agent, [][]string{{"worktree", "add", "-b", "dirty", dirty}})
	writeFile(t, filepath.Join(dirty, "new.txt"), "new\n")
	head := revParse(t, agent, "HEAD")

	agentWorkTree, err := ReadAgentWorkTree(context.Background(), runLocalScript, dirty)

	require.NoError(t, err)
	want := AgentWorkTree{Dir: dirty, Exists: true, Uncommitted: true,
		Head: AgentHead{Commit: head, Branch: "refs/heads/dirty"}}
	require.Equal(t, want, agentWorkTree)
}

func readsACleanCopyWithItsHead(t *testing.T) {
	_, agent := ownerAndAgentCopies(t)
	head := revParse(t, agent, "HEAD")

	agentWorkTree, err := ReadAgentWorkTree(context.Background(), runLocalScript, agent)

	require.NoError(t, err)
	want := AgentWorkTree{Dir: agent, Exists: true, Head: AgentHead{Commit: head, Branch: "refs/heads/main"}}
	require.Equal(t, want, agentWorkTree)
}

func TestHasTaken(t *testing.T) {
	t.Run("isTrueForACommitInTheOwnersBranch", isTrueForACommitInTheOwnersBranch)
	t.Run("isTrueForTheCommitTheLastTakeTook", isTrueForTheCommitTheLastTakeTook)
	t.Run("isFalseForACommitTheOwnerLacks", isFalseForACommitTheOwnerLacks)
	t.Run("isFalseForAFetchedCommitOutsideTheOwnersBranch", isFalseForAFetchedCommitOutsideTheOwnersBranch)
}

func isTrueForACommitInTheOwnersBranch(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	agentHead := readAgentHead(t, agent)

	taken, err := Repository{Dir: owner}.HasTaken(context.Background(), agentHead)

	require.NoError(t, err)
	require.True(t, taken)
}

func isTrueForTheCommitTheLastTakeTook(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	_, takeErr := takeAgentCommits(t, owner, agent)
	require.NoError(t, takeErr)
	agentHead := readAgentHead(t, agent)

	taken, err := Repository{Dir: owner}.HasTaken(context.Background(), agentHead)

	require.NoError(t, err)
	require.True(t, taken)
}

func isFalseForACommitTheOwnerLacks(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	agentHead := readAgentHead(t, agent)

	taken, err := Repository{Dir: owner}.HasTaken(context.Background(), agentHead)

	require.NoError(t, err)
	require.False(t, taken)
}

func isFalseForAFetchedCommitOutsideTheOwnersBranch(t *testing.T) {
	owner, agent := ownerAndAgentCopies(t)
	writeFile(t, filepath.Join(agent, "a.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	runSteps(t, owner, [][]string{{"fetch", agent, "main:refs/fetched/main"}})
	agentHead := readAgentHead(t, agent)

	taken, err := Repository{Dir: owner}.HasTaken(context.Background(), agentHead)

	require.NoError(t, err)
	require.False(t, taken)
}

func TestRemoveAgentWorkTree(t *testing.T) {
	t.Run("removesTheCopyAndItsBranch", removesTheCopyAndItsBranch)
	t.Run("refusesACopyWhoseHeadMovedSinceItWasRead", refusesACopyWhoseHeadMovedSinceItWasRead)
}

func removesTheCopyAndItsBranch(t *testing.T) {
	agent, side := cloneWithSideWorkTree(t)
	agentWorkTree, readErr := ReadAgentWorkTree(context.Background(), runLocalScript, side)
	require.NoError(t, readErr)

	err := RemoveAgentWorkTree(context.Background(), runLocalScript, agent, agentWorkTree)

	require.NoError(t, err)
	assertSideWorkTreeAndRefsGone(t, agent, side)
}

func refusesACopyWhoseHeadMovedSinceItWasRead(t *testing.T) {
	agent, side := cloneWithSideWorkTree(t)
	agentWorkTree, readErr := ReadAgentWorkTree(context.Background(), runLocalScript, side)
	require.NoError(t, readErr)
	writeFile(t, filepath.Join(side, "side.txt"), "side\n")
	commitAll(t, side, "Side")
	moved := revParse(t, side, "HEAD")

	err := RemoveAgentWorkTree(context.Background(), runLocalScript, agent, agentWorkTree)

	require.ErrorContains(t, err, "HEAD moved to "+moved)
	sideFile := filepath.Join(side, "side.txt")
	assertFileHolds(t, sideFile, "side\n")
}

func TestFetchAgentCopies(t *testing.T) {
	t.Run("fetchesOriginAndReportsTheCopyBehind", fetchesOriginAndReportsTheCopyBehind)
	t.Run("leavesACopyAtTheCommitUnfetched", leavesACopyAtTheCommitUnfetched)
	t.Run("leavesALinkedWorkTreeAtTheCommitUnfetched", leavesALinkedWorkTreeAtTheCommitUnfetched)
	t.Run("reportsAMissingCopy", reportsAMissingCopy)
	t.Run("fetchesACloneAndItsWorkTreeWithoutALockFailure", fetchesACloneAndItsWorkTreeWithoutALockFailure)
	t.Run("reportsAFailedFetchInItsCopyOnly", reportsAFailedFetchInItsCopyOnly)
	t.Run("reportsACopyWithChangesAsNotBehind", reportsACopyWithChangesAsNotBehind)
	t.Run("reportsACopyWithNoGitDirAsFailed", reportsACopyWithNoGitDirAsFailed)
}

func fetchesOriginAndReportsTheCopyBehind(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: false, AtCommit: false, Behind: true, Err: nil}}, fetches)
	originMain := revParse(t, agent, "origin/main")
	require.Equal(t, pushed, originMain)
}

func leavesACopyAtTheCommitUnfetched(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	agentHead := revParse(t, agent, "HEAD")
	pushOwnerCommit(t, owner)

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: agentHead}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: false, AtCommit: true, Behind: false, Err: nil}}, fetches)
	originMain := revParse(t, agent, "origin/main")
	require.Equal(t, agentHead, originMain)
}

func leavesALinkedWorkTreeAtTheCommitUnfetched(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	side := filepath.Join(t.TempDir(), "side")
	runSteps(t, agent, [][]string{{"worktree", "add", "-b", "side", side}, {"pack-refs", "--all"}})
	sideHead := revParse(t, side, "HEAD")
	pushOwnerCommit(t, owner)

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: side, Branch: "side", Commit: sideHead}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: false, AtCommit: true, Behind: false, Err: nil}}, fetches)
	originMain := revParse(t, agent, "origin/main")
	require.Equal(t, sideHead, originMain)
}

func reportsAMissingCopy(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: missing, Branch: "main", Commit: "0123456"}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: true, AtCommit: false, Behind: false, Err: nil}}, fetches)
}

func fetchesACloneAndItsWorkTreeWithoutALockFailure(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	side := filepath.Join(t.TempDir(), "side")
	runSteps(t, agent, [][]string{{"worktree", "add", "-b", "side", side}})
	pushed := pushOwnerCommit(t, owner)

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}, {Dir: side, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: false, AtCommit: false, Behind: true, Err: nil},
		{Missing: false, AtCommit: false, Behind: false, Err: nil}}, fetches)
	originMain := revParse(t, side, "origin/main")
	require.Equal(t, pushed, originMain)
}

func reportsAFailedFetchInItsCopyOnly(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	_, broken := ownerAndAgentClonesOfOrigin(t)
	runSteps(t, broken, [][]string{{"remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing")}})
	pushed := pushOwnerCommit(t, owner)

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: broken, Branch: "main", Commit: pushed}, {Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Len(t, fetches, 2)
	require.ErrorContains(t, fetches[0].Err, "fetch origin in the agent's copy "+broken+": git fetch origin exited with")
	require.NoError(t, fetches[1].Err)
	originMain := revParse(t, agent, "origin/main")
	require.Equal(t, pushed, originMain)
}

func reportsACopyWithChangesAsNotBehind(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)
	writeFile(t, filepath.Join(agent, "agent.txt"), "agent\n")

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFetch{{Missing: false, AtCommit: false, Behind: false, Err: nil}}, fetches)
}

func reportsACopyWithNoGitDirAsFailed(t *testing.T) {
	notACopy := t.TempDir()

	fetches, err := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: notACopy, Branch: "main", Commit: "0123456"}})

	require.NoError(t, err)
	require.Len(t, fetches, 1)
	require.ErrorContains(t, fetches[0].Err, "fetch origin in the agent's copy "+notACopy+": it has no .git folder or file")
}

func TestFastForwardAgentCopies(t *testing.T) {
	t.Run("movesABehindCopyToTheCommit", movesABehindCopyToTheCommit)
	t.Run("skipsACopyWithItsOwnCommit", skipsACopyWithItsOwnCommit)
	t.Run("skipsACopyLackingTheCommit", skipsACopyLackingTheCommit)
	t.Run("skipsACopyThatChangedAfterTheFetch", skipsACopyThatChangedAfterTheFetch)
}

func movesABehindCopyToTheCommit(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)
	runSteps(t, agent, [][]string{{"fetch", "origin"}})

	fastForwards, err := FastForwardAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFastForward{{Merged: true, Err: nil}}, fastForwards)
	agentHead := revParse(t, agent, "HEAD")
	require.Equal(t, pushed, agentHead)
}

func skipsACopyWithItsOwnCommit(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)
	writeFile(t, filepath.Join(agent, "agent.txt"), "agent\n")
	commitAll(t, agent, "Agent")
	runSteps(t, agent, [][]string{{"fetch", "origin"}})
	before := revParse(t, agent, "HEAD")

	fastForwards, err := FastForwardAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFastForward{{Merged: false, Err: nil}}, fastForwards)
	agentHead := revParse(t, agent, "HEAD")
	require.Equal(t, before, agentHead)
}

func skipsACopyLackingTheCommit(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)
	before := revParse(t, agent, "HEAD")

	fastForwards, err := FastForwardAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFastForward{{Merged: false, Err: nil}}, fastForwards)
	agentHead := revParse(t, agent, "HEAD")
	require.Equal(t, before, agentHead)
}

func skipsACopyThatChangedAfterTheFetch(t *testing.T) {
	owner, agent := ownerAndAgentClonesOfOrigin(t)
	pushed := pushOwnerCommit(t, owner)
	fetches, fetchErr := FetchAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})
	require.NoError(t, fetchErr)
	require.True(t, fetches[0].Behind)
	writeFile(t, filepath.Join(agent, "agent.txt"), "agent\n")
	before := revParse(t, agent, "HEAD")

	fastForwards, err := FastForwardAgentCopies(context.Background(), runLocalScript,
		[]AgentCopyTarget{{Dir: agent, Branch: "main", Commit: pushed}})

	require.NoError(t, err)
	require.Equal(t, []AgentCopyFastForward{{Merged: false, Err: nil}}, fastForwards)
	agentHead := revParse(t, agent, "HEAD")
	require.Equal(t, before, agentHead)
}

func pushOwnerCommit(t *testing.T, owner string) string {
	t.Helper()
	writeFile(t, filepath.Join(owner, "a.txt"), "owner\n")
	commitAll(t, owner, "Owner")
	runSteps(t, owner, [][]string{{"push", "origin", "main"}})
	return revParse(t, owner, "HEAD")
}
