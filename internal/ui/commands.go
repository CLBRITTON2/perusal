package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CLBRITTON2/perusal/internal/dependency"
	"github.com/CLBRITTON2/perusal/internal/diff"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
	"github.com/CLBRITTON2/perusal/internal/highlight"
)

const (
	logPageSize  = 500
	pollInterval = 2 * time.Second
	// git parses --max-count into a 32-bit int.
	wholeHistory = math.MaxInt32
	// git's own default.
	hunkContext = 3
	// git parses --unified into a 32-bit int.
	wholeFileContext = math.MaxInt32
)

type FocusRejection struct {
	Reason string
}

// TakeFailure goes to the footer and keeps the review, since the owner's copy still holds the last taken commit.
// An empty Reason means every take succeeds again.
type TakeFailure struct {
	Reason string
}

type OwnerStateFailure struct {
	Reason string
}

type pollTickMsg struct{}

func nextPoll() tea.Cmd {
	return tea.Tick(pollInterval, func(time.Time) tea.Msg { return pollTickMsg{} })
}

// The messages below carry dir, the repository they came from, so a result that lands after a switch is dropped.

type statusMsg struct {
	dir               string
	status            gitrepo.Status
	stagedLineCounts  diff.LineCounts
	branchCount       int
	remoteBranchCount int
	workTrees         []gitrepo.WorkTree
	stashes           []gitrepo.Stash
	loadedAt          time.Time
}

type diffMsg struct {
	dir          string
	path         string
	contextLines int
	fileDiff     diff.FileDiff
}

// logMsg carries the limit it was read with, so a reload still in flight when the limit grows is dropped.
type logMsg struct {
	dir      string
	limit    int
	commits  []gitrepo.Commit
	loadedAt time.Time
}

type commitDiffMsg struct {
	dir          string
	hash         string
	contextLines int
	sections     []diff.FileSection
}

// uncommittedMsg carries the focused repositories it checked instead of a dir.
type uncommittedMsg struct {
	focused     []gitrepo.Repository
	uncommitted map[string]bool
}

type indexChangeMsg struct {
	dir string
}

type commitMsg struct {
	dir     string
	summary string
}

type popupSuccessMsg struct {
	dir    string
	notice string
}

type popupFailureMsg struct {
	dir string
	err error
}

type gitFailureMsg struct {
	err error
}

type repositoryRequest struct {
	repository gitrepo.Repository
}

func (r repositoryRequest) loadStatus() tea.Msg {
	status, err := r.repository.Status(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	stagedLineCounts, err := r.repository.StagedLineCounts(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	branches, err := r.repository.Branches(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	remoteBranches, err := r.repository.RemoteBranches(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	workTrees, err := r.repository.WorkTrees(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	stashes, err := r.repository.Stashes(context.Background())
	if err != nil {
		return gitFailureMsg{err: err}
	}
	return statusMsg{dir: r.repository.Dir, status: status, stagedLineCounts: stagedLineCounts,
		branchCount: len(branches), remoteBranchCount: len(remoteOnlyBranches(branches, remoteBranches)),
		workTrees: workTrees, stashes: stashes, loadedAt: time.Now()}
}

func (r repositoryRequest) stageAll() tea.Msg {
	return indexChangeResult(r.repository.Dir, r.repository.StageAll(context.Background()))
}

func (r repositoryRequest) unstageAll() tea.Msg {
	return indexChangeResult(r.repository.Dir, r.repository.UnstageAll(context.Background()))
}

func (r repositoryRequest) discardAll() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.DiscardAll(context.Background()), "discarded all changes")
}

func indexChangeResult(dir string, err error) tea.Msg {
	if err != nil {
		return gitFailureMsg{err: err}
	}
	return indexChangeMsg{dir: dir}
}

func popupResult(dir string, err error, notice string) tea.Msg {
	if err != nil {
		return popupFailureMsg{dir: dir, err: err}
	}
	return popupSuccessMsg{dir: dir, notice: notice}
}

type focusedRequest struct {
	repositories []gitrepo.Repository
}

func (r focusedRequest) loadUncommitted() tea.Msg {
	uncommitted := map[string]bool{}
	for _, repository := range r.repositories {
		status, err := repository.Status(context.Background())
		if err != nil {
			return gitFailureMsg{err: err}
		}
		uncommitted[repository.Dir] = len(status.Files) > 0
	}
	return uncommittedMsg{focused: r.repositories, uncommitted: uncommitted}
}

type logRequest struct {
	repository gitrepo.Repository
	limit      int
}

func (r logRequest) load() tea.Msg {
	commits, err := r.repository.Log(context.Background(), r.limit)
	if err != nil {
		return gitFailureMsg{err: err}
	}
	return logMsg{dir: r.repository.Dir, limit: r.limit, commits: commits, loadedAt: time.Now()}
}

type pushRequest struct {
	repository gitrepo.Repository
	branch     string
}

func (r pushRequest) push() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.Push(context.Background(), r.branch), "pushed to origin/"+r.branch)
}

func (r pushRequest) forcePush() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.ForcePush(context.Background(), r.branch),
		"pushed to origin/"+r.branch)
}

type publishRequest struct {
	repository gitrepo.Repository
	branch     string
}

func (r publishRequest) publish() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.Publish(context.Background(), r.branch),
		"published "+r.branch+" to origin")
}

type amendRequest struct {
	repository gitrepo.Repository
	commit     gitrepo.Commit
}

func (r amendRequest) amend() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.Amend(context.Background(), r.commit.Hash),
		"amended "+r.commit.ShortHash+" "+r.commit.Summary)
}

type rewordRequest struct {
	repository gitrepo.Repository
	commit     gitrepo.Commit
	message    string
}

func (r rewordRequest) reword() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.Reword(context.Background(), r.commit.Hash, r.message),
		"reworded "+r.commit.ShortHash)
}

type fileRequest struct {
	repository gitrepo.Repository
	file       gitrepo.FileStatus
}

type fileDiffRequest struct {
	repository   gitrepo.Repository
	file         gitrepo.FileStatus
	contextLines int
}

func (r fileDiffRequest) load() tea.Msg {
	text, err := r.repository.FileDiff(context.Background(), r.file, r.contextLines)
	if err != nil {
		return gitFailureMsg{err: err}
	}
	fileDiff, err := diff.ParseFile(text)
	if err != nil {
		return gitFailureMsg{err: fmt.Errorf("parse diff of %s: %w", r.file.Path, err)}
	}
	highlighted, err := highlight.FileDiff(r.file.Path, fileDiff)
	if err != nil {
		return gitFailureMsg{err: err}
	}
	return diffMsg{dir: r.repository.Dir, path: r.file.Path, contextLines: r.contextLines, fileDiff: highlighted}
}

func (r fileRequest) stage() tea.Msg {
	return indexChangeResult(r.repository.Dir, r.repository.Stage(context.Background(), r.file))
}

func (r fileRequest) unstage() tea.Msg {
	return indexChangeResult(r.repository.Dir, r.repository.Unstage(context.Background(), r.file))
}

func (r fileRequest) discard() tea.Msg {
	return popupResult(r.repository.Dir, r.repository.Discard(context.Background(), r.file), "discarded "+r.file.Path)
}

type commitDiffRequest struct {
	repository   gitrepo.Repository
	hash         string
	contextLines int
}

func (r commitDiffRequest) load() tea.Msg {
	return commitDiffResult(r.repository.Dir, r.hash, r.contextLines, r.diffText)
}

func (r commitDiffRequest) diffText(contextLines int) (string, error) {
	return r.repository.CommitDiff(context.Background(), r.hash, contextLines)
}

// diffText is called again with wholeFileContext, since the order needs the whole of each file.
func commitDiffResult(dir string, hash string, contextLines int, diffText func(contextLines int) (string, error),
) tea.Msg {
	sections, err := parsedDiff(hash, contextLines, diffText)
	if err != nil {
		return gitFailureMsg{err: err}
	}
	wholeFileSections := sections
	if contextLines != wholeFileContext {
		wholeFileSections, err = parsedDiff(hash, wholeFileContext, diffText)
		if err != nil {
			return gitFailureMsg{err: err}
		}
	}
	samePaths := slices.EqualFunc(sections, wholeFileSections, func(left diff.FileSection, right diff.FileSection) bool {
		return left.Path == right.Path
	})
	if !samePaths {
		return gitFailureMsg{err: fmt.Errorf("diff of commit %s lists other files with the whole file shown", hash)}
	}
	files := []dependency.File{}
	for _, section := range wholeFileSections {
		files = append(files, dependency.FileFromDiff(section.Path, section.FileDiff))
	}
	order, err := dependency.ReadingOrder(files)
	if err != nil {
		return gitFailureMsg{err: fmt.Errorf("order the files of commit %s: %w", hash, err)}
	}
	highlighted := []diff.FileSection{}
	for _, index := range order {
		section := sections[index]
		fileDiff, err := highlight.FileDiff(section.Path, section.FileDiff)
		if err != nil {
			return gitFailureMsg{err: fmt.Errorf("commit %s: %w", hash, err)}
		}
		highlighted = append(highlighted, diff.FileSection{Path: section.Path, FileDiff: fileDiff})
	}
	return commitDiffMsg{dir: dir, hash: hash, contextLines: contextLines, sections: highlighted}
}

func parsedDiff(hash string, contextLines int, diffText func(contextLines int) (string, error)) (
	[]diff.FileSection, error) {
	text, err := diffText(contextLines)
	if err != nil {
		return nil, err
	}
	sections, err := diff.ParseFiles(text)
	if err != nil {
		return nil, fmt.Errorf("parse diff of commit %s: %w", hash, err)
	}
	return sections, nil
}

type readingOrderMsg struct {
	dir       string
	paths     []string
	inputHash [sha256.Size]byte
}

type readingOrderRequest struct {
	repository    gitrepo.Repository
	files         []gitrepo.FileStatus
	lastInputHash [sha256.Size]byte
	lastOrder     []string
}

// load reads the whole of each changed file: tracked ones from one diff against HEAD, untracked ones from disk.
// git status cannot tell that a modified file changed again, so only the analysis is skipped when nothing did.
func (r readingOrderRequest) load() tea.Msg {
	text, err := r.repository.WorkTreeDiff(context.Background(), wholeFileContext)
	if err != nil {
		return gitFailureMsg{err: err}
	}
	input := sha256.New()
	fmt.Fprintf(input, "%d\x00%s", len(text), text)
	sections, err := diff.ParseFiles(text)
	if err != nil {
		return gitFailureMsg{err: fmt.Errorf("parse diff of the work tree: %w", err)}
	}
	// git splits a rewritten rename into a deletion and an addition, and only the addition holds lines.
	tracked := map[string]dependency.File{}
	for _, section := range sections {
		if section.FileDiff.Change != diff.FileDeleted {
			tracked[section.Path] = dependency.FileFromDiff(section.Path, section.FileDiff)
		}
	}
	// git status lists untracked files after the rest, and ties in the order keep path order.
	changedFiles := slices.SortedFunc(slices.Values(r.files), func(left gitrepo.FileStatus, right gitrepo.FileStatus,
	) int {
		return strings.Compare(left.Path, right.Path)
	})
	files := []dependency.File{}
	for _, file := range changedFiles {
		fmt.Fprintf(input, "\x00%s\x00", file.Path)
		if !file.IsUntracked() {
			trackedFile, diffed := tracked[file.Path]
			if !diffed {
				trackedFile = dependency.EmptyFile(file.Path)
			}
			files = append(files, trackedFile)
			continue
		}
		content, err := os.ReadFile(filepath.Join(r.repository.Dir, filepath.FromSlash(file.Path)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprint(input, "missing")
			files = append(files, dependency.EmptyFile(file.Path))
		case err != nil:
			return gitFailureMsg{err: fmt.Errorf("read untracked %s to order the changes: %w", file.Path, err)}
		default:
			fmt.Fprintf(input, "%d\x00%s", len(content), content)
			files = append(files, dependency.FileWithEveryLineAdded(file.Path, string(content)))
		}
	}
	inputHash := [sha256.Size]byte(input.Sum(nil))
	if inputHash == r.lastInputHash {
		return readingOrderMsg{dir: r.repository.Dir, paths: r.lastOrder, inputHash: inputHash}
	}
	order, err := dependency.ReadingOrder(files)
	if err != nil {
		return gitFailureMsg{err: fmt.Errorf("order the changed files: %w", err)}
	}
	paths := []string{}
	for _, index := range order {
		paths = append(paths, changedFiles[index].Path)
	}
	return readingOrderMsg{dir: r.repository.Dir, paths: paths, inputHash: inputHash}
}

type commitRequest struct {
	repository gitrepo.Repository
	message    string
}

func (r commitRequest) commit() tea.Msg {
	summary, err := r.repository.Commit(context.Background(), r.message)
	if err != nil {
		return popupFailureMsg{dir: r.repository.Dir, err: err}
	}
	return commitMsg{dir: r.repository.Dir, summary: summary}
}
