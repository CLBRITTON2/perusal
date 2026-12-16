package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/internal/focus"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

func TestReadOwnerWorkTree(t *testing.T) {
	t.Run("aSquashMergedBranchWithAGoneUpstreamNamesTheBranchItIsMergedInto",
		aSquashMergedBranchWithAGoneUpstreamNamesTheBranchItIsMergedInto)
	t.Run("aSquashMergedBranchWithALiveUpstreamNamesTheBranchItIsMergedInto",
		aSquashMergedBranchWithALiveUpstreamNamesTheBranchItIsMergedInto)
	t.Run("aFreshBranchAtOriginsMainIsNotMerged", aFreshBranchAtOriginsMainIsNotMerged)
	t.Run("aBranchWithAChangeOriginsMainLacksIsNotMerged", aBranchWithAChangeOriginsMainLacksIsNotMerged)
	t.Run("listsTheFirstFiftyChangedFilesAndCountsThemAll", listsTheFirstFiftyChangedFilesAndCountsThemAll)
}

func aSquashMergedBranchWithAGoneUpstreamNamesTheBranchItIsMergedInto(t *testing.T) {
	clone := squashMergedBranchWithAGoneUpstream(t)
	workRepository := openedFoundAt(t, "work", clone)

	workTree, err := ReadOwnerWorkTree(context.Background(), workRepository)

	require.NoError(t, err)
	head := gitIn(t, clone, "rev-parse", "HEAD")
	want := focus.OwnerWorkTree{Branch: "fix", Head: head, HeadSubject: "Fix the parser",
		ChangedFiles: []string{}, BehindDefault: 1, MergedInto: "origin/main"}
	require.Equal(t, want, workTree)
}

func aSquashMergedBranchWithALiveUpstreamNamesTheBranchItIsMergedInto(t *testing.T) {
	clone := squashMergedBranchWithALiveUpstream(t)
	workRepository := openedFoundAt(t, "work", clone)

	workTree, err := ReadOwnerWorkTree(context.Background(), workRepository)

	require.NoError(t, err)
	require.Equal(t, "origin/fix", workTree.Upstream)
	require.Equal(t, "origin/main", workTree.MergedInto)
}

func aFreshBranchAtOriginsMainIsNotMerged(t *testing.T) {
	clone := squashMergedBranchWithALiveUpstream(t)
	gitIn(t, clone, "switch", "--create", "fresh", "origin/main")
	workRepository := openedFoundAt(t, "work", clone)

	workTree, err := ReadOwnerWorkTree(context.Background(), workRepository)

	require.NoError(t, err)
	require.Equal(t, "fresh", workTree.Branch)
	require.Empty(t, workTree.MergedInto)
}

func aBranchWithAChangeOriginsMainLacksIsNotMerged(t *testing.T) {
	clone := squashMergedBranchWithALiveUpstream(t)
	lexerPath := filepath.Join(clone, "lexer.go")
	err := os.WriteFile(lexerPath, []byte("package parser\n"), 0o600)
	require.NoError(t, err)
	gitIn(t, clone, "add", "lexer.go")
	gitIn(t, clone, "commit", "--message", "Add the lexer")
	workRepository := openedFoundAt(t, "work", clone)

	workTree, err := ReadOwnerWorkTree(context.Background(), workRepository)

	require.NoError(t, err)
	require.Empty(t, workTree.MergedInto)
}

func listsTheFirstFiftyChangedFilesAndCountsThemAll(t *testing.T) {
	clone := squashMergedBranchWithAGoneUpstream(t)
	for index := range 51 {
		name := fmt.Sprintf("new%02d.txt", index)
		path := filepath.Join(clone, name)
		err := os.WriteFile(path, []byte("new\n"), 0o600)
		require.NoError(t, err)
	}
	workRepository := openedFoundAt(t, "work", clone)

	workTree, err := ReadOwnerWorkTree(context.Background(), workRepository)

	require.NoError(t, err)
	require.Len(t, workTree.ChangedFiles, 50)
	require.Equal(t, "new49.txt", workTree.ChangedFiles[49])
	require.Equal(t, 51, workTree.ChangedFileCount)
	require.Equal(t, "origin/main", workTree.MergedInto)
}

// The squash-merged branch loads as finished, which p would leave for main, uncommitted edit and all.
func TestARefreshedRowWithAnEditSinceItsLoadIsNotFinished(t *testing.T) {
	clone := squashMergedBranchWithAGoneUpstream(t)
	workRepository := openedFoundAt(t, "work", clone)
	kept, err := loadStampedOverviewRow(context.Background(), workRepository, cloneRefsOf(workRepository),
		mergeCheck{})
	require.NoError(t, err)
	require.True(t, kept.finished)
	err = os.WriteFile(filepath.Join(clone, "lexer.go"), []byte("package parser\n"), 0o600)
	require.NoError(t, err)

	refreshed := overviewRowRefreshRequest{kept: kept, refs: cloneRefsOf(workRepository)}.refresh()

	require.IsType(t, overviewRowMsg{}, refreshed)
	require.False(t, refreshed.(overviewRowMsg).row.finished)
}

func TestLoadOverviewRow(t *testing.T) {
	t.Run("reusesTheLastMergeAnswerWhileHeadAndTheDefaultBranchStay",
		reusesTheLastMergeAnswerWhileHeadAndTheDefaultBranchStay)
	t.Run("asksAgainWhetherHeadIsMergedOnceTheDefaultBranchMoved", asksAgainWhetherHeadIsMergedOnceTheDefaultBranchMoved)
	t.Run("countsTheCommitsOnNoRemoteFromTheirLog", countsTheCommitsOnNoRemoteFromTheirLog)
	t.Run("countsTheCommitsOnNoRemotePastTheLogLimit", countsTheCommitsOnNoRemotePastTheLogLimit)
}

// The squash-merged branch is merged, so a load that finds it unfinished took the last answer.
func reusesTheLastMergeAnswerWhileHeadAndTheDefaultBranchStay(t *testing.T) {
	clone := squashMergedBranchWithAGoneUpstream(t)
	workRepository := openedFoundAt(t, "work", clone)
	head := gitIn(t, clone, "rev-parse", "HEAD")
	defaultCommit := gitIn(t, clone, "rev-parse", "origin/main")
	lastMerge := mergeCheck{head: head, defaultCommit: defaultCommit, merged: false}

	row, err := loadOverviewRow(context.Background(), workRepository, cloneRefsOf(workRepository), lastMerge)

	require.NoError(t, err)
	require.False(t, row.finished)
}

func asksAgainWhetherHeadIsMergedOnceTheDefaultBranchMoved(t *testing.T) {
	clone := squashMergedBranchWithAGoneUpstream(t)
	workRepository := openedFoundAt(t, "work", clone)
	head := gitIn(t, clone, "rev-parse", "HEAD")
	olderDefaultCommit := gitIn(t, clone, "rev-parse", "origin/main~1")
	lastMerge := mergeCheck{head: head, defaultCommit: olderDefaultCommit, merged: false}

	row, err := loadOverviewRow(context.Background(), workRepository, cloneRefsOf(workRepository), lastMerge)

	require.NoError(t, err)
	require.True(t, row.finished)
	defaultCommit := gitIn(t, clone, "rev-parse", "origin/main")
	require.Equal(t, defaultCommit, row.lastMerge.defaultCommit)
}

func countsTheCommitsOnNoRemoteFromTheirLog(t *testing.T) {
	clone := squashMergedBranchWithALiveUpstream(t)
	gitIn(t, clone, "switch", "--create", "local", "--no-track")
	gitIn(t, clone, "commit", "--allow-empty", "--message", "Local")
	workRepository := openedFoundAt(t, "work", clone)

	row, err := loadOverviewRow(context.Background(), workRepository, cloneRefsOf(workRepository), mergeCheck{})

	require.NoError(t, err)
	require.Equal(t, 1, row.commitsOnNoRemote)
}

func countsTheCommitsOnNoRemotePastTheLogLimit(t *testing.T) {
	clone := squashMergedBranchWithALiveUpstream(t)
	gitIn(t, clone, "switch", "--create", "local", "--no-track")
	for index := range overviewCommitLimit + 1 {
		gitIn(t, clone, "commit", "--allow-empty", "--message", fmt.Sprintf("Local %d", index))
	}
	workRepository := openedFoundAt(t, "work", clone)

	row, err := loadOverviewRow(context.Background(), workRepository, cloneRefsOf(workRepository), mergeCheck{})

	require.NoError(t, err)
	require.Len(t, row.outgoing, overviewCommitLimit)
	require.Equal(t, overviewCommitLimit+1, row.commitsOnNoRemote)
}

func TestKeptAfterFetch(t *testing.T) {
	t.Run("keepsARowWhenTheFetchMovedNothingItShows", keepsARowWhenTheFetchMovedNothingItShows)
	t.Run("loadsARowAgainWhenItsGitStateFilesChanged", loadsARowAgainWhenItsGitStateFilesChanged)
	t.Run("loadsARowAgainWhenTheFetchMovedItsUpstream", loadsARowAgainWhenTheFetchMovedItsUpstream)
	t.Run("loadsARowAgainWhenTheFetchMovedTheDefaultBranch", loadsARowAgainWhenTheFetchMovedTheDefaultBranch)
	t.Run("loadsAnUnpublishedBranchAgainWhenTheFetchMovedAnyRemoteBranch",
		loadsAnUnpublishedBranchAgainWhenTheFetchMovedAnyRemoteBranch)
}

func keepsARowWhenTheFetchMovedNothingItShows(t *testing.T) {
	kept := publishedFeatureRow()
	status := gitrepo.Status{Branch: "feature", Tracking: gitrepo.Tracking{Upstream: "origin/feature"},
		HasCommits: true, Files: []gitrepo.FileStatus{{Path: "edit.txt"}}}

	row, isKept := keptAfterFetch(kept, kept.stamps, status, []string{"refs/remotes/origin/other"})

	require.True(t, isKept)
	require.Equal(t, status, row.status)
	require.Equal(t, kept.outgoing, row.outgoing)
}

func loadsARowAgainWhenItsGitStateFilesChanged(t *testing.T) {
	kept := publishedFeatureRow()
	stamps := []gitrepo.FileStamp{{Path: "HEAD", Exists: true, Size: 41, ModifiedAtUnixNano: 2}}

	_, isKept := keptAfterFetch(kept, stamps, kept.status, []string{})

	require.False(t, isKept)
}

func loadsARowAgainWhenTheFetchMovedItsUpstream(t *testing.T) {
	kept := publishedFeatureRow()

	_, isKept := keptAfterFetch(kept, kept.stamps, kept.status, []string{"refs/remotes/origin/feature"})

	require.False(t, isKept)
}

func loadsARowAgainWhenTheFetchMovedTheDefaultBranch(t *testing.T) {
	kept := publishedFeatureRow()

	_, isKept := keptAfterFetch(kept, kept.stamps, kept.status, []string{"refs/remotes/origin/main"})

	require.False(t, isKept)
}

func loadsAnUnpublishedBranchAgainWhenTheFetchMovedAnyRemoteBranch(t *testing.T) {
	kept := publishedFeatureRow()
	kept.status.Upstream = ""

	_, isKept := keptAfterFetch(kept, kept.stamps, kept.status, []string{"refs/remotes/origin/other"})

	require.False(t, isKept)
}

func publishedFeatureRow() repositoryRow {
	return repositoryRow{FoundRepository: foundAt("work", "C:/dev/work"),
		stamps:        []gitrepo.FileStamp{{Path: "HEAD", Exists: true, Size: 41, ModifiedAtUnixNano: 1}},
		status:        gitrepo.Status{Branch: "feature", Tracking: gitrepo.Tracking{Upstream: "origin/feature"}},
		defaultBranch: gitrepo.RemoteBranch{Ref: "origin/main", Name: "main"},
		outgoing:      []gitrepo.Commit{{Hash: "feature"}}}
}

func openedFoundAt(t *testing.T, relativePath string, dir string) focus.FoundRepository {
	t.Helper()
	repository, err := gitrepo.Open(context.Background(), gitrepo.Repository{Dir: dir})
	require.NoError(t, err)
	return focus.FoundRepository{RelativePath: relativePath, Repository: repository}
}

func cloneRefsOf(found focus.FoundRepository) cloneRefsRead {
	return onceCloneRefs(context.Background(), found.Repository)
}

func squashMergedBranchWithAGoneUpstream(t *testing.T) string {
	t.Helper()
	clone := squashMergedBranchWithALiveUpstream(t)
	gitIn(t, clone, "push", "--delete", "origin", "fix")
	gitIn(t, clone, "fetch", "--prune")
	return clone
}

func squashMergedBranchWithALiveUpstream(t *testing.T) string {
	t.Helper()
	useTestIdentity(t)
	parent := t.TempDir()
	remote := filepath.Join(parent, "remote.git")
	clone := filepath.Join(parent, "work")
	gitIn(t, parent, "init", "--bare", "--initial-branch=main", remote)
	gitIn(t, parent, "clone", remote, clone)
	gitIn(t, clone, "commit", "--allow-empty", "--message", "Start")
	gitIn(t, clone, "push", "origin", "main")
	gitIn(t, clone, "remote", "set-head", "origin", "main")
	gitIn(t, clone, "switch", "--create", "fix")
	commitParser(t, clone, "Fix the parser")
	gitIn(t, clone, "push", "--set-upstream", "origin", "fix")
	gitIn(t, clone, "switch", "main")
	commitParser(t, clone, "Fix the parser (#1)")
	gitIn(t, clone, "push", "origin", "main")
	gitIn(t, clone, "switch", "fix")
	return clone
}

func useTestIdentity(t *testing.T) {
	t.Helper()
	for name, value := range map[string]string{
		"GIT_AUTHOR_NAME": "perusal", "GIT_AUTHOR_EMAIL": "perusal@example.com",
		"GIT_COMMITTER_NAME": "perusal", "GIT_COMMITTER_EMAIL": "perusal@example.com",
		"GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "commit.gpgsign", "GIT_CONFIG_VALUE_0": "false",
		"GIT_CONFIG_KEY_1": "core.hooksPath", "GIT_CONFIG_VALUE_1": t.TempDir(),
	} {
		t.Setenv(name, value)
	}
}

func commitParser(t *testing.T, clone string, message string) {
	t.Helper()
	parserPath := filepath.Join(clone, "parser.go")
	err := os.WriteFile(parserPath, []byte("package parser\n"), 0o600)
	require.NoError(t, err)
	gitIn(t, clone, "add", "parser.go")
	gitIn(t, clone, "commit", "--message", message)
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	gitArgs := append([]string{"-C", dir}, args...)
	command := exec.Command("git", gitArgs...)
	output, err := command.CombinedOutput()
	require.NoError(t, err, "git %s\n%s", strings.Join(args, " "), output)
	return strings.TrimSpace(string(output))
}
