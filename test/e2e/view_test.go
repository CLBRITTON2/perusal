//go:build windows

package e2e_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestView(t *testing.T) {
	t.Run("fullscreenHidesTheLeftColumn", fullscreenHidesTheLeftColumn)
	t.Run("wholeFileShowsTheUnchangedLines", wholeFileShowsTheUnchangedLines)
	t.Run("unifiedPutsTheRemovedLineAboveTheAdded", unifiedPutsTheRemovedLineAboveTheAdded)
	t.Run("toggledViewComesBackAfterQuit", toggledViewComesBackAfterQuit)
	t.Run("keyListShowsEveryKeyUntilEsc", keyListShowsEveryKeyUntilEsc)
	t.Run("forceQuitExitsWithCodeZero", forceQuitExitsWithCodeZero)
}

func fullscreenHidesTheLeftColumn(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "10 changed 10")
	perusal.WaitForText(t, "╶─ log")
	perusal.SendKeys(t, "d")
	perusal.WaitForTextGone(t, "╶─ log")
	screen := perusal.WaitForText(t, "10 changed 10")
	require.NotContains(t, screen, "╶─ log")
	require.NotContains(t, screen, "─ changes ")
	perusal.SendKeys(t, "d")
	perusal.WaitForText(t, "╶─ log")
}

func wholeFileShowsTheUnchangedLines(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	screen := perusal.WaitForText(t, "@@ -7,7 +7,7 @@")
	require.NotContains(t, screen, "line 01")
	perusal.SendKeys(t, "f")
	screen = perusal.WaitForText(t, "@@ -1,20 +1,20 @@")
	require.Contains(t, screen, "line 01")
	require.Contains(t, screen, "line 20")
	perusal.SendKeys(t, "f")
	perusal.WaitForText(t, "@@ -7,7 +7,7 @@")
}

func unifiedPutsTheRemovedLineAboveTheAdded(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "10 line 10")
	perusal.SendKeys(t, "u")
	screen := perusal.WaitForText(t, "10    line 10")
	removedLine := strings.Index(screen, "10    line 10")
	addedLine := strings.Index(screen, "   10 changed 10")
	require.Less(t, removedLine, addedLine)
	require.Contains(t, screen, " 7  7 line 07")
	perusal.SendKeys(t, "u")
	perusal.WaitForTextGone(t, "10    line 10")
}

func toggledViewComesBackAfterQuit(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "@@ -7,7 +7,7 @@")
	perusal.SendKeys(t, "f")
	perusal.WaitForText(t, "@@ -1,20 +1,20 @@")
	perusal.SendKeys(t, "u")
	perusal.WaitForText(t, "10    line 10")
	perusal.SendKeys(t, "d")
	perusal.WaitForTextGone(t, "╶─ log")
	perusal.SendKeys(t, "q")
	exitCode := perusal.WaitForExit(t)
	require.Zero(t, exitCode)
	statePath := filepath.Join(os.Getenv("APPDATA"), "perusal", "state.json")
	savedState, err := os.ReadFile(statePath)
	require.NoError(t, err)
	require.JSONEq(t, `{"logView": false, "fullscreenDiff": true, "wholeFile": true, "unified": true,
		"sortingOverviewByWork": false, "hidingOverviewRowsWithNoWork": false}`, string(savedState))
	restarted := perusal.Restart(t)
	screen := restarted.WaitForText(t, "@@ -1,20 +1,20 @@")
	require.Contains(t, screen, "10    line 10")
	require.NotContains(t, screen, "╶─ log")
}

func keyListShowsEveryKeyUntilEsc(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "10 changed 10")
	perusal.SendKeys(t, "?")
	screen := perusal.WaitForText(t, "esc close")
	require.Contains(t, screen, "│ keys")
	require.Contains(t, screen, "o   overview")
	require.Contains(t, screen, "w   work trees")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "esc close")
	screen = perusal.WaitForText(t, "10 changed 10")
	require.NotContains(t, screen, "o   overview")
}

func forceQuitExitsWithCodeZero(t *testing.T) {
	repository := repositoryWithTenthLineChanged(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "10 changed 10")
	perusal.SendKeys(t, "\x03")
	exitCode := perusal.WaitForExit(t)
	require.Zero(t, exitCode)
}

// notes.txt holds 20 numbered lines, and line 10 is changed in the working tree.
func repositoryWithTenthLineChanged(t *testing.T) string {
	t.Helper()
	repository := testutil.RepositoryWithUnstagedChange(t)
	notesPath := filepath.Join(repository, "notes.txt")
	lines := []string{}
	for number := 1; number <= 20; number++ {
		lines = append(lines, fmt.Sprintf("line %02d", number))
	}
	numberedNotes := strings.Join(lines, "\n") + "\n"
	testutil.WriteFile(t, notesPath, numberedNotes)
	testutil.GitOutput(t, repository, "commit", "--all", "--message", "Number the notes")
	lines[9] = "changed 10"
	changedNotes := strings.Join(lines, "\n") + "\n"
	testutil.WriteFile(t, notesPath, changedNotes)
	return repository
}
