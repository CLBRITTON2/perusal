//go:build windows

package focus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
	"golang.org/x/sys/windows"

	"github.com/CLBRITTON2/perusal/internal/gitrepo"
)

// For the focus file and the files that name a linked work tree's git directory.
const maximumPointerFileBytes = 4096

type Rules struct {
	Config
	AgentSID *windows.SID
	held     *heldGitDirs
}

// NewRules looks up no account when AgentHost is set, since that agent cannot reach this machine's .git directories.
func NewRules(config Config) (Rules, error) {
	if config.AgentHost != "" {
		return Rules{Config: config, AgentSID: nil, held: &heldGitDirs{handles: map[string]windows.Handle{}}}, nil
	}
	sid, _, accountType, err := windows.LookupSID("", config.AgentAccount)
	if err != nil {
		return Rules{}, fmt.Errorf("look up account %s: %w", config.AgentAccount, err)
	}
	if accountType != windows.SidTypeUser {
		return Rules{}, fmt.Errorf("account %s is not a user account (SID type %d)", config.AgentAccount, accountType)
	}
	return Rules{Config: config, AgentSID: sid, held: &heldGitDirs{handles: map[string]windows.Handle{}}}, nil
}

type Result struct {
	Focus Focus
	Err   error
}

func Follow(ctx context.Context, rules Rules) (<-chan Result, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create a watcher for focus file %s: %w", rules.FocusFile, err)
	}
	// The publisher replaces the file instead of writing into it, which a watch on the file itself does not survive.
	if err := watcher.Add(filepath.Dir(rules.FocusFile)); err != nil {
		watchErr := fmt.Errorf("watch the directory of focus file %s: %w", rules.FocusFile, err)
		return nil, errors.Join(watchErr, watcher.Close())
	}
	results := make(chan Result)
	go watchFocusFile(ctx, watcher, rules, results)
	return results, nil
}

func watchFocusFile(ctx context.Context, watcher *fsnotify.Watcher, rules Rules, results chan<- Result) {
	defer close(results)
	defer func() {
		if err := watcher.Close(); err != nil {
			sendResult(ctx, results, Result{Err: fmt.Errorf("stop watching focus file %s: %w", rules.FocusFile, err)})
		}
	}()
	if !sendResult(ctx, results, resolveResult(ctx, rules)) {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, open := <-watcher.Events:
			if !open {
				return
			}
			if event.Op&(fsnotify.Create|fsnotify.Write) == 0 || !isSamePath(event.Name, rules.FocusFile) {
				continue
			}
			if !sendResult(ctx, results, resolveResult(ctx, rules)) {
				return
			}
		case err, open := <-watcher.Errors:
			if !open {
				return
			}
			if !sendResult(ctx, results, Result{Err: fmt.Errorf("watch focus file %s: %w", rules.FocusFile, err)}) {
				return
			}
		}
	}
}

func sendResult(ctx context.Context, results chan<- Result, result Result) bool {
	select {
	case <-ctx.Done():
		return false
	case results <- result:
		return true
	}
}

func resolveResult(ctx context.Context, rules Rules) Result {
	focus, err := resolve(ctx, rules)
	return Result{Focus: focus, Err: err}
}

// resolve fails only when the focus file is unreadable or none of its paths passes the checks.
func resolve(ctx context.Context, rules Rules) (Focus, error) {
	content, err := readAtMost(rules.FocusFile, maximumPointerFileBytes, ErrMalformedFocusFile)
	if err != nil {
		return Focus{}, err
	}
	return resolveContent(ctx, rules, content, Focus{})
}

// resolveContent fails only when content is malformed or none of its paths passes the checks. A repository in
// lastResolved whose checked git dir is unchanged is not opened again, since each open starts git.
func resolveContent(ctx context.Context, rules Rules, content string, lastResolved Focus) (Focus, error) {
	agentPaths, err := parseFocusFile(content)
	if err != nil {
		return Focus{}, fmt.Errorf("parse focus file %s: %w", rules.FocusFile, err)
	}
	lastOpened := slices.Clone(lastResolved.Repositories)
	for _, missing := range lastResolved.MissingWorkTrees {
		lastOpened = append(lastOpened, missing.Clone)
	}
	repositories := []gitrepo.Repository{}
	refusals := []error{}
	missingWorkTrees := []MissingWorkTree{}
	for _, agentPath := range agentPaths {
		repository, err := resolvePath(ctx, rules, agentPath, lastOpened)
		switch {
		// Only an agent host keeps its own copies, so only there can the owner lack one.
		case errors.Is(err, ErrNotWorkTree) && rules.AgentHost != "":
			missing, isMissing, missingErr := missingWorkTree(ctx, rules, agentPath, lastOpened)
			switch {
			case missingErr != nil:
				refusals = append(refusals, missingErr)
			case !isMissing:
				refusals = append(refusals, err)
			case !slices.Contains(missingWorkTrees, missing):
				missingWorkTrees = append(missingWorkTrees, missing)
			}
		case err != nil:
			refusals = append(refusals, err)
		case !slices.Contains(repositories, repository):
			repositories = append(repositories, repository)
		}
	}
	if len(repositories) == 0 && len(missingWorkTrees) == 0 {
		return Focus{}, errors.Join(refusals...)
	}
	return Focus{Repositories: repositories, Refusals: refusals, MissingWorkTrees: missingWorkTrees}, nil
}

// missingWorkTree is the agent's worktree that agentPath is in, when agentPath is under the worktrees folder of
// rules.AgentDir at <repository path>\<folder> and the owner has a clone at <repository path>. It is false for any
// other path.
func missingWorkTree(ctx context.Context, rules Rules, agentPath string,
	lastOpened []gitrepo.Repository) (MissingWorkTree, bool, error) {
	ownerPath, err := mapPath(agentPath, rules.AgentDir, rules.OwnerDir)
	if err != nil {
		return MissingWorkTree{}, false, err
	}
	relativePath, err := filepath.Rel(rules.OwnerDir, ownerPath)
	if err != nil {
		return MissingWorkTree{}, false, fmt.Errorf("map %s under %s: %w", ownerPath, rules.OwnerDir, err)
	}
	parts := strings.Split(relativePath, string(filepath.Separator))
	if len(parts) < 3 || !strings.EqualFold(parts[0], "worktrees") {
		return MissingWorkTree{}, false, nil
	}
	// The shortest repository path with a clone wins, so a folder inside the worktree is never taken for its name.
	for end := 2; end < len(parts); end++ {
		cloneDir := filepath.Join(rules.OwnerDir, filepath.Join(parts[1:end]...))
		isClone, err := hasDotGit(cloneDir)
		if err != nil {
			return MissingWorkTree{}, false, err
		}
		if !isClone {
			continue
		}
		clone, err := openWorkTree(ctx, rules, cloneDir, lastOpened)
		if err != nil {
			return MissingWorkTree{}, false, err
		}
		workTreePath := filepath.Join(parts[:end+1]...)
		return MissingWorkTree{
			AgentDir:     filepath.Join(rules.AgentDir, workTreePath),
			Dir:          filepath.Join(rules.OwnerDir, workTreePath),
			RelativePath: filepath.ToSlash(workTreePath),
			Clone:        clone,
		}, true, nil
	}
	return MissingWorkTree{}, false, nil
}

func resolvePath(ctx context.Context, rules Rules, agentPath string,
	lastOpened []gitrepo.Repository) (gitrepo.Repository, error) {
	ownerPath, err := mapPath(agentPath, rules.AgentDir, rules.OwnerDir)
	if err != nil {
		return gitrepo.Repository{}, err
	}
	workTree, err := findWorkTree(ownerPath, rules.OwnerDir)
	if err != nil {
		return gitrepo.Repository{}, err
	}
	return openWorkTree(ctx, rules, workTree, lastOpened)
}

// FindRepositories lists every work tree under the owner directory, checked as resolve checks a focused one. It does
// not look inside a work tree, so a nested one is not listed. A work tree in lastFound whose checked git dir is
// unchanged is not opened again, since each open starts git.
func FindRepositories(ctx context.Context, rules Rules, lastFound []FoundRepository) (Found, error) {
	lastOpened := []gitrepo.Repository{}
	for _, repository := range lastFound {
		lastOpened = append(lastOpened, repository.Repository)
	}
	type uncheckedWorkTree struct {
		relativePath string
		dir          string
	}
	found := Found{Repositories: []FoundRepository{}, Refusals: []FoundRefusal{}}
	workTrees := []uncheckedWorkTree{}
	err := filepath.WalkDir(rules.OwnerDir, func(path string, entry fs.DirEntry, listErr error) error {
		switch {
		case entry == nil: // WalkDir passes a nil entry only when the root's Lstat fails
			return fmt.Errorf("list owner directory %s: %w", rules.OwnerDir, listErr)
		case listErr == nil && !entry.IsDir():
			return nil
		}
		relativePath, err := filepath.Rel(rules.OwnerDir, path)
		if err != nil {
			return fmt.Errorf("name %s below %s: %w", path, rules.OwnerDir, err)
		}
		name := filepath.ToSlash(relativePath)
		if listErr != nil {
			found.Refusals = append(found.Refusals,
				FoundRefusal{RelativePath: name, Err: fmt.Errorf("list %s: %w", path, listErr)})
			return filepath.SkipDir
		}
		isWorkTree, err := hasDotGit(path)
		switch {
		case err != nil:
			found.Refusals = append(found.Refusals, FoundRefusal{RelativePath: name, Err: err})
			return filepath.SkipDir
		case !isWorkTree:
			return nil
		}
		workTrees = append(workTrees, uncheckedWorkTree{relativePath: name, dir: path})
		return filepath.SkipDir
	})
	if err != nil {
		return Found{}, err
	}
	opened := make([]gitrepo.Repository, len(workTrees))
	errs := make([]error, len(workTrees))
	var group sync.WaitGroup
	for index, workTree := range workTrees {
		group.Go(func() {
			opened[index], errs[index] = openWorkTree(ctx, rules, workTree.dir, lastOpened)
		})
	}
	group.Wait()
	for index, workTree := range workTrees {
		if errs[index] != nil {
			found.Refusals = append(found.Refusals, FoundRefusal{RelativePath: workTree.relativePath, Err: errs[index]})
		} else {
			found.Repositories = append(found.Repositories, FoundRepository{RelativePath: workTree.relativePath,
				Repository: opened[index]})
		}
	}
	return found, nil
}

// OpenWorkTree opens dir, a work tree git listed, after the checks a focused one gets. dir may be outside the owner
// directory, since git read it from a .git that passed them.
func OpenWorkTree(ctx context.Context, rules Rules, dir string) (gitrepo.Repository, error) {
	return openWorkTree(ctx, rules, filepath.FromSlash(dir), []gitrepo.Repository{})
}

// The owner's git runs the config and hooks of a .git, so one the agent could write is refused. The repository in
// lastOpened at workTree with the same checked git dir is returned without starting git. A moved linked work tree
// keeps its git dir, so the directory is compared too, as a file, since git may spell it another way.
func openWorkTree(ctx context.Context, rules Rules, workTree string,
	lastOpened []gitrepo.Repository) (gitrepo.Repository, error) {
	gitDir, err := checkedGitDir(rules, workTree)
	if err != nil {
		return gitrepo.Repository{}, err
	}
	for _, repository := range lastOpened {
		if repository.GitDir != gitDir {
			continue
		}
		same, err := isSameDirectory(repository.Dir, workTree)
		// A move removed the last opened directory.
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return gitrepo.Repository{}, err
		}
		if same {
			return repository, nil
		}
	}
	return gitrepo.Open(ctx, gitrepo.Repository{Dir: workTree, GitDir: gitDir})
}

// checkedGitDir returns the git directory to pin, so git never searches for one past the directory that was checked.
func checkedGitDir(rules Rules, workTree string) (string, error) {
	dotGit := filepath.Join(workTree, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", dotGit, err)
	}
	if !info.Mode().IsRegular() {
		return rules.held.hold(dotGit, func(string) error { return verifyAgentCannotWriteGitDir(rules, dotGit) })
	}
	// A linked work tree's .git file names its admin folder <repository .git>/worktrees/<id>. The agent can rewrite
	// that file, so the folder must sit in a checked .git and name this work tree back in its own gitdir file.
	content, err := readAtMost(dotGit, maximumPointerFileBytes, ErrNotLinkedWorkTree)
	if err != nil {
		return "", err
	}
	named, found := strings.CutPrefix(strings.TrimRight(content, "\r\n"), "gitdir: ")
	if !found {
		return "", fmt.Errorf("%w: %s holds %q, want gitdir: <path>", ErrNotLinkedWorkTree, dotGit, content)
	}
	return rules.held.hold(absoluteFrom(workTree, named), func(adminDir string) error {
		worktrees := filepath.Dir(adminDir)
		if !strings.EqualFold(filepath.Base(worktrees), "worktrees") {
			return fmt.Errorf("%w: %s names %s, which is not in a worktrees folder", ErrNotLinkedWorkTree, dotGit, adminDir)
		}
		if err := verifyAgentCannotWriteGitDir(rules, filepath.Dir(worktrees)); err != nil {
			return err
		}
		backPointer, err := readAtMost(filepath.Join(adminDir, "gitdir"), maximumPointerFileBytes, ErrNotLinkedWorkTree)
		if err != nil {
			return err
		}
		namedBack := filepath.Dir(absoluteFrom(adminDir, strings.TrimRight(backPointer, "\r\n")))
		same, err := isSameDirectory(namedBack, workTree)
		if err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("%w: %s names %s, which belongs to %s", ErrNotLinkedWorkTree, dotGit, adminDir, namedBack)
		}
		return nil
	})
}

// The agent on AgentHost writes only its own clone there, and the take's fetch refuses a tree naming .git.
func verifyAgentCannotWriteGitDir(rules Rules, gitDir string) error {
	if rules.AgentHost != "" {
		return nil
	}
	return verifyGitDir(gitDir, rules.AgentSID)
}

// git writes relative paths in worktree files when worktree.useRelativePaths is set.
func absoluteFrom(base string, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

// isSameDirectory compares file identity, since git reports a path through a junction by its target.
func isSameDirectory(first string, second string) (bool, error) {
	firstInfo, err := os.Stat(first)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", first, err)
	}
	secondInfo, err := os.Stat(second)
	if err != nil {
		return false, fmt.Errorf("inspect %s: %w", second, err)
	}
	return os.SameFile(firstInfo, secondInfo), nil
}

// isSamePath compares spelling, case-insensitively as Windows does.
func isSamePath(first string, second string) bool {
	return strings.EqualFold(filepath.Clean(first), filepath.Clean(second))
}

// readAtMost wraps tooLarge when path holds over maximumBytes.
func readAtMost(path string, maximumBytes int, tooLarge error) (string, error) {
	file, err := openSharingDelete(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, int64(maximumBytes)+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if len(content) > maximumBytes {
		return "", fmt.Errorf("%w: %s is over %d bytes", tooLarge, path, maximumBytes)
	}
	return string(content), nil
}

// A trailing line break is allowed so a hand-written file works.
func parseFocusFile(content string) ([]string, error) {
	trimmed := strings.TrimRight(content, "\r\n")
	if trimmed == "" {
		return nil, fmt.Errorf("%w, got %q", ErrMalformedFocusFile, content)
	}
	paths := []string{}
	for line := range strings.SplitSeq(trimmed, "\n") {
		path := strings.TrimSuffix(line, "\r")
		if path == "" {
			return nil, fmt.Errorf("%w, got an empty line in %q", ErrMalformedFocusFile, content)
		}
		paths = append(paths, path)
	}
	return paths, nil
}

func mapPath(agentPath string, agentDir string, ownerDir string) (string, error) {
	cleanAgentPath := filepath.Clean(agentPath)
	agentRoot := filepath.Clean(agentDir)
	if !filepath.IsAbs(cleanAgentPath) {
		return "", fmt.Errorf("%w: %s is not absolute", ErrOutsideAgentDir, agentPath)
	}
	if isSamePath(cleanAgentPath, agentRoot) {
		return filepath.Clean(ownerDir), nil
	}
	prefix := agentRoot + string(filepath.Separator)
	if len(cleanAgentPath) <= len(prefix) || !strings.EqualFold(cleanAgentPath[:len(prefix)], prefix) {
		return "", fmt.Errorf("%w: %s is not under %s", ErrOutsideAgentDir, agentPath, agentDir)
	}
	return filepath.Join(ownerDir, cleanAgentPath[len(prefix):]), nil
}

func findWorkTree(dir string, ownerDir string) (string, error) {
	current := filepath.Clean(dir)
	for {
		isWorkTree, err := hasDotGit(current)
		if err != nil {
			return "", err
		}
		if isWorkTree {
			return current, nil
		}
		parent := filepath.Dir(current)
		if isSamePath(current, ownerDir) || parent == current {
			return "", fmt.Errorf("%w: %s", ErrNotWorkTree, dir)
		}
		current = parent
	}
}

func hasDotGit(dir string) (bool, error) {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, fmt.Errorf("look for .git in %s: %w", dir, err)
}
