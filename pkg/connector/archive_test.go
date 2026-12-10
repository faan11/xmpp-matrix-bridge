package connector

import (
	"context"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/event"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppproto"
)

func archived(id, from, msgID, body string) xmppclient.ArchivedMessage {
	return xmppclient.ArchivedMessage{ID: id, Message: &xmppproto.Message{
		ID: msgID, From: from, To: "alice@example.org", Type: "chat",
		Bodies: []xmppproto.Body{{Text: body}},
		Delay:  &xmppproto.Delay{Stamp: "2026-12-11T10:00:00Z"},
	}}
}

func TestBackfillMessages(t *testing.T) {
	c := &XMPPClient{
		JID:       jid.MustParse("alice@example.org"),
		UserLogin: &bridgev2.UserLogin{UserLogin: &database.UserLogin{ID: "alice@example.org"}},
	}
	bob := jid.MustParse("bob@example.net")
	page := []xmppclient.ArchivedMessage{
		archived("a1", "bob@example.net/pc", "m1", "first"),
		archived("a2", "alice@example.org/phone", "m2", "mine"),
		archived("a3", "bob@example.net/pc", "m3", "typo"),
		archived("a4", "bob@example.net/pc", "m4", "fixed"),
		archived("a5", "bob@example.net/pc", "m5", "oops"),
		archived("a6", "bob@example.net/pc", "m6", ""),
		archived("a7", "alice@example.org/phone", "m7", ""),
		archived("a8", "alice@example.org/phone", "m8", "can't edit bob's message"),
		archived("a9", "bob@example.net/pc", "m9", "[This message is OMEMO encrypted]"),
	}
	page[3].Message.Replace = &xmppproto.MsgRef{ID: "m3"}
	page[5].Message.Bodies, page[5].Message.Retract = nil, &xmppproto.Retract{ID: "m5"}
	page[6].Message.Bodies, page[6].Message.Reactions = nil, &xmppproto.Reactions{ID: "m1", Reactions: []string{"👍", "🎉"}}
	page[7].Message.Replace = &xmppproto.MsgRef{ID: "m1"}
	page[8].Message.OMEMO = &xmppproto.OMEMOEncrypted{}

	out := c.backfillMessages(context.Background(), bob, page, func(_ bridgev2.EventSender, msg *xmppproto.Message) *bridgev2.ConvertedMessage {
		return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Content: &event.MessageEventContent{Body: msg.Text()}}}}
	})
	var got []string
	for _, m := range out {
		got = append(got, string(m.ID)+"="+m.Parts[0].Content.Body)
	}
	want := []string{"bob@example.net/m1=first", "bob@example.net/m2=mine", "bob@example.net/m3=fixed"}
	if !slices.Equal(got, want) {
		t.Fatalf("backfill = %v, want %v", got, want)
	}
	if !out[1].Sender.IsFromMe || out[0].Sender.IsFromMe {
		t.Error("wrong senders")
	}
	if len(out[0].Reactions) != 2 || !out[0].Reactions[0].Sender.IsFromMe {
		t.Errorf("reactions on m1: %+v", out[0].Reactions)
	}
	if !out[0].Timestamp.Equal(time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("timestamp %v", out[0].Timestamp)
	}
}

func TestArchiveStateRecent(t *testing.T) {
	var a archiveState
	a.recent = make(map[string]struct{})
	for i := range archiveRecentIDs + 10 {
		a.note(string(rune('a'+i%26))+time.Duration(i).String(), time.Now())
	}
	if len(a.recent) != archiveRecentIDs || len(a.order) != archiveRecentIDs {
		t.Fatalf("recent IDs not bounded: %d %d", len(a.recent), len(a.order))
	}
	if a.seen("a0s") || !a.seen(a.order[len(a.order)-1]) || !a.dirty {
		t.Error("unexpected recent state")
	}
}
