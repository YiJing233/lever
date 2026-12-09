package store

import (
	"testing"

	"lever/internal/model"
)

func TestPromptTitlePreservesSingleTildeAndStripsDoubleTilde(t *testing.T) {
	path := "/Library/Mobile Documents/iCloud~md~obsidian/Notes"
	if got := promptTitle(model.Run{Input: path}); got != path {
		t.Fatalf("promptTitle(path) = %q, want %q", got, path)
	}
	ranges := "预计 10~20 分钟或 30~40 分钟 ~~旧计划~~"
	want := "预计 10~20 分钟或 30~40 分钟 旧计划"
	if got := promptTitle(model.Run{Input: ranges}); got != want {
		t.Fatalf("promptTitle(ranges) = %q, want %q", got, want)
	}
}
