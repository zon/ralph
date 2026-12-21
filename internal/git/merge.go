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

// VerifyMerge checks that the AI agent finished the merge of branch into HEAD:
// no merge is in progress, the working tree is clean, and branch is contained
// in HEAD.
func VerifyMerge(branch string) error {
	inProgress, err := mergeInProgress()
	if err != nil {
		return err
	}
	if inProgress {
		return errors.New("merge is still in progress")
	}
	status, err := runGit("status", "--porcelain")
	if err != nil {
		return fmt.Errorf("failed to check working tree: %w", err)
	}
	if strings.TrimSpace(status) != "" {
		return errors.New("working tree has uncommitted changes after merge resolution")
	}
	_, err = runGit("merge-base", "--is-ancestor", branch, "HEAD")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return fmt.Errorf("branch %q was not merged into HEAD", branch)
		}
		return fmt.Errorf("failed to verify merge of %q: %w", branch, err)
	}
	return nil
}

func mergeInProgress() (bool, error) {
	_, err := runGit("rev-parse", "--verify", "--quiet", "MERGE_HEAD")
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("failed to check merge state: %w", err)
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
