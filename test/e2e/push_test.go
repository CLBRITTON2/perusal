//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestPush(t *testing.T) {
	t.Run("pushSendsTheCommitAheadToTheUpstream", pushSendsTheCommitAheadToTheUpstream)
	t.Run("publishSendsABranchTrackingMainToItsOwnName", publishSendsABranchTrackingMainToItsOwnName)
	t.Run("forcePushReplacesAnAmendedPushedCommit", forcePushReplacesAnAmendedPushedCommit)
	t.Run("pushToAMissingRemoteSaysItCouldNotReachIt", pushToAMissingRemoteSaysItCouldNotReachIt)
}

func pushSendsTheCommitAheadToTheUpstream(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.WriteFile(t, filepath.Join(clone, "notes.txt"), "first line\nadded line\n")
	testutil.GitOutput(t, clone, "commit", "--all", "--message", "Add second line")
	head := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "main ↑1")
	perusal.SendKeys(t, "P")
	perusal.WaitForText(t, "push main to origin/main")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "pushed to origin/main")
	remoteHeads := testutil.GitOutput(t, bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
	require.Equal(t, "refs/heads/main "+head, remoteHeads)
}

// With push.default=upstream, a push without a destination would send feature to main, the branch it tracks.
func publishSendsABranchTrackingMainToItsOwnName(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	mainHead := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	testutil.GitOutput(t, clone, "config", "push.default", "upstream")
	testutil.GitOutput(t, clone, "switch", "--create", "feature", "--track", "origin/main")
	featureHead := testutil.CommitNewFile(t, clone, "feature.txt")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "feature ↑1")
	perusal.SendKeys(t, "P")
	perusal.WaitForText(t, "publish feature to origin")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "published feature to origin")
	remoteHeads := testutil.GitOutput(t, bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
	require.Equal(t, "refs/heads/feature "+featureHead+"\nrefs/heads/main "+mainHead, remoteHeads)
	upstream := testutil.GitOutput(t, clone, "rev-parse", "--abbrev-ref", "feature@{upstream}")
	require.Equal(t, "origin/feature", upstream)
}

func forcePushReplacesAnAmendedPushedCommit(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.WriteFile(t, filepath.Join(clone, "notes.txt"), "first line\nadded line\n")
	testutil.GitOutput(t, clone, "commit", "--all", "--message", "Add second line")
	testutil.GitOutput(t, clone, "push", "origin", "main")
	testutil.GitOutput(t, clone, "commit", "--amend", "--message", "Add the second line")
	amendedHead := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "main ↑1 ↓1")
	perusal.SendKeys(t, "P")
	perusal.WaitForText(t, "force push main to origin/main")
	perusal.WaitForText(t, "replaces 1 commit on origin/main with 1 commit")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "pushed to origin/main")
	remoteHeads := testutil.GitOutput(t, bare, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads")
	require.Equal(t, "refs/heads/main "+amendedHead, remoteHeads)
}

func pushToAMissingRemoteSaysItCouldNotReachIt(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.WriteFile(t, filepath.Join(clone, "notes.txt"), "first line\nadded line\n")
	testutil.GitOutput(t, clone, "commit", "--all", "--message", "Add second line")
	err := os.RemoveAll(bare)
	require.NoError(t, err)
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "main ↑1")
	perusal.SendKeys(t, "P")
	perusal.WaitForText(t, "push main to origin/main")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "Could not reach origin. Check your network or the remote's address.")
}
