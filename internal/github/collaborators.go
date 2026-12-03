package github

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func (g *GH) ListCollaborators(ctx context.Context, owner, repo string) ([]string, error) {
	if err := validateRepoCoordinate(owner, repo); err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, "gh", "api",
		fmt.Sprintf("repos/%s/%s/collaborators", owner, repo),
		"--paginate",
		"--jq", ".[].login",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("failed to list collaborators for %s/%s: %w (stderr: %s)",
			owner, repo, err, stderr.String())
	}

	var logins []string
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			logins = append(logins, line)
		}
	}
	return logins, nil
}

// validateRepoCoordinate rejects owner and repo values that could change the
// gh api endpoint. Only characters GitHub permits in owner and repository
// names are accepted, so names cannot inject path segments, query strings, or
// absolute URLs.
func validateRepoCoordinate(owner, repo string) error {
	if !validGitHubName(owner) {
		return fmt.Errorf("invalid repository owner %q", owner)
	}
	if !validGitHubName(repo) {
		return fmt.Errorf("invalid repository name %q", repo)
	}
	return nil
}

func validGitHubName(name string) bool {
	if name == "" || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}
