package agenthost

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// stillActive is the exit code GetExitCodeProcess reports until a process starts exiting.
const stillActive = 259

// A process sets its exit code as it starts exiting, before its pipes close, so a shell whose stdout just ended reads as
// exited without a wait.
func hasExited(process *os.Process) (bool, error) {
	var exitCode uint32
	var exitCodeErr error
	if err := process.WithHandle(func(handle uintptr) {
		exitCodeErr = windows.GetExitCodeProcess(windows.Handle(handle), &exitCode)
	}); err != nil {
		return false, fmt.Errorf("check whether the shell exited: %w", err)
	}
	if exitCodeErr != nil {
		return false, fmt.Errorf("check whether the shell exited: %w", exitCodeErr)
	}
	return exitCode != stillActive, nil
}
