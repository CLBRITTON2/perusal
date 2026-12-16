//go:build windows

package e2e_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestOverview(t *testing.T) {
	t.Run("sortByWorkAndHideNoWorkComeBackAfterARestart", sortByWorkAndHideNoWorkComeBackAfterARestart)
	t.Run("refreshListsANewRepository", refreshListsANewRepository)
	t.Run("tabLeavesTheFilterQuerySoJMovesTheSelection", tabLeavesTheFilterQuerySoJMovesTheSelection)
	t.Run("arrowsMoveTheSelectionWhileFiltering", arrowsMoveTheSelectionWhileFiltering)
	t.Run("aSecondOpenRunsOnlyGitStatusOnUnchangedRows", aSecondOpenRunsOnlyGitStatusOnUnchangedRows)
	t.Run("aSecondOpenShowsTheChangesMadeOutside", aSecondOpenShowsTheChangesMadeOutside)
}

// alpha is focused and clean, beta clean and zulu has work. The selection stays on alpha, so j selects the second row,
// which is zulu, whose draft.txt the details show, only once the rows are sorted by work.
func sortByWorkAndHideNoWorkComeBackAfterARestart(t *testing.T) {
	ownerDir := t.TempDir()
	alpha := filepath.Join(ownerDir, "alpha")
	testutil.CloneThroughBareOrigin(t, alpha)
	beta := filepath.Join(ownerDir, "beta")
	testutil.CloneThroughBareOrigin(t, beta)
	zulu := filepath.Join(ownerDir, "zulu")
	testutil.CloneThroughBareOrigin(t, zulu)
	testutil.WriteFile(t, filepath.Join(zulu, "draft.txt"), "draft\n")
	testutil.DenyGuestWritesToGitDir(t, alpha)
	testutil.DenyGuestWritesToGitDir(t, beta)
	testutil.DenyGuestWritesToGitDir(t, zulu)
	perusal := startPerusalOnTheOverview(t, ownerDir, alpha, 160, "1 changed")
	perusal.WaitForTextGone(t, "loading...")
	// A blank frame mid-redraw also lacks "loading...", so a loaded row has to show again before s sorts.
	perusal.WaitForText(t, "1 changed")
	perusal.SendKeys(t, "s")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "h")
	perusal.WaitForText(t, "repositories with work")
	perusal.WaitForTextGone(t, "beta")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "repositories with work")
	perusal.WaitForText(t, "working tree clean")
	perusal.SendKeys(t, "q")
	exitCode := perusal.WaitForExit(t)
	require.Zero(t, exitCode)
	restarted := perusal.Restart(t)
	restarted.WaitForText(t, "work tree")
	restarted.SendKeys(t, "o")
	restarted.WaitForText(t, "repositories with work")
	restarted.WaitForText(t, "zulu")
	restarted.WaitForTextGone(t, "loading...")
	hidingScreen := restarted.WaitForText(t, "1 changed")
	require.NotContains(t, hidingScreen, "beta")
	restarted.SendKeys(t, "h")
	restarted.WaitForText(t, "beta")
	restarted.SendKeys(t, "j")
	restarted.WaitForText(t, "draft.txt")
}

// mike sorts after alpha, so j selects it.
func refreshListsANewRepository(t *testing.T) {
	ownerDir := t.TempDir()
	alpha := filepath.Join(ownerDir, "alpha")
	testutil.CloneThroughBareOrigin(t, alpha)
	testutil.DenyGuestWritesToGitDir(t, alpha)
	perusal := startPerusalOnTheOverview(t, ownerDir, alpha, 160, "nothing to pull")
	mike := filepath.Join(ownerDir, "mike")
	testutil.CloneThroughBareOrigin(t, mike)
	testutil.WriteFile(t, filepath.Join(mike, "notes.txt"), "first line\nadded line\n")
	testutil.DenyGuestWritesToGitDir(t, mike)
	perusal.SendKeys(t, "r")
	perusal.WaitForText(t, "1 changed")
	perusal.SendKeys(t, "j")
	perusal.SendKeys(t, "\r")
	perusal.WaitForTextGone(t, "repositories")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
}

// "alp" matches alpha and alpine but not zulu. Typed into the query, j would leave no row matching "alpj".
func tabLeavesTheFilterQuerySoJMovesTheSelection(t *testing.T) {
	ownerDir := alphaAlpineAndZuluWithADraftInAlpine(t)
	perusal := startPerusalOnTheOverview(t, ownerDir, filepath.Join(ownerDir, "alpha"), 160, "1 changed")
	perusal.SendKeys(t, "/alp")
	perusal.WaitForTextGone(t, "zulu")
	perusal.SendKeys(t, "\t")
	perusal.SendKeys(t, "j")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForText(t, "zulu")
}

func arrowsMoveTheSelectionWhileFiltering(t *testing.T) {
	ownerDir := alphaAlpineAndZuluWithADraftInAlpine(t)
	perusal := startPerusalOnTheOverview(t, ownerDir, filepath.Join(ownerDir, "alpha"), 160, "1 changed")
	perusal.SendKeys(t, "/alp")
	perusal.WaitForTextGone(t, "zulu")
	perusal.SendKeys(t, "\x1b[B")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\x1b[A")
	perusal.WaitForTextGone(t, "draft.txt")
	perusal.SendKeys(t, "\x1b[B")
	perusal.WaitForText(t, "draft.txt")
	perusal.SendKeys(t, "\r")
	perusal.WaitForTextGone(t, "repositories")
	perusal.WaitForText(t, "0 staged · 1 unstaged")
}

func alphaAlpineAndZuluWithADraftInAlpine(t *testing.T) string {
	t.Helper()
	ownerDir := t.TempDir()
	for _, name := range []string{"alpha", "alpine", "zulu"} {
		clone := filepath.Join(ownerDir, name)
		testutil.CloneThroughBareOrigin(t, clone)
		testutil.DenyGuestWritesToGitDir(t, clone)
	}
	testutil.WriteFile(t, filepath.Join(ownerDir, "alpine", "draft.txt"), "draft\n")
	return ownerDir
}

// alpha is focused, so its status poll leaves it out of the git process count.
func aSecondOpenRunsOnlyGitStatusOnUnchangedRows(t *testing.T) {
	ownerDir := alphaAlpineAndZuluWithADraftInAlpine(t)
	traceDir := t.TempDir()
	perusal := startTracedPerusalOnTheOverview(t, ownerDir, traceDir, "1 changed")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "repositories")
	tracedBefore := traceFiles(t, traceDir)

	perusal.SendKeys(t, "o")
	screen := perusal.WaitForText(t, "repositories")
	verbs := func() map[string][]string {
		return tracedGitVerbs(t, traceDir, tracedBefore, []string{"alpine", "zulu"})
	}

	require.NotContains(t, screen, "loading...")
	require.Contains(t, screen, "1 changed")
	want := map[string][]string{"alpine": {"status"}, "zulu": {"status"}}
	require.EventuallyWithT(t, func(collect *assert.CollectT) {
		assert.Equal(collect, want, verbs())
	}, 10*time.Second, 100*time.Millisecond)
	require.Never(t, func() bool {
		return !reflect.DeepEqual(want, verbs())
	}, time.Second, 100*time.Millisecond)
}

func aSecondOpenShowsTheChangesMadeOutside(t *testing.T) {
	ownerDir := t.TempDir()
	for _, name := range []string{"alpha", "alpine", "zulu"} {
		testutil.CloneThroughBareOrigin(t, filepath.Join(ownerDir, name))
	}
	alpha := filepath.Join(ownerDir, "alpha")
	alphaSide := filepath.Join(ownerDir, "alpha-side")
	testutil.GitOutput(t, alpha, "worktree", "add", "-b", "side", alphaSide)
	for _, name := range []string{"alpha", "alpine", "zulu"} {
		testutil.DenyGuestWritesToGitDir(t, filepath.Join(ownerDir, name))
	}
	traceDir := t.TempDir()
	perusal := startTracedPerusalOnTheOverview(t, ownerDir, traceDir, "nothing to pull")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "repositories")
	testutil.CommitNewFile(t, filepath.Join(ownerDir, "alpine"), "outside.txt")
	testutil.WriteFile(t, filepath.Join(ownerDir, "zulu", "edit.txt"), "edit\n")
	testutil.GitOutput(t, alpha, "worktree", "remove", alphaSide)
	tracedBefore := traceFiles(t, traceDir)

	perusal.SendKeys(t, "o")
	perusal.WaitForText(t, "↑1")
	perusal.WaitForText(t, "1 changed")
	screen := perusal.WaitForTextGone(t, "alpha-side")
	zuluVerbs := func() []string {
		return tracedGitVerbs(t, traceDir, tracedBefore, []string{"zulu"})["zulu"]
	}

	require.NotContains(t, screen, "loading...")
	alpineVerbs := tracedGitVerbs(t, traceDir, tracedBefore, []string{"alpine"})["alpine"]
	require.Greater(t, len(alpineVerbs), 1)
	require.Never(t, func() bool {
		return !slices.Equal([]string{"status"}, zuluVerbs())
	}, time.Second, 100*time.Millisecond)
}

func startTracedPerusalOnTheOverview(t *testing.T, ownerDir string, traceDir string,
	loadedText string) *testutil.Perusal {
	t.Helper()
	t.Setenv("GIT_TRACE2_PERF", traceDir)
	perusal := startPerusalOnTheOverview(t, ownerDir, filepath.Join(ownerDir, "alpha"), 160, loadedText)
	// The test's own git calls are left out of the trace.
	err := os.Unsetenv("GIT_TRACE2_PERF")
	require.NoError(t, err)
	perusal.WaitForTextGone(t, "loading...")
	return perusal
}

func tracedGitVerbs(t *testing.T, traceDir string, tracedBefore []string, workTrees []string) map[string][]string {
	t.Helper()
	verbs := map[string][]string{}
	for _, command := range tracedGitCommands(t, traceDir, tracedBefore) {
		name := filepath.Base(command.workTree)
		if slices.Contains(workTrees, name) {
			verbs[name] = append(verbs[name], command.verb)
		}
	}
	for name := range verbs {
		slices.Sort(verbs[name])
	}
	return verbs
}

// A git process as its GIT_TRACE2_PERF file names it. workTree is empty for a command that opens no repository, as
// check-ref-format.
type tracedCommand struct {
	verb     string
	workTree string
}

// tracedGitCommands reads each trace file in traceDir that is not in tracedBefore.
func tracedGitCommands(t *testing.T, traceDir string, tracedBefore []string) []tracedCommand {
	t.Helper()
	commands := []tracedCommand{}
	for _, file := range traceFiles(t, traceDir) {
		if slices.Contains(tracedBefore, file) {
			continue
		}
		verb, workTree := tracedGitCommand(t, filepath.Join(traceDir, file))
		commands = append(commands, tracedCommand{verb: verb, workTree: workTree})
	}
	return commands
}

func traceFiles(t *testing.T, traceDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(traceDir)
	require.NoError(t, err)
	files := []string{}
	for _, entry := range entries {
		files = append(files, entry.Name())
	}
	return files
}

// Reads the start and def_repo events of a GIT_TRACE2_PERF file.
func tracedGitCommand(t *testing.T, traceFile string) (string, string) {
	t.Helper()
	trace, err := os.ReadFile(traceFile)
	require.NoError(t, err)
	verb := ""
	workTree := ""
	for line := range strings.Lines(string(trace)) {
		fields := strings.Split(line, "|")
		if len(fields) < 6 {
			continue
		}
		value := strings.TrimSpace(fields[len(fields)-1])
		switch strings.TrimSpace(fields[3]) {
		case "start":
			arguments := strings.Fields(value)
			if len(arguments) > 1 {
				verb = arguments[1]
			}
		case "def_repo":
			workTree = strings.TrimPrefix(value, "worktree:")
		}
	}
	return verb, workTree
}
