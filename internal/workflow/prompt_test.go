package workflow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/zon/ralph/internal/config"
	execcontext "github.com/zon/ralph/internal/context"
	githubpkg "github.com/zon/ralph/internal/github"
	"go.yaml.in/yaml/v4"
)

// promptWorkflowData renders a prompt workflow and returns the parsed manifest.
func promptWorkflowData(t *testing.T, wf *Workflow) map[string]interface{} {
	t.Helper()
	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var data map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &data), "Failed to parse workflow YAML")
	return data
}

// promptContainerArgs renders a prompt workflow and returns the container args
// of the ralph-executor template.
func promptContainerArgs(t *testing.T, wf *Workflow) []interface{} {
	t.Helper()
	data := promptWorkflowData(t, wf)
	spec := data["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})
	return container["args"].([]interface{})
}

// TestGeneratePromptWorkflow asserts the generator carries the locally
// resolved branch, base branch, and prompt text into a prompt workflow.
func TestGeneratePromptWorkflow(t *testing.T) {
	ctx := &execcontext.Context{}
	ctx.SetModel("gpt-4")
	ctx.SetVariant("high")
	ctx.SetAgent("build")
	ctx.SetNoServices(true)
	ctx.SetDebugBranch("feature")
	ctx.SetVerbose(true)

	wf, err := GeneratePromptWorkflow(ctx, "my-feature", "main", "Add the endpoint.", "main", "git@github.com:test/repo.git", "")
	require.NoError(t, err, "GeneratePromptWorkflow failed")

	assert.Equal(t, "prompt", wf.ProjectName)
	assert.Equal(t, "test", wf.Repo.Owner)
	assert.Equal(t, "repo", wf.Repo.Name)
	assert.Equal(t, "main", wf.CloneBranch)
	assert.Equal(t, "my-feature", wf.ProjectBranch)
	assert.Equal(t, "main", wf.BaseBranch)
	require.NotNil(t, wf.Prompt)
	assert.Equal(t, "my-feature", wf.Prompt.Branch)
	assert.Equal(t, "Add the endpoint.", wf.Prompt.Text)
	assert.Equal(t, "gpt-4", wf.Model)
	assert.Equal(t, "high", wf.Variant)
	assert.Equal(t, "build", wf.Agent)
	assert.True(t, wf.NoServices)
	assert.Equal(t, "feature", wf.DebugBranch)
	assert.True(t, wf.Verbose)
}

// TestGeneratePromptWorkflowCarriesPrefix asserts the generator carries the
// work-stream prefix into the prompt specification and the container command so
// the container can check it again before its own work.
func TestGeneratePromptWorkflowCarriesPrefix(t *testing.T) {
	ctx := &execcontext.Context{}

	wf, err := GeneratePromptWorkflow(ctx, "update/fix-auth", "main", "Add the endpoint.", "main", "git@github.com:test/repo.git", "", "update")
	require.NoError(t, err, "GeneratePromptWorkflow failed")

	require.NotNil(t, wf.Prompt)
	assert.Equal(t, "update/fix-auth", wf.Prompt.Branch)
	assert.Equal(t, "update", wf.Prompt.Prefix)
	assert.Equal(t, "Add the endpoint.", wf.Prompt.Text)

	args := promptContainerArgs(t, wf)
	assert.Equal(t, "update/fix-auth", argValue(args, "--branch"))
	assert.Equal(t, "update", argValue(args, "--prefix"))
	assert.Equal(t, "Add the endpoint.", argValue(args, "--prompt"))
}

// TestGeneratePromptWorkflowRejectsMultiplePrefixes asserts the generator
// rejects more than one prompt prefix instead of silently using the first.
func TestGeneratePromptWorkflowRejectsMultiplePrefixes(t *testing.T) {
	ctx := &execcontext.Context{}

	_, err := GeneratePromptWorkflow(ctx, "my-feature", "main", "Add the endpoint.", "main", "git@github.com:test/repo.git", "", "update", "review")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "expected at most one prompt prefix")
}

// TestGeneratePromptWorkflowCarriesNamePrefix asserts a launcher target names
// its agent workflow <prefix>-<event>- so each event reads at a glance.
func TestGeneratePromptWorkflowCarriesNamePrefix(t *testing.T) {
	ctx := &execcontext.Context{}

	wf, err := GeneratePromptWorkflow(ctx, "", "main", "Review the repository.", "main", "git@github.com:test/repo.git", "ralph", "pull_request")
	require.NoError(t, err, "GeneratePromptWorkflow failed")

	assert.Equal(t, "ralph-pull-request-", wf.GenerateName)
	data := promptWorkflowData(t, wf)
	assert.Equal(t, "ralph-pull-request-", data["metadata"].(map[string]interface{})["generateName"])
}

// TestGeneratePromptWorkflowNamePrefixNormalizes asserts the target agent
// workflow lowercases the prefix and event and replaces . _ and / with -.
func TestGeneratePromptWorkflowNamePrefixNormalizes(t *testing.T) {
	tests := []struct {
		name       string
		namePrefix string
		prefix     string
		want       string
	}{
		{name: "prefix and event", namePrefix: "Team.AI", prefix: "pull_request", want: "team-ai-pull-request-"},
		{name: "schedule", namePrefix: "ralph", prefix: "schedule", want: "ralph-schedule-"},
		{name: "no prefix", namePrefix: "ralph", prefix: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf, err := GeneratePromptWorkflow(
				&execcontext.Context{}, "", "main", "Review the repository.", "main",
				"git@github.com:test/repo.git", tt.namePrefix, tt.prefix,
			)
			require.NoError(t, err, "GeneratePromptWorkflow failed")
			assert.Equal(t, tt.want, wf.GenerateName)
		})
	}
}

// TestGeneratePromptWorkflowWithoutPrefixOmitsPrefix asserts a prompt without a
// prefix does not pass a prefix argument to the container.
func TestGeneratePromptWorkflowWithoutPrefixOmitsPrefix(t *testing.T) {
	ctx := &execcontext.Context{}

	wf, err := GeneratePromptWorkflow(ctx, "my-feature", "main", "Add the endpoint.", "main", "git@github.com:test/repo.git", "")
	require.NoError(t, err, "GeneratePromptWorkflow failed")

	require.NotNil(t, wf.Prompt)
	assert.Empty(t, wf.Prompt.Prefix)
	args := promptContainerArgs(t, wf)
	assert.NotContains(t, args, "--prefix")
}

// TestWorkflowRender_PromptPrefix asserts a prefix on the prompt spec is passed
// as its own container argument.
func TestWorkflowRender_PromptPrefix(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "prompt",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "update/my-feature",
		BaseBranch:    "main",
		Prompt:        &PromptSpec{Branch: "update/my-feature", Prefix: "update", Text: "Add the endpoint."},
	}

	args := promptContainerArgs(t, wf)

	assert.Equal(t, "update", argValue(args, "--prefix"))
	assert.Equal(t, "update/my-feature", argValue(args, "--branch"))
}

// TestWorkflowRender_PromptPrefixWithoutBranch asserts a prompt that names only
// a prefix sends no branch and takes no lock. The container proposes the prompt
// slug, and a lock named from the prefix would collide with the launcher mutex
// that waits for this workflow.
func TestWorkflowRender_PromptPrefixWithoutBranch(t *testing.T) {
	wf := &Workflow{
		ProjectName: "prompt",
		Repo:        githubpkg.MakeRepo("owner", "repo"),
		CloneBranch: "main",
		BaseBranch:  "main",
		Prompt:      &PromptSpec{Prefix: "review", Text: "Review the repository."},
	}

	args := promptContainerArgs(t, wf)
	assert.Equal(t, "review", argValue(args, "--prefix"))
	assert.NotContains(t, args, "--branch", "the container proposes the branch")

	spec := promptWorkflowData(t, wf)["spec"].(map[string]interface{})
	assert.NotContains(t, spec, "synchronization", "an unnamed branch has no lock to take")
}

// TestWorkflowRender_Prompt asserts the prompt workflow is named and labeled
// for Ralph, uses the same TTL and pod garbage collection as the other
// workflows, takes the prompt branch lock, and passes the prompt as one
// container argument.
func TestWorkflowRender_Prompt(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "prompt",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "my-feature",
		BaseBranch:    "main",
		Prompt:        &PromptSpec{Branch: "my-feature", Text: "Add the endpoint."},
	}

	data := promptWorkflowData(t, wf)

	metadata := data["metadata"].(map[string]interface{})
	generateName := metadata["generateName"].(string)
	assert.True(t, strings.HasPrefix(generateName, "ralph-prompt-"), "generateName = %q, want prefix ralph-prompt-", generateName)
	labels := metadata["labels"].(map[string]interface{})
	assert.Equal(t, "ralph", labels["app.kubernetes.io/managed-by"])

	spec := data["spec"].(map[string]interface{})
	ttl := spec["ttlStrategy"].(map[string]interface{})
	assert.Equal(t, 86400, ttl["secondsAfterCompletion"])
	podGC := spec["podGC"].(map[string]interface{})
	assert.Equal(t, "OnWorkflowCompletion", podGC["strategy"])
	assert.Equal(t, "10m", podGC["deleteDelayDuration"])

	synchronization := spec["synchronization"].(map[string]interface{})
	mutexes := synchronization["mutexes"].([]interface{})
	require.Len(t, mutexes, 1)
	mutex := mutexes[0].(map[string]interface{})
	assert.Equal(t, "my-feature", mutex["name"], "the prompt branch lock is taken")

	args := promptContainerArgs(t, wf)
	assert.Equal(t, "workflow", args[0])
	assert.Equal(t, "prompt", args[1])
	assert.Equal(t, "main", argValue(args, "--base"))
	assert.Equal(t, "my-feature", argValue(args, "--branch"))
	assert.Equal(t, "Add the endpoint.", argValue(args, "--prompt"))

	promptArgs := argsForFlag(args, "--prompt")
	require.Len(t, promptArgs, 1, "the prompt is passed as one container argument")
	assert.Equal(t, "Add the endpoint.", promptArgs[0])
}

// TestWorkflowRender_PromptCarriesOptions asserts the prompt workflow passes
// the configured model, variant, agent, services, and verbose choices to the
// container command, and installs the debug wrapper when a debug branch is set.
func TestWorkflowRender_PromptCarriesOptions(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "prompt",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "my-feature",
		BaseBranch:    "main",
		Prompt:        &PromptSpec{Branch: "my-feature", Text: "Add the endpoint."},
		Model:         "gpt-4",
		Variant:       "high",
		Agent:         "build",
		NoServices:    true,
		Verbose:       true,
		DebugBranch:   "feature",
	}

	args := promptContainerArgs(t, wf)

	assert.Equal(t, "gpt-4", argValue(args, "--model"))
	assert.Equal(t, "high", argValue(args, "--variant"))
	assert.Equal(t, "build", argValue(args, "--agent"))
	assert.Contains(t, args, "--no-services")
	assert.Contains(t, args, "--verbose")

	script, ok := args[0].(string)
	require.True(t, ok, "First arg should be the debug script")
	assert.Contains(t, script, `exec go run ./cmd/ralph/main.go "$@"`)
	assert.Equal(t, "ralph-debug", args[1], "The script name should be its $0")
	assert.Equal(t, "ralph", args[2], "Script should run the ralph command")
	assert.Equal(t, "workflow", args[3], "First command arg should be 'workflow'")
	assert.Equal(t, "prompt", args[4], "Second command arg should be 'prompt'")
	assert.NotContains(t, args, "--debug", "The inner command should not receive --debug")
}

// TestWorkflowRender_PromptLeadingDash asserts a prompt that starts with a dash
// stays one container argument and cannot be mistaken for a flag.
func TestWorkflowRender_PromptLeadingDash(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "prompt",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "my-feature",
		BaseBranch:    "main",
		Prompt:        &PromptSpec{Branch: "my-feature", Text: "--version"},
	}

	args := promptContainerArgs(t, wf)
	assert.Contains(t, args, "--prompt=--version")
	assert.NotContains(t, args, "--version", "the leading-dash prompt is not a standalone flag")
}

// TestGeneratePromptWorkflowConfiguredOptions asserts the prompt workflow uses
// the configured image, mounts, environment, labels, resources, context, and
// namespace.
func TestGeneratePromptWorkflowConfiguredOptions(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".ralph"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".ralph", "config.yaml"), []byte(`
workflow:
  image:
    repository: registry.example/ralph
    tag: v1
  configMaps:
    - name: my-config
  secrets:
    - name: my-secret
  env:
    MY_VAR: my-value
  labels:
    team: platform
  resources:
    requests:
      cpu: 100m
      memory: 128Mi
    limits:
      cpu: 500m
      memory: 512Mi
  context: prod-context
  namespace: prod-namespace
`), 0644))
	t.Chdir(dir)

	ctx := &execcontext.Context{}
	wf, err := GeneratePromptWorkflow(ctx, "my-feature", "main", "Add the endpoint.", "main", "git@github.com:test/repo.git", "")
	require.NoError(t, err)

	assert.Equal(t, "registry.example/ralph", wf.Image.Repository)
	assert.Equal(t, "v1", wf.Image.Tag)
	assert.Equal(t, "prod-context", wf.KubeContext)
	assert.Equal(t, "prod-namespace", wf.Namespace)
	assert.Equal(t, map[string]string{"team": "platform"}, wf.Labels)
	assert.Equal(t, "my-value", wf.Env["MY_VAR"].Value)
	assert.Equal(t, config.ResourceList{CPU: "100m", Memory: "128Mi"}, wf.Resources.Requests)
	assert.Equal(t, config.ResourceList{CPU: "500m", Memory: "512Mi"}, wf.Resources.Limits)
	require.Len(t, wf.ConfigMaps, 1)
	require.Len(t, wf.Secrets, 1)

	data := promptWorkflowData(t, wf)
	spec := data["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})
	assert.Equal(t, "registry.example/ralph:v1", container["image"])
	require.NotEmpty(t, container["resources"])
	assert.Equal(t, map[string]interface{}{"team": "platform"}, tmpl["metadata"].(map[string]interface{})["labels"])
}
