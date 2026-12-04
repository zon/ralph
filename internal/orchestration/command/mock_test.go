package command

import (
	wksp "github.com/zon/ralph/internal/orchestration/workspace"
)

var errMock = &mockError{"mock error"}

type mockError struct{ msg string }

func (e *mockError) Error() string { return e.msg }

type mockWorkspaceSetupClient struct {
	setupFunc   func(wksp.WorkspaceFlags) error
	setupCalled bool
}

func (m *mockWorkspaceSetupClient) Setup(flags wksp.WorkspaceFlags) error {
	m.setupCalled = true
	if m.setupFunc != nil {
		return m.setupFunc(flags)
	}
	return nil
}

type mockExecClient struct {
	runFunc   func([]string, bool) error
	runCalled bool
	runTokens []string
	runShell  bool
}

func (m *mockExecClient) Run(command []string, shell bool) error {
	m.runCalled = true
	m.runTokens = command
	m.runShell = shell
	if m.runFunc != nil {
		return m.runFunc(command, shell)
	}
	return nil
}

var mockWksp *mockWorkspaceSetupClient
var mockExec *mockExecClient

type workflowCommandHelper struct{}

type workflowCommandOption func(*WorkflowCommandCmd)

var workflowCommand = &workflowCommandHelper{}

func (h *workflowCommandHelper) withMocks(opts ...workflowCommandOption) *WorkflowCommandCmd {
	mockWksp = &mockWorkspaceSetupClient{}
	mockExec = &mockExecClient{}
	cmd := &WorkflowCommandCmd{
		workspace: mockWksp,
		exec:      mockExec,
	}
	for _, opt := range opts {
		opt(cmd)
	}
	return cmd
}

func (h *workflowCommandHelper) withWorkspace(wc WorkspaceSetupClient) workflowCommandOption {
	return func(cmd *WorkflowCommandCmd) {
		cmd.workspace = wc
		if m, ok := wc.(*mockWorkspaceSetupClient); ok {
			mockWksp = m
		}
	}
}

func (h *workflowCommandHelper) withExec(ec ExecClient) workflowCommandOption {
	return func(cmd *WorkflowCommandCmd) {
		cmd.exec = ec
		if m, ok := ec.(*mockExecClient); ok {
			mockExec = m
		}
	}
}

type workspaceHelper struct{}

var workspace = &workspaceHelper{}

func (h *workspaceHelper) thatFailsSetup() *mockWorkspaceSetupClient {
	return &mockWorkspaceSetupClient{
		setupFunc: func(wksp.WorkspaceFlags) error { return errMock },
	}
}

func (h *workspaceHelper) setupCalled() bool {
	return mockWksp != nil && mockWksp.setupCalled
}

type execHelper struct{}

var exec = &execHelper{}

func (h *execHelper) runCalled() bool {
	return mockExec != nil && mockExec.runCalled
}

func (h *execHelper) ranShell() bool {
	return mockExec != nil && mockExec.runShell
}

func (h *execHelper) thatFailsRun() *mockExecClient {
	return &mockExecClient{
		runFunc: func([]string, bool) error { return errMock },
	}
}

type flagsHelper struct{}

var flags = &flagsHelper{}

func (h *flagsHelper) withNoCommand() WorkflowCommandFlags {
	return WorkflowCommandFlags{
		Repo:        "owner/repo",
		CloneBranch: "main",
		BotName:     "ralph",
		BotEmail:    "ralph@example.com",
	}
}

func (h *flagsHelper) any() WorkflowCommandFlags {
	return WorkflowCommandFlags{
		Repo:        "owner/repo",
		CloneBranch: "main",
		BotName:     "ralph",
		BotEmail:    "ralph@example.com",
		Command:     []string{"echo", "hello"},
	}
}

func (h *flagsHelper) withShell(command ...string) WorkflowCommandFlags {
	flags := h.any()
	flags.Command = command
	flags.Shell = true
	return flags
}

type mockWorkflowClient struct {
	submitFunc             func([]string, bool) (string, error)
	submitCalled           bool
	submitShell            bool
	streamLogsFunc         func(string) error
	streamLogsCalled       bool
	streamLogsWorkflowName string
}

func (m *mockWorkflowClient) Submit(command []string, shell bool) (string, error) {
	m.submitCalled = true
	m.submitShell = shell
	if m.submitFunc != nil {
		return m.submitFunc(command, shell)
	}
	return "test-workflow", nil
}

func (m *mockWorkflowClient) StreamLogs(workflowName string) error {
	m.streamLogsCalled = true
	m.streamLogsWorkflowName = workflowName
	if m.streamLogsFunc != nil {
		return m.streamLogsFunc(workflowName)
	}
	return nil
}

var mockWorkflowCli *mockWorkflowClient

type commandHelper struct{}

type commandOption func(*CommandCmd)

var command = &commandHelper{}

func (h *commandHelper) withMocks(opts ...commandOption) *CommandCmd {
	mockWorkflowCli = &mockWorkflowClient{}
	cmd := &CommandCmd{
		workflow: mockWorkflowCli,
	}
	for _, opt := range opts {
		opt(cmd)
	}
	return cmd
}

func (h *commandHelper) withWorkflow(wc WorkflowClient) commandOption {
	return func(cmd *CommandCmd) {
		cmd.workflow = wc
		if m, ok := wc.(*mockWorkflowClient); ok {
			mockWorkflowCli = m
		}
	}
}

func (h *workflowHelper) thatFailsStreamLogs() *mockWorkflowClient {
	return &mockWorkflowClient{
		streamLogsFunc: func(string) error { return errMock },
	}
}

type workflowHelper struct{}

var workflow = &workflowHelper{}

func (h *workflowHelper) submitCalled() bool {
	return mockWorkflowCli != nil && mockWorkflowCli.submitCalled
}

func (h *workflowHelper) streamLogsCalled() bool {
	return mockWorkflowCli != nil && mockWorkflowCli.streamLogsCalled
}

func (h *workflowHelper) submittedShell() bool {
	return mockWorkflowCli != nil && mockWorkflowCli.submitShell
}

type cmdFlagsHelper struct{}

var cmdFlags = &cmdFlagsHelper{}

func (h *cmdFlagsHelper) withNoCommand() CommandFlags {
	return CommandFlags{}
}

func (h *cmdFlagsHelper) any() CommandFlags {
	return CommandFlags{
		Command: []string{"echo", "hello"},
	}
}

func (h *cmdFlagsHelper) withNoFollow() CommandFlags {
	return CommandFlags{
		Command:  []string{"echo", "hello"},
		NoFollow: true,
	}
}

func (h *cmdFlagsHelper) withShell(command ...string) CommandFlags {
	return CommandFlags{
		Command: command,
		Shell:   true,
	}
}
