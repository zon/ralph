# Command Specification

## Purpose

Submit an arbitrary command as an Argo Workflow on the current branch and stream its logs. Intended for testing Ralph workflow configuration without AI iteration or PR creation. The command runs its tokens directly by default. With `--shell`, it runs one shell command string through `sh -c` as defined in [workflow-command.md](workflow-command.md). The shared `--context` and `--namespace` targeting contract is defined in [kube-options.md](kube-options.md).

## Requirements

### Requirement: Workflow Submission

The system SHALL generate and submit an Argo Workflow embedding the supplied command when invoked as `ralph command -- <cmd>`. It SHALL run the command tokens directly by default. When `--shell` (`-s`) is set, it SHALL accept exactly one shell command string and run it through a shell.

#### Scenario: Command submitted

- GIVEN command tokens are provided and the current branch is in sync with the remote
- WHEN the user runs `ralph command -- npm test`
- THEN an Argo Workflow is generated embedding the tokens
- AND the workflow is submitted to the configured Kubernetes cluster

#### Scenario: Shell command submitted

- GIVEN `--shell` (`-s`) is set and one non-empty shell command string is provided
- WHEN the user runs `ralph command --shell -- 'make test && echo done'`
- THEN an Argo Workflow is generated embedding the shell command string
- AND the workflow is submitted to the configured Kubernetes cluster

#### Scenario: Shell alias

- GIVEN `-s` is used in place of `--shell`
- WHEN the user runs `ralph command -s -- 'make test && echo done'`
- THEN the command runs through the shell as with `--shell`

#### Scenario: Shell syntax preserved

- GIVEN `--shell` (`-s`) is set and the command string contains spaces, quotes, pipes, redirection, variables, globs, or `&&`
- WHEN the user runs `ralph command --shell -- '<shell command>'`
- THEN the command reaches the workflow as one argument
- AND the container shell interprets it as one command line

#### Scenario: Direct execution unchanged

- GIVEN `--shell` is not set
- WHEN the user runs `ralph command -- npm test`
- THEN the container runs the tokens directly without shell interpretation

#### Scenario: Missing command

- GIVEN no command tokens are provided
- WHEN the user runs `ralph command`
- THEN an error is returned with usage instructions
- AND no workflow is submitted

#### Scenario: Shell mode requires one command

- GIVEN `--shell` (`-s`) is set and the command is not exactly one non-empty string
- WHEN the user runs `ralph command --shell -- <cmd>`
- THEN an error is returned with usage instructions
- AND no workflow is submitted

### Requirement: Workflow Monitoring

The system SHALL stream workflow logs by default after submission. The user MAY pass `--no-follow` to skip log streaming.

#### Scenario: Logs streamed by default

- GIVEN a command is submitted and `--no-follow` is not set
- WHEN the workflow starts
- THEN Ralph streams the workflow logs until the workflow completes

#### Scenario: Follow suppressed

- GIVEN `--no-follow` is set
- WHEN the workflow is submitted
- THEN the workflow is submitted without streaming logs

### Requirement: Workflow Labeled as Ralph-Owned

The submitted workflow SHALL include the label `app.kubernetes.io/managed-by=ralph` in its metadata so that `ralph list` can filter for it.

#### Scenario: Label present on submitted workflow

- GIVEN a command is provided and the workflow is generated
- WHEN the workflow YAML is rendered
- THEN the workflow metadata contains the label `app.kubernetes.io/managed-by=ralph`

---

### Requirement: Exit Code Propagation

The system SHALL reflect the workflow outcome as the process exit code.

#### Scenario: Workflow succeeds

- GIVEN the submitted workflow completes successfully
- WHEN log streaming finishes
- THEN Ralph exits with code 0

#### Scenario: Workflow fails

- GIVEN the submitted command exits with a failure
- WHEN log streaming finishes
- THEN Ralph exits with a non-zero code
