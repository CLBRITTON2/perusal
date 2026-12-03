//go:build windows

package e2e_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestMain builds perusal.exe and the ssh.exe stand-in once and puts them first on PATH, where testutil.StartPerusal
// finds perusal and perusal finds ssh.
func TestMain(m *testing.M) {
	tempDir, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("TMP", tempDir); err != nil {
		panic(err)
	}
	buildDir, err := os.MkdirTemp("", "perusal-e2e-")
	if err != nil {
		panic(err)
	}
	output, err := exec.Command("go", "build", "-o", buildDir+string(os.PathSeparator),
		"github.com/CLBRITTON2/perusal/cmd/perusal", "github.com/CLBRITTON2/perusal/test/e2e/ssh").CombinedOutput()
	if err != nil {
		panic(fmt.Sprintf("build perusal and the ssh stand-in: %v\n%s", err, output))
	}
	if err := os.Setenv("PATH", buildDir+string(os.PathListSeparator)+os.Getenv("PATH")); err != nil {
		panic(err)
	}
	if err := os.Setenv("GIT_SSH", filepath.Join(buildDir, "ssh.exe")); err != nil {
		panic(err)
	}
	exitCode := m.Run()
	if err := os.RemoveAll(buildDir); err != nil {
		panic(err)
	}
	os.Exit(exitCode)
}
