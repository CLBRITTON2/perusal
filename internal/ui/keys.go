package ui

import (
	"slices"

	"charm.land/bubbles/v2/key"
)

// A binding with no help text is the second half of a pair the first one documents, such as j/k.
var (
	downKey           = key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/k", "select"))
	upKey             = key.NewBinding(key.WithKeys("k", "up"))
	stageKey          = key.NewBinding(key.WithKeys("space"), key.WithHelp("space", "stage"))
	stageAllKey       = key.NewBinding(key.WithKeys("a"), key.WithHelp("a", "stage all"))
	discardKey        = key.NewBinding(key.WithKeys("x"), key.WithHelp("x/X", "discard"))
	discardAllKey     = key.NewBinding(key.WithKeys("X"))
	confirmDiscardKey = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "discard"))
	commitKey         = key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "commit"))
	pushKey           = key.NewBinding(key.WithKeys("P"), key.WithHelp("P", "push"))
	confirmPushKey    = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "push"))
	confirmForceKey   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "force push"))
	amendKey          = key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "amend"))
	confirmAmendKey   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "amend"))
	rewordKey         = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "reword"))
	switchViewKey     = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "next pane"))
	scrollDownKey     = key.NewBinding(key.WithKeys("ctrl+d", "pgdown"), key.WithHelp("^d/^u", "scroll"))
	scrollUpKey       = key.NewBinding(key.WithKeys("ctrl+u", "pgup"))
	fullscreenKey     = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "fullscreen"))
	wholeFileKey      = key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "whole file"))
	unifiedKey        = key.NewBinding(key.WithKeys("u"), key.WithHelp("u", "unified"))
	nextChangeKey     = key.NewBinding(key.WithKeys("n"), key.WithHelp("n/N", "next change"))
	previousChangeKey = key.NewBinding(key.WithKeys("N"))
	overviewKey       = key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "overview"))
	openRepositoryKey = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open"))
	pullKey           = key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "pull"))
	syncAllKey        = key.NewBinding(key.WithKeys("F"), key.WithHelp("F", "sync all"))
	rebaseKey         = key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "rebase"))
	cherryPickKey     = key.NewBinding(key.WithKeys("C"), key.WithHelp("C", "cherry-pick to main"))
	confirmPickKey    = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "cherry-pick"))
	refreshKey        = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "refresh"))
	sortByWorkKey     = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "sort by work"))
	hideNoWorkKey     = key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "hide no work"))
	showAllKey        = key.NewBinding(key.WithKeys("h"), key.WithHelp("h", "show all"))
	closeOverviewKey  = key.NewBinding(key.WithKeys("esc", "o"), key.WithHelp("esc", "close"))
	branchesKey       = key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "branches"))
	switchBranchKey   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "switch"))
	deleteBranchKey   = key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "delete"))
	deleteWorkTreeKey = key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "delete"))
	confirmDeleteKey  = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "delete"))
	newBranchKey      = key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "new"))
	createBranchKey   = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "create"))
	fetchBranchesKey  = key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "fetch"))
	closeBranchesKey  = key.NewBinding(key.WithKeys("esc", "b"), key.WithHelp("esc", "close"))
	workTreesKey      = key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "work trees"))
	closeWorkTreesKey = key.NewBinding(key.WithKeys("esc", "w"), key.WithHelp("esc", "close"))
	stashKey          = key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "stash"))
	stashesKey        = key.NewBinding(key.WithKeys("S"), key.WithHelp("S", "stashes"))
	popStashKey       = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "pop"))
	dropStashKey      = key.NewBinding(key.WithKeys("D"), key.WithHelp("D", "drop"))
	confirmDropKey    = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "drop"))
	quitKey           = key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "quit"))
	forceQuitKey      = key.NewBinding(key.WithKeys("ctrl+c"))
	nextFieldKey      = key.NewBinding(key.WithKeys("tab", "shift+tab"), key.WithHelp("tab", "next field"))
	submitKey         = key.NewBinding(key.WithKeys("ctrl+enter"), key.WithHelp("ctrl+enter", "commit"))
	submitRewordKey   = key.NewBinding(key.WithKeys("ctrl+enter"), key.WithHelp("ctrl+enter", "reword"))
	enterKey          = key.NewBinding(key.WithKeys("enter"))
	cancelKey         = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel"))
	expandKey         = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "expand"))
	searchKey         = key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search"))
	keepSearchKey     = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "keep"))
	clearSearchKey    = key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "clear"))
	keepFilterKey     = key.NewBinding(key.WithKeys("tab"), key.WithHelp("tab", "keep"))
	// Only on an empty query, where it has no character to delete.
	closeEmptySearchKey = key.NewBinding(key.WithKeys("backspace"))
	filterDownKey       = key.NewBinding(key.WithKeys("down"))
	filterUpKey         = key.NewBinding(key.WithKeys("up"))
	keyListKey          = key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "all keys"))
	closeKeyListKey     = key.NewBinding(key.WithKeys("esc", "?"), key.WithHelp("esc", "close"))
	lineDownKey         = key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/k", "line"))
	lineUpKey           = key.NewBinding(key.WithKeys("k", "up"))
	closeShowKey        = key.NewBinding(key.WithKeys("q", "esc"), key.WithHelp("q", "close"))
	fullNoteKey         = key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "full note"))
	// Not enter: this popup opens on its own, so a key already on its way must not confirm it.
	confirmCreateKey = key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "create"))

	fullErrorKey       = key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "full error"))
	closeErrorKey      = key.NewBinding(key.WithKeys("esc", "enter"), key.WithHelp("esc", "close"))
	scrollErrorDownKey = key.NewBinding(key.WithKeys("j", "down"), key.WithHelp("j/k", "scroll"))
	scrollErrorUpKey   = key.NewBinding(key.WithKeys("k", "up"))
)

var (
	changesKeys = []key.Binding{downKey, stageKey, stageAllKey, discardKey, stashKey}
	logKeys     = []key.Binding{downKey, expandKey, searchKey, amendKey, rewordKey}
	stashKeys   = []key.Binding{downKey, popStashKey, dropStashKey}
	diffKeys    = []key.Binding{scrollDownKey, nextChangeKey, fullscreenKey, wholeFileKey, unifiedKey}
	reviewKeys  = []key.Binding{commitKey, pushKey, switchViewKey, stashesKey, branchesKey, workTreesKey, overviewKey,
		quitKey}
	overviewKeys = []key.Binding{searchKey, openRepositoryKey, syncAllKey, pullKey, rebaseKey, pushKey, cherryPickKey,
		deleteWorkTreeKey, refreshKey, closeOverviewKey, quitKey}
	// Not every key fits one line, so the footer leaves the rest to the key list.
	reviewHelp   = []key.Binding{commitKey, pushKey, switchViewKey, keyListKey, quitKey}
	changesHelp  = slices.Concat(changesKeys, reviewHelp)
	logHelp      = slices.Concat(logKeys, reviewHelp)
	stashHelp    = slices.Concat(stashKeys, reviewHelp)
	overviewHelp = slices.Concat([]key.Binding{downKey, sortByWorkKey, hideNoWorkKey}, overviewKeys)

	overviewHidingHelp = slices.Concat([]key.Binding{downKey, sortByWorkKey, showAllKey}, overviewKeys)

	branchesHelp = []key.Binding{downKey, switchBranchKey, newBranchKey, deleteBranchKey, fetchBranchesKey,
		closeBranchesKey, quitKey}
	workTreesHelp = []key.Binding{downKey, openRepositoryKey, deleteWorkTreeKey, closeWorkTreesKey, quitKey}
	searchHelp    = []key.Binding{keepSearchKey, clearSearchKey}
	filterHelp    = []key.Binding{openRepositoryKey, keepFilterKey, clearSearchKey}
	commitHelp    = []key.Binding{nextFieldKey, submitKey, cancelKey}
	rewordHelp    = []key.Binding{nextFieldKey, submitRewordKey, cancelKey}
	keyListHelp   = []key.Binding{closeKeyListKey}
	showHelp      = []key.Binding{lineDownKey, scrollDownKey, nextChangeKey, unifiedKey, fullNoteKey, closeShowKey}
)
