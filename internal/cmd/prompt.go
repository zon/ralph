package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mattn/go-isatty"

	"github.com/zon/ralph/internal/ai"
	"github.com/zon/ralph/internal/argo"
	"github.com/zon/ralph/internal/basesync"
	"github.com/zon/ralph/internal/config"
	execcontext "github.com/zon/ralph/internal/context"
	"github.com/zon/ralph/internal/git"
	"github.com/zon/ralph/internal/github"
	"github.com/zon/ralph/internal/notify"
	"github.com/zon/ralph/internal/opencode"
	orchestrationRun "github.com/zon/ralph/internal/orchestration/run"
	"github.com/zon/ralph/internal/output"
	"github.com/zon/ralph/internal/services"
	"github.com/zon/ralph/internal/workspace"
)

// promptSlugProposer proposes a branch slug from a description of the branch's
// work.
type promptSlugProposer interface {
	ProposeSlug(description string) (string, error)
}

// promptGitClient reports the branch the prompt starts from, switches the
// current checkout to the prompt branch, records the branch tip, reads the
// commits the pass made, renames the prompt branch, synchronizes the prompt
// branch with its base branch, and pushes the branch after commits.
type promptGitClient interface {
	CurrentBranch() (string, error)
	SwitchToBranch(slug string) error
	FetchBranch(branch string) error
	NeedsMerge(branch string) (bool, error)
	Merge(branch string) error
	AbortMerge() error
	VerifyMerge(branch string) error
	HeadCommit() (string, error)
	GetCommitLog(base string, limit int) (string, error)
	RenameBranch(oldName, newName string) error
	Push() error
	CheckoutBranch(name string) error
	IsBranchSyncedWithRemote(branch string) error
}

// promptPRClient lists open pull requests for a prefix and generates a pull
// request summary from the prompt to open a pull request to the resolved base
// branch.
type promptPRClient interface {
	ListOpenPullRequests(prefix string) ([]github.PullRequest, error)
	CreatePromptPR(prompt, prefix, slug, head string) error
}

// promptServicesClient runs the before commands and starts, stops, and cleans
// up the configured services around the prompt pass.
type promptServicesClient interface {
	RunBeforeCommands(cfg *config.RalphConfig) error
	Start(cfg *config.RalphConfig) (*services.Manager, error)
	Stop(svc *services.Manager)
	RemoveLogs(cfg *config.RalphConfig)
}

// promptAIClient runs the prompt pass, fixes a service that fails to start,
// and resolves a conflicting base-branch merge. All three may write repository
// code, so they run with the configured agent.
type promptAIClient interface {
	RunPrompt(prompt string) error
	FixServiceStartup(cfg *config.RalphConfig, err error) error
	ResolveMergeConflicts(baseBranch, promptBranch string) error
}

// promptOutputClient logs the matches for a prefix and the warning emitted when
// the base branch cannot be fetched.
type promptOutputClient interface {
	Info(msg string)
	Warnf(format string, a ...any)
}

// promptWorktreeClient creates, detects, and removes git worktrees. Worktree
// mode runs the prompt in a sibling directory worktree while leaving the
// starting checkout untouched.
type promptWorktreeClient interface {
	CreateWorktree(branch string, dryRun bool) (*git.WorktreeCommand, error)
	BranchCheckedOutInWorktree(branch string, dryRun bool) (*git.WorktreeCommand, bool, error)
	RemoveWorktree(branch string, dryRun bool) (*git.WorktreeCommand, error)
}

// promptWorkspaceClient changes the process working directory.
type promptWorkspaceClient interface {
	ChangeDirectory(path string) error
}

// promptResolution carries the mode and branches resolved once for a prompt
// invocation. Base synchronization and the pull request read the same
// BaseBranch value.
type promptResolution struct {
	Config        *config.RalphConfig
	Mode          string
	Slug          string
	Prefix        string
	CurrentBranch string
	PromptBranch  string
	BaseBranch    string
}

// PromptCmd runs one user-supplied prompt as a single OpenCode pass. The prompt
// comes from positional text, --file, or standard input. The command has no
// project or item options.
type PromptCmd struct {
	Prompt     []string `arg:"" optional:"" help:"Prompt text, joined with single spaces"`
	File       string   `help:"Read the prompt from a file, or - for standard input" name:"file" optional:""`
	Mode       string   `help:"Execution mode: local, worktree, or remote (default: local)" name:"mode" optional:""`
	Base       string   `help:"Override the base branch for PR creation (default: detects from current branch)" name:"base" optional:"" short:"B"`
	Branch     string   `help:"Use this branch name for the prompt instead of an AI-proposed slug" name:"branch" optional:""`
	Prefix     string   `help:"Group the prompt in a named work stream" name:"prefix" optional:""`
	Model      string   `help:"The model to use in format of provider/model" name:"model" optional:""`
	Variant    string   `help:"The model variant (provider-specific reasoning effort, e.g., high, max, minimal)" name:"variant" optional:""`
	Agent      string   `help:"Override the opencode agent from config" name:"agent" optional:""`
	Context    string   `help:"The name of the Kubernetes context to use" name:"context" optional:""`
	Namespace  string   `help:"The name of the Kubernetes namespace to use" name:"namespace" short:"n" optional:""`
	NoServices bool     `help:"Skip service startup" default:"false"`
	NoFollow   bool     `help:"Do not follow workflow logs after submission (only applicable with --mode remote)" default:"false"`
	NoNotify   bool     `help:"Disable desktop notifications" default:"false"`
	Debug      string   `help:"Checkout the given Ralph repo branch in the workflow container and invoke Ralph via 'go run' instead of the built binary (only applicable with --mode remote)" name:"debug" optional:""`
	Verbose    bool     `help:"Enable verbose logging" default:"false"`

	stdin           io.Reader             `kong:"-"`
	stdinIsTerminal func() bool           `kong:"-"`
	ctx             *execcontext.Context  `kong:"-"`
	config          config.Loader         `kong:"-"`
	git             promptGitClient       `kong:"-"`
	slugProposer    promptSlugProposer    `kong:"-"`
	worktree        promptWorktreeClient  `kong:"-"`
	workspace       promptWorkspaceClient `kong:"-"`
	services        promptServicesClient  `kong:"-"`
	ai              promptAIClient        `kong:"-"`
	pr              promptPRClient        `kong:"-"`
	output          promptOutputClient    `kong:"-"`
	remote          promptRemoteClient    `kong:"-"`
	notify          promptNotifyClient    `kong:"-"`

	// promptBranch is the branch the prompt runs on. Either --branch or the
	// cleaned slug supplies it; base resolution needs it to decide when to
	// fall back to the configured default branch.
	promptBranch string `kong:"-"`

	// NamePrefix names a submitted remote workflow <NamePrefix>-<Prefix>-.
	// The launcher passes its chart prefix here; an empty value keeps the
	// default ralph-prompt- name.
	NamePrefix string `kong:"-"`

	// resolved retains the mode and branches resolved for this invocation so
	// later steps reuse them instead of recomputing.
	resolved *promptResolution `kong:"-"`
}

// Validate rejects the conflicting prompt sources during command-line parsing.
// The remaining prompt checks need standard input or file access and run in
// Run before any mode work starts.
func (c *PromptCmd) Validate() error {
	if len(c.Prompt) > 0 && c.File != "" {
		return errors.New("cannot use positional prompt text with --file")
	}
	if c.Branch != "" && c.Prefix != "" {
		return errors.New("cannot use --branch with --prefix")
	}
	return nil
}

// Run validates the prompt source, resolves the mode, proposes the slug unless
// --branch names the branch, and resolves the branches. A failed slug proposal
// returns before any branch or worktree work starts. The command then enters
// the prompt branch, synchronizes the base branch, starts the services, and
// runs the pass.
func (c *PromptCmd) Run() error {
	prompt, err := c.readPrompt()
	if err != nil {
		return err
	}
	cfg, mode, err := c.resolveMode()
	if err != nil {
		return err
	}
	if err := validatePromptDebug(c.Debug, mode); err != nil {
		return err
	}
	c.executionContext()
	skipped, err := c.checkPrefixPullRequests()
	if err != nil {
		return err
	}
	if skipped {
		return nil
	}
	slug, promptBranch, err := c.resolvePromptBranch(prompt)
	if err != nil {
		return err
	}
	c.promptBranch = promptBranch
	resolved, err := c.resolve(cfg, mode, slug)
	if err != nil {
		return err
	}
	c.resolved = resolved
	return c.enterPromptBranch(prompt)
}

// resolvePromptBranch returns the branch to run the prompt on. --branch names
// the branch as written, without cleanup, and skips the slug proposal. A name
// Git rejects fails before any branch or service work starts. Without --branch,
// the proposed slug is cleaned like a project branch and put under --prefix when
// one is set. A prefix Git rejects fails before any branch or service work
// starts.
func (c *PromptCmd) resolvePromptBranch(prompt string) (string, string, error) {
	if c.Branch != "" {
		if c.Prefix != "" {
			return "", "", errors.New("cannot use --branch with --prefix")
		}
		if err := git.ValidateBranchName(c.Branch); err != nil {
			return "", "", err
		}
		return c.Branch, c.Branch, nil
	}
	slug, err := c.proposeSlug(prompt)
	if err != nil {
		return "", "", err
	}
	name := git.SanitizeBranchName(slug)
	if prefix := c.promptPrefix(); prefix != "" {
		name = prefix + "/" + name
		if err := git.ValidateBranchName(name); err != nil {
			return "", "", err
		}
	}
	return slug, name, nil
}

// promptPrefix returns the work-stream prefix with any trailing slash dropped.
// The prefix keeps its case.
func (c *PromptCmd) promptPrefix() string {
	return strings.TrimRight(c.Prefix, "/")
}

// checkPrefixPullRequests reports whether an open pull request already has a
// head branch under the prefix. A named branch has no prefix to check. The
// prefix is validated before the listing, and a failed listing fails the
// command. When matches are found they print and the command skips before any
// slug, branch, service, or pass work.
func (c *PromptCmd) checkPrefixPullRequests() (bool, error) {
	if c.Branch != "" {
		return false, nil
	}
	return c.checkOpenPullRequestsForPrefix(c.promptPrefix())
}

// checkOpenPullRequestsForPrefix lists the open pull requests under a normalized
// prefix, prints each match, and reports whether one was found. An empty prefix
// lists nothing. The prefix is validated before the listing so an invalid
// prefix fails before any work starts.
func (c *PromptCmd) checkOpenPullRequestsForPrefix(prefix string) (bool, error) {
	if prefix == "" {
		return false, nil
	}
	if err := git.ValidateBranchName(prefix); err != nil {
		return false, err
	}
	matches, err := c.prClient().ListOpenPullRequests(prefix)
	if err != nil {
		return false, err
	}
	for _, pr := range matches {
		c.outputClient().Info(pr.URL)
	}
	return len(matches) > 0, nil
}

// validatePromptBranchPrefix rejects a supplied branch that is not under the
// normalized prefix. A missing branch or prefix imposes no constraint; a prefix
// without a branch resolves its own prefixed branch in the prompt flow.
func validatePromptBranchPrefix(prefix, branch string) error {
	if prefix == "" || branch == "" {
		return nil
	}
	if !strings.HasPrefix(branch, prefix+"/") {
		return fmt.Errorf("branch '%s' must start with prefix '%s/'", branch, prefix)
	}
	return nil
}

// RunInWorkspace runs the prompt flow in an already prepared workflow checkout.
// The workflow supplies the prompt branch, base branch, and optional prefix, and
// the workspace has already cloned the repository and checked out the prompt
// branch. It therefore skips mode resolution and remote submission. It requires
// a branch or a prefix. With a prefix it checks again for an open pull request
// before any before command or pass work. When the prefix has no branch, it
// proposes a prompt slug and creates <prefix>/<prompt-slug> in the checkout. A
// supplied branch must stay under the prefix. It then runs the same before
// commands, base synchronization, services, pass, and pull request flow as a
// local prompt.
func (c *PromptCmd) RunInWorkspace(prompt, branch, base string, prefix ...string) error {
	if strings.TrimSpace(prompt) == "" {
		return errors.New("prompt is required")
	}
	if len(prefix) > 0 {
		c.Prefix = prefix[0]
	}
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	if base == "" {
		base = cfg.DefaultBranch
	}
	normalizedPrefix := c.promptPrefix()
	if normalizedPrefix != "" {
		if err := git.ValidateBranchName(normalizedPrefix); err != nil {
			return err
		}
	}
	if branch == "" && normalizedPrefix == "" {
		return errors.New("branch or prefix is required")
	}
	if err := validatePromptBranchPrefix(normalizedPrefix, branch); err != nil {
		return err
	}
	skipped, err := c.checkOpenPullRequestsForPrefix(normalizedPrefix)
	if err != nil {
		return err
	}
	if skipped {
		return nil
	}
	if branch == "" && normalizedPrefix != "" {
		branch, err = c.proposeWorkspacePromptBranch(prompt)
		if err != nil {
			return err
		}
	}
	c.promptBranch = branch
	cfg.Mode = config.ModeLocal
	cfg.Base = base
	cfg.StartingBranch = branch
	c.resolved = &promptResolution{
		Config:        cfg,
		Mode:          config.ModeLocal,
		Slug:          branch,
		Prefix:        c.promptPrefix(),
		CurrentBranch: branch,
		PromptBranch:  branch,
		BaseBranch:    base,
	}
	if err := c.runBeforeCommands(); err != nil {
		return err
	}
	return c.runSetupAndPass(prompt, false)
}

// RunRemoteFromClone runs the prompt as a remote run from an already prepared
// clone. It checks the prefix for an open pull request, resolves the base
// branch, checks the clone branch against the remote, and submits a prompt
// workflow. It runs no pass or service in the current pod, and it asks the AI
// for nothing: when only a prefix is supplied, the target workflow proposes the
// prompt slug, so this pod needs no model.
func (c *PromptCmd) RunRemoteFromClone(prompt, branch, base string, prefix ...string) error {
	if strings.TrimSpace(prompt) == "" {
		return errors.New("prompt is required")
	}
	if len(prefix) > 0 {
		c.Prefix = prefix[0]
	}
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	normalizedPrefix := c.promptPrefix()
	if normalizedPrefix != "" {
		if err := git.ValidateBranchName(normalizedPrefix); err != nil {
			return err
		}
	}
	if branch == "" && normalizedPrefix == "" {
		return errors.New("branch or prefix is required")
	}
	if err := validatePromptBranchPrefix(normalizedPrefix, branch); err != nil {
		return err
	}
	skipped, err := c.checkOpenPullRequestsForPrefix(normalizedPrefix)
	if err != nil {
		return err
	}
	if skipped {
		return nil
	}
	currentBranch, err := c.currentBranch()
	if err != nil {
		return err
	}
	baseBranch := orchestrationRun.ResolveBaseBranch(base, currentBranch, branch, cfg.DefaultBranch)
	c.promptBranch = branch
	cfg.Mode = config.ModeRemote
	cfg.Base = baseBranch
	cfg.StartingBranch = currentBranch
	slug := branch
	if slug == "" {
		slug = normalizedPrefix
	}
	c.resolved = &promptResolution{
		Config:        cfg,
		Mode:          config.ModeRemote,
		Slug:          slug,
		Prefix:        normalizedPrefix,
		CurrentBranch: currentBranch,
		PromptBranch:  branch,
		BaseBranch:    baseBranch,
	}
	return c.runRemote(prompt)
}

// proposeWorkspacePromptBranch proposes a prompt slug and creates the branch
// under the normalized prefix in the prepared checkout. It runs only for a
// workflow prompt that names a prefix without a branch.
func (c *PromptCmd) proposeWorkspacePromptBranch(prompt string) (string, error) {
	name, err := c.proposeRemotePromptBranch(prompt)
	if err != nil {
		return "", err
	}
	if err := c.gitClient().SwitchToBranch(name); err != nil {
		return "", err
	}
	return name, nil
}

// proposeRemotePromptBranch proposes a prompt slug and returns the prefixed
// branch name without creating it.
func (c *PromptCmd) proposeRemotePromptBranch(prompt string) (string, error) {
	slug, err := c.proposeSlug(prompt)
	if err != nil {
		return "", err
	}
	name := c.promptPrefix() + "/" + git.SanitizeBranchName(slug)
	if err := git.ValidateBranchName(name); err != nil {
		return "", err
	}
	return name, nil
}

// readPrompt reads the prompt from the source selected by the flags. Tests
// inject standard input and terminal detection through the command fields.
func (c *PromptCmd) readPrompt() (string, error) {
	stdin := c.stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	isTerminal := c.stdinIsTerminal
	if isTerminal == nil {
		isTerminal = stdinIsTerminal
	}
	return ReadPrompt(c.Prompt, c.File, stdin, isTerminal())
}

// resolve resolves both branches once from the already resolved mode and
// prompt branch. The current branch is read only after the branch name is
// resolved, so a failed slug proposal starts no git work.
func (c *PromptCmd) resolve(cfg *config.RalphConfig, mode, slug string) (*promptResolution, error) {
	currentBranch, err := c.currentBranch()
	if err != nil {
		return nil, err
	}
	baseBranch := orchestrationRun.ResolveBaseBranch(c.Base, currentBranch, c.promptBranch, cfg.DefaultBranch)
	cfg.Mode = mode
	cfg.Base = baseBranch
	cfg.StartingBranch = currentBranch
	return &promptResolution{
		Config:        cfg,
		Mode:          mode,
		Slug:          slug,
		Prefix:        c.promptPrefix(),
		CurrentBranch: currentBranch,
		PromptBranch:  c.promptBranch,
		BaseBranch:    baseBranch,
	}, nil
}

// enterPromptBranch enters the prompt branch according to the resolved mode
// and runs the setup and pass. Local mode runs the before commands before
// switching the current checkout, then synchronizes, starts services, and runs
// the pass. Worktree mode creates a sibling worktree, runs the before commands
// inside it, and removes it when the command ends. Remote mode checks that the
// starting branch is on the remote, then submits a workflow that creates the
// prompt branch and runs the setup inside the container; it does no local
// branch or setup work.
func (c *PromptCmd) enterPromptBranch(prompt string) error {
	switch c.resolved.Mode {
	case config.ModeWorktree:
		return c.runWorktree(prompt)
	case config.ModeLocal:
		if err := c.runBeforeCommands(); err != nil {
			return err
		}
		if err := c.gitClient().SwitchToBranch(c.resolved.PromptBranch); err != nil {
			return err
		}
		return c.runSetupAndPass(prompt, false)
	case config.ModeRemote:
		return c.runRemote(prompt)
	default:
		return nil
	}
}

// runWorktree creates a worktree on the prompt branch in a sibling directory,
// changes into it for the rest of the command, runs the before commands and
// pass inside it, and removes it when the command ends. The starting checkout
// stays on its original branch. A prompt branch already checked out in another
// worktree is refused before one is created.
func (c *PromptCmd) runWorktree(prompt string) (retErr error) {
	branch := c.resolved.PromptBranch
	worktree := c.worktreeClient()
	_, checkedOut, err := worktree.BranchCheckedOutInWorktree(branch, false)
	if err != nil {
		return err
	}
	if checkedOut {
		return fmt.Errorf("branch '%s' is already checked out in another worktree", branch)
	}
	originalDir, err := os.Getwd()
	if err != nil {
		return err
	}
	created, err := worktree.CreateWorktree(branch, false)
	if err != nil {
		return err
	}
	defer func() {
		// git refuses to remove the worktree of the current directory, so change
		// back to the main checkout before removing it.
		_ = c.workspaceClient().ChangeDirectory(originalDir)
		if _, removeErr := worktree.RemoveWorktree(branch, false); removeErr != nil && retErr == nil {
			retErr = fmt.Errorf("failed to remove worktree for branch '%s': %w", branch, removeErr)
		}
	}()

	if err := c.workspaceClient().ChangeDirectory(created.Path); err != nil {
		return err
	}
	if err := c.runBeforeCommands(); err != nil {
		return err
	}
	return c.runSetupAndPass(prompt, true)
}

// runRemote checks that the starting branch exists on the remote at the same
// commit, submits the prompt workflow, and follows it unless --no-follow is
// set. A followed failure sends an error notification and returns the failure;
// a followed success sends a success notification.
func (c *PromptCmd) runRemote(prompt string) error {
	if err := c.gitClient().IsBranchSyncedWithRemote(c.resolved.CurrentBranch); err != nil {
		return err
	}
	workflowName, err := c.remoteClient().Submit(promptRemoteSubmission{
		CloneBranch:  c.resolved.CurrentBranch,
		PromptBranch: c.resolved.PromptBranch,
		Prefix:       c.resolved.Prefix,
		NamePrefix:   c.NamePrefix,
		BaseBranch:   c.resolved.BaseBranch,
		Prompt:       prompt,
	})
	if err != nil {
		return err
	}
	if c.NoFollow {
		c.remoteClient().PrintLogHint(workflowName)
		return nil
	}
	if err := c.remoteClient().FollowLogs(workflowName); err != nil {
		c.notifyCompletion(false, c.resolved.Slug)
		return err
	}
	c.notifyCompletion(true, c.resolved.Slug)
	return nil
}

// notifyCompletion sends a completion notification for a followed remote
// prompt unless --no-notify is set. The guard stays in the command so a wired
// notification client cannot bypass the flag.
func (c *PromptCmd) notifyCompletion(success bool, slug string) {
	if c.NoNotify {
		return
	}
	if success {
		c.notifyClient().Success(slug)
		return
	}
	c.notifyClient().Error(slug)
}

// runBeforeCommands runs the configured before commands once. A required
// failure is returned and stops the command; an optional failure is warned
// about by the services client and execution continues.
func (c *PromptCmd) runBeforeCommands() error {
	return c.servicesClient().RunBeforeCommands(c.resolved.Config)
}

// runSetupAndPass synchronizes the base branch, records the prompt branch tip,
// starts the configured services, and runs the prompt pass. A service that
// fails to start or become healthy triggers the service-fix prompt; a
// successful fix continues the pass without services, while a failed fix fails
// the command. --no-services skips startup and the fix prompt without affecting
// the before commands. After a successful pass it publishes the branch only
// when the tip advanced, so a prompt that made no commits succeeds without a
// second synchronization or push.
func (c *PromptCmd) runSetupAndPass(prompt string, inWorktree bool) error {
	cfg := c.resolved.Config
	aiClient := c.aiClient()
	gitClient := c.gitClient()
	if _, err := basesync.Sync(gitClient, aiClient, c.outputClient(), c.resolved.BaseBranch, c.resolved.PromptBranch, inWorktree); err != nil {
		return err
	}
	tip, err := gitClient.HeadCommit()
	if err != nil {
		return err
	}
	defer c.servicesClient().RemoveLogs(cfg)

	svc, err := c.startServices()
	if err != nil {
		return err
	}
	if svc != nil {
		defer c.servicesClient().Stop(svc)
	}

	if err := aiClient.RunPrompt(prompt); err != nil {
		return err
	}
	return c.publishIfAdvanced(prompt, gitClient, aiClient, tip, inWorktree)
}

// publishIfAdvanced compares the prompt branch tip with the one recorded after
// the first synchronization. An unchanged tip means the prompt made no commits,
// so the command succeeds without a second synchronization or push. An advanced
// tip renames the prompt branch after the work it actually did, synchronizes the
// base branch again, pushes the branch, opens a pull request, and restores the
// starting branch in local mode.
func (c *PromptCmd) publishIfAdvanced(prompt string, gitClient promptGitClient, aiClient promptAIClient, tip string, inWorktree bool) error {
	after, err := gitClient.HeadCommit()
	if err != nil {
		return err
	}
	if after == tip {
		return nil
	}
	if err := c.renamePromptBranch(gitClient, tip); err != nil {
		return err
	}
	if _, err := basesync.Sync(gitClient, aiClient, c.outputClient(), c.resolved.BaseBranch, c.resolved.PromptBranch, inWorktree); err != nil {
		return err
	}
	if err := gitClient.Push(); err != nil {
		return err
	}
	if err := c.createPullRequest(prompt); err != nil {
		return err
	}
	return c.restoreStartingBranch(gitClient, inWorktree)
}

// renamePromptBranch renames the prompt branch to a slug proposed from the
// commits the pass made since tip, so the pull request branch describes the
// work that landed rather than the prompt's original wording. A slug that
// cleans to the current branch name leaves the branch as it is.
func (c *PromptCmd) renamePromptBranch(gitClient promptGitClient, tip string) error {
	commitLog, err := gitClient.GetCommitLog(tip, 100)
	if err != nil {
		return err
	}
	slug, err := c.proposeSlug(commitLog)
	if err != nil {
		return err
	}
	name := git.SanitizeBranchName(slug)
	if prefix := c.promptPrefix(); prefix != "" {
		name = prefix + "/" + name
	}
	if name == c.resolved.PromptBranch {
		return nil
	}
	if err := gitClient.RenameBranch(c.resolved.PromptBranch, name); err != nil {
		return err
	}
	c.setPromptBranch(name)
	return nil
}

// setPromptBranch updates the branch the later steps use after a rename. The
// starting branch follows the rename when it was the prompt branch, so the
// restore step leaves the checkout where it started.
func (c *PromptCmd) setPromptBranch(name string) {
	previous := c.resolved.PromptBranch
	c.promptBranch = name
	c.resolved.PromptBranch = name
	if c.resolved.CurrentBranch == previous {
		c.resolved.CurrentBranch = name
	}
	if c.resolved.Config != nil && c.resolved.Config.StartingBranch == previous {
		c.resolved.Config.StartingBranch = name
	}
}

// createPullRequest generates the pull request description from the prompt and
// the commit log and opens a pull request from the prompt branch to the
// resolved base branch. The branch slug names the pull request when the summary
// has no H1 heading, and the prefix goes in front of the resolved title.
func (c *PromptCmd) createPullRequest(prompt string) error {
	return c.prClient().CreatePromptPR(prompt, c.promptPrefix(), c.resolved.PromptBranch, c.resolved.PromptBranch)
}

// restoreStartingBranch checks the starting checkout back out after a pull
// request is opened. Worktree mode leaves the starting checkout untouched, and
// the checkout stays put when the prompt began on the prompt branch.
func (c *PromptCmd) restoreStartingBranch(gitClient promptGitClient, inWorktree bool) error {
	if inWorktree {
		return nil
	}
	if c.resolved.CurrentBranch == "" || c.resolved.CurrentBranch == c.resolved.PromptBranch {
		return nil
	}
	return gitClient.CheckoutBranch(c.resolved.CurrentBranch)
}

// startServices starts the configured services unless --no-services is set.
// When startup or the health check fails, it runs the service-fix prompt and
// returns no services when the fix succeeds.
func (c *PromptCmd) startServices() (*services.Manager, error) {
	if c.NoServices {
		return nil, nil
	}
	cfg := c.resolved.Config
	svc, err := c.servicesClient().Start(cfg)
	if err != nil {
		if fixErr := c.aiClient().FixServiceStartup(cfg, err); fixErr != nil {
			return nil, fixErr
		}
		return nil, nil
	}
	return svc, nil
}

// proposeSlug asks the AI for a branch slug from a description of the branch's
// work. The proposal is returned before it is cleaned, so the caller controls
// the branch name.
func (c *PromptCmd) proposeSlug(description string) (string, error) {
	proposer := c.slugProposer
	if proposer == nil {
		proposer = &promptAISlugProposer{ctx: c.executionContext(), oc: opencode.New()}
	}
	return proposer.ProposeSlug(description)
}

// resolveMode resolves the execution mode from the --mode flag, then the
// config mode, then local, and returns the loaded config with the effective
// mode.
func (c *PromptCmd) resolveMode() (*config.RalphConfig, string, error) {
	cfg, err := c.loadConfig()
	if err != nil {
		return nil, "", err
	}
	mode, err := cfg.ResolveMode(c.Mode)
	if err != nil {
		return nil, "", err
	}
	return cfg, mode, nil
}

// loadConfig loads the repository configuration through the wired loader.
func (c *PromptCmd) loadConfig() (*config.RalphConfig, error) {
	loader := c.config
	if loader == nil {
		loader = &config.Client{}
	}
	return loader.Load()
}

// currentBranch reads the branch the prompt starts from.
func (c *PromptCmd) currentBranch() (string, error) {
	return c.gitClient().CurrentBranch()
}

// gitClient returns the wired git client, building the real one lazily.
func (c *PromptCmd) gitClient() promptGitClient {
	if c.git != nil {
		return c.git
	}
	return git.NewClient(c.executionContext())
}

// worktreeClient returns the wired worktree client, building the real one
// lazily.
func (c *PromptCmd) worktreeClient() promptWorktreeClient {
	if c.worktree != nil {
		return c.worktree
	}
	return git.NewClient(c.executionContext())
}

// workspaceClient returns the wired workspace client, building the real one
// lazily.
func (c *PromptCmd) workspaceClient() promptWorkspaceClient {
	if c.workspace != nil {
		return c.workspace
	}
	return &workspace.Client{}
}

// servicesClient returns the wired services client, building the real one
// lazily.
func (c *PromptCmd) servicesClient() promptServicesClient {
	if c.services != nil {
		return c.services
	}
	return services.NewClient(c.realOutputClient())
}

// aiClient returns the wired AI client, building the real one lazily.
func (c *PromptCmd) aiClient() promptAIClient {
	if c.ai != nil {
		return c.ai
	}
	ctx := c.executionContext()
	oc := opencode.New()
	return &promptAIClientAdapter{ctx: ctx, oc: oc, agent: NewAgentClient(ctx, oc)}
}

// prClient returns the wired pull request client, building the real one lazily
// with the resolved base branch.
func (c *PromptCmd) prClient() promptPRClient {
	if c.pr != nil {
		return c.pr
	}
	ctx := c.executionContext()
	baseBranch := ""
	if c.resolved != nil {
		baseBranch = c.resolved.BaseBranch
	}
	return github.NewClient(ctx, baseBranch, github.NewGH(ctx.Output()), opencode.New())
}

// outputClient returns the wired output client, building the real one lazily.
func (c *PromptCmd) outputClient() promptOutputClient {
	if c.output != nil {
		return c.output
	}
	return c.realOutputClient()
}

// remoteClient returns the wired remote workflow client, building the real one
// lazily so local and worktree modes never touch Argo. The client generates its
// workflow from the config already loaded for the checkout.
func (c *PromptCmd) remoteClient() promptRemoteClient {
	if c.remote == nil {
		c.remote = &promptWorkflowClient{ctx: c.executionContext(), argoClient: argo.NewClient()}
	}
	if client, ok := c.remote.(*promptWorkflowClient); ok && client.config == nil && c.resolved != nil {
		client.config = c.resolved.Config
	}
	return c.remote
}

// notifyClient returns the wired notification client, building the real one
// lazily from the execution context so --no-notify and follow are honored.
func (c *PromptCmd) notifyClient() promptNotifyClient {
	if c.notify == nil {
		c.notify = notify.NewClient(c.executionContext())
	}
	return c.notify
}

// realOutputClient builds the output client backed by the process streams.
func (c *PromptCmd) realOutputClient() *output.Client {
	return output.NewClient(os.Stdout, os.Stderr, c.Verbose)
}

// executionContext returns the command's execution context, creating it once
// from the command flags. The same context reaches the slug, git, worktree, and
// AI clients, so the configured model, variant, and agent apply to every pass.
func (c *PromptCmd) executionContext() *execcontext.Context {
	if c.ctx == nil {
		c.ctx = createExecutionContext()
		c.applyToContext(c.ctx)
	}
	return c.ctx
}

// applyToContext resolves the command flags into the execution context. The
// model, variant, and agent flags override their config values, and the direct
// prompt's context is left without custom instructions so the prompt runs as
// written.
func (c *PromptCmd) applyToContext(ctx *execcontext.Context) {
	ctx.SetVerbose(c.Verbose)
	ctx.SetOutput(c.realOutputClient())
	ctx.SetNoNotify(c.NoNotify)
	ctx.SetNoServices(c.NoServices)
	ctx.SetFollow(!c.NoFollow)
	ctx.SetDebugBranch(c.Debug)
	ctx.SetBaseBranch(c.Base)
	ctx.SetModel(c.Model)
	ctx.SetVariant(c.Variant)
	ctx.SetAgent(c.Agent)
	ctx.SetKubeContext(c.Context)
	ctx.SetKubeNamespace(c.Namespace)
}

// ReadPrompt returns the prompt from exactly one source: positional text
// joined with single spaces, a file, or standard input. Standard input is used
// when neither positional text nor --file is given and it is not a terminal,
// and also when --file is "-" regardless of the terminal. The prompt is
// returned as written; only its emptiness is checked after trimming space.
func ReadPrompt(text []string, file string, stdin io.Reader, terminal bool) (string, error) {
	if len(text) > 0 && file != "" {
		return "", errors.New("cannot use positional prompt text with --file")
	}
	if stdin == nil {
		stdin = os.Stdin
	}

	var prompt string
	switch {
	case file == "-":
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("failed to read prompt from standard input: %w", err)
		}
		prompt = string(data)
	case file != "":
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("failed to read prompt file %q: %w", file, err)
		}
		prompt = string(data)
	case len(text) > 0:
		prompt = strings.Join(text, " ")
	case !terminal:
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("failed to read prompt from standard input: %w", err)
		}
		prompt = string(data)
	default:
		return "", errors.New("prompt is required: provide positional text, --file, or standard input")
	}

	if strings.TrimSpace(prompt) == "" {
		return "", errors.New("prompt is empty")
	}
	return prompt, nil
}

// promptAISlugProposer adapts ai.ProposePromptSlug to the command's slug
// proposer. The slug proposal is a supporting prompt, so it runs with
// OpenCode's primary agent.
type promptAISlugProposer struct {
	ctx *execcontext.Context
	oc  opencode.OCClient
}

// ProposeSlug asks the AI to propose a branch slug from a description of the
// branch's work.
func (p *promptAISlugProposer) ProposeSlug(description string) (string, error) {
	oc := p.oc
	if oc == nil {
		oc = opencode.New()
	}
	return ai.ProposePromptSlug(p.ctx, oc, description)
}

// promptAIClientAdapter adapts the AI entry points to the command's AI client.
// The prompt pass, the service fix, and conflict resolution all run with the
// configured agent because they may write repository code.
type promptAIClientAdapter struct {
	ctx   *execcontext.Context
	oc    opencode.OCClient
	agent *AgentClient
}

// RunPrompt runs the prompt text as one non-interactive OpenCode pass.
func (a *promptAIClientAdapter) RunPrompt(prompt string) error {
	return ai.RunAgent(a.ctx, a.oc, prompt)
}

// FixServiceStartup runs the service-fix prompt with the configured agent.
func (a *promptAIClientAdapter) FixServiceStartup(cfg *config.RalphConfig, err error) error {
	return a.agent.FixServiceStartup(cfg, err)
}

// ResolveMergeConflicts runs the conflict-resolution prompt with the
// configured agent.
func (a *promptAIClientAdapter) ResolveMergeConflicts(baseBranch, promptBranch string) error {
	return a.agent.ResolveMergeConflicts(baseBranch, promptBranch)
}

// validatePromptDebug rejects --debug outside remote mode, where there is no
// workflow container to run from a source branch.
func validatePromptDebug(debug, mode string) error {
	if debug != "" && (mode == config.ModeLocal || mode == config.ModeWorktree) {
		return fmt.Errorf("--debug flag is not applicable with --mode %s", mode)
	}
	return nil
}

// stdinIsTerminal reports whether standard input is an interactive terminal.
func stdinIsTerminal() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}
