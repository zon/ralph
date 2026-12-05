package workspace

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/zon/ralph/internal/output"
)

func TestSetupOpenCodeCredentials(t *testing.T) {
	out := func() *output.Client {
		return output.NewClient(io.Discard, io.Discard, false)
	}

	t.Run("imports the mounted credentials", func(t *testing.T) {
		dir := t.TempDir()
		credentialsFile := filepath.Join(dir, "auth.json")
		require.NoError(t, os.WriteFile(credentialsFile, []byte(`[{"integrationID":"deepseek"}]`), 0644))

		var imported string
		err := setupOpenCodeCredentials(dir, out(), func(path string) error {
			imported = path
			return nil
		})
		require.NoError(t, err)
		assert.Equal(t, credentialsFile, imported)
	})

	t.Run("places nothing when the Secret has no credentials", func(t *testing.T) {
		called := false
		err := setupOpenCodeCredentials(t.TempDir(), out(), func(string) error {
			called = true
			return nil
		})
		require.NoError(t, err)
		assert.False(t, called, "OpenCode must not be invoked without a credentials document")
	})

	t.Run("places nothing when the mount is absent", func(t *testing.T) {
		called := false
		err := setupOpenCodeCredentials(filepath.Join(t.TempDir(), "missing-opencode"), out(), func(string) error {
			called = true
			return nil
		})
		require.NoError(t, err)
		assert.False(t, called, "OpenCode must not be invoked without an OpenCode mount")
	})

	t.Run("returns the import error", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`[{"integrationID":"deepseek"}]`), 0644))

		err := setupOpenCodeCredentials(dir, out(), func(string) error {
			return assert.AnError
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to import OpenCode credentials")
	})
}

func TestChdir(t *testing.T) {
	tmpDir := t.TempDir()
	err := Chdir(tmpDir)
	require.NoError(t, err)

	cwd, err := os.Getwd()
	require.NoError(t, err)
	require.Equal(t, tmpDir, cwd)
}

func TestChdirUpdatesPWD(t *testing.T) {
	t.Run("sets PWD to the new working directory", func(t *testing.T) {
		t.Setenv("PWD", "/stale/starting/directory")

		tmpDir := t.TempDir()
		require.NoError(t, Chdir(tmpDir))

		cwd, err := os.Getwd()
		require.NoError(t, err)
		assert.Equal(t, cwd, os.Getenv("PWD"), "PWD must track the working directory so child processes resolve it")
	})

	t.Run("leaves PWD untouched when the directory does not exist", func(t *testing.T) {
		t.Setenv("PWD", "/stale/starting/directory")

		require.Error(t, Chdir("/nonexistent/path/that/does/not/exist"))
		assert.Equal(t, "/stale/starting/directory", os.Getenv("PWD"))
	})
}

func TestChdirNonexistent(t *testing.T) {
	err := Chdir("/nonexistent/path/that/does/not/exist")
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to change directory")
}

func TestLink(t *testing.T) {
	out := output.NewClient(io.Discard, io.Discard, false)

	t.Run("creates the link when the path is absent", func(t *testing.T) {
		cwd := t.TempDir()
		workspaceDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "config.yaml"), []byte("data"), 0644))

		require.NoError(t, link(cwd, workspaceDir, "config.yaml", "", out))

		target, err := os.Readlink(filepath.Join(cwd, "config.yaml"))
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(workspaceDir, "config.yaml"), target)
	})

	t.Run("accepts an existing link to the same source", func(t *testing.T) {
		cwd := t.TempDir()
		workspaceDir := t.TempDir()
		src := filepath.Join(workspaceDir, "config.yaml")
		require.NoError(t, os.WriteFile(src, []byte("data"), 0644))
		linkPath := filepath.Join(cwd, "config.yaml")
		require.NoError(t, os.Symlink(src, linkPath))

		require.NoError(t, link(cwd, workspaceDir, "config.yaml", "", out))

		target, err := os.Readlink(linkPath)
		require.NoError(t, err)
		assert.Equal(t, src, target)
	})

	t.Run("rejects an existing regular file", func(t *testing.T) {
		cwd := t.TempDir()
		workspaceDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "config.yaml"), []byte("data"), 0644))
		require.NoError(t, os.WriteFile(filepath.Join(cwd, "config.yaml"), []byte("stale"), 0644))

		err := link(cwd, workspaceDir, "config.yaml", "", out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})

	t.Run("rejects an existing link to another source", func(t *testing.T) {
		cwd := t.TempDir()
		workspaceDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(workspaceDir, "config.yaml"), []byte("data"), 0644))
		other := filepath.Join(t.TempDir(), "other.yaml")
		require.NoError(t, os.WriteFile(other, []byte("other"), 0644))
		require.NoError(t, os.Symlink(other, filepath.Join(cwd, "config.yaml")))

		err := link(cwd, workspaceDir, "config.yaml", "", out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already exists")
	})

	t.Run("returns nothing to link when no destination is set", func(t *testing.T) {
		require.NoError(t, link(t.TempDir(), "/workspace", "", "", out))
	})

	t.Run("reports a missing source", func(t *testing.T) {
		err := link(t.TempDir(), "/workspace", filepath.Join(t.TempDir(), "missing"), "", out)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to stat source")
	})
}

func TestConstants(t *testing.T) {
	require.Equal(t, "/secrets/opencode", DefaultOpenCodeSecretsDir)
	require.Equal(t, "/workspace", DefaultWorkspaceDir)
	require.Equal(t, "/workspace/repo", DefaultWorkDir)
}

func setupBareRemoteRepo(t *testing.T) (remoteDir string) {
	t.Helper()

	remoteDir = t.TempDir()
	c := exec.Command("git", "init", "--bare")
	c.Dir = remoteDir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git init --bare: %s", out)

	workDir := t.TempDir()
	c = exec.Command("git", "clone", remoteDir, workDir)
	out, err = c.CombinedOutput()
	require.NoError(t, err, "git clone: %s", out)

	for _, args := range [][]string{
		{"config", "--local", "user.email", "test@example.com"},
		{"config", "--local", "user.name", "Test User"},
	} {
		c = exec.Command("git", args...)
		c.Dir = workDir
		out, err = c.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}

	require.NoError(t, os.WriteFile(filepath.Join(workDir, "README.md"), []byte("# main branch\n"), 0644))
	for _, args := range [][]string{
		{"add", "."},
		{"commit", "-m", "initial commit on main"},
		{"push", "origin", "HEAD"},
	} {
		c = exec.Command("git", args...)
		c.Dir = workDir
		out, err = c.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}

	for _, args := range [][]string{
		{"checkout", "-b", "feature/test"},
	} {
		c = exec.Command("git", args...)
		c.Dir = workDir
		out, err = c.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}

	require.NoError(t, os.WriteFile(filepath.Join(workDir, "feature.txt"), []byte("feature branch content\n"), 0644))
	for _, args := range [][]string{
		{"add", "."},
		{"commit", "-m", "add feature.txt on feature/test"},
		{"push", "origin", "HEAD"},
	} {
		c = exec.Command("git", args...)
		c.Dir = workDir
		out, err = c.CombinedOutput()
		require.NoError(t, err, "git %v: %s", args, out)
	}

	return remoteDir
}

func TestPrepareWorkspace(t *testing.T) {
	// Fix CWD in case an earlier test left it in a cleaned-up temp directory
	safeDir := t.TempDir()
	require.NoError(t, os.Chdir(safeDir))

	out := output.NewClient(os.Stdout, os.Stderr, false)

	t.Run("successfully checks out named branch", func(t *testing.T) {
		defer os.Chdir(safeDir)

		remoteDir := setupBareRemoteRepo(t)
		workDir := filepath.Join(t.TempDir(), "repo")

		err := PrepareWorkspace(out, remoteDir, "feature/test", workDir)
		require.NoError(t, err)

		_, err = os.Stat(filepath.Join(workDir, "feature.txt"))
		assert.NoError(t, err, "feature.txt should exist from the feature/test branch")

		cwd, err := os.Getwd()
		require.NoError(t, err)
		assert.Equal(t, workDir, cwd)
	})

	t.Run("falls back to default branch when named branch does not exist", func(t *testing.T) {
		defer os.Chdir(safeDir)

		remoteDir := setupBareRemoteRepo(t)
		workDir := filepath.Join(t.TempDir(), "repo")

		err := PrepareWorkspace(out, remoteDir, "nonexistent-branch", workDir)
		require.NoError(t, err)

		_, err = os.Stat(filepath.Join(workDir, "README.md"))
		assert.NoError(t, err, "README.md should exist from the default branch")

		cwd, err := os.Getwd()
		require.NoError(t, err)
		assert.Equal(t, workDir, cwd)
	})

	t.Run("returns error for invalid repo URL", func(t *testing.T) {
		defer os.Chdir(safeDir)

		workDir := filepath.Join(t.TempDir(), "repo")

		err := PrepareWorkspace(out, "/nonexistent/path/to/repo", "main", workDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to clone repository")
	})

	t.Run("returns error when the work dir cannot be inspected", func(t *testing.T) {
		defer os.Chdir(safeDir)

		workDir := filepath.Join(t.TempDir(), "repo\x00invalid")

		err := PrepareWorkspace(out, "/nonexistent/path/to/repo", "main", workDir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to check work dir")
	})
}
