package github

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRemoteURL(t *testing.T) {
	tests := []struct {
		name           string
		remoteURL      string
		wantOwner      string
		wantName       string
		wantErr        bool
		errContains    string
		errNotContains string
	}{
		{
			name:      "SSH format with .git suffix",
			remoteURL: "git@github.com:acme/my-repo.git",
			wantName:  "my-repo",
			wantOwner: "acme",
		},
		{
			name:      "SSH format without .git suffix",
			remoteURL: "git@github.com:acme/my-repo",
			wantName:  "my-repo",
			wantOwner: "acme",
		},
		{
			name:      "HTTPS format with .git suffix",
			remoteURL: "https://github.com/acme/my-repo.git",
			wantName:  "my-repo",
			wantOwner: "acme",
		},
		{
			name:      "HTTPS format without .git suffix",
			remoteURL: "https://github.com/acme/my-repo",
			wantName:  "my-repo",
			wantOwner: "acme",
		},
		{
			name:        "non-GitHub URL",
			remoteURL:   "https://gitlab.com/acme/my-repo.git",
			wantErr:     true,
			errContains: "not a GitHub repository URL",
		},
		{
			name:        "lookalike host ending in github.com",
			remoteURL:   "https://notgithub.com/acme/my-repo.git",
			wantErr:     true,
			errContains: "not a GitHub repository URL",
		},
		{
			name:        "lookalike host with github.com in path",
			remoteURL:   "https://mirror.example.com/github.com/acme/my-repo.git",
			wantErr:     true,
			errContains: "not a GitHub repository URL",
		},
		{
			name:      "ssh scheme",
			remoteURL: "ssh://git@github.com/acme/my-repo.git",
			wantName:  "my-repo",
			wantOwner: "acme",
		},
		{
			name:           "non-GitHub URL with credentials",
			remoteURL:      "https://x-access-token:ghp_secret@gitlab.com/acme/my-repo.git",
			wantErr:        true,
			errContains:    "https://redacted:redacted@gitlab.com/acme/my-repo.git",
			errNotContains: "ghp_secret",
		},
		{
			name:        "empty URL",
			remoteURL:   "",
			wantErr:     true,
			errContains: "remote.origin.url is empty",
		},
		{
			name:        "invalid path",
			remoteURL:   "git@github.com:nodash",
			wantErr:     true,
			errContains: "invalid repository path",
		},
		{
			name:        "empty owner in HTTPS URL",
			remoteURL:   "https://github.com//repo",
			wantErr:     true,
			errContains: "invalid repository path",
		},
		{
			name:        "empty owner in SSH URL",
			remoteURL:   "git@github.com:/repo",
			wantErr:     true,
			errContains: "invalid repository path",
		},
		{
			name:        "empty name in HTTPS URL",
			remoteURL:   "https://github.com/owner/",
			wantErr:     true,
			errContains: "invalid repository path",
		},
		{
			name:        "empty name in SSH URL",
			remoteURL:   "git@github.com:owner/",
			wantErr:     true,
			errContains: "invalid repository path",
		},
		{
			name:      "HTTPS with x-access-token credentials",
			remoteURL: "https://x-access-token:ghp_abc123@github.com/owner/repo.git",
			wantName:  "repo",
			wantOwner: "owner",
		},
		{
			name:      "HTTPS with extra path segments",
			remoteURL: "https://github.com/owner/repo/tree/main/subdir",
			wantName:  "repo",
			wantOwner: "owner",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo, err := ParseRemoteURL(tc.remoteURL)
			if tc.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.errContains)
				if tc.errNotContains != "" {
					assert.NotContains(t, err.Error(), tc.errNotContains)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantOwner, repo.Owner)
			assert.Equal(t, tc.wantName, repo.Name)
		})
	}
}
