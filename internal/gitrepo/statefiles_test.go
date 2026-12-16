package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStateFileStamps(t *testing.T) {
	t.Run("changeWhenAnOlderStashIsDropped", changeWhenAnOlderStashIsDropped)
	t.Run("changeWhenALinkedWorkTreeFolderIsDeleted", changeWhenALinkedWorkTreeFolderIsDeleted)
	t.Run("stayWhenOnlyTheWorkTreeChanges", stayWhenOnlyTheWorkTreeChanges)
}

func changeWhenAnOlderStashIsDropped(t *testing.T) {
	repository := openedRepository(t, partlyStagedWorkTree(t).Dir)
	runSteps(t, repository.Dir, [][]string{{"-C", repository.Dir, "stash", "push", "--include-untracked"}})
	writeFile(t, filepath.Join(repository.Dir, "a.txt"), "newer\n")
	runSteps(t, repository.Dir, [][]string{{"-C", repository.Dir, "stash", "push"}})
	before := stateFileStamps(t, repository)

	runSteps(t, repository.Dir, [][]string{{"-C", repository.Dir, "stash", "drop", "stash@{1}"}})

	after := stateFileStamps(t, repository)
	require.NotEqual(t, before, after)
}

func changeWhenALinkedWorkTreeFolderIsDeleted(t *testing.T) {
	_, clone := pushedClone(t)
	side := filepath.Join(t.TempDir(), "side")
	runSteps(t, clone, [][]string{{"-C", clone, "worktree", "add", "-b", "side", side}})
	repository := openedRepository(t, clone)
	before := stateFileStamps(t, repository)

	err := os.RemoveAll(side)

	require.NoError(t, err)
	after := stateFileStamps(t, repository)
	require.NotEqual(t, before, after)
}

func stayWhenOnlyTheWorkTreeChanges(t *testing.T) {
	_, clone := pushedClone(t)
	repository := openedRepository(t, clone)
	before := stateFileStamps(t, repository)

	writeFile(t, filepath.Join(clone, "edit.txt"), "edit\n")

	after := stateFileStamps(t, repository)
	require.Equal(t, before, after)
}

func TestOpenPinsTheGitDirectoryGitFinds(t *testing.T) {
	_, clone := pushedClone(t)

	repository, err := Open(context.Background(), Repository{Dir: clone})

	require.NoError(t, err)
	want := filepath.Join(clone, ".git")
	require.Equal(t, want, repository.GitDir)
}

func openedRepository(t *testing.T, dir string) Repository {
	t.Helper()
	repository, err := Open(context.Background(), Repository{Dir: dir})
	require.NoError(t, err)
	return repository
}

func stateFileStamps(t *testing.T, repository Repository) []FileStamp {
	t.Helper()
	stamps, err := repository.StateFileStamps()
	require.NoError(t, err)
	return stamps
}
