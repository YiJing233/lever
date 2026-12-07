package app

import "testing"

func TestAttachmentAudioMediaTypes(t *testing.T) {
	for _, tc := range []struct{ name, data, want string }{
		{"voice.wav", "RIFF\x00\x00\x00\x00WAVEfmt ", "audio/wav"},
		{"voice.ogg", "OggS\x00\x02\x00OpusHead", "audio/ogg"},
		{"film.ogv", "OggS\x00\x02\x00theora", "video/ogg"},
		{"voice.flac", "fLaC\x00\x00\x00\x22", "audio/flac"},
		{"voice.m4a", "\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00isommp42", "audio/mp4"},
		{"film.mp4", "\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp42", "video/mp4"},
		{"voice.aac", "\xff\xf1\x50\x80\x00\x1f\xfc", "audio/aac"},
		{"voice.mp3", "\xff\xfb\x90\x00", "audio/mpeg"},
		{"not-audio.mp3", "plain text", "text/plain; charset=utf-8"},
	} {
		if got := attachmentMediaType(tc.name, []byte(tc.data)); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestAttachmentVideoMediaTypes(t *testing.T) {
	binaryBlob := "\x00\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0a\x0b\x0c\x0d\x0e\x0f"
	for _, tc := range []struct {
		name, data, want string
		video, inline    bool
	}{
		{"clip.mp4", "\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp42", "video/mp4", true, true},
		{"clip.m4v", binaryBlob, "video/mp4", true, true},
		{"clip.mov", binaryBlob, "video/quicktime", true, true},
		{"clip.webm", "\x1a\x45\xdf\xa3" + binaryBlob, "video/webm", true, true},
		{"clip.mkv", binaryBlob, "video/x-matroska", true, false},
		{"clip.avi", "RIFF\x00\x00\x00\x00AVI LIST", "video/x-msvideo", true, false},
		{"clip.ogv", "OggS\x00\x02\x00theora", "video/ogg", true, true},
		{"audio.weba", "\x1a\x45\xdf\xa3" + binaryBlob, "audio/webm", false, false},
		{"app.ts", "export const x: number = 1;\n", "text/plain; charset=utf-8", false, false},
		{"mod.mts", binaryBlob, "application/octet-stream", false, false},
		{"mod.cts", binaryBlob, "application/octet-stream", false, false},
		{"fake.mp4", "just plain text", "text/plain; charset=utf-8", false, false},
	} {
		got := attachmentMediaType(tc.name, []byte(tc.data))
		if got != tc.want {
			t.Errorf("%s: mediaType got %q, want %q", tc.name, got, tc.want)
		}
		if IsVideoMediaType(got) != tc.video {
			t.Errorf("%s (%s): IsVideoMediaType got %v, want %v", tc.name, got, IsVideoMediaType(got), tc.video)
		}
		if IsInlineVideoMediaType(got) != tc.inline {
			t.Errorf("%s (%s): IsInlineVideoMediaType got %v, want %v", tc.name, got, IsInlineVideoMediaType(got), tc.inline)
		}
	}
	if IsVideoMediaType("video/mp2t") || IsVideoMediaType("video/vnd.dlna.mpeg-tts") || IsVideoMediaType("video/*") {
		t.Fatal("MPEG-TS and wildcard video MIME types must not be classified as video")
	}
}
