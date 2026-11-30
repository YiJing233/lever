package store

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"lever/internal/model"
)

func TestToolExtractionRepairsOnlyStaleRows(t *testing.T) {
	db := activityStore(t)
	ctx := t.Context()
	body := strings.Repeat("x", InlineToolBytes+1)
	run := model.Run{ID: "repair", AgentID: "agent", ChatID: "chat", SessionID: "main", Status: "completed",
		Items: []model.Item{{ID: "keep", Kind: "tool", Text: body}, {ID: "short", Kind: "tool", Text: "ok"}}}
	if err := db.Write(ctx, func(tx *sql.Tx) error {
		if err := InsertRun(tx, &run, run.ID, run.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO run_tool_outputs(run_id,item_id,text) VALUES(?1,'short','obsolete'),(?1,'gone','obsolete')`, run.ID); err != nil {
			return err
		}
		_, err := tx.Exec("UPDATE settings SET value='1' WHERE key=?", toolOutputsExtractedFlag)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if text, err := db.LookupRunToolOutput(ctx, run.ID, "short"); err != nil || text != "ok" {
		t.Fatal("inline item must win even before repair", err)
	}
	if _, err := db.LookupRunToolOutput(ctx, run.ID, "gone"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("removed item still resolves", err)
	}
	if err := db.extractToolOutputs(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.DB.QueryRow("SELECT count(*) FROM run_tool_outputs WHERE run_id=?", run.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("repair left %d rows: %v", count, err)
	}
	if text, err := db.LookupRunToolOutput(ctx, run.ID, "keep"); err != nil || text != body {
		t.Fatal("repair removed referenced output", err)
	}
}
