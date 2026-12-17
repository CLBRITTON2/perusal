package ui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

// The title, the blank line under it, the blank line above the help and the help itself.
const errorPopupChromeHeight = 4

type errorReport struct {
	title string
	body  []string
	// place is empty when the failure spans several folders.
	place string
}

// errorPopup is drawn over every screen and popup, so the commit draft or new branch name under it survives.
type errorPopup struct {
	open   bool
	report errorReport
	offset int
}

// actionFailureMsg is a failure of a git run a key started, which opens the error popup. gitFailureMsg, a load's, stays
// on the footer.
type actionFailureMsg struct {
	title string
	dir   string
	err   error
}

// failureReport places the failure in the dir of its git command, or in dir when it has none.
func (m Model) failureReport(title string, dir string, err error) errorReport {
	var command *gitrepo.CommandError
	isGit := errors.As(err, &command)
	if isGit {
		dir = command.Dir
	}
	branch := m.branchAt(dir)
	return errorReport{title: title, body: failureBody(err, branch), place: failurePlace(dir, branch)}
}

func (m Model) branchAt(dir string) string {
	if dir != "" && samePath(dir, m.repository.Dir) {
		return m.status.Branch
	}
	for _, row := range m.overviewRows {
		repository, isRepository := row.(repositoryRow)
		if isRepository && samePath(dir, repository.Repository.Dir) {
			return repository.status.Branch
		}
	}
	return ""
}

func samePath(first string, second string) bool {
	return strings.EqualFold(filepath.Clean(filepath.FromSlash(first)), filepath.Clean(filepath.FromSlash(second)))
}

func failurePlace(dir string, branch string) string {
	switch {
	case dir == "":
		return ""
	case branch == "":
		return sanitizeText(filepath.Base(filepath.FromSlash(dir)))
	default:
		return sanitizeText(filepath.Base(filepath.FromSlash(dir)) + " · " + branch)
	}
}

var unreachablePhrases = []string{"could not read from remote repository", "could not resolve host", "unable to access",
	"connection refused", "connection timed out", "does not appear to be a git repository", "could not connect"}

// agentHostFailure is a failure on the agent host, in the agent's copy at place when it names one.
type agentHostFailure struct {
	place string
	err   error
}

func (f agentHostFailure) Error() string {
	return f.place + ": " + f.err.Error()
}

func (f agentHostFailure) Unwrap() error {
	return f.err
}

func failureBody(err error, branch string) []string {
	var command *gitrepo.CommandError
	isGit := errors.As(err, &command)
	text := strings.ToLower(err.Error())
	switch {
	case !isGit && slices.ContainsFunc(unreachablePhrases, containedIn(text)) && strings.Contains(text, "ssh "):
		return []string{unreachableMessage("the agent host")}
	case !isGit && slices.ContainsFunc(unreachablePhrases, containedIn(text)):
		return []string{unreachableMessage("the remote")}
	case !isGit:
		return []string{asSentence(innermostMessage(err))}
	}
	if message, isKnown := knownGitFailure(command, branch, errors.Is(err, gitrepo.ErrRebaseAborted)); isKnown {
		return []string{message}
	}
	return cleanGitMessage(command.Message)
}

func knownGitFailure(command *gitrepo.CommandError, branch string, rebaseAborted bool) (string, bool) {
	message := strings.ToLower(command.Message)
	says := func(phrases ...string) bool { return slices.ContainsFunc(phrases, containedIn(message)) }
	switch {
	case says("index.lock", "cannot lock ref", ".lock': file exists"):
		return "Another git command is running in this repository. Try again when it finishes.", true
	case rebaseAborted:
		return "The rebase hit a conflict and was undone. " + branchSubject(branch) + " is as it was.", true
	case says("would be overwritten by", "please commit your changes or stash them", "you have unstaged changes",
		"your index contains uncommitted changes"):
		return "You have uncommitted changes that this would overwrite. Commit or stash them first.", true
	case commandVerb(command.Args) == "push" && says("[rejected]") && says("fetch first", "non-fast-forward"):
		return "The remote has commits you don't have. Pull first, then push again.", true
	case says("not possible to fast-forward", "divergent branches"):
		return branchSubject(branch) + " and its upstream have both moved. Rebase or merge by hand.", true
	case says("authentication failed", "permission denied", "could not read username", "could not read password",
		"returned error: 403", "access denied"):
		return "Git could not sign in to " + remoteOf(command.Args) + ". Check your credentials.", true
	case says(unreachablePhrases...):
		return unreachableMessage(remoteOf(command.Args)), true
	}
	return "", false
}

func unreachableMessage(remote string) string {
	return "Could not reach " + remote + ". Check your network or the remote's address."
}

func containedIn(text string) func(string) bool {
	return func(phrase string) bool { return strings.Contains(text, phrase) }
}

// branchSubject keeps the branch name as git spells it, even at the start of a sentence.
func branchSubject(branch string) string {
	if branch == "" {
		return "The branch"
	}
	return branch
}

func commandVerb(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

func remoteOf(args []string) string {
	if !slices.Contains([]string{"push", "fetch", "pull", "ls-remote"}, commandVerb(args)) {
		return "the remote"
	}
	for _, arg := range args[1:] {
		if !strings.HasPrefix(arg, "-") {
			return sanitizeText(arg)
		}
	}
	return "the remote"
}

// A change of prefix starts a new paragraph, as git's hint: lines after its error: line.
func cleanGitMessage(message string) []string {
	paragraphs := []string{}
	paragraph := []string{}
	seen := map[string]bool{}
	lastPrefix := ""
	for _, line := range strings.Split(sanitizeLines(message), "\n") {
		prefix, text := splitGitPrefix(strings.TrimSpace(line))
		if (prefix != lastPrefix || text == "") && len(paragraph) > 0 {
			paragraphs = append(paragraphs, capitalized(strings.Join(paragraph, " ")))
			paragraph = []string{}
		}
		lastPrefix = prefix
		if text == "" || seen[text] {
			continue
		}
		seen[text] = true
		paragraph = append(paragraph, text)
		if endsSentence(text) {
			paragraphs = append(paragraphs, capitalized(strings.Join(paragraph, " ")))
			paragraph = []string{}
		}
	}
	if len(paragraph) > 0 {
		paragraphs = append(paragraphs, capitalized(strings.Join(paragraph, " ")))
	}
	return paragraphs
}

func splitGitPrefix(line string) (string, string) {
	for _, prefix := range []string{"error:", "fatal:", "hint:", "remote:"} {
		if text, hasPrefix := strings.CutPrefix(line, prefix); hasPrefix {
			return prefix, strings.TrimSpace(text)
		}
	}
	return "", line
}

func innermostMessage(err error) string {
	innermost := err
	for errors.Unwrap(innermost) != nil {
		innermost = errors.Unwrap(innermost)
	}
	text := sanitizeSingleLine(innermost.Error())
	if index := strings.LastIndex(text, ": "); index >= 0 {
		return text[index+len(": "):]
	}
	return text
}

func asSentence(text string) string {
	sentence := capitalized(strings.TrimSpace(text))
	if endsSentence(sentence) {
		return sentence
	}
	return sentence + "."
}

func endsSentence(text string) bool {
	return strings.HasSuffix(text, ".") || strings.HasSuffix(text, "!") || strings.HasSuffix(text, "?")
}

// capitalized leaves a first word that is not a plain word, as a path or a file name, as it is.
func capitalized(text string) string {
	firstWord, _, _ := strings.Cut(text, " ")
	if firstWord == "" || strings.ContainsFunc(firstWord, isNotLetter) {
		return text
	}
	first, size := utf8.DecodeRuneInString(text)
	return string(unicode.ToUpper(first)) + text[size:]
}

func isNotLetter(character rune) bool {
	return !unicode.IsLetter(character)
}

// withErrorPopup replaces the report of an error popup already open.
func (m Model) withErrorPopup(report errorReport) Model {
	m.errorPopup = errorPopup{open: true, report: report, offset: 0}
	return m
}

func (m Model) updateErrorPopup(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, closeErrorKey):
		m.errorPopup = errorPopup{}
	case key.Matches(msg, scrollErrorDownKey):
		m.errorPopup.offset = min(m.errorPopup.offset+1, m.errorPopupMaximumOffset())
	case key.Matches(msg, scrollErrorUpKey):
		m.errorPopup.offset = max(m.errorPopup.offset-1, 0)
	}
	return m, nil
}

// fullFailure is the failure behind the footer's error, which e opens: a failed load, or a take or owner state failure
// while the footer has nothing of its own. A refusal of a key is all there is to it, so it has none, and a typed query
// takes the e.
func (m Model) fullFailure() (errorReport, bool) {
	typing := m.mode == modeSearching || m.typingOverviewQuery()
	switch {
	case typing:
		return errorReport{}, false
	case m.footer.text != "" && m.footer.failure.title != "":
		return m.footer.failure, true
	case m.footer.text != "":
		return errorReport{}, false
	case m.takeFailure != nil:
		return m.failureReport("Take failed", "", m.takeFailure), true
	case m.ownerStateFailure != "":
		return m.failureReport("Owner state failed", "", errors.New(m.ownerStateFailure)), true
	}
	return errorReport{}, false
}

func (r errorReport) footerLine() string {
	return r.title + ": " + strings.Join(r.body, " ")
}

func (m Model) errorPopupBody() []string {
	width := m.popupInnerWidth()
	body := []string{}
	for index, paragraph := range m.errorPopup.report.body {
		if index > 0 {
			body = append(body, "")
		}
		body = append(body, wrapStyled(paragraph, width, textStyle)...)
	}
	if m.errorPopup.report.place != "" {
		body = append(body, "")
		body = append(body, wrapStyled(m.errorPopup.report.place, width, mutedStyle)...)
	}
	return body
}

func wrapStyled(line string, width int, style lipgloss.Style) []string {
	wrapped := []string{}
	for _, part := range strings.Split(lipgloss.Wrap(line, width, ""), "\n") {
		wrapped = append(wrapped, style.Render(part))
	}
	return wrapped
}

// errorPopupBodyHeight keeps the popup and its two border lines within the screen.
func (m Model) errorPopupBodyHeight() int {
	return max(min(len(m.errorPopupBody()), m.height-2-errorPopupChromeHeight), 0)
}

func (m Model) errorPopupMaximumOffset() int {
	return max(len(m.errorPopupBody())-m.errorPopupBodyHeight(), 0)
}

func (m Model) renderErrorPopup() string {
	body := m.errorPopupBody()
	height := m.errorPopupBodyHeight()
	offset := min(m.errorPopup.offset, m.errorPopupMaximumOffset())
	bindings := []key.Binding{closeErrorKey}
	if len(body) > height {
		bindings = append(bindings, scrollErrorDownKey)
	}
	lines := slices.Concat([]string{errorStyle.Render(sanitizeText(m.errorPopup.report.title)), ""},
		body[offset:offset+height], []string{"", m.help.ShortHelpView(bindings)})
	return popupStyle.Width(m.popupInnerWidth() + 4).Render(strings.Join(lines, "\n"))
}
