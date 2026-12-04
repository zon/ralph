# Workflow Command Specification

## Purpose

`ralph workflow command` is the container entrypoint for arbitrary command execution: clone the current branch and run the supplied command in the Ralph container environment. It runs the tokens directly by default and runs one shell command string through `sh -c` with `--shell` (`-s`).

## Requirements

### Requirement: Workspace Setup

The system SHALL prepare the container workspace as defined in [workflow-workspace.md](workflow-workspace.md) before running the command.

### Requirement: Command Execution

The system SHALL run the supplied tokens directly after the repository is cloned. When `--shell` (`-s`) is set, it SHALL run the one supplied shell command string through `sh -c` in the cloned repository.

#### Scenario: Command run

- GIVEN one or more command tokens are provided without `--shell`
- WHEN the container runs
- THEN the tokens are executed directly in the cloned repository
- AND no shell interprets them

#### Scenario: Shell command run

- GIVEN `--shell` (`-s`) is set and one non-empty shell command string is provided
- WHEN the container runs
- THEN `sh -c` runs the string in the cloned repository

#### Scenario: Shell alias

- GIVEN `-s` is used in place of `--shell`
- WHEN the container runs
- THEN `sh -c` runs the string in the cloned repository

#### Scenario: Shell syntax

- GIVEN `--shell` (`-s`) is set and the command string contains pipes, redirection, variable expansion, globbing, or `&&`
- WHEN `sh -c` runs it
- THEN each construct behaves as it does in a POSIX shell

#### Scenario: Non-zero exit

- GIVEN the command exits non-zero
- WHEN it finishes
- THEN the workflow fails

#### Scenario: Missing command

- GIVEN no command is provided
- WHEN the command starts
- THEN an error is returned before any work is done

#### Scenario: Shell mode requires one command

- GIVEN `--shell` (`-s`) is set and the command is not exactly one non-empty string
- WHEN the command starts
- THEN an error is returned before any work is done
