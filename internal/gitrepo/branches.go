package gitrepo

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// OtherWorkTree is the slash separated path of another work tree that has the branch checked out, empty when none.
type Branch struct {
	Name          string
	Current       bool
	OtherWorkTree string
	Tracking
}

// Ref is the short name, such as origin/fix/x, and Name the part after the remote, such as fix/x.
type RemoteBranch struct {
	Ref  string
	Name string
}

// Remotes names the configured remotes, which BranchesAndRemoteBranches needs to split a remote branch's name.
func (r Repository) Remotes(ctx context.Context) ([]string, error) {
	output, err := r.git(ctx, "remote")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(output)), nil
}

// BranchesAndRemoteBranches lists the local branches with their upstreams and the remote branches, skipping each
// remote's HEAD, in one git run. remotes is what Remotes returned.
func (r Repository) BranchesAndRemoteBranches(ctx context.Context, remotes []string) ([]Branch, []RemoteBranch, error) {
	// Longest first, since a remote name may hold a slash: team/fork/main belongs to team/fork rather than team.
	longestFirst := slices.SortedFunc(slices.Values(remotes), func(first string, second string) int {
		return len(second) - len(first)
	})
	format := strings.Join([]string{"%(refname)", "%(HEAD)", "%(upstream:short)", "%(upstream:track,nobracket)",
		"%(worktreepath)", "%(symref)"}, refFieldSeparator)
	output, err := r.git(ctx, "for-each-ref", "--format="+format, "refs/heads", "refs/remotes")
	if err != nil {
		return nil, nil, err
	}
	branches := []Branch{}
	remoteBranches := []RemoteBranch{}
	for line := range strings.Lines(string(output)) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), fieldSeparator)
		if len(fields) != 6 {
			return nil, nil, fmt.Errorf("parse git for-each-ref line %q: want 6 fields, got %d", line, len(fields))
		}
		name, isLocal := strings.CutPrefix(fields[0], "refs/heads/")
		if !isLocal {
			if fields[5] != "" {
				continue
			}
			ref := strings.TrimPrefix(fields[0], "refs/remotes/")
			index := slices.IndexFunc(longestFirst, func(remote string) bool { return strings.HasPrefix(ref, remote+"/") })
			if index < 0 {
				return nil, nil, fmt.Errorf("name the remote of refs/remotes/%s in %s: no remote in %q matches it, "+
					"git update-ref -d refs/remotes/%s deletes it", ref, r.Dir, longestFirst, ref)
			}
			remoteBranches = append(remoteBranches, RemoteBranch{Ref: ref,
				Name: strings.TrimPrefix(ref, longestFirst[index]+"/")})
			continue
		}
		branch := Branch{Name: name, Current: fields[1] == "*", Tracking: Tracking{Upstream: fields[2]}}
		// %(worktreepath) also names the current work tree for the current branch.
		if !branch.Current {
			branch.OtherWorkTree = fields[4]
		}
		// %(upstream:track,nobracket) is empty, "gone", or "ahead N", "behind N" or both joined by ", ".
		track := fields[3]
		switch track {
		case "":
		case "gone":
			branch.UpstreamGone = true
		default:
			for part := range strings.SplitSeq(track, ", ") {
				direction, countText, _ := strings.Cut(part, " ")
				count, err := strconv.Atoi(countText)
				if err != nil {
					return nil, nil, fmt.Errorf("parse git for-each-ref line %q: parse upstream track %q: %w", line, track,
						err)
				}
				switch direction {
				case "ahead":
					branch.Ahead = count
				case "behind":
					branch.Behind = count
				default:
					return nil, nil, fmt.Errorf("parse git for-each-ref line %q: parse upstream track %q: unknown "+
						"direction %q", line, track, direction)
				}
			}
		}
		branches = append(branches, branch)
	}
	return branches, remoteBranches, nil
}

// SwitchTracking creates the local branch for ref and switches to it, where a plain switch is ambiguous when two
// remotes have a branch of that name.
func (r Repository) SwitchTracking(ctx context.Context, ref string) error {
	return r.run(ctx, "switch", "--track", ref)
}

// CreateBranch creates branch at start and switches to it, taking uncommitted changes along, and git refuses a name that
// is invalid or taken. The new branch tracks nothing, so the first push publishes it under its own name.
func (r Repository) CreateBranch(ctx context.Context, branch string, start string) error {
	return r.run(ctx, "switch", "--create", branch, "--no-track", start)
}

// DeleteBranch deletes branch whether or not it is merged, since plain --delete refuses a squash merged branch.
func (r Repository) DeleteBranch(ctx context.Context, branch string) error {
	return r.run(ctx, "branch", "--delete", "--force", branch)
}
