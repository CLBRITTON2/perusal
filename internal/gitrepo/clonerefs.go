package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WorkTree is spelled as git spells a top level.
type BranchRefs struct {
	Name           string
	UpstreamRemote string
	WorkTree       string
	BehindDefault  int
}

// CloneRefs is what the work trees of one clone share: origin's default branch and commit, and the local branches.
type CloneRefs struct {
	DefaultBranch RemoteBranch
	DefaultCommit string
	Branches      []BranchRefs
}

func (c CloneRefs) Branch(name string) (BranchRefs, bool) {
	for _, branch := range c.Branches {
		if branch.Name == name {
			return branch, true
		}
	}
	return BranchRefs{}, false
}

func (c CloneRefs) CheckedOutAt(dir string) (BranchRefs, bool) {
	for _, branch := range c.Branches {
		if branch.WorkTree != "" && filepath.Clean(branch.WorkTree) == filepath.Clean(dir) {
			return branch, true
		}
	}
	return BranchRefs{}, false
}

func (r Repository) CloneRefs(ctx context.Context) (CloneRefs, error) {
	if r.GitDir == "" {
		return CloneRefs{}, fmt.Errorf("read the refs of %s: its git directory is not pinned", r.Dir)
	}
	isSet, err := r.originHeadIsSet(ctx)
	if err != nil {
		return CloneRefs{}, err
	}
	format := "%(refname)%00%(objectname)%00%(symref)%00%(upstream:remotename)%00%(worktreepath)"
	if isSet {
		// for-each-ref fails on the whole list when the base of %(ahead-behind:) is missing.
		format += "%00%(ahead-behind:refs/remotes/origin/HEAD)"
	}
	output, err := r.git(ctx, "for-each-ref", "--format="+format, "refs/heads", "refs/remotes/origin/HEAD")
	if err != nil {
		return CloneRefs{}, err
	}
	return parseCloneRefs(r.Dir, string(output))
}

// originHeadIsSet reads the file of refs/remotes/origin/HEAD, which git never packs, and asks git only in a clone that
// keeps its refs in a reftable.
func (r Repository) originHeadIsSet(ctx context.Context) (bool, error) {
	commonDir, err := r.commonDir()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(filepath.Join(commonDir, "reftable"))
	switch {
	case err == nil:
		defaultBranch, err := r.DefaultBranch(ctx)
		return defaultBranch != (RemoteBranch{}), err
	case !errors.Is(err, fs.ErrNotExist):
		return false, fmt.Errorf("inspect the reftable of %s: %w", r.Dir, err)
	}
	originHead := filepath.Join(commonDir, "refs", "remotes", "origin", "HEAD")
	_, err = os.Stat(originHead)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("inspect %s: %w", originHead, err)
	}
	return true, nil
}

func parseCloneRefs(dir string, output string) (CloneRefs, error) {
	refs := CloneRefs{Branches: []BranchRefs{}}
	for line := range strings.Lines(output) {
		fields := strings.Split(strings.TrimRight(line, "\r\n"), "\x00")
		if len(fields) < 5 {
			return CloneRefs{}, fmt.Errorf("parse git for-each-ref line %q in %s: want 5 or 6 fields", line, dir)
		}
		behindDefault := 0
		if len(fields) == 6 {
			counts := strings.Fields(fields[5])
			if len(counts) != 2 {
				return CloneRefs{}, fmt.Errorf("parse git for-each-ref line %q in %s: want ahead and behind counts",
					line, dir)
			}
			behind, err := strconv.Atoi(counts[1])
			if err != nil {
				return CloneRefs{}, fmt.Errorf("parse git for-each-ref line %q in %s: %w", line, dir, err)
			}
			behindDefault = behind
		}
		name, isBranch := strings.CutPrefix(fields[0], "refs/heads/")
		if isBranch {
			refs.Branches = append(refs.Branches, BranchRefs{Name: name, UpstreamRemote: fields[3],
				WorkTree: fields[4], BehindDefault: behindDefault})
			continue
		}
		defaultBranch, err := remoteBranchNamed(dir, "origin", strings.TrimPrefix(fields[2], "refs/remotes/"))
		if err != nil {
			return CloneRefs{}, err
		}
		refs.DefaultBranch = defaultBranch
		refs.DefaultCommit = fields[1]
	}
	return refs, nil
}
