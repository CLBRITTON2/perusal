//go:build windows

package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestAmend(t *testing.T) {
	t.Run("amendFoldsTheStagedChangeIntoTheTopCommit", amendFoldsTheStagedChangeIntoTheTopCommit)
	t.Run("rewordReplacesTheSelectedCommitsMessage", rewordReplacesTheSelectedCommitsMessage)
}

func amendFoldsTheStagedChangeIntoTheTopCommit(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "add", "notes.txt")
	topCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 staged · 0 unstaged")
	perusal.SendKeys(t, "\t")
	perusal.WaitForText(t, "1 of 1")
	perusal.SendKeys(t, "A")
	perusal.WaitForText(t, "amend "+topCommit)
	perusal.WaitForText(t, "with 1 file staged")
	perusal.SendKeys(t, "\r")
	perusal.WaitForTextGone(t, "amend "+topCommit)
	perusal.WaitForText(t, "2 added line")
	commitCount := testutil.GitOutput(t, repository, "rev-list", "--count", "HEAD")
	require.Equal(t, "1", commitCount)
	subject := testutil.GitOutput(t, repository, "log", "-1", "--format=%s")
	require.Equal(t, "Add notes", subject)
	committedNotes := testutil.GitOutput(t, repository, "show", "HEAD:notes.txt")
	require.Equal(t, "first line\nadded line", committedNotes)
}

// Reword refuses a root commit, so the reworded commit is the middle one of three.
func rewordReplacesTheSelectedCommitsMessage(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	middleCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~1")
	perusal := startPerusalOnTheLog(t, repository)
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "2 of 3")
	perusal.SendKeys(t, "r")
	perusal.WaitForText(t, "reword "+middleCommit)
	// ctrl+a selects the old summary and backspace deletes it.
	perusal.SendKeys(t, "\x01\x7fAdd the added line\tIt goes under the first line.")
	perusal.WaitForText(t, "It goes under the first line.")
	// ctrl+enter as a kitty keyboard protocol CSI u sequence, which bubbletea reads on Windows.
	perusal.SendKeys(t, "\x1b[13;5u")
	perusal.WaitForTextGone(t, "reword "+middleCommit)
	perusal.WaitForText(t, "Add the added line")
	middleSubject := testutil.GitOutput(t, repository, "log", "-1", "--format=%s", "HEAD~1")
	require.Equal(t, "Add the added line", middleSubject)
	middleBody := testutil.GitOutput(t, repository, "log", "-1", "--format=%b", "HEAD~1")
	require.Equal(t, "It goes under the first line.", middleBody)
	topSubject := testutil.GitOutput(t, repository, "log", "-1", "--format=%s", "HEAD")
	require.Equal(t, "Add third line", topSubject)
}
