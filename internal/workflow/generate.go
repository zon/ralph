package workflow

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/zon/ralph/internal/config"
	execcontext "github.com/zon/ralph/internal/context"
	githubpkg "github.com/zon/ralph/internal/github"
	"github.com/zon/ralph/internal/version"
)

// DefaultContainerVersion returns the default container image tag read from the embedded VERSION file.
// Kept as a function for use in tests.
func DefaultContainerVersion() string {
	return version.Version()
}

// GenerateWorkflow builds a Workflow for remote execution.
// cloneBranch is the branch the container will clone (current local branch).
// projectBranch is the branch the container will create and work on (derived from the project file name).
// baseBranch is the already-resolved base branch for PR creation (see specs/ralph/run.md).
// items is the already-resolved item query selecting the item array. It is resolved by the caller so
// the workflow container does not re-resolve it from config.
// repoURL is the git remote URL and relProjectPath is the project file path relative to the repo root.
// Both are resolved by the caller so that git and GitHub discovery are decoupled from generation logic.
func GenerateWorkflow(ctx *execcontext.Context, projectName, cloneBranch, projectBranch, baseBranch, items string, verbose bool, repoURL, relProjectPath string) (*Workflow, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("failed to get working directory: %w", err)
	}

	var instructions string
	if ctx.InstructionsMD() != "" {
		instructions = ctx.InstructionsMD()
	} else {
		data, err := os.ReadFile(filepath.Join(cwd, ".ralph", "instructions.md"))
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, fmt.Errorf("failed to read instructions file: %w", err)
			}
		} else {
			instructions = string(data)
		}
	}

	return GenerateWorkflowWithGitInfo(ctx, projectName, repoURL, cloneBranch, projectBranch, baseBranch, items, relProjectPath, verbose, cfg, instructions)
}

// GenerateWorkflowWithGitInfo builds a Workflow with provided git information, config,
// and instructions. It does not perform any I/O itself. The caller supplies the loaded
// config and instructions so that test doubles can be provided.
func GenerateWorkflowWithGitInfo(ctx *execcontext.Context, projectName, repoURL, cloneBranch, projectBranch, baseBranch, items string, relProjectPath string, verbose bool, cfg *config.RalphConfig, instructions string) (*Workflow, error) {
	repo, err := githubpkg.ParseRemoteURL(repoURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse repository from URL: %w", err)
	}

	workflowOptions, err := workflowOptionsFromConfig(cfg, ctx)
	if err != nil {
		return nil, err
	}

	return &Workflow{
		ProjectName:    projectName,
		Repo:           repo,
		CloneBranch:    cloneBranch,
		ProjectBranch:  projectBranch,
		ProjectPath:    relProjectPath,
		Instructions:   instructions,
		Verbose:        verbose,
		DebugBranch:    ctx.DebugBranch(),
		BaseBranch:     baseBranch,
		Items:          items,
		Image:          workflowOptions.Image,
		ConfigMaps:     workflowOptions.ConfigMaps,
		Secrets:        workflowOptions.Secrets,
		OpenCodeSecret: workflowOptions.OpenCodeSecret,
		Env:            workflowOptions.Env,
		KubeContext:    workflowOptions.KubeContext,
		Namespace:      workflowOptions.Namespace,
		NoServices:     ctx.NoServices(),
		Model:          ctx.Model(),
		Agent:          ctx.Agent(),
		Variant:        ctx.Variant(),
		Labels:         workflowOptions.Labels,
		Resources:      workflowOptions.Resources,
	}, nil
}

// GenerateLoopWorkflow builds a Workflow that runs the ralph loop inside the
// container. cloneBranch is the branch the container clones (the current local
// branch) and remoteURL is the git remote URL. Both are resolved by the caller so
// that git and GitHub discovery are decoupled from generation logic. The slug,
// steps, and max iterations are carried into the container as CLI arguments to
// `ralph workflow loop`.
func GenerateLoopWorkflow(ctx *execcontext.Context, slug string, steps []string, max int, cloneBranch, remoteURL string) (*Workflow, error) {
	ralphConfig, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}

	repo, err := githubpkg.ParseRemoteURL(remoteURL)
	if err != nil {
		return nil, err
	}

	opts, err := workflowOptionsFromConfig(ralphConfig, ctx)
	if err != nil {
		return nil, err
	}

	return &Workflow{
		ProjectName:    "loop",
		Repo:           repo,
		CloneBranch:    cloneBranch,
		Loop:           &LoopSpec{Slug: slug, Steps: steps, Max: max},
		Image:          opts.Image,
		ConfigMaps:     opts.ConfigMaps,
		Secrets:        opts.Secrets,
		OpenCodeSecret: opts.OpenCodeSecret,
		Env:            opts.Env,
		KubeContext:    opts.KubeContext,
		Namespace:      opts.Namespace,
		NoServices:     ctx.NoServices(),
		Model:          ctx.Model(),
		Agent:          ctx.Agent(),
		Variant:        ctx.Variant(),
		Labels:         opts.Labels,
		Resources:      opts.Resources,
		Verbose:        ctx.IsVerbose(),
	}, nil
}

// GeneratePromptWorkflow builds a Workflow that runs one OpenCode prompt inside
// the container. The prompt branch, base branch, prefix, and prompt text are
// resolved locally by the caller, so the container does not recompute them.
// cloneBranch is the branch the container clones and remoteURL is the git remote
// URL. namePrefix, when non-empty, names the workflow <namePrefix>-<prefix>-;
// otherwise the workflow keeps the ralph-prompt- name. The optional prefix is
// the work-stream prefix the container checks again before its own prompt work.
func GeneratePromptWorkflow(ctx *execcontext.Context, promptBranch, baseBranch, promptText, cloneBranch, remoteURL, namePrefix string, prefix ...string) (*Workflow, error) {
	ralphConfig, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}

	return GeneratePromptWorkflowWithConfig(ctx, ralphConfig, promptBranch, baseBranch, promptText, cloneBranch, remoteURL, namePrefix, prefix...)
}

// GeneratePromptWorkflowWithConfig builds a prompt workflow from the supplied
// config. A caller that has already loaded the cloned repository's config uses
// it so the workflow's image, mounts, environment, labels, and resources come
// from that checkout without reading the config again.
func GeneratePromptWorkflowWithConfig(ctx *execcontext.Context, ralphConfig *config.RalphConfig, promptBranch, baseBranch, promptText, cloneBranch, remoteURL, namePrefix string, prefix ...string) (*Workflow, error) {
	repo, err := githubpkg.ParseRemoteURL(remoteURL)
	if err != nil {
		return nil, err
	}

	opts, err := workflowOptionsFromConfig(ralphConfig, ctx)
	if err != nil {
		return nil, err
	}

	if len(prefix) > 1 {
		return nil, fmt.Errorf("expected at most one prompt prefix, got %d", len(prefix))
	}
	promptPrefix := ""
	if len(prefix) > 0 {
		promptPrefix = prefix[0]
	}

	generateName := ""
	if namePrefix != "" && promptPrefix != "" {
		generateName = fmt.Sprintf("%s-%s-", sanitizeName(namePrefix), sanitizeName(promptPrefix))
	}

	return &Workflow{
		ProjectName:    "prompt",
		GenerateName:   generateName,
		Repo:           repo,
		CloneBranch:    cloneBranch,
		ProjectBranch:  promptBranch,
		BaseBranch:     baseBranch,
		Prompt:         &PromptSpec{Branch: promptBranch, Prefix: promptPrefix, Text: promptText},
		DebugBranch:    ctx.DebugBranch(),
		NoServices:     ctx.NoServices(),
		Model:          ctx.Model(),
		Agent:          ctx.Agent(),
		Variant:        ctx.Variant(),
		Image:          opts.Image,
		ConfigMaps:     opts.ConfigMaps,
		Secrets:        opts.Secrets,
		OpenCodeSecret: opts.OpenCodeSecret,
		Env:            opts.Env,
		KubeContext:    opts.KubeContext,
		Namespace:      opts.Namespace,
		Labels:         opts.Labels,
		Resources:      opts.Resources,
		Verbose:        ctx.IsVerbose(),
	}, nil
}

// GenerateCommandWorkflow builds a Workflow for remote command execution,
// cloning the current branch and running the supplied command.
// remoteURL is resolved by the caller so that git discovery is decoupled
// from generation logic.
func GenerateCommandWorkflow(ctx *execcontext.Context, cloneBranch, remoteURL string) (*Workflow, error) {
	ralphConfig, err := config.LoadConfig()
	if err != nil {
		return nil, err
	}

	repo, err := githubpkg.ParseRemoteURL(remoteURL)
	if err != nil {
		return nil, err
	}

	opts, err := workflowOptionsFromConfig(ralphConfig, ctx)
	if err != nil {
		return nil, err
	}

	return &Workflow{
		ProjectName:    "command",
		Repo:           repo,
		CloneBranch:    cloneBranch,
		Command:        ctx.Command(),
		Shell:          ctx.Shell(),
		Verbose:        ctx.IsVerbose(),
		DebugBranch:    ctx.DebugBranch(),
		NoServices:     ctx.NoServices(),
		Model:          ctx.Model(),
		Agent:          ctx.Agent(),
		Image:          opts.Image,
		ConfigMaps:     opts.ConfigMaps,
		Secrets:        opts.Secrets,
		OpenCodeSecret: opts.OpenCodeSecret,
		Env:            opts.Env,
		KubeContext:    opts.KubeContext,
		Namespace:      opts.Namespace,
		Labels:         opts.Labels,
		Resources:      opts.Resources,
	}, nil
}

// resolveImage returns the container image string from config, falling back to the default.
func resolveImage(imageRepository, imageTag string) string {
	imageRepo := "ghcr.io/zon/ralph"
	imageVersion := DefaultContainerVersion()
	if imageRepository != "" {
		imageRepo = imageRepository
	}
	if imageTag != "" {
		imageVersion = imageTag
	}
	return fmt.Sprintf("%s:%s", imageRepo, imageVersion)
}
