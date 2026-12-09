package workflow

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/zon/ralph/internal/argo"
	"github.com/zon/ralph/internal/config"
	githubpkg "github.com/zon/ralph/internal/github"
	"go.yaml.in/yaml/v4"
)

// Workflow holds all inputs required to generate and submit an Argo Workflow for a ralph run.
type Workflow struct {
	// ProjectName is used in the workflow's generateName field (e.g. "my-feature").
	ProjectName string
	// GenerateName overrides the workflow's generateName field. When empty the
	// name defaults to "ralph-<ProjectName>-".
	GenerateName string
	// Repo is the GitHub repository.
	Repo githubpkg.Repo
	// CloneBranch is the branch the container clones initially (typically the base/current branch).
	CloneBranch string
	// ProjectBranch is the branch the container creates/checks-out to do its work.
	ProjectBranch string
	// ProjectPath is the relative path to the project YAML file inside the repo.
	ProjectPath string
	// Instructions is the contents of the instructions file to inject into the container (may be empty).
	Instructions string
	// Verbose controls whether the ralph command inside the container runs with --verbose.
	Verbose bool
	// DebugBranch, when non-empty, causes the workflow to checkout that branch of the ralph repo
	// into /workspace/ralph and invoke ralph via `go run` instead of the built binary.
	DebugBranch string
	// Image is the container image for the workflow.
	Image Image
	// ConfigMaps are the ConfigMaps to mount into the container.
	ConfigMaps []config.ConfigMapMount
	// Secrets are the Secrets to mount into the container.
	Secrets []config.SecretMount
	// OpenCodeSecret is the Secret mounted for OpenCode at /secrets/opencode.
	// An empty value falls back to the default, the Secret ralph setup writes.
	OpenCodeSecret string
	// Env is the environment variables to set in the container.
	Env map[string]config.EnvVar
	// KubeContext is the Argo workflow context label.
	KubeContext string
	// Namespace is the Kubernetes namespace for workflow submission.
	Namespace string
	// BaseBranch is the base branch for PR creation, already resolved by the caller.
	BaseBranch string
	// Items is the item query selecting the item array, already resolved by the
	// caller. The manifest always carries it as an explicit --items argument. An
	// empty value falls back to ".", so the container never re-resolves it from config.
	Items string
	// NoServices controls whether the ralph command inside the container runs with --no-services.
	NoServices bool
	// Model overrides the AI model from config.
	Model string
	// Agent overrides the opencode agent from config.
	Agent string
	// Variant overrides the model variant from config.
	Variant string
	// Labels are the Kubernetes labels to apply to the workflow pod.
	Labels map[string]string
	// Resources holds the CPU and memory requests and limits for the executor container.
	Resources config.WorkflowResources
	// Command is the command tokens to pass to `ralph workflow command -- <tokens>`.
	Command []string
	// Shell runs Command as one shell command string through sh -c instead of
	// executing the tokens directly.
	Shell bool
	// Loop carries the loop invocation the container runs when set. When set,
	// the container script calls `ralph workflow loop` instead of `ralph workflow run`.
	Loop *LoopSpec
	// Prompt carries the prompt invocation the container runs when set. When
	// set, the container script calls `ralph workflow prompt` instead of
	// `ralph workflow run`.
	Prompt *PromptSpec
}

// LoopSpec carries the loop invocation a loop workflow runs: the slug, steps,
// and maximum iterations.
type LoopSpec struct {
	Slug  string
	Steps []string
	Max   int
}

// PromptSpec carries the prompt invocation a prompt workflow runs: the prompt
// branch, the optional work-stream prefix, and the prompt text. The prefix is
// checked again in the container and the text is sent as one container
// argument. A spec with a prefix and no branch leaves the container to propose
// the prompt slug and create <prefix>/<prompt-slug>.
type PromptSpec struct {
	Branch string
	Prefix string
	Text   string
}

// Render produces the Argo Workflow YAML string for this Workflow.
func (w *Workflow) Render() (string, error) {
	params := map[string]string{
		"project-path":    w.ProjectPath,
		"instructions-md": w.Instructions,
		"base-branch":     w.BaseBranch,
	}

	wfLabels := map[string]string{
		"app.kubernetes.io/managed-by": "ralph",
	}
	for k, v := range w.Labels {
		wfLabels[k] = v
	}

	spec := map[string]interface{}{
		"entrypoint": "ralph-executor",
		"ttlStrategy": map[string]interface{}{
			"secondsAfterCompletion": 86400,
		},
		"podGC": map[string]interface{}{
			"strategy":            "OnWorkflowCompletion",
			"deleteDelayDuration": "10m",
		},
		"arguments": map[string]interface{}{
			"parameters": buildParameters(params),
		},
		"templates": []interface{}{
			w.buildMainTemplate(),
		},
	}
	// A prompt that names only a prefix has no branch to lock. The launcher
	// mutex already serializes its work stream, and a lock named from the
	// prefix would collide with that mutex and deadlock the launcher run.
	if lock := w.lockBranch(); lock != "" {
		spec["synchronization"] = map[string]interface{}{
			"mutexes": []interface{}{
				map[string]interface{}{
					"name": sanitizeName(lock),
				},
			},
		}
	}

	generateName := w.GenerateName
	if generateName == "" {
		generateName = fmt.Sprintf("ralph-%s-", sanitizeName(w.ProjectName))
	}

	wf := map[string]interface{}{
		"apiVersion": "argoproj.io/v1alpha1",
		"kind":       "Workflow",
		"metadata": map[string]interface{}{
			"generateName": generateName,
			"labels":       wfLabels,
		},
		"spec": spec,
	}

	yamlData, err := yaml.Marshal(wf)
	if err != nil {
		return "", fmt.Errorf("failed to marshal workflow to YAML: %w", err)
	}
	return string(yamlData), nil
}

// Submit renders and submits this Workflow to Argo, returning the workflow name.
// Malformed resource values are rejected here, before anything is handed to Argo.
func (w *Workflow) Submit(ctx context.Context, client argo.Client) (string, error) {
	if err := config.ValidateWorkflowResources(w.Resources); err != nil {
		return "", fmt.Errorf("invalid workflow resources: %w", err)
	}
	workflowYAML, err := w.Render()
	if err != nil {
		return "", err
	}
	return client.SubmitYAML(ctx, workflowYAML, argo.K8sContext{Name: w.KubeContext, Namespace: w.Namespace})
}

func (w *Workflow) buildMainTemplate() map[string]interface{} {
	var command []string
	var args []string

	switch {
	case len(w.Command) > 0:
		command = []string{"ralph"}
		args = []string{
			"workflow", "command",
			"--repo", w.Repo.Owner + "/" + w.Repo.Name,
			"--clone", w.CloneBranch,
		}
		if w.Shell {
			args = append(args, "--shell")
		}
		if w.Verbose {
			args = append(args, "--verbose")
		}
		args = append(args, "--")
		args = append(args, w.Command...)

	case w.Loop != nil:
		command = []string{"ralph"}
		args = []string{"workflow", "loop"}
		if w.Loop.Slug != "" {
			args = append(args, "--slug", w.Loop.Slug)
		}
		args = append(args,
			"--repo", w.Repo.Owner+"/"+w.Repo.Name,
			"--clone", w.CloneBranch,
			"--bot-name", config.DefaultAppName+"[bot]",
			"--bot-email", config.DefaultAppName+"[bot]@users.noreply.github.com",
		)
		if w.Loop.Max > 0 {
			args = append(args, "--max", strconv.Itoa(w.Loop.Max))
		}
		for _, step := range w.Loop.Steps {
			args = append(args, "--step", step)
		}
		if w.Verbose {
			args = append(args, "--verbose")
		}
		if w.Model != "" {
			args = append(args, "--model", w.Model)
		}
		if w.Variant != "" {
			args = append(args, "--variant", w.Variant)
		}
		if w.Agent != "" {
			args = append(args, "--agent", w.Agent)
		}

	case w.Prompt != nil:
		command = []string{"ralph"}
		args = []string{
			"workflow", "prompt",
			"--repo", w.Repo.Owner + "/" + w.Repo.Name,
			"--clone", w.CloneBranch,
		}
		if branch := w.promptBranch(); branch != "" {
			args = append(args, "--branch", branch)
		}
		args = append(args, "--base", w.BaseBranch)
		if w.Prompt.Prefix != "" {
			args = append(args, "--prefix", w.Prompt.Prefix)
		}
		if w.NoServices {
			args = append(args, "--no-services")
		}
		if w.Verbose {
			args = append(args, "--verbose")
		}
		if w.Model != "" {
			args = append(args, "--model", w.Model)
		}
		if w.Variant != "" {
			args = append(args, "--variant", w.Variant)
		}
		if w.Agent != "" {
			args = append(args, "--agent", w.Agent)
		}
		args = appendPromptArg(args, w.Prompt.Text)

	default:
		command = []string{"ralph"}
		args = []string{
			"workflow", "run",
			"--repo", w.Repo.Owner + "/" + w.Repo.Name,
			"--project-path", "{{workflow.parameters.project-path}}",
			"--project-branch", w.ProjectBranch,
			"--base", w.BaseBranch,
		}
		itemsQuery := w.Items
		if itemsQuery == "" {
			itemsQuery = "."
		}
		args = append(args, "--items", itemsQuery)
		if w.NoServices {
			args = append(args, "--no-services")
		}
		if w.Verbose {
			args = append(args, "--verbose")
		}
		if w.Model != "" {
			args = append(args, "--model", w.Model)
		}
		if w.Variant != "" {
			args = append(args, "--variant", w.Variant)
		}
		if w.Agent != "" {
			args = append(args, "--agent", w.Agent)
		}
	}

	if w.DebugBranch != "" {
		command, args = debugContainerCommand(command, args)
	}

	volumeMounts, volumes := buildVolumeSet(w.ConfigMaps, w.Secrets, w.OpenCodeSecret)

	container := map[string]interface{}{
		"image":        resolveImage(w.Image.Repository, w.Image.Tag),
		"command":      command,
		"args":         args,
		"env":          w.buildEnvVars(),
		"volumeMounts": volumeMounts,
		"workingDir":   "/workspace",
	}
	if resources := buildResources(w.Resources); len(resources) > 0 {
		container["resources"] = resources
	}

	template := map[string]interface{}{
		"name":      "ralph-executor",
		"container": container,
		"volumes":   volumes,
	}

	if len(w.Labels) > 0 {
		template["metadata"] = map[string]interface{}{
			"labels": w.Labels,
		}
	}

	return template
}

// debugWrapperScript checks for the Go toolchain, clones the Ralph source
// branch into /workspace/ralph, and installs a ralph wrapper that runs the
// clone with go run. The workflow container runs this script in place of the
// normal ralph command when a debug branch is set. The branch arrives through
// RALPH_DEBUG_BRANCH so a branch name is never interpolated into the shell
// script. A missing toolchain fails before the clone so no project work runs.
const debugWrapperScript = `set -e
if ! command -v go >/dev/null 2>&1; then
  echo "error: debug mode requires the Go toolchain, which the default Ralph image does not include. Set workflow.image to a Go toolchain image such as ghcr.io/zon/go-dev." >&2
  exit 1
fi
echo "Debug mode: cloning ralph branch '${RALPH_DEBUG_BRANCH}' to /workspace/ralph..."
git clone -b "${RALPH_DEBUG_BRANCH}" https://github.com/zon/ralph.git /workspace/ralph
cat > /usr/local/bin/ralph <<'RALPH_DEBUG_WRAPPER'
#!/bin/sh
cd /workspace/ralph && exec go run ./cmd/ralph/main.go "$@"
RALPH_DEBUG_WRAPPER
chmod +x /usr/local/bin/ralph
exec "$@"
`

// debugContainerCommand wraps the container command in the debug shell script.
// The script name takes $0 and the original command and its arguments become
// "$@", so the script runs the command unchanged after installing the wrapper,
// without quoting or re-parsing any argument.
func debugContainerCommand(command, args []string) ([]string, []string) {
	debugArgs := append([]string{debugWrapperScript, "ralph-debug"}, command...)
	debugArgs = append(debugArgs, args...)
	return []string{"/bin/sh", "-c"}, debugArgs
}

// promptBranch returns the branch a prompt workflow checks out. The branch on
// the prompt spec wins, falling back to the workflow's project branch so the
// lock and the container argument name the same branch.
func (w *Workflow) promptBranch() string {
	if w.Prompt != nil && w.Prompt.Branch != "" {
		return w.Prompt.Branch
	}
	return w.ProjectBranch
}

// lockBranch returns the branch whose workflow lock the manifest takes.
func (w *Workflow) lockBranch() string {
	if w.Prompt != nil {
		return w.promptBranch()
	}
	return w.ProjectBranch
}

// appendPromptArg appends the prompt text as one container argument. A prompt
// that starts with a dash uses the equals form so the container parser does not
// mistake it for a flag.
func appendPromptArg(args []string, prompt string) []string {
	if strings.HasPrefix(prompt, "-") {
		return append(args, "--prompt="+prompt)
	}
	return append(args, "--prompt", prompt)
}

func (w *Workflow) buildEnvVars() []map[string]interface{} {
	envVars := []map[string]interface{}{
		{"name": "GIT_REPO_URL", "value": w.Repo.CloneURL()},
		{"name": "GITHUB_REPO_OWNER", "value": w.Repo.Owner},
		{"name": "GITHUB_REPO_NAME", "value": w.Repo.Name},
		{"name": "GIT_BRANCH", "value": w.CloneBranch},
		{"name": "PROJECT_BRANCH", "value": w.ProjectBranch},
		{"name": "PROJECT_PATH", "value": "{{workflow.parameters.project-path}}"},
		{"name": "INSTRUCTIONS_MD", "value": "{{workflow.parameters.instructions-md}}"},
		{"name": "RALPH_WORKFLOW_EXECUTION", "value": "true"},
		{"name": "RALPH_DEBUG_BRANCH", "value": w.DebugBranch},
		{"name": "RALPH_VERBOSE", "value": fmt.Sprintf("%t", w.Verbose)},
		{"name": "RALPH_NO_SERVICES", "value": fmt.Sprintf("%t", w.NoServices)},
	}

	for _, key := range slices.Sorted(maps.Keys(w.Env)) {
		envVar := w.Env[key]
		if envVar.SecretKeyRef != nil {
			envVars = append(envVars, map[string]interface{}{
				"name": key,
				"valueFrom": map[string]interface{}{
					"secretKeyRef": map[string]interface{}{
						"name": envVar.SecretKeyRef.Name,
						"key":  envVar.SecretKeyRef.Key,
					},
				},
			})
			continue
		}
		envVars = append(envVars, map[string]interface{}{
			"name":  key,
			"value": envVar.Value,
		})
	}

	return envVars
}
