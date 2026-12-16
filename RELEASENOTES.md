# Release notes

Each release has a `## [<version>] - <date>` section, newest first. `scripts/release.ps1` publishes the section for
the tagged version as its GitHub release notes, and refuses to release a version without one. Changes since the last
release go under `## [Unreleased]`, renamed to the version when it is tagged.

## [Unreleased]

- The changes pane, an expanded commit and a stash list their files in reading order instead of path order: a Go, C
  or C# file that defines a name the change adds comes before the files that use it, a C header before the file
  with its body, and test files last. Files with no such link between them, and files in other languages, keep path
  order. The changes pane shows path order until the order loads, then starts the cursor on the top file and keeps it
  on the same file when the order changes.
- `perusal follow` takes the agent's first commit into a work tree with no commits yet, showing every file as new,
  instead of failing with `Not a valid object name HEAD`.
- `F` in the overview syncs all: it fetches every repository, then pulls each one with no uncommitted changes that is
  only behind its upstream, and never switches branches. The footer names the pulled repositories and counts those
  skipped for changes. With `agentHost`, it also fast-forwards the agent host's copy of each clean repository to the
  owner's commit when that copy is clean, on the same branch and behind it, and the next take sees no new commits.
  The overview's `f`, which fetched the selected repository, is gone: `p` fetches before it pulls.
- `perusal follow` with `agentHost` writes the state of each work tree under `ownerDir` whose clone the agent's host
  also has (branch, HEAD, uncommitted files, upstream counts, the last taken commit) as JSON to `ownerStateFile` there
  every 15 seconds and after each take, and shows a failed write in the footer. It runs git again only in the work
  trees whose HEAD, index, config or refs changed, so a write while nothing changed starts no git.
- `perusal follow` with `agentHost` takes a commit made in a linked worktree on the agent's host right away, instead
  of waiting for the next write inside that worktree's folder. A branch moving that no paired work tree has checked
  out starts no take.
- The commit summary wraps onto up to three rows instead of scrolling sideways. `ctrl+a` selects all of the summary
  or description, so `backspace` clears it and typing replaces it.
- The overview's repository table takes one line per work tree instead of the top half of the screen, and the
  changes, outgoing and incoming panes below it take the rest, at least 5 rows.
- In the overview, `s` sorts the focused repositories first, then the ones with work, then the rest, and `h` hides
  the ones with no work. Both last across closing the overview and restarting perusal: once `s` is pressed, each
  open sorts by work once its last repository has loaded.

## [0.2.0] - 2026-11-21

- A stash pane under the log: `s` stashes the changes, `S` opens the pane, `enter` pops a stash and `D` drops one.
- `n` on the branch screen creates a branch from origin's default branch, taking uncommitted changes along. The
  branch list shows remote branches too, `enter` on one creates a local branch tracking it, and `f` fetches.
- `w` lists the repository's work trees and reviews one, and `D` deletes one with its branch, refusing uncommitted
  changes.
- `P` pushes a branch only to its own name on origin, so a branch that tracks `origin/main` is published instead of
  pushed to main.
- perusal reopens in the view it was quit in.
- `perusal show` diffs two files under a note in a read-only screen, for a popup that proposes a change. `i` shows
  the full note.
- `perusal -version` prints the version.
- The overview (`o`) shows the selected repository's changed files, outgoing and incoming commits, and fills in as
  each row loads. `f` and `F` fetch, `P` pushes, `R` rebases onto the default branch, `C` cherry-picks a work tree's
  commits onto the default branch in its main clone, `D` deletes a work tree, and `r` lists the repositories again.
- `/` filters the overview. `enter` opens the selected row, `tab` keeps the filter, and backspace on an empty query
  closes it (in log search too). The mouse wheel and a click select overview rows.
- Log search and the overview filter draw matches in bold blue, and a paste into the log search filters the log.
- Follow mode tracks an agent in a VM with `agentHost`: perusal takes the agent's new commits into your work tree as
  unstaged changes, over one persistent ssh session, and offers to create your copy of a work tree the agent added.
- Follow mode opens linked work trees, holds a handle in each checked `.git` so it cannot be swapped, and refuses a
  `.git` whose permissions or owner the agent can change.
- While perusal's terminal has focus, a focus file change that would switch away waits, shown as `next focus` in the
  header, and applies when you leave the window.
- `n` jumps correctly in a fullscreen diff, and diff, unstage and discard work in a repository with no commits.

## [0.1.0] - 2026-10-22

- First release.
