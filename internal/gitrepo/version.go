package gitrepo

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// gitVersionPattern matches git version's major and minor numbers, which a Git for Windows build follows with more
// parts: git version 2.56.0.windows.4.
var gitVersionPattern = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// VerifyGitVersion fails unless the git on PATH is 2.41 or newer, the first with %(ahead-behind:) in for-each-ref and
// fetch --porcelain.
func VerifyGitVersion(ctx context.Context) error {
	output, err := runGit(ctx, Repository{}, []string{"version"}, "", []string{})
	if err != nil {
		return err
	}
	version := strings.TrimSpace(string(output))
	match := gitVersionPattern.FindStringSubmatch(version)
	if match == nil {
		return fmt.Errorf("parse git version output %q: want git version <major>.<minor>", version)
	}
	major, err := strconv.Atoi(match[1])
	if err != nil {
		return fmt.Errorf("parse git version output %q: %w", version, err)
	}
	minor, err := strconv.Atoi(match[2])
	if err != nil {
		return fmt.Errorf("parse git version output %q: %w", version, err)
	}
	if major < 2 || major == 2 && minor < 41 {
		return fmt.Errorf("needs git 2.41 or newer, found %s", strings.TrimPrefix(version, "git version "))
	}
	return nil
}
