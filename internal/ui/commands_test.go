package ui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

func TestLoadStatus(t *testing.T) {
	t.Run("reloadsTheGitStateOfAnotherRepository", reloadsTheGitStateOfAnotherRepository)
}

func reloadsTheGitStateOfAnotherRepository(t *testing.T) {
	first := loadStatus(t, repositoryRequest{repository: openedRepositoryWithAnEdit(t)})

	second := loadStatus(t, repositoryRequest{repository: openedRepositoryWithAnEdit(t), last: first})

	require.False(t, second.gitStateUnchanged)
}

func openedRepositoryWithAnEdit(t *testing.T) gitrepo.Repository {
	t.Helper()
	dir := repositoryWithCommittedNotes(t)
	writeFile(t, filepath.Join(dir, "notes.txt"), "notes\nedited\n")
	repository, err := gitrepo.Open(context.Background(), gitrepo.Repository{Dir: dir})
	require.NoError(t, err)
	return repository
}

func loadStatus(t *testing.T, request repositoryRequest) statusMsg {
	t.Helper()
	loaded := request.loadStatus()
	require.IsType(t, statusMsg{}, loaded)
	return loaded.(statusMsg)
}
