//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestIdlePoll(t *testing.T) {
	t.Run("runsOnlyGitStatus", runsOnlyGitStatus)
	t.Run("runsOnlyGitStatusOnARepositoryGivenByPath", runsOnlyGitStatusOnARepositoryGivenByPath)
}

func runsOnlyGitStatus(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	traceDir := traceGitProcesses(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)

	commands := idleGitCommands(t, perusal, traceDir, repository)

	require.GreaterOrEqual(t, len(commands), 4)
	require.Equal(t, statusCommands(len(commands)), commands)
}

func runsOnlyGitStatusOnARepositoryGivenByPath(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	traceDir := traceGitProcesses(t)
	perusal := testutil.StartPerusalOnRepo(t, t.TempDir(), repository, 160, 40)

	commands := idleGitCommands(t, perusal, traceDir, repository)

	require.GreaterOrEqual(t, len(commands), 4)
	require.Equal(t, statusCommands(len(commands)), commands)
}

func TestPollShows(t *testing.T) {
	t.Run("aSecondEditToAModifiedFile", aSecondEditToAModifiedFile)
	t.Run("aFileStagedOutside", aFileStagedOutside)
	t.Run("anOlderStashDropped", anOlderStashDropped)
	t.Run("aLinkedWorkTreeFolderDeleted", aLinkedWorkTreeFolderDeleted)
	t.Run("theBranchesOfAnAddedRemote", theBranchesOfAnAddedRemote)
}

func aSecondEditToAModifiedFile(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "added line")

	testutil.WriteFile(t, filepath.Join(repository, "notes.txt"), "first line\nadded line\nsecond edit\n")

	perusal.WaitForText(t, "second edit")
}

func aFileStagedOutside(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "0 staged · 1 unstaged")

	testutil.GitOutput(t, repository, "add", "notes.txt")

	perusal.WaitForText(t, "1 staged · 0 unstaged")
}

func anOlderStashDropped(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "stash", "push", "--message", "older stash")
	testutil.WriteFile(t, filepath.Join(repository, "notes.txt"), "first line\nnewer line\n")
	testutil.GitOutput(t, repository, "stash", "push", "--message", "newer stash")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 of 2")

	testutil.GitOutput(t, repository, "stash", "drop", "stash@{1}")

	perusal.WaitForTextGone(t, "1 of 2")
	stashes := testutil.GitOutput(t, repository, "stash", "list", "--format=%s")
	require.Equal(t, "On main: newer stash", stashes)
}

func aLinkedWorkTreeFolderDeleted(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	side := filepath.Join(t.TempDir(), "side")
	testutil.GitOutput(t, repository, "worktree", "add", "-b", "side", side)
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "2 work trees")

	err := os.RemoveAll(side)

	require.NoError(t, err)
	perusal.WaitForText(t, "· 1 work tree")
}

func theBranchesOfAnAddedRemote(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	fork := filepath.Join(t.TempDir(), "fork.git")
	testutil.GitOutput(t, repository, "clone", "--bare", repository, fork)
	testutil.GitOutput(t, fork, "branch", "other")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "1 branch ·")

	testutil.GitOutput(t, repository, "remote", "add", "fork", fork)
	testutil.GitOutput(t, repository, "fetch", "fork")

	perusal.WaitForText(t, "1 branch (1 remote)")
}

// traceGitProcesses makes each git process perusal starts write its trace to its own file in the folder it returns.
// A git process perusal started may still write its trace after perusal stops, so the trace folder's removal waits
// for it.
func traceGitProcesses(t *testing.T) string {
	t.Helper()
	traceDir, err := os.MkdirTemp("", "perusal-trace-")
	require.NoError(t, err)
	t.Cleanup(func() {
		require.EventuallyWithT(t, func(collect *assert.CollectT) {
			assert.NoError(collect, os.RemoveAll(traceDir))
		}, 10*time.Second, 200*time.Millisecond)
	})
	t.Setenv("GIT_TRACE2_PERF", traceDir)
	return traceDir
}

// idleGitCommands names the git command of each process perusal starts in repository over five polls, once its first
// loads are done.
func idleGitCommands(t *testing.T, perusal *testutil.Perusal, traceDir string, repository string) []string {
	t.Helper()
	perusal.WaitForText(t, "added line")
	perusal.WaitForText(t, "1 of 1")
	// The first poll after the start reloads everything, since nothing was loaded before it.
	time.Sleep(3 * time.Second)
	tracedBefore := traceFiles(t, traceDir)
	// Polls come every 2 s.
	time.Sleep(10 * time.Second)
	name := filepath.Base(repository)
	return tracedGitVerbs(t, traceDir, tracedBefore, []string{name})[name]
}

func statusCommands(count int) []string {
	commands := []string{}
	for range count {
		commands = append(commands, "status")
	}
	return commands
}
