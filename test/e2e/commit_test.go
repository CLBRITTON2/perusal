//go:build windows

package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestCommit(t *testing.T) {
	t.Run("stagedChangeTopsTheLogWithItsMessageAndDiff", stagedChangeTopsTheLogWithItsMessageAndDiff)
	t.Run("emptySummaryShowsItsErrorInsideTheCommitPopup", emptySummaryShowsItsErrorInsideTheCommitPopup)
}

func emptySummaryShowsItsErrorInsideTheCommitPopup(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "add", "notes.txt")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 staged · 0 unstaged")
	perusal.SendKeys(t, "c")
	perusal.WaitForText(t, "commit to main")
	perusal.SendKeys(t, "\r")
	screen := perusal.WaitForText(t, "the summary is required")
	require.Contains(t, screen, "commit to main")
	require.NotContains(t, screen, "esc close")
}

func stagedChangeTopsTheLogWithItsMessageAndDiff(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "add", "notes.txt")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 staged · 0 unstaged")
	perusal.SendKeys(t, "c")
	perusal.WaitForText(t, "commit to main")
	perusal.SendKeys(t, "Add second line")
	perusal.WaitForText(t, "Add second line")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "working tree clean")
	perusal.WaitForText(t, "1 of 2")
	subject := testutil.GitOutput(t, repository, "log", "-1", "--format=%s")
	require.Equal(t, "Add second line", subject)
	newCommit := testutil.GitOutput(t, repository, "rev-parse", "--short", "HEAD")
	perusal.SendKeys(t, "\t")
	perusal.WaitForText(t, newCommit+" Add second line")
	perusal.WaitForText(t, "2 added line")
}
