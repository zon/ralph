# Configuration

Ralph looks for `.ralph/config.yaml` in your project root. Every option is optional and a section below documents each one. Ralph runs on defaults for every option when the file is absent, so a project needs no configuration file to run. API keys are managed by OpenCode, not Ralph. Configure them with `opencode auth`.

## Mode

`mode` selects the default execution mode for `ralph run` and `ralph loop`. It can be one of:

| Value | Description |
|-------|-------------|
| `local` | Runs the loop in-process in the current checkout (default) |
| `worktree` | Runs the loop in-process in a Git worktree created in a sibling directory from the project branch's remote tip, leaving the current checkout untouched |
| `remote` | Submits an Argo Workflow to Kubernetes and runs the loop in the container |

`--mode` on the command line takes priority over this field, which takes priority over the `local` default.

A worktree run starts from the tip `origin` holds for the project branch, so it builds on the work the remote already has. The run stops when the local branch and the remote have both moved ahead, because continuing would build on commits the remote does not share. Push or delete the local branch and run again.

```yaml
mode: remote
```

## Items

`items` is a [jq](https://jqlang.org/manual/) query that selects the array of work items from a project file. It defaults to `.`, which is correct for a project file whose top level is already an array.

```yaml
items: .requirements                                  # nested list
items: .spec.tasks                                    # deeper nesting
items: '.issues | map(select(.state == "open"))'      # filtered
```

The query must resolve to at least one non-empty item. Empty outputs, null, `false`, `0`, blank strings, `{}`, and `[]` are dropped before indexing.

Every command that reads a project file resolves the query the same way: `--items` first, then this field, then `.`. That covers the run command, `ralph complete`, `ralph incomplete`, and `ralph validate`. Keep the query stable for the duration of a run, since it defines the items that completion tracking hashes.

## Iterations

`extraIterations` sets how many iterations the loop may run beyond the item count. The limit is `len(items) + extraIterations`. When unset it defaults to 30% of the item count, rounded up. `--extra` overrides it.

`cleanup` deletes the project file once every item is complete, in a commit of its own, before the pull request is opened. It defaults to enabled. Set `cleanup: false` to keep the project file in the repository after a completed run. Completion history lives in the branch's commit trailers, so cleaning up the file does not lose it.

```yaml
cleanup: false
```

## Default Branch

`defaultBranch` is the base branch for pull requests and the branch completion is read from. It defaults to `main`. `--base` overrides it per command.

```yaml
defaultBranch: main
```

## Base Branch Synchronization

`ralph run` and `ralph loop` keep their working branch current with its base branch. The base branch is the one resolved by the command: `--base` for a run, and the branch the loop branch was created from for a loop.

Synchronization happens before the first iteration and again immediately before the pull request is opened. The second merge is pushed, so the pull request contains the base branch's latest changes. It runs in every mode: in the current checkout in `local` mode, inside the worktree in `worktree` mode, and inside the workflow container in `remote` mode.

Synchronization fetches the base branch and merges it only when the base branch is not already contained in the working branch. When the fetch fails, Ralph logs a warning and continues without merging.

When the merge conflicts, Ralph aborts it and asks the configured AI agent to resolve the conflicts, run the tests, and stage the result. If the agent fails, the command returns an error and no pull request is opened.

## Model

`model` sets the AI model used for coding and pull request summaries. When unset, the `--model` option is omitted from the opencode invocation and opencode's configured default model is used.

```yaml
model: deepseek/deepseek-v4-flash
```

## Agent

`agent` selects the opencode agent used for coding. When unset, opencode's primary agent is used.

```yaml
agent: build
```

## Variant

`variant` sets a provider-specific reasoning effort, such as `high` or `max`. OpenCode 2 encodes the variant in the model reference as `provider/model#variant`, so a variant requires a `model`. When `variant` is set but no model is configured, Ralph fails the run with an error rather than silently dropping the variant.

```yaml
variant: high
```

## Loops

`loops` defines named step lists for the `ralph loop` command. Each entry has a `slug`, `steps`, and an optional `max`.

```yaml
loops:
  - slug: fmt
    steps:
      - run gofmt
      - run go vet
  - slug: update-deps
    max: 5
    steps:
      - check for outdated dependencies
      - update the dependency manifest
      - run the test suite
```

`ralph loop <slug>` uses the entry whose `slug` matches and embeds its `steps` in the prompt. When no entry matches, it returns `loop config not found: <slug>`.

`max` caps how many times the loop iterates. `--max` on the command line takes priority over this field, which takes priority over the default of 20.

## Prompts

`prompts` supplies the prompt for each event a launcher handles. Keys use lower camel case for a GitHub event, or `schedule` for a scheduled run, so the `pull_request` event reads the `pullRequest` key. A value is prompt text or a mapping with a `file` path relative to the repository root:

```yaml
prompts:
  push: |
    Review the repository and make one small improvement.
  pullRequest:
    file: .ralph/prompts/pull-request.md
  schedule:
    file: .ralph/prompts/daily.md
```

Lookup lowercases the event and each key and removes `_` and `-` before comparing them. The launcher rejects duplicate keys that normalize alike and names both keys. A missing key, an empty prompt, or a missing or empty file fails the run with an error that names the event. Other commands ignore `prompts`.

## Before

`before` defines commands that run once before services start and before the iteration loop begins.

- Commands run sequentially and must exit successfully before Ralph proceeds
- Each entry requires `name` and `command`. `args` holds the argument list and `workDir` the working directory
- Set `optional: true` to allow a command to fail without aborting the run (a warning is logged instead)
- Useful for compilation, code generation, dependency installation, database migrations

## Services

`services` defines processes to start before the iteration loop and stop after execution.

- Services are started in order
- Health checks wait for TCP ports to respond if `port` is specified
- Services are stopped gracefully (SIGTERM) after execution
- Use `--no-services` to skip service management

## Validate

`validate` configures the AI repair prompt behind `ralph validate`. When a project file fails to parse, `ralph validate` runs a bounded fix loop. `validate.model` selects the model for that loop and falls back to the top-level `model` when unset:

```yaml
validate:
  model: google/gemini-2.5-pro
```

## Workflow

`workflow` configures remote execution on Kubernetes via Argo Workflows.

| Field | Description |
|-------|-------------|
| `image.repository` | Container image (default: `ghcr.io/zon/ralph`) |
| `image.tag` | Image tag (default: the current Ralph version) |
| `context` | kubectl context to use |
| `namespace` | Kubernetes namespace for the workflow and its credentials |
| `opencodeSecret` | Secret the workflow mounts for OpenCode (default: `opencode-credentials`) |
| `configMaps` | Additional ConfigMaps to mount into the container |
| `secrets` | Additional Secrets to mount into the container |
| `env` | Environment variables to set in the container. Each value is a literal string or a Kubernetes secret reference |
| `labels` | Kubernetes labels to apply to workflow pods |
| `resources` | CPU and memory requests and limits for the container |

`image` selects the executor image. It carries Ralph, the argo CLI, and OpenCode, not a language toolchain. The review image `ghcr.io/zon/ralph-review` adds zpecs, the Open Code Review CLI, and the octoba CLI. A toolchain image such as `ghcr.io/zon/ralph-go` adds one and builds on the review image. It shares the Ralph version tag.

`ralph setup` always writes `opencode-credentials`, and `opencodeSecret` picks the Secret the workflow mounts.

A `configMaps` or `secrets` entry names a Kubernetes ConfigMap or Secret to mount:

| Field | Description |
|-------|-------------|
| `name` | Name of the ConfigMap or Secret |
| `destDir` | Mount the whole ConfigMap or Secret at this directory |
| `destFile` | Mount a single key at this file path. The key mounted is the file's base name |
| `link` | When `true`, symlink the mounted file or directory into the repository working directory (default: `false`) |

A ConfigMap or Secret with no destination mounts at `/configmaps/<name>` or `/secrets/<name>`. The fields above change where it mounts and whether `link` also symlinks it into the repository working directory:

```yaml
configMaps:
  - name: app-config
  - name: build-tools
    destDir: /tools
secrets:
  - name: api-keys
    destFile: api-keys.json
  - name: deploy
    destDir: ci
    link: true
```

An `env` value can be a literal string or a reference to a key in a Kubernetes Secret. For a literal, set the value directly:

```yaml
env:
  LOG_LEVEL: debug
```

To source a value from a Secret, provide `secretKeyRef` with the Secret name and key. The container receives the Secret's value as the environment variable:

```yaml
env:
  API_KEY:
    secretKeyRef:
      name: my-secret
      key: api-key
```

The workflow sets `GIT_REPO_URL`, `GITHUB_REPO_OWNER`, `GITHUB_REPO_NAME`, `GIT_BRANCH`, `PROJECT_BRANCH`, `PROJECT_PATH`, `INSTRUCTIONS_MD`, `RALPH_WORKFLOW_EXECUTION`, `RALPH_DEBUG_BRANCH`, `RALPH_VERBOSE`, and `RALPH_NO_SERVICES` itself. Naming one of them is an error, because a duplicate would silently override the value the workflow was built with.

`resources` sets the CPU and memory requests and limits for the executor container as [Kubernetes quantities](https://kubernetes.io/docs/concepts/configuration/manage-resources-containers/):

```yaml
resources:
  requests:
    cpu: 500m
    memory: 512Mi
  limits:
    cpu: "1"
    memory: 1Gi
```

## Custom Instructions

Create `.ralph/instructions.md` to replace the development steps in the AI prompt. The file supplies the prompt's instruction steps only. The surrounding prompt still carries the selected item, the project file path, the git history, and the report contract. If not present, Ralph's default steps are used.

The default steps are deliberately generic: they send the agent to the repository's own agent instructions for how project items are read, where code belongs, and how tests are written. Custom instructions replace those steps, so state the standards they should follow.

The prompt tells the agent to write its commit message to `report.md` and to end that message with a completion trailer, a bare `<branch>-<hash>` line, when the item is finished. That trailer is the only way an item is ever marked complete, and it is stated outside the instruction steps, so a custom `instructions.md` cannot drop it.
