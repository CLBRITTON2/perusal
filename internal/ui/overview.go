package ui

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/CLBRITTON2/perusal/internal/focus"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

// RepositoryFinder opens again only the work trees lastFound lacks or whose git dir changed.
type RepositoryFinder func(ctx context.Context, lastFound []focus.FoundRepository) (focus.Found, error)

const overviewCommitLimit = 50

type overviewRow interface {
	relativePath() string
	cells(query subsequenceWords) []string
}

// commitsBehindDefault counts the commits HEAD lacks from defaultBranch, and stays 0 when defaultBranch is the
// upstream, whose count the status already holds. commitsOnNoRemote is counted only for an unpublished branch.
// finished is a branch p leaves for the default branch. outgoing holds the commits P sends and incoming those p
// brings, newest first and at most overviewCommitLimit of each. stamps are the git state files as they were just
// before the row loaded, so the next open can tell whether only uncommitted edits changed since.
type repositoryRow struct {
	focus.FoundRepository
	stamps               []gitrepo.FileStamp
	status               gitrepo.Status
	defaultBranch        gitrepo.RemoteBranch
	commitsBehindDefault int
	commitsOnNoRemote    int
	finished             bool
	lastMerge            mergeCheck
	outgoing             []gitrepo.Commit
	incoming             []gitrepo.Commit
	loadedAt             time.Time
}

// mergeCheck is what MergedInto answered for HEAD at head and the default branch at defaultCommit, which a later load
// reuses while both are where they were.
type mergeCheck struct {
	head          string
	defaultCommit string
	merged        bool
}

// cloneRefsRead reads the refs of one clone, which every row of that clone shares.
type cloneRefsRead func() (gitrepo.CloneRefs, error)

func onceCloneRefs(ctx context.Context, repository gitrepo.Repository) cloneRefsRead {
	return sync.OnceValues(func() (gitrepo.CloneRefs, error) { return repository.CloneRefs(ctx) })
}

type refusedRow struct {
	focus.FoundRefusal
}

// pendingRow is a repository whose git calls are still running.
type pendingRow struct {
	focus.FoundRepository
}

type overviewMsg struct {
	rows []overviewRow
}

type overviewFailureMsg struct {
	err error
}

// notice is the footer text for the pull or rebase that loaded row.
type syncedMsg struct {
	row    repositoryRow
	notice string
}

// dirs are every repository the sync ran in, failed or not. pulled holds the relative paths of the rows it pulled, and
// skippedWithChanges counts the rows it would have pulled but for uncommitted changes.
type syncedAllMsg struct {
	dirs               []string
	rows               []repositoryRow
	pulled             []string
	skippedWithChanges int
	failures           []error
}

type overviewRowMsg struct {
	row repositoryRow
}

type overviewRowFailureMsg struct {
	dir string
	err error
}

type syncFailureMsg struct {
	title string
	dir   string
	err   error
}

type pullRequest struct {
	kept repositoryRow
}

func (r pullRequest) pull() tea.Msg {
	ctx := context.Background()
	repository := r.kept.Repository
	stamps, err := repository.StateFileStamps()
	if err != nil {
		return syncFailureMsg{title: "Pull failed", dir: repository.Dir, err: err}
	}
	moved, err := repository.FetchUpstream(ctx)
	if err != nil {
		return syncFailureMsg{title: "Pull failed", dir: repository.Dir, err: err}
	}
	workTreeStatus, err := repository.Status(ctx)
	if err != nil {
		return syncFailureMsg{title: "Pull failed", dir: repository.Dir, err: err}
	}
	notice := "pulled " + r.kept.RelativePath
	if workTreeStatus.Behind == 0 {
		row, isKept := keptAfterFetch(r.kept, stamps, workTreeStatus, moved)
		if isKept {
			return syncedMsg{row: row, notice: notice}
		}
	} else if err := repository.FastForwardToUpstream(ctx); err != nil {
		return syncFailureMsg{title: "Pull failed", dir: repository.Dir, err: err}
	}
	row, err := loadStampedOverviewRow(ctx, r.kept.FoundRepository, onceCloneRefs(ctx, repository), r.kept.lastMerge)
	if err != nil {
		return syncFailureMsg{title: "Pull failed", dir: repository.Dir, err: err}
	}
	return syncedMsg{row: row, notice: notice}
}

// keptAfterFetch loads an unpublished branch again when any remote branch moved, since it counts commits against all.
func keptAfterFetch(kept repositoryRow, stamps []gitrepo.FileStamp, status gitrepo.Status,
	moved []string) (repositoryRow, bool) {
	if !slices.Equal(stamps, kept.stamps) {
		return repositoryRow{}, false
	}
	unpublished := status.Branch != "" && !status.IsPublished()
	for _, ref := range moved {
		switch {
		case status.Upstream != "" && ref == "refs/remotes/"+status.Upstream,
			kept.defaultBranch.Ref != "" && ref == "refs/remotes/"+kept.defaultBranch.Ref,
			ref == "refs/remotes/origin/HEAD",
			unpublished && strings.HasPrefix(ref, "refs/remotes/"):
			return repositoryRow{}, false
		}
	}
	return kept.withStatus(status), true
}

// withStatus keeps the logs and counts, which only a change to the git state files moves.
func (r repositoryRow) withStatus(status gitrepo.Status) repositoryRow {
	row := r
	row.status = status
	// finished was read only for a clean work tree, which an edit since leaves.
	row.finished = row.finished && mayBeFinished(status, row.defaultBranch)
	row.loadedAt = time.Now()
	return row
}

type rebaseRequest struct {
	found focus.FoundRepository
}

func (r rebaseRequest) rebase() tea.Msg {
	dir := r.found.Repository.Dir
	base, err := r.found.Repository.RebaseOntoDefault(context.Background())
	if err != nil {
		return syncFailureMsg{title: "Rebase failed", dir: dir, err: err}
	}
	row, err := loadStampedOverviewRow(context.Background(), r.found,
		onceCloneRefs(context.Background(), r.found.Repository), mergeCheck{})
	if err != nil {
		return syncFailureMsg{title: "Rebase failed", dir: dir, err: err}
	}
	return syncedMsg{row: row, notice: "rebased " + r.found.RelativePath + " onto " + base.Ref}
}

type syncAllRequest struct {
	kept      []repositoryRow
	agentHost AgentHost
}

// err is the first git command of the row's sync that failed.
type syncedRow struct {
	row    repositoryRow
	pulled bool
	err    error
}

// syncAll syncs different clones in parallel. A failed fetch is reported once, though every row fetching that remote
// carries it.
func (r syncAllRequest) syncAll() tea.Msg {
	ctx := context.Background()
	synced := make([]syncedRow, len(r.kept))
	indexesByCommonDir := map[string][]int{}
	for index, row := range r.kept {
		dir := commonDir(row.Repository)
		indexesByCommonDir[dir] = append(indexesByCommonDir[dir], index)
	}
	var group sync.WaitGroup
	for _, indexes := range indexesByCommonDir {
		group.Go(func() {
			clone := []repositoryRow{}
			for _, index := range indexes {
				clone = append(clone, r.kept[index])
			}
			for position, row := range syncClone(ctx, clone) {
				synced[indexes[position]] = row
			}
		})
	}
	group.Wait()
	msg := syncedAllMsg{dirs: dirsOf(foundOf(r.kept)), rows: []repositoryRow{}, pulled: []string{}, skippedWithChanges: 0,
		failures: []error{}}
	for _, row := range synced {
		switch {
		case row.err != nil:
			sameText := func(failure error) bool { return failure.Error() == row.err.Error() }
			if !slices.ContainsFunc(msg.failures, sameText) {
				msg.failures = append(msg.failures, row.err)
			}
			continue
		case row.pulled:
			msg.pulled = append(msg.pulled, row.row.RelativePath)
		case len(row.row.status.Files) > 0 && fastForwardable(row.row.status):
			msg.skippedWithChanges++
		}
		msg.rows = append(msg.rows, row.row)
	}
	if r.agentHost.Name == "" {
		return msg
	}
	cleanRows := []repositoryRow{}
	heads := []focus.OwnerHead{}
	for _, row := range msg.rows {
		onCleanBranch := len(row.status.Files) == 0 && row.status.Branch != "" && row.status.HasCommits
		if onCleanBranch {
			cleanRows = append(cleanRows, row)
			heads = append(heads, focus.OwnerHead{WorkTree: row.Repository, Branch: row.status.Branch,
				Commit: row.status.Head})
		}
	}
	moveErrs, err := r.agentHost.MoveCopiesToOwnerHeads(ctx, heads)
	if err != nil {
		msg.failures = append(msg.failures, agentHostFailure{place: r.agentHost.Name, err: err})
	}
	for index, moveErr := range moveErrs {
		if moveErr != nil {
			msg.failures = append(msg.failures,
				agentHostFailure{place: r.agentHost.Name + " " + cleanRows[index].RelativePath, err: moveErr})
		}
	}
	failureTexts := []string{}
	for _, failure := range msg.failures {
		failureTexts = append(failureTexts, failure.Error())
	}
	r.agentHost.RecordSyncAll(focus.SyncAllResult{FinishedAt: time.Now().Format(time.RFC3339),
		Failures: failureTexts})
	return msg
}

// syncClone fetches each remote the rows of one clone fetch from once, in sequence in the clone's first row, since its
// work trees share refs/remotes and git refuses a remote ref two fetches update at once ("cannot lock ref"). Then it
// fast-forwards the rows in parallel, with no further fetch, and loads again those keptAfterFetch cannot keep once
// every fast-forward is done, so the refs they share are read after all of them.
func syncClone(ctx context.Context, clone []repositoryRow) []syncedRow {
	synced := make([]syncedRow, len(clone))
	refs, err := clone[0].Repository.CloneRefs(ctx)
	if err != nil {
		for index := range synced {
			synced[index].err = err
		}
		return synced
	}
	remotes := make([]string, len(clone))
	stamps := make([][]gitrepo.FileStamp, len(clone))
	for index, row := range clone {
		stamps[index], synced[index].err = row.Repository.StateFileStamps()
		if synced[index].err != nil {
			continue
		}
		remotes[index] = "origin"
		branch, isCheckedOut := refs.CheckedOutAt(row.Repository.Dir)
		if isCheckedOut && branch.UpstreamRemote != "" {
			remotes[index] = branch.UpstreamRemote
		}
	}
	fetchErrs := map[string]error{}
	movedByRemote := map[string][]string{}
	for index, remote := range remotes {
		_, fetched := fetchErrs[remote]
		if synced[index].err != nil || fetched {
			continue
		}
		movedByRemote[remote], fetchErrs[remote] = clone[0].Repository.FetchFrom(ctx, remote)
	}
	toLoad := make([]bool, len(clone))
	var group sync.WaitGroup
	for index, row := range clone {
		if synced[index].err != nil {
			continue
		}
		if err := fetchErrs[remotes[index]]; err != nil {
			synced[index].err = err
			continue
		}
		group.Go(func() {
			synced[index], toLoad[index] = fastForwardFetchedRow(ctx, row, stamps[index], movedByRemote[remotes[index]])
		})
	}
	group.Wait()
	refsAfterSync := onceCloneRefs(ctx, clone[0].Repository)
	for index, row := range clone {
		if !toLoad[index] {
			continue
		}
		group.Go(func() {
			synced[index].row, synced[index].err = loadStampedOverviewRow(ctx, row.FoundRepository, refsAfterSync,
				row.lastMerge)
		})
	}
	group.Wait()
	return synced
}

// fastForwardFetchedRow is true when the row has to load again, after a fast-forward or when keptAfterFetch cannot
// keep it.
func fastForwardFetchedRow(ctx context.Context, kept repositoryRow, stamps []gitrepo.FileStamp,
	moved []string) (syncedRow, bool) {
	workTreeStatus, err := kept.Repository.Status(ctx)
	if err != nil {
		return syncedRow{row: repositoryRow{}, pulled: false, err: err}, false
	}
	pullable := len(workTreeStatus.Files) == 0 && fastForwardable(workTreeStatus)
	if pullable {
		if err := kept.Repository.FastForwardToUpstream(ctx); err != nil {
			return syncedRow{row: repositoryRow{}, pulled: false, err: err}, false
		}
		return syncedRow{row: repositoryRow{}, pulled: true, err: nil}, true
	}
	row, isKept := keptAfterFetch(kept, stamps, workTreeStatus, moved)
	return syncedRow{row: row, pulled: false, err: nil}, !isKept
}

func fastForwardable(status gitrepo.Status) bool {
	return status.Upstream != "" && !status.UpstreamGone && status.Ahead == 0 && status.Behind > 0
}

func foundOf(rows []repositoryRow) []focus.FoundRepository {
	found := []focus.FoundRepository{}
	for _, row := range rows {
		found = append(found, row.FoundRepository)
	}
	return found
}

func dirsOf(found []focus.FoundRepository) []string {
	dirs := []string{}
	for _, repository := range found {
		dirs = append(dirs, repository.Repository.Dir)
	}
	return dirs
}

type overviewRowRequest struct {
	found     focus.FoundRepository
	refs      cloneRefsRead
	lastMerge mergeCheck
}

func (r overviewRowRequest) load() tea.Msg {
	row, err := loadStampedOverviewRow(context.Background(), r.found, r.refs, r.lastMerge)
	if err != nil {
		return overviewRowFailureMsg{dir: r.found.Repository.Dir, err: err}
	}
	return overviewRowMsg{row: row}
}

// overviewRowRefreshRequest brings a row an earlier open loaded up to date. A row whose git state files are unchanged
// reads only its status, since an uncommitted edit changes none of them, and keeps its logs and counts.
type overviewRowRefreshRequest struct {
	kept repositoryRow
	refs cloneRefsRead
}

func (r overviewRowRefreshRequest) refresh() tea.Msg {
	dir := r.kept.Repository.Dir
	stamps, err := r.kept.Repository.StateFileStamps()
	if err != nil {
		return overviewRowFailureMsg{dir: dir, err: err}
	}
	if !slices.Equal(stamps, r.kept.stamps) {
		return overviewRowRequest{found: r.kept.FoundRepository, refs: r.refs, lastMerge: r.kept.lastMerge}.load()
	}
	workTreeStatus, err := r.kept.Repository.Status(context.Background())
	if err != nil {
		return overviewRowFailureMsg{dir: dir, err: err}
	}
	return overviewRowMsg{row: r.kept.withStatus(workTreeStatus)}
}

type switchRequest struct {
	kept   repositoryRow
	branch string
}

func (r switchRequest) switchAndPull() tea.Msg {
	if err := r.kept.Repository.Switch(context.Background(), r.branch); err != nil {
		return syncFailureMsg{title: "Switch failed", dir: r.kept.Repository.Dir, err: err}
	}
	return pullRequest{kept: r.kept}.pull()
}

// lastFound are the work trees the finder need not open again while their git dir is unchanged. kept are rows an
// earlier open loaded. Each work tree the finder finds again lists its kept row instead of a pending one.
type overviewRequest struct {
	findRepositories RepositoryFinder
	lastFound        []focus.FoundRepository
	kept             []repositoryRow
}

func (r overviewRequest) load() tea.Msg {
	found, err := r.findRepositories(context.Background(), r.lastFound)
	if err != nil {
		return overviewFailureMsg{err: err}
	}
	rows := []overviewRow{}
	for _, repository := range found.Repositories {
		keptIndex := slices.IndexFunc(r.kept, func(row repositoryRow) bool {
			return row.Repository == repository.Repository
		})
		if keptIndex < 0 {
			rows = append(rows, pendingRow{FoundRepository: repository})
			continue
		}
		keptRow := r.kept[keptIndex]
		keptRow.FoundRepository = repository
		rows = append(rows, keptRow)
	}
	for _, refused := range found.Refusals {
		rows = append(rows, refusedRow{FoundRefusal: refused})
	}
	slices.SortFunc(rows, func(a overviewRow, b overviewRow) int {
		return strings.Compare(a.relativePath(), b.relativePath())
	})
	return overviewMsg{rows: rows}
}

func ReadOwnerWorkTree(ctx context.Context, found focus.FoundRepository) (focus.OwnerWorkTree, error) {
	row, err := loadOverviewRow(ctx, found, onceCloneRefs(ctx, found.Repository), mergeCheck{})
	if err != nil {
		return focus.OwnerWorkTree{}, err
	}
	subject := ""
	mergedInto := ""
	if row.status.HasCommits {
		if subject, err = found.Repository.HeadSubject(ctx); err != nil {
			return focus.OwnerWorkTree{}, err
		}
		onOwnBranch := row.status.Branch != "" && row.status.Branch != row.defaultBranch.Name
		if onOwnBranch && row.defaultBranch.Ref != "" {
			defaultHoldsHead, err := found.Repository.IsAncestor(ctx, "HEAD", row.defaultBranch.Ref)
			if err != nil {
				return focus.OwnerWorkTree{}, err
			}
			if !defaultHoldsHead {
				merged, err := found.Repository.MergedInto(ctx, "HEAD", row.defaultBranch.Ref)
				if err != nil {
					return focus.OwnerWorkTree{}, err
				}
				if merged {
					mergedInto = row.defaultBranch.Ref
				}
			}
		}
	}
	upstream := ""
	if !row.status.UpstreamGone {
		upstream = row.status.Upstream
	}
	changedFiles := []string{}
	// The cap keeps a work tree full of build output short.
	for _, file := range row.status.Files[:min(len(row.status.Files), 50)] {
		changedFiles = append(changedFiles, file.Path)
	}
	return focus.OwnerWorkTree{
		Branch:           row.status.Branch,
		Head:             row.status.Head,
		HeadSubject:      subject,
		ChangedFiles:     changedFiles,
		ChangedFileCount: len(row.status.Files),
		Upstream:         upstream,
		Ahead:            row.status.Ahead,
		Behind:           row.status.Behind,
		BehindDefault:    row.commitsBehindDefault,
		MergedInto:       mergedInto,
	}, nil
}

// loadStampedOverviewRow stamps the git state files before the load, so a change made during it shows on the next
// open.
func loadStampedOverviewRow(ctx context.Context, found focus.FoundRepository, refs cloneRefsRead,
	lastMerge mergeCheck) (repositoryRow, error) {
	stamps, err := found.Repository.StateFileStamps()
	if err != nil {
		return repositoryRow{}, err
	}
	row, err := loadOverviewRow(ctx, found, refs, lastMerge)
	if err != nil {
		return repositoryRow{}, err
	}
	row.stamps = stamps
	return row, nil
}

// loadOverviewRow runs no log whose count the status already says is 0, and reuses lastMerge while HEAD and the default
// branch have not moved.
func loadOverviewRow(ctx context.Context, found focus.FoundRepository, refs cloneRefsRead,
	lastMerge mergeCheck) (repositoryRow, error) {
	status, err := found.Repository.Status(ctx)
	if err != nil {
		return repositoryRow{}, err
	}
	cloneRefs, err := refs()
	if err != nil {
		return repositoryRow{}, err
	}
	defaultBranch := cloneRefs.DefaultBranch
	row := repositoryRow{FoundRepository: found, status: status, defaultBranch: defaultBranch, lastMerge: lastMerge,
		loadedAt: time.Now()}
	if !status.HasCommits {
		return row, nil
	}
	// The commits P sends: those past the upstream, or for an unpublished branch those no remote holds.
	nothingAhead := status.IsPublished() && status.Ahead == 0
	switch {
	case status.Branch == "", nothingAhead:
		row.outgoing = []gitrepo.Commit{}
	case status.IsPublished():
		row.outgoing, err = found.Repository.LogAhead(ctx, status.Upstream, overviewCommitLimit)
	default:
		row.outgoing, err = found.Repository.LogOnNoRemote(ctx, overviewCommitLimit)
	}
	if err != nil {
		return repositoryRow{}, err
	}
	nothingBehind := status.Behind == 0
	if status.Upstream == "" || status.UpstreamGone || nothingBehind {
		row.incoming = []gitrepo.Commit{}
	} else {
		row.incoming, err = found.Repository.LogBehind(ctx, status.Upstream, overviewCommitLimit)
	}
	if err != nil {
		return repositoryRow{}, err
	}
	if status.Branch != "" && !status.IsPublished() {
		// A log under its limit already holds every commit no remote has.
		if len(row.outgoing) < overviewCommitLimit {
			row.commitsOnNoRemote = len(row.outgoing)
		} else if row.commitsOnNoRemote, err = found.Repository.CommitsOnNoRemote(ctx); err != nil {
			return repositoryRow{}, err
		}
	}
	if defaultBranch.Ref == "" {
		return row, nil
	}
	if mayBeFinished(status, defaultBranch) {
		check := mergeCheck{head: status.Head, defaultCommit: cloneRefs.DefaultCommit, merged: false}
		if lastMerge.head == check.head && lastMerge.defaultCommit == check.defaultCommit {
			check.merged = lastMerge.merged
		} else if check.merged, err = found.Repository.MergedInto(ctx, "HEAD", defaultBranch.Ref); err != nil {
			return repositoryRow{}, err
		}
		row.finished = check.merged
		row.lastMerge = check
	}
	if defaultBranch.Ref == status.Upstream {
		return row, nil
	}
	branch, hasBranch := cloneRefs.Branch(status.Branch)
	if status.Branch != "" && hasBranch {
		row.commitsBehindDefault = branch.BehindDefault
		return row, nil
	}
	behind, err := found.Repository.CommitsBehind(ctx, defaultBranch.Ref)
	if err != nil {
		return repositoryRow{}, err
	}
	row.commitsBehindDefault = behind
	return row, nil
}

func (r repositoryRow) relativePath() string {
	return r.RelativePath
}

func (r repositoryRow) hasWork() bool {
	return len(r.status.Files) > 0 || len(r.outgoing) > 0 || len(r.incoming) > 0
}

func (r refusedRow) relativePath() string {
	return r.RelativePath
}

func (r pendingRow) relativePath() string {
	return r.RelativePath
}

// openOverview lists the rows of the last open at once, in the order a fresh open lists them, and refreshes the loaded
// ones once the finder answers.
func (m Model) openOverview() (tea.Model, tea.Cmd) {
	kept := []repositoryRow{}
	for _, row := range m.overviewRows {
		loaded, isLoaded := row.(repositoryRow)
		if isLoaded {
			kept = append(kept, loaded)
		}
	}
	listed := slices.SortedFunc(slices.Values(m.overviewRows), func(a overviewRow, b overviewRow) int {
		return strings.Compare(a.relativePath(), b.relativePath())
	})
	m.mode = modeOverview
	m.overview = selectableList[overviewRow]{rows: []overviewRow{}}
	m.overviewRows = []overviewRow{}
	m.overviewQuery.Reset()
	m.overviewQuery.Blur()
	m.sortingByWorkOnLastLoad = m.sortingOverviewByWork
	load := overviewRequest{findRepositories: m.findRepositories, lastFound: foundOf(kept), kept: kept}.load
	if len(listed) == 0 {
		return m, load
	}
	return m.withOverviewListed(listed).withOverviewSortedOnLastLoad(), load
}

// Each pending row loads on its own, so the table shows before the slowest repository is done, and each row an
// earlier open loaded refreshes.
func (m Model) withOverviewLoaded(msg overviewMsg) (tea.Model, tea.Cmd) {
	m = m.withOverviewListed(msg.rows)
	refs := map[string]cloneRefsRead{}
	for _, found := range m.overviewFound() {
		dir := commonDir(found.Repository)
		if _, isShared := refs[dir]; !isShared {
			refs[dir] = onceCloneRefs(context.Background(), found.Repository)
		}
	}
	loads := []tea.Cmd{}
	for _, row := range m.overviewRows {
		switch typedRow := row.(type) {
		case pendingRow:
			loads = append(loads, overviewRowRequest{found: typedRow.FoundRepository,
				refs: refs[commonDir(typedRow.Repository)], lastMerge: mergeCheck{}}.load)
		case repositoryRow:
			loads = append(loads, overviewRowRefreshRequest{kept: typedRow,
				refs: refs[commonDir(typedRow.Repository)]}.refresh)
		}
	}
	return m, tea.Batch(loads...)
}

// Lists the focused repositories first and keeps the selected repository on a refresh, or else selects the one under
// review, so enter right away keeps it. A refresh keeps the order of the rows already listed, so a sort survives it,
// and lists the new ones after them.
func (m Model) withOverviewListed(listed []overviewRow) Model {
	listedIndexes := map[string]int{}
	for index, row := range m.overviewRows {
		listedIndexes[row.relativePath()] = index
	}
	listedRank := func(row overviewRow) int {
		index, isListed := listedIndexes[row.relativePath()]
		if !isListed {
			return len(listedIndexes)
		}
		return index
	}
	rows := slices.Clone(listed)
	slices.SortStableFunc(rows, func(a overviewRow, b overviewRow) int {
		return cmp.Or(cmp.Compare(m.focusRank(a), m.focusRank(b)), cmp.Compare(listedRank(a), listedRank(b)))
	})
	selectedRow, _ := m.overview.selectedRow()
	selectedRepository, isRepository := rowRepository(selectedRow)
	var selectedDir string
	if isRepository {
		selectedDir = selectedRepository.Dir
	} else {
		selectedDir = m.repository.Dir
	}
	m.overviewRows = rows
	shown := m.shownOverviewRows()
	loadedOverview := selectableList[overviewRow]{loaded: true, rows: shown, selected: 0, offset: 0}
	m.overview = loadedOverview.withSelected(slices.IndexFunc(shown, isRowAt(selectedDir)))
	return m.withListScrolled()
}

// A row git fails on while pending leaves the table, and a reloaded one keeps its last load.
func (m Model) withOverviewRowFailed(msg overviewRowFailureMsg) Model {
	index := slices.IndexFunc(m.overviewRows, isRowAt(msg.dir))
	failure := m.failureReport("Load failed", msg.dir, msg.err)
	if index < 0 {
		return m.withFooterFailure(failure)
	}
	if _, isPending := m.overviewRows[index].(pendingRow); !isPending {
		return m.withFooterFailure(failure)
	}
	rows := slices.Delete(slices.Clone(m.overviewRows), index, index+1)
	return m.withOverviewRows(rows).withFooterFailure(failure)
}

// withOverviewRows lists the shown rows and keeps the selected row, or else the shown row nearest it in rows, or else
// the selected index once the row is gone from rows.
func (m Model) withOverviewRows(rows []overviewRow) Model {
	selectedRow, hasRows := m.overview.selectedRow()
	m.overviewRows = rows
	m.overview.rows = m.shownOverviewRows()
	selected := -1
	if hasRows {
		selected = nearestShownRow(rows, m.overview.rows, selectedRow.relativePath())
	}
	if selected < 0 {
		selected = m.overview.selected
	}
	m.overview = m.overview.withSelected(selected).scrolled(m.overviewTableInnerHeight())
	return m
}

// nearestShownRow indexes shown, a subsequence of rows, at the row at path, or else at the shown row nearest it in
// rows, the one below on a tie.
func nearestShownRow(rows []overviewRow, shown []overviewRow, path string) int {
	index := slices.IndexFunc(rows, func(row overviewRow) bool { return row.relativePath() == path })
	if index < 0 {
		return -1
	}
	for distance := range len(rows) {
		for _, candidate := range []int{index + distance, index - distance} {
			if candidate < 0 || candidate >= len(rows) {
				continue
			}
			candidatePath := rows[candidate].relativePath()
			shownIndex := slices.IndexFunc(shown, func(row overviewRow) bool { return row.relativePath() == candidatePath })
			if shownIndex >= 0 {
				return shownIndex
			}
		}
	}
	return -1
}

// shownOverviewRows matches the query on the relative path, and on a loaded row's branch too.
func (m Model) shownOverviewRows() []overviewRow {
	query := m.overviewQueryWords()
	shown := []overviewRow{}
	for _, row := range m.overviewRows {
		fields := []string{row.relativePath()}
		if loaded, isLoaded := row.(repositoryRow); isLoaded {
			fields = append(fields, loaded.status.Branch)
		}
		if query.matchEvery(fields) && !m.isHidden(row) {
			shown = append(shown, row)
		}
	}
	return shown
}

// isHidden keeps a pending row, whose work is not known yet.
func (m Model) isHidden(row overviewRow) bool {
	if !m.hidingRowsWithNoWork || m.isFocused(row) {
		return false
	}
	switch typedRow := row.(type) {
	case refusedRow:
		return true
	case repositoryRow:
		return !typedRow.hasWork()
	}
	return false
}

// withOverviewSortedByWork sorts once, so a row that loads or reloads later stays where it is.
func (m Model) withOverviewSortedByWork() Model {
	rows := slices.Clone(m.overviewRows)
	slices.SortFunc(rows, func(a overviewRow, b overviewRow) int {
		return cmp.Or(cmp.Compare(m.workRank(a), m.workRank(b)), strings.Compare(a.relativePath(), b.relativePath()))
	})
	return m.withOverviewRows(rows)
}

// withOverviewSortedOnLastLoad waits for the table, since the rows are empty until the open's row list arrives.
func (m Model) withOverviewSortedOnLastLoad() Model {
	if !m.sortingByWorkOnLastLoad || !m.overview.loaded {
		return m
	}
	isPending := func(row overviewRow) bool {
		_, pending := row.(pendingRow)
		return pending
	}
	if slices.ContainsFunc(m.overviewRows, isPending) {
		return m
	}
	m.sortingByWorkOnLastLoad = false
	return m.withOverviewSortedByWork()
}

func (m Model) workRank(row overviewRow) int {
	loaded, isLoaded := row.(repositoryRow)
	switch {
	case m.isFocused(row):
		return 0
	case isLoaded && loaded.hasWork():
		return 1
	}
	return 2
}

func (m Model) overviewQueryWords() subsequenceWords {
	return strings.Fields(m.overviewQuery.Value())
}

func (m Model) typingOverviewQuery() bool {
	return m.mode == modeOverview && m.overviewQuery.Focused()
}

func (m Model) withOverviewQueryCleared() Model {
	m.overviewQuery.Reset()
	return m.withOverviewRows(m.overviewRows)
}

func rowRepository(row overviewRow) (gitrepo.Repository, bool) {
	switch typedRow := row.(type) {
	case repositoryRow:
		return typedRow.Repository, true
	case pendingRow:
		return typedRow.Repository, true
	}
	return gitrepo.Repository{}, false
}

func isRowAt(dir string) func(overviewRow) bool {
	return func(row overviewRow) bool {
		repository, isRepository := rowRepository(row)
		return isRepository && repository.Dir == dir
	}
}

func (m Model) isFocused(row overviewRow) bool {
	repository, isRepository := rowRepository(row)
	return isRepository && slices.Contains(m.focused, repository)
}

func (m Model) focusRank(row overviewRow) int {
	if m.isFocused(row) {
		return 0
	}
	return 1
}

func (m Model) updateOverview(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.footer = footer{}
	if m.overviewQuery.Focused() {
		return m.updateOverviewQuery(msg)
	}
	switch {
	case key.Matches(msg, quitKey):
		return m, tea.Quit
	case key.Matches(msg, clearSearchKey) && len(m.overviewQueryWords()) > 0:
		return m.withOverviewQueryCleared(), nil
	case key.Matches(msg, closeOverviewKey):
		m.mode = modeBrowsing
		return m, nil
	case key.Matches(msg, searchKey):
		m.overviewQuery.CursorEnd()
		return m, m.overviewQuery.Focus()
	case key.Matches(msg, downKey):
		m.overview = m.overview.withSelected(m.overview.selected + 1).scrolled(m.overviewTableInnerHeight())
		return m, nil
	case key.Matches(msg, upKey):
		m.overview = m.overview.withSelected(m.overview.selected - 1).scrolled(m.overviewTableInnerHeight())
		return m, nil
	case key.Matches(msg, sortByWorkKey):
		m.sortingOverviewByWork = true
		return m.withOverviewSortedByWork(), nil
	case key.Matches(msg, hideNoWorkKey):
		m.hidingRowsWithNoWork = !m.hidingRowsWithNoWork
		return m.withOverviewRows(m.overviewRows), nil
	case key.Matches(msg, openRepositoryKey):
		return m.withSelectedRepository(m.openRepositoryRow)
	case key.Matches(msg, syncAllKey):
		return m.syncAll()
	case key.Matches(msg, pullKey):
		return m.withSelectedRepository(m.pullRepositoryRow)
	case key.Matches(msg, rebaseKey):
		return m.withSelectedRepository(m.rebaseRepositoryRow)
	case key.Matches(msg, pushKey):
		return m.withSelectedRepository(m.pushRepositoryRow)
	case key.Matches(msg, cherryPickKey):
		return m.withSelectedRepository(m.cherryPickRepositoryRow)
	case key.Matches(msg, deleteWorkTreeKey):
		return m.withSelectedRepository(m.deleteWorkTreeRow)
	case key.Matches(msg, refreshKey):
		return m, overviewRequest{findRepositories: m.findRepositories, lastFound: m.overviewFound(),
			kept: []repositoryRow{}}.load
	}
	return m, nil
}

// updateOverviewQuery leaves only the arrows to move the selection, so j and k type letters.
func (m Model) updateOverviewQuery(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, openRepositoryKey):
		m.overviewQuery.Blur()
		return m.withSelectedRepository(m.openRepositoryRow)
	case key.Matches(msg, keepFilterKey):
		m.overviewQuery.Blur()
		return m, nil
	case key.Matches(msg, clearSearchKey),
		key.Matches(msg, closeEmptySearchKey) && m.overviewQuery.Value() == "":
		m.overviewQuery.Blur()
		return m.withOverviewQueryCleared(), nil
	case key.Matches(msg, filterDownKey):
		m.overview = m.overview.withSelected(m.overview.selected + 1).scrolled(m.overviewTableInnerHeight())
		return m, nil
	case key.Matches(msg, filterUpKey):
		m.overview = m.overview.withSelected(m.overview.selected - 1).scrolled(m.overviewTableInnerHeight())
		return m, nil
	}
	var inputCmd tea.Cmd
	m.overviewQuery, inputCmd = m.overviewQuery.Update(msg)
	return m.withOverviewRows(m.overviewRows), inputCmd
}

type cherryPickRequest struct {
	mainClone repositoryRow
	branch    string
}

func (r cherryPickRequest) cherryPick() tea.Msg {
	picked, err := r.mainClone.Repository.CherryPickBranch(context.Background(), r.branch)
	return popupResult("Cherry-pick failed", r.mainClone.Repository.Dir, err, "cherry-picked "+
		pluralize(picked, "commit")+" from "+r.branch+" onto "+r.mainClone.defaultBranch.Name+" in "+
		r.mainClone.RelativePath)
}

func (m Model) cherryPickRepositoryRow(row repositoryRow) (tea.Model, tea.Cmd) {
	switch {
	case m.syncing[row.Repository.Dir] != "":
		return m, nil
	case row.status.Branch == "":
		return m.withFooterError(row.RelativePath + " has a detached HEAD, so there is no branch to cherry-pick"), nil
	case len(row.status.Files) > 0:
		return m.withFooterError(row.RelativePath + " has uncommitted changes, and a cherry-pick takes only commits, " +
			"so commit them first"), nil
	case !isLinkedWorkTree(row.Repository):
		return m.withFooterError(row.RelativePath + " is a main clone, cherry-pick from a work tree made by " +
			"git worktree add"), nil
	}
	mainClone, isLoaded := m.mainCloneRow(row)
	if !isLoaded {
		return m.withFooterError(row.RelativePath + "'s main clone is not loaded in the overview"), nil
	}
	if mainClone.defaultBranch.Name == "" {
		return m.withFooterError(mainClone.RelativePath + " has no origin/HEAD, so its default branch is unknown, " +
			"git remote set-head origin --auto sets it"), nil
	}
	defaultName := sanitizeText(mainClone.defaultBranch.Name)
	return m.withConfirmation(mainClone.Repository.Dir, confirmation{
		lines: []string{
			titleStyle.Render("cherry-pick " + headName(row.status.Branch) + " onto " + defaultName),
			textStyle.Render("its commits " + defaultName + " lacks go onto " + defaultName + " in " +
				sanitizeText(mainClone.RelativePath) + ", ready to push from there"),
		},
		confirmKey:  confirmPickKey,
		run:         cherryPickRequest{mainClone: mainClone, branch: row.status.Branch}.cherryPick,
		runningText: "cherry-picking...",
	}), nil
}

// isLinkedWorkTree reads a work tree made by git worktree add from its git directory, which sits under its main
// clone's worktrees folder, so no git runs.
func isLinkedWorkTree(repository gitrepo.Repository) bool {
	adminDir := repository.GitDir
	return adminDir != "" && filepath.Base(filepath.Dir(adminDir)) == "worktrees"
}

// commonDir is the git directory whose refs the work tree uses: its main clone's for a linked work tree.
func commonDir(repository gitrepo.Repository) string {
	if isLinkedWorkTree(repository) {
		return filepath.Dir(filepath.Dir(repository.GitDir))
	}
	return filepath.Clean(repository.GitDir)
}

// syncingCloneRow finds another row of row's clone that a pull, sync or rebase is running in.
func (m Model) syncingCloneRow(row repositoryRow) (repositoryRow, bool) {
	rowCommonDir := commonDir(row.Repository)
	for _, candidate := range m.overviewRows {
		other, isRepository := candidate.(repositoryRow)
		if !isRepository || other.Repository.Dir == row.Repository.Dir {
			continue
		}
		syncingSameClone := m.syncing[other.Repository.Dir] != "" && commonDir(other.Repository) == rowCommonDir
		if syncingSameClone {
			return other, true
		}
	}
	return repositoryRow{}, false
}

func sharesCloneRefusal(row repositoryRow, syncingRow repositoryRow) string {
	return row.RelativePath + " shares a clone with " + syncingRow.RelativePath + ", which is syncing"
}

func (m Model) mainCloneRow(row repositoryRow) (repositoryRow, bool) {
	rowCommonDir := commonDir(row.Repository)
	mainIndex := slices.IndexFunc(m.overviewRows, func(candidate overviewRow) bool {
		mainClone, isLoaded := candidate.(repositoryRow)
		return isLoaded && mainClone.Repository.GitDir == rowCommonDir
	})
	if mainIndex < 0 {
		return repositoryRow{}, false
	}
	return m.overviewRows[mainIndex].(repositoryRow), true
}

// deleteWorkTreeRow runs the work tree list's delete check through the work tree's main clone.
func (m Model) deleteWorkTreeRow(row repositoryRow) (tea.Model, tea.Cmd) {
	switch {
	case m.syncing[row.Repository.Dir] != "":
		return m, nil
	case !isLinkedWorkTree(row.Repository):
		return m.withFooterError(row.RelativePath + " is the main work tree, which perusal never deletes"), nil
	case row.Repository.Dir == m.repository.Dir:
		return m.withFooterError(row.RelativePath + " is under review, so it cannot be deleted"), nil
	case row.status.Branch == "":
		return m.withFooterError(row.RelativePath + " has a detached HEAD, so it cannot be deleted"), nil
	}
	mainClone, isLoaded := m.mainCloneRow(row)
	if !isLoaded {
		return m.withFooterError(row.RelativePath + "'s main clone is not loaded in the overview"), nil
	}
	workTree := workTreeRow{workTree: gitrepo.WorkTree{Path: row.Repository.Dir, Branch: row.status.Branch},
		repository: row.Repository, changedCount: len(row.status.Files), refusal: nil}
	return m, workTreeDeleteRequest{repository: mainClone.Repository, row: workTree, folder: row.RelativePath,
		ownerClone: mainClone.Repository.Dir, agentHost: m.agentHost, agentWorkTree: gitrepo.AgentWorkTree{},
		screen: modeOverview, reviewedDir: m.repository.Dir}.check
}

// withSelectedRepository acts on the selected row when it is a repository and explains the refusal when it is not.
func (m Model) withSelectedRepository(act func(repositoryRow) (tea.Model, tea.Cmd)) (tea.Model, tea.Cmd) {
	selected, hasRows := m.overview.selectedRow()
	if !hasRows {
		return m, nil
	}
	switch row := selected.(type) {
	case refusedRow:
		return m.withFooterError(row.RelativePath + " is refused: " + row.Err.Error()), nil
	case repositoryRow:
		return act(row)
	}
	return m, nil
}

func (m Model) pullRepositoryRow(row repositoryRow) (tea.Model, tea.Cmd) {
	if m.syncing[row.Repository.Dir] != "" {
		return m, nil
	}
	if syncingRow, isSyncing := m.syncingCloneRow(row); isSyncing {
		return m.withFooterError(sharesCloneRefusal(row, syncingRow)), nil
	}
	var pull tea.Cmd
	switch {
	case row.finished:
		pull = switchRequest{kept: row, branch: row.defaultBranch.Name}.switchAndPull
	case row.status.Upstream == "":
		return m.withFooterError(row.RelativePath + " tracks no upstream, so there is nothing to pull"), nil
	case row.status.UpstreamGone:
		return m.withFooterError(row.RelativePath + " tracks " + row.status.Upstream +
			", which was deleted from the remote, so there is nothing to pull"), nil
	default:
		pull = pullRequest{kept: row}.pull
	}
	return m.withSyncing([]string{row.Repository.Dir}, "pulling..."), pull
}

// rebaseRepositoryRow refuses uncommitted changes, since a rebase that stops on a conflict would mix them in.
func (m Model) rebaseRepositoryRow(row repositoryRow) (tea.Model, tea.Cmd) {
	if m.syncing[row.Repository.Dir] != "" {
		return m, nil
	}
	if syncingRow, isSyncing := m.syncingCloneRow(row); isSyncing {
		return m.withFooterError(sharesCloneRefusal(row, syncingRow)), nil
	}
	switch {
	case row.status.Branch == "":
		return m.withFooterError(row.RelativePath + " has a detached HEAD, so there is no branch to rebase"), nil
	case len(row.status.Files) > 0:
		return m.withFooterError(row.RelativePath + " has uncommitted changes, commit or stash them to rebase"), nil
	}
	return m.withSyncing([]string{row.Repository.Dir}, "rebasing..."), rebaseRequest{found: row.FoundRepository}.rebase
}

// Skips the repositories a pull, sync or rebase is already running in, and refuses those sharing a clone with one.
func (m Model) syncAll() (tea.Model, tea.Cmd) {
	kept := []repositoryRow{}
	refusals := []string{}
	for _, row := range m.overviewRows {
		foundRow, isRepository := row.(repositoryRow)
		if !isRepository || m.syncing[foundRow.Repository.Dir] != "" {
			continue
		}
		if syncingRow, isSyncing := m.syncingCloneRow(foundRow); isSyncing {
			refusals = append(refusals, sharesCloneRefusal(foundRow, syncingRow))
			continue
		}
		kept = append(kept, foundRow)
	}
	if len(refusals) > 0 {
		m = m.withFooterError(strings.Join(refusals, ", "))
	}
	if len(kept) == 0 {
		return m, nil
	}
	return m.withSyncing(dirsOf(foundOf(kept)), "syncing..."), syncAllRequest{kept: kept, agentHost: m.agentHost}.syncAll
}

func (m Model) withSyncing(dirs []string, text string) Model {
	syncing := maps.Clone(m.syncing)
	for _, dir := range dirs {
		syncing[dir] = text
	}
	m.syncing = syncing
	return m
}

func (m Model) pushRepositoryRow(row repositoryRow) (tea.Model, tea.Cmd) {
	return m.openPushPopup(row.Repository, row.status)
}

func (m Model) reloadOverview() tea.Cmd {
	if m.mode != modeOverview {
		return nil
	}
	return overviewRequest{findRepositories: m.findRepositories, lastFound: m.overviewFound(), kept: []repositoryRow{}}.load
}

func (m Model) overviewFound() []focus.FoundRepository {
	found := []focus.FoundRepository{}
	for _, row := range m.overviewRows {
		switch typedRow := row.(type) {
		case pendingRow:
			found = append(found, typedRow.FoundRepository)
		case repositoryRow:
			found = append(found, typedRow.FoundRepository)
		}
	}
	return found
}

func (m Model) reloadOverviewRow(dir string) tea.Cmd {
	index := slices.IndexFunc(m.overviewRows, isRowAt(dir))
	if m.mode != modeOverview || index < 0 {
		return nil
	}
	row, isRepository := m.overviewRows[index].(repositoryRow)
	if !isRepository {
		return nil
	}
	return overviewRowRequest{found: row.FoundRepository, refs: onceCloneRefs(context.Background(), row.Repository),
		lastMerge: row.lastMerge}.load
}

// A clean branch other than the default one, with no upstream left to pull, is finished once it is merged.
func mayBeFinished(status gitrepo.Status, defaultBranch gitrepo.RemoteBranch) bool {
	return len(status.Files) == 0 && (status.Upstream == "" || status.UpstreamGone) &&
		status.Branch != "" && status.Branch != defaultBranch.Name
}

func (m Model) withOverviewSynced(msg syncedMsg) (tea.Model, tea.Cmd) {
	repository := msg.row.Repository
	m.syncing = withoutDirs(m.syncing, []string{repository.Dir})
	m = m.withOverviewRow(msg.row).withFooterNotice(msg.notice)
	if repository != m.repository {
		return m, nil
	}
	return m, m.reloadStatus()
}

func (m Model) syncAllReport(failures []error) errorReport {
	body := []string{}
	for _, failure := range failures {
		report := m.failureReport("", "", failure)
		var hostFailure agentHostFailure
		if errors.As(failure, &hostFailure) {
			report = errorReport{title: "", body: failureBody(hostFailure.err, ""), place: hostFailure.place}
		}
		paragraph := strings.Join(report.body, " ")
		if report.place != "" {
			paragraph = report.place + ": " + paragraph
		}
		body = append(body, paragraph)
	}
	return errorReport{title: "Sync all failed", body: body, place: ""}
}

func (m Model) withOverviewSyncedAll(msg syncedAllMsg) (tea.Model, tea.Cmd) {
	m.syncing = withoutDirs(m.syncing, msg.dirs)
	for _, row := range msg.rows {
		m = m.withOverviewRow(row)
	}
	if len(msg.failures) > 0 {
		m = m.withErrorPopup(m.syncAllReport(msg.failures))
	} else {
		notice := "synced every repository, "
		if len(msg.pulled) == 0 {
			notice += "nothing to pull"
		} else {
			notice += "pulled " + strings.Join(msg.pulled, ", ")
		}
		if msg.skippedWithChanges > 0 {
			notice += ", skipped " + strconv.Itoa(msg.skippedWithChanges) + " with changes"
		}
		m = m.withFooterNotice(notice)
	}
	if !slices.Contains(msg.dirs, m.repository.Dir) {
		return m, nil
	}
	return m, m.reloadStatus()
}

func (m Model) withOverviewRow(row repositoryRow) Model {
	rows := slices.Clone(m.overviewRows)
	index := slices.IndexFunc(rows, isRowAt(row.Repository.Dir))
	if index >= 0 {
		rows[index] = row
	}
	return m.withOverviewRows(rows)
}

func withoutDirs(set map[string]string, dirs []string) map[string]string {
	remaining := maps.Clone(set)
	for _, dir := range dirs {
		delete(remaining, dir)
	}
	return remaining
}

func (m Model) openRepositoryRow(row repositoryRow) (tea.Model, tea.Cmd) {
	m.mode = modeBrowsing
	if row.Repository == m.repository {
		return m, nil
	}
	return m.withFocusedRepository(row.Repository)
}

// The table sits on top and the selected repository's changes, outgoing and incoming commits take the rest.
func (m Model) renderOverview() string {
	var title, emptyText string
	if m.hidingRowsWithNoWork {
		title = "repositories with work"
		emptyText = "no repositories with work"
	} else {
		title = "repositories"
		emptyText = "no repositories found"
	}
	if len(m.overviewQueryWords()) > 0 {
		title += " /" + sanitizeText(m.overviewQuery.Value())
		emptyText = "no repositories match"
	}
	table := renderListPane(title, m.overview, m.overviewCells, emptyText, m.width-2, m.overviewTableInnerHeight())
	return lipgloss.JoinVertical(lipgloss.Left, table, m.renderOverviewDetails())
}

// The table fits every row, filtered out ones too so typing a filter keeps the layout, while the details below keep
// 5 rows.
func (m Model) overviewTableInnerHeight() int {
	available := max(m.columnHeight()-2-(5+2), 0)
	return min(max(len(m.overviewRows), 1), available)
}

func (m Model) acceptsOverviewMouse() bool {
	return m.mode == modeOverview && m.popup.kind == noPopup && !m.errorPopup.open
}

// The table's first row sits under the header and the table's top border.
func (m Model) clickOverviewRow(mouse tea.Mouse) Model {
	row := mouse.Y - headerHeight - 1
	index := m.overview.offset + row
	if row < 0 || row >= m.overviewTableInnerHeight() || index >= len(m.overview.rows) {
		return m
	}
	m.overview = m.overview.withSelected(index).scrolled(m.overviewTableInnerHeight())
	return m
}

// The wheel moves the selection wherever it turns, since the details below follow the selected row.
func (m Model) scrollOverview(mouse tea.Mouse) Model {
	switch mouse.Button {
	case tea.MouseWheelDown:
		m.overview = m.overview.withSelected(m.overview.selected + 1).scrolled(m.overviewTableInnerHeight())
	case tea.MouseWheelUp:
		m.overview = m.overview.withSelected(m.overview.selected - 1).scrolled(m.overviewTableInnerHeight())
	}
	return m
}

func (m Model) renderOverviewDetails() string {
	height := max(m.columnHeight()-(m.overviewTableInnerHeight()+2)-2, 0)
	selected, _ := m.overview.selectedRow()
	row, isRepository := selected.(repositoryRow)
	if !isRepository {
		return renderPane("", "", "", []string{}, m.width-2, height)
	}
	var changeRows []string
	if len(row.status.Files) == 0 {
		changeRows = []string{mutedStyle.Render("clean")}
	} else {
		changeRows = []string{}
		for _, file := range row.status.Files {
			changeRows = append(changeRows, renderFileRow(file))
		}
	}
	width := m.width / 3
	lastWidth := m.width - 2*width
	return lipgloss.JoinHorizontal(lipgloss.Top,
		renderPane("changes", "", "", changeRows, width-2, height),
		renderPane("outgoing", "", "", renderCommitRows(row.outgoing, row.loadedAt, "nothing to push", width-2),
			width-2, height),
		renderPane("incoming", "", "", renderCommitRows(row.incoming, row.loadedAt, "nothing to pull", lastWidth-2),
			lastWidth-2, height))
}

func renderCommitRows(commits []gitrepo.Commit, loadedAt time.Time, emptyText string, width int) []string {
	if len(commits) == 0 {
		return []string{mutedStyle.Render(emptyText)}
	}
	lines := []string{}
	for _, commit := range commits {
		lines = append(lines, renderCommitRow(commit, searchTerms{}, loadedAt, width))
	}
	return lines
}

func (m Model) overviewCells(row overviewRow) []string {
	var focusMark string
	if m.isFocused(row) {
		focusMark = markStyle.Render("●")
	}
	cells := append([]string{focusMark}, row.cells(m.overviewQueryWords())...)
	foundRow, isRepository := row.(repositoryRow)
	if isRepository && m.syncing[foundRow.Repository.Dir] != "" {
		cells = append(cells, mutedStyle.Render(m.syncing[foundRow.Repository.Dir]))
	}
	return cells
}

func (r repositoryRow) cells(query subsequenceWords) []string {
	var branch string
	if r.status.Branch == "" {
		branch = branchStyle.Render(branchGlyph + " " + headName(r.status.Branch))
	} else {
		branch = branchStyle.Render(branchGlyph+" ") + query.highlight(r.status.Branch, branchStyle)
	}
	var unpushed string
	if r.commitsOnNoRemote == 0 {
		unpushed = renderAheadBehind(r.status.Tracking)
	} else {
		unpushed = aheadStyle.Render("↑"+strconv.Itoa(r.commitsOnNoRemote)) + mutedStyle.Render(" unpublished")
	}
	var behindDefault string
	if r.commitsBehindDefault > 0 {
		behindDefault = behindStyle.Render("↓"+strconv.Itoa(r.commitsBehindDefault)) +
			mutedStyle.Render(" "+sanitizeText(r.defaultBranch.Ref))
	}
	return []string{
		repositoryStyle.Render(folderGlyph+" ") + query.highlight(r.RelativePath, repositoryStyle),
		branch,
		renderChangedCount(len(r.status.Files)),
		unpushed,
		behindDefault,
	}
}

func (r refusedRow) cells(query subsequenceWords) []string {
	return []string{
		mutedStyle.Render(folderGlyph+" ") + query.highlight(r.RelativePath, mutedStyle),
		mutedStyle.Render(sanitizeText(r.Summary())),
	}
}

func (r pendingRow) cells(query subsequenceWords) []string {
	return []string{
		repositoryStyle.Render(folderGlyph+" ") + query.highlight(r.RelativePath, repositoryStyle),
		mutedStyle.Render("loading..."),
	}
}

func renderChangedCount(count int) string {
	if count == 0 {
		return mutedStyle.Render("clean")
	}
	return warningStyle.Render(strconv.Itoa(count) + " changed")
}
