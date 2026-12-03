//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestPull(t *testing.T) {
	t.Run("pullFastForwardsABranchThatIsBehind", pullFastForwardsABranchThatIsBehind)
	t.Run("fetchUpdatesTheSelectedRepositorysRemoteBranch", fetchUpdatesTheSelectedRepositorysRemoteBranch)
	t.Run("fetchAllUpdatesEveryRepositorysRemoteBranch", fetchAllUpdatesEveryRepositorysRemoteBranch)
	t.Run("rebaseMovesABranchOntoTheDefaultBranch", rebaseMovesABranchOntoTheDefaultBranch)
	t.Run("cherryPickPutsAWorkTreeBranchsCommitOnMain", cherryPickPutsAWorkTreeBranchsCommitOnMain)
	t.Run("pullFromAMissingRemoteShowsGitsError", pullFromAMissingRemoteShowsGitsError)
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

func fetchUpdatesTheSelectedRepositorysRemoteBranch(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	head := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	pushedCommit := testutil.PushCommitFromAnotherClone(t, bare, "remote.txt")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "nothing to pull")
	perusal.SendKeys(t, "f")
	perusal.WaitForText(t, "fetched project")
	perusal.WaitForText(t, "main ↓1")
	remoteMain := testutil.GitOutput(t, clone, "rev-parse", "origin/main")
	require.Equal(t, pushedCommit, remoteMain)
	headAfterFetch := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	require.Equal(t, head, headAfterFetch)
}

func fetchAllUpdatesEveryRepositorysRemoteBranch(t *testing.T) {
	ownerDir := t.TempDir()
	project := filepath.Join(ownerDir, "project")
	projectBare := testutil.CloneThroughBareOrigin(t, project)
	tools := filepath.Join(ownerDir, "tools")
	toolsBare := testutil.CloneThroughBareOrigin(t, tools)
	projectCommit := testutil.PushCommitFromAnotherClone(t, projectBare, "remote.txt")
	toolsCommit := testutil.PushCommitFromAnotherClone(t, toolsBare, "remote.txt")
	testutil.DenyGuestWritesToGitDir(t, project)
	testutil.DenyGuestWritesToGitDir(t, tools)
	perusal := startPerusalOnTheOverview(t, ownerDir, project, 160, "nothing to pull")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "fetched every repository")
	projectRemoteMain := testutil.GitOutput(t, project, "rev-parse", "origin/main")
	require.Equal(t, projectCommit, projectRemoteMain)
	toolsRemoteMain := testutil.GitOutput(t, tools, "rev-parse", "origin/main")
	require.Equal(t, toolsCommit, toolsRemoteMain)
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
