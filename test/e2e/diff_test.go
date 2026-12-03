//go:build windows

package e2e_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestDiff(t *testing.T) {
	t.Run("scrollMovesTheDiffByHalfAPane", scrollMovesTheDiffByHalfAPane)
	t.Run("changeJumpsShowEachRunOfChanges", changeJumpsShowEachRunOfChanges)
	t.Run("wheelScrollsTheDiffByThreeLines", wheelScrollsTheDiffByThreeLines)
}

func scrollMovesTheDiffByHalfAPane(t *testing.T) {
	repository := repositoryWithTwoLongRunsOfChanges(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	screen := perusal.WaitForText(t, "first run 035")
	require.Contains(t, screen, "first run 001")
	require.NotContains(t, screen, "first run 036")
	perusal.SendKeys(t, "\x04")
	perusal.WaitForText(t, "first run 053")
	screen = perusal.WaitForTextGone(t, "first run 017")
	require.Contains(t, screen, "first run 018")
	perusal.SendKeys(t, "\x15")
	perusal.WaitForText(t, "first run 001")
	perusal.WaitForTextGone(t, "first run 036")
}

func changeJumpsShowEachRunOfChanges(t *testing.T) {
	repository := repositoryWithTwoLongRunsOfChanges(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	screen := perusal.WaitForText(t, "first run 001")
	require.NotContains(t, screen, "second run")
	perusal.SendKeys(t, "n")
	perusal.WaitForText(t, "second run 071")
	perusal.WaitForTextGone(t, "first run")
	perusal.SendKeys(t, "N")
	perusal.WaitForText(t, "first run 001")
	perusal.WaitForTextGone(t, "second run")
}

// Two runs of 60 changed lines, ten unchanged lines apart, make a diff taller than a 40-row screen.
func repositoryWithTwoLongRunsOfChanges(t *testing.T) string {
	t.Helper()
	repository := testutil.RepositoryWithUnstagedChange(t)
	notesPath := filepath.Join(repository, "notes.txt")
	lines := []string{}
	for number := 1; number <= 130; number++ {
		lines = append(lines, fmt.Sprintf("line %03d", number))
	}
	numberedNotes := strings.Join(lines, "\n") + "\n"
	testutil.WriteFile(t, notesPath, numberedNotes)
	testutil.GitOutput(t, repository, "commit", "--all", "--message", "Number the notes")
	for number := 1; number <= 60; number++ {
		lines[number-1] = fmt.Sprintf("first run %03d", number)
	}
	for number := 71; number <= 130; number++ {
		lines[number-1] = fmt.Sprintf("second run %03d", number)
	}
	changedNotes := strings.Join(lines, "\n") + "\n"
	testutil.WriteFile(t, notesPath, changedNotes)
	return repository
}

func wheelScrollsTheDiffByThreeLines(t *testing.T) {
	repository := repositoryWithTwoLongRunsOfChanges(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "first run 035")
	// SGR mouse wheel down (button 65) and up (button 64) over the diff pane, at column 80, row 10 (1-based).
	perusal.SendKeys(t, "\x1b[<65;80;10M")
	screen := perusal.WaitForText(t, "first run 038")
	require.NotContains(t, screen, "first run 002")
	require.Contains(t, screen, "first run 003")
	perusal.SendKeys(t, "\x1b[<64;80;10M")
	perusal.WaitForText(t, "first run 001")
	perusal.WaitForTextGone(t, "first run 036")
}
