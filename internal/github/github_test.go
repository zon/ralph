package github

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/zon/ralph/internal/output"
)

func TestMakeRepo(t *testing.T) {
	repo := MakeRepo("zon", "ralph")
	assert.Equal(t, "zon", repo.Owner)
	assert.Equal(t, "ralph", repo.Name)
}

func TestCloneURL(t *testing.T) {
	assert.Equal(t, "https://github.com/zon/ralph.git", CloneURL("zon", "ralph"))
}

func TestExtractExistingPRURL(t *testing.T) {
	tests := []struct {
		name     string
		errStr   string
		expected string
	}{
		{
			name:     "extract URL from error message",
			errStr:   "A pull request for branch 'feature-branch' already exists.\nhttps://github.com/zon/ralph/pull/123",
			expected: "https://github.com/zon/ralph/pull/123",
		},
		{
			name:     "no URL in message",
			errStr:   "Some other error occurred",
			expected: "",
		},
		{
			name:     "URL at start of line",
			errStr:   "https://github.com/zon/ralph/pull/456\nSome other text",
			expected: "https://github.com/zon/ralph/pull/456",
		},
		{
			name:     "ignore unrelated URL before PR URL",
			errStr:   "See https://docs.github.com/en/pull-requests for help\nhttps://github.com/zon/ralph/pull/789",
			expected: "https://github.com/zon/ralph/pull/789",
		},
		{
			name:     "URL embedded in text",
			errStr:   "a pull request already exists at https://github.com/zon/ralph/pull/321.",
			expected: "https://github.com/zon/ralph/pull/321",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractExistingPRURL(tt.errStr)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestParsePRURL(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		expected string
		err      bool
	}{
		{
			name:     "parse URL from output",
			output:   "https://github.com/zon/ralph/pull/789",
			expected: "https://github.com/zon/ralph/pull/789",
			err:      false,
		},
		{
			name:     "parse URL from multiline output",
			output:   "Pull request created.\nhttps://github.com/zon/ralph/pull/101",
			expected: "https://github.com/zon/ralph/pull/101",
			err:      false,
		},
		{
			name:     "no URL in output",
			output:   "Something else",
			expected: "",
			err:      true,
		},
		{
			name:     "ignore unrelated URL before PR URL",
			output:   "See https://docs.github.com/en/pull-requests for help\nhttps://github.com/zon/ralph/pull/789",
			expected: "https://github.com/zon/ralph/pull/789",
			err:      false,
		},
		{
			name:     "URL embedded in text",
			output:   "Pull request created at https://github.com/zon/ralph/pull/202.",
			expected: "https://github.com/zon/ralph/pull/202",
			err:      false,
		},
		{
			name:     "no PR URL when only unrelated URL is present",
			output:   "See https://docs.github.com/en/pull-requests for help",
			expected: "",
			err:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parsePRURL(output.NewClient(os.Stdout, os.Stderr, false), tt.output)
			if tt.err {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}
