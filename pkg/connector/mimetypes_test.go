package connector

import (
	"net/url"
	"testing"

	"maunium.net/go/mautrix/event"
)

func TestDetectMimeType(t *testing.T) {
	jpeg := []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")
	ogg := []byte("OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00")
	mp4 := []byte("\x00\x00\x00\x20ftypM4A \x00\x00\x00\x00M4A mp42isom\x00\x00")
	for _, tc := range []struct {
		name, declared string
		data           []byte
		want           string
		msgType        event.MessageType
	}{
		{"photo.jpg", "image/jpeg", jpeg, "image/jpeg", event.MsgImage},
		{"photo.jpg", "application/octet-stream", jpeg, "image/jpeg", event.MsgImage},
		{"download", "", jpeg, "image/jpeg", event.MsgImage},
		// Voice messages from Conversations, whatever the server declares.
		{"2026-12-11_voice.m4a", "", mp4, "audio/mp4", event.MsgAudio},
		{"voice.oga", "application/octet-stream", ogg, "audio/ogg", event.MsgAudio},
		{"voice.opus", "", ogg, "audio/ogg", event.MsgAudio},
		{"recording", "", ogg, "audio/ogg", event.MsgAudio},
		{"voice.ogg", "application/ogg", ogg, "audio/ogg", event.MsgAudio},
		{"clip.ogv", "application/ogg", ogg, "video/ogg", event.MsgVideo},
		{"clip.MP4", "", nil, "video/mp4", event.MsgVideo},
		{"clip.mov", "video/quicktime; charset=binary", nil, "video/quicktime", event.MsgVideo},
		{"doc.pdf", "", []byte("%PDF-1.7"), "application/pdf", event.MsgFile},
	} {
		got := detectMimeType(tc.name, tc.declared, tc.data)
		if got != tc.want {
			t.Errorf("detectMimeType(%q, %q) = %q, want %q", tc.name, tc.declared, got, tc.want)
		}
		if mt := msgTypeForMime(got); mt != tc.msgType {
			t.Errorf("%q: msgtype %q, want %q", tc.name, mt, tc.msgType)
		}
	}
}

func TestKnownMediaType(t *testing.T) {
	if got := knownMediaType("Voice.M4A"); got != "audio/mp4" {
		t.Errorf("knownMediaType(.M4A) = %q", got)
	}
	if got := knownMediaType("report.docx"); got != "" {
		t.Errorf("knownMediaType(.docx) = %q", got)
	}
}

func TestWithExtension(t *testing.T) {
	for _, tc := range []struct{ name, mimeType, want string }{
		{"Voice message", "audio/ogg", "Voice message.ogg"},
		{"Voice message", "audio/ogg; codecs=opus", "Voice message.ogg"},
		{"image.png", "image/png", "image.png"},
		{"photo.jpeg", "image/jpeg", "photo.jpeg"},
		{"Happy cat", "image/webp", "Happy cat.webp"},
		{"clip", "video/mp4", "clip.mp4"},
		{"", "image/jpeg", "file.jpg"},
		{"notes", "application/x-unknown-type", "notes"},
	} {
		if got := withExtension(tc.name, tc.mimeType); got != tc.want {
			t.Errorf("withExtension(%q, %q) = %q, want %q", tc.name, tc.mimeType, got, tc.want)
		}
	}
}

func TestFileNameFromURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://upload.example.org/abc/IMG%20001.jpg": "IMG 001.jpg",
		"https://upload.example.org/abc/":              "abc",
		"https://upload.example.org":                   "file",
	} {
		u, _ := url.Parse(raw)
		if got := fileNameFromURL(u); got != want {
			t.Errorf("fileNameFromURL(%q) = %q, want %q", raw, got, want)
		}
	}
}
