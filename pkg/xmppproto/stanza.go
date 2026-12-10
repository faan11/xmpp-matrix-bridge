// Package xmppproto holds the XML structures for the XMPP stanzas and XEP
// payloads the bridge reads and writes.
//
// JID attributes are kept as plain strings: an empty JID must be omitted when
// marshaling, and a malformed JID from a remote client must not make the
// whole stanza fail to decode. Use jid.Parse where a JID is needed.
package xmppproto

import (
	"encoding/xml"
	"strings"
)

const (
	NSClient      = "jabber:client"
	NSSID         = "urn:xmpp:sid:0"                        // XEP-0359
	NSDelay       = "urn:xmpp:delay"                        // XEP-0203
	NSCarbons     = "urn:xmpp:carbons:2"                    // XEP-0280
	NSForward     = "urn:xmpp:forward:0"                    // XEP-0297
	NSReceipts    = "urn:xmpp:receipts"                     // XEP-0184
	NSChatStates  = "http://jabber.org/protocol/chatstates" // XEP-0085
	NSChatMarkers = "urn:xmpp:chat-markers:0"               // XEP-0333
	NSCorrect     = "urn:xmpp:message-correct:0"            // XEP-0308
	NSReactions   = "urn:xmpp:reactions:0"                  // XEP-0444
	NSRetract     = "urn:xmpp:message-retract:1"            // XEP-0424
	NSReply       = "urn:xmpp:reply:0"                      // XEP-0461
	NSFallback    = "urn:xmpp:fallback:0"                   // XEP-0428
	NSOOB         = "jabber:x:oob"                          // XEP-0066
	NSHints       = "urn:xmpp:hints"                        // XEP-0334
	NSStyling     = "urn:xmpp:styling:0"                    // XEP-0393
	NSMUC         = "http://jabber.org/protocol/muc"
	NSMUCUser     = "http://jabber.org/protocol/muc#user" // XEP-0045
	NSMAM         = "urn:xmpp:mam:2"                      // XEP-0313
	NSNick        = "http://jabber.org/protocol/nick"     // XEP-0172
	NSVCardUpdate = "vcard-temp:x:update"                 // XEP-0153
	NSVCard       = "vcard-temp"                          // XEP-0054
	NSPing        = "urn:xmpp:ping"                       // XEP-0199
	NSDiscoInfo   = "http://jabber.org/protocol/disco#info"
	NSDiscoItems  = "http://jabber.org/protocol/disco#items"
	NSCaps        = "http://jabber.org/protocol/caps" // XEP-0115
	NSRoster      = "jabber:iq:roster"
	NSVersion     = "jabber:iq:version"
	NSStanzas     = "urn:ietf:params:xml:ns:xmpp-stanzas"
)

// Empty is an element with no content, used for flags such as <markable/>.
type Empty struct{}

// Message is a <message/> stanza with the payloads the bridge understands.
type Message struct {
	XMLName xml.Name `xml:"message"`
	ID      string   `xml:"id,attr,omitempty"`
	From    string   `xml:"from,attr,omitempty"`
	To      string   `xml:"to,attr,omitempty"`
	Type    string   `xml:"type,attr,omitempty"`

	Bodies  []Body       `xml:"body"`
	Subject *string      `xml:"subject"`
	Thread  string       `xml:"thread,omitempty"`
	Error   *StanzaError `xml:"error"`

	StanzaIDs []StanzaID `xml:"urn:xmpp:sid:0 stanza-id"`
	OriginID  *OriginID  `xml:"urn:xmpp:sid:0 origin-id"`
	Delay     *Delay     `xml:"urn:xmpp:delay delay"`

	CarbonReceived *Carbon    `xml:"urn:xmpp:carbons:2 received"`
	CarbonSent     *Carbon    `xml:"urn:xmpp:carbons:2 sent"`
	CarbonPrivate  *Empty     `xml:"urn:xmpp:carbons:2 private"`
	MAMResult      *MAMResult `xml:"urn:xmpp:mam:2 result"`

	ReceiptRequest  *Empty  `xml:"urn:xmpp:receipts request"`
	ReceiptReceived *MsgRef `xml:"urn:xmpp:receipts received"`

	ChatActive    *Empty `xml:"http://jabber.org/protocol/chatstates active"`
	ChatComposing *Empty `xml:"http://jabber.org/protocol/chatstates composing"`
	ChatPaused    *Empty `xml:"http://jabber.org/protocol/chatstates paused"`
	ChatInactive  *Empty `xml:"http://jabber.org/protocol/chatstates inactive"`
	ChatGone      *Empty `xml:"http://jabber.org/protocol/chatstates gone"`

	Markable         *Empty  `xml:"urn:xmpp:chat-markers:0 markable"`
	MarkerReceived   *MsgRef `xml:"urn:xmpp:chat-markers:0 received"`
	MarkerDisplayed  *MsgRef `xml:"urn:xmpp:chat-markers:0 displayed"`
	MarkerAcknowledg *MsgRef `xml:"urn:xmpp:chat-markers:0 acknowledged"`

	Replace   *MsgRef    `xml:"urn:xmpp:message-correct:0 replace"`
	Reactions *Reactions `xml:"urn:xmpp:reactions:0 reactions"`
	Retract   *Retract   `xml:"urn:xmpp:message-retract:1 retract"`
	Reply     *Reply     `xml:"urn:xmpp:reply:0 reply"`
	Fallbacks []Fallback `xml:"urn:xmpp:fallback:0 fallback"`
	OOB       []OOB      `xml:"jabber:x:oob x"`
	Store     *Empty     `xml:"urn:xmpp:hints store"`
	NoStore   *Empty     `xml:"urn:xmpp:hints no-store"`
	MUCUser   *MUCUserX  `xml:"http://jabber.org/protocol/muc#user x"`
	Nick      *string    `xml:"http://jabber.org/protocol/nick nick"`
	Unstyled  *Empty     `xml:"urn:xmpp:styling:0 unstyled"`

	OMEMO      *OMEMOEncrypted `xml:"eu.siacs.conversations.axolotl encrypted"`
	Encryption *EME            `xml:"urn:xmpp:eme:0 encryption"`
	Event      *PubSubEvent    `xml:"http://jabber.org/protocol/pubsub#event event"`

	// Fields set by the bridge, not part of the XML:
	// Undecryptable marks an OMEMO message whose body only explains why it
	// couldn't be decrypted; FromArchive marks a message fetched from the
	// server archive (XEP-0313), with its archive ID.
	Undecryptable bool   `xml:"-"`
	FromArchive   bool   `xml:"-"`
	ArchiveID     string `xml:"-"`
}

// Body is a <body/> element. Messages may carry one per language.
type Body struct {
	Lang string `xml:"http://www.w3.org/XML/1998/namespace lang,attr,omitempty"`
	Text string `xml:",chardata"`
}

// MsgRef is any element that only points to a message ID, such as
// <received id=”/>, <displayed id=”/> or <replace id=”/>.
type MsgRef struct {
	ID string `xml:"id,attr"`
}

type StanzaID struct {
	ID string `xml:"id,attr"`
	By string `xml:"by,attr"`
}

type OriginID struct {
	ID string `xml:"id,attr"`
}

type Delay struct {
	From  string `xml:"from,attr,omitempty"`
	Stamp string `xml:"stamp,attr"`
}

type Forwarded struct {
	Delay   *Delay   `xml:"urn:xmpp:delay delay"`
	Message *Message `xml:"message"`
}

// Carbon is the <received/> or <sent/> wrapper of XEP-0280.
type Carbon struct {
	Forwarded Forwarded `xml:"urn:xmpp:forward:0 forwarded"`
}

type MAMResult struct {
	QueryID   string    `xml:"queryid,attr"`
	ID        string    `xml:"id,attr"`
	Forwarded Forwarded `xml:"urn:xmpp:forward:0 forwarded"`
}

// Reactions is the full set of reactions the sender has on one message (XEP-0444).
type Reactions struct {
	ID        string   `xml:"id,attr"`
	Reactions []string `xml:"reaction"`
}

type Retract struct {
	ID string `xml:"id,attr"`
}

type Reply struct {
	To string `xml:"to,attr,omitempty"`
	ID string `xml:"id,attr"`
}

// Fallback marks text in the body that only exists for clients without
// support for the namespace in For (XEP-0428).
type Fallback struct {
	For    string         `xml:"for,attr"`
	Bodies []FallbackBody `xml:"body"`
}

type FallbackBody struct {
	Start *int `xml:"start,attr"`
	End   *int `xml:"end,attr"`
}

type OOB struct {
	URL  string `xml:"url"`
	Desc string `xml:"desc,omitempty"`
}

type MUCUserX struct {
	Items    []MUCItem   `xml:"item"`
	Statuses []MUCStatus `xml:"status"`
	Invite   *MUCInvite  `xml:"invite"`
}

type MUCItem struct {
	Affiliation string `xml:"affiliation,attr,omitempty"`
	Role        string `xml:"role,attr,omitempty"`
	JID         string `xml:"jid,attr,omitempty"`
	Nick        string `xml:"nick,attr,omitempty"`
}

type MUCStatus struct {
	Code int `xml:"code,attr"`
}

type MUCInvite struct {
	From   string `xml:"from,attr,omitempty"`
	To     string `xml:"to,attr,omitempty"`
	Reason string `xml:"reason,omitempty"`
}

type StanzaError struct {
	Type      string     `xml:"type,attr"`
	Text      string     `xml:"urn:ietf:params:xml:ns:xmpp-stanzas text"`
	Condition []xml.Name `xml:",any"`
}

func (e *StanzaError) Error() string {
	cond := "unknown"
	for _, c := range e.Condition {
		if c.Local != "text" {
			cond = c.Local
			break
		}
	}
	if e.Text != "" {
		return cond + ": " + e.Text
	}
	return cond
}

// UnmarshalXML keeps only the names of child elements, so that the
// condition element (e.g. <item-not-found/>) is known without a field per condition.
func (e *StanzaError) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for _, attr := range start.Attr {
		if attr.Name.Local == "type" {
			e.Type = attr.Value
		}
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "text" {
				var text string
				if err = d.DecodeElement(&text, &t); err != nil {
					return err
				}
				e.Text = text
			} else {
				e.Condition = append(e.Condition, t.Name)
				if err = d.Skip(); err != nil {
					return err
				}
			}
		case xml.EndElement:
			return nil
		}
	}
}

// Text returns the body without a language tag, or the first body if all are tagged.
func (m *Message) Text() string {
	if len(m.Bodies) == 0 {
		return ""
	}
	for _, b := range m.Bodies {
		if b.Lang == "" {
			return b.Text
		}
	}
	return m.Bodies[0].Text
}

// HasBody reports whether the message has a <body/> element at all.
func (m *Message) HasBody() bool {
	return len(m.Bodies) > 0
}

// StanzaIDBy returns the XEP-0359 stanza ID assigned by the given entity
// (the user's own bare JID for 1:1 chats, the room JID for group chats).
func (m *Message) StanzaIDBy(by string) string {
	for _, sid := range m.StanzaIDs {
		if strings.EqualFold(sid.By, by) {
			return sid.ID
		}
	}
	return ""
}

// ClientID returns the ID the sending client gave the message: the origin-id
// if present, the id attribute otherwise.
func (m *Message) ClientID() string {
	if m.OriginID != nil && m.OriginID.ID != "" {
		return m.OriginID.ID
	}
	return m.ID
}

// ChatState returns the XEP-0085 chat state in the message, or "" if none.
func (m *Message) ChatState() string {
	switch {
	case m.ChatComposing != nil:
		return "composing"
	case m.ChatPaused != nil:
		return "paused"
	case m.ChatActive != nil:
		return "active"
	case m.ChatInactive != nil:
		return "inactive"
	case m.ChatGone != nil:
		return "gone"
	}
	return ""
}

// TextWithoutFallback returns the body with the ranges marked as fallback for
// the given namespace removed (e.g. the quoted text of a reply).
func (m *Message) TextWithoutFallback(ns string) string {
	text := m.Text()
	runes := []rune(text)
	type span struct{ start, end int }
	var cut []span
	for _, fb := range m.Fallbacks {
		if fb.For != ns {
			continue
		}
		if len(fb.Bodies) == 0 {
			// The whole body is a fallback.
			return ""
		}
		for _, b := range fb.Bodies {
			if b.Start == nil || b.End == nil {
				return ""
			}
			start, end := *b.Start, *b.End
			if start < 0 || end > len(runes) || start > end {
				continue
			}
			cut = append(cut, span{start, end})
		}
	}
	if len(cut) == 0 {
		return text
	}
	var out []rune
	for i, r := range runes {
		inside := false
		for _, c := range cut {
			if i >= c.start && i < c.end {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, r)
		}
	}
	return string(out)
}

// Presence is a <presence/> stanza.
type Presence struct {
	XMLName xml.Name `xml:"presence"`
	ID      string   `xml:"id,attr,omitempty"`
	From    string   `xml:"from,attr,omitempty"`
	To      string   `xml:"to,attr,omitempty"`
	Type    string   `xml:"type,attr,omitempty"`

	Show     string       `xml:"show,omitempty"`
	Status   string       `xml:"status,omitempty"`
	Priority *int         `xml:"priority"`
	Error    *StanzaError `xml:"error"`

	Caps        *Caps        `xml:"http://jabber.org/protocol/caps c"`
	Nick        *string      `xml:"http://jabber.org/protocol/nick nick"`
	VCardUpdate *VCardUpdate `xml:"vcard-temp:x:update x"`
	MUC         *MUCJoin     `xml:"http://jabber.org/protocol/muc x"`
	MUCUser     *MUCUserX    `xml:"http://jabber.org/protocol/muc#user x"`
}

type Caps struct {
	Hash string `xml:"hash,attr"`
	Node string `xml:"node,attr"`
	Ver  string `xml:"ver,attr"`
}

// VCardUpdate carries the SHA-1 of the contact's vCard photo (XEP-0153).
// A nil Photo means the client doesn't know the photo yet; an empty one means no photo.
type VCardUpdate struct {
	Photo *string `xml:"photo"`
}

type MUCJoin struct {
	Password string      `xml:"password,omitempty"`
	History  *MUCHistory `xml:"history"`
}

type MUCHistory struct {
	MaxStanzas *int   `xml:"maxstanzas,attr"`
	Since      string `xml:"since,attr,omitempty"`
}
