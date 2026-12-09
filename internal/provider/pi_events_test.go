package provider

import (
	"testing"

	"lever/internal/model"
)

func TestPiTranscriptItemPhases(t *testing.T) {
	sink := newRecordingSink()
	tr := &piTranscript{
		sink:  sink,
		items: map[string]model.Item{},
	}
	frames := []object{
		{"type": "message_start", "message": object{"role": "assistant"}},
		{"type": "message_end", "message": object{
			"role":       "assistant",
			"stopReason": "toolUse",
			"content":    []any{object{"type": "text", "text": "Checking files..."}},
		}},
		{"type": "message_start", "message": object{"role": "assistant"}},
		{"type": "message_end", "message": object{
			"role":       "assistant",
			"stopReason": "stop",
			"content":    []any{object{"type": "text", "text": "Full checklist."}},
		}},
		{"type": "message_start", "message": object{"role": "assistant"}},
		{"type": "message_end", "message": object{
			"role":       "assistant",
			"stopReason": "aborted",
			"content":    []any{object{"type": "text", "text": "Partial text"}},
		}},
	}
	for _, frame := range frames {
		if err := tr.update(frame); err != nil {
			t.Fatalf("tr.update(%v) error = %v", frame["type"], err)
		}
	}
	if got := sink.byID["message-1-0"]; got.Phase != model.ItemPhaseCommentary {
		t.Fatalf("toolUse item phase = %q, want commentary (%+v)", got.Phase, got)
	}
	if got := sink.byID["message-2-0"]; got.Phase != model.ItemPhaseFinal {
		t.Fatalf("stop item phase = %q, want final (%+v)", got.Phase, got)
	}
	if got := sink.byID["message-3-0"]; got.Phase != "" {
		t.Fatalf("aborted item phase = %q, want empty (%+v)", got.Phase, got)
	}
}
