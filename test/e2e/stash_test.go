//go:build windows

package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestStash(t *testing.T) {
	t.Run("stashedChangeComesBackOnPop", stashedChangeComesBackOnPop)
	t.Run("confirmedDropDeletesTheStash", confirmedDropDeletesTheStash)
}

func stashedChangeComesBackOnPop(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "M notes.txt")
	perusal.SendKeys(t, "s")
	perusal.WaitForText(t, "working tree clean")
	stashes := testutil.GitOutput(t, repository, "stash", "list")
	headCommit := testutil.GitOutput(t, repository, "log", "-1", "--format=%h %s")
	require.Equal(t, "stash@{0}: WIP on main: "+headCommit, stashes)
	perusal.SendKeys(t, "S")
	perusal.WaitForText(t, "WIP on main")
	perusal.WaitForText(t, "2 added line")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "popped stash@{0}")
	perusal.WaitForText(t, "no stashes")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
	stashes = testutil.GitOutput(t, repository, "stash", "list")
	require.Empty(t, stashes)
	changes := testutil.GitOutput(t, repository, "status", "--porcelain")
	require.Equal(t, "M notes.txt", changes)
}

func confirmedDropDeletesTheStash(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "stash", "push")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "working tree clean")
	perusal.SendKeys(t, "S")
	perusal.WaitForText(t, "WIP on main")
	perusal.SendKeys(t, "D")
	perusal.WaitForText(t, "drop stash@{0}")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "no stashes")
	stashes := testutil.GitOutput(t, repository, "stash", "list")
	require.Empty(t, stashes)
	changes := testutil.GitOutput(t, repository, "status", "--porcelain")
	require.Empty(t, changes)
}
