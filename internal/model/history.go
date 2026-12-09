package model

import "strings"

func (run *Run) DeferCompletedSteps() {
	if run.Status != "completed" || len(run.Items) < 2 {
		return
	}
	lastOrdinary := -1
	activitySteps := 0
	omitted := 0
	for i := range run.Items {
		item := &run.Items[i]
		if item.Kind == "user" || item.Kind == "question" {
			return
		}
		if item.Kind == "text" && len(item.Citations) == 0 && strings.ContainsRune(item.Text, '\ue200') {
			return
		}
		if item.Kind == "subagent" {
			continue
		}
		if (item.Kind == "reasoning" || item.Kind == "text") && strings.TrimSpace(item.Text) == "" {
			continue
		}
		lastOrdinary = i
		if item.Kind != "text" {
			activitySteps++
		}
	}
	if lastOrdinary < 0 || run.Items[lastOrdinary].Kind != "text" || activitySteps == 0 {
		return
	}
	kept := make([]Item, 0, 2)
	for i := range run.Items {
		item := run.Items[i]
		if item.Kind == "subagent" {
			kept = append(kept, item)
			continue
		}
		if (item.Kind == "reasoning" || item.Kind == "text") && strings.TrimSpace(item.Text) == "" {
			continue
		}
		if i == lastOrdinary || (item.Kind == "text" && (run.Continued || item.Phase == ItemPhaseFinal)) {
			kept = append(kept, item)
		} else {
			omitted++
		}
	}
	if omitted == 0 {
		return
	}
	run.Items = kept
	run.StepCount = omitted
}
