package command

import (
	"errors"
	"strings"

	wksp "github.com/zon/ralph/internal/orchestration/workspace"
)

var (
	ErrMissingCommand      = errors.New("command cannot be empty")
	ErrInvalidShellCommand = errors.New("shell mode requires exactly one non-empty command string")
)

type WorkspaceSetupClient interface {
	Setup(flags wksp.WorkspaceFlags) error
}

type ExecClient interface {
	Run(command []string, shell bool) error
}

func NewWorkflowCommandCmd(workspace WorkspaceSetupClient, exec ExecClient) *WorkflowCommandCmd {
	return &WorkflowCommandCmd{
		workspace: workspace,
		exec:      exec,
	}
}

type WorkflowCommandCmd struct {
	workspace WorkspaceSetupClient
	exec      ExecClient
}

type WorkflowCommandFlags struct {
	Repo        string
	CloneBranch string
	BotName     string
	BotEmail    string
	Command     []string
	Shell       bool
}

func (f WorkflowCommandFlags) WorkspaceFlags() wksp.WorkspaceFlags {
	return wksp.WorkspaceFlags{
		Repo:        f.Repo,
		CloneBranch: f.CloneBranch,
		BotName:     f.BotName,
		BotEmail:    f.BotEmail,
	}
}

func (w *WorkflowCommandCmd) Run(flags WorkflowCommandFlags) error {
	if err := validateCommand(flags.Command, flags.Shell); err != nil {
		return err
	}
	if err := w.workspace.Setup(flags.WorkspaceFlags()); err != nil {
		return err
	}
	return w.exec.Run(flags.Command, flags.Shell)
}

type WorkflowClient interface {
	Submit(command []string, shell bool) (string, error)
	StreamLogs(workflowName string) error
}

func NewCommandCmd(workflow WorkflowClient) *CommandCmd {
	return &CommandCmd{
		workflow: workflow,
	}
}

type CommandCmd struct {
	workflow WorkflowClient
}

type CommandFlags struct {
	Command  []string
	Shell    bool
	NoFollow bool
}

func (c *CommandCmd) Run(flags CommandFlags) error {
	if err := validateCommand(flags.Command, flags.Shell); err != nil {
		return err
	}
	workflowName, err := c.workflow.Submit(flags.Command, flags.Shell)
	if err != nil {
		return err
	}
	if flags.NoFollow {
		return nil
	}
	return c.workflow.StreamLogs(workflowName)
}

func validateCommand(command []string, shell bool) error {
	if shell {
		if len(command) != 1 || strings.TrimSpace(command[0]) == "" {
			return ErrInvalidShellCommand
		}
		return nil
	}
	if len(command) == 0 {
		return ErrMissingCommand
	}
	return nil
}
