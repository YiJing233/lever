package remote

import (
	"bytes"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"

	"lever/internal/app"
	"lever/internal/model"
	p "lever/internal/remoteproto"
	"lever/internal/store"
)

func TestPeerSaveAgentSelection(t *testing.T) {
	a, err := app.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	agent := model.Agent{
		ID:   "agent-1",
		Name: "Coder",
		Profile: model.Profile{
			Provider:     "codex",
			Model:        "gpt-5.4",
			Effort:       "medium",
			Permission:   model.AgentPermissionReadOnly,
			Instructions: "secret instructions",
			Skills:       []string{"private-skill"},
			Scope: model.Scope{
				PrimaryRootID: "root-1",
				Roots:         []model.Root{{ID: "root-1", Path: t.TempDir()}},
			},
		},
	}
	if err := a.Store.Write(t.Context(), func(tx *sql.Tx) error {
		prov := model.Provider{ID: "codex", PluginID: "lever.codex", ContributionID: "codex", Type: "codex", Name: "Codex", Enabled: true}
		if _, err := tx.Exec("INSERT OR REPLACE INTO providers(id,data) VALUES(?,?)", prov.ID, store.JSON(prov)); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO agents(id,data) VALUES(?,?)", agent.ID, store.JSON(agent))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	q := &peerRequest{
		host:   &Host{App: a},
		policy: peerPolicy{level: p.AccessChat},
	}
	body := bytes.NewBufferString(`{"provider":"codex","model":"gpt-5.4","effort":"xhigh","speed":"fast","permission":"full_access"}`)
	req := httptest.NewRequest(http.MethodPut, "/peer/v1/agents/agent-1/selection", body)
	req.SetPathValue("id", "agent-1")
	w := httptest.NewRecorder()
	res, err := q.saveAgentSelection(w, req)
	if err != nil {
		t.Fatalf("saveAgentSelection failed: %v", err)
	}
	got, ok := res.(model.Agent)
	if !ok {
		t.Fatalf("unexpected response type %T", res)
	}
	if got.Profile.Provider != "codex" || got.Profile.Model != "gpt-5.4" || got.Profile.Effort != "xhigh" || got.Profile.Speed != "fast" || !got.Profile.Fast {
		t.Fatalf("selection not updated: %+v", got.Profile)
	}
	if got.Profile.Permission != model.AgentPermissionReadOnly {
		t.Fatalf("permission should not be altered: %q", got.Profile.Permission)
	}
	if got.Profile.Instructions != "" || len(got.Profile.Skills) != 0 || len(got.Profile.Scope.Roots) != 0 {
		t.Fatalf("non-admin/non-workspace profile fields were not redacted: %+v", got.Profile)
	}

	stored, err := store.Get[model.Agent](t.Context(), a.Store.DB, "SELECT data FROM agents WHERE id=?", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Profile.Effort != "xhigh" || stored.Profile.Speed != "fast" || stored.Profile.Instructions != "secret instructions" {
		t.Fatalf("stored agent profile mismatch: %+v", stored.Profile)
	}
}
