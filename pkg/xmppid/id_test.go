package xmppid

import (
	"testing"

	"mellium.im/xmpp/jid"
)

func TestMessageIDRoundTrip(t *testing.T) {
	chat := jid.MustParse("Bob@Example.net/phone")
	id := MakeMessageID(chat, "abc/def")
	if id != "bob@example.net/abc/def" {
		t.Fatalf("MakeMessageID = %q", id)
	}
	gotChat, gotID, err := ParseMessageID(id)
	if err != nil || gotChat.String() != "bob@example.net" || gotID != "abc/def" {
		t.Fatalf("ParseMessageID = %v, %q, %v", gotChat, gotID, err)
	}
	if _, _, err = ParseMessageID("no-separator"); err == nil {
		t.Error("expected error for ID without chat")
	}
}

func TestParseBareJID(t *testing.T) {
	for in, want := range map[string]string{
		"Alice@Example.org":              "alice@example.org",
		"xmpp:alice@example.org?message": "alice@example.org",
		"alice@example.org/res":          "alice@example.org",
	} {
		got, err := ParseBareJID(in)
		if err != nil || got.String() != want {
			t.Errorf("ParseBareJID(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseBareJID("example.org"); err == nil {
		t.Error("expected error for JID without localpart")
	}
}
