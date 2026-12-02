package git

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigGet(t *testing.T) {
	t.Run("returns a configured value", func(t *testing.T) {
		dir := setupTestRepo(t)
		t.Chdir(dir)
		require.NoError(t, Config(false, "user.readinesskey", "readinessvalue"))

		value, err := ConfigGet("user.readinesskey")
		require.NoError(t, err)
		assert.Equal(t, "readinessvalue", value)
	})

	t.Run("returns empty without error when the key is not set", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
		t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
		dir := setupTestRepo(t)
		t.Chdir(dir)

		value, err := ConfigGet("user.missingkey")
		require.NoError(t, err)
		assert.Empty(t, value)
	})

	t.Run("returns an error when git cannot read the configuration", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())

		_, err := ConfigGet("user.name")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to read git config user.name")
	})
}
