package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestChangeActionSettingsValidationAndReload(t *testing.T) {
	dir := t.TempDir()
	a, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	got, err := a.ChangeActionSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Customized || got.Actions == nil || len(got.Actions) != 0 {
		t.Fatalf("unexpected default settings: %+v", got)
	}

	invalidCases := []struct {
		name  string
		input model.ChangeActionSettings
	}{
		{
			name: "empty label",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: "   ", Prompt: "ok", Enabled: true}},
			},
		},
		{
			name: "multiline label",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: "line1\nline2", Prompt: "ok", Enabled: true}},
			},
		},
		{
			name: "label too long",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: strings.Repeat("a", model.MaxChangeActionLabel+1), Prompt: "ok", Enabled: true}},
			},
		},
		{
			name: "empty prompt",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: "Commit", Prompt: "  ", Enabled: true}},
			},
		},
		{
			name: "prompt too large",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: "Commit", Prompt: strings.Repeat("x", model.MaxChangeActionPrompt+1), Enabled: true}},
			},
		},
		{
			name: "invalid mode",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions:    []model.ChangeAction{{ID: "a", Label: "Commit", Prompt: "Commit", Mode: "auto", Enabled: true}},
			},
		},
		{
			name: "duplicate id",
			input: model.ChangeActionSettings{
				Customized: true,
				Actions: []model.ChangeAction{
					{ID: "dup", Label: "One", Prompt: "One", Enabled: true},
					{ID: "dup", Label: "Two", Prompt: "Two", Enabled: true},
				},
			},
		},
	}
	for _, tc := range invalidCases {
		if _, err := a.SaveChangeActionSettings(t.Context(), tc.input); err == nil {
			t.Fatalf("expected validation error for %s", tc.name)
		}
	}

	tooMany := make([]model.ChangeAction, model.MaxChangeActions+1)
	for i := range tooMany {
		tooMany[i] = model.ChangeAction{
			ID:      fmt.Sprintf("a-%d", i),
			Label:   fmt.Sprintf("Action %d", i),
			Prompt:  "Do something",
			Enabled: true,
		}
	}
	if _, err := a.SaveChangeActionSettings(t.Context(), model.ChangeActionSettings{Customized: true, Actions: tooMany}); err == nil {
		t.Fatal("expected error when exceeding max action count")
	}

	// Empty customized list persists as customized (does not snap back to defaults).
	emptySaved, err := a.SaveChangeActionSettings(t.Context(), model.ChangeActionSettings{Customized: true, Actions: nil})
	if err != nil {
		t.Fatal(err)
	}
	if !emptySaved.Customized || emptySaved.Actions == nil || len(emptySaved.Actions) != 0 {
		t.Fatalf("unexpected empty customized state: %+v", emptySaved)
	}

	saved, err := a.SaveChangeActionSettings(t.Context(), model.ChangeActionSettings{
		Customized: true,
		Actions: []model.ChangeAction{
			{ID: "ppe", Label: "部署 PPE", Prompt: "帮我部署到 PPE 环境", Mode: model.ChangeActionModeSend, Enabled: true},
			{ID: "bg", Label: "后台提交", Prompt: "Commit changes", Mode: model.ChangeActionModeTopic, Enabled: true},
			{ID: "quiet", Label: "静默提交", Prompt: "Commit silently", Mode: model.ChangeActionModeSilentTopic, Enabled: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	reloaded, err := reopened.ChangeActionSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Customized || len(reloaded.Actions) != 3 ||
		reloaded.Actions[0] != saved.Actions[0] ||
		reloaded.Actions[1] != saved.Actions[1] ||
		reloaded.Actions[2] != saved.Actions[2] {
		t.Fatalf("reloaded = %+v, want %+v", reloaded, saved)
	}
}

func TestProjectAndAgentChangeActionsPropagation(t *testing.T) {
	dir := t.TempDir()
	repoDir := filepath.Join(dir, "repo")
	initTestGitRepo(t, repoDir)
	a := openProjectTestApp(t, filepath.Join(dir, "data"))
	defer a.Close()

	project, err := a.SaveProject(t.Context(), model.Project{
		Name: "Internal Repo",
		Scope: model.Scope{
			Roots:         []model.Root{{ID: "r1", Path: repoDir}},
			PrimaryRootID: "r1",
		},
		ChangeActions: []model.ChangeAction{
			{ID: "mr", Label: "  Create MR ", Prompt: " Open internal MR ", Enabled: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(project.ChangeActions) != 1 || project.ChangeActions[0].Label != "Create MR" || project.ChangeActions[0].Mode != model.ChangeActionModeFill {
		t.Fatalf("unexpected normalized project actions: %+v", project.ChangeActions)
	}

	linked, err := a.SaveAgent(t.Context(), model.Agent{
		Name: "Linked",
		Profile: model.Profile{
			ProjectID: project.ID,
			Provider:  "claude",
			Model:     "claude-sonnet-4-5",
			ChangeActions: []model.ChangeAction{
				{ID: "ignored", Label: "Ignored", Prompt: "Should be overwritten by project", Enabled: true},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(linked.Profile.ChangeActions) != 1 || linked.Profile.ChangeActions[0].ID != "mr" {
		t.Fatalf("linked agent should inherit project actions, got %+v", linked.Profile.ChangeActions)
	}

	// Updating project actions propagates to linked agents.
	project.ChangeActions = append(project.ChangeActions, model.ChangeAction{
		ID:      "ppe",
		Label:   "Deploy PPE",
		Prompt:  "Deploy preview",
		Mode:    model.ChangeActionModeSend,
		Enabled: true,
	})
	project, err = a.SaveProject(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	ov, err := a.Overview(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var refreshedLinked *model.Agent
	for i := range ov.Agents {
		if ov.Agents[i].ID == linked.ID {
			refreshedLinked = &ov.Agents[i]
			break
		}
	}
	if refreshedLinked == nil || len(refreshedLinked.Profile.ChangeActions) != 2 || refreshedLinked.Profile.ChangeActions[1].ID != "ppe" {
		t.Fatalf("expected updated project actions on linked agent, got %+v", refreshedLinked)
	}

	// Standalone agent keeps its own validated actions.
	standalone, err := a.SaveAgent(t.Context(), model.Agent{
		Name: "Standalone",
		Profile: model.Profile{
			Scope: model.Scope{
				Roots:         []model.Root{{ID: "r1", Path: repoDir}},
				PrimaryRootID: "r1",
			},
			Provider: "claude",
			Model:    "claude-sonnet-4-5",
			ChangeActions: []model.ChangeAction{
				{Label: "Test", Prompt: "Run unit tests", Mode: model.ChangeActionModeSend, Enabled: true},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(standalone.Profile.ChangeActions) != 1 || standalone.Profile.ChangeActions[0].ID == "" || standalone.Profile.ChangeActions[0].Mode != model.ChangeActionModeSend {
		t.Fatalf("unexpected standalone agent actions: %+v", standalone.Profile.ChangeActions)
	}
}
