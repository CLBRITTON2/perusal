//go:build windows

package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CLBRITTON2/perusal/test/e2e/testutil"
)

func TestCommandLine(t *testing.T) {
	t.Run("repoFlagReviewsTheNamedRepositoryFromAnotherDirectory",
		repoFlagReviewsTheNamedRepositoryFromAnotherDirectory)
	t.Run("versionFlagPrintsTheModuleVersionStampedInTheBuild", versionFlagPrintsTheModuleVersionStampedInTheBuild)
	t.Run("gitOlderThan241FailsAtStart", gitOlderThan241FailsAtStart)
}

func gitOlderThan241FailsAtStart(t *testing.T) {
	executable, err := exec.LookPath("perusal")
	require.NoError(t, err)
	oldGitDir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(oldGitDir, "git.bat"), "@echo git version 2.40.1.windows.1\r\n")
	t.Setenv("PATH", oldGitDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	output, err := exec.Command(executable, "-version").CombinedOutput()

	require.Error(t, err)
	shown := strings.TrimSpace(string(output))
	require.Equal(t, "perusal: needs git 2.41 or newer, found 2.40.1.windows.1", shown)
}

func repoFlagReviewsTheNamedRepositoryFromAnotherDirectory(t *testing.T) {
	repository := testutil.RepositoryWithUnstagedChange(t)
	perusal := testutil.StartPerusalOnRepo(t, t.TempDir(), repository, 160, 40)
	perusal.WaitForText(t, "0 staged · 1 unstaged")
	perusal.WaitForText(t, "added line")
}

// go version -m prints the build's module line as "\tmod\t<path>\t<version>".
func versionFlagPrintsTheModuleVersionStampedInTheBuild(t *testing.T) {
	executable, err := exec.LookPath("perusal")
	require.NoError(t, err)
	buildInfo, err := exec.Command("go", "version", "-m", executable).CombinedOutput()
	require.NoError(t, err, string(buildInfo))
	moduleLine := ""
	for _, line := range strings.Split(string(buildInfo), "\n") {
		if strings.HasPrefix(line, "\tmod\t") {
			moduleLine = line
		}
	}
	moduleFields := strings.Fields(moduleLine)
	require.Len(t, moduleFields, 3, string(buildInfo))
	output, err := exec.Command(executable, "-version").CombinedOutput()
	require.NoError(t, err, string(output))
	version := strings.TrimSpace(string(output))
	require.Equal(t, moduleFields[2], version)
}
