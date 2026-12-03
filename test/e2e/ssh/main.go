//go:build windows

// Command ssh stands in for OpenSSH in the e2e tests, so perusal follow reaches this machine as its agentHost. It runs
// the remote command, its last argument, in a local Windows PowerShell. While the file PERUSAL_E2E_UNREACHABLE_FLAG
// names exists, it fails as ssh fails for a host it cannot reach, and a running one exits.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func main() {
	unreachableFlag := os.Getenv("PERUSAL_E2E_UNREACHABLE_FLAG")
	host := os.Args[len(os.Args)-2]
	if isFlagSet(unreachableFlag) {
		exitUnreachable(host)
	}
	shell := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", os.Args[len(os.Args)-1])
	// Copied through pipes of its own, so the shell holds none of perusal's handles once this process is killed.
	shell.Stdin = struct{ io.Reader }{os.Stdin}
	shell.Stdout = struct{ io.Writer }{os.Stdout}
	shell.Stderr = struct{ io.Writer }{os.Stderr}
	// perusal runs in a test's temp dir, which the test removes, so the shell must not hold it open.
	shell.Dir = os.TempDir()
	shell.WaitDelay = time.Second
	job, err := jobKillingItsProcessesOnClose()
	if err != nil {
		fail(err)
	}
	if err := shell.Start(); err != nil {
		fail(fmt.Errorf("start powershell.exe: %w", err))
	}
	if err := assignToJob(job, shell.Process.Pid); err != nil {
		fail(err)
	}
	go func() {
		for !isFlagSet(unreachableFlag) {
			time.Sleep(100 * time.Millisecond)
		}
		exitUnreachable(host)
	}()
	err = shell.Wait()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.ExitCode())
	}
	if err != nil {
		fail(fmt.Errorf("wait for powershell.exe: %w", err))
	}
}

func isFlagSet(unreachableFlag string) bool {
	if unreachableFlag == "" {
		return false
	}
	_, err := os.Stat(unreachableFlag)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		fail(fmt.Errorf("check the unreachable flag %s: %w", unreachableFlag, err))
	}
	return true
}

// The job closes with this process, killed or not, and takes the shell with it.
func jobKillingItsProcessesOnClose() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("create a job object: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return 0, fmt.Errorf("set the job object to kill its processes on close: %w", err)
	}
	return job, nil
}

func assignToJob(job windows.Handle, pid int) error {
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("open powershell.exe (pid %d): %w", pid, err)
	}
	assignErr := windows.AssignProcessToJobObject(job, process)
	if assignErr != nil {
		assignErr = fmt.Errorf("put powershell.exe (pid %d) in the job object: %w", pid, assignErr)
	}
	closeErr := windows.CloseHandle(process)
	if closeErr != nil {
		closeErr = fmt.Errorf("close powershell.exe (pid %d): %w", pid, closeErr)
	}
	return errors.Join(assignErr, closeErr)
}

func exitUnreachable(host string) {
	fmt.Fprintf(os.Stderr, "ssh: connect to host %s port 22: Connection refused\n", host)
	os.Exit(255)
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "ssh stand-in: %v\n", err)
	os.Exit(1)
}
