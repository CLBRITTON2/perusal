//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestLog(t *testing.T) {
	t.Run("movedSelectionShowsTheSelectedCommitsDiff", movedSelectionShowsTheSelectedCommitsDiff)
	t.Run("expandListsTheCommitsFiles", expandListsTheCommitsFiles)
	t.Run("clickSelectsTheCommitUnderTheMouse", clickSelectsTheCommitUnderTheMouse)
	t.Run("mergeDrawsItsBranchInTheGraph", mergeDrawsItsBranchInTheGraph)
}

func movedSelectionShowsTheSelectedCommitsDiff(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	secondCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~1")
	thirdCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startPerusalOnTheLog(t, repository)
	perusal.WaitForText(t, "1 of 3")
	perusal.WaitForText(t, "─ "+thirdCommit+" Add third line ─")
	perusal.WaitForText(t, "3 third line")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "2 of 3")
	perusal.WaitForText(t, "─ "+secondCommit+" Add second line ─")
	perusal.WaitForText(t, "2 added line")
	perusal.WaitForTextGone(t, "third line")
	perusal.SendKeys(t, "k")
	perusal.WaitForText(t, "1 of 3")
	perusal.WaitForText(t, "─ "+thirdCommit+" Add third line ─")
	perusal.WaitForText(t, "3 third line")
}

func expandListsTheCommitsFiles(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	thirdCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal := startPerusalOnTheLog(t, repository)
	perusal.WaitForText(t, "▸ "+thirdCommit)
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "▾ "+thirdCommit)
	perusal.WaitForText(t, "└ M notes.txt")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "▸ "+thirdCommit)
	perusal.WaitForTextGone(t, "└ M notes.txt")
}

func clickSelectsTheCommitUnderTheMouse(t *testing.T) {
	repository := testutil.RepositoryWithThreeCommits(t)
	secondCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD~1")
	perusal := startPerusalOnTheLog(t, repository)
	perusal.WaitForText(t, "1 of 3")
	// SGR mouse press and release at column 5, row 5 (1-based): the log's second row, under the header, the folded
	// changes pane and the log's top border.
	perusal.SendKeys(t, "\x1b[<0;5;5M\x1b[<0;5;5m")
	perusal.WaitForText(t, "2 of 3")
	perusal.WaitForText(t, "─ "+secondCommit+" Add second line ─")
}

func mergeDrawsItsBranchInTheGraph(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "commit", "--all", "--message", "Add second line")
	testutil.GitOutput(t, repository, "switch", "--create", "side", "HEAD~1")
	sidePath := filepath.Join(repository, "side.txt")
	testutil.WriteFile(t, sidePath, "side line\n")
	testutil.GitOutput(t, repository, "add", "side.txt")
	testutil.GitOutput(t, repository, "commit", "--message", "Add side")
	testutil.GitOutput(t, repository, "switch", "main")
	testutil.GitOutput(t, repository, "merge", "--no-ff", "side", "--message", "Merge side")
	mergeCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	rootCommit := testutil.GitOutput(t, repository, "rev-list", "--max-parents=0", "--abbrev-commit", "HEAD")
	perusal := startPerusalOnTheLog(t, repository)
	screen := perusal.WaitForText(t, "1 of 4")
	require.Contains(t, screen, "○─╮ ▸ "+mergeCommit+" (HEAD -> main) Mer")
	require.Contains(t, screen, "●─╯ ▸ "+rootCommit+" Add notes")
}

// "working tree clean" shows before the first status load, so it waits for main's decoration, which needs the commits.
func startPerusalOnTheLog(t *testing.T, repository string) *testutil.Perusal {
	t.Helper()
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "working tree clean")
	perusal.SendKeys(t, "\t")
	perusal.WaitForText(t, "(HEAD -> main)")
	return perusal
}
