// Package basesync keeps a working branch current with its base branch. It is
// the shared behavior `ralph run` and `ralph loop` use in every execution mode:
// fetch the base branch and merge it into the working branch before the first
// iteration and again before the pull request is opened.
package basesync

import "errors"

// GitClient is the git operations synchronization performs.
type GitClient interface {
	FetchBranch(branch string) error
	NeedsMerge(branch string) (bool, error)
	Merge(branch string) error
	AbortMerge() error
	VerifyMerge(branch string) error
}

// AIClient resolves a conflicting merge by running the configured agent to
// resolve the conflicts, run the tests, and commit the merge.
type AIClient interface {
	ResolveMergeConflicts(baseBranch, projectBranch string) error
}

// OutputClient logs the warning emitted when the base branch cannot be fetched.
type OutputClient interface {
	Warnf(format string, a ...any)
}

// Sync fetches the base branch and merges it into the working branch when the
// base branch is not already contained, before the first iteration. A fetch
// failure is warned about and skipped. A conflicting merge is aborted and
// handed to the configured AI agent to resolve, run tests, and commit. Ralph
// verifies that the merge is complete and leaves no mid-merge state behind. A
// failed resolution is returned so execution stops, and the merge the agent
// left behind is aborted so the repository is not left mid-merge; a failed
// abort is warned about and joined with the returned error. It reports whether
// a merge was performed.
func Sync(git GitClient, ai AIClient, output OutputClient, base, projectBranch string, inWorktree bool) (bool, error) {
	if base == "" {
		return false, nil
	}
	if err := git.FetchBranch(base); err != nil {
		output.Warnf("Failed to fetch base branch %q: %v", base, err)
		return false, nil
	}
	baseRef := mergeRef(base, inWorktree)
	needsMerge, err := git.NeedsMerge(baseRef)
	if err != nil {
		return false, err
	}
	if !needsMerge {
		return false, nil
	}
	if err := git.Merge(baseRef); err != nil {
		abortErr := git.AbortMerge()
		if abortErr != nil {
			output.Warnf("Failed to abort the conflicting merge of %q: %v", baseRef, abortErr)
		}
		resolveErr := ai.ResolveMergeConflicts(baseRef, projectBranch)
		if resolveErr == nil {
			resolveErr = git.VerifyMerge(baseRef)
		}
		if resolveErr != nil {
			cleanupErr := git.AbortMerge()
			if abortErr != nil || cleanupErr != nil {
				return false, errors.Join(resolveErr, abortErr, cleanupErr)
			}
			return false, resolveErr
		}
		return true, nil
	}
	return true, nil
}

// mergeRef is the ref synchronization merges. In a worktree the base branch is
// normally checked out in the main checkout, so it cannot be moved without
// changing that checkout; the fetched remote-tracking ref is merged instead.
func mergeRef(base string, inWorktree bool) string {
	if inWorktree {
		return "origin/" + base
	}
	return base
}
