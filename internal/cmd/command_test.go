package cmd

import (
	"strings"
	"testing"

	"github.com/alecthomas/kong"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	orchestrationCommand "github.com/zon/ralph/internal/orchestration/command"
	internalwf "github.com/zon/ralph/internal/workflow"
)

func TestCommandCmd_MissingCommand(t *testing.T) {
	cmd := &CommandCmd{}
	err := cmd.Run()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "command cannot be empty")
}

// TestCommandCmdShellValidation asserts shell mode rejects anything other than
// exactly one non-empty command string at the user-facing command, before the
// workflow submission path runs.
func TestCommandCmdShellValidation(t *testing.T) {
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
			cmd := &CommandCmd{Command: tt.command, Shell: true}
			err := cmd.Run()
			require.ErrorIs(t, err, orchestrationCommand.ErrInvalidShellCommand)
		})
	}
}

// TestCommandCmdParsing covers the `ralph command` command surface. It checks
// the positional command tokens and the --context and --namespace flags.
func TestCommandCmdParsing(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantCommand   []string
		wantShell     bool
		wantNoFollow  bool
		wantVerbose   bool
		wantContext   string
		wantNamespace string
	}{
		{
			name:        "command tokens parse",
			args:        []string{"command", "echo", "hello"},
			wantCommand: []string{"echo", "hello"},
		},
		{
			name:        "shell command string parses with --shell",
			args:        []string{"command", "--shell", "--", "echo hello | tr a-z A-Z && echo done"},
			wantCommand: []string{"echo hello | tr a-z A-Z && echo done"},
			wantShell:   true,
		},
		{
			name:        "shell command string parses with -s",
			args:        []string{"command", "-s", "--", "echo $HOME > out.txt"},
			wantCommand: []string{"echo $HOME > out.txt"},
			wantShell:   true,
		},
		{
			name:        "token interface remains the default",
			args:        []string{"command", "echo", "hello world"},
			wantCommand: []string{"echo", "hello world"},
			wantShell:   false,
		},
		{
			name:          "default values are empty when not provided",
			args:          []string{"command", "echo"},
			wantCommand:   []string{"echo"},
			wantContext:   "",
			wantNamespace: "",
		},
		{
			name:          "explicit --context is parsed correctly",
			args:          []string{"command", "echo", "--context", "prod"},
			wantCommand:   []string{"echo"},
			wantContext:   "prod",
			wantNamespace: "",
		},
		{
			name:          "explicit --namespace is parsed correctly",
			args:          []string{"command", "echo", "--namespace", "argo"},
			wantCommand:   []string{"echo"},
			wantContext:   "",
			wantNamespace: "argo",
		},
		{
			name:          "explicit -n short form is parsed correctly",
			args:          []string{"command", "echo", "-n", "staging"},
			wantCommand:   []string{"echo"},
			wantContext:   "",
			wantNamespace: "staging",
		},
		{
			name:          "--context and --namespace parse alongside each other",
			args:          []string{"command", "echo", "--context", "prod", "--namespace", "argo"},
			wantCommand:   []string{"echo"},
			wantContext:   "prod",
			wantNamespace: "argo",
		},
		{
			name:         "--no-follow parses",
			args:         []string{"command", "echo", "--no-follow"},
			wantCommand:  []string{"echo"},
			wantNoFollow: true,
		},
		{
			name:        "--verbose parses",
			args:        []string{"command", "echo", "--verbose"},
			wantCommand: []string{"echo"},
			wantVerbose: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &Cmd{}
			parser, err := kong.New(cmd,
				kong.Name("ralph"),
				kong.Exit(func(int) {}),
			)
			require.NoError(t, err)

			_, err = parser.Parse(tt.args)
			require.NoError(t, err)
			assert.Equal(t, tt.wantCommand, cmd.Command.Command)
			assert.Equal(t, tt.wantShell, cmd.Command.Shell)
			assert.Equal(t, tt.wantNoFollow, cmd.Command.NoFollow)
			assert.Equal(t, tt.wantVerbose, cmd.Command.Verbose)
			assert.Equal(t, tt.wantContext, cmd.Command.Context)
			assert.Equal(t, tt.wantNamespace, cmd.Command.Namespace)
		})
	}
}

// TestCommandShellStringRoundTripToContainer asserts a shell command string
// parsed by `ralph command --shell` reaches the `ralph workflow command`
// container entrypoint unchanged as one argument. It runs both CLI parses
// around workflow generation and YAML rendering so quoting, globbing, and shell
// operators are not lost or split along the way.
func TestCommandShellStringRoundTripToContainer(t *testing.T) {
	tests := []struct {
		name    string
		flag    string
		command string
	}{
		{
			name:    "quotes pipes redirection variables globs and chaining",
			flag:    "--shell",
			command: `printf '%s\n' "hello world" | tr a-z A-Z > "$HOME/out.txt" && ls *.go`,
		},
		{
			name:    "short alias keeps the shell string whole",
			flag:    "-s",
			command: `echo "hello world" | tr a-z A-Z && echo $HOME > out.txt`,
		},
		{
			name:    "newlines and surrounding whitespace",
			flag:    "--shell",
			command: "  echo first\n  echo second  \n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("KUBERNETES_SERVICE_HOST", "")
			t.Chdir(t.TempDir())

			user := &Cmd{}
			parser, err := kong.New(user,
				kong.Name("ralph"),
				kong.Exit(func(int) {}),
			)
			require.NoError(t, err)
			_, err = parser.Parse([]string{"command", tt.flag, "--", tt.command})
			require.NoError(t, err)
			require.Equal(t, []string{tt.command}, user.Command.Command, "the user CLI parses the shell command string as one argument")
			require.True(t, user.Command.Shell)

			wf, err := internalwf.GenerateCommandWorkflow(user.Command.newExecutionContext(), "main", "git@github.com:owner/repo.git")
			require.NoError(t, err)
			rendered, err := wf.Render()
			require.NoError(t, err)

			var workflow map[string]interface{}
			require.NoError(t, yaml.Unmarshal([]byte(rendered), &workflow))
			spec := workflow["spec"].(map[string]interface{})
			templates := spec["templates"].([]interface{})
			tmpl := templates[0].(map[string]interface{})
			container := tmpl["container"].(map[string]interface{})
			rawArgs := container["args"].([]interface{})
			args := make([]string, 0, len(rawArgs))
			for _, arg := range rawArgs {
				args = append(args, arg.(string))
			}

			containerCmd := &Cmd{}
			containerParser, err := kong.New(containerCmd,
				kong.Name("ralph"),
				kong.Exit(func(int) {}),
			)
			require.NoError(t, err)
			_, err = containerParser.Parse(args)
			require.NoError(t, err)
			require.True(t, containerCmd.Workflow.Command.Shell)
			assert.Equal(t, []string{tt.command}, containerCmd.Workflow.Command.Command, "the shell command reaches the container unchanged as one argument")
		})
	}
}

// TestWorkflowCommandCmdParsing covers the container command surface. It keeps
// direct token execution by default and parses --shell and its -s alias.
func TestWorkflowCommandCmdParsing(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantCommand []string
		wantShell   bool
	}{
		{
			name:        "tokens parse by default",
			args:        []string{"workflow", "command", "--repo", "owner/repo", "echo", "hello"},
			wantCommand: []string{"echo", "hello"},
		},
		{
			name:        "--shell parses one command string",
			args:        []string{"workflow", "command", "--repo", "owner/repo", "--shell", "--", "echo hello && echo world"},
			wantCommand: []string{"echo hello && echo world"},
			wantShell:   true,
		},
		{
			name:        "-s parses one command string",
			args:        []string{"workflow", "command", "--repo", "owner/repo", "-s", "--", "echo $HOME > out.txt"},
			wantCommand: []string{"echo $HOME > out.txt"},
			wantShell:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := &Cmd{}
			parser, err := kong.New(cmd,
				kong.Name("ralph"),
				kong.Exit(func(int) {}),
			)
			require.NoError(t, err)

			_, err = parser.Parse(tt.args)
			require.NoError(t, err)
			assert.Equal(t, tt.wantCommand, cmd.Workflow.Command.Command)
			assert.Equal(t, tt.wantShell, cmd.Workflow.Command.Shell)
		})
	}
}

// TestCommandCmdNewExecutionContextWiresKubeTargeting asserts the --context and
// --namespace flags are carried on the execution context so the workflow
// submission and any followed logs read the overrides downstream.
func TestCommandCmdNewExecutionContextWiresKubeTargeting(t *testing.T) {
	tests := []struct {
		name          string
		command       CommandCmd
		wantContext   string
		wantNamespace string
		wantShell     bool
	}{
		{
			name: "flags flow into the context",
			command: CommandCmd{
				Context:   "prod-cluster",
				Namespace: "argo",
				Shell:     true,
			},
			wantContext:   "prod-cluster",
			wantNamespace: "argo",
			wantShell:     true,
		},
		{
			name:          "unset flags leave the context empty for config fallback",
			wantContext:   "",
			wantNamespace: "",
			wantShell:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := tt.command.newExecutionContext()
			assert.Equal(t, tt.wantContext, ctx.KubeContext(), "the kube context override is applied to the context")
			assert.Equal(t, tt.wantNamespace, ctx.KubeNamespace(), "the kube namespace override is applied to the context")
			assert.Equal(t, tt.command.Command, ctx.Command(), "the command tokens are applied to the context")
			assert.Equal(t, tt.wantShell, ctx.Shell(), "the shell mode is applied to the context")
		})
	}
}

// TestCommandCmdHelpText asserts the command subcommand help lists the
// --context and --namespace options required by the kubectl targeting contract.
func TestCommandCmdHelpText(t *testing.T) {
	output := captureHelpOutput(&Cmd{}, []string{"command", "--help"})
	assert.Contains(t, output, "Run a command in a remote Ralph workflow")
	assert.Contains(t, output, "--context")
	assert.Contains(t, output, "--namespace")
	assert.Contains(t, output, "-n")
}

// TestCommandShellHelpText asserts both command entrypoints describe direct
// token execution as the default, the --shell mode, and its -s alias. Help
// wraps long descriptions, so compare the text with its line breaks collapsed.
func TestCommandShellHelpText(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "command", args: []string{"command", "--help"}},
		{name: "workflow command", args: []string{"workflow", "command", "--help"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output := captureHelpOutput(&Cmd{}, tt.args)
			help := strings.Join(strings.Fields(output), " ")

			assert.Contains(t, help, "Command tokens to run directly by default, or one shell command string with --shell (-s)")
			assert.Contains(t, help, "-s, --shell")
			assert.Contains(t, help, "Run one shell command string through sh -c instead of executing tokens directly")
		})
	}
}
