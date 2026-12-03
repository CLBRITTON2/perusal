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
	t.Run("agentHostErrorShowsUntilTheHostIsReachableAgain", agentHostErrorShowsUntilTheHostIsReachableAgain)
	t.Run("configWithoutARequiredKeyFailsNamingTheKey", configWithoutARequiredKeyFailsNamingTheKey)
	t.Run("configWithAnUnknownKeyFailsNamingTheKey", configWithAnUnknownKeyFailsNamingTheKey)
	t.Run("missingConfigFailsNamingItsPath", missingConfigFailsNamingItsPath)
	t.Run("confirmCreatesTheAgentsWorkTreeInTheOwnerCopy", confirmCreatesTheAgentsWorkTreeInTheOwnerCopy)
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
		content, err := os.ReadFile(config.OwnerStateFile)
		if !assert.NoError(collect, err) {
			return
		}
		ownerState := focus.OwnerState{}
		err = json.Unmarshal(content, &ownerState)
		if !assert.NoError(collect, err) {
			return
		}
		if !assert.Len(collect, ownerState.WorkTrees, 1) {
			return
		}
		assert.Equal(collect, agentCommit, ownerState.WorkTrees[0].TakenCommit)
	}, 10*time.Second, 100*time.Millisecond)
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

// agentHost reaches this machine through the ssh stand-in.
func agentAndOwnerClonesOfOneOrigin(t *testing.T) (string, string, focus.Config) {
	t.Helper()
	root := t.TempDir()
	agentDir := filepath.Join(root, "agent")
	ownerDir := filepath.Join(root, "owner")
	agentClone := filepath.Join(agentDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, agentClone)
	ownerClone := filepath.Join(ownerDir, "project")
	testutil.GitOutput(t, root, "clone", bare, ownerClone)
	focusFile := filepath.Join(root, "focus.txt")
	testutil.WriteFile(t, focusFile, agentClone+"\n")
	return agentClone, ownerClone, focus.Config{FocusFile: focusFile, AgentDir: agentDir, OwnerDir: ownerDir,
		AgentHost: "agent-host", OwnerStateFile: filepath.Join(root, "owner-state.json")}
}
