package cmd

import (
	"fmt"
	"os"
	"os/exec"

	execcontext "github.com/zon/ralph/internal/context"
	orchestrationCommand "github.com/zon/ralph/internal/orchestration/command"
	"github.com/zon/ralph/internal/output"
)

type WorkflowCommandCmd struct {
	Repo        string   `help:"GitHub repository (owner/repo)" required:""`
	CloneBranch string   `help:"Branch to clone" name:"clone"`
	BotName     string   `help:"Git user name for commits" default:"ralph-zon[bot]"`
	BotEmail    string   `help:"Git user email for commits" default:"ralph-zon[bot]@users.noreply.github.com"`
	Verbose     bool     `help:"Enable verbose logging" default:"false"`
	Command     []string `arg:"" name:"command" help:"Command tokens to run directly by default, or one shell command string with --shell (-s)" required:""`
	Shell       bool     `help:"Run one shell command string through sh -c instead of executing tokens directly" short:"s" default:"false"`
}

func (w *WorkflowCommandCmd) Run() error {
	ctx := createExecutionContext()
	ctx.SetVerbose(w.Verbose)
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, w.Verbose))
	ctx.SetNoNotify(true)
	ctx.SetWorkflowExecution(true)

	cloneBranch := w.CloneBranch
	if cloneBranch == "" {
		cloneBranch = os.Getenv("GIT_BRANCH")
	}

	cmd := newOrchestrationWorkflowCommandCmd(ctx)
	flags := orchestrationCommand.WorkflowCommandFlags{
		Repo:        w.Repo,
		CloneBranch: cloneBranch,
		BotName:     w.BotName,
		BotEmail:    w.BotEmail,
		Command:     w.Command,
		Shell:       w.Shell,
	}
	return cmd.Run(flags)
}

func newOrchestrationWorkflowCommandCmd(ctx *execcontext.Context) *orchestrationCommand.WorkflowCommandCmd {
	return orchestrationCommand.NewWorkflowCommandCmd(
		&workspaceSetupAdapter{ctx: ctx},
		&workflowCommandExecClient{},
	)
}

// ---------------------------------------------------------------------------
// workflowCommandExecClient implements orchestration/command.ExecClient
// ---------------------------------------------------------------------------

type workflowCommandExecClient struct {
	command func(name string, arg ...string) *exec.Cmd
	run     func(*exec.Cmd) error
}

func (c *workflowCommandExecClient) Run(command []string, shell bool) error {
	if len(command) == 0 {
		return fmt.Errorf("command cannot be empty")
	}
	var cmd *exec.Cmd
	if shell {
		cmd = c.newCommand("sh", "-c", command[0])
	} else {
		cmd = c.newCommand(command[0], command[1:]...)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := c.runCommand(cmd); err != nil {
		return fmt.Errorf("command failed: %w", err)
	}
	return nil
}

func (c *workflowCommandExecClient) newCommand(name string, arg ...string) *exec.Cmd {
	if c.command != nil {
		return c.command(name, arg...)
	}
	return exec.Command(name, arg...)
}

func (c *workflowCommandExecClient) runCommand(cmd *exec.Cmd) error {
	if c.run != nil {
		return c.run(cmd)
	}
	return cmd.Run()
}
