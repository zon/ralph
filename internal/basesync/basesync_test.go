package basesync

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGit records the synchronization git operations and returns injected
// errors, so tests never touch a real repository.
type fakeGit struct {
	fetchErr       error
	needsMerge     bool
	needsMergeErr  error
	mergeErr       error
	abortMergeErr  error
	verifyMergeErr error

	fetchBranchCalled  bool
	needsMergeCalled   bool
	mergeCalled        bool
	verifyMergeCalled  bool
	abortMergeCalls    int
	lastFetchedBranch  string
	lastMergedBranch   string
	lastVerifiedBranch string
}

func (f *fakeGit) FetchBranch(branch string) error {
	f.fetchBranchCalled = true
	f.lastFetchedBranch = branch
	return f.fetchErr
}

func (f *fakeGit) NeedsMerge(branch string) (bool, error) {
	f.needsMergeCalled = true
	return f.needsMerge, f.needsMergeErr
}

func (f *fakeGit) Merge(branch string) error {
	f.mergeCalled = true
	f.lastMergedBranch = branch
	return f.mergeErr
}

func (f *fakeGit) AbortMerge() error {
	f.abortMergeCalls++
	return f.abortMergeErr
}

func (f *fakeGit) VerifyMerge(branch string) error {
	f.verifyMergeCalled = true
	f.lastVerifiedBranch = branch
	return f.verifyMergeErr
}

// fakeAI records the conflict resolutions and returns an injected error.
type fakeAI struct {
	resolveErr    error
	resolveCalled bool
	lastBase      string
	lastProject   string
}

func (f *fakeAI) ResolveMergeConflicts(baseBranch, projectBranch string) error {
	f.resolveCalled = true
	f.lastBase = baseBranch
	f.lastProject = projectBranch
	return f.resolveErr
}

// fakeOutput records the warnings synchronization logs.
type fakeOutput struct {
	warnings []string
}

func (f *fakeOutput) Warnf(format string, a ...any) {
	f.warnings = append(f.warnings, fmt.Sprintf(format, a...))
}

func TestSync(t *testing.T) {
	tests := []struct {
		name            string
		base            string
		inWorktree      bool
		git             *fakeGit
		ai              *fakeAI
		wantMerged      bool
		wantErr         bool
		wantErrContains []string
		wantFetch       bool
		wantNeedsMerge  bool
		wantMerge       bool
		wantAborts      int
		wantResolve     bool
		wantVerify      bool
		wantWarnings    int
		wantMergedRef   string
	}{
		{
			name: "no base branch skips synchronization",
			base: "",
		},
		{
			name:           "up-to-date base branch fetches without merging",
			base:           "main",
			git:            &fakeGit{needsMerge: false},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      false,
		},
		{
			name:           "clean merge reports a merge",
			base:           "main",
			git:            &fakeGit{needsMerge: true},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      true,
			wantMerged:     true,
			wantMergedRef:  "main",
		},
		{
			name:         "fetch failure warns and continues without merging",
			base:         "main",
			git:          &fakeGit{fetchErr: errors.New("fetch boom")},
			wantFetch:    true,
			wantWarnings: 1,
		},
		{
			name:           "needs merge error is returned",
			base:           "main",
			git:            &fakeGit{needsMergeErr: errors.New("needs merge boom")},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantErr:        true,
		},
		{
			name:           "conflict is aborted and resolved by the agent",
			base:           "main",
			git:            &fakeGit{needsMerge: true, mergeErr: errors.New("conflict")},
			ai:             &fakeAI{},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      true,
			wantAborts:     1,
			wantResolve:    true,
			wantVerify:     true,
			wantMerged:     true,
			wantMergedRef:  "main",
		},
		{
			name:           "failed conflict resolution returns the error",
			base:           "main",
			git:            &fakeGit{needsMerge: true, mergeErr: errors.New("conflict")},
			ai:             &fakeAI{resolveErr: errors.New("resolve boom")},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      true,
			wantAborts:     2,
			wantResolve:    true,
			wantErr:        true,
		},
		{
			name:           "failed abort before resolution warns and still resolves",
			base:           "main",
			git:            &fakeGit{needsMerge: true, mergeErr: errors.New("conflict"), abortMergeErr: errors.New("abort boom")},
			ai:             &fakeAI{},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      true,
			wantAborts:     1,
			wantResolve:    true,
			wantVerify:     true,
			wantMerged:     true,
			wantMergedRef:  "main",
			wantWarnings:   1,
		},
		{
			name:            "failed resolution reports abort failures",
			base:            "main",
			git:             &fakeGit{needsMerge: true, mergeErr: errors.New("conflict"), abortMergeErr: errors.New("abort boom")},
			ai:              &fakeAI{resolveErr: errors.New("resolve boom")},
			wantFetch:       true,
			wantNeedsMerge:  true,
			wantMerge:       true,
			wantAborts:      2,
			wantResolve:     true,
			wantErr:         true,
			wantErrContains: []string{"resolve boom", "abort boom"},
			wantWarnings:    1,
		},
		{
			name:            "verification failure returns the error",
			base:            "main",
			git:             &fakeGit{needsMerge: true, mergeErr: errors.New("conflict"), verifyMergeErr: errors.New("verify boom")},
			ai:              &fakeAI{},
			wantFetch:       true,
			wantNeedsMerge:  true,
			wantMerge:       true,
			wantAborts:      2,
			wantResolve:     true,
			wantVerify:      true,
			wantErr:         true,
			wantErrContains: []string{"verify boom"},
			wantMergedRef:   "main",
		},
		{
			name:           "worktree merges the fetched remote base",
			base:           "main",
			inWorktree:     true,
			git:            &fakeGit{needsMerge: true},
			wantFetch:      true,
			wantNeedsMerge: true,
			wantMerge:      true,
			wantMerged:     true,
			wantMergedRef:  "origin/main",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			git := tt.git
			if git == nil {
				git = &fakeGit{}
			}
			ai := tt.ai
			if ai == nil {
				ai = &fakeAI{}
			}
			out := &fakeOutput{}

			merged, err := Sync(git, ai, out, tt.base, "loop-fmt", tt.inWorktree)

			if tt.wantErr {
				require.Error(t, err)
				for _, want := range tt.wantErrContains {
					assert.ErrorContains(t, err, want)
				}
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantMerged, merged, "the merge report")
			assert.Equal(t, tt.wantFetch, git.fetchBranchCalled, "whether the base branch is fetched")
			assert.Equal(t, tt.wantNeedsMerge, git.needsMergeCalled, "whether the base branch containment is checked")
			assert.Equal(t, tt.wantMerge, git.mergeCalled, "whether a merge is attempted")
			assert.Equal(t, tt.wantAborts, git.abortMergeCalls, "how many times a conflicting merge is aborted")
			assert.Equal(t, tt.wantResolve, ai.resolveCalled, "whether the agent resolves conflicts")
			assert.Equal(t, tt.wantVerify, git.verifyMergeCalled, "whether the resolved merge is verified")
			assert.Len(t, out.warnings, tt.wantWarnings, "the number of warnings logged")
			if tt.wantFetch {
				assert.Equal(t, tt.base, git.lastFetchedBranch, "the fetched branch")
			}
			if tt.wantMergedRef != "" {
				assert.Equal(t, tt.wantMergedRef, git.lastMergedBranch, "the merged ref")
			}
			if tt.wantVerify {
				assert.Equal(t, tt.wantMergedRef, git.lastVerifiedBranch, "the verified ref")
			}
			if tt.wantWarnings > 0 {
				assert.Contains(t, out.warnings[0], tt.base, "the warning names the base branch")
			}
		})
	}
}

// TestSyncConflictResolutionReceivesRefs asserts the agent is handed the same
// base ref that conflicted and the loop branch being synchronized.
func TestSyncConflictResolutionReceivesRefs(t *testing.T) {
	git := &fakeGit{needsMerge: true, mergeErr: errors.New("conflict")}
	ai := &fakeAI{}

	_, err := Sync(git, ai, &fakeOutput{}, "main", "loop-fmt", false)

	require.NoError(t, err)
	assert.Equal(t, "main", ai.lastBase)
	assert.Equal(t, "loop-fmt", ai.lastProject)
	assert.Equal(t, "main", git.lastVerifiedBranch, "the agent's merge is verified against the same base ref")
}

// TestSyncFailedResolutionAbortsLeftoverMerge covers the "Failed merge leaves no
// half-finished state" scenario: when the agent fails to resolve the conflict,
// the merge the agent started is aborted again so the repository is not left
// mid-merge.
func TestSyncFailedResolutionAbortsLeftoverMerge(t *testing.T) {
	git := &fakeGit{needsMerge: true, mergeErr: errors.New("conflict")}
	ai := &fakeAI{resolveErr: errors.New("resolve boom")}

	_, err := Sync(git, ai, &fakeOutput{}, "main", "loop-fmt", false)

	require.Error(t, err)
	assert.Equal(t, 2, git.abortMergeCalls, "the failed resolution's leftover merge is aborted")
}
