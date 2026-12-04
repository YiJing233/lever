package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"lever/internal/model"
)

func afterPosition(r *http.Request) int64 {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	return after
}

func deferHistoryToolOutput(runs []model.Run) {
	for i := range runs {
		deferRunToolOutput(&runs[i])
	}
}

func deferHistorySteps(runs []model.Run) {
	for i := range runs {
		runs[i].DeferCompletedSteps()
	}
}

func applyLazyHistory(runs []model.Run, topicPreviews map[string][]model.Run, lazyTools, lazySteps bool) {
	if lazyTools {
		deferHistoryToolOutput(runs)
		for k, preview := range topicPreviews {
			deferHistoryToolOutput(preview)
			topicPreviews[k] = preview
		}
	}
	if lazySteps {
		deferHistorySteps(runs)
		for k, preview := range topicPreviews {
			deferHistorySteps(preview)
			topicPreviews[k] = preview
		}
	}
}

// Only the response copy is compacted. Output of a running tool and small
// tool results stay inline, and clients that request the full run see its
// original items. Finished tools in an active run are compacted too: their
// output no longer changes, and resending it with every streamed update
// dominates the live payload.
func deferRunToolOutput(run *model.Run) {
	terminal := false
	switch run.Status {
	case "completed", "failed", "interrupted":
		terminal = true
	}
	toolIDs := make(map[string]bool)
	for _, item := range run.Items {
		// Historical citation markers resolve against the original tool output.
		if item.Kind == "text" && len(item.Citations) == 0 && strings.ContainsRune(item.Text, '\ue200') {
			return
		}
		if item.Kind == "tool" && item.ID != "" {
			// A detail URL must identify exactly one tool in this run.
			if toolIDs[item.ID] {
				return
			}
			toolIDs[item.ID] = true
		}
	}
	const inlineToolBytes = 1024
	cloned := false
	for i := range run.Items {
		if run.Items[i].Kind == "tool" && run.Items[i].ID != "" && len(run.Items[i].Text) > inlineToolBytes && (terminal || run.Items[i].Status != "running") {
			if !cloned {
				run.Items = slices.Clone(run.Items)
				cloned = true
			}
			run.Items[i].DetailIDs = []string{run.Items[i].ID}
			run.Items[i].Text = ""
		}
	}
}
