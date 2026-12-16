package gitrepo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// FileStamp is a file's size and last write, with Exists false for a missing file.
type FileStamp struct {
	Path               string
	Exists             bool
	Size               int64
	ModifiedAtUnixNano int64
}

// StateFileStamps stamps the files holding HEAD, the index, the config, the refs, the stash list and the linked work
// trees, so a caller can tell this work tree's git state changed without starting git. A work tree edit that has not
// been staged changes none of them.
func (r Repository) StateFileStamps() ([]FileStamp, error) {
	if r.GitDir == "" {
		return []FileStamp{}, fmt.Errorf("stamp the git state of %s: its git directory is not pinned", r.Dir)
	}
	commonDir, err := r.commonDir()
	if err != nil {
		return []FileStamp{}, err
	}
	stamps, err := FileStamps([]string{filepath.Join(r.GitDir, "HEAD"), filepath.Join(r.GitDir, "index"),
		filepath.Join(commonDir, "config"), filepath.Join(commonDir, "packed-refs"),
		filepath.Join(commonDir, "logs", "refs", "stash")})
	if err != nil {
		return []FileStamp{}, err
	}
	linkedStamps, err := linkedWorkTreeStamps(commonDir)
	if err != nil {
		return []FileStamp{}, err
	}
	stamps = append(stamps, linkedStamps...)
	for _, folder := range []string{filepath.Join(commonDir, "refs"), filepath.Join(commonDir, "reftable")} {
		folderStamps, err := stampsUnder(folder)
		if err != nil {
			return []FileStamp{}, err
		}
		stamps = append(stamps, folderStamps...)
	}
	return stamps, nil
}

// ConfigStamp stamps the config, which names the remotes, apart from the other state files.
func (r Repository) ConfigStamp() (FileStamp, error) {
	commonDir, err := r.commonDir()
	if err != nil {
		return FileStamp{}, err
	}
	stamps, err := FileStamps([]string{filepath.Join(commonDir, "config")})
	if err != nil {
		return FileStamp{}, err
	}
	return stamps[0], nil
}

// linkedWorkTreeStamps stamps each linked work tree's HEAD and gitdir, and the .git file its gitdir names, since a
// deleted work tree turns prunable with no file under the common dir changing.
func linkedWorkTreeStamps(commonDir string) ([]FileStamp, error) {
	adminFolder := filepath.Join(commonDir, "worktrees")
	entries, err := os.ReadDir(adminFolder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return []FileStamp{}, nil
	case err != nil:
		return []FileStamp{}, fmt.Errorf("stamp %s: %w", adminFolder, err)
	}
	paths := []string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		gitdirFile := filepath.Join(adminFolder, entry.Name(), "gitdir")
		paths = append(paths, filepath.Join(adminFolder, entry.Name(), "HEAD"), gitdirFile)
		content, err := os.ReadFile(gitdirFile)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return []FileStamp{}, fmt.Errorf("read %s: %w", gitdirFile, err)
		}
		named := filepath.FromSlash(strings.TrimRight(string(content), "\r\n"))
		// worktree.useRelativePaths writes it relative to its own folder.
		if !filepath.IsAbs(named) {
			named = filepath.Join(adminFolder, entry.Name(), named)
		}
		paths = append(paths, named)
	}
	return FileStamps(paths)
}

// stampsUnder stamps every file under folder, none when folder is missing.
func stampsUnder(folder string) ([]FileStamp, error) {
	stamps := []FileStamp{}
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, walkErr error) error {
		switch {
		case path == folder && errors.Is(walkErr, fs.ErrNotExist):
			return nil
		case walkErr != nil:
			return fmt.Errorf("stamp %s: %w", path, walkErr)
		case entry.IsDir():
			return nil
		}
		info, err := entry.Info()
		switch {
		// A ref deleted since the listing is left out, which already differs from a stamp that held it.
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("stamp %s: %w", path, err)
		}
		stamps = append(stamps, FileStamp{Path: path, Exists: true, Size: info.Size(),
			ModifiedAtUnixNano: info.ModTime().UnixNano()})
		return nil
	})
	if err != nil {
		return []FileStamp{}, err
	}
	return stamps, nil
}

// FileStamps stamps each of paths, a missing one with Exists false.
func FileStamps(paths []string) ([]FileStamp, error) {
	stamps := []FileStamp{}
	for _, path := range paths {
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			stamps = append(stamps, FileStamp{Path: path})
		case err != nil:
			return []FileStamp{}, fmt.Errorf("stamp %s: %w", path, err)
		default:
			stamps = append(stamps, FileStamp{Path: path, Exists: true, Size: info.Size(),
				ModifiedAtUnixNano: info.ModTime().UnixNano()})
		}
	}
	return stamps, nil
}

// commonDir is the git directory a linked work tree shares with its main one, which holds the refs and config.
func (r Repository) commonDir() (string, error) {
	pointerFile := filepath.Join(r.GitDir, "commondir")
	content, err := os.ReadFile(pointerFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return r.GitDir, nil
	case err != nil:
		return "", fmt.Errorf("read %s: %w", pointerFile, err)
	}
	named := filepath.FromSlash(strings.TrimRight(string(content), "\r\n"))
	if filepath.IsAbs(named) {
		return named, nil
	}
	return filepath.Join(r.GitDir, named), nil
}
