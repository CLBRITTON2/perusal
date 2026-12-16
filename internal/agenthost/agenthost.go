// Package agenthost runs commands on the machine the agent works in, over ssh.
package agenthost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// shellLoop runs each line read from stdin as a script in a child scope and writes its shellResult as one line of
// JSON. Strings the script outputs are its output, any other record (an error, native stderr, a warning) its stderr.
// It holds no double quote, since sshd hands it to the login shell's -c inside one.
var shellLoop = strings.Join([]string{
	"$perusalUtf8 = New-Object Text.UTF8Encoding $false",
	"$perusalIn = New-Object IO.StreamReader -ArgumentList ([Console]::OpenStandardInput()), $perusalUtf8",
	"$perusalOut = New-Object IO.StreamWriter -ArgumentList ([Console]::OpenStandardOutput()), $perusalUtf8",
	"$perusalOut.AutoFlush = $true",
	"while ($null -ne ($perusalScript = $perusalIn.ReadLine())) { " +
		"$perusalState = @{ failure = '' }; " +
		"$perusalRecords = @(& { try { & ([scriptblock]::Create($perusalScript)) } " +
		"catch { $perusalState.failure = $_.Exception.Message } } *>&1); " +
		"$perusalOutput = -join @($perusalRecords | Where-Object { $_ -is [string] } | " +
		"ForEach-Object { $_ + [Environment]::NewLine }); " +
		"$perusalStderr = @($perusalRecords | Where-Object { $_ -isnot [string] } | " +
		"ForEach-Object { $_.ToString() }) -join [Environment]::NewLine; " +
		"$perusalOut.WriteLine((ConvertTo-Json -Compress -InputObject @{ output = $perusalOutput; " +
		"stderr = $perusalStderr; failure = $perusalState.failure })) }",
}, "; ")

// The JSON line shellLoop writes for each script. Failure is the message of the error that stopped it.
type shellResult struct {
	Output  string `json:"output"`
	Stderr  string `json:"stderr"`
	Failure string `json:"failure"`
}

// Session runs scripts one at a time in a single PowerShell (5.1 or 7) on a host, so a script costs no ssh logon and no
// shell start. It starts the shell on the first Run and again after any Run that leaves the shell in an unknown state.
type Session struct {
	host       string
	startShell func() *exec.Cmd
	lock       sync.Mutex
	shell      *shellProcess
}

// NewSession runs scripts in host's ssh login shell, which must be PowerShell 7, since gitrepo.FetchAgentCopies uses
// ForEach-Object -Parallel. Close it when done.
func NewSession(host string) *Session {
	return newSession(host, func() *exec.Cmd {
		// BatchMode makes ssh fail instead of asking for a passphrase or a host key over the TUI. The connection stays
		// open as long as the session, so no forwarding from ~/.ssh/config may hand the agent's host a way back.
		return exec.Command("ssh", "-o", "BatchMode=yes", "-a", "-x", "-o", "ClearAllForwardings=yes", "-T", host,
			shellLoop)
	})
}

func newSession(host string, startShell func() *exec.Cmd) *Session {
	return &Session{host: host, startShell: startShell, shell: nil}
}

// Run runs script, which must be one line and print only strings, and returns what it printed. A script that throws
// returns its output and an error with the message and its stderr. The error leaves script out, so callers name the
// step.
func (session *Session) Run(ctx context.Context, script string) ([]byte, error) {
	if strings.ContainsAny(script, "\r\n") {
		return nil, fmt.Errorf("ssh %s: a script must be one line", session.host)
	}
	session.lock.Lock()
	defer session.lock.Unlock()
	if session.shell == nil {
		started, err := startShellProcess(session.startShell())
		if err != nil {
			return nil, fmt.Errorf("ssh %s: %w", session.host, err)
		}
		session.shell = started
	}
	result, err := session.shell.run(ctx, script)
	if err != nil {
		stopErr := session.shell.stop()
		runErr := fmt.Errorf("ssh %s: %w (exit: %v): %s", session.host, err, session.shell.exit,
			session.shell.stderr.String())
		session.shell = nil
		return nil, errors.Join(runErr, stopErr)
	}
	if result.Failure != "" {
		return []byte(result.Output), fmt.Errorf("ssh %s: %s: %s", session.host, result.Failure,
			strings.TrimSpace(result.Stderr))
	}
	return []byte(result.Output), nil
}

// Head is the commit a copy at Dir has checked out and the ref its HEAD points to (empty when detached), as read from
// its files, or Error, why they could not be read. Nothing here checks that Commit or Branch is well formed.
type Head struct {
	Dir    string `json:"dir"`
	Commit string `json:"commit"`
	Branch string `json:"branch"`
	Error  string `json:"error"`
}

// HeadFileFunctions defines PowerShell functions that read a copy's HEAD from its files, with no git process.
// perusalHeadFiles gives the git dir and the clone's .git a work tree at $dir uses, or $null when it has no .git folder
// or file. perusalReadHead gives the Head of an object with dir, gitDir and commonDir. A reftable is an error, since
// its refs are not in files.
const HeadFileFunctions = "" +
	// Shares delete, so git can still rename a ref over the file while it is open.
	"function global:perusalReadText($path) { " +
	"try { $stream = [IO.FileStream]::new($path, 'Open', 'Read', 'ReadWrite, Delete') } " +
	"catch [IO.FileNotFoundException], [IO.DirectoryNotFoundException] { return $null }; " +
	"try { (New-Object IO.StreamReader -ArgumentList $stream).ReadToEnd() } finally { $stream.Dispose() } }; " +
	"function global:perusalHeadFiles($dir) { " +
	"$dotGit = Join-Path $dir '.git'; " +
	"if (Test-Path -LiteralPath $dotGit -PathType Container) { " +
	"return [pscustomobject]@{ gitDir = $dotGit; commonDir = $dotGit } }; " +
	"if (-not (Test-Path -LiteralPath $dotGit -PathType Leaf)) { return $null }; " +
	"if ((perusalReadText $dotGit) -notmatch '^gitdir: (.+)') { return $null }; " +
	"$gitDir = [IO.Path]::GetFullPath([IO.Path]::Combine($dir, $Matches[1].Trim())); " +
	"$commonText = perusalReadText (Join-Path $gitDir 'commondir'); if ($null -eq $commonText) { return $null }; " +
	"[pscustomobject]@{ gitDir = $gitDir; " +
	"commonDir = [IO.Path]::GetFullPath([IO.Path]::Combine($gitDir, $commonText.Trim())) } }; " +
	"function global:perusalReadHead($head) { " +
	"$read = [pscustomobject]@{ dir = $head.dir; commit = ''; branch = ''; error = '' }; " +
	"if (Test-Path -LiteralPath (Join-Path $head.commonDir 'reftable')) { " +
	"$read.error = 'its refs are in a reftable, which perusal does not read'; return $read }; " +
	"$headText = perusalReadText (Join-Path $head.gitDir 'HEAD'); " +
	"if ($null -eq $headText) { $read.error = 'it has no HEAD file'; return $read }; " +
	"$headText = $headText.Trim(); if (-not $headText.StartsWith('ref: ')) { $read.commit = $headText; return $read }; " +
	"$read.branch = $headText.Substring(5); " +
	"$loose = perusalReadText (Join-Path $head.commonDir $read.branch); " +
	"if ($null -ne $loose) { $read.commit = $loose.Trim(); return $read }; " +
	"$packed = perusalReadText (Join-Path $head.commonDir 'packed-refs'); " +
	"if ($null -ne $packed) { foreach ($line in $packed.Split([char]10)) { $line = $line.Trim(); " +
	"if ($line.EndsWith(' ' + $read.branch)) { $read.commit = $line.Substring(0, $line.IndexOf(' ')); return $read } } }; " +
	"$read.error = $read.branch + ' has no commit'; return $read }"

// WaitForChangedHeads waits up to timeout for a change to file or to anything under one of dirs, all Windows paths on
// the host, and returns the Head of each dir that changed, in the order of dirs. A change to file only ends the wait.
// The first wait on a new set of paths, as in a new shell, and a watcher whose buffer overflowed return every dir's
// Head, since nothing says which changed. Changes inside a .git's objects and logs do not count, since a commit that
// writes them also moves a ref. A dir missing on the host is not watched, and its Head is an error.
//
// A commit in a linked work tree writes only under its clone's .git, so for a dir whose .git is a file the wait also
// watches the folder that file names and the clone's refs\heads and packed-refs, as read when the watch is built. A
// change under a clone's refs or packed-refs counts only for a dir whose checked-out commit it moved, and a change
// under a clone's worktrees folder only for the linked work tree it belongs to.
func (session *Session) WaitForChangedHeads(ctx context.Context, dirs []string, file string,
	timeout time.Duration) ([]Head, error) {
	quotedDirs := make([]string, len(dirs))
	for index, dir := range dirs {
		quotedDirs[index] = QuotedString(dir)
	}
	separator := strings.LastIndexAny(file, `\/`)
	if separator < 0 {
		return []Head{}, fmt.Errorf("ssh %s: watch %s: want a full path", session.host, file)
	}
	// Events queue in the shell between waits, so a change made while a take ran still counts. Each event carries the
	// index of the dir its watcher watches, -1 for file and for a clone's refs. $global:perusalHeads holds each dir's
	// git dir, the clone's .git it shares, and the commit its HEAD resolved to when last read.
	script := strings.Join([]string{
		"$watchKey = " + QuotedString(file+"|"+strings.Join(dirs, "|")),
		"$dirs = @(" + strings.Join(quotedDirs, ", ") + ")",
		"$every = $global:perusalWatchKey -ne $watchKey",
		"if ($every) { " +
			"Get-EventSubscriber | Where-Object SourceIdentifier -like 'perusal-*' | Unregister-Event; " +
			"Get-Event | Remove-Event; " +
			"@($global:perusalWatchers) | Where-Object { $null -ne $_ } | ForEach-Object { $_.Dispose() }; " +
			HeadFileFunctions + "; " +
			"function global:perusalTreeWatcher($path, $index) { " +
			"if (Test-Path -LiteralPath $path -PathType Container) { [pscustomobject]@{ watcher = " +
			"(New-Object IO.FileSystemWatcher -ArgumentList $path " +
			"-Property @{ IncludeSubdirectories = $true; InternalBufferSize = 65536 }); index = $index } } }; " +
			"function global:perusalIsUnder($path, $dir) { " +
			"$path.Equals($dir, [StringComparison]::OrdinalIgnoreCase) -or " +
			"$path.StartsWith($dir + '\\', [StringComparison]::OrdinalIgnoreCase) }; " +
			"$global:perusalHeads = @(for ($index = 0; $index -lt $dirs.Count; $index++) { " +
			"$files = perusalHeadFiles $dirs[$index]; if ($null -eq $files) { continue }; " +
			"$head = [pscustomobject]@{ index = $index; dir = $dirs[$index]; gitDir = $files.gitDir; " +
			"commonDir = $files.commonDir; commit = '' }; $head.commit = (perusalReadHead $head).commit; $head }); " +
			"$linkedHeads = @($global:perusalHeads | Where-Object { $_.gitDir -ne $_.commonDir }); " +
			"$fileWatcher = New-Object IO.FileSystemWatcher -ArgumentList " + QuotedString(file[:separator]) + ", " +
			QuotedString(file[separator+1:]) + "; " +
			"$watched = @([pscustomobject]@{ watcher = $fileWatcher; index = -1 }) + " +
			"@(for ($index = 0; $index -lt $dirs.Count; $index++) { perusalTreeWatcher $dirs[$index] $index }) + " +
			"@(foreach ($head in $linkedHeads) { perusalTreeWatcher $head.gitDir $head.index }) + " +
			"@(foreach ($commonDir in @($linkedHeads | ForEach-Object { $_.commonDir } | Sort-Object -Unique)) { " +
			"perusalTreeWatcher (Join-Path $commonDir 'refs\\heads') -1; " +
			"if (Test-Path -LiteralPath $commonDir -PathType Container) { [pscustomobject]@{ watcher = " +
			"(New-Object IO.FileSystemWatcher -ArgumentList $commonDir, 'packed-refs*'); index = -1 } } }); " +
			"$global:perusalWatchers = @($watched | ForEach-Object { $_.watcher }); " +
			"foreach ($entry in $watched) { " +
			"foreach ($eventName in 'Changed', 'Created', 'Deleted', 'Renamed', 'Error') { " +
			"$null = Register-ObjectEvent -InputObject $entry.watcher -EventName $eventName " +
			"-SourceIdentifier ('perusal-' + [guid]::NewGuid()) -MessageData $entry.index }; " +
			"$entry.watcher.EnableRaisingEvents = $true }; " +
			"$global:perusalWatchKey = $watchKey }",
		"$changedIndexes = @{}",
		"$woken = $every",
		fmt.Sprintf("$deadline = (Get-Date).AddMilliseconds(%d)", timeout.Milliseconds()),
		"while (-not $woken) { " +
			"$seconds = [int][Math]::Ceiling(($deadline - (Get-Date)).TotalSeconds); if ($seconds -le 0) { break }; " +
			"if ($null -eq (Wait-Event -Timeout $seconds)) { break }; " +
			// Lets the rest of a burst, such as a commit or a checkout, land before the take.
			"Start-Sleep -Milliseconds 200; " +
			"foreach ($fileEvent in @(Get-Event)) { Remove-Event -EventIdentifier $fileEvent.EventIdentifier; " +
			"$sourceArgs = $fileEvent.SourceEventArgs; " +
			"if ($sourceArgs -is [IO.ErrorEventArgs]) { $every = $true; $woken = $true; continue } " +
			`if ($sourceArgs.FullPath -match '\\\.git\\(objects|logs)(\\|$)') { continue }; ` +
			// A folder's own change only echoes a change inside it, which raises its own event.
			"if ($sourceArgs.ChangeType -eq 'Changed' -and " +
			"(Test-Path -LiteralPath $sourceArgs.FullPath -PathType Container)) { continue }; " +
			"$path = $sourceArgs.FullPath; " +
			"$headsSharingRefs = @($global:perusalHeads | Where-Object { (perusalIsUnder $path (Join-Path $_.commonDir 'refs')) " +
			"-or $path.StartsWith((Join-Path $_.commonDir 'packed-refs'), [StringComparison]::OrdinalIgnoreCase) }); " +
			"$inWorktrees = @($global:perusalHeads | " +
			"Where-Object { perusalIsUnder $path (Join-Path $_.commonDir 'worktrees') }).Count -gt 0; " +
			"if ($headsSharingRefs.Count -gt 0) { foreach ($head in $headsSharingRefs) { $commit = (perusalReadHead $head).commit; " +
			"if ($commit -ne $head.commit) { $head.commit = $commit; $changedIndexes[$head.index] = $true; " +
			"$woken = $true } } } " +
			"elseif ($inWorktrees) { foreach ($head in @($global:perusalHeads | " +
			"Where-Object { $_.gitDir -ne $_.commonDir -and (perusalIsUnder $path $_.gitDir) })) { " +
			"$head.commit = (perusalReadHead $head).commit; $changedIndexes[$head.index] = $true; $woken = $true } } " +
			"else { $woken = $true; if ($fileEvent.MessageData -ge 0) { $changedIndexes[$fileEvent.MessageData] = $true } } } }",
		"$readIndexes = @(for ($index = 0; $index -lt $dirs.Count; $index++) { " +
			"if ($every -or $changedIndexes.ContainsKey($index)) { $index } })",
		"ConvertTo-Json -Compress -InputObject @(foreach ($index in $readIndexes) { " +
			"$head = @($global:perusalHeads | Where-Object index -eq $index); " +
			"if ($head.Count -gt 0) { perusalReadHead $head[0] } " +
			"else { [pscustomobject]@{ dir = $dirs[$index]; commit = ''; branch = ''; " +
			"error = 'it has no .git folder or file' } } })",
	}, "; ")
	output, err := session.Run(ctx, script)
	if err != nil {
		return []Head{}, fmt.Errorf("watch %s and %d work trees: %w", file, len(dirs), err)
	}
	var heads []Head
	if err := json.Unmarshal(output, &heads); err != nil {
		return []Head{}, fmt.Errorf("ssh %s: watch %s: read %q: %w", session.host, file, output, err)
	}
	return heads, nil
}

// Close stops the shell, if one is running.
func (session *Session) Close() error {
	session.lock.Lock()
	defer session.lock.Unlock()
	if session.shell == nil {
		return nil
	}
	err := session.shell.stop()
	session.shell = nil
	if err != nil {
		return fmt.Errorf("ssh %s: %w", session.host, err)
	}
	return nil
}

type shellProcess struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	lines   <-chan shellLine
	stderr  *stderrTail
	// Closed by stop, so the reader stops waiting to hand over a line.
	stopped chan struct{}
	// How the process ended, set by stop.
	exit *exec.ExitError
}

// shellLine is one line of the shell's stdout, or the error that ended reading it.
type shellLine struct {
	text []byte
	err  error
}

func startShellProcess(command *exec.Cmd) (*shellProcess, error) {
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open the shell's stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open the shell's stdout: %w", err)
	}
	stderr := &stderrTail{lock: sync.Mutex{}, text: []byte{}}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", command.Path, err)
	}
	lines := make(chan shellLine)
	stopped := make(chan struct{})
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		// The agent's host controls what comes back, so one result may not grow without bound.
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := shellLine{text: append([]byte{}, scanner.Bytes()...), err: nil}
			select {
			case lines <- line:
			case <-stopped:
				return
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case lines <- shellLine{text: nil, err: err}:
			case <-stopped:
			}
		}
	}()
	return &shellProcess{command: command, stdin: stdin, lines: lines, stderr: stderr, stopped: stopped, exit: nil},
		nil
}

func (shell *shellProcess) run(ctx context.Context, script string) (shellResult, error) {
	// A hung host would otherwise stall the caller for good.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if _, err := io.WriteString(shell.stdin, script+"\n"); err != nil {
		return shellResult{}, fmt.Errorf("send a script to the shell: %w", err)
	}
	select {
	case <-ctx.Done():
		return shellResult{}, fmt.Errorf("wait for the shell: %w", ctx.Err())
	case line, open := <-shell.lines:
		switch {
		case !open:
			return shellResult{}, errors.New("the shell exited")
		case line.err != nil:
			return shellResult{}, fmt.Errorf("read the shell's result: %w", line.err)
		}
		var result shellResult
		if err := json.Unmarshal(line.text, &result); err != nil {
			return shellResult{}, fmt.Errorf("read the shell's result %q: %w", line.text, err)
		}
		return result, nil
	}
}

// stop kills the shell, waits for it and keeps its exit status in exit. An exit status is what the kill does, so only a
// failure to kill or wait is an error.
func (shell *shellProcess) stop() error {
	close(shell.stopped)
	if err := shell.command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		// Windows refuses to terminate a process that is exiting or has exited.
		exited, exitedErr := hasExited(shell.command.Process)
		if !exited {
			return errors.Join(fmt.Errorf("kill the shell: %w", err), exitedErr)
		}
	}
	err := shell.command.Wait()
	if !errors.As(err, &shell.exit) && err != nil {
		return fmt.Errorf("wait for the shell: %w", err)
	}
	return nil
}

// stderrTail keeps the last 4 KiB written to it, since the agent's host controls how much it writes.
type stderrTail struct {
	lock sync.Mutex
	text []byte
}

func (tail *stderrTail) Write(data []byte) (int, error) {
	tail.lock.Lock()
	defer tail.lock.Unlock()
	tail.text = append(tail.text, data...)
	if excess := len(tail.text) - 4096; excess > 0 {
		tail.text = tail.text[excess:]
	}
	return len(data), nil
}

func (tail *stderrTail) String() string {
	tail.lock.Lock()
	defer tail.lock.Unlock()
	return strings.TrimSpace(string(tail.text))
}

// QuotedString quotes text as a PowerShell single-quoted string.
func QuotedString(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}
