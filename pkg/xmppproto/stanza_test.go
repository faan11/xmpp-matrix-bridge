package xmppproto

import (
	"encoding/xml"
	"strings"
	"testing"
)

func decode[T any](t *testing.T, data string) *T {
	t.Helper()
	var v T
	if err := xml.Unmarshal([]byte(data), &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return &v
}

func TestDecodeSentCarbonWithReply(t *testing.T) {
	msg := decode[Message](t, `<message xmlns="jabber:client" from="alice@example.org" to="alice@example.org/bridge" type="chat">
  <sent xmlns="urn:xmpp:carbons:2">
    <forwarded xmlns="urn:xmpp:forward:0">
      <delay xmlns="urn:xmpp:delay" stamp="2026-12-10T10:00:00Z"/>
      <message xmlns="jabber:client" from="alice@example.org/phone" to="bob@example.net" type="chat" id="abc">
        <body>&gt; quoted
hello</body>
        <origin-id xmlns="urn:xmpp:sid:0" id="origin-1"/>
        <stanza-id xmlns="urn:xmpp:sid:0" id="archive-1" by="alice@example.org"/>
        <reply xmlns="urn:xmpp:reply:0" to="bob@example.net" id="orig"/>
        <fallback xmlns="urn:xmpp:fallback:0" for="urn:xmpp:reply:0"><body start="0" end="9"/></fallback>
        <markable xmlns="urn:xmpp:chat-markers:0"/>
        <active xmlns="http://jabber.org/protocol/chatstates"/>
      </message>
    </forwarded>
  </sent>
</message>`)
	if msg.CarbonSent == nil || msg.CarbonReceived != nil {
		t.Fatal("expected a sent carbon")
	}
	inner := msg.CarbonSent.Forwarded.Message
	if inner == nil {
		t.Fatal("missing forwarded message")
	}
	if got := inner.ClientID(); got != "origin-1" {
		t.Errorf("ClientID = %q", got)
	}
	if got := inner.StanzaIDBy("alice@example.org"); got != "archive-1" {
		t.Errorf("StanzaIDBy = %q", got)
	}
	if inner.Reply == nil || inner.Reply.ID != "orig" {
		t.Errorf("Reply = %+v", inner.Reply)
	}
	if got := inner.TextWithoutFallback(NSReply); got != "hello" {
		t.Errorf("TextWithoutFallback = %q", got)
	}
	if inner.ChatState() != "active" || inner.Markable == nil {
		t.Error("chat state or markable not decoded")
	}
	if msg.CarbonSent.Forwarded.Delay == nil || msg.CarbonSent.Forwarded.Delay.Stamp != "2026-12-10T10:00:00Z" {
		t.Error("forwarded delay not decoded")
	}
}

func TestDecodeReactionsAndError(t *testing.T) {
	msg := decode[Message](t, `<message xmlns="jabber:client" from="bob@example.net/pc" type="chat" id="r1">
  <reactions xmlns="urn:xmpp:reactions:0" id="m1"><reaction>👍</reaction><reaction>🎉</reaction></reactions>
  <store xmlns="urn:xmpp:hints"/>
</message>`)
	if msg.Reactions == nil || msg.Reactions.ID != "m1" || len(msg.Reactions.Reactions) != 2 {
		t.Fatalf("Reactions = %+v", msg.Reactions)
	}

	errMsg := decode[Message](t, `<message xmlns="jabber:client" type="error" id="x">
  <error type="cancel"><service-unavailable xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/><text xmlns="urn:ietf:params:xml:ns:xmpp-stanzas">nope</text></error>
</message>`)
	if errMsg.Error == nil || errMsg.Error.Error() != "service-unavailable: nope" {
		t.Fatalf("Error = %v", errMsg.Error)
	}
}

func TestMarshalOutgoingMessage(t *testing.T) {
	out := &Message{
		ID:       "id1",
		To:       "bob@example.net",
		Type:     "chat",
		Bodies:   []Body{{Text: "hi <there>"}},
		OriginID: &OriginID{ID: "id1"},
		Reply:    &Reply{To: "bob@example.net", ID: "m0"},
		Markable: &Empty{},
	}
	data, err := xml.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		`<message id="id1" to="bob@example.net" type="chat">`,
		`<body>hi &lt;there&gt;</body>`,
		`<origin-id xmlns="urn:xmpp:sid:0" id="id1"></origin-id>`,
		`<reply xmlns="urn:xmpp:reply:0" to="bob@example.net" id="m0"></reply>`,
		`<markable xmlns="urn:xmpp:chat-markers:0"></markable>`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	for _, unwanted := range []string{"from=", "<subject", "<thread", "<stanza-id", "<delay", "<error", "<reactions", "lang="} {
		if strings.Contains(s, unwanted) {
			t.Errorf("unexpected %s in %s", unwanted, s)
		}
	}
}

func TestMarshalIQ(t *testing.T) {
	data, err := xml.Marshal(&IQ{ID: "q", To: "example.org", Type: "result", Payload: &Version{Name: "bridge"}})
	if err != nil {
		t.Fatal(err)
	}
	want := `<iq id="q" to="example.org" type="result"><query xmlns="jabber:iq:version"><name>bridge</name></query></iq>`
	if string(data) != want {
		t.Errorf("got  %s\nwant %s", data, want)
	}
	data, err = xml.Marshal(&IQ{ID: "p", Type: "result"})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `<iq id="p" type="result"></iq>` {
		t.Errorf("empty result: %s", data)
	}
}

func TestCapsVer(t *testing.T) {
	// Example from XEP-0115 § 5.2.
	di := &DiscoInfo{
		Identities: []DiscoIdentity{{Category: "client", Type: "pc", Name: "Exodus 0.9.1"}},
		Features: []DiscoFeature{
			{Var: "http://jabber.org/protocol/caps"},
			{Var: "http://jabber.org/protocol/disco#info"},
			{Var: "http://jabber.org/protocol/disco#items"},
			{Var: "http://jabber.org/protocol/muc"},
		},
	}
	if got := di.CapsVer(); got != "QgayPKawpkPSDYmwT/WM94uAlu0=" {
		t.Errorf("CapsVer = %s", got)
	}
}
