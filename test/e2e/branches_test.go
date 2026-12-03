//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestBranches(t *testing.T) {
	t.Run("enterSwitchesToTheSelectedBranch", enterSwitchesToTheSelectedBranch)
	t.Run("newBranchStartsAtTheDefaultBranch", newBranchStartsAtTheDefaultBranch)
	t.Run("confirmedDeleteRemovesTheSelectedBranch", confirmedDeleteRemovesTheSelectedBranch)
	t.Run("fetchUpdatesTheRemoteBranches", fetchUpdatesTheRemoteBranches)
}

func enterSwitchesToTheSelectedBranch(t *testing.T) {
	clone, perusal := startPerusalWithFeatureSelected(t)
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "switched to feature")
	currentBranch := testutil.GitOutput(t, clone, "branch", "--show-current")
	require.Equal(t, "feature", currentBranch)
}

// The local commit puts HEAD ahead of origin/main, so a branch started at HEAD fails the check.
func newBranchStartsAtTheDefaultBranch(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	testutil.CloneThroughBareOrigin(t, clone)
	testutil.CommitNewFile(t, clone, "local.txt")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "main ↑1")
	perusal.SendKeys(t, "b")
	perusal.WaitForText(t, "origin/main")
	perusal.SendKeys(t, "n")
	perusal.WaitForText(t, "new branch from origin/main")
	perusal.SendKeys(t, "topic\r")
	perusal.WaitForText(t, "switched to topic")
	currentBranch := testutil.GitOutput(t, clone, "branch", "--show-current")
	require.Equal(t, "topic", currentBranch)
	topicHead := testutil.GitOutput(t, clone, "rev-parse", "topic")
	defaultHead := testutil.GitOutput(t, clone, "rev-parse", "origin/main")
	require.Equal(t, defaultHead, topicHead)
}

func confirmedDeleteRemovesTheSelectedBranch(t *testing.T) {
	clone, perusal := startPerusalWithFeatureSelected(t)
	perusal.SendKeys(t, "D")
	perusal.WaitForText(t, "delete feature")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "deleted feature")
	branches := testutil.GitOutput(t, clone, "branch", "--format=%(refname:short)")
	require.Equal(t, "main", branches)
}

func fetchUpdatesTheRemoteBranches(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	pushedCommit := testutil.PushCommitFromAnotherClone(t, bare, "remote.txt")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "1 branch")
	perusal.SendKeys(t, "b")
	perusal.WaitForText(t, "origin/main")
	perusal.SendKeys(t, "f")
	perusal.WaitForText(t, "✓ fetched")
	perusal.WaitForText(t, "main ↓1")
	remoteMain := testutil.GitOutput(t, clone, "rev-parse", "origin/main")
	require.Equal(t, pushedCommit, remoteMain)
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "n new")
	perusal.WaitForText(t, "c commit")
}

// feature sorts above main, the current branch the list opens on, so k selects it.
func startPerusalWithFeatureSelected(t *testing.T) (string, *testutil.Perusal) {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "project")
	testutil.CloneThroughBareOrigin(t, clone)
	testutil.GitOutput(t, clone, "branch", "feature")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "2 branches")
	perusal.SendKeys(t, "b")
	perusal.WaitForText(t, "feature")
	perusal.SendKeys(t, "k")
	return clone, perusal
}
