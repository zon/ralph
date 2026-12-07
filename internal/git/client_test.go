package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/zon/ralph/internal/context"
	"github.com/zon/ralph/internal/git"
	orchestrationRun "github.com/zon/ralph/internal/orchestration/run"
	"github.com/zon/ralph/internal/output"
	"github.com/zon/ralph/internal/testutil"
)

func TestGitClientNew(t *testing.T) {
	ctx := context.NewContext()
	client := git.NewClient(ctx)
	require.NotNil(t, client)
	var _ orchestrationRun.GitClient = client
}

func TestGitClientBlockedFileExists(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	t.Run("returns false when no blocked.md exists", func(t *testing.T) {
		assert.False(t, client.BlockedFileExists())
	})

	t.Run("returns true when blocked.md exists in the working directory", func(t *testing.T) {
		blockedPath := filepath.Join(workDir, "blocked.md")
		require.NoError(t, os.WriteFile(blockedPath, []byte("blocked"), 0644))
		t.Cleanup(func() { require.NoError(t, os.Remove(blockedPath)) })
		assert.True(t, client.BlockedFileExists())
	})

	t.Run("resolves blocked.md relative to a repository subdirectory", func(t *testing.T) {
		subDir := filepath.Join(workDir, "sub")
		require.NoError(t, os.MkdirAll(subDir, 0755))
		t.Chdir(subDir)

		require.NoError(t, os.WriteFile(filepath.Join(workDir, "blocked.md"), []byte("blocked"), 0644))
		assert.False(t, client.BlockedFileExists(), "blocked.md at the repository root is not the agent's file")

		require.NoError(t, os.WriteFile("blocked.md", []byte("blocked"), 0644))
		assert.True(t, client.BlockedFileExists())
	})
}

func TestGitClientHasChanges(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	t.Run("returns false with clean working tree", func(t *testing.T) {
		assert.False(t, client.HasChanges())
	})

	t.Run("returns true after modifying a file", func(t *testing.T) {
		require.NoError(t, os.WriteFile("new.txt", []byte("content"), 0644))
		assert.True(t, client.HasChanges())
	})
}

func TestGitClientReportExists(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	t.Run("returns false when no report.md exists", func(t *testing.T) {
		assert.False(t, client.ReportExists())
	})

	t.Run("returns true when report.md exists", func(t *testing.T) {
		require.NoError(t, os.WriteFile("report.md", []byte("report content"), 0644))
		assert.True(t, client.ReportExists())
	})
}

func TestGitClientDiscardFeedback(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	t.Run("removes report.md and blocked.md and keeps code changes", func(t *testing.T) {
		require.NoError(t, os.WriteFile("README.md", []byte("# changed"), 0644))
		require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))
		require.NoError(t, os.WriteFile("report.md", []byte("stale report"), 0644))
		require.NoError(t, os.WriteFile("blocked.md", []byte("stale block"), 0644))

		require.NoError(t, client.DiscardFeedback())

		_, err := os.Stat("report.md")
		assert.True(t, os.IsNotExist(err), "report.md is removed")
		_, err = os.Stat("blocked.md")
		assert.True(t, os.IsNotExist(err), "blocked.md is removed")
		content, err := os.ReadFile("README.md")
		require.NoError(t, err)
		assert.Equal(t, "# changed", string(content), "the tracked code change is kept")
		_, err = os.Stat("newfile.txt")
		assert.NoError(t, err, "the untracked code change is kept")
	})

	t.Run("succeeds when no feedback files exist", func(t *testing.T) {
		require.NoError(t, client.DiscardFeedback())
	})
}

func TestGitClientCommitFromReport(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	client := git.NewClient(ctx)

	reportContent := "Implement requirement: adapter-git"
	require.NoError(t, os.WriteFile("report.md", []byte(reportContent), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitFromReport("test-slug")
	require.NoError(t, err)

	_, err = os.Stat("report.md")
	assert.True(t, os.IsNotExist(err), "report.md should be deleted after commit")
}

func TestGitClientCommitFromReportDoesNotCommitReportFile(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	client := git.NewClient(ctx)

	const report = "feat: add serializer\n\ncsv-export-IYAWN02\n"
	require.NoError(t, os.WriteFile("report.md", []byte(report), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitFromReport("test-slug")
	require.NoError(t, err)

	assert.NotContains(t, lsTreeFiles(t, workDir, "HEAD"), "report.md", "the commit tree must not contain report.md")
	assert.Contains(t, lsTreeFiles(t, workDir, "HEAD"), "newfile.txt", "the code change is committed")
	assert.Equal(t, strings.TrimRight(report, "\n"), lastCommitMessage(t, workDir), "the report is the commit message, verbatim")
	_, err = os.Stat("report.md")
	assert.True(t, os.IsNotExist(err), "report.md should be deleted after the commit")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the commit")
}

func TestGitClientCommitFromReportPreservesTrailer(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	client := git.NewClient(ctx)

	const trailer = "csv-export-IYAWN02"
	reportContent := "feat: add serializer\n\n" + trailer + "\n"
	require.NoError(t, os.WriteFile("report.md", []byte(reportContent), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitFromReport("test-slug")
	require.NoError(t, err)

	cmd := exec.Command("git", "log", "-1", "--format=%B")
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err)
	msg := strings.TrimRight(string(out), "\n")
	assert.Equal(t, strings.TrimRight(reportContent, "\n"), msg, "the report is committed verbatim, trailer included")
	assert.Equal(t, trailer, msg[strings.LastIndex(msg, "\n")+1:], "the completion trailer survives as the last line, neither appended to nor removed")
}

func TestGitClientCommitFromReportFailsWhenNoReport(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	err := client.CommitFromReport("test-slug")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "report.md")
}

func TestGitClientCommitFromReportCreatesEmptyCommitWhenNoChanges(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	client := git.NewClient(ctx)

	const report = "feat: no code needed\n\ncsv-export-7FhX6dT\n"
	require.NoError(t, os.WriteFile("report.md", []byte(report), 0644))

	err := client.CommitFromReport("test-slug")
	require.NoError(t, err)

	_, err = os.Stat("report.md")
	assert.True(t, os.IsNotExist(err), "report.md should be deleted after the empty commit")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the empty commit")
	assert.Equal(t, strings.TrimRight(report, "\n"), lastCommitMessage(t, workDir), "the report is the empty commit message, verbatim")
	assertTreesEqual(t, workDir, "HEAD", "HEAD^", "the commit is empty when no code was written")
}

func TestGitClientCommitFromBlocked(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	client := git.NewClient(context.NewContext())

	const blocked = "blocked: cannot reach the upstream API\n\nTried the documented endpoint and a fallback.\n"
	require.NoError(t, os.WriteFile("blocked.md", []byte(blocked), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitFromBlocked("test-slug")
	require.NoError(t, err)

	assert.Contains(t, lsTreeFiles(t, workDir, "HEAD"), "blocked.md", "blocked.md lands in the commit")
	assert.Contains(t, lsTreeFiles(t, workDir, "HEAD"), "newfile.txt", "the other change lands in the commit")
	assert.Equal(t, strings.TrimRight(blocked, "\n"), lastCommitMessage(t, workDir), "the blocked content is the commit message, verbatim")
	content, err := os.ReadFile("blocked.md")
	require.NoError(t, err, "blocked.md remains in the working tree")
	assert.Equal(t, blocked, string(content), "blocked.md is left untouched on disk")
}

func TestGitClientCommitFromReportAlsoCommitsBlockedFile(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	client := git.NewClient(context.NewContext())

	const report = "feat: partial work\n\ncsv-export-IYAWN02\n"
	require.NoError(t, os.WriteFile("report.md", []byte(report), 0644))
	require.NoError(t, os.WriteFile("blocked.md", []byte("blocked: stopped"), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitFromReport("test-slug")
	require.NoError(t, err)

	assert.Contains(t, lsTreeFiles(t, workDir, "HEAD"), "blocked.md", "blocked.md is committed alongside the report")
	assert.NotContains(t, lsTreeFiles(t, workDir, "HEAD"), "report.md", "report.md is not committed")
	assert.Equal(t, strings.TrimRight(report, "\n"), lastCommitMessage(t, workDir), "the report stays the commit message")
	_, err = os.Stat("blocked.md")
	assert.NoError(t, err, "blocked.md remains in the working tree")
}

func TestGitClientCommitIterationAndPush(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := git.NewClient(ctx)

	baseBranch := currentBranch(t, workDir)
	baseHead := revParse(t, workDir, "HEAD")

	require.NoError(t, client.SwitchToLoopBranch("fmt"), "the loop branch is switched to before the iteration runs")

	reportContent := "Implement requirement: adapter-git"
	require.NoError(t, os.WriteFile("report.md", []byte(reportContent), 0644))
	require.NoError(t, os.WriteFile("newfile.txt", []byte("change"), 0644))

	err := client.CommitIterationAndPush("fmt")
	require.NoError(t, err)

	assert.Equal(t, "loop-fmt", currentBranch(t, workDir), "the client switches to the loop branch")
	assert.Equal(t, revParse(t, workDir, "HEAD"), revParse(t, workDir, "origin/loop-fmt"), "the iteration commit is pushed to the loop branch")
	assert.Equal(t, baseHead, revParse(t, workDir, baseBranch), "the base branch still points at its original HEAD, so the loop branch was created from it")
	_, err = os.Stat("report.md")
	assert.True(t, os.IsNotExist(err), "report.md should be deleted after the iteration commit")
	assert.Equal(t, reportContent, lastCommitMessage(t, workDir), "the last commit message is the report content")
	assert.NotContains(t, lsTreeFiles(t, workDir, "origin/loop-fmt"), "report.md", "the pushed loop branch tree must not contain report.md")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the iteration commit")
}

func TestGitClientCommitIterationAndPushReusesExistingBranch(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := git.NewClient(ctx)

	require.NoError(t, client.SwitchToLoopBranch("fmt"), "the loop branch is switched to before the iterations run")

	firstReport := "iteration one"
	require.NoError(t, os.WriteFile("report.md", []byte(firstReport), 0644))
	require.NoError(t, os.WriteFile("file1.txt", []byte("one"), 0644))
	require.NoError(t, client.CommitIterationAndPush("fmt"))

	secondReport := "iteration two"
	require.NoError(t, os.WriteFile("report.md", []byte(secondReport), 0644))
	require.NoError(t, os.WriteFile("file2.txt", []byte("two"), 0644))

	err := client.CommitIterationAndPush("fmt")
	require.NoError(t, err)

	assert.Equal(t, "loop-fmt", currentBranch(t, workDir), "the client stays on the loop branch")
	assert.Equal(t, revParse(t, workDir, "HEAD"), revParse(t, workDir, "origin/loop-fmt"), "the second iteration commit is pushed to the loop branch")
	assert.Equal(t, secondReport, lastCommitMessage(t, workDir), "the last commit message is the second report content")
	assert.NotContains(t, lsTreeFiles(t, workDir, "origin/loop-fmt"), "report.md", "the pushed loop branch tree must not contain report.md")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the iteration commit")
}

func TestGitClientCommitIterationAndPushFailsWhenNoReport(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)

	client := git.NewClient(context.NewContext())

	err := client.CommitIterationAndPush("fmt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "report.md")
}

func TestGitClientCommitIterationAndPushCreatesEmptyCommitWhenNoChanges(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := git.NewClient(ctx)

	baseHead := revParse(t, workDir, "HEAD")
	require.NoError(t, client.SwitchToLoopBranch("fmt"), "the loop branch is switched to before the iteration runs")

	const report = "feat: no code needed\n\nloop-fmt-0\n"
	require.NoError(t, os.WriteFile("report.md", []byte(report), 0644))

	err := client.CommitIterationAndPush("fmt")
	require.NoError(t, err)

	assert.Equal(t, revParse(t, workDir, "HEAD"), revParse(t, workDir, "origin/loop-fmt"), "the empty iteration commit is pushed to the loop branch")
	assert.Equal(t, baseHead, revParse(t, workDir, "main"), "the base branch still points at its original HEAD, so the loop branch was created from it")
	_, err = os.Stat("report.md")
	assert.True(t, os.IsNotExist(err), "report.md should be deleted after the empty commit")
	assert.Equal(t, strings.TrimRight(report, "\n"), lastCommitMessage(t, workDir), "the last commit message is the report content, verbatim")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the empty commit")
	assertTreesEqual(t, workDir, "HEAD", "HEAD^", "the iteration commit is empty when no code was written")
}

func TestGitClientSwitchToLoopBranch(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	ctx := context.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := git.NewClient(ctx)

	require.NoError(t, client.SwitchToLoopBranch("fmt"))
	assert.Equal(t, "loop-fmt", currentBranch(t, workDir), "the client switches to the loop branch, creating it from the current branch")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree stays clean during the switch")
}

// TestGitClientSwitchToLoopBranchReusesDivergedRemoteBranch reproduces the
// failure that stashing could not fix: the loop branch from a prior run has
// diverged from the base branch and the agent's edits differ from it. Because
// the switch happens before the agent runs, the divergent loop branch checks
// out cleanly, the agent edits on the loop branch itself, and the iteration
// commits on top of the prior work.
func TestGitClientSwitchToLoopBranchReusesDivergedRemoteBranch(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	require.NoError(t, os.WriteFile("note.txt", []byte("hello world"), 0644))
	require.NoError(t, git.StageFile("note.txt"))
	require.NoError(t, git.Commit("chore: add note.txt"))
	_, err := git.Push(nil, "main")
	require.NoError(t, err)

	require.NoError(t, git.CreateBranch("loop-fmt"))
	require.NoError(t, os.WriteFile("note.txt", []byte("diverged state"), 0644))
	require.NoError(t, git.StageFile("note.txt"))
	require.NoError(t, git.Commit("chore: prior run edits"))
	_, err = git.Push(nil, "loop-fmt")
	require.NoError(t, err)
	require.NoError(t, git.CheckoutBranch("main"))

	ctx := context.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := git.NewClient(ctx)

	require.NoError(t, client.SwitchToLoopBranch("fmt"), "the divergent loop branch switches in cleanly")
	assert.Equal(t, "loop-fmt", currentBranch(t, workDir))
	content, err := os.ReadFile("note.txt")
	require.NoError(t, err)
	assert.Equal(t, "diverged state", string(content), "the loop branch's own state is checked out")

	require.NoError(t, os.WriteFile("report.md", []byte("iteration report"), 0644))
	require.NoError(t, os.WriteFile("note.txt", []byte("diverged state with agent edit"), 0644))
	require.NoError(t, client.CommitIterationAndPush("fmt"))

	assert.Equal(t, revParse(t, workDir, "HEAD"), revParse(t, workDir, "origin/loop-fmt"), "the iteration commit is pushed to the loop branch")
	assert.Equal(t, "iteration report", lastCommitMessage(t, workDir), "the last commit message is the report content")
	assert.Empty(t, gitStatusPorcelain(t, workDir), "the working tree must be clean after the iteration commit")
}

func TestGitClientCommitProjectRemovalPushesToRemote(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)
	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	setupLocalRemote(t, workDir)

	projectPath := "projects/test-project.yaml"
	require.NoError(t, os.MkdirAll(filepath.Dir(projectPath), 0755))
	require.NoError(t, os.WriteFile(projectPath, []byte("slug: test-project\n"), 0644))
	require.NoError(t, git.StageFile(projectPath))
	require.NoError(t, git.Commit("chore: add project"))
	_, err := git.Push(nil, "main")
	require.NoError(t, err)

	require.NoError(t, os.Remove(projectPath))
	require.NoError(t, git.StageFile(projectPath))

	client := git.NewClient(context.NewContext())
	require.NoError(t, client.CommitProjectRemoval(projectPath))

	assert.Equal(t, "chore: clean up completed project projects/test-project.yaml", lastCommitMessage(t, workDir))
	assert.Equal(t, revParse(t, workDir, "HEAD"), revParse(t, workDir, "origin/main"), "the cleanup commit is pushed to the remote")
}

func revParse(t *testing.T, dir, ref string) string {
	t.Helper()
	c := exec.Command("git", "rev-parse", ref)
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git rev-parse %s", ref)
	return strings.TrimSpace(string(out))
}

func assertTreesEqual(t *testing.T, dir, refA, refB string, msgAndArgs ...interface{}) {
	t.Helper()
	assert.Equal(t, revParseTree(t, dir, refA), revParseTree(t, dir, refB), msgAndArgs...)
}

func revParseTree(t *testing.T, dir, ref string) string {
	t.Helper()
	c := exec.Command("git", "rev-parse", ref+"^{tree}")
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git rev-parse %s^{tree}", ref)
	return strings.TrimSpace(string(out))
}

func currentBranch(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git rev-parse --abbrev-ref HEAD failed")
	return strings.TrimSpace(string(out))
}

func lastCommitMessage(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "log", "-1", "--format=%B")
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git log failed")
	return strings.TrimSpace(string(out))
}

func setupLocalRemote(t *testing.T, dir string) {
	t.Helper()
	bareDir := t.TempDir()

	c := exec.Command("git", "init", "--bare", bareDir)
	c.Dir = dir
	require.NoError(t, c.Run())

	c = exec.Command("git", "remote", "add", "origin", bareDir)
	c.Dir = dir
	require.NoError(t, c.Run())

	c = exec.Command("git", "push", "--set-upstream", "origin", "main")
	c.Dir = dir
	require.NoError(t, c.Run())
}

func lsTreeFiles(t *testing.T, dir, ref string) string {
	t.Helper()
	c := exec.Command("git", "ls-tree", "-r", ref, "--name-only")
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git ls-tree -r %s --name-only", ref)
	return string(out)
}

func gitStatusPorcelain(t *testing.T, dir string) string {
	t.Helper()
	c := exec.Command("git", "status", "--porcelain")
	c.Dir = dir
	out, err := c.CombinedOutput()
	require.NoError(t, err, "git status --porcelain failed")
	return string(out)
}
