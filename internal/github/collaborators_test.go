package github

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMockListCollaborators_Multiple(t *testing.T) {
	mock := &MockGH{
		ListCollaboratorsFn: func(_ context.Context, owner, repo string) ([]string, error) {
			assert.Equal(t, "test-owner", owner)
			assert.Equal(t, "test-repo", repo)
			return []string{"alice", "bob", "charlie"}, nil
		},
	}

	ctx := context.Background()
	logins, err := mock.ListCollaborators(ctx, "test-owner", "test-repo")
	assert.NoError(t, err)
	assert.Equal(t, []string{"alice", "bob", "charlie"}, logins)
}

func TestMockListCollaborators_Single(t *testing.T) {
	mock := &MockGH{
		ListCollaboratorsFn: func(_ context.Context, owner, repo string) ([]string, error) {
			return []string{"alice"}, nil
		},
	}

	ctx := context.Background()
	logins, err := mock.ListCollaborators(ctx, "test-owner", "test-repo")
	assert.NoError(t, err)
	assert.Equal(t, []string{"alice"}, logins)
}

func TestMockListCollaborators_Empty(t *testing.T) {
	mock := &MockGH{
		ListCollaboratorsFn: func(_ context.Context, owner, repo string) ([]string, error) {
			return nil, nil
		},
	}

	ctx := context.Background()
	logins, err := mock.ListCollaborators(ctx, "test-owner", "test-repo")
	assert.NoError(t, err)
	assert.Empty(t, logins)
}

func TestMockListCollaborators_Error(t *testing.T) {
	mock := &MockGH{
		ListCollaboratorsFn: func(_ context.Context, owner, repo string) ([]string, error) {
			return nil, assert.AnError
		},
	}

	ctx := context.Background()
	_, err := mock.ListCollaborators(ctx, "test-owner", "test-repo")
	assert.Error(t, err)
}

func TestMockListCollaborators_DefaultNil(t *testing.T) {
	mock := &MockGH{}

	ctx := context.Background()
	logins, err := mock.ListCollaborators(ctx, "test-owner", "test-repo")
	assert.NoError(t, err)
	assert.Nil(t, logins)
}

func TestGHListCollaborators_RejectsUnsafeRepositoryCoordinate(t *testing.T) {
	tests := []struct {
		name  string
		owner string
		repo  string
	}{
		{name: "empty owner", owner: "", repo: "repo"},
		{name: "empty repo", owner: "owner", repo: ""},
		{name: "path traversal in owner", owner: "../orgs/other", repo: "repo"},
		{name: "absolute URL in owner", owner: "https://example.com", repo: "repo"},
		{name: "slash in repo", owner: "owner", repo: "repo/extra"},
		{name: "query string in owner", owner: "owner?per_page=1", repo: "repo"},
		{name: "fragment in repo", owner: "owner", repo: "repo#fragment"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gh := NewGH(nil)
			_, err := gh.ListCollaborators(context.Background(), tt.owner, tt.repo)
			assert.Error(t, err)
		})
	}
}

func TestValidGitHubName(t *testing.T) {
	tests := []struct {
		name  string
		value string
		valid bool
	}{
		{name: "owner", value: "zon", valid: true},
		{name: "hyphen", value: "ralph-go", valid: true},
		{name: "underscore", value: "ralph_go", valid: true},
		{name: "dot", value: "repo.name", valid: true},
		{name: "leading dot", value: ".github", valid: true},
		{name: "empty", value: "", valid: false},
		{name: "parent directory", value: "..", valid: false},
		{name: "embedded parent directory", value: "repo..name", valid: false},
		{name: "slash", value: "owner/repo", valid: false},
		{name: "backslash", value: `owner\repo`, valid: false},
		{name: "query string", value: "repo?per_page=1", valid: false},
		{name: "fragment", value: "repo#fragment", valid: false},
		{name: "scheme", value: "https://example.com", valid: false},
		{name: "whitespace", value: "repo name", valid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, validGitHubName(tt.value))
		})
	}
}
