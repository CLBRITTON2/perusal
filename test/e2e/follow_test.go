//go:build windows

package e2e_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/internal/focus"
	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestFollow(t *testing.T) {
	t.Run("focusFileChangeSwitchesTheReviewedRepository", focusFileChangeSwitchesTheReviewedRepository)
	t.Run("repositoryOutsideAgentDirIsRefusedWithItsReason", repositoryOutsideAgentDirIsRefusedWithItsReason)
	t.Run("gitDirTheAgentCanWriteIsRefusedWithItsReason", gitDirTheAgentCanWriteIsRefusedWithItsReason)
	t.Run("agentCommitIsTakenAsUnstagedChanges", agentCommitIsTakenAsUnstagedChanges)
	t.Run("agentCommitIsTakenIntoAnOwnerCloneWithNoCommits", agentCommitIsTakenIntoAnOwnerCloneWithNoCommits)
	t.Run("agentHostErrorShowsUntilTheHostIsReachableAgain", agentHostErrorShowsUntilTheHostIsReachableAgain)
	t.Run("configWithoutARequiredKeyFailsNamingTheKey", configWithoutARequiredKeyFailsNamingTheKey)
	t.Run("configWithAnUnknownKeyFailsNamingTheKey", configWithAnUnknownKeyFailsNamingTheKey)
	t.Run("missingConfigFailsNamingItsPath", missingConfigFailsNamingItsPath)
	t.Run("confirmCreatesTheAgentsWorkTreeInTheOwnerCopy", confirmCreatesTheAgentsWorkTreeInTheOwnerCopy)
	t.Run("syncAllMovesTheAgentsCopyAndTheNextTakeTakesNothing", syncAllMovesTheAgentsCopyAndTheNextTakeTakesNothing)
	t.Run("syncAllLeavesAnAgentCopyWithChanges", syncAllLeavesAnAgentCopyWithChanges)
	t.Run("syncAllLeavesAnAgentCopyOnAnotherBranch", syncAllLeavesAnAgentCopyOnAnotherBranch)
	t.Run("syncAllFetchesNothingInAnAgentCopyAtTheOwnersCommit", syncAllFetchesNothingInAnAgentCopyAtTheOwnersCommit)
	t.Run("syncAllFetchesAnAgentCloneAndItsWorkTree", syncAllFetchesAnAgentCloneAndItsWorkTree)
	t.Run("syncAllNamesTheAgentHostAndPathOfAFailedFetch", syncAllNamesTheAgentHostAndPathOfAFailedFetch)
	t.Run("syncAllShowsAnUnreachableAgentHostOnce", syncAllShowsAnUnreachableAgentHostOnce)
}

// While a repository is under review, a new focus waits for the terminal to lose focus, which "\x1b[O" reports.
func focusFileChangeSwitchesTheReviewedRepository(t *testing.T) {
	ownerDir := t.TempDir()
	alpha := filepath.Join(ownerDir, "alpha")
	testutil.CloneThroughBareOrigin(t, alpha)
	testutil.WriteFile(t, filepath.Join(alpha, "alpha.txt"), "alpha\n")
	beta := filepath.Join(ownerDir, "beta")
	testutil.CloneThroughBareOrigin(t, beta)
	testutil.WriteFile(t, filepath.Join(beta, "beta.txt"), "beta\n")
	testutil.DenyGuestWritesToGitDir(t, alpha)
	testutil.DenyGuestWritesToGitDir(t, beta)
	focusFile := filepath.Join(t.TempDir(), "focus.txt")
	testutil.WriteFile(t, focusFile, alpha+"\n")
	perusal := testutil.StartPerusalFollowWithConfig(t, focus.Config{AgentAccount: "Guest", FocusFile: focusFile,
		AgentDir: ownerDir, OwnerDir: ownerDir}, 160, 40)
	perusal.WaitForText(t, "alpha.txt")
	testutil.WriteFile(t, focusFile, beta+"\n")
	perusal.WaitForText(t, "next focus: beta")
	perusal.SendKeys(t, "\x1b[O")
	screen := perusal.WaitForText(t, "beta.txt")
	require.NotContains(t, screen, "alpha.txt")
}

func repositoryOutsideAgentDirIsRefusedWithItsReason(t *testing.T) {
	ownerDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	testutil.CloneThroughBareOrigin(t, outside)
	perusal := testutil.StartPerusalFollow(t, ownerDir, outside, 160, 40)
	perusal.WaitForText(t, "refused the focused pane's directory")
	perusal.WaitForText(t, "the path is outside the agent directory")
}

func gitDirTheAgentCanWriteIsRefusedWithItsReason(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	testutil.CloneThroughBareOrigin(t, clone)
	perusal := testutil.StartPerusalFollow(t, ownerDir, clone, 160, 40)
	perusal.WaitForText(t, "refused the focused pane's directory")
	perusal.WaitForText(t, "the .git directory is not write-denied to the agent account")
}

func agentCommitIsTakenAsUnstagedChanges(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	perusal := testutil.StartPerusalFollowWithConfig(t, config, 160, 40)
	perusal.WaitForText(t, "working tree clean")
	agentCommit := testutil.CommitNewFile(t, agentClone, "agent.txt")
	perusal.WaitForText(t, "agent.txt")
	ownerStatus := testutil.GitOutput(t, ownerClone, "status", "--porcelain")
	require.Equal(t, "?? agent.txt", ownerStatus)
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		ownerState, read := readOwnerState(collect, config.OwnerStateFile)
		if !read {
			return
		}
		if !assert.Len(collect, ownerState.WorkTrees, 1) {
			return
		}
		assert.Equal(collect, agentCommit, ownerState.WorkTrees[0].TakenCommit)
	}, 10*time.Second, 100*time.Millisecond)
}

func agentCommitIsTakenIntoAnOwnerCloneWithNoCommits(t *testing.T) {
	bare := testutil.EmptyBareOrigin(t)
	agentClone, ownerClone, config := agentAndOwnerClonesOf(t, bare)
	perusal := testutil.StartPerusalFollowWithConfig(t, config, 160, 40)
	perusal.WaitForText(t, "working tree clean")
	agentCommit := testutil.CommitNewFile(t, agentClone, "agent.txt")
	perusal.WaitForText(t, "agent.txt")
	ownerStatus := testutil.GitOutput(t, ownerClone, "status", "--porcelain")
	require.Equal(t, "?? agent.txt", ownerStatus)
	takenCommit := testutil.GitOutput(t, ownerClone, "rev-parse", "refs/perusal/taken/heads/main")
	require.Equal(t, agentCommit, takenCommit)
}

// The footer names the temp dirs, so the whole error needs a 400-wide screen.
func agentHostErrorShowsUntilTheHostIsReachableAgain(t *testing.T) {
	unreachableFlag := filepath.Join(t.TempDir(), "unreachable")
	t.Setenv("PERUSAL_E2E_UNREACHABLE_FLAG", unreachableFlag)
	agentClone, _, config := agentAndOwnerClonesOfOneOrigin(t)
	perusal := testutil.StartPerusalFollowWithConfig(t, config, 400, 40)
	perusal.WaitForText(t, "working tree clean")
	// Only a scan that succeeded pairs the clones, and writes the owner state, and the next scan is 15 s away.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.FileExists(collect, config.OwnerStateFile)
	}, 10*time.Second, 100*time.Millisecond)
	testutil.WriteFile(t, unreachableFlag, "")
	screen := perusal.WaitForText(t, "Connection refused")
	require.NotContains(t, screen, "kill the shell")
	require.Contains(t, screen, "exit: exit status 255")
	err := os.Remove(unreachableFlag)
	require.NoError(t, err)
	testutil.CommitNewFile(t, agentClone, "agent.txt")
	perusal.WaitForText(t, "agent.txt")
	perusal.WaitForTextGone(t, "Connection refused")
}

func configWithoutARequiredKeyFailsNamingTheKey(t *testing.T) {
	testutil.WriteFollowConfig(t, `{"agentAccount":"Guest","focusFile":"C:\\focus.txt","agentDir":"C:\\agent"}`)
	output := failedFollowOutput(t)
	require.Contains(t, output, `sets ownerDir to "", want an absolute path`)
}

func configWithAnUnknownKeyFailsNamingTheKey(t *testing.T) {
	testutil.WriteFollowConfig(t, `{"agentAccount":"Guest","focusFile":"C:\\focus.txt","agentDir":"C:\\agent",`+
		`"ownerDir":"C:\\owner","agentHots":"agent-host"}`)
	output := failedFollowOutput(t)
	require.Contains(t, output, `unknown field "agentHots"`)
}

func missingConfigFailsNamingItsPath(t *testing.T) {
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	output := failedFollowOutput(t)
	configPath := filepath.Join(appData, "perusal", "config.json")
	require.Contains(t, output, configPath)
}

// A config perusal accepts starts the screen with no terminal to draw on, which never exits, so the run has a deadline.
func failedFollowOutput(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "perusal", "follow").CombinedOutput()
	require.Error(t, err)
	return string(output)
}

func confirmCreatesTheAgentsWorkTreeInTheOwnerCopy(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	agentWorkTree := filepath.Join(config.AgentDir, "worktrees", "project", "feature")
	testutil.GitOutput(t, agentClone, "worktree", "add", "-b", "feature", agentWorkTree)
	testutil.CommitNewFile(t, agentWorkTree, "feature.txt")
	testutil.WriteFile(t, config.FocusFile, agentWorkTree+"\n")
	perusal := testutil.StartPerusalFollowWithConfig(t, config, 160, 40)
	perusal.WaitForText(t, "create worktree worktrees/project/feature")
	perusal.SendKeys(t, "c")
	perusal.WaitForText(t, "created worktree")
	workTrees := testutil.GitOutput(t, ownerClone, "worktree", "list", "--porcelain")
	ownerWorkTree := filepath.ToSlash(filepath.Join(config.OwnerDir, "worktrees", "project", "feature"))
	require.Contains(t, workTrees, ownerWorkTree)
	branch := testutil.GitOutput(t, ownerWorkTree, "branch", "--show-current")
	require.Equal(t, "feature", branch)
}

func syncAllMovesTheAgentsCopyAndTheNextTakeTakesNothing(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	// As an earlier take leaves it.
	testutil.GitOutput(t, ownerClone, "update-ref", "refs/perusal/taken/heads/main", "HEAD")
	pushed := pushCommitToTheOrigin(t, ownerClone)
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project")
	agentHead := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	require.Equal(t, pushed, agentHead)
	taken := testutil.GitOutput(t, ownerClone, "rev-parse", "refs/perusal/taken/heads/main")
	require.Equal(t, pushed, taken)
	require.Never(t, func() bool {
		return testutil.GitOutput(t, ownerClone, "status", "--porcelain") != ""
	}, 3*time.Second, 100*time.Millisecond)
	testutil.CommitNewFile(t, agentClone, "agent.txt")
	require.Eventually(t, func() bool {
		return testutil.GitOutput(t, ownerClone, "status", "--porcelain") != ""
	}, 10*time.Second, 100*time.Millisecond)
	ownerStatus := testutil.GitOutput(t, ownerClone, "status", "--porcelain")
	require.Equal(t, "?? agent.txt", ownerStatus)
}

func syncAllLeavesAnAgentCopyWithChanges(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	agentHead := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	testutil.GitOutput(t, ownerClone, "update-ref", "refs/perusal/taken/heads/main", "HEAD")
	testutil.WriteFile(t, filepath.Join(agentClone, "scratch.txt"), "scratch\n")
	pushCommitToTheOrigin(t, ownerClone)
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project")
	agentHeadAfterSync := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	require.Equal(t, agentHead, agentHeadAfterSync)
	taken := testutil.GitOutput(t, ownerClone, "rev-parse", "refs/perusal/taken/heads/main")
	require.Equal(t, agentHead, taken)
}

func syncAllLeavesAnAgentCopyOnAnotherBranch(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	agentHead := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	testutil.GitOutput(t, agentClone, "switch", "--create", "other")
	pushCommitToTheOrigin(t, ownerClone)
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository, pulled project")
	agentHeadAfterSync := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	require.Equal(t, agentHead, agentHeadAfterSync)
	takenRefs := testutil.GitOutput(t, ownerClone, "for-each-ref", "refs/perusal/taken/heads/main")
	require.Empty(t, takenRefs)
}

// A fetch writes FETCH_HEAD.
func syncAllFetchesNothingInAnAgentCopyAtTheOwnersCommit(t *testing.T) {
	agentClone, _, config := agentAndOwnerClonesOfOneOrigin(t)
	fetchHead := filepath.Join(agentClone, ".git", "FETCH_HEAD")
	testutil.GitOutput(t, agentClone, "fetch", "origin")
	before, err := os.Stat(fetchHead)
	require.NoError(t, err)
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "synced every repository")
	after, err := os.Stat(fetchHead)
	require.NoError(t, err)
	require.Equal(t, before.ModTime(), after.ModTime())
}

// The owner's commit on feature makes the agent's feature copy differ from it, so both copies are fetched.
func syncAllFetchesAnAgentCloneAndItsWorkTree(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	agentWorkTree := filepath.Join(config.AgentDir, "worktrees", "project", "feature")
	testutil.GitOutput(t, agentClone, "worktree", "add", "-b", "feature", agentWorkTree)
	ownerWorkTree := filepath.Join(config.OwnerDir, "worktrees", "project", "feature")
	testutil.GitOutput(t, ownerClone, "worktree", "add", "-b", "feature", ownerWorkTree)
	testutil.CommitNewFile(t, ownerWorkTree, "owner.txt")
	pushed := pushCommitToTheOrigin(t, ownerClone)
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	screen := perusal.WaitForText(t, "synced every repository, pulled project")
	require.NotContains(t, screen, "sync failed")
	agentHead := testutil.GitOutput(t, agentClone, "rev-parse", "HEAD")
	require.Equal(t, pushed, agentHead)
	workTreeOriginMain := testutil.GitOutput(t, agentWorkTree, "rev-parse", "origin/main")
	require.Equal(t, pushed, workTreeOriginMain)
}

func syncAllNamesTheAgentHostAndPathOfAFailedFetch(t *testing.T) {
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	pushed := pushCommitToTheOrigin(t, ownerClone)
	testutil.GitOutput(t, agentClone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))
	perusal := startFollowOnTheOverview(t, config)
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "sync failed: agent-host project: fetch origin in the agent's copy")
	ownerHead := testutil.GitOutput(t, ownerClone, "rev-parse", "HEAD")
	require.Equal(t, pushed, ownerHead)
	// The owner state is written again at the next scan, 15 s after the last one.
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		ownerState, read := readOwnerState(collect, config.OwnerStateFile)
		if !read {
			return
		}
		if !assert.Len(collect, ownerState.SyncAll.Failures, 1) {
			return
		}
		assert.Contains(collect, ownerState.SyncAll.Failures[0], "agent-host project: fetch origin in the agent's copy")
		_, err := time.Parse(time.RFC3339, ownerState.SyncAll.FinishedAt)
		assert.NoError(collect, err)
	}, 20*time.Second, 100*time.Millisecond)
}

func syncAllShowsAnUnreachableAgentHostOnce(t *testing.T) {
	unreachableFlag := filepath.Join(t.TempDir(), "unreachable")
	t.Setenv("PERUSAL_E2E_UNREACHABLE_FLAG", unreachableFlag)
	agentClone, ownerClone, config := agentAndOwnerClonesOfOneOrigin(t)
	agentWorkTree := filepath.Join(config.AgentDir, "worktrees", "project", "feature")
	testutil.GitOutput(t, agentClone, "worktree", "add", "-b", "feature", agentWorkTree)
	ownerWorkTree := filepath.Join(config.OwnerDir, "worktrees", "project", "feature")
	testutil.GitOutput(t, ownerClone, "worktree", "add", "-b", "feature", ownerWorkTree)
	pushCommitToTheOrigin(t, ownerClone)
	perusal := startFollowOnTheOverview(t, config)
	testutil.WriteFile(t, unreachableFlag, "")
	perusal.SendKeys(t, "F")
	perusal.WaitForText(t, "sync failed: agent-host: fetch origin in the agent's copies")
	// The owner state reaches the host again at the next scan, 15 s after the last one.
	require.NoError(t, os.Remove(unreachableFlag))
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		ownerState, read := readOwnerState(collect, config.OwnerStateFile)
		if !read {
			return
		}
		if !assert.Len(collect, ownerState.SyncAll.Failures, 1) {
			return
		}
		assert.Contains(collect, ownerState.SyncAll.Failures[0], "agent-host: fetch origin in the agent's copies")
	}, 20*time.Second, 100*time.Millisecond)
}

func pushCommitToTheOrigin(t *testing.T, clone string) string {
	t.Helper()
	bare := testutil.GitOutput(t, clone, "remote", "get-url", "origin")
	return testutil.PushCommitFromAnotherClone(t, bare, "remote.txt")
}

// The owner state file is written by the first scan that pairs the clones, so the poll is taking by then.
func startFollowOnTheOverview(t *testing.T, config focus.Config) *testutil.Perusal {
	t.Helper()
	perusal := testutil.StartPerusalFollowWithConfig(t, config, 160, 40)
	perusal.WaitForText(t, "working tree clean")
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.FileExists(collect, config.OwnerStateFile)
	}, 10*time.Second, 100*time.Millisecond)
	perusal.SendKeys(t, "o")
	perusal.WaitForText(t, "repositories")
	perusal.WaitForTextGone(t, "loading...")
	return perusal
}

// It reports false when the file could not be read or decoded, which it records in collect.
func readOwnerState(collect *assert.CollectT, file string) (focus.OwnerState, bool) {
	content, err := os.ReadFile(file)
	if !assert.NoError(collect, err) {
		return focus.OwnerState{}, false
	}
	ownerState := focus.OwnerState{}
	err = json.Unmarshal(content, &ownerState)
	return ownerState, assert.NoError(collect, err)
}

func agentAndOwnerClonesOfOneOrigin(t *testing.T) (string, string, focus.Config) {
	t.Helper()
	bare := testutil.BareOriginWithNotes(t)
	return agentAndOwnerClonesOf(t, bare)
}

// agentHost reaches this machine through the ssh stand-in.
func agentAndOwnerClonesOf(t *testing.T, bare string) (string, string, focus.Config) {
	t.Helper()
	root := t.TempDir()
	agentDir := filepath.Join(root, "agent")
	ownerDir := filepath.Join(root, "owner")
	agentClone := filepath.Join(agentDir, "project")
	testutil.GitOutput(t, root, "clone", bare, agentClone)
	ownerClone := filepath.Join(ownerDir, "project")
	testutil.GitOutput(t, root, "clone", bare, ownerClone)
	focusFile := filepath.Join(root, "focus.txt")
	testutil.WriteFile(t, focusFile, agentClone+"\n")
	return agentClone, ownerClone, focus.Config{FocusFile: focusFile, AgentDir: agentDir, OwnerDir: ownerDir,
		AgentHost: "agent-host", OwnerStateFile: filepath.Join(root, "owner-state.json")}
}
