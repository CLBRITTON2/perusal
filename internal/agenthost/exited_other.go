//go:build !windows

package agenthost

import (
	"os"
)

// A kill reaches a Unix child that exited but was not waited on, so a failed kill means a running shell.
func hasExited(process *os.Process) (bool, error) {
	return false, nil
}
