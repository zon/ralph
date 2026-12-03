package git

import (
	"errors"
	"fmt"
	"os/exec"
)

// Installed reports whether the git CLI is on the PATH.
func Installed() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// InsideRepository reports whether the current directory is inside a git
// repository.
func InsideRepository() bool {
	_, err := FindRepoRoot()
	return err == nil
}

// ConfigGet returns the effective value of key, or "" when key is not set in
// any of the local, global, or system configuration files. It returns an error
// when git cannot read the configuration, so callers can tell an unset key
// apart from a failed lookup.
func ConfigGet(key string) (string, error) {
	value, err := runGit("config", "--get", key)
	if err == nil {
		return value, nil
	}
	// git config --get exits 1 when the key has no value.
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return "", nil
	}
	return "", fmt.Errorf("failed to read git config %s: %w", RedactCredentials(key), err)
}
