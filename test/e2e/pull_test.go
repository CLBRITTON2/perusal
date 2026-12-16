//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestPull(t *testing.T) {
	t.Run("pullFastForwardsABranchThatIsBehind", pullFastForwardsABranchThatIsBehind)
	t.Run("syncAllPullsOnlyTheCleanRowsThatAreOnlyBehind", syncAllPullsOnlyTheCleanRowsThatAreOnlyBehind)
	t.Run("syncAllShowsAFailedFetchAndSyncsTheOtherRows", syncAllShowsAFailedFetchAndSyncsTheOtherRows)
	t.Run("syncAllPullsACloneAndItsWorkTreeWhoseBranchesAllMoved", syncAllPullsACloneAndItsWorkTreeWhoseBranchesAllMoved)
	t.Run("syncAllPullsAWorkTreeTrackingAnotherRemoteThanItsClone",
		syncAllPullsAWorkTreeTrackingAnotherRemoteThanItsClone)
	t.Run("rebaseMovesABranchOntoTheDefaultBranch", rebaseMovesABranchOntoTheDefaultBranch)
	t.Run("cherryPickPutsAWorkTreeBranchsCommitOnMain", cherryPickPutsAWorkTreeBranchsCommitOnMain)
	t.Run("pullFromAMissingRemoteShowsGitsError", pullFromAMissingRemoteShowsGitsError)
	t.Run("syncAllWithNothingNewKeepsTheRowsThenPullsANewCommit",
		syncAllWithNothingNewKeepsTheRowsThenPullsANewCommit)
}

func pullFastForwardsABranchThatIsBehind(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	pushedCommit := testutil.PushCommitFromAnotherClone(t, bare, "remote.txt")
	testutil.GitOutput(t, clone, "fetch")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "clean  ↓1")
	perusal.SendKeys(t, "p")
	perusal.WaitForText(t, "pulled project")
	head := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, head)
}

func syncAllPullsOnlyTheCleanRowsThatAreOnlyBehind(t *testing.T) {
	ownerDir := t.TempDir()
	project := filepath.Join(ownerDir, "project")
	projectBare := testutil.CloneThroughBareOrigin(t, project)
	projectCommit := testutil.PushCommitFromAnotherClone(t, projectBare, "remote.txt")
	changed := filepath.Join(ownerDir, "changed")
	changedBare := testutil.CloneThroughBareOrigin(t, changed)
	testutil.PushCommitFromAnotherClone(t, changedBare, "remote.txt")
	testutil.WriteFile(t, filepath.Join(changed, "local.txt"), "local\n")
	changedHead := testutil.GitOutput(t, changed, "rev-parse", "HEAD")
	ahead := filepath.Join(ownerDir, "ahead")
	aheadBare := testutil.CloneThroughBareOrigin(t, ahead)
	testutil.PushCommitFromAnotherClone(t, aheadBare, "remote.txt")
	aheadHead := testutil.CommitNewFile(t, ahead, "local.txt")
	finished := filepath.Join(ownerDir, "finished")
	finishedBare := testutil.CloneThroughBareOrigin(t, finished)
	testutil.GitOutput(t, finished, "switch", "--create", "feature")
	finishedHead := testutil.CommitNewFile(t, finished, "feature.txt")
	testutil.GitOutput(t, finished, "push", "--set-upstream", "origin", "feature")
	testutil.GitOutput(t, finished, "push", "origin", "feature:main")
	testutil.GitOutput(t, finished, "push", "origin", "--delete", "feature")
	testutil.PushCommitFromAnotherClone(t, finishedBare, "remote.txt")
	for _, clone := range []string{project, changed, ahead, finished} {
		testutil.DenyGuestWritesToGitDir(t, clone)
	}
	perusal := startPerusalOnTheOverview(t, ownerDir, project, 160, "repositories")
	perusal.WaitForTextGone(t, "loading...")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project, skipped 1 with changes")
	projectHeadAfterSync := testutil.GitOutput(t, project, "rev-parse", "HEAD")
	require.Equal(t, projectCommit, projectHeadAfterSync)
	changedHeadAfterSync := testutil.GitOutput(t, changed, "rev-parse", "HEAD")
	require.Equal(t, changedHead, changedHeadAfterSync)
	aheadHeadAfterSync := testutil.GitOutput(t, ahead, "rev-parse", "HEAD")
	require.Equal(t, aheadHead, aheadHeadAfterSync)
	finishedHeadAfterSync := testutil.GitOutput(t, finished, "rev-parse", "HEAD")
	require.Equal(t, finishedHead, finishedHeadAfterSync)
	finishedBranch := testutil.GitOutput(t, finished, "branch", "--show-current")
	require.Equal(t, "feature", finishedBranch)
}

func syncAllShowsAFailedFetchAndSyncsTheOtherRows(t *testing.T) {
	ownerDir := t.TempDir()
	project := filepath.Join(ownerDir, "project")
	projectBare := testutil.CloneThroughBareOrigin(t, project)
	projectCommit := testutil.PushCommitFromAnotherClone(t, projectBare, "remote.txt")
	broken := filepath.Join(ownerDir, "broken")
	brokenBare := testutil.CloneThroughBareOrigin(t, broken)
	brokenWorkTree := filepath.Join(ownerDir, "broken-feature")
	testutil.GitOutput(t, broken, "worktree", "add", "-b", "feature", brokenWorkTree)
	err := os.RemoveAll(brokenBare)
	require.NoError(t, err)
	testutil.DenyGuestWritesToGitDir(t, project)
	testutil.DenyGuestWritesToGitDir(t, broken)
	// The footer is one line, cut at the screen width, and git names both temp dirs in each failure.
	perusal := startPerusalOnTheOverview(t, ownerDir, project, 1200, "repositories")
	perusal.WaitForTextGone(t, "loading...")
	perusal.SendKeys(t, "F")
	screen := perusal.WaitForText(t, "sync failed: run git fetch --porcelain --prune origin in "+filepath.ToSlash(broken))
	require.Equal(t, 1, strings.Count(screen, "run git fetch"))
	projectHead := testutil.GitOutput(t, project, "rev-parse", "HEAD")
	require.Equal(t, projectCommit, projectHead)
}

// A clone and its work tree fetching at once both update every moved remote ref, and git fails one of them with
// cannot lock ref.
func syncAllPullsACloneAndItsWorkTreeWhoseBranchesAllMoved(t *testing.T) {
	clone, workTree := cloneWithLinkedWorkTreeOnFeature(t)
	ownerDir := filepath.Dir(clone)
	testutil.GitOutput(t, workTree, "push", "--set-upstream", "origin", "feature")
	testutil.GitOutput(t, clone, "push", "origin", "main:b1", "main:b2", "main:b3", "main:b4")
	testutil.GitOutput(t, clone, "fetch")
	origin := testutil.GitOutput(t, clone, "remote", "get-url", "origin")
	otherClone := t.TempDir()
	testutil.GitOutput(t, otherClone, "clone", origin, otherClone)
	pushedCommit := testutil.CommitNewFile(t, otherClone, "remote.txt")
	testutil.GitOutput(t, otherClone, "push", "origin", "HEAD:main", "HEAD:feature", "HEAD:b1", "HEAD:b2", "HEAD:b3",
		"HEAD:b4")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "repositories")
	perusal.WaitForTextGone(t, "loading...")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project, project-feature")
	cloneHead := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, cloneHead)
	workTreeHead := testutil.GitOutput(t, workTree, "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, workTreeHead)
}

// Sync all fetches the clone's remotes in the clone's first row, so the work tree's remote must be fetched there too.
func syncAllPullsAWorkTreeTrackingAnotherRemoteThanItsClone(t *testing.T) {
	clone, workTree := cloneWithLinkedWorkTreeOnFeature(t)
	ownerDir := filepath.Dir(clone)
	origin := testutil.GitOutput(t, clone, "remote", "get-url", "origin")
	fork := filepath.Join(t.TempDir(), "fork.git")
	testutil.GitOutput(t, clone, "clone", "--bare", origin, fork)
	testutil.GitOutput(t, clone, "remote", "add", "fork", fork)
	testutil.GitOutput(t, workTree, "push", "--set-upstream", "fork", "feature")
	otherClone := t.TempDir()
	testutil.GitOutput(t, otherClone, "clone", origin, otherClone)
	pushedCommit := testutil.CommitNewFile(t, otherClone, "remote.txt")
	testutil.GitOutput(t, otherClone, "push", "origin", "HEAD:main")
	testutil.GitOutput(t, otherClone, "push", fork, "HEAD:feature")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "repositories")
	perusal.WaitForTextGone(t, "loading...")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project, project-feature")
	cloneHead := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, cloneHead)
	workTreeHead := testutil.GitOutput(t, workTree, "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, workTreeHead)
}

// The branch is not fetched before R, so the rebase fetches the pushed commit itself.
func rebaseMovesABranchOntoTheDefaultBranch(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.GitOutput(t, clone, "switch", "--create", "feature", "--no-track", "origin/main")
	testutil.CommitNewFile(t, clone, "feature.txt")
	pushedCommit := testutil.PushCommitFromAnotherClone(t, bare, "remote.txt")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "↑1 unpublished")
	perusal.SendKeys(t, "R")
	perusal.WaitForText(t, "rebased project onto origin/main")
	base := testutil.GitOutput(t, clone, "rev-parse", "HEAD~1")
	require.Equal(t, pushedCommit, base)
	subject := testutil.GitOutput(t, clone, "log", "-1", "--format=%s")
	require.Equal(t, "Add feature.txt", subject)
}

func cherryPickPutsAWorkTreeBranchsCommitOnMain(t *testing.T) {
	clone, workTree := cloneWithLinkedWorkTreeOnFeature(t)
	ownerDir := filepath.Dir(clone)
	testutil.CommitNewFile(t, workTree, "feature.txt")
	featureTree := testutil.GitOutput(t, workTree, "rev-parse", "HEAD^{tree}")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, workTree, 160, "↑1 unpublished")
	perusal.SendKeys(t, "C")
	perusal.WaitForText(t, "cherry-pick feature onto main")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "cherry-picked 1 commit from feature onto main in project")
	mainSubject := testutil.GitOutput(t, clone, "log", "-1", "--format=%s", "main")
	require.Equal(t, "Add feature.txt", mainSubject)
	mainTree := testutil.GitOutput(t, clone, "rev-parse", "main^{tree}")
	require.Equal(t, featureTree, mainTree)
}

func pullFromAMissingRemoteShowsGitsError(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	err := os.RemoveAll(bare)
	require.NoError(t, err)
	testutil.DenyGuestWritesToGitDir(t, clone)
	// The footer is one line, cut at the screen width, and git names both temp dirs in it.
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 320, "nothing to pull")
	perusal.SendKeys(t, "p")
	perusal.WaitForText(t, "does not appear to be a git repository")
}

// alpha's status poll runs during the sync too, so its status calls are left out.
func syncAllWithNothingNewKeepsTheRowsThenPullsANewCommit(t *testing.T) {
	ownerDir := t.TempDir()
	bravoBare := ""
	for name, linkedCount := range map[string]int{"alpha": 3, "bravo": 2, "charlie": 2} {
		clone := filepath.Join(ownerDir, name)
		bare := testutil.CloneThroughBareOrigin(t, clone)
		if name == "bravo" {
			bravoBare = bare
		}
		for index := range linkedCount {
			branch := name + "-" + strconv.Itoa(index)
			testutil.GitOutput(t, clone, "worktree", "add", "-b", branch, filepath.Join(ownerDir, branch))
		}
		testutil.GitOutput(t, filepath.Join(ownerDir, name+"-0"), "push", "--set-upstream", "origin", name+"-0")
		testutil.DenyGuestWritesToGitDir(t, clone)
	}
	traceDir := traceGitProcesses(t)
	perusal := startTracedPerusalOnTheOverview(t, ownerDir, traceDir, "charlie-1")
	tracedBefore := traceFiles(t, traceDir)

	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, nothing to pull")
	synced := []tracedCommand{}
	for _, command := range tracedGitCommands(t, traceDir, tracedBefore) {
		if command.verb != "status" || filepath.Base(command.workTree) != "alpha" {
			synced = append(synced, command)
		}
	}
	pushedCommit := testutil.PushCommitFromAnotherClone(t, bravoBare, "remote.txt")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled bravo")

	require.LessOrEqual(t, len(synced), 24, "%v", synced)
	bravoHead := testutil.GitOutput(t, filepath.Join(ownerDir, "bravo"), "rev-parse", "HEAD")
	require.Equal(t, pushedCommit, bravoHead)
}

// loadedText shows once the focused row has loaded.
func startPerusalOnTheOverview(t *testing.T, ownerDir string, focusedDir string, width int,
	loadedText string) *testutil.Perusal {
	t.Helper()
	perusal := testutil.StartPerusalFollow(t, ownerDir, focusedDir, width, 40)
	perusal.WaitForText(t, "work tree")
	perusal.SendKeys(t, "o")
	perusal.WaitForText(t, "repositories")
	perusal.WaitForText(t, loadedText)
	return perusal
}
