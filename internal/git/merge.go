package git

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Merge merges a branch into the current branch
func Merge(branch string) error {
	_, err := runGit("merge", branch, "--no-edit")
	if err != nil {
		return fmt.Errorf("merge failed: %w", err)
	}
	return nil
}

// CommitMerge completes an in-progress merge with the message git prepared
// before the conflict. The AI agent that resolves a conflicting merge only
// stages the resolved files, so without this the merge stays in progress and a
// later push omits it.
func CommitMerge() error {
	_, err := runGit("commit", "--no-edit")
	if err != nil {
		return fmt.Errorf("failed to commit resolved merge: %w", err)
	}
	return nil
}

// AbortMerge aborts an in-progress merge
func AbortMerge() error {
	_, err := runGit("merge", "--abort")
	if err != nil {
		return fmt.Errorf("failed to abort merge: %w", err)
	}
	return nil
}

// NeedsMerge checks whether the current HEAD needs to merge the given branch.
// Returns true if the branch exists locally and is ahead of the merge base
// with HEAD.
func NeedsMerge(branch string) (bool, error) {
	out, err := runGit("rev-parse", "--verify", "--quiet", branch+"^{commit}")
	if err != nil {
		// A missing ref exits non-zero with no output. Any other failure, such as
		// a missing git binary or a corrupt repository, must surface instead of
		// being mistaken for a branch that is already contained.
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && out == "" {
			return false, nil
		}
		return false, fmt.Errorf("failed to resolve branch %q: %w", branch, err)
	}
	mergeBase, err := runGit("merge-base", "HEAD", branch)
	if err != nil {
		return false, fmt.Errorf("failed to find merge base: %w", err)
	}
	baseCommit, err := runGit("rev-parse", branch)
	if err != nil {
		return false, fmt.Errorf("failed to get base commit: %w", err)
	}
	return strings.TrimSpace(mergeBase) != strings.TrimSpace(baseCommit), nil
}
