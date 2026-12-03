//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestDiscard(t *testing.T) {
	t.Run("confirmedDiscardPutsTheFileBackToHead", confirmedDiscardPutsTheFileBackToHead)
	t.Run("cancelledDiscardKeepsTheFile", cancelledDiscardKeepsTheFile)
	t.Run("confirmedDiscardAllCleansTheWorkingTree", confirmedDiscardAllCleansTheWorkingTree)
}

func confirmedDiscardPutsTheFileBackToHead(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "M notes.txt")
	perusal.SendKeys(t, "x")
	perusal.WaitForText(t, "discard notes.txt")
	perusal.WaitForText(t, "puts it back to HEAD")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "working tree clean")
	changes := testutil.GitOutput(t, repository, "status", "--porcelain")
	require.Empty(t, changes)
}

func cancelledDiscardKeepsTheFile(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "M notes.txt")
	perusal.SendKeys(t, "x")
	perusal.WaitForText(t, "discard notes.txt")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "discard notes.txt")
	screen := perusal.WaitForText(t, "2 added line")
	require.NotContains(t, screen, "discard notes.txt")
	require.Contains(t, screen, "M notes.txt")
	changes := testutil.GitOutput(t, repository, "status", "--porcelain")
	require.Equal(t, "M notes.txt", changes)
}

func confirmedDiscardAllCleansTheWorkingTree(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	todoPath := filepath.Join(repository, "todo.txt")
	testutil.WriteFile(t, todoPath, "todo line\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "0 staged · 2 unstaged")
	perusal.SendKeys(t, "X")
	perusal.WaitForText(t, "discard 2 files")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "working tree clean")
	changes := testutil.GitOutput(t, repository, "status", "--porcelain")
	require.Empty(t, changes)
}
