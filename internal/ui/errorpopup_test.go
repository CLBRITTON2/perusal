package ui

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/internal/focus"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

func gitFailure(args []string, message string) *gitrepo.CommandError {
	return &gitrepo.CommandError{Args: args, Dir: "C:/dev/repo", Message: message, Err: &exec.ExitError{}}
}

func rejectedPush() *gitrepo.CommandError {
	return gitFailure([]string{"push", "origin", "refs/heads/main:refs/heads/main"},
		"To C:/dev/origin.git\n ! [rejected]        main -> main (fetch first)\n"+
			"error: failed to push some refs to 'C:/dev/origin.git'\n"+
			"hint: Updates were rejected because the remote contains work that you do not\n"+
			"hint: have locally.")
}

func TestKnownGitFailures(t *testing.T) {
	t.Run("rejectedPushAsksToPullFirst", rejectedPushAsksToPullFirst)
	t.Run("failedSignInNamesTheRemote", failedSignInNamesTheRemote)
	t.Run("unreachableRemoteNamesTheRemote", unreachableRemoteNamesTheRemote)
	t.Run("notAFastForwardNamesTheBranch", notAFastForwardNamesTheBranch)
	t.Run("uncommittedChangesInTheWayAskToCommitOrStash", uncommittedChangesInTheWayAskToCommitOrStash)
	t.Run("abortedRebaseSaysTheBranchIsAsItWas", abortedRebaseSaysTheBranchIsAsItWas)
	t.Run("lockFileSaysAnotherGitCommandIsRunning", lockFileSaysAnotherGitCommandIsRunning)
}

func rejectedPushAsksToPullFirst(t *testing.T) {
	body := failureBody(rejectedPush(), "main")

	require.Equal(t, []string{"The remote has commits you don't have. Pull first, then push again."}, body)
}

func failedSignInNamesTheRemote(t *testing.T) {
	failure := gitFailure([]string{"push", "origin", "main"},
		"remote: Permission to x/y.git denied.\nfatal: Authentication failed for 'https://example.com/y.git/'")

	body := failureBody(failure, "main")

	require.Equal(t, []string{"Git could not sign in to origin. Check your credentials."}, body)
}

func unreachableRemoteNamesTheRemote(t *testing.T) {
	failure := gitFailure([]string{"push", "origin", "main"},
		"fatal: 'C:/gone' does not appear to be a git repository\n"+
			"fatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights")

	body := failureBody(failure, "main")

	require.Equal(t, []string{"Could not reach origin. Check your network or the remote's address."}, body)
}

func notAFastForwardNamesTheBranch(t *testing.T) {
	failure := gitFailure([]string{"merge", "--ff-only", "@{upstream}"},
		"hint: Diverging branches can't be fast-forwarded\nfatal: Not possible to fast-forward, aborting.")

	body := failureBody(failure, "fix")

	require.Equal(t, []string{"fix and its upstream have both moved. Rebase or merge by hand."}, body)
}

func uncommittedChangesInTheWayAskToCommitOrStash(t *testing.T) {
	failure := gitFailure([]string{"switch", "fix"}, "error: Your local changes to the following files would be "+
		"overwritten by checkout:\n\tnotes.txt\nPlease commit your changes or stash them before you switch branches.")

	body := failureBody(failure, "main")

	want := []string{"You have uncommitted changes that this would overwrite. Commit or stash them first."}
	require.Equal(t, want, body)
}

func abortedRebaseSaysTheBranchIsAsItWas(t *testing.T) {
	conflict := gitFailure([]string{"rebase", "--no-autostash", "origin/main"},
		"CONFLICT (content): Merge conflict in notes.txt\nerror: could not apply 1234567... Edit notes")
	failure := fmt.Errorf("%w onto origin/main, so the branch is as it was: %w", gitrepo.ErrRebaseAborted, conflict)

	body := failureBody(failure, "fix")

	require.Equal(t, []string{"The rebase hit a conflict and was undone. fix is as it was."}, body)
}

func lockFileSaysAnotherGitCommandIsRunning(t *testing.T) {
	failure := gitFailure([]string{"add", "--", "a.go"},
		"fatal: Unable to create 'C:/dev/repo/.git/index.lock': File exists.")

	body := failureBody(failure, "main")

	require.Equal(t, []string{"Another git command is running in this repository. Try again when it finishes."}, body)
}

func TestUnknownFailures(t *testing.T) {
	t.Run("gitsMessageLosesItsPrefixesAndJoinsItsSentences", gitsMessageLosesItsPrefixesAndJoinsItsSentences)
	t.Run("aTakeFailureJoinedWithARefusalStillFindsGitsMessage", aTakeFailureJoinedWithARefusalStillFindsGitsMessage)
	t.Run("anErrorWithNoGitCommandShowsItsInnermostMessage", anErrorWithNoGitCommandShowsItsInnermostMessage)
	t.Run("anUnreachableAgentHostSaysItCouldNotReachIt", anUnreachableAgentHostSaysItCouldNotReachIt)
	t.Run("anUnreachableRemoteOfTheAgentsCopySaysItCouldNotReachIt",
		anUnreachableRemoteOfTheAgentsCopySaysItCouldNotReachIt)
}

func anUnreachableRemoteOfTheAgentsCopySaysItCouldNotReachIt(t *testing.T) {
	failure := errors.New("fetch origin in the agent's copy C:/agent/project: fatal: Could not read from remote " +
		"repository.")

	body := failureBody(failure, "")

	require.Equal(t, []string{"Could not reach the remote. Check your network or the remote's address."}, body)
}

func anUnreachableAgentHostSaysItCouldNotReachIt(t *testing.T) {
	failure := errors.New("ssh agent-host: exit status 255 (exit: exit status 255): ssh: connect to host agent-host " +
		"port 22: Connection refused")

	body := failureBody(failure, "main")

	require.Equal(t, []string{"Could not reach the agent host. Check your network or the remote's address."}, body)
}

func gitsMessageLosesItsPrefixesAndJoinsItsSentences(t *testing.T) {
	failure := gitFailure([]string{"stash", "pop", "stash@{0}"}, "error: the stash entry is\n"+
		"error: kept in case\nerror: the stash entry is\n\nhint: you need it again.\nhint: you need it again.")

	body := failureBody(failure, "main")

	require.Equal(t, []string{"The stash entry is kept in case", "You need it again."}, body)
}

func aTakeFailureJoinedWithARefusalStillFindsGitsMessage(t *testing.T) {
	message := "ssh: connect to host agent port 22: Connection refused\nfatal: Could not read from remote repository."
	fetchErr := &gitrepo.CommandError{Args: []string{"fetch", "agent", "main"}, Dir: "C:/dev/y", Message: message,
		Err: errors.New("exit status 128")}
	takeErr := fmt.Errorf("take the agent's commit 1234567 on main into C:/dev/y: %w", fetchErr)
	failure := errors.Join(errors.New("C:/dev/z has no agent copy"), takeErr)

	report := reviewing(t).failureReport("Take failed", "", failure)

	require.Equal(t, []string{"Could not reach agent. Check your network or the remote's address."}, report.body)
	require.Equal(t, "y", report.place)
}

func anErrorWithNoGitCommandShowsItsInnermostMessage(t *testing.T) {
	failure := fmt.Errorf("owner state not written: %w", errors.New("ssh agent-host: the shell exited"))

	body := failureBody(failure, "main")

	require.Equal(t, []string{"The shell exited."}, body)
}

func reviewing(t *testing.T) Model {
	t.Helper()
	return reviewingRepository(t, gitrepo.Status{Branch: "main", Files: unstagedFiles()})
}

func TestErrorPopup(t *testing.T) {
	t.Run("showsTheTitleBodyAndPlaceOfAnActionFailure", showsTheTitleBodyAndPlaceOfAnActionFailure)
	t.Run("escClosesIt", escClosesIt)
	t.Run("takesEveryKeyWhileOpen", takesEveryKeyWhileOpen)
	t.Run("aNewErrorReplacesItsText", aNewErrorReplacesItsText)
	t.Run("scrollsWithinTheTextThatDoesNotFit", scrollsWithinTheTextThatDoesNotFit)
	t.Run("aCommitRefusalStaysInTheCommitPopup", aCommitRefusalStaysInTheCommitPopup)
	t.Run("aPasteLeavesTheCommitDraftUnderItAlone", aPasteLeavesTheCommitDraftUnderItAlone)
	t.Run("aClickSelectsNoFileUnderIt", aClickSelectsNoFileUnderIt)
	t.Run("aClickSelectsNoOverviewRowUnderIt", aClickSelectsNoOverviewRowUnderIt)
	t.Run("staysOpenOverARepositorySwitch", staysOpenOverARepositorySwitch)
}

func pushRejected(t *testing.T, model Model) Model {
	t.Helper()
	return update(t, model, actionFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: rejectedPush()})
}

func aPasteLeavesTheCommitDraftUnderItAlone(t *testing.T) {
	model := typingCommitDraft(t, "Fix wrap")
	model = pushRejected(t, model)

	model = update(t, model, tea.PasteMsg{Content: " and more"})
	model = update(t, model, tea.KeyPressMsg{Code: tea.KeyEscape})
	draft := model.summaryBox.Value()

	require.Equal(t, "Fix wrap", draft)
}

func aClickSelectsNoFileUnderIt(t *testing.T) {
	model := reviewingRepository(t, gitrepo.Status{Files: twoFiles()})
	model = pushRejected(t, model)

	model = update(t, model, tea.MouseClickMsg{X: 3, Y: 3, Button: tea.MouseLeft})

	require.Equal(t, 0, model.selectedChange)
}

func aClickSelectsNoOverviewRowUnderIt(t *testing.T) {
	model := overviewOfWorkTrees(t)
	model = pushRejected(t, model)

	model = update(t, model, tea.MouseClickMsg{X: 10, Y: headerHeight + 1 + 2, Button: tea.MouseLeft})

	require.Equal(t, 0, model.overview.selected)
}

func staysOpenOverARepositorySwitch(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, tea.BlurMsg{})
	model = pushRejected(t, model)

	model = update(t, model, focus.Focus{Repositories: []gitrepo.Repository{{Dir: "C:/dev/other"}}, Refusals: []error{},
		MissingWorkTrees: []focus.MissingWorkTree{}})

	require.Equal(t, "C:/dev/other", model.repository.Dir)
	require.Equal(t, "Push failed", model.errorPopup.report.title)
}

func showsTheTitleBodyAndPlaceOfAnActionFailure(t *testing.T) {
	model := reviewing(t)

	model = update(t, model, popupFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: rejectedPush()})
	popup := ansi.Strip(model.renderErrorPopup())

	require.Contains(t, popup, "│ Push failed")
	require.Contains(t, popup, "The remote has commits you don't have.")
	require.Contains(t, popup, "│ repo · main")
	require.Contains(t, popup, "esc close")
	require.NotContains(t, popup, "j/k scroll")
	require.NotContains(t, popup, "hint")
	require.NotContains(t, popup, "git push")
}

func escClosesIt(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, actionFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: rejectedPush()})

	model = update(t, model, tea.KeyPressMsg{Code: tea.KeyEscape})

	require.False(t, model.errorPopup.open)
}

func takesEveryKeyWhileOpen(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, actionFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: rejectedPush()})

	model = update(t, model, tea.KeyPressMsg{Code: '?', Text: "?"})

	require.Equal(t, noPopup, model.popup.kind)
	require.True(t, model.errorPopup.open)
}

func aNewErrorReplacesItsText(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, actionFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: rejectedPush()})

	model = update(t, model, actionFailureMsg{title: "Pop failed", dir: "C:/dev/repo", err: errors.New("conflict")})

	require.Equal(t, "Pop failed", model.errorPopup.report.title)
	require.Equal(t, []string{"Conflict."}, model.errorPopup.report.body)
}

func scrollsWithinTheTextThatDoesNotFit(t *testing.T) {
	model := reviewing(t)
	lines := []string{}
	for index := range 60 {
		lines = append(lines, fmt.Sprintf("remote: line %d.", index))
	}
	failure := gitFailure([]string{"push"}, strings.Join(lines, "\n"))
	model = update(t, model, actionFailureMsg{title: "Push failed", dir: "C:/dev/repo", err: failure})
	top := ansi.Strip(model.renderErrorPopup())

	for range 200 {
		model = update(t, model, tea.KeyPressMsg{Code: 'j', Text: "j"})
	}
	bottom := ansi.Strip(model.renderErrorPopup())
	model = update(t, model, tea.KeyPressMsg{Code: 'k', Text: "k"})
	scrolledUp := model.errorPopup.offset
	bottomHeight := strings.Count(bottom, "\n") + 1
	maximumOffset := model.errorPopupMaximumOffset()

	require.Contains(t, top, "Line 0.")
	require.Contains(t, top, "j/k scroll")
	require.NotContains(t, bottom, "Line 0.")
	require.Contains(t, bottom, "Line 59.")
	require.Contains(t, bottom, "│ repo · main")
	require.Equal(t, 30, bottomHeight)
	require.Equal(t, maximumOffset-1, scrolledUp)
}

func aCommitRefusalStaysInTheCommitPopup(t *testing.T) {
	model := typingCommitDraft(t, "")
	failure := gitFailure([]string{"commit"}, "Aborting commit due to empty commit message.")

	model = update(t, model, popupFailureMsg{title: "Commit failed", dir: model.popup.dir, err: failure})

	require.Equal(t, commitPopup, model.popup.kind)
	require.Contains(t, model.popup.err, "Aborting commit")
	require.False(t, model.errorPopup.open)
}

func TestTheFooterOffersTheFullError(t *testing.T) {
	t.Run("showsTheHintBesideABackgroundError", showsTheHintBesideABackgroundError)
	t.Run("eOpensTheFullFooterText", eOpensTheFullFooterText)
	t.Run("aRepeatedTakeFailureOpensNoPopup", aRepeatedTakeFailureOpensNoPopup)
	t.Run("aRefusalOffersNoMore", aRefusalOffersNoMore)
}

func unreachableTake() TakeFailure {
	message := strings.Repeat("ssh: the agent host is slow, ", 10) + "\nfatal: Could not read from remote repository."
	fetchErr := &gitrepo.CommandError{Args: []string{"fetch", "agent-host", "main"}, Dir: "C:/dev/y", Message: message,
		Err: errors.New("exit status 128")}
	return TakeFailure{Err: fmt.Errorf("take C:/dev/y: %w", fetchErr)}
}

func showsTheHintBesideABackgroundError(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, tea.BlurMsg{})

	model = update(t, model, unreachableTake())
	footer := plainFooter(model)
	wantStart := " ✗ Take failed: Could not reach agent-host. Check your"
	footerStart := footer[:len(wantStart)]
	wantEnd := " e full error "
	footerEnd := footer[len(footer)-len(wantEnd):]
	footerWidth := ansi.StringWidth(footer)

	require.Equal(t, wantStart, footerStart)
	require.Equal(t, wantEnd, footerEnd)
	require.Equal(t, 120, footerWidth)
}

func eOpensTheFullFooterText(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, tea.BlurMsg{})
	model = update(t, model, unreachableTake())

	model = update(t, model, tea.KeyPressMsg{Code: 'e', Text: "e"})

	require.Equal(t, "Take failed", model.errorPopup.report.title)
	require.Equal(t, []string{"Could not reach agent-host. Check your network or the remote's address."},
		model.errorPopup.report.body)
}

func aRepeatedTakeFailureOpensNoPopup(t *testing.T) {
	model := reviewing(t)
	model = update(t, model, tea.BlurMsg{})

	model = update(t, model, unreachableTake())
	model = update(t, model, unreachableTake())

	require.False(t, model.errorPopup.open)
}

func aRefusalOffersNoMore(t *testing.T) {
	model := reviewing(t)

	model = model.withFooterError("nothing to push")
	footer := plainFooter(model)

	require.NotContains(t, footer, "e full error")
}
