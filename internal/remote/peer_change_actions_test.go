package remote

import (
	"encoding/json"
	"net/http"
	"testing"

	"lever/internal/model"
	p "lever/internal/remoteproto"
)

func TestPeerChangeActionSettingsAndOverview(t *testing.T) {
	wsHost, wsActor, _ := setupPeerTestHost(t, p.AccessWorkspace)
	callPeer(t, wsHost, wsActor, http.MethodPut, "/peer/v1/settings/change-actions", model.ChangeActionSettings{
		Customized: true,
		Actions:    []model.ChangeAction{{ID: "a1", Label: "Ship", Prompt: "Ship it", Enabled: true}},
	}, http.StatusForbidden)

	var wsSettings model.ChangeActionSettings
	if err := json.Unmarshal(callPeer(t, wsHost, wsActor, http.MethodGet, "/peer/v1/settings/change-actions", nil, http.StatusOK), &wsSettings); err != nil {
		t.Fatal(err)
	}
	if wsSettings.Customized || len(wsSettings.Actions) != 0 {
		t.Fatalf("unexpected default peer change action settings: %+v", wsSettings)
	}

	h, actor, _ := setupPeerTestHost(t, p.AccessAdmin)
	var saved model.ChangeActionSettings
	if err := json.Unmarshal(callPeer(t, h, actor, http.MethodPut, "/peer/v1/settings/change-actions", model.ChangeActionSettings{
		Customized: true,
		Actions: []model.ChangeAction{
			{ID: "ppe", Label: "Deploy PPE", Prompt: "Deploy preview", Mode: model.ChangeActionModeSend, Enabled: true},
		},
	}, http.StatusOK), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Customized || len(saved.Actions) != 1 || saved.Actions[0].ID != "ppe" {
		t.Fatalf("unexpected saved peer change action settings: %+v", saved)
	}

	var overview p.NodeOverview
	if err := json.Unmarshal(callPeer(t, h, actor, http.MethodGet, "/peer/v1/overview", nil, http.StatusOK), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.ChangeActionSettings == nil || !overview.ChangeActionSettings.Customized || len(overview.ChangeActionSettings.Actions) != 1 {
		t.Fatalf("expected peer overview to include changeActionSettings, got %+v", overview.ChangeActionSettings)
	}
}
