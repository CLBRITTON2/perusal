//go:build windows

package testutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/conpty"
	"github.com/charmbracelet/x/vt"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/CLBRITTON2/perusal/internal/focus"
)

type Perusal struct {
	workDir       string
	args          []string
	width         int
	height        int
	processHandle windows.Handle
	pseudoConsole *conpty.ConPty
	emulator      *vt.SafeEmulator
	screenChanged chan struct{}
	// exitErr is set before exited is closed.
	exitErr error
	exited  chan struct{}
	// closing is set before the pseudo-console closes, which fails a read of perusal's screen.
	closing atomic.Bool
	// outputErr is set before outputDone is closed.
	outputErr  error
	outputDone chan struct{}
	forwardErr chan error
}

// StartPerusal starts the perusal.exe on PATH in workDir and closes it when the test ends.
func StartPerusal(t *testing.T, workDir string, width int, height int) *Perusal {
	t.Helper()
	// APPDATA holds perusal's view state.
	t.Setenv("APPDATA", t.TempDir())
	return startPerusal(t, workDir, []string{}, width, height)
}

// StartPerusalShow starts perusal show with showArgs and closes it when the test ends.
func StartPerusalShow(t *testing.T, showArgs []string, width int, height int) *Perusal {
	t.Helper()
	return startPerusal(t, t.TempDir(), append([]string{"show"}, showArgs...), width, height)
}

// Each main clone under ownerDir needs DenyGuestWritesToGitDir first, since the agentAccount is Guest.
func StartPerusalFollow(t *testing.T, ownerDir string, focusedDir string, width int, height int) *Perusal {
	t.Helper()
	focusFile := filepath.Join(t.TempDir(), "focus.txt")
	WriteFile(t, focusFile, focusedDir+"\n")
	return StartPerusalFollowWithConfig(t, focus.Config{AgentAccount: "Guest", FocusFile: focusFile, AgentDir: ownerDir,
		OwnerDir: ownerDir}, width, height)
}

func StartPerusalFollowWithConfig(t *testing.T, config focus.Config, width int, height int) *Perusal {
	t.Helper()
	content, err := json.Marshal(config)
	require.NoError(t, err)
	WriteFollowConfig(t, string(content))
	return startPerusal(t, config.OwnerDir, []string{"follow"}, width, height)
}

// WriteFollowConfig points APPDATA at a temp dir whose perusal\config.json holds content.
func WriteFollowConfig(t *testing.T, content string) {
	t.Helper()
	appData := t.TempDir()
	t.Setenv("APPDATA", appData)
	configDir := filepath.Join(appData, "perusal")
	err := os.Mkdir(configDir, 0o700)
	require.NoError(t, err)
	WriteFile(t, filepath.Join(configDir, "config.json"), content)
}

func StartPerusalOnRepo(t *testing.T, workDir string, repo string, width int, height int) *Perusal {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	return startPerusal(t, workDir, []string{"-repo", repo}, width, height)
}

// follow mode refuses a .git the agent account can write to.
func DenyGuestWritesToGitDir(t *testing.T, workTree string) {
	t.Helper()
	output, err := exec.Command("icacls", filepath.Join(workTree, ".git"), "/deny",
		"Guest:(OI)(CI)(WD,AD,WEA,WA,D,DC)").CombinedOutput()
	require.NoError(t, err, string(output))
}

// Restart starts perusal again with the same arguments, work directory and APPDATA, after it exited.
func (perusal *Perusal) Restart(t *testing.T) *Perusal {
	t.Helper()
	select {
	case <-perusal.exited:
	default:
		require.Fail(t, "perusal is still running", "the last screen:\n%s", perusal.Screen())
	}
	return startPerusal(t, perusal.workDir, perusal.args, perusal.width, perusal.height)
}

func startPerusal(t *testing.T, workDir string, args []string, width int, height int) *Perusal {
	t.Helper()
	executable, err := exec.LookPath("perusal")
	require.NoError(t, err)
	pseudoConsole, err := conpty.New(width, height, 0)
	require.NoError(t, err)
	_, processHandle, err := pseudoConsole.Spawn(executable, append([]string{executable}, args...),
		&syscall.ProcAttr{Dir: workDir})
	require.NoError(t, err)
	perusal := &Perusal{workDir: workDir, args: args, width: width, height: height,
		processHandle: windows.Handle(processHandle), pseudoConsole: pseudoConsole,
		emulator: vt.NewSafeEmulator(width, height), screenChanged: make(chan struct{}, 1), exited: make(chan struct{}),
		outputDone: make(chan struct{}), forwardErr: make(chan error, 1)}
	go perusal.copyOutputToEmulator()
	go perusal.forwardEmulatorReplies()
	go perusal.waitForExit()
	t.Cleanup(func() { perusal.close(t) })
	return perusal
}

// WaitForExit waits 10 s for perusal to exit on its own and returns its exit code.
func (perusal *Perusal) WaitForExit(t *testing.T) uint32 {
	t.Helper()
	select {
	case <-perusal.exited:
	case <-time.After(10 * time.Second):
		require.Failf(t, "perusal never exited", "waited 10 s. The last screen:\n%s", perusal.Screen())
	}
	require.NoError(t, perusal.exitErr)
	var exitCode uint32
	err := windows.GetExitCodeProcess(perusal.processHandle, &exitCode)
	require.NoError(t, err)
	return exitCode
}

func (perusal *Perusal) copyOutputToEmulator() {
	defer close(perusal.outputDone)
	output := make([]byte, 64*1024)
	for {
		length, err := perusal.pseudoConsole.Read(output)
		if length > 0 {
			if _, writeErr := perusal.emulator.Write(output[:length]); writeErr != nil {
				perusal.outputErr = writeErr
				return
			}
			select {
			case perusal.screenChanged <- struct{}{}:
			default:
			}
		}
		if err != nil {
			if !perusal.closing.Load() {
				perusal.outputErr = err
			}
			return
		}
	}
}

// forwardEmulatorReplies writes the emulator's replies to the terminal queries perusal sends back to perusal.
func (perusal *Perusal) forwardEmulatorReplies() {
	_, err := io.Copy(perusal.pseudoConsole, perusal.emulator)
	if perusal.closing.Load() {
		perusal.forwardErr <- nil
		return
	}
	perusal.forwardErr <- errors.Join(errors.New("perusal takes no more input"), err)
}

func (perusal *Perusal) waitForExit() {
	defer close(perusal.exited)
	_, perusal.exitErr = windows.WaitForSingleObject(perusal.processHandle, windows.INFINITE)
}

func (perusal *Perusal) close(t *testing.T) {
	perusal.closing.Store(true)
	closeErr := perusal.pseudoConsole.Close()
	require.NoError(t, closeErr)
	<-perusal.exited
	require.NoError(t, perusal.exitErr)
	handleErr := windows.CloseHandle(perusal.processHandle)
	require.NoError(t, handleErr)
	<-perusal.outputDone
	require.NoError(t, perusal.outputErr)
	emulatorErr := perusal.emulator.Close()
	require.NoError(t, emulatorErr)
	forwardErr := <-perusal.forwardErr
	require.NoError(t, forwardErr)
}

// SendKeys writes keys as a terminal sends them: "\r" is enter, "\t" is tab.
func (perusal *Perusal) SendKeys(t *testing.T, keys string) {
	t.Helper()
	_, err := perusal.pseudoConsole.Write([]byte(keys))
	require.NoError(t, err)
}

func (perusal *Perusal) Screen() string {
	rows := strings.Split(ansi.Strip(perusal.emulator.Render()), "\n")
	for rowIndex, row := range rows {
		rows[rowIndex] = strings.TrimRight(row, " \r")
	}
	return strings.Join(rows, "\n")
}

func (perusal *Perusal) WaitForText(t *testing.T, text string) string {
	t.Helper()
	return perusal.waitForScreen(t, fmt.Sprintf("%q on the screen", text), func(screen string) bool {
		return strings.Contains(screen, text)
	})
}

func (perusal *Perusal) WaitForListedPaths(t *testing.T, paths []string) string {
	t.Helper()
	return perusal.waitForScreen(t, fmt.Sprintf("%q listed in the left column", paths), func(screen string) bool {
		return slices.Equal(listedPaths(screen, paths), paths)
	})
}

// listedPaths reads the first 40 columns, the left column at the width of 160 the tests use, where a row ends in its
// path.
func listedPaths(screen string, known []string) []string {
	listed := []string{}
	for _, row := range strings.Split(screen, "\n") {
		leftColumn := strings.Trim(string([]rune(row)[:min(40, len([]rune(row)))]), " │")
		fields := strings.Fields(leftColumn)
		if len(fields) > 0 && slices.Contains(known, fields[len(fields)-1]) {
			listed = append(listed, fields[len(fields)-1])
		}
	}
	return listed
}

func (perusal *Perusal) WaitForTextGone(t *testing.T, text string) string {
	t.Helper()
	return perusal.waitForScreen(t, fmt.Sprintf("%q gone from the screen", text), func(screen string) bool {
		return !strings.Contains(screen, text)
	})
}

func (perusal *Perusal) waitForScreen(t *testing.T, wanted string, matches func(screen string) bool) string {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		screen := perusal.Screen()
		if matches(screen) {
			return screen
		}
		select {
		case <-perusal.screenChanged:
		case <-perusal.exited:
			require.Failf(t, "perusal exited", "waiting for %s. Its last screen:\n%s", wanted, perusal.Screen())
		case <-deadline:
			require.Failf(t, "screen never matched", "waited 10 s for %s. The last screen:\n%s", wanted, screen)
		}
	}
}
