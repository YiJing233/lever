package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lever/internal/cli"
	"lever/internal/model"
)

func TestAutomationMemoryHTTPCLIAndCodexImport(t *testing.T) {
	f := newFixture(t)
	f.startLocalCLI()
	agent := f.agent("codex")

	plan := f.createAutomation(model.AutomationInput{
		Name:   "Idea Patrol",
		Prompt: "Report one new idea without repeats.",
		Trigger: model.AutomationTrigger{
			Kind:     "schedule",
			Schedule: &model.AutomationSchedule{Time: "09:00", Timezone: "UTC"},
		},
		Destination: model.AutomationDestination{
			Mode:    "topic",
			AgentID: agent.ID,
		},
	})
	if !plan.EffectiveMemoryEnabled() {
		t.Fatalf("expected new topic automation to enable memory by default: %+v", plan)
	}

	// HTTP GET / PUT automation memory + PATCH memoryEnabled toggle.
	var initial model.AutomationMemory
	f.request(http.MethodGet, "/tasks/automations/"+plan.ID+"/memory", nil, http.StatusOK, &initial)
	if initial.Content != "" || initial.MaxBytes != model.MaxAutomationMemoryBytes {
		t.Fatalf("unexpected initial automation memory: %+v", initial)
	}

	var saved model.AutomationMemory
	f.request(http.MethodPut, "/tasks/automations/"+plan.ID+"/memory", model.AutomationMemoryUpdate{
		Content: "## Rejected\n- Checkpoint rewind\n",
	}, http.StatusOK, &saved)
	if !strings.Contains(saved.Content, "Checkpoint rewind") || saved.Bytes == 0 {
		t.Fatalf("unexpected saved automation memory: %+v", saved)
	}

	// Toggle off and back on via PATCH.
	f.request(http.MethodPatch, "/tasks/automations/"+plan.ID, map[string]bool{"memoryEnabled": false}, http.StatusOK, nil)
	if got := f.automation(plan.ID); got.EffectiveMemoryEnabled() {
		t.Fatalf("expected memoryEnabled=false after PATCH, got %+v", got.MemoryEnabled)
	}
	f.request(http.MethodPatch, "/tasks/automations/"+plan.ID, map[string]bool{"memoryEnabled": true}, http.StatusOK, nil)
	if got := f.automation(plan.ID); !got.EffectiveMemoryEnabled() {
		t.Fatalf("expected memoryEnabled=true after PATCH, got %+v", got.MemoryEnabled)
	}

	// Operator CLI: lever memory read/append/replace --scope automation --automation <id>
	runCLI := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		handled, err := cli.Run(args, f.a.Store.Dir, &stdout, &stderr)
		if !handled || err != nil {
			t.Fatalf("cli %v failed: handled=%v err=%v (stderr=%s)", args, handled, err, stderr.String())
		}
		return stdout.String()
	}

	runCLI("memory", "append", "--scope", "automation", "--automation", plan.ID, "--text", "- Reported: Worktree landing")
	readJSON := runCLI("memory", "read", "--scope", "automation", "--automation", plan.ID)
	if !strings.Contains(readJSON, "Checkpoint rewind") || !strings.Contains(readJSON, "Worktree landing") {
		t.Fatalf("unexpected CLI read output: %s", readJSON)
	}
	runCLI("memory", "replace", "--scope", "automation", "--automation", plan.ID, "--old", "Worktree landing", "--new", "Worktree landing (approved)")
	var afterCLI model.AutomationMemory
	f.request(http.MethodGet, "/tasks/automations/"+plan.ID+"/memory", nil, http.StatusOK, &afterCLI)
	if !strings.Contains(afterCLI.Content, "Worktree landing (approved)") {
		t.Fatalf("expected CLI replace persisted: %+v", afterCLI)
	}

	// CLI create with --memory=false opts out cleanly.
	createdOut := runCLI(
		"automations", "create",
		"--name", "Stateless Loop",
		"--prompt", "Ping health",
		"--agent", agent.ID,
		"--time", "10:00",
		"--timezone", "UTC",
		"--memory=false",
	)
	var stateless model.Automation
	if err := json.Unmarshal([]byte(createdOut), &stateless); err != nil {
		t.Fatalf("decode created automation: %v (%s)", err, createdOut)
	}
	if stateless.EffectiveMemoryEnabled() {
		t.Fatalf("expected --memory=false honored, got %+v", stateless.MemoryEnabled)
	}

	// Codex import automatically enables and imports memory.md.
	codexDir := filepath.Join(t.TempDir(), "codex-autos")
	taskDir := filepath.Join(codexDir, "daily-ideas")
	if err := os.MkdirAll(taskDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tomlContent := `version = 1
id = "daily-ideas"
name = "Codex Ideas"
prompt = "Propose one improvement."
status = "ACTIVE"
rrule = "FREQ=DAILY;BYHOUR=9;BYMINUTE=0"
`
	if err := os.WriteFile(filepath.Join(taskDir, "automation.toml"), []byte(tomlContent), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(taskDir, "memory.md"), []byte("- Already rejected: X\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	importOut := runCLI(
		"automations", "import-codex",
		"--dir", codexDir,
		"--agent", agent.ID,
		"--timezone", "UTC",
	)
	var importRes struct {
		Items []struct {
			Action       string   `json:"action"`
			AutomationID string   `json:"automationId"`
			Warnings     []string `json:"warnings"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(importOut), &importRes); err != nil {
		t.Fatalf("decode import-codex: %v (%s)", err, importOut)
	}
	if len(importRes.Items) != 1 || importRes.Items[0].Action != "imported" || importRes.Items[0].AutomationID == "" {
		t.Fatalf("unexpected import-codex result: %+v", importRes)
	}
	importedPlan := f.automation(importRes.Items[0].AutomationID)
	if !importedPlan.EffectiveMemoryEnabled() {
		t.Fatalf("expected imported Codex automation with memory.md to enable memory")
	}
	var importedMem model.AutomationMemory
	f.request(http.MethodGet, "/tasks/automations/"+importedPlan.ID+"/memory", nil, http.StatusOK, &importedMem)
	if !strings.Contains(importedMem.Content, "- Already rejected: X") {
		t.Fatalf("expected Codex memory.md imported, got %+v", importedMem)
	}
}
