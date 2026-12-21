package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"

	"github.com/zon/ralph/internal/config"
	execcontext "github.com/zon/ralph/internal/context"
	"github.com/zon/ralph/internal/opencode"
	orchestrationRun "github.com/zon/ralph/internal/orchestration/run"
	"github.com/zon/ralph/internal/output"
	"github.com/zon/ralph/internal/project"
	"github.com/zon/ralph/internal/projectfile"
	"github.com/zon/ralph/internal/testutil"
	"github.com/zon/ralph/internal/trailer"
)

func TestAgentClientIsFatal(t *testing.T) {
	ctx := execcontext.NewContext()
	client := NewAgentClient(ctx, &opencode.MockOC{})

	t.Run("returns false for nil error", func(t *testing.T) {
		assert.False(t, client.IsFatal(nil))
	})

	t.Run("detects Insufficient Balance", func(t *testing.T) {
		err := errors.New("opencode execution failed: Insufficient Balance")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("detects lowercase insufficient balance", func(t *testing.T) {
		err := errors.New("opencode execution failed: insufficient balance")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("detects billing error", func(t *testing.T) {
		err := errors.New("opencode execution failed: billing error")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("detects account error", func(t *testing.T) {
		err := errors.New("opencode execution failed: account error")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("detects payment required", func(t *testing.T) {
		err := errors.New("opencode execution failed: payment required")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("detects quota exceeded", func(t *testing.T) {
		err := errors.New("opencode execution failed: quota exceeded")
		assert.True(t, client.IsFatal(err))
	})

	t.Run("returns false for regular error", func(t *testing.T) {
		err := errors.New("some other error")
		assert.False(t, client.IsFatal(err))
	})
}

func TestAgentClientPickAndDevelop_MockAI(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	ctx := execcontext.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, true))

	proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}

	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			// The picker agent writes the selected item's reference to disk.
			if strings.Contains(strings.ToLower(prompt), "picker") {
				return os.WriteFile("picked-item.txt", []byte(proj.Items[0].PickRefLine()), 0644)
			}
			return nil
		},
	}
	client := NewAgentClient(ctx, mockOC)

	item, err := client.RunPicker(proj, proj.Items, nil)
	require.NoError(t, err)
	require.Equal(t, 0, item.Index)

	err = client.RunDeveloper(proj, item, nil)
	require.NoError(t, err)
}

func TestAgentClientImplementsInterface(t *testing.T) {
	ctx := execcontext.NewContext()
	client := NewAgentClient(ctx, &opencode.MockOC{})
	require.NotNil(t, client)
	var _ orchestrationRun.AIClient = client
}

func TestRenderItemsShowsEachItemWithItsReferenceAndPickText(t *testing.T) {
	items := project.NewItems([]any{
		"`abnch get tasks` lists the inferred repo's tasks",
		map[string]any{"slug": "exporter", "description": "export endpoint"},
	})

	rendered := renderItems(items)

	assert.Contains(t, rendered, items[0].PickRefLine())
	assert.Contains(t, rendered, items[0].PickText(), "a string item is shown without YAML quoting")
	assert.Contains(t, rendered, "**exporter**")
	assert.Contains(t, rendered, items[1].PickRefLine())
	assert.Contains(t, rendered, items[1].Text())
}

func TestAgentClientRunPickerGivesOnlyIncompleteItemsWithTheirKeysAndText(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	proj := &project.Project{
		Slug: "test-project",
		Path: "projects/test.yaml",
		Items: project.NewItems([]any{
			map[string]any{"slug": "one", "description": "first"},
			map[string]any{"slug": "exporter", "description": "export endpoint"},
			map[string]any{"slug": "two", "description": "second"},
			map[string]any{"slug": "importer", "description": "import endpoint"},
		}),
		Doc: &projectfile.Document{
			Raw: "slug: test-project\ntitle: Test Project\nitems:\n" +
				"  - slug: one\n    description: first\n" +
				"  - slug: exporter\n    description: export endpoint\n" +
				"  - slug: two\n    description: second\n" +
				"  - slug: importer\n    description: import endpoint\n",
		},
	}

	var pickPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			pickPrompt = prompt
			return os.WriteFile("picked-item.txt", []byte(proj.Items[1].PickRefLine()), 0644)
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	item, err := client.RunPicker(proj, []project.Item{proj.Items[1], proj.Items[3]}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, item.Index)

	assert.Contains(t, pickPrompt, "slug: test-project", "the full project file is carried in the prompt")
	assert.Contains(t, pickPrompt, "**exporter**", "the remaining item is labelled with its key")
	assert.Contains(t, pickPrompt, "slug: exporter")
	assert.Contains(t, pickPrompt, proj.Items[1].PickRefLine(), "the remaining item is offered with its reference")
	assert.Contains(t, pickPrompt, "**importer**", "the remaining item is labelled with its key")
	assert.Contains(t, pickPrompt, "slug: importer")
	assert.Contains(t, pickPrompt, proj.Items[3].PickRefLine(), "the remaining item is offered with its reference")
	assert.NotContains(t, pickPrompt, "**one**", "the complete item is not offered to the picker")
	assert.NotContains(t, pickPrompt, "**two**", "the complete item is not offered to the picker")
	assert.NotContains(t, pickPrompt, proj.Items[0].PickRefLine(), "the complete item's reference is not offered")
	assert.NotContains(t, pickPrompt, proj.Items[2].PickRefLine(), "the complete item's reference is not offered")
	assert.Contains(t, pickPrompt, "not constrained to array order")
	assert.Contains(t, pickPrompt, "Do not make any code changes")
	assert.Contains(t, pickPrompt, "picked-item.txt", "the agent reports the reference it selected")
}

func TestAgentClientRunPickerAcceptsReferenceForStringTextYAMLWouldQuote(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	value := "`abnch get tasks` lists the inferred repo's tasks"
	proj := &project.Project{Slug: "test-project", Path: "projects/test.yaml", Items: project.NewItems([]any{value, "second item"})}

	var pickPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			pickPrompt = prompt
			return os.WriteFile("picked-item.txt", []byte(proj.Items[0].PickRefLine()), 0644)
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	item, err := client.RunPicker(proj, proj.Items, nil)
	require.NoError(t, err, "the reference is accepted without the picker reproducing YAML quoting")
	require.Equal(t, 0, item.Index)
	assert.Contains(t, pickPrompt, proj.Items[0].PickRefLine(), "the picker is offered the item's reference")
	assert.Contains(t, pickPrompt, value, "the picker is offered the item's own text")
}

func TestAgentClientRunPickerAcceptsTextWithYAMLSourceEscaping(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{`tables = ["AuditLogs"]`})}

	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, _ string) error {
			return os.WriteFile("picked-item.txt", []byte(`tables = [\"AuditLogs\"]`), 0644)
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	item, err := client.RunPicker(proj, proj.Items, nil)
	require.NoError(t, err, "text copied from a YAML source resolves to the item it escapes")
	require.Equal(t, 0, item.Index)
}

func TestAgentClientRunDeveloperUsesItemBasedInstructionsByDefault(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	var developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	proj := &project.Project{Slug: "test-project", Path: "projects/test.yaml", Items: project.NewItems([]any{map[string]any{"slug": "csv-serializer", "description": "CSV serializer"}})}
	err := client.RunDeveloper(proj, proj.Items[0], nil)
	require.NoError(t, err)

	assert.Contains(t, developPrompt, "one item of this project")
	assert.Contains(t, developPrompt, "test-project-"+proj.Items[0].Hash())
}

func TestAgentClientRunDeveloperHonorsCustomInstructions(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	custom := "Custom instructions: focus on performance"
	require.NoError(t, os.WriteFile(filepath.Join(workDir, ".ralph", "instructions.md"), []byte(custom), 0644))

	var developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}
	err := client.RunDeveloper(proj, proj.Items[0], nil)
	require.NoError(t, err)

	assert.Contains(t, developPrompt, custom)
	assert.NotContains(t, developPrompt, "read the selected item carefully")
}

func TestAgentClientRunPickerCarriesFullProjectFileAsContext(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	raw := "title: CSV Export\nnotes:\n  owner: platform\ntasks:\n" +
		"  - slug: exporter\n    description: export endpoint\n" +
		"  - slug: importer\n    description: import endpoint\n"
	proj := &project.Project{
		Slug: "csv-export",
		Path: "projects/csv-export.yaml",
		Items: project.NewItems([]any{
			map[string]any{"slug": "exporter", "description": "export endpoint"},
			map[string]any{"slug": "importer", "description": "import endpoint"},
		}),
		Doc: &projectfile.Document{Raw: raw},
	}

	var pickPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			pickPrompt = prompt
			return os.WriteFile("picked-item.txt", []byte(proj.Items[0].PickRefLine()), 0644)
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	_, err := client.RunPicker(proj, proj.Items, nil)
	require.NoError(t, err)
	assert.Contains(t, pickPrompt, strings.TrimRight(raw, "\n"), "the whole project file is included in the prompt as context")
	assert.Contains(t, pickPrompt, "owner: platform", "content outside the item array is retained")
	assert.Contains(t, pickPrompt, "title: CSV Export", "content outside the item array is retained")
}

func TestAgentClientDevelopPromptCarriesSelectedItemVerbatim(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	var developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	values := []any{
		"exporter",
		map[string]any{"slug": "importer", "description": "import endpoint"},
		map[string]any{"slug": "export-endpoint", "description": "Build the export endpoint"},
	}
	proj := &project.Project{Slug: "csv-export", Path: "projects/csv-export.yaml", Items: project.NewItems(values)}
	item := proj.Items[2]
	err := client.RunDeveloper(proj, item, nil)
	require.NoError(t, err)

	rendered, err := yaml.Marshal(item.Value)
	require.NoError(t, err)
	assert.Contains(t, developPrompt, strings.TrimRight(string(rendered), "\n"), "the item's value is included in the prompt exactly as it appears in the resolved array")
}

func TestAgentClientDevelopPromptSuppliesIndexKeyAndTrailer(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	var developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	proj := &project.Project{
		Slug:  "csv-export",
		Path:  "projects/csv-export.yaml",
		Items: project.NewItems([]any{"exporter", "importer", map[string]any{"slug": "export-endpoint", "description": "build the export endpoint"}}),
	}
	err := client.RunDeveloper(proj, proj.Items[2], nil)
	require.NoError(t, err)

	assert.Contains(t, developPrompt, "(index 2, key export-endpoint)", "the prompt supplies index 2 and the key export-endpoint")
	assert.Contains(t, developPrompt, "`csv-export-"+proj.Items[2].Hash()+"`", "the prompt instructs the exact trailer line")
}

func TestAgentClientDevelopPromptKeylessItemUsesBareTrailer(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	var developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	proj := &project.Project{Slug: "csv-export", Path: "projects/csv-export.yaml", Items: project.NewItems([]any{"exporter", "importer", "writer"})}
	err := client.RunDeveloper(proj, proj.Items[2], nil)
	require.NoError(t, err)

	assert.Contains(t, developPrompt, "(index 2)", "a plain string item is supplied with its index only")
	assert.Contains(t, developPrompt, "`csv-export-"+proj.Items[2].Hash()+"`", "a keyless item still uses the bare branch-hash trailer")
}

func TestAgentClientDevelopPromptTrailerComesFromSharedFormatter(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	for _, tc := range []struct {
		name  string
		value any
	}{
		{name: "keyed", value: map[string]any{"slug": "export-endpoint", "description": "build the export endpoint"}},
		{name: "keyless", value: "plain string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var developPrompt string
			mockOC := &opencode.MockOC{
				RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
					developPrompt = prompt
					return nil
				},
			}
			client := NewAgentClient(execcontext.NewContext(), mockOC)

			proj := &project.Project{Slug: "csv-export", Path: "projects/csv-export.yaml", Items: project.NewItems([]any{"exporter", "importer", tc.value})}
			item := proj.Items[2]
			err := client.RunDeveloper(proj, item, nil)
			require.NoError(t, err)

			assert.Contains(t, developPrompt, "`"+trailer.Format(proj.Slug, item.Hash())+"`", "the trailer is produced by the shared trailer formatter")
		})
	}
}

// TestAgentClientPromptsCarryPreviousIterationError asserts the recorded error
// of the previous attempt reaches both the picker and the development prompt.
func TestAgentClientPromptsCarryPreviousIterationError(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}

	var pickPrompt, developPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			if strings.Contains(strings.ToLower(prompt), "picker") {
				pickPrompt = prompt
				return os.WriteFile("picked-item.txt", []byte(proj.Items[0].PickRefLine()), 0644)
			}
			developPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	previousErr := errors.New("previous attempt failed: boom")

	_, err := client.RunPicker(proj, proj.Items, previousErr)
	require.NoError(t, err)
	require.NoError(t, client.RunDeveloper(proj, proj.Items[0], previousErr))

	assert.Contains(t, pickPrompt, "**Previous Attempt Failed:**")
	assert.Contains(t, pickPrompt, previousErr.Error())
	assert.Contains(t, developPrompt, "**Previous Attempt Failed:**")
	assert.Contains(t, developPrompt, previousErr.Error())
}

func TestAgentClientPrintStatsDoesNotPanicOnError(t *testing.T) {
	ctx := execcontext.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := NewAgentClient(ctx, &opencode.MockOC{})
	require.NotPanics(t, func() { client.PrintStats() })
}

func TestAgentClientPrintStatsUsesStoredOCClient(t *testing.T) {
	var called bool
	mockOC := &opencode.MockOC{
		GetStatsFunc: func() (opencode.Stats, error) {
			called = true
			return opencode.Stats{}, nil
		},
	}
	ctx := execcontext.NewContext()
	ctx.SetOutput(output.NewClient(os.Stdout, os.Stderr, false))
	client := NewAgentClient(ctx, mockOC)
	client.PrintStats()
	assert.True(t, called, "PrintStats should call GetStats on the stored OCClient")
}

// appendAgentToConfig appends `agent: build` to the .ralph/config.yaml created
// by testutil.CreateRalphConfig so the config fallback resolves an agent.
func appendAgentToConfig(t *testing.T, workDir string) {
	t.Helper()
	configPath := filepath.Join(workDir, ".ralph", "config.yaml")
	configData, err := os.ReadFile(configPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, append(configData, []byte("agent: build\n")...), 0644))
}

// newNeverPassesAgentClient sets up a temporary working directory with a ralph
// config and returns an AgentClient wired to an opencode mock that captures the
// agent argument. initGit initializes a git repo for the tests that need one:
// the picker reads the commit log, and changelog generation resolves the repo
// root for its temp file. When runAgent is non-nil, the mock calls it with the
// prompt so tests can write the files their prompts expect. runCommand is the
// equivalent hook for the RunCommand path used by changelog generation.
func newNeverPassesAgentClient(t *testing.T, flagAgent string, appendConfigAgent, initGit bool, runAgent func(prompt string) error, runCommand func(prompt string) error) (*AgentClient, *string) {
	t.Helper()

	workDir := t.TempDir()
	t.Chdir(workDir)

	if initGit {
		testutil.InitGitRepo(t, workDir)
		testutil.MakeInitialCommit(t, workDir)
	}

	testutil.CreateRalphConfig(t, workDir)
	if appendConfigAgent {
		appendAgentToConfig(t, workDir)
	}

	ctx := execcontext.NewContext()
	if flagAgent != "" {
		ctx.SetAgent(flagAgent)
	}

	var capturedAgent string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, agent, prompt string) error {
			capturedAgent = agent
			if runAgent != nil {
				return runAgent(prompt)
			}
			return nil
		},
		RunCommandFunc: func(_ context.Context, _, _, agent, prompt string, _, _ io.Writer) error {
			capturedAgent = agent
			if runCommand != nil {
				return runCommand(prompt)
			}
			return nil
		},
	}

	return NewAgentClient(ctx, mockOC), &capturedAgent
}

// writeChangelogOutput writes content to the file path named in the changelog prompt.
func writeChangelogOutput(prompt, content string) error {
	prefix := "Write the changelog entry to the file: "
	idx := strings.Index(prompt, prefix)
	if idx < 0 {
		return errors.New("changelog output file path not found in prompt")
	}
	rest := prompt[idx+len(prefix):]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	path := strings.TrimSpace(rest)
	return os.WriteFile(path, []byte(content), 0644)
}

func TestAgentClientRunPickerNeverPassesAgent(t *testing.T) {
	tests := []struct {
		name              string
		flagAgent         string
		appendConfigAgent bool
	}{
		{name: "flag agent set only", flagAgent: "code-reviewer", appendConfigAgent: false},
		{name: "config agent set only", appendConfigAgent: true},
		{name: "flag and config agents set", flagAgent: "code-reviewer", appendConfigAgent: true},
		{name: "neither flag nor config agent set"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}
			client, capturedAgent := newNeverPassesAgentClient(t, tc.flagAgent, tc.appendConfigAgent, true, func(_ string) error {
				return os.WriteFile("picked-item.txt", []byte(proj.Items[0].PickRefLine()), 0644)
			}, nil)

			_, err := client.RunPicker(proj, proj.Items, nil)
			require.NoError(t, err)
			assert.Equal(t, "", *capturedAgent, "the picker must never pass --agent to opencode, so it always runs with the primary agent")
		})
	}
}

// pickerProject is a two-item project the picker retry tests run against.
var pickerProject = &project.Project{
	Slug: "test-project",
	Items: project.NewItems([]any{
		map[string]any{"slug": "exporter", "description": "export endpoint"},
		map[string]any{"slug": "importer", "description": "import endpoint"},
	}),
}

// newRunPickerTestClient sets up a temporary git repo with a ralph config and
// returns an AgentClient whose mock opencode records every picker prompt.
// runAgent decides what each picker run leaves on disk; when nil the run leaves
// no picked-item.txt.
func newRunPickerTestClient(t *testing.T, runAgent func(prompt string) error) (*AgentClient, *[]string) {
	t.Helper()

	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)

	prompts := &[]string{}
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			*prompts = append(*prompts, prompt)
			if runAgent != nil {
				return runAgent(prompt)
			}
			return nil
		},
	}
	return NewAgentClient(execcontext.NewContext(), mockOC), prompts
}

func TestAgentClientRunPickerReRunsPromptUntilUsableSelection(t *testing.T) {
	tests := []struct {
		name      string
		runAgent  func(t *testing.T, runs *int) error
		wantIndex int
	}{
		{
			name: "missing item file on an earlier attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				if *runs == 1 {
					return nil
				}
				return os.WriteFile("picked-item.txt", []byte(pickerProject.Items[1].PickRefLine()), 0644)
			},
			wantIndex: 1,
		},
		{
			name: "empty item text on an earlier attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				if *runs == 1 {
					return os.WriteFile("picked-item.txt", []byte("   \n"), 0644)
				}
				return os.WriteFile("picked-item.txt", []byte(pickerProject.Items[1].PickRefLine()), 0644)
			},
			wantIndex: 1,
		},
		{
			name: "text naming no incomplete item on an earlier attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				if *runs == 1 {
					return os.WriteFile("picked-item.txt", []byte("not a listed item"), 0644)
				}
				return os.WriteFile("picked-item.txt", []byte(pickerProject.Items[1].PickRefLine()), 0644)
			},
			wantIndex: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runs := 0
			client, prompts := newRunPickerTestClient(t, func(_ string) error {
				return tc.runAgent(t, &runs)
			})

			item, err := client.RunPicker(pickerProject, pickerProject.Items, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.wantIndex, item.Index)
			assert.Equal(t, 2, runs, "an unusable selection is retried")
			require.Len(t, *prompts, 2)
			assert.Equal(t, (*prompts)[0], (*prompts)[1], "the same prompt is re-run")
		})
	}
}

func TestAgentClientRunPickerIgnoresLeftoverPickedItem(t *testing.T) {
	client, prompts := newRunPickerTestClient(t, nil)
	require.NoError(t, os.WriteFile("picked-item.txt", []byte(pickerProject.Items[0].PickRefLine()), 0644))

	_, err := client.RunPicker(pickerProject, pickerProject.Items, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "3-attempt limit")
	assert.Len(t, *prompts, 3, "a leftover report must not satisfy an attempt")
}

func TestAgentClientRunPickerGivesUpAfterThreeUnusableAttempts(t *testing.T) {
	tests := []struct {
		name     string
		runAgent func(t *testing.T, runs *int) error
	}{
		{
			name: "missing item file on every attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				return nil
			},
		},
		{
			name: "empty item text on every attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				return os.WriteFile("picked-item.txt", []byte("   \n"), 0644)
			},
		},
		{
			name: "text naming no incomplete item on every attempt",
			runAgent: func(t *testing.T, runs *int) error {
				*runs++
				return os.WriteFile("picked-item.txt", []byte("not a listed item"), 0644)
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runs := 0
			client, _ := newRunPickerTestClient(t, func(_ string) error {
				return tc.runAgent(t, &runs)
			})

			_, err := client.RunPicker(pickerProject, pickerProject.Items, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "3-attempt limit")
			assert.Equal(t, 3, runs, "the prompt is re-run up to three attempts")
		})
	}
}

func TestAgentClientRunPickerDoesNotRetryExecutionFailure(t *testing.T) {
	originalErr := errors.New("command failed")

	runs := 0
	client, _ := newRunPickerTestClient(t, func(_ string) error {
		runs++
		return originalErr
	})

	_, err := client.RunPicker(pickerProject, pickerProject.Items, nil)
	require.Error(t, err)
	assert.True(t, errors.Is(err, originalErr), "wrapped error should be reachable via errors.Is")
	assert.Equal(t, 1, runs, "an opencode execution failure must not be retried")
}

// TestAgentClientGenerateChangelogNeverPassesAgent covers all four branches of
// agent resolution: the changelog prompt produces a supporting artifact and
// must run with opencode's primary agent, never passing --agent. Changelog
// generation needs a git repo for its temp file, so the test passes initGit
// true.
func TestAgentClientGenerateChangelogNeverPassesAgent(t *testing.T) {
	tests := []struct {
		name              string
		flagAgent         string
		appendConfigAgent bool
	}{
		{name: "flag agent set only", flagAgent: "code-reviewer", appendConfigAgent: false},
		{name: "config agent set only", appendConfigAgent: true},
		{name: "flag and config agents set", flagAgent: "code-reviewer", appendConfigAgent: true},
		{name: "neither flag nor config agent set"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client, capturedAgent := newNeverPassesAgentClient(t, tc.flagAgent, tc.appendConfigAgent, true, nil, func(prompt string) error {
				return writeChangelogOutput(prompt, "changelog content")
			})

			proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}
			err := client.GenerateChangelog(proj)
			require.NoError(t, err)
			assert.Equal(t, "", *capturedAgent, "the changelog prompt must never pass --agent to opencode, so it always runs with the primary agent")
		})
	}
}

func TestAgentClientRunDeveloperReceivesConfiguredAgent(t *testing.T) {
	t.Run("flag agent wins", func(t *testing.T) {
		workDir := t.TempDir()
		t.Chdir(workDir)

		testutil.InitGitRepo(t, workDir)
		testutil.MakeInitialCommit(t, workDir)
		testutil.CreateRalphConfig(t, workDir)

		ctx := execcontext.NewContext()
		ctx.SetAgent("code-reviewer")

		var capturedAgent string
		mockOC := &opencode.MockOC{
			RunAgentFunc: func(_ context.Context, _, _, agent, prompt string) error {
				capturedAgent = agent
				return nil
			},
		}
		client := NewAgentClient(ctx, mockOC)

		proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}
		err := client.RunDeveloper(proj, proj.Items[0], nil)
		require.NoError(t, err)
		assert.Equal(t, "code-reviewer", capturedAgent, "item development is code-writing and receives the flag agent")
	})

	t.Run("config agent used when no flag agent set", func(t *testing.T) {
		workDir := t.TempDir()
		t.Chdir(workDir)

		testutil.InitGitRepo(t, workDir)
		testutil.MakeInitialCommit(t, workDir)
		testutil.CreateRalphConfig(t, workDir)
		appendAgentToConfig(t, workDir)

		ctx := execcontext.NewContext()

		var capturedAgent string
		mockOC := &opencode.MockOC{
			RunAgentFunc: func(_ context.Context, _, _, agent, prompt string) error {
				capturedAgent = agent
				return nil
			},
		}
		client := NewAgentClient(ctx, mockOC)

		proj := &project.Project{Slug: "test-project", Items: project.NewItems([]any{"csv-serializer"})}
		err := client.RunDeveloper(proj, proj.Items[0], nil)
		require.NoError(t, err)
		assert.Equal(t, "build", capturedAgent, "item development is code-writing and falls back to the config agent")
	})
}

func TestAgentClientFixServiceStartupReceivesConfiguredAgent(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)
	appendAgentToConfig(t, workDir)

	ctx := execcontext.NewContext()
	ctx.SetAgent("code-reviewer")

	var capturedAgent string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, agent, prompt string) error {
			capturedAgent = agent
			return nil
		},
	}
	client := NewAgentClient(ctx, mockOC)

	cfg := &config.RalphConfig{Services: []config.Service{{Name: "missing-svc", Command: "definitely-not-a-real-command-xyz"}}}
	err := client.FixServiceStartup(cfg, errors.New("ignored"))
	require.NoError(t, err)
	assert.Equal(t, "code-reviewer", capturedAgent, "service-startup fixes are code-writing and receive the flag agent")
}

// TestAgentClientResolveMergeConflictsInvokesAgent asserts the configured agent
// is invoked with instructions to resolve the conflict between the base and
// project branches, run the tests, and commit the merge.
func TestAgentClientResolveMergeConflictsInvokesAgent(t *testing.T) {
	var capturedPrompt string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, prompt string) error {
			capturedPrompt = prompt
			return nil
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	require.NoError(t, client.ResolveMergeConflicts("main", "loop-fmt"))

	assert.Contains(t, capturedPrompt, "main")
	assert.Contains(t, capturedPrompt, "loop-fmt")
	assert.Contains(t, capturedPrompt, "git merge main")
	assert.Contains(t, capturedPrompt, "Run tests", "the agent is told to run the tests")
	assert.Contains(t, capturedPrompt, "git add", "the agent is told to stage the resolved files")
	assert.Contains(t, capturedPrompt, "git commit --no-edit", "the agent is told to commit the merge")
}

// TestAgentClientResolveMergeConflictsReturnsAgentError asserts a failed
// resolution is returned so the caller stops without opening a pull request.
func TestAgentClientResolveMergeConflictsReturnsAgentError(t *testing.T) {
	agentErr := errors.New("agent boom")
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, _, _ string) error {
			return agentErr
		},
	}
	client := NewAgentClient(execcontext.NewContext(), mockOC)

	err := client.ResolveMergeConflicts("main", "loop-fmt")

	require.Error(t, err)
	assert.ErrorIs(t, err, agentErr, "the agent error is returned unchanged")
}

// TestAgentClientResolveMergeConflictsReceivesConfiguredAgent asserts
// merge-conflict resolution writes repository code, so it receives the
// configured agent like the other code-writing prompts.
func TestAgentClientResolveMergeConflictsReceivesConfiguredAgent(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	testutil.InitGitRepo(t, workDir)
	testutil.MakeInitialCommit(t, workDir)
	testutil.CreateRalphConfig(t, workDir)
	appendAgentToConfig(t, workDir)

	ctx := execcontext.NewContext()
	ctx.SetAgent("code-reviewer")

	var capturedAgent string
	mockOC := &opencode.MockOC{
		RunAgentFunc: func(_ context.Context, _, _, agent, prompt string) error {
			capturedAgent = agent
			return nil
		},
	}
	client := NewAgentClient(ctx, mockOC)

	require.NoError(t, client.ResolveMergeConflicts("main", "loop-fmt"))
	assert.Equal(t, "code-reviewer", capturedAgent, "merge-conflict resolution writes code and receives the flag agent")
}
