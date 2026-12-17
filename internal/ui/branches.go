package ui

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

// A row holds either a local branch or, with branch left empty, a remoteBranch no local branch shares a name with.
// mergedIntoDefault stays false for the default branch itself and for a branch checked out in another work tree, whose
// uncommitted changes the check cannot see.
type branchRow struct {
	branch            gitrepo.Branch
	remoteBranch      gitrepo.RemoteBranch
	mergedIntoDefault bool
}

// defaultBranch is origin's, as DefaultBranch names it, and zero when origin/HEAD is unset.
type branchList struct {
	selectableList[branchRow]
	defaultBranch gitrepo.RemoteBranch
}

type branchesMsg struct {
	dir           string
	rows          []branchRow
	defaultBranch gitrepo.RemoteBranch
}

type branchesFailureMsg struct {
	dir string
	err error
}

type branchSwitchMsg struct {
	dir    string
	branch string
}

type branchesFetchedMsg struct {
	dir string
}

func (r repositoryRequest) loadBranches() tea.Msg {
	ctx := context.Background()
	dir := r.repository.Dir
	remotes, err := r.repository.Remotes(ctx)
	if err != nil {
		return branchesFailureMsg{dir: dir, err: err}
	}
	branches, remoteBranches, err := r.repository.BranchesAndRemoteBranches(ctx, remotes)
	if err != nil {
		return branchesFailureMsg{dir: dir, err: err}
	}
	defaultBranch, err := r.repository.DefaultBranch(ctx)
	if err != nil {
		return branchesFailureMsg{dir: dir, err: err}
	}
	rows := make([]branchRow, len(branches))
	errs := make([]error, len(branches))
	var group sync.WaitGroup
	for index, branch := range branches {
		rows[index] = branchRow{branch: branch}
		if defaultBranch.Ref == "" || branch.Name == defaultBranch.Name || branch.OtherWorkTree != "" {
			continue
		}
		group.Go(func() {
			rows[index].mergedIntoDefault, errs[index] = r.repository.MergedInto(ctx, "refs/heads/"+branch.Name,
				defaultBranch.Ref)
		})
	}
	group.Wait()
	if err := errors.Join(errs...); err != nil {
		return branchesFailureMsg{dir: dir, err: err}
	}
	for _, remoteBranch := range remoteOnlyBranches(branches, remoteBranches) {
		rows = append(rows, branchRow{remoteBranch: remoteBranch})
	}
	return branchesMsg{dir: dir, rows: rows, defaultBranch: defaultBranch}
}

// remoteOnlyBranches drops each remote branch a local branch of the same name shadows, the ones the list hides.
func remoteOnlyBranches(branches []gitrepo.Branch, remoteBranches []gitrepo.RemoteBranch) []gitrepo.RemoteBranch {
	return slices.DeleteFunc(slices.Clone(remoteBranches), func(remoteBranch gitrepo.RemoteBranch) bool {
		return slices.ContainsFunc(branches, func(branch gitrepo.Branch) bool { return branch.Name == remoteBranch.Name })
	})
}

func (r repositoryRequest) fetchBranches() tea.Msg {
	if err := r.repository.Fetch(context.Background()); err != nil {
		return actionFailureMsg{title: "Fetch failed", dir: r.repository.Dir, err: err}
	}
	return branchesFetchedMsg{dir: r.repository.Dir}
}

type branchRequest struct {
	repository gitrepo.Repository
	branch     string
}

func (r branchRequest) switchTo() tea.Msg {
	if err := r.repository.Switch(context.Background(), r.branch); err != nil {
		return actionFailureMsg{title: "Switch failed", dir: r.repository.Dir, err: err}
	}
	return branchSwitchMsg{dir: r.repository.Dir, branch: r.branch}
}

type remoteBranchRequest struct {
	repository   gitrepo.Repository
	remoteBranch gitrepo.RemoteBranch
}

func (r remoteBranchRequest) switchTo() tea.Msg {
	if err := r.repository.SwitchTracking(context.Background(), r.remoteBranch.Ref); err != nil {
		return actionFailureMsg{title: "Switch failed", dir: r.repository.Dir, err: err}
	}
	return branchSwitchMsg{dir: r.repository.Dir, branch: r.remoteBranch.Name}
}

type newBranchRequest struct {
	repository gitrepo.Repository
	branch     string
	start      string
}

func (r newBranchRequest) create() tea.Msg {
	if err := r.repository.CreateBranch(context.Background(), r.branch, r.start); err != nil {
		return popupFailureMsg{title: "Create branch failed", dir: r.repository.Dir, err: err}
	}
	return branchSwitchMsg{dir: r.repository.Dir, branch: r.branch}
}

func (r branchRequest) delete() tea.Msg {
	err := r.repository.DeleteBranch(context.Background(), r.branch)
	return popupResult("Delete branch failed", r.repository.Dir, err, "deleted "+r.branch)
}

func (m Model) openBranches() (tea.Model, tea.Cmd) {
	if m.repository.Dir == "" {
		return m, nil
	}
	m.mode = modeBranches
	m.branches = branchList{selectableList: selectableList[branchRow]{rows: []branchRow{}}}
	return m, m.reloadBranches()
}

func (m Model) reloadBranches() tea.Cmd {
	if m.mode != modeBranches {
		return nil
	}
	return repositoryRequest{repository: m.repository}.loadBranches
}

// The first load selects the current branch, and a reload after a delete keeps the selection where it was.
func (m Model) withBranchesLoaded(msg branchesMsg) Model {
	var selected int
	if m.branches.loaded {
		selected = m.branches.selected
	} else {
		selected = slices.IndexFunc(msg.rows, func(row branchRow) bool { return row.branch.Current })
	}
	loadedBranches := selectableList[branchRow]{loaded: true, rows: msg.rows, selected: 0, offset: m.branches.offset}
	m.branches = branchList{selectableList: loadedBranches.withSelected(selected), defaultBranch: msg.defaultBranch}
	return m.withListScrolled()
}

func (m Model) updateBranches(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.footer = footer{}
	switch {
	case key.Matches(msg, quitKey):
		return m, tea.Quit
	case key.Matches(msg, closeBranchesKey):
		m.mode = modeBrowsing
		return m, nil
	case key.Matches(msg, downKey):
		m.branches.selectableList = m.branches.withSelected(m.branches.selected + 1).scrolled(m.paneInnerHeight())
		return m, nil
	case key.Matches(msg, upKey):
		m.branches.selectableList = m.branches.withSelected(m.branches.selected - 1).scrolled(m.paneInnerHeight())
		return m, nil
	case key.Matches(msg, switchBranchKey):
		return m.switchToSelectedBranch()
	case key.Matches(msg, deleteBranchKey):
		return m.openDeleteBranchPopup(), nil
	case key.Matches(msg, newBranchKey):
		return m.openNewBranchPopup()
	case key.Matches(msg, fetchBranchesKey):
		return m.withFooterNotice("fetching..."), repositoryRequest{repository: m.repository}.fetchBranches
	}
	return m, nil
}

// git switch carries uncommitted changes along when they do not conflict, which would mix them into another branch.
func (m Model) switchToSelectedBranch() (tea.Model, tea.Cmd) {
	row, hasRows := m.branches.selectedRow()
	if !hasRows {
		return m, nil
	}
	branch := row.branch
	switch {
	case branch.Current:
		m.mode = modeBrowsing
		return m, nil
	case branch.OtherWorkTree != "":
		openRepository := m.openRepository
		return m, func() tea.Msg {
			repository, err := openRepository(context.Background(), branch.OtherWorkTree)
			if err != nil {
				return actionFailureMsg{title: "Open failed", dir: branch.OtherWorkTree, err: err}
			}
			return workTreeOpenedMsg{repository: repository}
		}
	case len(m.status.Files) > 0:
		return m.withFooterError("the work tree has uncommitted changes, so perusal does not switch branches"), nil
	case row.remoteBranch.Ref != "":
		return m, remoteBranchRequest{repository: m.repository, remoteBranch: row.remoteBranch}.switchTo
	}
	return m, branchRequest{repository: m.repository, branch: branch.Name}.switchTo
}

func (m Model) openDeleteBranchPopup() Model {
	row, hasRows := m.branches.selectedRow()
	if !hasRows {
		return m
	}
	name := row.branch.Name
	switch {
	case row.remoteBranch.Ref != "":
		return m.withFooterError(row.remoteBranch.Ref + " is a remote branch, which perusal never deletes")
	case row.branch.Current:
		return m.withFooterError(name + " is checked out, so it cannot be deleted")
	case row.branch.OtherWorkTree != "":
		return m.withFooterError(name + " is checked out in " + row.branch.OtherWorkTree + ", so it cannot be deleted")
	case m.branches.defaultBranch.Ref == "":
		return m.withFooterError("origin's default branch is unknown, so perusal cannot rule out that " + name +
			" is it")
	case row.branch.Name == m.branches.defaultBranch.Name:
		return m.withFooterError(name + " is the default branch, which perusal never deletes")
	}
	var mergedLine string
	if row.mergedIntoDefault {
		mergedLine = textStyle.Render(sanitizeText(m.branches.defaultBranch.Ref) + " has all its changes")
	} else {
		mergedLine = warningStyle.Render(sanitizeText(m.branches.defaultBranch.Ref) + " lacks some of its changes")
	}
	return m.withConfirmation(m.repository.Dir, confirmation{
		lines:       []string{titleStyle.Render("delete " + sanitizeText(row.branch.Name)), mergedLine},
		confirmKey:  confirmDeleteKey,
		run:         branchRequest{repository: m.repository, branch: row.branch.Name}.delete,
		runningText: "deleting...",
	})
}

// A new branch starts at origin's default branch and takes the uncommitted changes along, unlike a switch.
func (m Model) openNewBranchPopup() (tea.Model, tea.Cmd) {
	if m.branches.defaultBranch.Ref == "" {
		return m.withFooterError("origin's default branch is unknown, so perusal has no start for a new branch"), nil
	}
	m.popup = popupState{kind: newBranchPopup, dir: m.repository.Dir}
	m.branchNameInput.Reset()
	return m, m.branchNameInput.Focus()
}

func (m Model) updateNewBranchPopup(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.popup.running {
		return m, nil
	}
	switch {
	case key.Matches(msg, cancelKey):
		return m.withPopupClosed(), nil
	case key.Matches(msg, createBranchKey):
		name := strings.TrimSpace(m.branchNameInput.Value())
		if name == "" {
			m.popup.err = "the name is required"
			return m, nil
		}
		m.popup.running = true
		m.popup.err = ""
		return m, newBranchRequest{repository: m.repository, branch: name, start: m.branches.defaultBranch.Ref}.create
	}
	var cmd tea.Cmd
	m.branchNameInput, cmd = m.branchNameInput.Update(msg)
	return m, cmd
}

func (m Model) renderNewBranchPopup() string {
	lines := []string{
		titleStyle.Render("new branch from " + sanitizeText(m.branches.defaultBranch.Ref)),
		renderField(m.branchNameInput.View(), true, m.fieldInnerWidth(), 1),
	}
	if len(m.status.Files) > 0 {
		lines = append(lines, textStyle.Render("takes along "+pluralize(len(m.status.Files), "uncommitted file")))
	}
	return m.renderPopup(lines, "creating...", []key.Binding{createBranchKey, cancelKey})
}

func (m Model) branchCells(row branchRow) []string {
	if row.remoteBranch.Ref != "" {
		return []string{"", mutedStyle.Render(branchGlyph + " " + sanitizeText(row.remoteBranch.Ref)), "", "", ""}
	}
	var upstream string
	if row.branch.UpstreamGone {
		upstream = warningStyle.Render(sanitizeText(row.branch.Upstream) + " deleted")
	} else {
		upstream = mutedStyle.Render(sanitizeText(row.branch.Upstream))
	}
	var state string
	switch {
	case row.branch.OtherWorkTree != "":
		state = mutedStyle.Render("in work tree " + sanitizeText(path.Base(row.branch.OtherWorkTree)))
	// MergedInto sees only commits, so the current branch with uncommitted work is never shown merged.
	case row.mergedIntoDefault && (!row.branch.Current || len(m.status.Files) == 0):
		state = successStyle.Render("merged") + mutedStyle.Render(" into "+sanitizeText(m.branches.defaultBranch.Ref))
	}
	return []string{
		renderCurrentMark(row.branch.Current),
		branchStyle.Render(branchGlyph + " " + sanitizeText(row.branch.Name)),
		upstream,
		renderAheadBehind(row.branch.Tracking),
		state,
	}
}

func renderCurrentMark(current bool) string {
	if !current {
		return ""
	}
	return markStyle.Render("*")
}
