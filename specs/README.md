# Specs Index

## Ralph

- [argo](ralph/argo.md) - Convenience CLI commands for inspecting and managing Argo Workflows created by Ralph.
- [base-branch-sync](ralph/base-branch-sync.md) - Shared behavior that `ralph run`, `ralph loop`, and `ralph prompt` use in every execution mode to merge the base branch before the first iteration or pass and again before opening the pull request.
- [command](ralph/command.md) - Submit an arbitrary command as an Argo Workflow and stream its logs without AI iteration, directly or through a shell with `--shell` (`-s`).
- [completion](ralph/completion.md) - Read-only commands (`ralph complete` and `ralph incomplete`) that report which project items are complete and which are left, from the branch's commit trailers.
- [events-delivery](ralph/events-delivery.md) - How a repository event reaches a launcher by the subject path or the bus path, what survives a launcher outage within the bus retention window, and how a bus-only cluster turns routing off.
- [events-webhook](ralph/events-webhook.md) - How the `ralph-events` intake terminates TLS on its webhook server, issues its certificate, attaches to a Gateway API gateway, and deletes its GitHub hooks when it stops, each off until a release sets it.
- [iteration-recovery](ralph/iteration-recovery.md) - Shared behavior that `ralph run` and `ralph loop` use when an AI iteration fails: capture the failure, carry it into the next prompt, and keep the loop going unless the failure is fatal.
- [kube-options](ralph/kube-options.md) - Shared contract for every Ralph CLI command that interacts with a Kubernetes cluster through kubectl: all such commands support `--context` and `--namespace` to target a cluster and namespace.
- [launcher](ralph/launcher.md) - Per-namespace Argo Events sensor and scheduled workflow that maps GitHub event types and a cron schedule to work streams, reads each prompt from the repository config, and starts Ralph prompt workflows with the event as the prefix.
- [launcher-target](ralph/launcher-target.md) - How a launcher submits its prompt as a remote run in one target namespace, the launcher's own by default, and waits for it, so the agent runs with the repository's own config and the launcher pod holds no agent credentials.
- [prompts](ralph/prompts.md) - How `.ralph/config.yaml` supplies a launcher prompt for each GitHub event and for a scheduled run, by inline text or a file relative to the repository root.
- [logs](ralph/logs.md) - Print the pod logs of a Ralph-owned Argo Workflow, defaulting to the workflow at the top of the list and streaming with `--follow`.
- [model-options](ralph/model-options.md) - Shared contract for every Ralph CLI command that prompts an AI model: `ralph run`, `ralph loop`, `ralph prompt`, and `ralph workflow run` support `--model` and `--variant` to override the model and its reasoning-effort variant from `.ralph/config.yaml`.
- [loop](ralph/loop.md) - Bounded AI iteration loop over a configured or flag-supplied list of steps, committing to a `loop-<slug>` branch and opening a pull request when the loop ends, running with `--mode` in-process locally, in a Git worktree, or in an Argo Workflow.
- [prompt](ralph/prompt.md) - Runs one user-supplied prompt as a single OpenCode pass on a branch named from the prompt slug, renames the branch from the work it did, and opens a pull request when the pass commits, with an optional prefix that groups the work and skips when an open pull request matches.
- [run](ralph/run.md) - Primary entry point that drives an AI coding agent through iterative development cycles until every project item is complete, selecting the execution mode with `--mode`.
- [run-local](ralph/run-local.md) - Runs the development loop in-process in the current checkout (the `local` execution mode).
- [run-remote](ralph/run-remote.md) - Submits an Argo Workflow to a Kubernetes cluster and returns after submission for remote execution (the `remote` execution mode).
- [run-worktree](ralph/run-worktree.md) - Runs the development loop in-process in a Git worktree created in a sibling directory, leaving the current checkout untouched (the `worktree` execution mode).
- [setup](ralph/setup.md) - Confirms that git, the GitHub CLI, and OpenCode are ready to run Ralph, and, when a namespace is targeted via flag or config, confirms kubectl and the Argo CLI are installed and prepares the Kubernetes namespace for remote Argo Workflow execution.
- [validate](ralph/validate.md) - Checks that a project file parses and that the item query resolves, repairs it via a local agent if not, and rewrites it in canonical format.
- [workflow-command](ralph/workflow-command.md) - Container entrypoint that clones the current branch and runs a supplied command directly or through `sh -c` with `--shell` (`-s`).
- [workflow-token](ralph/workflow-token.md) - Configure git HTTPS authentication inside Argo Workflow containers from GitHub App credentials or a stored token, preferring the App credentials when both are present.
- [workflow-run](ralph/workflow-run.md) - Executes the project loop after workspace setup by delegating to run-local, which synchronizes the base branch before the run and before the pull request.
- [workflow-workspace](ralph/workflow-workspace.md) - Shared container bootstrap for all workflow subcommands: auth, credentials, git setup, clone, and checkout.
