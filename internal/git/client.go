package git

import (
	"fmt"
	"os"

	"github.com/zon/ralph/internal/context"
)

type Client struct {
	ctx *context.Context
}

func NewClient(ctx *context.Context) *Client {
	return &Client{ctx: ctx}
}

func (a *Client) SwitchToBranch(slug string) error {
	return ValidateGitStateAndSwitchBranch(a.ctx, slug)
}

// SwitchToLoopBranch switches to the loop-<slug> branch before the loop's
// agent passes run, creating it from the current branch when it does not
// exist. It mirrors SwitchToBranch for project runs: the branch is resolved
// before any AI work begins, so the agent reviews the loop branch's own state
// and iteration commits never have to move edits across a diverged branch.
func (a *Client) SwitchToLoopBranch(slug string) error {
	return ValidateGitStateAndSwitchBranch(a.ctx, LoopBranch(slug))
}

// BlockedFileExists reports whether the agent left blocked.md in the working
// directory. It resolves the file relative to the process working directory,
// like ReportExists and CommitFromBlocked, because the agent writes blocked.md
// beside report.md in its working directory.
func (a *Client) BlockedFileExists() bool {
	_, err := os.Stat("blocked.md")
	return err == nil
}

func (a *Client) HasChanges() bool {
	return HasUncommittedChanges()
}

// StageAll stages every change in the working tree, including untracked files,
// so a caller that inspects the staged diff sees the whole iteration's changes.
func (a *Client) StageAll() error {
	return StageAll()
}

// DiscardFeedback removes the feedback files an agent leaves behind, report.md
// and blocked.md. report.md is ignored by git. A failed iteration keeps its
// working-tree code changes, but the next iteration must not commit the stale
// report as its message or treat the stale block as current. Ralph therefore
// removes both files before it continues.
func (a *Client) DiscardFeedback() error {
	for _, name := range []string{"report.md", "blocked.md"} {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to remove %s: %w", name, err)
		}
	}
	return nil
}

func (a *Client) ReportExists() bool {
	_, err := os.Stat("report.md")
	return err == nil
}

// CommitIterationAndPush commits the iteration's changes with the report
// content as the commit message and pushes the loop branch. When the working
// tree has no changes it creates an empty commit, so a completion trailer in
// the report is recorded even when no code was written. The caller switches to
// the loop branch first via SwitchToLoopBranch, so this method never switches
// branches while the agent's edits are uncommitted. It removes report.md
// before the commit so it never lands on the loop branch and the working tree
// stays clean.
func (a *Client) CommitIterationAndPush(slug string) error {
	data, err := os.ReadFile("report.md")
	if err != nil {
		return fmt.Errorf("failed to read report.md: %w", err)
	}
	if err := os.Remove("report.md"); err != nil {
		return fmt.Errorf("failed to remove report.md: %w", err)
	}
	owner, repo := a.ctx.RepoOwnerAndName()
	return CommitChangesAllowEmpty(a.ctx.IsWorkflowExecution(), owner, repo, string(data))
}

// CommitFromReport commits the iteration's changes with the report content as
// the commit message, creating an empty commit when the working tree has no
// changes. It removes report.md before the commit so the file is never
// included in the commit, in both the code-changing and empty-commit paths.
func (a *Client) CommitFromReport(slug string) error {
	data, err := os.ReadFile("report.md")
	if err != nil {
		return fmt.Errorf("failed to read report.md: %w", err)
	}
	if err := os.Remove("report.md"); err != nil {
		return fmt.Errorf("failed to remove report.md: %w", err)
	}
	message := string(data)
	owner, repo := a.ctx.RepoOwnerAndName()
	if err := CommitChangesAllowEmpty(a.ctx.IsWorkflowExecution(), owner, repo, message); err != nil {
		return err
	}
	return nil
}

// CommitFromBlocked commits the iteration's changes with the blocked.md
// content as the commit message, so a blocked iteration never invokes the
// changelog agent. It leaves blocked.md in the working tree, so the next check
// for the blocked state still finds it and a resumed run sees why the agent
// stopped.
func (a *Client) CommitFromBlocked(slug string) error {
	data, err := os.ReadFile("blocked.md")
	if err != nil {
		return fmt.Errorf("failed to read blocked.md: %w", err)
	}
	owner, repo := a.ctx.RepoOwnerAndName()
	return CommitChangesAllowEmpty(a.ctx.IsWorkflowExecution(), owner, repo, string(data))
}

func (a *Client) CurrentBranch() (string, error) {
	return GetCurrentBranch()
}

// HeadCommit returns the commit hash at the current branch tip.
func (a *Client) HeadCommit() (string, error) {
	return HeadCommit()
}

// CheckoutBranch switches the checkout to the named branch.
func (a *Client) CheckoutBranch(name string) error {
	return CheckoutBranch(name)
}

// RenameBranch renames a local branch without changing the working tree.
func (a *Client) RenameBranch(oldName, newName string) error {
	return RenameBranch(oldName, newName)
}

// HasCommitsAhead reports whether the current branch has commits the given base
// branch does not, so a run can tell whether opening a pull request is
// meaningful.
func (a *Client) HasCommitsAhead(base string) (bool, error) {
	messages, err := CommitMessages(base)
	if err != nil {
		return false, err
	}
	return len(messages) > 0, nil
}

// FetchBranch fetches the given branch from origin, updating the local branch.
func (a *Client) FetchBranch(branch string) error {
	return FetchBranch(branch)
}

// NeedsMerge reports whether the current branch is behind the given branch.
func (a *Client) NeedsMerge(branch string) (bool, error) {
	return NeedsMerge(branch)
}

// Merge merges the given branch into the current branch.
func (a *Client) Merge(branch string) error {
	return Merge(branch)
}

// AbortMerge aborts an in-progress merge.
func (a *Client) AbortMerge() error {
	return AbortMerge()
}

// VerifyMerge checks that the AI agent committed the resolved merge and left a
// clean working tree containing the base branch.
func (a *Client) VerifyMerge(branch string) error {
	return VerifyMerge(branch)
}

// Push pushes the current branch to the remote so a pre-pull-request base-branch
// merge lands before the pull request is opened.
func (a *Client) Push() error {
	owner, repo := a.ctx.RepoOwnerAndName()
	return PullAndPush(a.ctx.IsWorkflowExecution(), owner, repo)
}

func (a *Client) CommitMessages(base string) ([]string, error) {
	return CommitMessages(base)
}

// GetCommitLog returns the commits on the current branch that are not on the
// base branch, formatted with their short hash and full message.
func (a *Client) GetCommitLog(base string, limit int) (string, error) {
	return GetCommitLog(base, limit)
}

func (a *Client) IsBranchSyncedWithRemote(branch string) error {
	return IsBranchSyncedWithRemote(branch)
}

func (a *Client) CommitProjectRemoval(path string) error {
	if err := CommitProjectRemoval(path); err != nil {
		return err
	}
	return a.pushAfterCommit()
}

// pushAfterCommit pushes the current branch after a pre-PR cleanup commit so
// the cleanup lands on the remote before the pull request is opened, matching
// how iteration commits are pushed by CommitChanges.
func (a *Client) pushAfterCommit() error {
	owner, repo := a.ctx.RepoOwnerAndName()
	return PullAndPush(a.ctx.IsWorkflowExecution(), owner, repo)
}
