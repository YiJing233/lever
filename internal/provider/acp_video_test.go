package provider

import (
	"os"
	"path/filepath"
	"testing"

	"lever/internal/model"
)

func TestACPVideoAndLargeAttachmentBlocks(t *testing.T) {
	dir := t.TempDir()
	mp4Path := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(mp4Path, []byte("\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp42"), 0600); err != nil {
		t.Fatal(err)
	}
	movPath := filepath.Join(dir, "screen.mov")
	if err := os.WriteFile(movPath, []byte{0, 0, 0, 1}, 0600); err != nil {
		t.Fatal(err)
	}
	bigAudioPath := filepath.Join(dir, "podcast.mp3")
	if f, err := os.Create(bigAudioPath); err != nil {
		t.Fatal(err)
	} else {
		_ = f.Truncate(model.MaxSingleShotAttachmentBytes + 1)
		_ = f.Close()
	}
	bigBinPath := filepath.Join(dir, "archive.bin")
	if f, err := os.Create(bigBinPath); err != nil {
		t.Fatal(err)
	} else {
		_ = f.Truncate(maxEmbeddedACPFileBytes + 1)
		_ = f.Close()
	}
	tsPath := filepath.Join(dir, "index.ts")
	if err := os.WriteFile(tsPath, []byte("export const a = 1;\n"), 0600); err != nil {
		t.Fatal(err)
	}

	caps := model.ProviderCapabilities{
		Images:        true,
		Audio:         true,
		Files:         true,
		FileLinksOnly: false,
	}

	t.Run("antigravity keeps video path-only", func(t *testing.T) {
		in := Input{
			Provider: model.Provider{ID: "antigravity", Type: "antigravity"},
			Text:     "analyze this clip",
			Attachments: []Attachment{
				{Name: "clip.mp4", MediaType: "video/mp4", Path: mp4Path, Size: 24},
				{Name: "screen.mov", MediaType: "application/octet-stream", Path: movPath, Size: 4},
			},
		}
		blocks, err := acpPromptWithLeadingCommand(in, caps, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 1 || blocks[0].Text == nil {
			t.Fatalf("expected only text prompt block for antigravity video, got %d blocks: %+v", len(blocks), blocks)
		}
	})

	t.Run("generic ACP uses resource_link and never base64-inlines video or large files", func(t *testing.T) {
		in := Input{
			Provider: model.Provider{ID: "acp-demo", Type: "acp"},
			Text:     "inspect files",
			Attachments: []Attachment{
				{Name: "clip.mp4", MediaType: "video/mp4", Path: mp4Path, Size: 24},
				{Name: "podcast.mp3", MediaType: "audio/mpeg", Path: bigAudioPath, Size: model.MaxSingleShotAttachmentBytes + 1},
				{Name: "archive.bin", MediaType: "application/octet-stream", Path: bigBinPath, Size: maxEmbeddedACPFileBytes + 1},
			},
		}
		blocks, err := acpPromptWithLeadingCommand(in, caps, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(blocks) != 4 {
			t.Fatalf("expected 1 text + 3 resource_link blocks, got %d", len(blocks))
		}
		for i, b := range blocks[1:] {
			if b.ResourceLink == nil {
				t.Errorf("block %d expected ResourceLink, got %+v", i+1, b)
			}
			if b.Resource != nil || b.Audio != nil {
				t.Errorf("block %d must not inline blob or audio data", i+1)
			}
		}
	})

	t.Run("typescript .ts is not classified as video", func(t *testing.T) {
		if isACPVideoAttachment("index.ts", "video/mp2t") || isACPVideoAttachment("index.mts", "video/vnd.dlna.mpeg-tts") || isACPVideoAttachment("index.ts", "application/octet-stream") {
			t.Fatal("TypeScript file misclassified as video")
		}
		if !isACPVideoAttachment("clip.mov", "application/octet-stream") || !isACPVideoAttachment("clip.mkv", "") || !isACPVideoAttachment("clip.mp4", "video/mp4") {
			t.Fatal("expected video extension/MIME to be classified as video")
		}
	})
}
