// Package xmppid maps XMPP addresses and stanza IDs to bridgev2 network IDs.
//
//   - A user login is the account's bare JID: alice@example.org
//   - A ghost (remote user) is a contact's bare JID: bob@example.net
//   - A 1:1 portal is the contact's bare JID, with the login as receiver.
//   - A message is "<chat bare JID>/<ID>", where ID is the one the sender's
//     client gave it (origin-id or id attribute): that's what XEP-0308
//     corrections, XEP-0444 reactions, XEP-0424 retractions and XEP-0461
//     replies refer to in 1:1 chats. The chat prefix is needed because
//     bridgev2 keys messages by login, not by chat, and clients only make
//     IDs unique per conversation (some use counters). A bare JID can't
//     contain "/", so the first one separates the two parts.
package xmppid

import (
	"fmt"
	"strings"

	"go.mau.fi/util/variationselector"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"mellium.im/xmpp/jid"
)

func MakeUserLoginID(j jid.JID) networkid.UserLoginID {
	return networkid.UserLoginID(j.Bare().String())
}

func ParseUserLoginID(id networkid.UserLoginID) (jid.JID, error) {
	return parseBare(string(id))
}

func MakeUserID(j jid.JID) networkid.UserID {
	return networkid.UserID(j.Bare().String())
}

func ParseUserID(id networkid.UserID) (jid.JID, error) {
	return parseBare(string(id))
}

func MakePortalID(j jid.JID) networkid.PortalID {
	return networkid.PortalID(j.Bare().String())
}

func ParsePortalID(id networkid.PortalID) (jid.JID, error) {
	return parseBare(string(id))
}

// MakeDMPortalKey returns the key of the 1:1 chat between a login and a contact.
func MakeDMPortalKey(contact jid.JID, login networkid.UserLoginID) networkid.PortalKey {
	return networkid.PortalKey{ID: MakePortalID(contact), Receiver: login}
}

func MakeMessageID(chat jid.JID, id string) networkid.MessageID {
	return networkid.MessageID(chat.Bare().String() + "/" + id)
}

// ParseMessageID returns the XMPP ID of a message, as used in references to it.
func ParseMessageID(id networkid.MessageID) (chat jid.JID, xmppID string, err error) {
	chatStr, xmppID, ok := strings.Cut(string(id), "/")
	if !ok {
		return jid.JID{}, "", fmt.Errorf("invalid message ID %q", id)
	}
	chat, err = parseBare(chatStr)
	return chat, xmppID, err
}

// MakeEmojiID returns the reaction key: in XEP-0444 a sender has at most one
// reaction per distinct emoji on a message, so the emoji itself is the key,
// without variation selectors, which clients add or drop inconsistently.
func MakeEmojiID(emoji string) networkid.EmojiID {
	return networkid.EmojiID(variationselector.Remove(emoji))
}

func parseBare(s string) (jid.JID, error) {
	j, err := jid.Parse(s)
	if err != nil {
		return jid.JID{}, err
	}
	if j.Resourcepart() != "" {
		return jid.JID{}, fmt.Errorf("expected a bare JID, got %q", s)
	}
	return j, nil
}

// ParseBareJID parses user input such as "Bob@Example.net" or
// "xmpp:bob@example.net" into a normalized bare JID with a localpart.
func ParseBareJID(s string) (jid.JID, error) {
	if len(s) > 5 && s[:5] == "xmpp:" {
		s = s[5:]
		for i, r := range s {
			if r == '?' {
				s = s[:i]
				break
			}
		}
	}
	j, err := jid.Parse(s)
	if err != nil {
		return jid.JID{}, err
	}
	if j.Localpart() == "" {
		return jid.JID{}, fmt.Errorf("%q has no user part", s)
	}
	return j.Bare(), nil
}
