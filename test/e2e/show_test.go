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

func TestShow(t *testing.T) {
	t.Run("noteShowsAboveTheDiff", noteShowsAboveTheDiff)
	t.Run("lineKeysScrollTheDiffByOneLine", lineKeysScrollTheDiffByOneLine)
	t.Run("fullNoteKeyShowsEveryNoteLine", fullNoteKeyShowsEveryNoteLine)
	t.Run("closeKeyExitsWithCodeZero", closeKeyExitsWithCodeZero)
}

func noteShowsAboveTheDiff(t *testing.T) {
	perusal := startShowOfSixtyChangedLines(t)
	screen := perusal.WaitForText(t, "@@ -1,60 +1,60 @@")
	rows := strings.Split(screen, "\n")
	require.Equal(t, " CHANGE DRY : merge the two loops", rows[0])
	require.Equal(t, " SUMMARY : numbers the lines", rows[1])
	require.Contains(t, rows[3], "─ notes.txt ─")
	require.Contains(t, screen, " 1    old 01")
}

func lineKeysScrollTheDiffByOneLine(t *testing.T) {
	perusal := startShowOfSixtyChangedLines(t)
	screen := perusal.WaitForText(t, "@@ -1,60 +1,60 @@")
	require.Contains(t, screen, "old 33")
	require.NotContains(t, screen, "old 34")
	perusal.SendKeys(t, "j")
	screen = perusal.WaitForText(t, "old 34")
	require.Contains(t, screen, "old 01")
	require.NotContains(t, screen, "@@ -1,60 +1,60 @@")
	perusal.SendKeys(t, "k")
	screen = perusal.WaitForText(t, "@@ -1,60 +1,60 @@")
	require.NotContains(t, screen, "old 34")
}

func fullNoteKeyShowsEveryNoteLine(t *testing.T) {
	perusal := startShowOfSixtyChangedLines(t)
	screen := perusal.WaitForText(t, "CHANGE DRY : merge the two loops")
	require.NotContains(t, screen, "the free line under the fields")
	perusal.SendKeys(t, "i")
	perusal.WaitForText(t, "the free line under the fields")
	perusal.SendKeys(t, "i")
	perusal.WaitForTextGone(t, "the free line under the fields")
}

func closeKeyExitsWithCodeZero(t *testing.T) {
	perusal := startShowOfSixtyChangedLines(t)
	perusal.WaitForText(t, "q close")
	perusal.SendKeys(t, "q")
	exitCode := perusal.WaitForExit(t)
	require.Zero(t, exitCode)
}

// The 60 lines change from "old NN" to "new NN", under a note of two field lines and one free line.
func startShowOfSixtyChangedLines(t *testing.T) *testutil.Perusal {
	t.Helper()
	files := t.TempDir()
	oldLines := []string{}
	newLines := []string{}
	for number := 1; number <= 60; number++ {
		oldLines = append(oldLines, fmt.Sprintf("old %02d", number))
		newLines = append(newLines, fmt.Sprintf("new %02d", number))
	}
	oldPath := filepath.Join(files, "old.txt")
	oldContent := strings.Join(oldLines, "\n") + "\n"
	testutil.WriteFile(t, oldPath, oldContent)
	newPath := filepath.Join(files, "new.txt")
	newContent := strings.Join(newLines, "\n") + "\n"
	testutil.WriteFile(t, newPath, newContent)
	notePath := filepath.Join(files, "note.txt")
	testutil.WriteFile(t, notePath, "CHANGE DRY : merge the two loops\nSUMMARY : numbers the lines\nthe free line under the fields\n")
	return testutil.StartPerusalShow(t, []string{"-old", oldPath, "-new", newPath, "-label", "notes.txt", "-note", notePath},
		160, 40)
}
