package ui

import (
	"crypto/sha256"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CLBRITTON2/perusal/internal/diff"
	"github.com/CLBRITTON2/perusal/internal/focus"
	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

const (
	headerHeight         = 1
	footerHeight         = 1
	minimumListWidth     = 20
	listPercent          = 25
	wheelScrollLines     = 3
	maximumPopupWidth    = 72
	descriptionHeight    = 5
	summaryMaximumHeight = 3
	maximumErrorLines    = 12
	branchGlyph          = ""
	folderGlyph          = ""
	appName              = "perusal"
)

const commitRow = -1

type viewKind int

const (
	viewChanges viewKind = iota
	viewLog
	viewStashes
)

// The left column's panes, top to bottom, which tab steps through.
var listViews = []viewKind{viewChanges, viewLog, viewStashes}

type screenMode int

const (
	modeBrowsing screenMode = iota
	modeSearching
	modeOverview
	modeBranches
	modeWorkTrees
)

type popupKind int

const (
	noPopup popupKind = iota
	commitPopup
	rewordPopup
	confirmPopup
	keyListPopup
	newBranchPopup
)

// confirmation is a confirm popup's text and the git run its confirmKey starts, both fixed when the popup opens.
// offeredAgentDir is the AgentDir of the missing worktree a work tree offer asks about, empty for any other popup.
type confirmation struct {
	lines           []string
	confirmKey      key.Binding
	run             tea.Cmd
	runningText     string
	offeredAgentDir string
}

// rewording is a reword popup's commit and lines, and the commit popup's text it puts back when it closes.
type rewording struct {
	commit           gitrepo.Commit
	lines            []string
	draftSummary     string
	draftDescription string
}

// dir is the repository the popup acts on, which an overview push makes one other than the one under review.
type popupState struct {
	kind         popupKind
	dir          string
	confirmation confirmation
	rewording    rewording
	running      bool
	err          string
}

func (p popupState) editsMessage() bool {
	return p.kind == commitPopup || p.kind == rewordPopup
}

// display holds what survives a repository switch.
type display struct {
	view           viewKind
	fullscreenDiff bool
	wholeFile      bool
	unified        bool
	width          int
	height         int
}

// ViewState is the part of the display and the overview's s and h that perusal keeps from one run to the next.
type ViewState struct {
	LogView                      bool `json:"logView"`
	FullscreenDiff               bool `json:"fullscreenDiff"`
	WholeFile                    bool `json:"wholeFile"`
	Unified                      bool `json:"unified"`
	SortingOverviewByWork        bool `json:"sortingOverviewByWork"`
	HidingOverviewRowsWithNoWork bool `json:"hidingOverviewRowsWithNoWork"`
}

// failure is set for an error that has more to it than the footer line, which e opens.
type footer struct {
	text    string
	isError bool
	failure errorReport
}

type commitDiff struct {
	sections     []diff.FileSection
	contextLines int
}

// focusChange is a focus, or a rejection when every path in the focus file was refused.
type focusChange struct {
	focus     focus.Focus
	rejection *FocusRejection
}

type Model struct {
	display
	findRepositories RepositoryFinder
	openRepository   RepositoryOpener
	// createWorkTree is nil where the agent shares the owner's files, so no worktree of its can be missing.
	createWorkTree WorkTreeCreator
	agentHost      AgentHost
	mode           screenMode
	popup          popupState
	errorPopup     errorPopup
	footer         footer
	// The poll sends a take failure only when it changes, so the footer shows it until the next one.
	takeFailure       error
	ownerStateFailure string

	// overview lists the overviewRows that overviewQuery matches and hidingRowsWithNoWork leaves.
	overview             selectableList[overviewRow]
	overviewRows         []overviewRow
	overviewQuery        textinput.Model
	hidingRowsWithNoWork bool
	// sortingOverviewByWork records an s, and sortingByWorkOnLastLoad has the overview opened since
	// re-sort once its last pending row loads.
	sortingOverviewByWork   bool
	sortingByWorkOnLastLoad bool
	// syncing maps the Dir of each repository an overview pull, sync or rebase is running in to what its row shows.
	syncing      map[string]string
	branches     branchList
	workTreeList selectableList[workTreeRow]

	repository gitrepo.Repository
	// focused lists the repositories the focus named.
	focused   []gitrepo.Repository
	rejection string
	// waitingFocus is the newest focus or rejection that would switch away while perusal's terminal has focus.
	waitingFocus *focusChange
	// terminalFocused starts true, since the user just started perusal in its terminal.
	terminalFocused bool
	// missingWorkTrees are the ones the focus named. askedWorkTrees holds the AgentDir of each one answered this run.
	missingWorkTrees []focus.MissingWorkTree
	askedWorkTrees   map[string]bool
	// lastStatus is the last status load, which the next poll keeps parts of when the git state did not change.
	lastStatus statusMsg

	status                gitrepo.Status
	stagedLineCounts      diff.LineCounts
	branchCount           int
	remoteBranchCount     int
	workTrees             []gitrepo.WorkTree
	selectedChange        int
	changesOffset         int
	readingOrder          []string
	readingOrderInputHash [sha256.Size]byte
	diffPath              string
	fileDiff              diff.FileDiff

	commits            []gitrepo.Commit
	graph              []graphRow
	logLimit           int
	logLoadedAt        time.Time
	selectedCommit     int
	selectedCommitFile int
	// logOffset counts rows of the log tree, commit and file rows alike.
	logOffset int
	// commitDiffs holds stashes too, keyed by their own commit hash.
	commitDiffs map[string]commitDiff
	expanded    map[string]bool
	logFilter   searchTerms
	searchInput textinput.Model
	searchError string

	stashes           []gitrepo.Stash
	stashesLoadedAt   time.Time
	selectedStash     int
	selectedStashFile int
	stashesOffset     int

	diffView           viewport.Model
	help               help.Model
	summaryBox         textarea.Model
	descriptionBox     textarea.Model
	editingDescription bool
	branchNameInput    textinput.Model
}

func New(findRepositories RepositoryFinder, openRepository RepositoryOpener, createWorkTree WorkTreeCreator,
	agentHost AgentHost) Model {
	summaryBox := textarea.New()
	summaryBox.Placeholder = "Summary (required)"
	summaryBox.ShowLineNumbers = false
	summaryBox.Prompt = ""
	summaryBox.DynamicHeight = true
	summaryBox.MaxHeight = summaryMaximumHeight
	summaryBox.KeyMap = messageKeyMap()
	summaryBox.KeyMap.InsertNewline.SetEnabled(false)
	descriptionBox := textarea.New()
	descriptionBox.Placeholder = "Description"
	descriptionBox.ShowLineNumbers = false
	descriptionBox.Prompt = ""
	descriptionBox.KeyMap = messageKeyMap()
	searchInput := textinput.New()
	searchInput.Prompt = "/"
	overviewQuery := textinput.New()
	overviewQuery.Prompt = "/"
	branchNameInput := textinput.New()
	branchNameInput.Placeholder = "Name"
	branchNameInput.Prompt = ""
	return Model{
		findRepositories:   findRepositories,
		openRepository:     openRepository,
		createWorkTree:     createWorkTree,
		agentHost:          agentHost,
		overview:           selectableList[overviewRow]{rows: []overviewRow{}},
		overviewRows:       []overviewRow{},
		overviewQuery:      overviewQuery,
		syncing:            map[string]string{},
		branches:           branchList{selectableList: selectableList[branchRow]{rows: []branchRow{}}},
		workTreeList:       selectableList[workTreeRow]{rows: []workTreeRow{}},
		focused:            []gitrepo.Repository{},
		missingWorkTrees:   []focus.MissingWorkTree{},
		askedWorkTrees:     map[string]bool{},
		terminalFocused:    true,
		status:             gitrepo.Status{Files: []gitrepo.FileStatus{}},
		workTrees:          []gitrepo.WorkTree{},
		commits:            []gitrepo.Commit{},
		graph:              []graphRow{},
		logLimit:           logPageSize,
		selectedCommitFile: commitRow,
		commitDiffs:        map[string]commitDiff{},
		expanded:           map[string]bool{},
		stashes:            []gitrepo.Stash{},
		selectedStashFile:  commitRow,
		searchInput:        searchInput,
		diffView:           viewport.New(),
		help:               newHelpView(),
		summaryBox:         summaryBox,
		descriptionBox:     descriptionBox,
		branchNameInput:    branchNameInput,
	}
}

func newHelpView() help.Model {
	helpView := help.New()
	helpView.ShortSeparator = "  "
	helpView.Styles.ShortKey = helpKeyStyle
	helpView.Styles.ShortDesc = helpDescStyle
	helpView.Styles.ShortSeparator = helpSepStyle
	helpView.Styles.Ellipsis = helpSepStyle
	helpView.Styles.FullKey = helpKeyStyle
	helpView.Styles.FullDesc = helpDescStyle
	helpView.Styles.FullSeparator = helpSepStyle
	return helpView
}

func (m Model) WithViewState(viewState ViewState) Model {
	if viewState.LogView {
		m.view = viewLog
	} else {
		m.view = viewChanges
	}
	m.fullscreenDiff = viewState.FullscreenDiff
	m.wholeFile = viewState.WholeFile
	m.unified = viewState.Unified
	m.sortingOverviewByWork = viewState.SortingOverviewByWork
	m.hidingRowsWithNoWork = viewState.HidingOverviewRowsWithNoWork
	return m
}

func (m Model) ViewState() ViewState {
	return ViewState{
		LogView:                      m.view == viewLog,
		FullscreenDiff:               m.fullscreenDiff,
		WholeFile:                    m.wholeFile,
		Unified:                      m.unified,
		SortingOverviewByWork:        m.sortingOverviewByWork,
		HidingOverviewRowsWithNoWork: m.hidingRowsWithNoWork,
	}
}

func (m Model) Init() tea.Cmd {
	return nextPoll()
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		previous := m.diffLines()
		m.width = msg.Width
		m.height = msg.Height
		return m.withPaneSizes().withDiffKeptInPlace(previous).withListScrolled(), nil
	case tea.FocusMsg:
		m.terminalFocused = true
		return m, nil
	case tea.BlurMsg:
		m.terminalFocused = false
		if m.waitingFocus == nil {
			return m, nil
		}
		if m.waitingFocus.rejection != nil {
			return m.withRejection(*m.waitingFocus.rejection), nil
		}
		return m.withFocus(m.waitingFocus.focus)
	case focus.Focus:
		return m.withFocus(msg)
	case FocusRejection:
		return m.withRejection(msg), nil
	case TakeFailure:
		m.takeFailure = msg.Err
		return m, nil
	case OwnerStateFailure:
		m.ownerStateFailure = msg.Reason
		return m, nil
	case pollTickMsg:
		m = m.withWorkTreeOffer()
		if m.repository.Dir == "" {
			return m, tea.Sequence(m.loadUncommitted(), nextPoll())
		}
		// The next tick waits for the status, so a slow git never stacks up polls.
		return m, tea.Sequence(m.reloadStatus(), nextPoll())
	case uncommittedMsg:
		if !slices.Equal(msg.focused, m.focused) {
			return m, nil
		}
		if m.repository.Dir != "" {
			return m, nil
		}
		for _, repository := range m.focused {
			if msg.uncommitted[repository.Dir] {
				return m.withFocusedRepository(repository)
			}
		}
		return m.withFocusedRepository(m.focused[0])
	case statusMsg:
		if msg.dir != m.repository.Dir {
			return m, nil
		}
		m.lastStatus = msg
		m.stagedLineCounts = msg.stagedLineCounts
		m.branchCount = msg.branchCount
		m.remoteBranchCount = msg.remoteBranchCount
		m.workTrees = msg.workTrees
		m = m.withStashes(msg.stashes, msg.loadedAt)
		if msg.gitStateUnchanged {
			m.logLoadedAt = msg.loadedAt
			next, reload := m.withUnchangedGitState(msg.status, msg.workTreeUnchanged)
			return next, tea.Batch(reload, m.loadSelectedStashDiff())
		}
		next, reload := m.withStatus(msg.status)
		return next, tea.Batch(reload, m.loadSelectedStashDiff())
	case readingOrderMsg:
		if msg.dir != m.repository.Dir {
			return m, nil
		}
		firstOrder := m.readingOrder == nil
		m.readingOrder = msg.paths
		m.readingOrderInputHash = msg.inputHash
		m = m.withFilesInReadingOrder()
		if firstOrder {
			return m.selectFile(0)
		}
		return m.withListScrolled(), nil
	case diffMsg:
		if msg.dir != m.repository.Dir || len(m.status.Files) == 0 || msg.path != m.status.Files[m.selectedChange].Path ||
			msg.contextLines != m.contextLines() {
			return m, nil
		}
		if msg.path != m.diffPath && m.view == viewChanges {
			m.diffView.SetYOffset(0)
			m.diffPath = msg.path
			m.fileDiff = msg.fileDiff
			return m.withDiffContent(), nil
		}
		previous := m.diffLines()
		m.diffPath = msg.path
		m.fileDiff = msg.fileDiff
		return m.withDiffKeptInPlace(previous), nil
	case logMsg:
		if msg.dir != m.repository.Dir || msg.limit != m.logLimit {
			return m, nil
		}
		return m.withCommits(msg.commits, msg.loadedAt)
	case commitDiffMsg:
		if msg.dir != m.repository.Dir || msg.contextLines != m.contextLines() {
			return m, nil
		}
		previous := m.diffLines()
		m.commitDiffs = maps.Clone(m.commitDiffs)
		m.commitDiffs[msg.hash] = commitDiff{sections: msg.sections, contextLines: msg.contextLines}
		return m.withDiffKeptInPlace(previous).withListScrolled(), nil
	case indexChangeMsg:
		if msg.dir != m.repository.Dir {
			return m, nil
		}
		return m, m.reloadStatus()
	case commitMsg:
		if msg.dir != m.repository.Dir {
			return m.withFooterNotice("committed in " + msg.dir + ": " + msg.summary), nil
		}
		m = m.withPopupClosed().withFooterNotice(msg.summary)
		m.summaryBox.Reset()
		m.descriptionBox.Reset()
		return m, m.reloadStatus()
	case popupSuccessMsg:
		return m.withPopupSucceeded(msg)
	case workTreeDeletedMsg:
		succeeded, reloads := m.withPopupSucceeded(msg.success)
		return succeeded, tea.Batch(reloads, succeeded.reloadOverview())
	case branchesMsg:
		if msg.dir != m.repository.Dir || m.mode != modeBranches {
			return m, nil
		}
		return m.withBranchesLoaded(msg), nil
	case branchesFailureMsg:
		if msg.dir == m.repository.Dir {
			m = m.withModeClosed(modeBranches)
		}
		return m.withFooterFailure(m.failureReport("Load failed", msg.dir, msg.err)), nil
	case branchSwitchMsg:
		if msg.dir != m.repository.Dir {
			return m.withFooterNotice("switched " + msg.dir + " to " + msg.branch), nil
		}
		// A new branch arrives with its popup still open.
		if m.popup.kind == newBranchPopup {
			m = m.withPopupClosed()
		}
		m = m.withModeClosed(modeBranches).withFooterNotice("switched to " + msg.branch)
		return m, m.reloadStatus()
	case branchesFetchedMsg:
		if msg.dir != m.repository.Dir {
			return m.withFooterNotice("fetched " + msg.dir), nil
		}
		return m.withFooterNotice("fetched"), tea.Batch(m.reloadStatus(), m.reloadBranches())
	case workTreesMsg:
		if msg.dir != m.repository.Dir || m.mode != modeWorkTrees {
			return m, nil
		}
		selected := max(slices.IndexFunc(msg.rows, m.isUnderReview), 0)
		m.workTreeList = selectableList[workTreeRow]{loaded: true, rows: msg.rows, selected: selected, offset: 0}
		return m.withListScrolled(), nil
	case workTreesFailureMsg:
		if msg.dir == m.repository.Dir {
			m = m.withModeClosed(modeWorkTrees)
		}
		return m.withFooterFailure(m.failureReport("Load failed", msg.dir, msg.err)), nil
	case workTreeOpenedMsg:
		return m.withFocusedRepository(msg.repository)
	case workTreeDeleteCheckMsg:
		if msg.request.reviewedDir != m.repository.Dir || m.mode != msg.request.screen || m.popup.kind != noPopup {
			return m, nil
		}
		return m.withWorkTreeDeleteChecked(msg), nil
	case stashPopMsg:
		if msg.dir != m.repository.Dir {
			return m.withFooterNotice("popped " + msg.ref + " in " + msg.dir), nil
		}
		return m.withFooterNotice("popped " + msg.ref), m.reloadStatus()
	case syncedMsg:
		return m.withOverviewSynced(msg)
	case syncedAllMsg:
		return m.withOverviewSyncedAll(msg)
	case overviewRowMsg:
		return m.withOverviewRow(msg.row).withOverviewSortedOnLastLoad(), nil
	case overviewRowFailureMsg:
		return m.withOverviewRowFailed(msg).withOverviewSortedOnLastLoad(), nil
	case syncFailureMsg:
		m.syncing = withoutDirs(m.syncing, []string{msg.dir})
		return m.withErrorPopup(m.failureReport(msg.title, msg.dir, msg.err)), nil
	case popupFailureMsg:
		return m.withPopupFailed(msg), nil
	case overviewMsg:
		if m.mode != modeOverview {
			return m, nil
		}
		return m.withOverviewLoaded(msg)
	case overviewFailureMsg:
		return m.withModeClosed(modeOverview).withFooterFailure(m.failureReport("Load failed", "", msg.err)), nil
	case gitFailureMsg:
		return m.withFooterFailure(m.failureReport("Load failed", "", msg.err)), nil
	case actionFailureMsg:
		return m.withErrorPopup(m.failureReport(msg.title, msg.dir, msg.err)), nil
	case tea.KeyPressMsg:
		failure, offersFullError := m.fullFailure()
		switch {
		case key.Matches(msg, forceQuitKey):
			return m, tea.Quit
		case m.errorPopup.open:
			return m.updateErrorPopup(msg)
		case m.popup.editsMessage():
			return m.updateCommitBox(msg)
		case m.popup.kind == confirmPopup:
			return m.updateConfirmPopup(msg)
		case m.popup.kind == keyListPopup:
			return m.updateKeyList(msg)
		case m.popup.kind == newBranchPopup:
			return m.updateNewBranchPopup(msg)
		case key.Matches(msg, fullErrorKey) && offersFullError:
			return m.withErrorPopup(failure), nil
		case m.mode == modeOverview:
			return m.updateOverview(msg)
		case m.mode == modeBranches:
			return m.updateBranches(msg)
		case m.mode == modeWorkTrees:
			return m.updateWorkTrees(msg)
		case m.mode == modeSearching:
			return m.updateSearch(msg)
		}
		return m.updateBrowsing(msg)
	case tea.MouseClickMsg:
		switch {
		case m.acceptsOverviewMouse() && msg.Button == tea.MouseLeft:
			return m.clickOverviewRow(msg.Mouse()), nil
		case !m.acceptsMouse():
			return m, nil
		case msg.Button == tea.MouseLeft:
			return m.clickList(msg.Mouse())
		case msg.Button == tea.MouseRight:
			return m.rightClickList(msg.Mouse())
		}
		return m, nil
	case tea.MouseWheelMsg:
		switch {
		case m.acceptsOverviewMouse():
			return m.scrollOverview(msg.Mouse()), nil
		case !m.acceptsMouse():
			return m, nil
		}
		return m.scrollWheel(msg.Mouse())
	}
	if _, isPaste := msg.(tea.PasteMsg); isPaste && m.errorPopup.open {
		return m, nil
	}
	if m.popup.editsMessage() {
		return m.updateFocusedField(msg)
	}
	if m.popup.kind == newBranchPopup {
		var cmd tea.Cmd
		m.branchNameInput, cmd = m.branchNameInput.Update(msg)
		return m, cmd
	}
	if m.mode == modeSearching {
		if _, isPaste := msg.(tea.PasteMsg); isPaste {
			return m.editSearchAndFilterLog(msg)
		}
		var cmd tea.Cmd
		m.searchInput, cmd = m.searchInput.Update(msg)
		return m, cmd
	}
	if m.typingOverviewQuery() {
		var cmd tea.Cmd
		m.overviewQuery, cmd = m.overviewQuery.Update(msg)
		return m.withOverviewRows(m.overviewRows), cmd
	}
	return m, nil
}

// The lists and the diff take the mouse only while they are on screen with no popup over them.
func (m Model) acceptsMouse() bool {
	return m.popup.kind == noPopup && !m.errorPopup.open && (m.mode == modeBrowsing || m.mode == modeSearching)
}

// A late result closes only the pane it was for, never one opened since.
func (m Model) withModeClosed(mode screenMode) Model {
	if m.mode == mode {
		m.mode = modeBrowsing
	}
	return m
}

// reloadStatus loads nothing while no repository is under review, as when a popup succeeds before the focus names one.
func (m Model) reloadStatus() tea.Cmd {
	if m.repository.Dir == "" {
		return nil
	}
	return repositoryRequest{repository: m.repository, last: m.lastStatus}.loadStatus
}

func (m Model) reloadLog() tea.Cmd {
	return logRequest{repository: m.repository, limit: m.logLimit}.load
}

func (m Model) withStatus(status gitrepo.Status) (tea.Model, tea.Cmd) {
	m = m.withStatusFiles(status)
	loadOrder := readingOrderRequest{repository: m.repository, status: m.status,
		lastInputHash: m.readingOrderInputHash, lastOrder: m.readingOrder}.load
	if !status.HasCommits {
		m.commits = []gitrepo.Commit{}
		m.graph = []graphRow{}
		m.selectedCommitFile = commitRow
		return m.withLayout(), tea.Batch(m.loadSelectedDiff(), loadOrder)
	}
	return m.withLayout(), tea.Batch(m.loadSelectedDiff(), loadOrder, m.reloadLog())
}

// withUnchangedGitState keeps the log, which only a git state change moves, and keeps the selected diff and the
// reading order too when no diffed file changed either.
func (m Model) withUnchangedGitState(status gitrepo.Status, workTreeUnchanged bool) (tea.Model, tea.Cmd) {
	m = m.withStatusFiles(status)
	if workTreeUnchanged {
		return m.withLayout(), nil
	}
	loadOrder := readingOrderRequest{repository: m.repository, status: m.status,
		lastInputHash: m.readingOrderInputHash, lastOrder: m.readingOrder}.load
	return m.withLayout(), tea.Batch(m.loadSelectedDiff(), loadOrder)
}

func (m Model) withStatusFiles(status gitrepo.Status) Model {
	selectedPath := m.selectedChangePath()
	m.status = status
	m.selectedChange = min(m.selectedChange, max(len(m.status.Files)-1, 0))
	return m.withFilesInReadingOrder().withChangeSelected(selectedPath)
}

// withFilesInReadingOrder puts a file the order has not seen yet after the ordered ones.
func (m Model) withFilesInReadingOrder() Model {
	selectedPath := m.selectedChangePath()
	rank := map[string]int{}
	for index, path := range m.readingOrder {
		rank[path] = index
	}
	ordered := []gitrepo.FileStatus{}
	unordered := []gitrepo.FileStatus{}
	for _, file := range m.status.Files {
		if _, ranked := rank[file.Path]; ranked {
			ordered = append(ordered, file)
		} else {
			unordered = append(unordered, file)
		}
	}
	slices.SortStableFunc(ordered, func(left gitrepo.FileStatus, right gitrepo.FileStatus) int {
		return rank[left.Path] - rank[right.Path]
	})
	m.status.Files = slices.Concat(ordered, unordered)
	return m.withChangeSelected(selectedPath)
}

// withChangeSelected leaves the cursor where it is when no file is at path.
func (m Model) withChangeSelected(path string) Model {
	index := slices.IndexFunc(m.status.Files, func(file gitrepo.FileStatus) bool { return file.Path == path })
	if index >= 0 {
		m.selectedChange = index
	}
	return m
}

func (m Model) selectedChangePath() string {
	if len(m.status.Files) == 0 {
		return ""
	}
	return m.status.Files[m.selectedChange].Path
}

func (m Model) updateBrowsing(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.footer = footer{}
	onFile := m.view == viewChanges && len(m.status.Files) > 0
	onStash := m.view == viewStashes && len(m.stashes) > 0
	switch {
	case key.Matches(msg, quitKey):
		return m, tea.Quit
	case key.Matches(msg, downKey):
		return m.moveSelection(1)
	case key.Matches(msg, upKey):
		return m.moveSelection(-1)
	case key.Matches(msg, scrollDownKey):
		m.diffView.HalfPageDown()
		return m, nil
	case key.Matches(msg, scrollUpKey):
		m.diffView.HalfPageUp()
		return m, nil
	case key.Matches(msg, keyListKey):
		m.popup = popupState{kind: keyListPopup}
		return m, nil
	case key.Matches(msg, nextChangeKey):
		m.diffView.SetYOffset(nextChangeOffset(m.diffLines(), m.diffView.YOffset(), maxOffset(m.diffView)))
		return m, nil
	case key.Matches(msg, previousChangeKey):
		m.diffView.SetYOffset(previousChangeOffset(m.diffLines(), m.diffView.YOffset(), maxOffset(m.diffView)))
		return m, nil
	case key.Matches(msg, switchViewKey):
		return m.openView(listViews[(slices.Index(listViews, m.view)+1)%len(listViews)])
	case key.Matches(msg, stashesKey):
		return m.openView(viewStashes)
	case key.Matches(msg, fullscreenKey):
		previous := m.diffLines()
		m.fullscreenDiff = !m.fullscreenDiff
		return m.withPaneSizes().withDiffKeptInPlace(previous).withListScrolled(), nil
	case key.Matches(msg, wholeFileKey):
		m.wholeFile = !m.wholeFile
		return m, tea.Batch(m.loadSelectedDiff(), m.loadSelectedCommitDiff(), m.loadSelectedStashDiff())
	case key.Matches(msg, unifiedKey):
		previous := m.diffLines()
		m.unified = !m.unified
		return m.withDiffKeptInPlace(previous), nil
	case key.Matches(msg, expandKey) && m.view == viewLog:
		return m.toggleExpanded()
	case key.Matches(msg, searchKey) && m.view == viewLog:
		m.mode = modeSearching
		m.searchInput.CursorEnd()
		return m, m.searchInput.Focus()
	case key.Matches(msg, clearSearchKey) && m.view == viewLog && m.logFilter != nil:
		return m.clearSearch()
	case key.Matches(msg, stageKey) && onFile:
		request := fileRequest{repository: m.repository, file: m.status.Files[m.selectedChange]}
		if request.file.HasUnstagedChanges() {
			return m, request.stage
		}
		return m, request.unstage
	case key.Matches(msg, stageAllKey) && onFile:
		request := repositoryRequest{repository: m.repository}
		if slices.ContainsFunc(m.status.Files, gitrepo.FileStatus.HasUnstagedChanges) {
			return m, request.stageAll
		}
		return m, request.unstageAll
	case key.Matches(msg, discardKey) && onFile:
		file := m.status.Files[m.selectedChange]
		var effect string
		if file.IsUntracked() {
			effect = "deletes it"
		} else {
			effect = "puts it back to HEAD, staged and unstaged changes alike"
		}
		return m.withConfirmation(m.repository.Dir, discardConfirmation(sanitizeText(file.Path), effect,
			fileRequest{repository: m.repository, file: file}.discard)), nil
	case key.Matches(msg, discardAllKey) && onFile:
		return m.withConfirmation(m.repository.Dir, discardConfirmation(pluralize(len(m.status.Files), "file"),
			"deletes untracked files and puts the rest back to HEAD",
			repositoryRequest{repository: m.repository}.discardAll)), nil
	case key.Matches(msg, stashKey) && onFile:
		return m, repositoryRequest{repository: m.repository}.stash
	case key.Matches(msg, popStashKey) && onStash:
		return m, stashRequest{repository: m.repository, stash: m.stashes[m.selectedStash]}.pop
	case key.Matches(msg, dropStashKey) && onStash:
		return m.openDropStashPopup(), nil
	case key.Matches(msg, commitKey):
		if m.repository.Dir == "" {
			return m, nil
		}
		m.popup = popupState{kind: commitPopup, dir: m.repository.Dir}
		m.editingDescription = false
		return m, m.summaryBox.Focus()
	case key.Matches(msg, pushKey):
		return m.openPushPopup(m.repository, m.status)
	case key.Matches(msg, amendKey) && m.view == viewLog:
		return m.openAmendPopup(), nil
	case key.Matches(msg, rewordKey) && m.view == viewLog:
		return m.openRewordPopup()
	case key.Matches(msg, branchesKey):
		return m.openBranches()
	case key.Matches(msg, workTreesKey):
		return m.openWorkTrees()
	case key.Matches(msg, overviewKey):
		return m.openOverview()
	}
	return m, nil
}

func (m Model) openView(view viewKind) (tea.Model, tea.Cmd) {
	m = m.withSearchClosed()
	m.view = view
	m.diffView.SetYOffset(0)
	m = m.withLayout()
	return m, tea.Batch(m.loadSelectedCommitDiff(), m.loadSelectedStashDiff())
}

func (m Model) withRepository(repository gitrepo.Repository, rejection string) Model {
	next := New(m.findRepositories, m.openRepository, m.createWorkTree, m.agentHost)
	next.display = m.display
	// Only the overview spans repositories, so it alone stays open across a switch.
	if m.mode == modeOverview {
		next.mode = modeOverview
	}
	next.overview = m.overview
	next.overviewRows = m.overviewRows
	next.overviewQuery = m.overviewQuery
	next.hidingRowsWithNoWork = m.hidingRowsWithNoWork
	next.sortingOverviewByWork = m.sortingOverviewByWork
	next.sortingByWorkOnLastLoad = m.sortingByWorkOnLastLoad
	next.syncing = m.syncing
	next.errorPopup = m.errorPopup
	next.takeFailure = m.takeFailure
	next.ownerStateFailure = m.ownerStateFailure
	next.missingWorkTrees = m.missingWorkTrees
	next.askedWorkTrees = m.askedWorkTrees
	next.terminalFocused = m.terminalFocused
	next.repository = repository
	next.rejection = rejection
	return next.withLayout()
}

// A focus that still names the repository under review keeps it, so a new edit elsewhere never pulls the review away.
// The focus file starts with the focused pane's directory, so a different first repository means a different pane.
// A focus that would switch away while perusal's terminal has focus waits in waitingFocus instead.
func (m Model) withFocus(msg focus.Focus) (tea.Model, tea.Cmd) {
	m.missingWorkTrees = msg.MissingWorkTrees
	m.waitingFocus = nil
	if m.rejection == "" && len(m.focused) > 0 && len(msg.Repositories) > 0 && m.focused[0] == msg.Repositories[0] &&
		slices.Contains(msg.Repositories, m.repository) {
		m.focused = msg.Repositories
		return m.withRefusals(msg.Refusals), nil
	}
	if m.holdsFocusChanges() {
		m.waitingFocus = &focusChange{focus: msg}
		return m, nil
	}
	next := m.withRepository(gitrepo.Repository{}, "")
	next.focused = msg.Repositories
	if len(next.focused) == 1 {
		return next.withRefusals(msg.Refusals).withFocusedRepository(next.focused[0])
	}
	return next.withRefusals(msg.Refusals), next.loadUncommitted()
}

func (m Model) withRejection(rejection FocusRejection) Model {
	if m.holdsFocusChanges() {
		m.waitingFocus = &focusChange{rejection: &rejection}
		return m
	}
	return m.withRepository(gitrepo.Repository{}, sanitizeSingleLine(rejection.Reason))
}

// The user never leaves the repository under review while in perusal, whatever they are doing there.
func (m Model) holdsFocusChanges() bool {
	return m.repository.Dir != "" && m.terminalFocused
}

func (m Model) withRefusals(refusals []error) Model {
	if len(refusals) == 0 {
		return m
	}
	reasons := []string{}
	for _, refusal := range refusals {
		reasons = append(reasons, refusal.Error())
	}
	return m.withFooterError("refused " + strings.Join(reasons, ", "))
}

// Keeps the focus and the footer, which may hold refusals of the focus that is still current.
func (m Model) withFocusedRepository(repository gitrepo.Repository) (tea.Model, tea.Cmd) {
	next := m.withRepository(repository, "")
	next.focused = m.focused
	next.footer = m.footer
	return next, next.reloadStatus()
}

func (m Model) loadUncommitted() tea.Cmd {
	if len(m.focused) < 2 {
		return nil
	}
	return focusedRequest{repositories: m.focused}.loadUncommitted
}

func (m Model) withFooterNotice(text string) Model {
	m.footer = footer{text: text, isError: false, failure: errorReport{}}
	return m
}

func (m Model) withFooterError(text string) Model {
	m.footer = footer{text: text, isError: true, failure: errorReport{}}
	return m
}

func (m Model) withFooterFailure(failure errorReport) Model {
	m.footer = footer{text: failure.footerLine(), isError: true, failure: failure}
	return m
}

func (m Model) updateCommitBox(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.popup.running {
		return m, nil
	}
	switch {
	case key.Matches(msg, cancelKey):
		return m.withPopupClosed(), nil
	case key.Matches(msg, nextFieldKey):
		return m.toggleCommitField()
	case key.Matches(msg, submitKey), key.Matches(msg, enterKey) && !m.editingDescription:
		return m.startCommit()
	}
	return m.updateFocusedField(msg)
}

func (m Model) updateFocusedField(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.editingDescription {
		m.descriptionBox, cmd = m.descriptionBox.Update(msg)
		return m, cmd
	}
	if paste, isPaste := msg.(tea.PasteMsg); isPaste {
		paste.Content = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(paste.Content)
		msg = paste
	}
	m.summaryBox, cmd = m.summaryBox.Update(msg)
	return m, cmd
}

// ctrl+a selects all, as in a GUI text box, rather than moving to the line start.
func messageKeyMap() textarea.KeyMap {
	keyMap := textarea.DefaultKeyMap()
	keyMap.LineStart.SetKeys("home")
	keyMap.SelectAll.SetKeys("ctrl+a")
	return keyMap
}

func (m Model) toggleCommitField() (tea.Model, tea.Cmd) {
	m.editingDescription = !m.editingDescription
	if m.editingDescription {
		m.summaryBox.Blur()
		return m, m.descriptionBox.Focus()
	}
	m.descriptionBox.Blur()
	return m, m.summaryBox.Focus()
}

func (m Model) startCommit() (tea.Model, tea.Cmd) {
	summary := strings.TrimSpace(m.summaryBox.Value())
	if summary == "" {
		m.popup.err = "the summary is required"
		return m, nil
	}
	m.popup.running = true
	m.popup.err = ""
	var message string
	if description := strings.TrimSpace(m.descriptionBox.Value()); description != "" {
		message = summary + "\n\n" + description
	} else {
		message = summary
	}
	if m.popup.kind == rewordPopup {
		return m, rewordRequest{repository: m.repository, commit: m.popup.rewording.commit, message: message}.reword
	}
	return m, commitRequest{repository: m.repository, message: message}.commit
}

func (m Model) withPopupClosed() Model {
	if m.popup.kind == rewordPopup {
		m.summaryBox.SetValue(m.popup.rewording.draftSummary)
		m.descriptionBox.SetValue(m.popup.rewording.draftDescription)
	}
	m.popup = popupState{}
	m.summaryBox.Blur()
	m.descriptionBox.Blur()
	m.branchNameInput.Blur()
	return m
}

// A new branch popup stays under the error popup, so the name can be fixed.
func (m Model) withPopupFailed(msg popupFailureMsg) Model {
	switch {
	case msg.dir == m.popup.dir && m.popup.editsMessage():
		m.popup.running = false
		m.popup.err = sanitizeLines(msg.err.Error())
		return m
	case msg.dir == m.popup.dir && m.popup.kind == newBranchPopup:
		m.popup.running = false
	case msg.dir == m.popup.dir:
		m = m.withPopupClosed()
	}
	return m.withErrorPopup(m.failureReport(msg.title, msg.dir, msg.err))
}

func (m Model) withPopupSucceeded(msg popupSuccessMsg) (Model, tea.Cmd) {
	if msg.dir != m.popup.dir {
		return m.withFooterNotice(msg.notice + " in " + msg.dir), nil
	}
	m = m.withPopupClosed().withFooterNotice(msg.notice)
	return m, tea.Batch(m.reloadStatus(), m.reloadBranches(), m.reloadWorkTrees(), m.reloadOverviewRow(msg.dir))
}

func (m Model) withConfirmation(dir string, c confirmation) Model {
	m.popup = popupState{kind: confirmPopup, dir: dir, confirmation: c}
	return m
}

func (m Model) openPushPopup(repository gitrepo.Repository, status gitrepo.Status) (tea.Model, tea.Cmd) {
	request := pushRequest{repository: repository, branch: status.Branch}
	upstream := sanitizeText(status.Upstream)
	switch {
	case repository.Dir == "":
		return m, nil
	case status.Branch == "":
		return m.withFooterError("HEAD is detached, so there is no branch to push"), nil
	case !status.IsPublished():
		return m.withConfirmation(repository.Dir, confirmation{
			lines: []string{
				titleStyle.Render("publish " + headName(status.Branch) + " to origin"),
				textStyle.Render("origin/" + headName(status.Branch) + " becomes its upstream"),
			},
			confirmKey:  confirmPushKey,
			run:         publishRequest{repository: repository, branch: status.Branch}.publish,
			runningText: "publishing...",
		}), nil
	case status.Ahead == 0:
		return m.withFooterError("nothing to push"), nil
	case status.Behind == 0:
		return m.withConfirmation(repository.Dir, confirmation{
			lines: []string{
				titleStyle.Render("push " + headName(status.Branch) + " to " + upstream),
				textStyle.Render(pluralize(status.Ahead, "commit")),
			},
			confirmKey:  confirmPushKey,
			run:         request.push,
			runningText: "pushing...",
		}), nil
	}
	return m.withConfirmation(repository.Dir, confirmation{
		lines: []string{
			titleStyle.Render("force push " + headName(status.Branch) + " to " + upstream),
			textStyle.Render("replaces " + pluralize(status.Behind, "commit") + " on " + upstream + " with " +
				pluralize(status.Ahead, "commit")),
		},
		confirmKey:  confirmForceKey,
		run:         request.forcePush,
		runningText: "force pushing...",
	}), nil
}

func (m Model) openAmendPopup() Model {
	if m.repository.Dir == "" || len(m.commits) == 0 {
		return m
	}
	if m.stagedFileCount() == 0 {
		return m.withFooterError("nothing is staged to amend with")
	}
	target := m.commits[m.selectedCommit]
	lines := []string{
		titleStyle.Render("amend " + sanitizeText(target.ShortHash)),
		textStyle.Render(sanitizeText(target.Summary)),
		textStyle.Render("with " + pluralize(m.stagedFileCount(), "file") + " staged"),
	}
	return m.withConfirmation(m.repository.Dir, confirmation{
		lines:       slices.Concat(lines, m.rewriteWarnings()),
		confirmKey:  confirmAmendKey,
		run:         amendRequest{repository: m.repository, commit: target}.amend,
		runningText: "amending...",
	})
}

func (m Model) openRewordPopup() (tea.Model, tea.Cmd) {
	if m.repository.Dir == "" || len(m.commits) == 0 {
		return m, nil
	}
	target := m.commits[m.selectedCommit]
	title := titleStyle.Render("reword " + sanitizeText(target.ShortHash))
	m.popup = popupState{kind: rewordPopup, dir: m.repository.Dir, rewording: rewording{
		commit:           target,
		lines:            append([]string{title}, m.rewriteWarnings()...),
		draftSummary:     m.summaryBox.Value(),
		draftDescription: m.descriptionBox.Value(),
	}}
	summary, description, _ := strings.Cut(target.Message, "\n")
	m.summaryBox.SetValue(summary)
	m.descriptionBox.SetValue(strings.TrimSpace(description))
	m.editingDescription = false
	m.descriptionBox.Blur()
	return m, m.summaryBox.Focus()
}

func (m Model) rewriteWarnings() []string {
	warnings := []string{}
	if m.selectedCommit > 0 {
		warnings = append(warnings, warningStyle.Render("rewrites every commit above it"))
	}
	// No merge sits above a rewritable commit, so the log lists those first and the first Ahead are the unpushed.
	if m.status.Upstream != "" && m.selectedCommit >= m.status.Ahead {
		warnings = append(warnings, warningStyle.Render("it is on "+sanitizeText(m.status.Upstream)+
			" already, so the next push is a force push"))
	}
	return warnings
}

func discardConfirmation(target string, effect string, run tea.Cmd) confirmation {
	return confirmation{
		lines: []string{
			titleStyle.Render("discard " + target),
			textStyle.Render(effect),
			warningStyle.Render("this cannot be undone"),
		},
		confirmKey:  confirmDiscardKey,
		run:         run,
		runningText: "discarding...",
	}
}

func (m Model) updateKeyList(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.Matches(msg, closeKeyListKey) {
		return m.withPopupClosed(), nil
	}
	return m, nil
}

func (m Model) updateConfirmPopup(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.popup.running {
		return m, nil
	}
	switch {
	case key.Matches(msg, cancelKey):
		return m.withWorkTreeOfferAnswered().withPopupClosed(), nil
	case key.Matches(msg, m.popup.confirmation.confirmKey):
		m = m.withWorkTreeOfferAnswered()
		m.popup.running = true
		m.popup.err = ""
		return m, m.popup.confirmation.run
	}
	return m, nil
}

func (m Model) moveSelection(delta int) (tea.Model, tea.Cmd) {
	switch m.view {
	case viewLog:
		return m.selectLogRow(m.selectedLogRow(m.visibleLogRows()) + delta)
	case viewStashes:
		return m.selectStashRow(m.selectedStashRow(m.visibleStashRows()) + delta)
	}
	return m.selectFile(m.selectedChange + delta)
}

func (m Model) selectFile(index int) (tea.Model, tea.Cmd) {
	if len(m.status.Files) == 0 {
		return m, nil
	}
	m.selectedChange = min(max(index, 0), len(m.status.Files)-1)
	return m.withListScrolled(), m.loadSelectedDiff()
}

func (m Model) selectLogRow(index int) (Model, tea.Cmd) {
	rows := m.visibleLogRows()
	if len(rows) == 0 {
		return m, nil
	}
	row := rows[min(max(index, 0), len(rows)-1)]
	if row.commit != m.selectedCommit || row.file != m.selectedCommitFile {
		m.diffView.SetYOffset(0)
	}
	m.selectedCommit = row.commit
	m.selectedCommitFile = row.file
	m = m.withListScrolled().withDiffContent()
	if len(m.commits) < m.logLimit || m.selectedCommit < len(m.commits)-m.listInnerHeight() {
		return m, m.loadSelectedCommitDiff()
	}
	m.logLimit = len(m.commits) + logPageSize
	return m, tea.Batch(m.loadSelectedCommitDiff(), m.reloadLog())
}

func (m Model) withCommits(commits []gitrepo.Commit, loadedAt time.Time) (tea.Model, tea.Cmd) {
	index := 0
	if m.selectedCommit != 0 || m.selectedCommitFile != commitRow {
		hash := m.selectedCommitHash()
		index = slices.IndexFunc(commits, func(commit gitrepo.Commit) bool { return commit.Hash == hash })
	}
	if index < 0 {
		m.selectedCommitFile = commitRow
	}
	// Hashes and parents are all commitGraph reads.
	sameTopology := slices.EqualFunc(commits, m.commits, func(a gitrepo.Commit, b gitrepo.Commit) bool {
		return a.Hash == b.Hash && slices.Equal(a.Parents, b.Parents)
	})
	if !sameTopology {
		m.graph = commitGraph(commits)
	}
	m.commits = commits
	m.logLoadedAt = loadedAt
	m.selectedCommit = max(index, 0)
	m = m.withLayout()
	return m, m.loadSelectedCommitDiff()
}

func (m Model) toggleExpanded() (tea.Model, tea.Cmd) {
	hash := m.selectedCommitHash()
	if hash == "" {
		return m, nil
	}
	m.expanded = maps.Clone(m.expanded)
	if m.expanded[hash] {
		delete(m.expanded, hash)
	} else {
		m.expanded[hash] = true
	}
	if m.selectedCommitFile != commitRow {
		m.selectedCommitFile = commitRow
		m.diffView.SetYOffset(0)
	}
	m = m.withListScrolled().withDiffContent()
	return m, m.loadSelectedCommitDiff()
}

func (m Model) updateSearch(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keepSearchKey):
		return m.withSearchClosed(), nil
	case key.Matches(msg, clearSearchKey),
		key.Matches(msg, closeEmptySearchKey) && m.searchInput.Value() == "":
		return m.withSearchClosed().clearSearch()
	}
	return m.editSearchAndFilterLog(msg)
}

func (m Model) editSearchAndFilterLog(msg tea.Msg) (tea.Model, tea.Cmd) {
	var inputCmd tea.Cmd
	m.searchInput, inputCmd = m.searchInput.Update(msg)
	filter, err := compileSearch(m.searchInput.Value())
	if err != nil {
		m.searchError = sanitizeSingleLine(err.Error())
		return m, inputCmd
	}
	m.searchError = ""
	next, loadCmd := m.withLogFilter(filter)
	return next, tea.Batch(inputCmd, loadCmd)
}

func (m Model) withSearchClosed() Model {
	m.mode = modeBrowsing
	m.searchError = ""
	m.searchInput.Blur()
	return m
}

func (m Model) clearSearch() (tea.Model, tea.Cmd) {
	m.searchInput.Reset()
	return m.withLogFilter(nil)
}

func (m Model) withLogFilter(filter searchTerms) (tea.Model, tea.Cmd) {
	m.logFilter = filter
	rows := m.visibleLogRows()
	if m.selectedLogRow(rows) < 0 && len(rows) > 0 {
		m.selectedCommit = rows[0].commit
		m.selectedCommitFile = rows[0].file
		m.diffView.SetYOffset(0)
	}
	m = m.withListScrolled().withDiffContent()
	if filter == nil || len(m.commits) < m.logLimit {
		return m, m.loadSelectedCommitDiff()
	}
	m.logLimit = wholeHistory
	return m, tea.Batch(m.loadSelectedCommitDiff(), m.reloadLog())
}

// A row of the log or stash pane: commit indexes the commits or the stashes, and file the sections of its commitDiff,
// or is commitRow for the commit or stash itself.
type treeRow struct {
	commit int
	file   int
}

func (m Model) visibleLogRows() []treeRow {
	rows := []treeRow{}
	for index, commit := range m.commits {
		if !m.logFilter.matches(commit) {
			continue
		}
		rows = append(rows, treeRow{commit: index, file: commitRow})
		if !m.expanded[commit.Hash] {
			continue
		}
		for file := range m.commitDiffs[commit.Hash].sections {
			rows = append(rows, treeRow{commit: index, file: file})
		}
	}
	return rows
}

// -1 when the filter hides the selection.
func (m Model) selectedLogRow(rows []treeRow) int {
	return slices.Index(rows, treeRow{commit: m.selectedCommit, file: m.selectedCommitFile})
}

func (m Model) clickList(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	for _, view := range listViews {
		if mouse.X < m.listOuterWidth() && view != m.view && mouse.Y == m.foldedPaneY(view) {
			return m.openView(view)
		}
	}
	index, hitRow := m.listIndexAt(mouse)
	switch {
	case !hitRow:
		return m, nil
	case m.view == viewLog:
		return m.selectLogRow(index)
	case m.view == viewStashes:
		return m.selectStashRow(index)
	}
	return m.selectFile(index)
}

func (m Model) rightClickList(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	index, hitRow := m.listIndexAt(mouse)
	if m.view != viewLog || !hitRow {
		return m, nil
	}
	selected, cmd := m.selectLogRow(index)
	return selected.openAmendPopup(), cmd
}

// listIndexAt returns the index of the changed file, log row or stash row under the mouse in the open pane.
func (m Model) listIndexAt(mouse tea.Mouse) (int, bool) {
	// Each folded pane above the open one, plus its top border, pushes its rows down a line.
	row := mouse.Y - headerHeight - 1 - slices.Index(listViews, m.view)
	if mouse.X >= m.listOuterWidth() || row < 0 || row >= m.listInnerHeight() {
		return 0, false
	}
	switch m.view {
	case viewLog:
		return m.logOffset + row, m.logOffset+row < len(m.visibleLogRows())
	case viewStashes:
		return m.stashesOffset + row, m.stashesOffset+row < len(m.visibleStashRows())
	}
	return m.changesOffset + row, m.changesOffset+row < len(m.status.Files)
}

func (m Model) scrollWheel(mouse tea.Mouse) (tea.Model, tea.Cmd) {
	overList := mouse.X < m.listOuterWidth()
	switch {
	case overList && mouse.Button == tea.MouseWheelDown:
		return m.moveSelection(1)
	case overList && mouse.Button == tea.MouseWheelUp:
		return m.moveSelection(-1)
	case mouse.Button == tea.MouseWheelDown:
		m.diffView.ScrollDown(wheelScrollLines)
	case mouse.Button == tea.MouseWheelUp:
		m.diffView.ScrollUp(wheelScrollLines)
	}
	return m, nil
}

func (m Model) loadSelectedDiff() tea.Cmd {
	if len(m.status.Files) == 0 {
		return nil
	}
	return fileDiffRequest{repository: m.repository, status: m.status, file: m.status.Files[m.selectedChange],
		contextLines: m.contextLines()}.load
}

func (m Model) loadSelectedCommitDiff() tea.Cmd {
	hash := m.selectedCommitHash()
	loadedDiff, found := m.commitDiffs[hash]
	if m.view != viewLog || hash == "" || (found && loadedDiff.contextLines == m.contextLines()) {
		return nil
	}
	return commitDiffRequest{repository: m.repository, hash: hash, contextLines: m.contextLines()}.load
}

func (m Model) contextLines() int {
	if m.wholeFile {
		return wholeFileContext
	}
	return hunkContext
}

func (m Model) selectedCommitHash() string {
	if len(m.commits) == 0 {
		return ""
	}
	return m.commits[m.selectedCommit].Hash
}

// treeSelection is the commit or stash selected in the log or stash pane, its diff once loaded, and its file row.
type treeSelection struct {
	commit   gitrepo.Commit
	sections []diff.FileSection
	loaded   bool
	file     int
}

// false outside the log and stash panes, and while the open one is empty.
func (m Model) selectedTree() (treeSelection, bool) {
	var commit gitrepo.Commit
	var file int
	switch {
	case m.view == viewLog && len(m.commits) > 0:
		commit = m.commits[m.selectedCommit]
		file = m.selectedCommitFile
	case m.view == viewStashes && len(m.stashes) > 0:
		commit = m.stashes[m.selectedStash].Commit
		file = m.selectedStashFile
	default:
		return treeSelection{}, false
	}
	loadedDiff, loaded := m.commitDiffs[commit.Hash]
	return treeSelection{commit: commit, sections: loadedDiff.sections, loaded: loaded, file: file}, true
}

func (m Model) withLayout() Model {
	return m.withPaneSizes().withDiffContent().withListScrolled()
}

func (m Model) withPaneSizes() Model {
	m.diffView.SetWidth(m.diffInnerWidth())
	m.diffView.SetHeight(m.paneInnerHeight())
	m.help.SetWidth(m.width)
	m.summaryBox.SetWidth(m.fieldInnerWidth())
	m.searchInput.SetWidth(max(m.width/2, 0))
	m.overviewQuery.SetWidth(max(m.width/2, 0))
	m.descriptionBox.SetWidth(m.fieldInnerWidth())
	m.descriptionBox.SetHeight(descriptionHeight)
	return m
}

func (m Model) withDiffContent() Model {
	m.diffView.SetContentLines(lineTexts(m.diffLines()))
	return m
}

func (m Model) withDiffKeptInPlace(previous []renderedLine) Model {
	offset := m.diffView.YOffset()
	lines := m.diffLines()
	m.diffView.SetContentLines(lineTexts(lines))
	m.diffView.SetYOffset(keptOffset(previous, lines, offset))
	return m
}

// viewport keeps its maximum offset unexported, so this reads it off a copy scrolled to the bottom.
func maxOffset(diffView viewport.Model) int {
	bottom := diffView
	bottom.GotoBottom()
	return bottom.YOffset()
}

func (m Model) diffLines() []renderedLine {
	width := m.diffInnerWidth()
	tree, inTree := m.selectedTree()
	switch {
	case inTree && tree.loaded && tree.file != commitRow:
		return renderFileDiff(tree.sections[tree.file].FileDiff, m.changeLayout(), width)
	case inTree && tree.loaded:
		return renderCommit(tree.commit, tree.sections, m.changeLayout(), width)
	case m.view == viewChanges && m.diffPath != "":
		return renderFileDiff(m.fileDiff, m.changeLayout(), width)
	default:
		return []renderedLine{}
	}
}

func (m Model) changeLayout() diffLayout {
	if m.unified {
		return renderUnified
	}
	return renderSideBySide
}

func (m Model) withListScrolled() Model {
	m.logOffset = scrolledOffset(m.logOffset, max(m.selectedLogRow(m.visibleLogRows()), 0), m.listInnerHeight())
	m.changesOffset = scrolledOffset(m.changesOffset, m.selectedChange, m.listInnerHeight())
	m.overview = m.overview.scrolled(m.overviewTableInnerHeight())
	m.branches.selectableList = m.branches.scrolled(m.paneInnerHeight())
	m.workTreeList = m.workTreeList.scrolled(m.paneInnerHeight())
	m.stashesOffset = scrolledOffset(m.stashesOffset, max(m.selectedStashRow(m.visibleStashRows()), 0),
		m.listInnerHeight())
	return m
}

func scrolledOffset(offset int, selected int, visibleRows int) int {
	switch {
	case selected < offset:
		return selected
	case visibleRows > 0 && selected >= offset+visibleRows:
		return selected - visibleRows + 1
	default:
		return offset
	}
}

func (m Model) listOuterWidth() int {
	if m.fullscreenDiff {
		return 0
	}
	return max(m.width*listPercent/100, minimumListWidth)
}

func (m Model) logTitle() string {
	if m.logFilter != nil {
		return "log /" + sanitizeText(m.searchInput.Value())
	}
	return "log"
}

func (m Model) diffInnerWidth() int {
	return max(m.width-m.listOuterWidth()-2, 0)
}

func (m Model) columnHeight() int {
	return max(m.height-headerHeight-footerHeight, 0)
}

func (m Model) paneInnerHeight() int {
	return max(m.columnHeight()-2, 0)
}

// Leaves out the open pane's two borders and each folded pane's line.
func (m Model) listInnerHeight() int {
	return max(m.columnHeight()-2-(len(listViews)-1), 0)
}

// The panes before the open one fold at the top of the column and the rest at the bottom.
func (m Model) foldedPaneY(view viewKind) int {
	position := slices.Index(listViews, view)
	if position < slices.Index(listViews, m.view) {
		return headerHeight + position
	}
	return headerHeight + m.columnHeight() - (len(listViews) - position)
}

func (m Model) popupInnerWidth() int {
	return max(min(m.width-4, maximumPopupWidth)-4, 0)
}

func (m Model) fieldInnerWidth() int {
	return max(m.popupInnerWidth()-2, 0)
}

func (m Model) View() tea.View {
	var screen string
	switch {
	case m.width == 0:
		screen = ""
	case m.popup.kind == commitPopup:
		screen = m.overlayPopup(m.renderScreen(), m.renderCommitPopup())
	case m.popup.kind == rewordPopup:
		screen = m.overlayPopup(m.renderScreen(), m.renderRewordPopup())
	case m.popup.kind == confirmPopup:
		screen = m.overlayPopup(m.renderScreen(), m.renderConfirmPopup())
	case m.popup.kind == keyListPopup:
		screen = m.overlayPopup(m.renderScreen(), m.renderKeyListPopup())
	case m.popup.kind == newBranchPopup:
		screen = m.overlayPopup(m.renderScreen(), m.renderNewBranchPopup())
	default:
		screen = m.renderScreen()
	}
	if m.width > 0 && m.errorPopup.open {
		screen = m.overlayPopup(screen, m.renderErrorPopup())
	}
	view := tea.NewView(screen)
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.ReportFocus = true
	if m.repository.Dir == "" {
		view.WindowTitle = appName
	} else {
		view.WindowTitle = appName + ": " + sanitizeText(filepath.Base(m.repository.Dir))
	}
	return view
}

func (m Model) renderScreen() string {
	return lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(), m.renderColumns(), m.renderFooter())
}

func (m Model) renderColumns() string {
	switch {
	case m.mode == modeOverview:
		return m.renderOverview()
	case m.mode == modeBranches:
		return renderListPane("branches", m.branches.selectableList, m.branchCells, "no branches yet", m.width-2,
			m.paneInnerHeight())
	case m.mode == modeWorkTrees:
		return renderListPane("work trees", m.workTreeList, m.workTreeCells, "no work trees", m.width-2,
			m.paneInnerHeight())
	case m.fullscreenDiff:
		return m.renderDiffPane()
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, m.renderLists(), m.renderDiffPane())
}

func headName(branch string) string {
	if branch == "" {
		return "detached HEAD"
	}
	return sanitizeText(branch)
}

func (m Model) renderHeader() string {
	switch {
	case m.rejection != "":
		return fitToWidth(" "+errorStyle.Render("refused the focused pane's directory"), m.width)
	case m.repository.Dir == "":
		return fitToWidth(" "+mutedStyle.Render("waiting for a repository"), m.width)
	}
	// Empty until the first status arrives with the work tree list.
	shape := []string{}
	location := filepath.Base(m.repository.Dir)
	if len(m.workTrees) > 0 {
		var branches string
		if m.remoteBranchCount > 0 {
			branches = pluralize(m.branchCount, "branch") + " (" + strconv.Itoa(m.remoteBranchCount) + " remote)"
		} else {
			branches = pluralize(m.branchCount, "branch")
		}
		shape = append(shape, branches, pluralize(len(m.workTrees), "work tree"))
		mainWorkTree := m.workTrees[0].Path
		if mainWorkTree != m.repository.Dir {
			location = path.Base(mainWorkTree) + "/" + location
		}
	}
	left := " " + repositoryStyle.Render(folderGlyph+" "+sanitizeText(location)) +
		"  " + branchStyle.Render(branchGlyph+" "+headName(m.status.Branch)) + " " + renderAheadBehind(m.status.Tracking) +
		"  " + mutedStyle.Render(strings.Join(shape, " · "))
	if m.waitingFocus != nil && m.waitingFocus.rejection != nil {
		left += "   " + warningStyle.Render("next focus: refused")
	} else if m.waitingFocus != nil && len(m.waitingFocus.focus.Repositories) > 0 {
		next := m.waitingFocus.focus.Repositories[0]
		left += "   " + warningStyle.Render("next focus: "+sanitizeText(filepath.Base(next.Dir)))
	}
	return fitToWidth(left, m.width)
}

func renderAheadBehind(tracking gitrepo.Tracking) string {
	counts := []string{}
	if tracking.Ahead > 0 {
		counts = append(counts, aheadStyle.Render("↑"+strconv.Itoa(tracking.Ahead)))
	}
	if tracking.Behind > 0 {
		counts = append(counts, behindStyle.Render("↓"+strconv.Itoa(tracking.Behind)))
	}
	return strings.Join(counts, " ")
}

func (m Model) renderLists() string {
	innerWidth := m.listOuterWidth() - 2
	stashesLabel := positionLabel(m.selectedStash+1, len(m.stashes))
	switch m.view {
	case viewLog:
		return lipgloss.JoinVertical(lipgloss.Left,
			renderFoldedPane("changes", m.changesLabel(), innerWidth),
			renderPane(m.logTitle(), "", m.logLabel(), m.renderLogRows(innerWidth), innerWidth, m.listInnerHeight()),
			renderFoldedPane("stashes", stashesLabel, innerWidth))
	case viewStashes:
		return lipgloss.JoinVertical(lipgloss.Left,
			renderFoldedPane("changes", m.changesLabel(), innerWidth),
			renderFoldedPane(m.logTitle(), m.logLabel(), innerWidth),
			renderPane("stashes", "", stashesLabel, m.renderStashRows(innerWidth), innerWidth, m.listInnerHeight()))
	}
	var lineCounts string
	if m.stagedFileCount() > 0 {
		lineCounts = renderLineCounts(m.stagedLineCounts)
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		renderPane("changes", lineCounts, m.changesLabel(), m.fileRows(innerWidth), innerWidth, m.listInnerHeight()),
		renderFoldedPane(m.logTitle(), m.logLabel(), innerWidth),
		renderFoldedPane("stashes", stashesLabel, innerWidth))
}

func (m Model) fileRows(innerWidth int) []string {
	if len(m.status.Files) == 0 && m.repository.Dir != "" {
		return []string{mutedStyle.Render("working tree clean")}
	}
	window := listWindow{offset: m.changesOffset, selected: m.selectedChange, height: m.listInnerHeight()}
	return window.render(len(m.status.Files), innerWidth, func(index int) string {
		return renderFileRow(m.status.Files[index])
	})
}

func (m Model) renderLogRows(innerWidth int) []string {
	rows := m.visibleLogRows()
	switch {
	case m.repository.Dir != "" && !m.status.HasCommits:
		return []string{mutedStyle.Render("no commits yet")}
	case len(rows) == 0 && m.logFilter != nil:
		return []string{mutedStyle.Render("no commit matches")}
	}
	var graph []graphRow
	// Blank while a search hides commits, since the lines between the shown ones would be wrong.
	if m.logFilter != nil {
		graph = make([]graphRow, len(m.commits))
	} else {
		graph = m.graph
	}
	path := pathThrough(m.graph, m.selectedCommit)
	window := listWindow{offset: m.logOffset, selected: m.selectedLogRow(rows), height: m.listInnerHeight()}
	return window.render(len(rows), innerWidth, func(index int) string {
		return m.renderLogRow(rows[index], graph[rows[index].commit], path, innerWidth-1)
	})
}

func (m Model) renderLogRow(row treeRow, graph graphRow, path []bool, width int) string {
	commit := m.commits[row.commit]
	if row.file == commitRow {
		var expandMarker string
		if m.expanded[commit.Hash] {
			expandMarker = "▾ "
		} else {
			expandMarker = "▸ "
		}
		prefix := renderGraphCells(graph.commit, path) + mutedStyle.Render(expandMarker)
		return prefix + renderCommitRow(commit, m.logFilter, m.logLoadedAt, width-ansi.StringWidth(prefix))
	}
	files := m.commitDiffs[commit.Hash].sections
	below := renderGraphCells(graph.below, path)
	return below + renderTreeFileRow(files[row.file], row.file == len(files)-1, width-ansi.StringWidth(below))
}

// A partly staged file counts in both.
func (m Model) changesLabel() string {
	if len(m.status.Files) == 0 {
		return ""
	}
	unstaged := countFiles(m.status.Files, gitrepo.FileStatus.HasUnstagedChanges)
	return strconv.Itoa(m.stagedFileCount()) + " staged · " + strconv.Itoa(unstaged) + " unstaged"
}

func (m Model) stagedFileCount() int {
	return countFiles(m.status.Files, gitrepo.FileStatus.HasStagedChanges)
}

func countFiles(files []gitrepo.FileStatus, has func(gitrepo.FileStatus) bool) int {
	count := 0
	for _, file := range files {
		if has(file) {
			count++
		}
	}
	return count
}

func (m Model) logLabel() string {
	matching := 0
	position := 0
	for index, commit := range m.commits {
		if !m.logFilter.matches(commit) {
			continue
		}
		matching++
		if index == m.selectedCommit {
			position = matching
		}
	}
	return positionLabel(position, matching)
}

func renderFileRow(file gitrepo.FileStatus) string {
	path := sanitizeText(file.Path)
	if file.IsUntracked() {
		return untrackedStyle.Render("??") + " " + path
	}
	return stagedMarkStyle.Render(string(file.IndexStatus)) + unstagedMarkStyle.Render(string(file.WorktreeStatus)) +
		" " + path
}

func shortAge(elapsed time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case elapsed < time.Minute:
		return "now"
	case elapsed < time.Hour:
		return strconv.Itoa(int(elapsed/time.Minute)) + "m"
	case elapsed < day:
		return strconv.Itoa(int(elapsed/time.Hour)) + "h"
	case elapsed < 14*day:
		return strconv.Itoa(int(elapsed/day)) + "d"
	case elapsed < 60*day:
		return strconv.Itoa(int(elapsed/(7*day))) + "w"
	case elapsed < 365*day:
		return strconv.Itoa(int(elapsed/(30*day))) + "mo"
	default:
		return strconv.Itoa(int(elapsed/(365*day))) + "y"
	}
}

func renderCommitRow(commit gitrepo.Commit, search searchTerms, loadedAt time.Time, width int) string {
	age := shortAge(loadedAt.Sub(commit.AuthoredAt))
	summaryWidth := max(width-len(age)-1, 0)
	summary := search.highlight(commit.ShortHash, hashStyle) + " "
	if len(commit.Refs) > 0 {
		refs := search.highlight(strings.Join(commit.Refs, ", "), refStyle)
		summary += refStyle.Render("(") + refs + refStyle.Render(")") + " "
	}
	summary += search.highlight(commit.Summary, textStyle)
	return fitToWidth(fitToWidth(summary, summaryWidth)+" "+mutedStyle.Render(age), width)
}

func (m Model) renderDiffPane() string {
	width := m.diffInnerWidth()
	height := m.paneInnerHeight()
	tree, inTree := m.selectedTree()
	switch {
	case m.rejection != "":
		reason := errorStyle.Render(lipgloss.Wrap(m.rejection, width, ""))
		return renderPane("refused", "", "", strings.Split(reason, "\n"), width, height)
	case inTree:
		var lineCounts string
		switch {
		case tree.loaded && tree.file != commitRow:
			lineCounts = renderLineCounts(diff.CountLines(tree.sections[tree.file].FileDiff))
		case tree.loaded:
			total := diff.LineCounts{}
			for _, section := range tree.sections {
				counts := diff.CountLines(section.FileDiff)
				total.Added += counts.Added
				total.Removed += counts.Removed
			}
			lineCounts = renderLineCounts(total)
		}
		return renderPane(m.commitPaneTitle(), lineCounts, scrollLabel(m.diffView), strings.Split(m.diffView.View(), "\n"),
			width, height)
	case m.view == viewChanges && len(m.status.Files) > 0:
		var lineCounts string
		if m.diffPath != "" {
			lineCounts = renderLineCounts(diff.CountLines(m.fileDiff))
		}
		return renderPane(sanitizeText(m.diffPath), lineCounts, scrollLabel(m.diffView), strings.Split(m.diffView.View(), "\n"),
			width, height)
	default:
		return renderPane("diff", "", "", []string{}, width, height)
	}
}

func (m Model) commitPaneTitle() string {
	tree, _ := m.selectedTree()
	if tree.loaded && tree.file != commitRow {
		return sanitizeText(tree.commit.ShortHash + " " + tree.sections[tree.file].Path)
	}
	return sanitizeText(tree.commit.ShortHash + " " + tree.commit.Summary)
}

func scrollLabel(diffView viewport.Model) string {
	if diffView.TotalLineCount() <= diffView.Height() {
		return ""
	}
	return strconv.Itoa(int(diffView.ScrollPercent()*100)) + "%"
}

func (m Model) renderFooter() string {
	failure, offersFullError := m.fullFailure()
	switch {
	case offersFullError:
		fullError := m.help.ShortHelpView([]key.Binding{fullErrorKey}) + " "
		errorWidth := max(m.width-lipgloss.Width(fullError)-1, 0)
		return fitToWidth(" "+errorStyle.Render("✗ "+sanitizeSingleLine(failure.footerLine())), errorWidth) + " " +
			fullError
	case m.footer.text != "" && m.footer.isError:
		return fitToWidth(errorStyle.Render("✗ "+sanitizeSingleLine(m.footer.text)), m.width)
	case m.footer.text != "":
		return fitToWidth(successStyle.Render("✓ "+sanitizeSingleLine(m.footer.text)), m.width)
	case m.typingOverviewQuery():
		return spaceBetween(" "+m.overviewQuery.View(), m.help.ShortHelpView(filterHelp)+" ", m.width)
	case m.mode == modeOverview && m.hidingRowsWithNoWork:
		return m.renderHelpLine(overviewHidingHelp)
	case m.mode == modeOverview:
		return m.renderHelpLine(overviewHelp)
	case m.mode == modeBranches:
		return m.renderHelpLine(branchesHelp)
	case m.mode == modeWorkTrees:
		return m.renderHelpLine(workTreesHelp)
	case m.mode == modeSearching && m.searchError != "":
		return fitToWidth(" "+m.searchInput.View()+"  "+errorStyle.Render(m.searchError), m.width)
	case m.mode == modeSearching:
		return spaceBetween(" "+m.searchInput.View(), m.help.ShortHelpView(searchHelp)+" ", m.width)
	case m.view == viewLog:
		return m.renderHelpLine(logHelp)
	case m.view == viewStashes:
		return m.renderHelpLine(stashHelp)
	default:
		return m.renderHelpLine(changesHelp)
	}
}

func (m Model) renderHelpLine(bindings []key.Binding) string {
	return spaceBetween(" "+m.help.ShortHelpView(bindings), mutedStyle.Render(appName)+" ", m.width)
}

func (m Model) overlayPopup(screen string, popup string) string {
	x := max((m.width-lipgloss.Width(popup))/2, 0)
	y := max((m.height-lipgloss.Height(popup))/2, 0)
	return lipgloss.NewCompositor(lipgloss.NewLayer(screen), lipgloss.NewLayer(popup).X(x).Y(y).Z(1)).Render()
}

func (m Model) renderCommitPopup() string {
	title := titleStyle.Render("commit to " + headName(m.status.Branch))
	return m.renderPopup(append([]string{title}, m.messageFields()...), "committing...", commitHelp)
}

func (m Model) renderRewordPopup() string {
	return m.renderPopup(slices.Concat(m.popup.rewording.lines, m.messageFields()), "rewording...", rewordHelp)
}

func (m Model) messageFields() []string {
	return []string{
		renderField(m.summaryBox.View(), !m.editingDescription, m.fieldInnerWidth(), m.summaryBox.Height()),
		renderField(m.descriptionBox.View(), m.editingDescription, m.fieldInnerWidth(), descriptionHeight),
	}
}

func (m Model) renderConfirmPopup() string {
	confirmation := m.popup.confirmation
	return m.renderPopup(confirmation.lines, confirmation.runningText,
		[]key.Binding{confirmation.confirmKey, cancelKey})
}

func (m Model) renderKeyListPopup() string {
	var listKeys []key.Binding
	switch m.view {
	case viewLog:
		listKeys = logKeys
	case viewStashes:
		listKeys = stashKeys
	default:
		listKeys = changesKeys
	}
	columns := m.help.FullHelpView([][]key.Binding{listKeys, diffKeys, reviewKeys})
	return m.renderPopup(append([]string{titleStyle.Render("keys"), ""}, strings.Split(columns, "\n")...), "",
		keyListHelp)
}

func (m Model) renderPopup(lines []string, runningText string, bindings []key.Binding) string {
	width := m.popupInnerWidth()
	var status string
	switch {
	case m.popup.running:
		status = mutedStyle.Render(runningText)
	case m.popup.err != "":
		wrapped := strings.Split(lipgloss.Wrap(m.popup.err, width, ""), "\n")
		status = errorStyle.Render(strings.Join(wrapped[:min(len(wrapped), maximumErrorLines)], "\n"))
	default:
		status = m.help.ShortHelpView(bindings)
	}
	return popupStyle.Width(width + 4).Render(strings.Join(lines, "\n") + "\n\n" + status)
}

func pluralize(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	if strings.HasSuffix(noun, "ch") {
		return strconv.Itoa(count) + " " + noun + "es"
	}
	return strconv.Itoa(count) + " " + noun + "s"
}

func renderField(view string, focused bool, innerWidth int, innerHeight int) string {
	body := strings.Join(fitLines(strings.Split(view, "\n"), innerWidth, innerHeight), "\n")
	if focused {
		return focusedFieldStyle.Render(body)
	}
	return fieldStyle.Render(body)
}
