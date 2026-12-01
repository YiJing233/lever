package model

import "strings"

func (item Item) StreamsText() bool {
	return item.ID != "" && item.Status == "running" && (item.Kind == "text" || item.Kind == "reasoning" || item.Kind == "tool")
}

type TextProgress struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Base   string `json:"base"`
	Append string `json:"append"`
}

func (p TextProgress) Extends(item Item) bool {
	if item.Status != "running" || item.ID != p.ID || item.Kind != p.Kind {
		return false
	}
	tail, ok := strings.CutPrefix(item.Text, p.Base)
	return ok && len(tail) < len(p.Append) && strings.HasPrefix(p.Append, tail)
}
