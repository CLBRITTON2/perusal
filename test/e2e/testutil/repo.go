package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func RepositoryWithUnstagedChange(t *testing.T) string {
	t.Helper()
	useTestIdentity(t)
	repository := t.TempDir()
	GitOutput(t, repository, "init", "--initial-branch=main")
	WriteFile(t, filepath.Join(repository, "notes.txt"), "first line\n")
	GitOutput(t, repository, "add", "notes.txt")
	GitOutput(t, repository, "commit", "--message", "Add notes")
	WriteFile(t, filepath.Join(repository, "notes.txt"), "first line\nadded line\n")
	return repository
}

func GitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	output, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	require.NoError(t, err, string(output))
	return strings.TrimSpace(string(output))
}

func WriteFile(t *testing.T, path string, content string) {
	t.Helper()
	err := os.WriteFile(path, []byte(content), 0o600)
	require.NoError(t, err)
}

// perusal runs git commit itself, so the identity and config go in the environment it inherits.
func useTestIdentity(t *testing.T) {
	t.Helper()
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME": "perusal", "GIT_AUTHOR_EMAIL": "perusal@example.com",
		"GIT_COMMITTER_NAME": "perusal", "GIT_COMMITTER_EMAIL": "perusal@example.com",
		"GIT_CONFIG_COUNT": "3", "GIT_CONFIG_KEY_0": "commit.gpgsign", "GIT_CONFIG_VALUE_0": "false",
		"GIT_CONFIG_KEY_1": "core.hooksPath", "GIT_CONFIG_VALUE_1": t.TempDir(),
		"GIT_CONFIG_KEY_2": "core.autocrlf", "GIT_CONFIG_VALUE_2": "false",
	} {
		t.Setenv(name, value)
	}
}

// CloneThroughBareOrigin returns the bare origin of clone, which holds the "Add notes" commit.
func CloneThroughBareOrigin(t *testing.T, clone string) string {
	t.Helper()
	bare := BareOriginWithNotes(t)
	GitOutput(t, bare, "clone", bare, clone)
	return bare
}

// BareOriginWithNotes returns a bare repository holding the "Add notes" commit.
func BareOriginWithNotes(t *testing.T) string {
	t.Helper()
	seed := RepositoryWithUnstagedChange(t)
	bare := t.TempDir()
	GitOutput(t, seed, "clone", "--bare", seed, bare)
	return bare
}

// EmptyBareOrigin returns a bare repository with no commits, its HEAD on main.
func EmptyBareOrigin(t *testing.T) string {
	t.Helper()
	useTestIdentity(t)
	bare := t.TempDir()
	GitOutput(t, bare, "init", "--bare", "--initial-branch=main")
	return bare
}

func PushCommitFromAnotherClone(t *testing.T, bare string, fileName string) string {
	t.Helper()
	otherClone := t.TempDir()
	GitOutput(t, otherClone, "clone", bare, otherClone)
	commit := CommitNewFile(t, otherClone, fileName)
	GitOutput(t, otherClone, "push", "origin", "main")
	return commit
}

// CommitNewFile commits fileName as "Add <fileName>" and returns the commit's hash.
func CommitNewFile(t *testing.T, repository string, fileName string) string {
	t.Helper()
	WriteFile(t, filepath.Join(repository, fileName), fileName+"\n")
	GitOutput(t, repository, "add", fileName)
	GitOutput(t, repository, "commit", "--message", "Add "+fileName)
	return GitOutput(t, repository, "rev-parse", "HEAD")
}

// The commits are "Add notes", "Add second line" and "Add third line", each adding a line to notes.txt.
func RepositoryWithThreeCommits(t *testing.T) string {
	t.Helper()
	repository := RepositoryWithUnstagedChange(t)
	GitOutput(t, repository, "commit", "--all", "--message", "Add second line")
	notesPath := filepath.Join(repository, "notes.txt")
	WriteFile(t, notesPath, "first line\nadded line\nthird line\n")
	GitOutput(t, repository, "commit", "--all", "--message", "Add third line")
	return repository
}
