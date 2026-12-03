//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestOverview(t *testing.T) {
	t.Run("sortByWorkAndHideNoWorkComeBackAfterARestart", sortByWorkAndHideNoWorkComeBackAfterARestart)
	t.Run("refreshListsANewRepository", refreshListsANewRepository)
	t.Run("tabLeavesTheFilterQuerySoJMovesTheSelection", tabLeavesTheFilterQuerySoJMovesTheSelection)
	t.Run("arrowsMoveTheSelectionWhileFiltering", arrowsMoveTheSelectionWhileFiltering)
}

// alpha is focused and clean, beta clean and zulu has work. The selection stays on alpha, so j selects the second row,
// which is zulu, whose draft.txt the details show, only once the rows are sorted by work.
func sortByWorkAndHideNoWorkComeBackAfterARestart(t *testing.T) {
	ownerDir := t.TempDir()
	alpha := filepath.Join(ownerDir, "alpha")
	testutil.CloneThroughBareOrigin(t, alpha)
	beta := filepath.Join(ownerDir, "beta")
	testutil.CloneThroughBareOrigin(t, beta)
	zulu := filepath.Join(ownerDir, "zulu")
	testutil.CloneThroughBareOrigin(t, zulu)
	testutil.WriteFile(t, filepath.Join(zulu, "draft.txt"), "draft\n")
	testutil.DenyGuestWritesToGitDir(t, alpha)
	testutil.DenyGuestWritesToGitDir(t, beta)
	testutil.DenyGuestWritesToGitDir(t, zulu)
	perusal := startPerusalOnTheOverview(t, ownerDir, alpha, 160, "1 changed")
	perusal.WaitForTextGone(t, "loading...")
	// A blank frame mid-redraw also lacks "loading...", so a loaded row has to show again before s sorts.
	perusal.WaitForText(t, "1 changed")
	perusal.SendKeys(t, "s")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "h")
	perusal.WaitForText(t, "repositories with work")
	perusal.WaitForTextGone(t, "beta")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "repositories with work")
	perusal.WaitForText(t, "working tree clean")
	perusal.SendKeys(t, "q")
	exitCode := perusal.WaitForExit(t)
	require.Zero(t, exitCode)
	restarted := perusal.Restart(t)
	restarted.WaitForText(t, "work tree")
	restarted.SendKeys(t, "o")
	restarted.WaitForText(t, "repositories with work")
	restarted.WaitForText(t, "zulu")
	restarted.WaitForTextGone(t, "loading...")
	hidingScreen := restarted.WaitForText(t, "1 changed")
	require.NotContains(t, hidingScreen, "beta")
	restarted.SendKeys(t, "h")
	restarted.WaitForText(t, "beta")
	restarted.SendKeys(t, "j")
	restarted.WaitForText(t, "draft.txt")
}

// mike sorts after alpha, so j selects it.
func refreshListsANewRepository(t *testing.T) {
	ownerDir := t.TempDir()
	alpha := filepath.Join(ownerDir, "alpha")
	testutil.CloneThroughBareOrigin(t, alpha)
	testutil.DenyGuestWritesToGitDir(t, alpha)
	perusal := startPerusalOnTheOverview(t, ownerDir, alpha, 160, "nothing to pull")
	mike := filepath.Join(ownerDir, "mike")
	testutil.CloneThroughBareOrigin(t, mike)
	testutil.WriteFile(t, filepath.Join(mike, "notes.txt"), "first line\nadded line\n")
	testutil.DenyGuestWritesToGitDir(t, mike)
	perusal.SendKeys(t, "r")
	perusal.WaitForText(t, "1 changed")
	perusal.SendKeys(t, "j")
	perusal.SendKeys(t, "\r")
	perusal.WaitForTextGone(t, "repositories")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
}

// "alp" matches alpha and alpine but not zulu. Typed into the query, j would leave no row matching "alpj".
func tabLeavesTheFilterQuerySoJMovesTheSelection(t *testing.T) {
	ownerDir := alphaAlpineAndZuluWithADraftInAlpine(t)
	perusal := startPerusalOnTheOverview(t, ownerDir, filepath.Join(ownerDir, "alpha"), 160, "1 changed")
	perusal.SendKeys(t, "/alp")
	perusal.WaitForTextGone(t, "zulu")
	perusal.SendKeys(t, "\t")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForText(t, "zulu")
}

func arrowsMoveTheSelectionWhileFiltering(t *testing.T) {
	ownerDir := alphaAlpineAndZuluWithADraftInAlpine(t)
	perusal := startPerusalOnTheOverview(t, ownerDir, filepath.Join(ownerDir, "alpha"), 160, "1 changed")
	perusal.SendKeys(t, "/alp")
	perusal.WaitForTextGone(t, "zulu")
	perusal.SendKeys(t, "\x1b[B")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\x1b[A")
	perusal.WaitForTextGone(t, "draft.txt")
	perusal.SendKeys(t, "\x1b[B")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\r")
	perusal.WaitForTextGone(t, "repositories")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
}

func alphaAlpineAndZuluWithADraftInAlpine(t *testing.T) string {
	t.Helper()
	ownerDir := t.TempDir()
	for _, name := range []string{"alpha", "alpine", "zulu"} {
		clone := filepath.Join(ownerDir, name)
		testutil.CloneThroughBareOrigin(t, clone)
		testutil.DenyGuestWritesToGitDir(t, clone)
	}
	testutil.WriteFile(t, filepath.Join(ownerDir, "alpine", "draft.txt"), "draft\n")
	return ownerDir
}
