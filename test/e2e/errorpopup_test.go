//go:build windows

package e2e_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestErrorPopup(t *testing.T) {
	t.Run("rejectedPushSaysToPullFirst", rejectedPushSaysToPullFirst)
	t.Run("pushToAServerThatWantsASignInSaysSo", pushToAServerThatWantsASignInSaysSo)
	t.Run("pullOfABranchThatMovedOnBothSidesSaysSo", pullOfABranchThatMovedOnBothSidesSaysSo)
	t.Run("popOverUncommittedChangesSaysToCommitOrStash", popOverUncommittedChangesSaysToCommitOrStash)
	t.Run("conflictingRebaseSaysItWasUndone", conflictingRebaseSaysItWasUndone)
	t.Run("stageWithIndexLockSaysAnotherGitCommandIsRunning", stageWithIndexLockSaysAnotherGitCommandIsRunning)
	t.Run("unknownFailureShowsGitsMessageAsSentences", unknownFailureShowsGitsMessageAsSentences)
	t.Run("errorLongerThanTheScreenScrollsInsideIt", errorLongerThanTheScreenScrollsInsideIt)
}

func startPushOfOneCommit(t *testing.T, clone string, height int) *testutil.Perusal {
	t.Helper()
	testutil.CommitNewFile(t, clone, "mine.txt")
	perusal := testutil.StartPerusal(t, clone, 160, height)
	perusal.WaitForText(t, "main ↑1")
	perusal.SendKeys(t, "P")
	perusal.WaitForText(t, "push main to origin/main")
	perusal.SendKeys(t, "\r")
	return perusal
}

// The popup wraps its sentences, so its text comes back on one line.
func waitForErrorPopup(t *testing.T, perusal *testutil.Perusal, title string) string {
	t.Helper()
	screen := perusal.WaitForText(t, "│ "+title)
	lines := strings.Split(screen, "\n")
	hasTitle := func(line string) bool { return strings.Contains(line, "│ "+title) }
	titleRow := slices.IndexFunc(lines, hasTitle)
	titleLine := lines[titleRow]
	left := utf8.RuneCountInString(titleLine[:strings.Index(titleLine, "│ "+title)])
	right := left + 1 + slices.Index([]rune(titleLine)[left+1:], '│')
	inside := []string{}
	for _, line := range lines[titleRow:] {
		runes := []rune(line)
		if len(runes) <= right || runes[left] != '│' {
			break
		}
		inside = append(inside, string(runes[left+1:right]))
	}
	return strings.Join(strings.Fields(strings.Join(inside, " ")), " ")
}

func requireNoGitWording(t *testing.T, popup string) {
	t.Helper()
	for _, gitWording := range []string{"hint:", "error:", "fatal:", "remote:", "exit status", "git push", "run git"} {
		require.NotContains(t, popup, gitWording)
	}
}

func rejectedPushSaysToPullFirst(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.PushCommitFromAnotherClone(t, bare, "other.txt")
	perusal := startPushOfOneCommit(t, clone, 40)
	popup := waitForErrorPopup(t, perusal, "Push failed")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "esc close")
	wantStart := "Push failed The remote has commits you don't have. Pull first, then push again. "
	popupStart := popup[:len(wantStart)]
	wantEnd := " project · main esc close"
	popupEnd := popup[len(popup)-len(wantEnd):]
	require.Equal(t, wantStart, popupStart)
	require.Equal(t, wantEnd, popupEnd)
	requireNoGitWording(t, popup)
}

func refuseEverySignIn(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("WWW-Authenticate", `Basic realm="project"`)
	writer.WriteHeader(http.StatusUnauthorized)
}

// The empty credential.helper drops every helper the machine's git config sets, so git has no one to ask.
func pushToAServerThatWantsASignInSaysSo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(refuseEverySignIn))
	t.Cleanup(server.Close)
	clone := filepath.Join(t.TempDir(), "project")
	testutil.CloneThroughBareOrigin(t, clone)
	testutil.GitOutput(t, clone, "remote", "set-url", "origin", server.URL+"/project.git")
	testutil.GitOutput(t, clone, "config", "credential.helper", "")
	perusal := startPushOfOneCommit(t, clone, 40)
	popup := waitForErrorPopup(t, perusal, "Push failed")
	require.Contains(t, popup, "Git could not sign in to origin. Check your credentials.")
	requireNoGitWording(t, popup)
}

func pullOfABranchThatMovedOnBothSidesSaysSo(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.CommitNewFile(t, clone, "mine.txt")
	testutil.PushCommitFromAnotherClone(t, bare, "other.txt")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "nothing to pull")
	perusal.SendKeys(t, "p")
	popup := waitForErrorPopup(t, perusal, "Pull failed")
	require.Contains(t, popup, "main and its upstream have both moved. Rebase or merge by hand.")
	requireNoGitWording(t, popup)
}

func popOverUncommittedChangesSaysToCommitOrStash(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.GitOutput(t, repository, "stash", "push")
	testutil.WriteFile(t, filepath.Join(repository, "notes.txt"), "uncommitted line\n")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "M notes.txt")
	perusal.SendKeys(t, "S")
	perusal.WaitForText(t, "WIP on main")
	perusal.SendKeys(t, "\r")
	popup := waitForErrorPopup(t, perusal, "Pop failed")
	require.Contains(t, popup, "You have uncommitted changes that this would overwrite. Commit or stash them first.")
	requireNoGitWording(t, popup)
}

func conflictingRebaseSaysItWasUndone(t *testing.T) {
	ownerDir := t.TempDir()
	clone := filepath.Join(ownerDir, "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	testutil.GitOutput(t, clone, "switch", "--create", "feature", "--no-track", "origin/main")
	testutil.WriteFile(t, filepath.Join(clone, "notes.txt"), "feature line\n")
	testutil.GitOutput(t, clone, "commit", "--all", "--message", "Edit notes on feature")
	featureHead := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	otherClone := t.TempDir()
	testutil.GitOutput(t, otherClone, "clone", bare, otherClone)
	testutil.WriteFile(t, filepath.Join(otherClone, "notes.txt"), "main line\n")
	testutil.GitOutput(t, otherClone, "commit", "--all", "--message", "Edit notes on main")
	testutil.GitOutput(t, otherClone, "push", "origin", "main")
	testutil.DenyGuestWritesToGitDir(t, clone)
	perusal := startPerusalOnTheOverview(t, ownerDir, clone, 160, "↑1 unpublished")
	perusal.SendKeys(t, "R")
	popup := waitForErrorPopup(t, perusal, "Rebase failed")
	require.Contains(t, popup, "The rebase hit a conflict and was undone. feature is as it was.")
	requireNoGitWording(t, popup)
	headAfter := testutil.GitOutput(t, clone, "rev-parse", "HEAD")
	require.Equal(t, featureHead, headAfter)
}

func stageWithIndexLockSaysAnotherGitCommandIsRunning(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	testutil.WriteFile(t, filepath.Join(repository, ".git", "index.lock"), "")
	perusal := testutil.StartPerusal(t, repository, 160, 40)
	perusal.WaitForText(t, "0 staged · 1 unstaged")
	perusal.SendKeys(t, " ")
	popup := waitForErrorPopup(t, perusal, "Stage failed")
	require.Contains(t, popup, "Another git command is running in this repository. Try again when it finishes.")
	requireNoGitWording(t, popup)
}

func unknownFailureShowsGitsMessageAsSentences(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	hook := "#!/bin/sh\necho 'Pushes to main are closed' >&2\necho 'until the release.' >&2\nexit 1\n"
	testutil.WriteFile(t, filepath.Join(bare, "hooks", "pre-receive"), hook)
	perusal := startPushOfOneCommit(t, clone, 40)
	popup := waitForErrorPopup(t, perusal, "Push failed")
	require.Contains(t, popup, "Pushes to main are closed until the release.")
	require.Contains(t, popup, "pre-receive hook declined")
	requireNoGitWording(t, popup)
}

// The bare origin's pre-receive hook refuses every push with 80 lines, which git shows as remote: lines.
func errorLongerThanTheScreenScrollsInsideIt(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "project")
	bare := testutil.CloneThroughBareOrigin(t, clone)
	hook := "#!/bin/sh\nfor line in $(seq 1 80); do echo \"refused line $line.\" >&2; done\nexit 1\n"
	testutil.WriteFile(t, filepath.Join(bare, "hooks", "pre-receive"), hook)
	perusal := startPushOfOneCommit(t, clone, 24)
	top := perusal.WaitForText(t, "j/k scroll")
	perusal.SendKeys(t, strings.Repeat("j", 200))
	bottom := perusal.WaitForText(t, " · main")
	screenRows := strings.Split(strings.TrimRight(bottom, "\n"), "\n")
	require.Contains(t, top, "│ Push failed")
	require.Contains(t, top, "Refused line 1.")
	require.Contains(t, top, "╭")
	require.Contains(t, top, "╰")
	require.Contains(t, bottom, "│ Push failed")
	require.Contains(t, bottom, "pre-receive hook declined")
	require.NotContains(t, bottom, "Refused line 1.")
	require.Contains(t, bottom, "╰")
	require.Contains(t, bottom, "esc close")
	require.Len(t, screenRows, 24)
}
