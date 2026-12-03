//go:build windows

package e2e_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestWorkTrees(t *testing.T) {
	t.Run("confirmedDeleteRemovesALinkedWorkTreeAndItsBranch", confirmedDeleteRemovesALinkedWorkTreeAndItsBranch)
	t.Run("enterOpensTheSelectedWorkTree", enterOpensTheSelectedWorkTree)
}

// The list opens on the main work tree, the one under review, so j selects the linked one.
func confirmedDeleteRemovesALinkedWorkTreeAndItsBranch(t *testing.T) {
	clone, workTree := cloneWithLinkedWorkTreeOnFeature(t)
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "2 work trees")
	perusal.SendKeys(t, "w")
	perusal.WaitForText(t, "project-feature")
	perusal.SendKeys(t, "j")
	perusal.SendKeys(t, "D")
	perusal.WaitForText(t, "delete project-feature")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "deleted project-feature")
	workTrees := testutil.GitOutput(t, clone, "worktree", "list", "--porcelain")
	workTreePath := filepath.ToSlash(workTree)
	require.NotContains(t, workTrees, workTreePath)
	branches := testutil.GitOutput(t, clone, "branch", "--format=%(refname:short)")
	require.Equal(t, "main", branches)
}

func enterOpensTheSelectedWorkTree(t *testing.T) {
	clone, _ := cloneWithLinkedWorkTreeOnFeature(t)
	perusal := testutil.StartPerusal(t, clone, 160, 40)
	perusal.WaitForText(t, "2 work trees")
	perusal.SendKeys(t, "w")
	perusal.WaitForText(t, "project-feature")
	perusal.SendKeys(t, "\x1b")
	perusal.WaitForTextGone(t, "project-feature")
	perusal.WaitForText(t, "working tree clean")
	perusal.SendKeys(t, "w")
	perusal.WaitForText(t, "project-feature")
	perusal.SendKeys(t, "j")
	perusal.SendKeys(t, "\r")
	perusal.WaitForText(t, "project/project-feature")
}

// The linked work tree sits beside the clone, so the list names it project-feature.
func cloneWithLinkedWorkTreeOnFeature(t *testing.T) (string, string) {
	t.Helper()
	parent := t.TempDir()
	clone := filepath.Join(parent, "project")
	testutil.CloneThroughBareOrigin(t, clone)
	workTree := filepath.Join(parent, "project-feature")
	testutil.GitOutput(t, clone, "worktree", "add", "-b", "feature", workTree)
	return clone, workTree
}
