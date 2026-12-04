package workflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/zon/ralph/internal/argo"
	"github.com/zon/ralph/internal/config"
	execcontext "github.com/zon/ralph/internal/context"
	githubpkg "github.com/zon/ralph/internal/github"
	"github.com/zon/ralph/internal/k8s"
	"go.yaml.in/yaml/v4"
)

func TestGenerateWorkflow(t *testing.T) {
	ctx := &execcontext.Context{}
	ctx.SetNoServices(true)

	cfg := &config.RalphConfig{
		DefaultBranch: "main",
		Workflow: config.WorkflowConfig{
			Image: config.ImageConfig{
				Repository: "my-registry/ralph",
				Tag:        "v1.0.0",
			},
			ConfigMaps: []config.ConfigMapMount{
				{Name: "my-config"},
			},
			Secrets: []config.SecretMount{
				{Name: "my-secret"},
			},
			Env: map[string]config.EnvVar{
				"MY_VAR": {Value: "my-value"},
			},
			Context:   "my-context",
			Namespace: "my-namespace",
		},
	}
	instructions := "# Custom Instructions\n\nTest instructions"

	repoURL := "git@github.com:test/repo.git"
	cloneBranch := "main"
	projectBranch := "test-project"
	relProjectPath := "project.yaml"

	wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", repoURL, cloneBranch, projectBranch, "main", "", relProjectPath, false, cfg, instructions)
	require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")
	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	assert.Equal(t, "argoproj.io/v1alpha1", workflow["apiVersion"])
	assert.Equal(t, "Workflow", workflow["kind"])

	metadata, ok := workflow["metadata"].(map[string]interface{})
	require.True(t, ok, "metadata is not a map")
	generateName, ok := metadata["generateName"].(string)
	require.True(t, ok && strings.HasPrefix(generateName, "ralph-test-project-"), "generateName = %v, want prefix ralph-test-project-", generateName)

	labels, ok := metadata["labels"].(map[string]interface{})
	require.True(t, ok, "metadata labels is not a map")
	assert.Equal(t, "ralph", labels["app.kubernetes.io/managed-by"], "workflow metadata should contain app.kubernetes.io/managed-by=ralph")

	spec, ok := workflow["spec"].(map[string]interface{})
	require.True(t, ok, "spec is not a map")
	assert.Equal(t, "ralph-executor", spec["entrypoint"])

	ttlStrategy, ok := spec["ttlStrategy"].(map[string]interface{})
	require.True(t, ok, "ttlStrategy is not a map")
	assert.Equal(t, 86400, ttlStrategy["secondsAfterCompletion"])

	podGC, ok := spec["podGC"].(map[string]interface{})
	require.True(t, ok, "podGC is not a map")
	assert.Equal(t, "OnWorkflowCompletion", podGC["strategy"])
	assert.Equal(t, "10m", podGC["deleteDelayDuration"])

	arguments, ok := spec["arguments"].(map[string]interface{})
	require.True(t, ok, "arguments is not a map")
	parameters, ok := arguments["parameters"].([]interface{})
	require.True(t, ok, "parameters is not a list")

	hasProjectPath, hasInstructionsMd := false, false
	for _, param := range parameters {
		paramMap, ok := param.(map[string]interface{})
		if !ok {
			continue
		}
		if paramMap["name"] == "project-path" {
			hasProjectPath = true
			assert.Equal(t, "project.yaml", paramMap["value"])
		}
		if paramMap["name"] == "instructions-md" {
			hasInstructionsMd = true
		}
	}
	assert.True(t, hasProjectPath, "project-path parameter not found")
	assert.True(t, hasInstructionsMd, "instructions-md parameter not found")

	templates, ok := spec["templates"].([]interface{})
	require.True(t, ok && len(templates) > 0, "templates is empty or not a list")
	tmpl, ok := templates[0].(map[string]interface{})
	require.True(t, ok, "template is not a map")
	assert.Equal(t, "ralph-executor", tmpl["name"])

	container, ok := tmpl["container"].(map[string]interface{})
	require.True(t, ok, "container is not a map")
	assert.Equal(t, "my-registry/ralph:v1.0.0", container["image"])
	assert.Equal(t, "/workspace", container["workingDir"])
	assert.Equal(t, []interface{}{"ralph"}, container["command"])
	assert.Equal(t, []interface{}{"workflow", "run", "--repo", "test/repo", "--project-path", "{{workflow.parameters.project-path}}", "--project-branch", projectBranch, "--base", "main", "--items", ".", "--no-services"}, container["args"])

	env, ok := container["env"].([]interface{})
	require.True(t, ok, "env is not a list")

	hasGitRepoURL, hasGitBranch, hasProjectBranch, hasCustomEnv, hasDebugBranch, hasVerbose, hasNoServices := false, false, false, false, false, false, false
	for _, envVar := range env {
		envMap, ok := envVar.(map[string]interface{})
		if !ok {
			continue
		}
		switch envMap["name"] {
		case "GIT_REPO_URL":
			hasGitRepoURL = true
		case "GIT_BRANCH":
			hasGitBranch = true
			assert.Equal(t, cloneBranch, envMap["value"])
		case "PROJECT_BRANCH":
			hasProjectBranch = true
			assert.Equal(t, projectBranch, envMap["value"])
		case "MY_VAR":
			if envMap["value"] == "my-value" {
				hasCustomEnv = true
			}
		case "RALPH_DEBUG_BRANCH":
			hasDebugBranch = true
		case "RALPH_VERBOSE":
			hasVerbose = true
		case "RALPH_NO_SERVICES":
			hasNoServices = true
		}
	}
	assert.True(t, hasGitRepoURL, "GIT_REPO_URL environment variable not found")
	assert.True(t, hasGitBranch, "GIT_BRANCH environment variable not found")
	assert.True(t, hasProjectBranch, "PROJECT_BRANCH environment variable not found")
	assert.True(t, hasCustomEnv, "Custom environment variable MY_VAR not found")
	assert.True(t, hasDebugBranch, "RALPH_DEBUG_BRANCH environment variable not found")
	assert.True(t, hasVerbose, "RALPH_VERBOSE environment variable not found")
	assert.True(t, hasNoServices, "RALPH_NO_SERVICES environment variable not found")

	volumeMounts, ok := container["volumeMounts"].([]interface{})
	require.True(t, ok, "volumeMounts is not a list")

	hasGithubMount, hasOpencodeMount, hasConfigMapMount, hasSecretMount := false, false, false, false
	for _, mount := range volumeMounts {
		mountMap, ok := mount.(map[string]interface{})
		if !ok {
			continue
		}
		switch {
		case mountMap["name"] == "github-credentials" && mountMap["mountPath"] == "/secrets/github":
			hasGithubMount = true
		case mountMap["name"] == "opencode-credentials" && mountMap["mountPath"] == "/secrets/opencode":
			hasOpencodeMount = true
		case mountMap["name"] == "my-config" && mountMap["mountPath"] == "/configmaps/my-config":
			hasConfigMapMount = true
		case mountMap["name"] == "my-secret" && mountMap["mountPath"] == "/secrets/my-secret":
			hasSecretMount = true
		}
	}
	assert.True(t, hasGithubMount, "github-credentials volume mount not found")
	assert.True(t, hasOpencodeMount, "opencode-credentials volume mount not found")
	assert.True(t, hasConfigMapMount, "User-specified configMap mount not found")
	assert.True(t, hasSecretMount, "User-specified secret mount not found")

	volumes, ok := tmpl["volumes"].([]interface{})
	require.True(t, ok, "volumes is not a list")

	hasGithubVolume, hasOpencodeVolume, hasConfigMapVolume, hasSecretVolume := false, false, false, false
	for _, vol := range volumes {
		volMap, ok := vol.(map[string]interface{})
		if !ok {
			continue
		}
		switch volMap["name"] {
		case "github-credentials":
			hasGithubVolume = true
		case "opencode-credentials":
			hasOpencodeVolume = true
		case "my-config":
			hasConfigMapVolume = true
		case "my-secret":
			hasSecretVolume = true
		}
	}
	assert.True(t, hasGithubVolume, "github-credentials volume not found")
	assert.True(t, hasOpencodeVolume, "opencode-credentials volume not found")
	assert.True(t, hasConfigMapVolume, "User-specified configMap volume not found")
	assert.True(t, hasSecretVolume, "User-specified secret volume not found")

	synchronization, ok := spec["synchronization"].(map[string]interface{})
	require.True(t, ok, "synchronization is not a map")
	mutexes, ok := synchronization["mutexes"].([]interface{})
	require.True(t, ok, "mutexes is not a slice")
	require.NotEmpty(t, mutexes, "mutexes slice is empty")
	mutex, ok := mutexes[0].(map[string]interface{})
	require.True(t, ok, "mutex is not a map")
	mutexName, ok := mutex["name"].(string)
	require.True(t, ok, "mutex name is not a string")
	expectedMutexName := "test-project"
	assert.Equal(t, expectedMutexName, mutexName)
}

func TestGenerateWorkflow_DefaultImage(t *testing.T) {
	cfg := &config.RalphConfig{
		DefaultBranch: "main",
	}
	ctx := &execcontext.Context{}
	wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
	require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")
	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	spec := workflow["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	expectedImage := fmt.Sprintf("ghcr.io/zon/ralph:%s", DefaultContainerVersion())
	assert.Equal(t, expectedImage, container["image"])
}

func TestSubmitWorkflow_ArgoNotInstalled(t *testing.T) {
	wf := &Workflow{}

	t.Setenv("PATH", "")

	client := &argo.MockClient{
		SubmitYAMLFunc: func(ctx context.Context, workflowYAML string, kubeCtx argo.K8sContext) (string, error) {
			return "", fmt.Errorf("argo CLI not found")
		},
	}
	_, err := wf.Submit(context.Background(), client)
	require.Error(t, err, "Expected error when argo CLI is not installed")
	assert.True(t, strings.Contains(err.Error(), "argo CLI not found"), "Error message should mention argo CLI not found, got: %v", err)
}

func TestWorkflowRender_RunBranching(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "test-project",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "feature-branch",
		ProjectPath:   "project.yaml",
	}

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var wfData map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

	spec := wfData["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	command := container["command"].([]interface{})
	args := container["args"].([]interface{})

	assert.Equal(t, "ralph", command[0], "Command should be 'ralph' for regular workflow")
	assert.Equal(t, "workflow", args[0], "First arg should be 'workflow' for regular workflow")
	assert.Equal(t, "run", args[1], "Second arg should be 'run' for regular workflow")
	assert.Equal(t, "--repo", args[2], "Third arg should be '--repo'")
}

// TestDebugWrapperScriptRequiresGo asserts the debug wrapper rejects a missing
// Go toolchain before it clones the Ralph source, so no project work runs and
// the message names the toolchain image.
func TestWorkflowRender_SanitizesProjectName(t *testing.T) {
	tests := []struct {
		name        string
		projectName string
		want        string
	}{
		{name: "clean name is unchanged", projectName: "my-feature", want: "ralph-my-feature-"},
		{name: "uppercase and underscores are sanitized", projectName: "My_Project", want: "ralph-my-project-"},
		{name: "path separators and spaces are sanitized", projectName: "code review/agent", want: "ralph-code-review-agent-"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := &Workflow{
				ProjectName:   tt.projectName,
				Repo:          githubpkg.MakeRepo("owner", "repo"),
				CloneBranch:   "main",
				ProjectBranch: "work",
			}
			workflowYAML, err := wf.Render()
			require.NoError(t, err, "Render failed")

			var wfData map[string]interface{}
			require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

			metadata, ok := wfData["metadata"].(map[string]interface{})
			require.True(t, ok, "metadata is not a map")
			assert.Equal(t, tt.want, metadata["generateName"])
		})
	}
}

func TestDebugWrapperScriptRequiresGo(t *testing.T) {
	goCheck := strings.Index(debugWrapperScript, "command -v go")
	require.NotEqual(t, -1, goCheck, "Debug script should check for the go command")

	clone := strings.Index(debugWrapperScript, "git clone")
	require.NotEqual(t, -1, clone, "Debug script should clone the Ralph source")
	assert.Less(t, goCheck, clone, "Debug script should check for go before it clones the Ralph source")

	assert.Contains(t, debugWrapperScript, "ghcr.io/zon/ralph-go",
		"The missing-toolchain error should name the Go toolchain image")
	assert.Regexp(t, `(?m)^\s*exit 1\s*$`, debugWrapperScript,
		"The debug script should exit non-zero when go is missing")
}

func TestWorkflowRender_DebugBranch(t *testing.T) {
	debugBranch := "feat/debug-mode"
	wf := &Workflow{
		ProjectName:   "test-project",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "feature-branch",
		ProjectPath:   "project.yaml",
		DebugBranch:   debugBranch,
	}

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var wfData map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

	spec := wfData["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	command := container["command"].([]interface{})
	args := container["args"].([]interface{})

	require.Equal(t, []interface{}{"/bin/sh", "-c"}, command, "Debug workflow should run a setup script")
	require.GreaterOrEqual(t, len(args), 3, "Debug workflow should pass the script and the command")

	script, ok := args[0].(string)
	require.True(t, ok, "First arg should be the debug script")
	assert.Contains(t, script, `git clone -b "${RALPH_DEBUG_BRANCH}" https://github.com/zon/ralph.git /workspace/ralph`,
		"Script should clone the Ralph source branch")
	assert.Contains(t, script, "cat > /usr/local/bin/ralph",
		"Script should write the ralph wrapper")
	assert.Contains(t, script, `exec go run ./cmd/ralph/main.go "$@"`,
		"Wrapper should run Ralph from the cloned source")
	assert.Contains(t, script, `exec "$@"`,
		"Script should run the workflow command through the wrapper")

	assert.Equal(t, "ralph-debug", args[1], "The script name should be its $0")
	assert.Equal(t, "ralph", args[2], "Script should run the ralph command after installing the wrapper")
	assert.Equal(t, "workflow", args[3], "First command arg should be 'workflow'")
	assert.Equal(t, "run", args[4], "Second command arg should be 'run'")
	assert.NotContains(t, args, "--debug", "The inner command should not receive --debug")

	env := container["env"].([]interface{})
	foundDebugBranch := false
	for _, e := range env {
		envVar := e.(map[string]interface{})
		if envVar["name"] == "RALPH_DEBUG_BRANCH" {
			assert.Equal(t, debugBranch, envVar["value"])
			foundDebugBranch = true
		}
	}
	assert.True(t, foundDebugBranch, "RALPH_DEBUG_BRANCH environment variable not found")
}

// TestWorkflowRender_DebugBranchSelectsWrapper asserts a workflow without a
// debug branch keeps the installed binary as its command and carries no setup
// script.
func TestWorkflowRender_DebugBranchSelectsWrapper(t *testing.T) {
	tests := []struct {
		name        string
		debugBranch string
		wantCommand []interface{}
	}{
		{
			name:        "installed binary without debug branch",
			debugBranch: "",
			wantCommand: []interface{}{"ralph"},
		},
		{
			name:        "debug script with debug branch",
			debugBranch: "feat/debug-mode",
			wantCommand: []interface{}{"/bin/sh", "-c"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := &Workflow{
				ProjectName:   "test-project",
				Repo:          githubpkg.MakeRepo("owner", "repo"),
				CloneBranch:   "main",
				ProjectBranch: "feature-branch",
				ProjectPath:   "project.yaml",
				DebugBranch:   tt.debugBranch,
			}

			workflowYAML, err := wf.Render()
			require.NoError(t, err, "Render failed")

			var wfData map[string]interface{}
			require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

			spec := wfData["spec"].(map[string]interface{})
			container := spec["templates"].([]interface{})[0].(map[string]interface{})["container"].(map[string]interface{})
			assert.Equal(t, tt.wantCommand, container["command"])
		})
	}
}

func TestWorkflowRender_WithLabels(t *testing.T) {
	labels := map[string]string{
		"environment":            "production",
		"team":                   "platform",
		"app.kubernetes.io/name": "ralph",
	}

	wf := &Workflow{
		ProjectName:   "test-project",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "feature-branch",
		ProjectPath:   "project.yaml",
		Labels:        labels,
	}

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var wfData map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

	spec := wfData["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})

	podMetadata := tmpl["metadata"].(map[string]interface{})
	podLabels := podMetadata["labels"].(map[string]interface{})

	assert.Equal(t, "production", podLabels["environment"])
	assert.Equal(t, "platform", podLabels["team"])
	assert.Equal(t, "ralph", podLabels["app.kubernetes.io/name"])
}

func TestBaseBranchPassedToWorkflow(t *testing.T) {
	cfg := &config.RalphConfig{
		DefaultBranch: "config-base-branch",
		Workflow: config.WorkflowConfig{
			Namespace: "my-namespace",
		},
	}
	ctx := &execcontext.Context{}

	repoURL := "git@github.com:test/repo.git"
	cloneBranch := "main"
	projectBranch := "test-project"
	relProjectPath := "project.yaml"

	wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", repoURL, cloneBranch, projectBranch, "override-branch", "", relProjectPath, false, cfg, "")
	require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")

	assert.Equal(t, "override-branch", wf.BaseBranch, "BaseBranch should be set from the resolved baseBranch parameter")

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	spec := workflow["spec"].(map[string]interface{})

	arguments := spec["arguments"].(map[string]interface{})
	params := arguments["parameters"].([]interface{})

	var baseBranchParamValue string
	var hasBaseBranchParam bool
	for _, p := range params {
		paramMap := p.(map[string]interface{})
		if paramMap["name"] == "base-branch" {
			hasBaseBranchParam = true
			baseBranchParamValue = paramMap["value"].(string)
			break
		}
	}
	assert.True(t, hasBaseBranchParam, "base-branch parameter should exist")
	assert.Equal(t, "override-branch", baseBranchParamValue, "base-branch parameter should be override-branch")

	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	args := container["args"].([]interface{})
	var hasBaseArg bool
	for i, a := range args {
		if a == "--base" && i+1 < len(args) && args[i+1] == "override-branch" {
			hasBaseArg = true
			break
		}
	}
	assert.True(t, hasBaseArg, "--base override-branch should be passed as a container arg")
}

func TestItemsPassedToWorkflow(t *testing.T) {
	cfg := &config.RalphConfig{
		DefaultBranch: "main",
		Workflow: config.WorkflowConfig{
			Namespace: "my-namespace",
		},
	}
	ctx := &execcontext.Context{}

	wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", ".spec.tasks", "project.yaml", false, cfg, "")
	require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")

	assert.Equal(t, ".spec.tasks", wf.Items, "Items should be set from the resolved items parameter")

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	spec := workflow["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	args := container["args"].([]interface{})
	var hasItemsArg bool
	for i, a := range args {
		if a == "--items" && i+1 < len(args) && args[i+1] == ".spec.tasks" {
			hasItemsArg = true
			break
		}
	}
	assert.True(t, hasItemsArg, "--items .spec.tasks should be passed as a container arg")

	assert.NotContains(t, args, "--cleanup", "args should not carry --cleanup now that cleanup is the default")
}

func TestItemsDefaultsToExplicitDot(t *testing.T) {
	cfg := &config.RalphConfig{
		DefaultBranch: "main",
		Workflow: config.WorkflowConfig{
			Namespace: "my-namespace",
		},
	}
	ctx := &execcontext.Context{}

	wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
	require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	spec := workflow["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	args := container["args"].([]interface{})
	assert.Contains(t, args, "--items", "args should always carry the item query as --items")
	assert.Contains(t, args, ".", "args should carry the default item query . when the resolved query is unset")
	assert.NotContains(t, args, "--cleanup", "args should not contain --cleanup")
}

func TestKubeContextOverride(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	cfg := &config.RalphConfig{
		DefaultBranch: "main",
		Workflow: config.WorkflowConfig{
			Context:   "config-context",
			Namespace: "my-namespace",
		},
	}

	t.Run("context override takes precedence over config", func(t *testing.T) {
		ctx := &execcontext.Context{}
		ctx.SetKubeContext("override-context")

		wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
		require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")

		assert.Equal(t, "override-context", wf.KubeContext, "KubeContext should be set from context override")
	})

	t.Run("falls back to config when context override is empty", func(t *testing.T) {
		ctx := &execcontext.Context{}

		wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
		require.NoError(t, err)

		assert.Equal(t, "config-context", wf.KubeContext, "KubeContext should fall back to config")
	})
}

// TestNamespaceOverride asserts the namespace flag override takes precedence
// over the workflow namespace in .ralph/config.yaml for remote workflow
// submission and followed logs, and falls back to the config value when no
// override is given.
func TestNamespaceOverride(t *testing.T) {
	cfg := &config.RalphConfig{
		DefaultBranch: "main",
		Workflow: config.WorkflowConfig{
			Context:   "config-context",
			Namespace: "config-namespace",
		},
	}

	t.Run("namespace override takes precedence over config", func(t *testing.T) {
		ctx := &execcontext.Context{}
		ctx.SetKubeNamespace("override-namespace")

		wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
		require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")

		assert.Equal(t, "override-namespace", wf.Namespace, "Namespace should be set from the namespace override")
	})

	t.Run("falls back to config when namespace override is empty", func(t *testing.T) {
		ctx := &execcontext.Context{}

		wf, err := GenerateWorkflowWithGitInfo(ctx, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
		require.NoError(t, err)

		assert.Equal(t, "config-namespace", wf.Namespace, "Namespace should fall back to config")
	})
}

func TestWorkflowRender_CommandField(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "test-project",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "feature-branch",
		ProjectPath:   "project.yaml",
		Command:       []string{"echo", "hello world"},
		Model:         "provider/model",
		Agent:         "some-agent",
	}

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var wfData map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

	spec := wfData["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	command := container["command"].([]interface{})
	args := container["args"].([]interface{})

	assert.Equal(t, "ralph", command[0], "Command should be 'ralph'")
	assert.Equal(t, []interface{}{
		"workflow", "command",
		"--repo", "owner/repo",
		"--clone", "main",
		"--",
		"echo", "hello world",
	}, args, "Args should invoke `ralph workflow command` with the repo, clone branch, and command tokens after --")
}

func TestWorkflowRender_CommandFieldShell(t *testing.T) {
	tests := []struct {
		name    string
		command string
	}{
		{
			name:    "pipes variables and chaining",
			command: "echo hello | tr a-z A-Z && echo $HOME > out.txt",
		},
		{
			name:    "quotes and globs",
			command: `printf '%s\n' "hello world" | tr a-z A-Z > "$HOME/out.txt" && ls *.go`,
		},
		{
			name:    "newlines and leading whitespace",
			command: "  echo first\n  echo second  \n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := &Workflow{
				ProjectName:   "test-project",
				Repo:          githubpkg.MakeRepo("owner", "repo"),
				CloneBranch:   "main",
				ProjectBranch: "feature-branch",
				ProjectPath:   "project.yaml",
				Command:       []string{tt.command},
				Shell:         true,
			}

			workflowYAML, err := wf.Render()
			require.NoError(t, err, "Render failed")

			var wfData map[string]interface{}
			require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

			spec := wfData["spec"].(map[string]interface{})
			templates := spec["templates"].([]interface{})
			tmpl := templates[0].(map[string]interface{})
			container := tmpl["container"].(map[string]interface{})

			command := container["command"].([]interface{})
			args := container["args"].([]interface{})

			assert.Equal(t, "ralph", command[0], "Command should be 'ralph'")
			assert.Equal(t, []interface{}{
				"workflow", "command",
				"--repo", "owner/repo",
				"--clone", "main",
				"--shell",
				"--",
				tt.command,
			}, args, "Args should pass the shell command string unchanged as one argument")
		})
	}
}

func TestWorkflowRender_CommandFieldEmpty(t *testing.T) {
	wf := &Workflow{
		ProjectName:   "test-project",
		Repo:          githubpkg.MakeRepo("owner", "repo"),
		CloneBranch:   "main",
		ProjectBranch: "feature-branch",
		ProjectPath:   "project.yaml",
		Command:       nil,
	}

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var wfData map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &wfData), "Failed to parse workflow YAML")

	spec := wfData["spec"].(map[string]interface{})
	templates := spec["templates"].([]interface{})
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	args := container["args"].([]interface{})

	assert.NotContains(t, args, "--command", "Args should not contain --command when Command is empty/nil")
}

// TestGenerateWorkflow_OpenCodeSecret asserts the workflow pod mounts the
// Secret workflow.opencodeSecret names at /secrets/opencode. When the field is
// unset the pod keeps the default opencode-credentials volume, and the
// github-credentials mount is unaffected either way.
func TestGenerateWorkflow_OpenCodeSecret(t *testing.T) {
	tests := []struct {
		name           string
		openCodeSecret string
		wantVolumeName string
		wantSecretName string
	}{
		{
			name:           "unset mounts the default Secret",
			wantVolumeName: k8s.OpenCodeSecretName,
			wantSecretName: k8s.OpenCodeSecretName,
		},
		{
			name:           "set mounts the named Secret",
			openCodeSecret: "opencode-ai-gateway",
			wantVolumeName: "opencode-ai-gateway",
			wantSecretName: "opencode-ai-gateway",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.RalphConfig{
				Workflow: config.WorkflowConfig{OpenCodeSecret: tt.openCodeSecret},
			}

			wf, err := GenerateWorkflowWithGitInfo(&execcontext.Context{}, "test-project", "git@github.com:test/repo.git", "main", "test-project", "main", "", "project.yaml", false, cfg, "")
			require.NoError(t, err, "GenerateWorkflowWithGitInfo failed")
			workflowYAML, err := wf.Render()
			require.NoError(t, err, "Render failed")

			var workflow map[string]interface{}
			require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

			spec := workflow["spec"].(map[string]interface{})
			templates := spec["templates"].([]interface{})
			tmpl := templates[0].(map[string]interface{})
			container := tmpl["container"].(map[string]interface{})
			volumes := tmpl["volumes"].([]interface{})
			mounts := container["volumeMounts"].([]interface{})

			vol := volumeByName(volumes, tt.wantVolumeName)
			require.NotNil(t, vol, "volume %q not found", tt.wantVolumeName)
			secret := vol["secret"].(map[string]interface{})
			assert.Equal(t, tt.wantSecretName, secret["secretName"], "volume should mount the named Secret")

			if tt.wantSecretName != k8s.OpenCodeSecretName {
				assert.Nil(t, volumeByName(volumes, k8s.OpenCodeSecretName), "no volume should mount the default Secret")
			}

			mount := mountByName(mounts, tt.wantVolumeName)
			require.NotNil(t, mount, "mount %q not found", tt.wantVolumeName)
			assert.Equal(t, "/secrets/opencode", mount["mountPath"], "opencode mount path should be fixed")
			assert.Equal(t, true, mount["readOnly"], "opencode mount should be read-only")

			githubVol := volumeByName(volumes, "github-credentials")
			require.NotNil(t, githubVol, "github-credentials volume not found")
			githubSecret := githubVol["secret"].(map[string]interface{})
			assert.Equal(t, k8s.GitHubSecretName, githubSecret["secretName"], "github volume should be unaffected")

			githubMount := mountByName(mounts, "github-credentials")
			require.NotNil(t, githubMount, "github-credentials mount not found")
			assert.Equal(t, "/secrets/github", githubMount["mountPath"], "github mount should be unaffected")
		})
	}
}

func volumeByName(volumes []interface{}, name string) map[string]interface{} {
	for _, v := range volumes {
		vol, ok := v.(map[string]interface{})
		if ok && vol["name"] == name {
			return vol
		}
	}
	return nil
}

func mountByName(mounts []interface{}, name string) map[string]interface{} {
	for _, m := range mounts {
		mount, ok := m.(map[string]interface{})
		if ok && mount["name"] == name {
			return mount
		}
	}
	return nil
}

func TestGenerateCommandWorkflow(t *testing.T) {
	repo, err := githubpkg.ParseRemoteURL("git@github.com:testowner/testrepo.git")
	require.NoError(t, err)

	wf := &Workflow{
		ProjectName: "command",
		Repo:        repo,
		CloneBranch: "main",
		Command:     []string{"echo", "hello"},
		Verbose:     true,
		NoServices:  true,
	}

	assert.Equal(t, "command", wf.ProjectName)
	assert.Equal(t, "main", wf.CloneBranch)
	assert.Equal(t, []string{"echo", "hello"}, wf.Command)
	assert.False(t, wf.Shell, "direct token execution is the default")
	assert.True(t, wf.Verbose)
	assert.True(t, wf.NoServices)
	assert.Equal(t, "testowner", wf.Repo.Owner)
	assert.Equal(t, "testrepo", wf.Repo.Name)

	workflowYAML, err := wf.Render()
	require.NoError(t, err, "Render failed")

	var workflow map[string]interface{}
	require.NoError(t, yaml.Unmarshal([]byte(workflowYAML), &workflow), "Failed to parse generated workflow YAML")

	assert.Equal(t, "argoproj.io/v1alpha1", workflow["apiVersion"])
	assert.Equal(t, "Workflow", workflow["kind"])

	metadata, ok := workflow["metadata"].(map[string]interface{})
	require.True(t, ok, "metadata is not a map")
	generateName, ok := metadata["generateName"].(string)
	require.True(t, ok && strings.HasPrefix(generateName, "ralph-command-"), "generateName = %v, want prefix ralph-command-", generateName)

	labels, ok := metadata["labels"].(map[string]interface{})
	require.True(t, ok, "metadata labels is not a map")
	assert.Equal(t, "ralph", labels["app.kubernetes.io/managed-by"], "workflow metadata should contain app.kubernetes.io/managed-by=ralph")

	spec, ok := workflow["spec"].(map[string]interface{})
	require.True(t, ok, "spec is not a map")

	templates, ok := spec["templates"].([]interface{})
	require.True(t, ok && len(templates) > 0, "templates is empty or not a list")
	tmpl := templates[0].(map[string]interface{})
	container := tmpl["container"].(map[string]interface{})

	command := container["command"].([]interface{})
	args := container["args"].([]interface{})

	assert.Equal(t, "ralph", command[0], "Command should be 'ralph'")
	assert.Equal(t, []interface{}{
		"workflow", "command",
		"--repo", "testowner/testrepo",
		"--clone", "main",
		"--verbose",
		"--",
		"echo", "hello",
	}, args, "Flags should come before -- so they are not read as command tokens")
}

// TestGenerateWorkflow_InstructionsReadError asserts a non-missing instructions
// file read failure is returned instead of silently producing a workflow with
// empty instructions.
func TestGenerateWorkflow_InstructionsReadError(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".ralph", "instructions.md"), 0755))
	t.Chdir(dir)

	_, err := GenerateWorkflow(&execcontext.Context{}, "test-project", "main", "test-project", "main", "", false, "git@github.com:test/repo.git", "project.yaml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to read instructions file")
}

// TestGenerateCommandWorkflowShellMode asserts the shell mode from the command
// context reaches the generated workflow while the default stays direct.
func TestGenerateCommandWorkflowShellMode(t *testing.T) {
	tests := []struct {
		name      string
		shell     bool
		wantShell bool
	}{
		{name: "tokens run directly by default", wantShell: false},
		{name: "shell mode is carried to the workflow", shell: true, wantShell: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("KUBERNETES_SERVICE_HOST", "")
			t.Chdir(t.TempDir())

			ctx := &execcontext.Context{}
			ctx.SetCommand([]string{"echo hello && echo world"})
			ctx.SetShell(tt.shell)

			wf, err := GenerateCommandWorkflow(ctx, "main", "git@github.com:test/repo.git")
			require.NoError(t, err, "GenerateCommandWorkflow failed")
			assert.Equal(t, tt.wantShell, wf.Shell)
		})
	}
}

// TestGenerateCommandWorkflowKubeTargetingOverride asserts the --context and
// --namespace overrides on `ralph command` take precedence over the workflow
// context and namespace in .ralph/config.yaml for the submitted workflow and
// its streamed logs, and fall back to the config values when no override is
// given.
func TestGenerateCommandWorkflowKubeTargetingOverride(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".ralph"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".ralph", "config.yaml"), []byte("workflow:\n  context: config-context\n  namespace: config-namespace\n"), 0644))

	ctx := &execcontext.Context{}
	ctx.SetCommand([]string{"echo", "hello"})

	t.Run("context and namespace overrides take precedence over config", func(t *testing.T) {
		t.Chdir(dir)
		ctx.SetKubeContext("override-context")
		ctx.SetKubeNamespace("override-namespace")

		wf, err := GenerateCommandWorkflow(ctx, "main", "git@github.com:test/repo.git")
		require.NoError(t, err, "GenerateCommandWorkflow failed")
		assert.Equal(t, "override-context", wf.KubeContext, "the context override wins over the config value")
		assert.Equal(t, "override-namespace", wf.Namespace, "the namespace override wins over the config value")
	})

	t.Run("falls back to config when overrides are empty", func(t *testing.T) {
		t.Chdir(dir)
		ctx.SetKubeContext("")
		ctx.SetKubeNamespace("")

		wf, err := GenerateCommandWorkflow(ctx, "main", "git@github.com:test/repo.git")
		require.NoError(t, err, "GenerateCommandWorkflow failed")
		assert.Equal(t, "config-context", wf.KubeContext, "the workflow falls back to the config context")
		assert.Equal(t, "config-namespace", wf.Namespace, "the workflow falls back to the config namespace")
	})
}
