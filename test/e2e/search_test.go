//go:build windows

package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestSearch(t *testing.T) {
	t.Run("enterKeepsTheMatchingCommitsAcrossPanes", enterKeepsTheMatchingCommitsAcrossPanes)
	t.Run("escClearsTheSearch", escClearsTheSearch)
	t.Run("backspaceOnEmptySearchClosesIt", backspaceOnEmptySearchClosesIt)
}

// Tab inside the search does nothing, so the kept filter is checked over a round of tab through the panes.
func enterKeepsTheMatchingCommitsAcrossPanes(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	firstCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~2")
	secondCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~1")
	thirdCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startSearchForSecond(t, repository)
	screen := perusal.WaitForText(t, "▸ "+secondCommit)
	require.NotContains(t, screen, "▸ "+thirdCommit)
	require.NotContains(t, screen, "▸ "+firstCommit)
	perusal.SendKeys(t, "\r")
	screen = perusal.WaitForText(t, "j/k select")
	require.Contains(t, screen, "log /second")
	require.Contains(t, screen, "▸ "+secondCommit)
	require.NotContains(t, screen, "▸ "+thirdCommit)
	perusal.SendKeys(t, "\t")
	perusal.WaitForText(t, "╭─ stashes")
	perusal.SendKeys(t, "\t")
	perusal.WaitForText(t, "╭─ changes")
	perusal.SendKeys(t, "\t")
	screen = perusal.WaitForText(t, "╭─ log /second")
	require.Contains(t, screen, "▸ "+secondCommit)
	require.NotContains(t, screen, "▸ "+thirdCommit)
}

func escClearsTheSearch(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	firstCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~2")
	thirdCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startSearchForSecond(t, repository)
	perusal.SendKeys(t, "\x1b")
	screen := perusal.WaitForText(t, "2 of 3")
	require.NotContains(t, screen, "log /second")
	require.Contains(t, screen, "▸ "+thirdCommit)
	require.Contains(t, screen, "▸ "+firstCommit)
	require.Contains(t, screen, "j/k select")
}

func backspaceOnEmptySearchClosesIt(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	thirdCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startSearchForSecond(t, repository)
	perusal.SendKeys(t, "\x7f\x7f\x7f\x7f\x7f\x7f")
	screen := perusal.WaitForText(t, "▸ "+thirdCommit)
	require.Contains(t, screen, "enter keep")
	perusal.SendKeys(t, "\x7f")
	screen = perusal.WaitForText(t, "j/k select")
	require.NotContains(t, screen, "enter keep")
	require.Contains(t, screen, "▸ "+thirdCommit)
}

func startSearchForSecond(t *testing.T, repository string) *testutil.Perusal {
	t.Helper()
	perusal := startPerusalOnTheLog(t, repository)
	perusal.SendKeys(t, "/")
	perusal.WaitForText(t, "enter keep")
	perusal.SendKeys(t, "second")
	perusal.WaitForText(t, "log /second")
	return perusal
}
