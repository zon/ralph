package command

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkflowCommandRunMissingCommandAbortsBeforeWorkspace(t *testing.T) {
	cmd := workflowCommand.withMocks()
	err := cmd.Run(flags.withNoCommand())
	require.Error(t, err)
	require.False(t, workspace.setupCalled())
}

func TestWorkflowCommandRunWorkspaceFailureAbortsEarly(t *testing.T) {
	cmd := workflowCommand.withMocks(
		workflowCommand.withWorkspace(workspace.thatFailsSetup()),
	)
	err := cmd.Run(flags.any())
	require.Error(t, err)
	require.False(t, exec.runCalled())
}

func TestWorkflowCommandRunExecutesCommandAfterWorkspace(t *testing.T) {
	cmd := workflowCommand.withMocks()
	err := cmd.Run(flags.any())
	require.NoError(t, err)
	require.True(t, exec.runCalled())
	require.False(t, exec.ranShell(), "tokens run directly by default")
}

func TestWorkflowCommandRunShellPassesCommandThroughShellMode(t *testing.T) {
	cmd := workflowCommand.withMocks()
	err := cmd.Run(flags.withShell("echo hello | tr a-z A-Z && echo done"))
	require.NoError(t, err)
	require.True(t, exec.runCalled())
	require.True(t, exec.ranShell(), "shell mode reaches the executor")
}

func TestWorkflowCommandRunReturnsExecutorFailure(t *testing.T) {
	cmd := workflowCommand.withMocks(
		workflowCommand.withExec(exec.thatFailsRun()),
	)
	err := cmd.Run(flags.withShell("exit 7"))
	require.ErrorIs(t, err, errMock, "a non-zero command exit fails the workflow command")
}

func TestWorkflowCommandRunRejectsInvalidShellCommand(t *testing.T) {
	tests := []struct {
		name    string
		command []string
	}{
		{name: "missing command"},
		{name: "empty command", command: []string{""}},
		{name: "blank command", command: []string{"   "}},
		{name: "multiple arguments", command: []string{"echo", "hello"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := workflowCommand.withMocks()
			err := cmd.Run(flags.withShell(tt.command...))
			require.ErrorIs(t, err, ErrInvalidShellCommand)
			require.False(t, workspace.setupCalled(), "validation fails before workspace setup")
			require.False(t, exec.runCalled(), "validation fails before execution")
		})
	}
}

func TestCommandRunMissingCommandReturnsError(t *testing.T) {
	cmd := command.withMocks()
	err := cmd.Run(cmdFlags.withNoCommand())
	require.Error(t, err)
	require.False(t, workflow.submitCalled())
}

func TestCommandRunSubmitsWorkflow(t *testing.T) {
	cmd := command.withMocks()
	err := cmd.Run(cmdFlags.any())
	require.NoError(t, err)
	require.True(t, workflow.submitCalled())
	require.False(t, workflow.submittedShell(), "tokens submit directly by default")
}

func TestCommandRunShellSubmitsShellMode(t *testing.T) {
	cmd := command.withMocks()
	err := cmd.Run(cmdFlags.withShell("echo hello && echo world"))
	require.NoError(t, err)
	require.True(t, workflow.submitCalled())
	require.True(t, workflow.submittedShell(), "shell mode reaches the workflow submission")
}

func TestCommandRunRejectsInvalidShellCommandBeforeSubmit(t *testing.T) {
	tests := []struct {
		name    string
		command []string
	}{
		{name: "missing command"},
		{name: "empty command", command: []string{""}},
		{name: "blank command", command: []string{"   "}},
		{name: "multiple arguments", command: []string{"echo", "hello"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := command.withMocks()
			err := cmd.Run(cmdFlags.withShell(tt.command...))
			require.ErrorIs(t, err, ErrInvalidShellCommand)
			require.False(t, workflow.submitCalled(), "validation fails before submission")
		})
	}
}

func TestCommandRunStreamsLogsByDefault(t *testing.T) {
	cmd := command.withMocks()
	err := cmd.Run(cmdFlags.any())
	require.NoError(t, err)
	require.True(t, workflow.streamLogsCalled())
}

func TestCommandRunNoFollowSkipsLogStreaming(t *testing.T) {
	cmd := command.withMocks()
	err := cmd.Run(cmdFlags.withNoFollow())
	require.NoError(t, err)
	require.True(t, workflow.submitCalled())
	require.False(t, workflow.streamLogsCalled())
}

func TestCommandRunReturnsFollowedFailure(t *testing.T) {
	cmd := command.withMocks(
		command.withWorkflow(workflow.thatFailsStreamLogs()),
	)
	err := cmd.Run(cmdFlags.withShell("exit 7"))
	require.ErrorIs(t, err, errMock, "a failed followed workflow fails ralph command")
	require.True(t, workflow.streamLogsCalled())
}
