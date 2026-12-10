package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type AuthConfig struct {
	Owner string
	Repo  string
}

var ErrWorkflowPermission = errors.New("push rejected: the GitHub token requires the `workflow` scope or the Workflows permission to push workflow files")

func isWorkflowPermissionError(output string) bool {
	return strings.Contains(output, "refusing to allow a GitHub App to create or update workflow") ||
		strings.Contains(output, "refusing to allow an OAuth App to create or update workflow") ||
		strings.Contains(output, "without `workflows` permission") ||
		strings.Contains(output, "without `workflow` scope")
}

type GitAuthConfigurator interface {
	ConfigureGitAuth(ctx context.Context, owner, repo, secretsDir string) error
	DefaultSecretsDir() string
}

var authConfigurator GitAuthConfigurator

func SetAuthConfigurator(ac GitAuthConfigurator) {
	authConfigurator = ac
}

func Fetch(auth *AuthConfig) error {
	if err := configureAuth(auth); err != nil {
		return fmt.Errorf("failed to configure git auth: %w", err)
	}

	_, err := runGit("fetch", "origin")
	if err != nil {
		return fmt.Errorf("failed to fetch from remote: %w", err)
	}

	return nil
}

func PullRebase(auth *AuthConfig) error {
	if err := configureAuth(auth); err != nil {
		return fmt.Errorf("failed to configure git auth: %w", err)
	}

	branch, err := GetCurrentBranch()
	if err != nil {
		return fmt.Errorf("failed to get current branch for pull: %w", err)
	}

	exists, err := RemoteBranchExists(branch)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	// A rebase that was already running belongs to the user. Its index still
	// holds unmerged entries, so committing here would mark the conflict files
	// resolved and fold their conflict markers into the rebase as a stray
	// commit. Leave it untouched and let the pull fail.
	rebaseAlreadyRunning := rebaseInProgress()
	if !rebaseAlreadyRunning {
		// git pull --rebase aborts when the worktree has uncommitted changes. A
		// sub-process of the agent can still be writing tracked files when we get
		// here, so sweep anything left over into a commit before pulling.
		if err := CommitWorkingTree(workingTreeCommitMessage); err != nil {
			return fmt.Errorf("failed to commit working tree before pull: %w", err)
		}
	}

	// When the remote tip is already in local history there is nothing to
	// integrate. Rebasing anyway would flatten any merge commit the agent made,
	// such as a merge of the base branch, and replay the base branch's commits
	// one at a time, raising the conflicts the merge already resolved.
	if !rebaseAlreadyRunning {
		upToDate, err := remoteTipIsAncestor(branch)
		if err != nil {
			return err
		}
		if upToDate {
			return nil
		}
	}

	// A pull that stops on a conflict leaves conflict markers and a detached
	// HEAD behind, which breaks every later git step, so abort the rebase this
	// pull started. --rebase=merges keeps merge commits instead of flattening
	// them.
	_, err = runGit("pull", "--rebase=merges", "origin", branch)
	if err != nil {
		if !rebaseAlreadyRunning {
			_, _ = runGit("rebase", "--abort")
		}
		return fmt.Errorf("failed to pull --rebase: %w", err)
	}

	return nil
}

// remoteTipIsAncestor fetches the remote branch and reports whether its tip is
// already reachable from HEAD, so local history only adds to the remote.
func remoteTipIsAncestor(branch string) (bool, error) {
	if _, err := runGit("fetch", "origin", branch); err != nil {
		return false, fmt.Errorf("failed to fetch %s before pull: %w", branch, err)
	}
	_, err := runGit("merge-base", "--is-ancestor", "FETCH_HEAD", "HEAD")
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("failed to compare %s with HEAD: %w", branch, err)
}

// rebaseInProgress reports whether a rebase stopped part-way and can be
// aborted.
func rebaseInProgress() bool {
	for _, dir := range []string{"rebase-merge", "rebase-apply"} {
		path, err := runGit("rev-parse", "--git-path", dir)
		if err != nil {
			return false
		}
		if _, err := os.Stat(path); err == nil {
			return true
		}
	}
	return false
}

func RemoteURL() (string, error) {
	remoteURL, err := runGit("config", "--get", "remote.origin.url")
	if err != nil {
		return "", fmt.Errorf("failed to get remote URL: %w", err)
	}
	return remoteURL, nil
}

func Push(auth *AuthConfig, branch string) (string, error) {
	if err := configureAuth(auth); err != nil {
		return "", fmt.Errorf("failed to configure git auth: %w", err)
	}

	branchToPush := branch
	if branchToPush == "" {
		var err error
		branchToPush, err = GetCurrentBranch()
		if err != nil {
			return "", fmt.Errorf("failed to get current branch: %w", err)
		}
	}

	if !hasCommits() {
		return "", fmt.Errorf("no commits to push on branch '%s'", branchToPush)
	}

	output, err := runGit("push", "--set-upstream", "origin", branchToPush)
	if err != nil {
		if isWorkflowPermissionError(output) {
			return "", fmt.Errorf("%w (output: %s)", ErrWorkflowPermission, output)
		}
		return "", fmt.Errorf("failed to push branch '%s': %w", branchToPush, err)
	}

	return RemoteURL()
}

func Clone(url, branch, dir string) error {
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "-b", branch)
	}
	args = append(args, url, dir)

	_, err := runGit(args...)
	if err != nil {
		return fmt.Errorf("failed to clone repository %s: %w", url, err)
	}
	return nil
}

func configureAuth(auth *AuthConfig) error {
	if auth == nil || authConfigurator == nil {
		return nil
	}
	return authConfigurator.ConfigureGitAuth(context.Background(), auth.Owner, auth.Repo, authConfigurator.DefaultSecretsDir())
}

func PullAndPush(isWorkflow bool, owner, repo string) error {
	var auth *AuthConfig
	if isWorkflow {
		auth = &AuthConfig{Owner: owner, Repo: repo}
	}

	if err := PullRebase(auth); err != nil {
		return fmt.Errorf("failed to pull before push: %w", err)
	}

	branch, err := GetCurrentBranch()
	if err != nil {
		return fmt.Errorf("failed to get current branch for push: %w", err)
	}

	if _, err := Push(auth, branch); err != nil {
		return err
	}

	return nil
}

func FetchBranch(branch string) error {
	_, err := runGit("fetch", "origin", branch+":"+branch)
	if err != nil {
		_, err = runGit("fetch", "origin", branch)
		if err != nil {
			return fmt.Errorf("failed to fetch branch %s: %w", branch, err)
		}
	}
	return nil
}
