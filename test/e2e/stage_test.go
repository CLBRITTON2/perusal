//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestStage(t *testing.T) {
	t.Run("spaceStagesTheSelectedFile", spaceStagesTheSelectedFile)
	t.Run("stageAllStagesEveryFile", stageAllStagesEveryFile)
	t.Run("spaceUnstagesAStagedFile", spaceUnstagesAStagedFile)
	t.Run("movedSelectionShowsTheSelectedFilesDiff", movedSelectionShowsTheSelectedFilesDiff)
	t.Run("clickSelectsTheFileUnderTheMouse", clickSelectsTheFileUnderTheMouse)
}

func spaceStagesTheSelectedFile(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	screen := perusal.WaitForText(t, "2 added line")
	require.Contains(t, screen, "M notes.txt")
	require.Contains(t, screen, "0 staged · 1 unstaged")
	perusal.SendKeys(t, " ")
	perusal.WaitForText(t, "1 staged · 0 unstaged")
	stagedFiles := testutil.GitOutput(t, repository, "diff", "--cached", "--name-only")
	require.Equal(t, "notes.txt", stagedFiles)
}

func stageAllStagesEveryFile(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	todoPath := filepath.Join(repository, "todo.txt")
	testutil.WriteFile(t, todoPath, "todo line\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "0 staged · 2 unstaged")
	perusal.SendKeys(t, "a")
	perusal.WaitForText(t, "2 staged · 0 unstaged")
	stagedFiles := testutil.GitOutput(t, repository, "diff", "--cached", "--name-only")
	require.Equal(t, "notes.txt\ntodo.txt", stagedFiles)
}

func spaceUnstagesAStagedFile(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "add", "notes.txt")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 staged · 0 unstaged")
	perusal.SendKeys(t, " ")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
	stagedFiles := testutil.GitOutput(t, repository, "diff", "--cached", "--name-only")
	require.Empty(t, stagedFiles)
}

func movedSelectionShowsTheSelectedFilesDiff(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	todoPath := filepath.Join(repository, "todo.txt")
	testutil.WriteFile(t, todoPath, "todo line\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "2 added line")
	perusal.WaitForText(t, "─ notes.txt ─")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "1 todo line")
	perusal.WaitForText(t, "─ todo.txt ─")
	perusal.WaitForTextGone(t, "added line")
	perusal.SendKeys(t, "k")
	perusal.WaitForText(t, "2 added line")
	perusal.WaitForText(t, "─ notes.txt ─")
	perusal.WaitForTextGone(t, "todo line")
}

func clickSelectsTheFileUnderTheMouse(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	todoPath := filepath.Join(repository, "todo.txt")
	testutil.WriteFile(t, todoPath, "todo line\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "2 added line")
	// SGR mouse press and release at column 5, row 4 (1-based): the second file, under the header and the changes
	// pane's top border.
	perusal.SendKeys(t, "\x1b[<0;5;4M\x1b[<0;5;4m")
	perusal.WaitForText(t, "1 todo line")
	perusal.WaitForText(t, "─ todo.txt ─")
}
