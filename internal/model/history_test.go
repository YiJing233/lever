package model

import "testing"

func TestDeferCompletedStepsPreservesQuestionTimeline(t *testing.T) {
	run := Run{
		ID:     "run-q",
		Status: "completed",
		Items: []Item{
			{ID: "tool-1", Kind: "tool", Title: "Read file", Text: "content", Status: "completed"},
			{ID: "text-1", Kind: "text", Text: "Before question", Status: "completed"},
			{ID: "req-1", Kind: "question", Status: "completed"},
			{ID: "tool-2", Kind: "tool", Title: "Run test", Text: "ok", Status: "completed"},
			{ID: "text-2", Kind: "text", Text: "After question", Status: "completed"},
		},
	}
	run.DeferCompletedSteps()
	if run.StepCount != 0 || len(run.Items) != 5 {
		t.Fatalf("expected completed run with question anchor to keep full timeline, got len=%d stepCount=%d", len(run.Items), run.StepCount)
	}
	if run.Items[2].Kind != "question" || run.Items[2].ID != "req-1" {
		t.Fatalf("expected question item preserved at index 2, got %+v", run.Items[2])
	}
}

func TestDeferCompletedStepsCollapsesOrdinaryRun(t *testing.T) {
	run := Run{
		ID:     "run-plain",
		Status: "completed",
		Items: []Item{
			{ID: "tool-1", Kind: "tool", Title: "Read file", Text: "content", Status: "completed"},
			{ID: "text-1", Kind: "text", Text: "Final answer", Status: "completed"},
		},
	}
	run.DeferCompletedSteps()
	if run.StepCount != 1 || len(run.Items) != 1 || run.Items[0].ID != "text-1" {
		t.Fatalf("expected plain completed run to defer tool steps, got items=%+v stepCount=%d", run.Items, run.StepCount)
	}
}
