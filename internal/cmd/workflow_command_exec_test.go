package cmd

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedCommand struct {
	name string
	args []string
}

func newWorkflowCommandRecorder(runErr error) (*workflowCommandExecClient, *recordedCommand, *int) {
	record := &recordedCommand{}
	runs := 0
	client := &workflowCommandExecClient{
		command: func(name string, arg ...string) *exec.Cmd {
			record.name = name
			record.args = arg
			return &exec.Cmd{}
		},
		run: func(*exec.Cmd) error {
			runs++
			return runErr
		},
	}
	return client, record, &runs
}

// TestWorkflowCommandExecRunsTokensDirectly asserts the default mode hands the
// command tokens to the program unchanged instead of interpreting them through
// a shell.
func TestWorkflowCommandExecRunsTokensDirectly(t *testing.T) {
	tests := []struct {
		name    string
		command []string
	}{
		{name: "single token", command: []string{"pwd"}},
		{name: "tokens stay separate", command: []string{"echo", "hello world"}},
		{name: "shell syntax stays literal", command: []string{"echo", "a|b && c"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, record, runs := newWorkflowCommandRecorder(nil)

			err := client.Run(tt.command, false)
			require.NoError(t, err)
			assert.Equal(t, 1, *runs, "the command runs once")
			assert.Equal(t, tt.command[0], record.name, "the first token names the program")
			assert.Equal(t, tt.command[1:], record.args, "the remaining tokens stay separate arguments")
		})
	}
}

// TestWorkflowCommandExecShellRunsThroughShC asserts shell mode passes the
// entire command string as one `sh -c` argument, so spaces, quotes, pipes,
// redirection, variables, globs, chaining, and newlines reach the shell intact.
func TestWorkflowCommandExecShellRunsThroughShC(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{name: "spaces and quotes", command: `printf '%s\n' "hello world"`},
		{name: "pipe and chaining", command: `echo hello | tr a-z A-Z && echo done`},
		{name: "redirection and variables", command: `echo $HOME > out.txt`},
		{name: "globs", command: `ls *.go`},
		{name: "newlines and surrounding whitespace", command: "  echo first\n  echo second  \n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, record, runs := newWorkflowCommandRecorder(nil)

			err := client.Run([]string{tt.command}, true)
			require.NoError(t, err)
			assert.Equal(t, 1, *runs, "the shell runs once")
			assert.Equal(t, "sh", record.name, "shell mode invokes sh")
			assert.Equal(t, []string{"-c", tt.command}, record.args, "the command string reaches sh -c unchanged as one argument")
		})
	}
}

// TestWorkflowCommandExecFailsOnCommandError asserts a non-zero command exit
// surfaces as an error in both modes, so the workflow fails instead of
// reporting success.
func TestWorkflowCommandExecFailsOnCommandError(t *testing.T) {
	exitErr := errors.New("exit status 7")
	tests := []struct {
		name    string
		command []string
		shell   bool
	}{
		{name: "direct command failure", command: []string{"false"}},
		{name: "shell command failure", command: []string{"echo before; exit 7"}, shell: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, _ := newWorkflowCommandRecorder(exitErr)

			err := client.Run(tt.command, tt.shell)
			require.ErrorIs(t, err, exitErr, "the command failure is returned")
			assert.Contains(t, err.Error(), "command failed")
		})
	}
}

func TestWorkflowCommandExecRejectsEmptyCommand(t *testing.T) {
	client, _, runs := newWorkflowCommandRecorder(nil)

	err := client.Run(nil, false)
	require.Error(t, err)
	assert.Equal(t, 0, *runs, "an empty command runs nothing")
}
