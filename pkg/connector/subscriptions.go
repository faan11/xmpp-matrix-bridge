package connector

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2/commands"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

// Presence subscriptions (RFC 6121 §3): when someone adds the user to their
// contacts, they ask to see the user's presence. The bridge forwards the
// request to the management room, where the user accepts or denies it.
// Subscriptions also let contacts' clients follow the user's OMEMO devices.

func (c *XMPPClient) sendPresenceType(ctx context.Context, to jid.JID, typ string) error {
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	return conn.Send(ctx, &xmppproto.Presence{To: to.Bare().String(), Type: typ})
}

// handleSubscriptionRequest handles a "subscribe" presence from a contact.
// Servers deliver pending requests again at every login, so each request is
// only forwarded once.
func (c *XMPPClient) handleSubscriptionRequest(ctx context.Context, from jid.JID, pres *xmppproto.Presence) {
	log := zerolog.Ctx(ctx).With().Stringer("contact", from.Bare()).Logger()
	bare := from.Bare().String()
	item, inRoster := c.rosterItem(bare)
	switch {
	case inRoster && (item.Subscription == "from" || item.Subscription == "both"):
		// Already approved: the contact asked again, e.g. after losing state.
		if err := c.sendPresenceType(ctx, from, "subscribed"); err != nil {
			log.Warn().Err(err).Msg("Failed to confirm subscription")
		}
		return
	case inRoster && (item.Subscription == "to" || item.Ask == "subscribe"):
		// The user added the contact first, so the request is expected.
		log.Info().Msg("Accepting subscription request from a contact the user added")
		if err := c.sendPresenceType(ctx, from, "subscribed"); err != nil {
			log.Warn().Err(err).Msg("Failed to accept subscription")
		}
		return
	}
	nick := ""
	if pres.Nick != nil {
		nick = strings.TrimSpace(*pres.Nick)
	}
	c.subLock.Lock()
	_, notified := c.subRequests[bare]
	c.subRequests[bare] = nick
	c.subLock.Unlock()
	if notified {
		return
	}
	log.Info().Msg("Forwarding subscription request to the management room")
	name := format.EscapeMarkdown(bare)
	if nick != "" {
		name = format.EscapeMarkdown(nick) + " (" + name + ")"
	}
	c.sendManagementNotice(ctx, fmt.Sprintf(
		"📇 **%s** wants to add you to their XMPP contacts.\n\n"+
			"Send `accept %s` to accept and add them back, or `deny %s` to refuse.",
		name, bare, bare,
	))
}

func (c *XMPPClient) sendManagementNotice(ctx context.Context, text string) {
	log := zerolog.Ctx(ctx)
	roomID, err := c.UserLogin.User.GetManagementRoom(ctx)
	if err != nil {
		log.Err(err).Msg("Failed to get management room")
		return
	}
	content := format.RenderMarkdown(text, true, false)
	content.MsgType = event.MsgNotice
	_, err = c.Main.Bridge.Bot.SendMessage(ctx, roomID, event.EventMessage, &event.Content{Parsed: &content}, nil)
	if err != nil {
		log.Err(err).Msg("Failed to send notice to management room")
	}
}

func (c *XMPPClient) forgetSubscriptionRequest(bare string) {
	c.subLock.Lock()
	delete(c.subRequests, bare)
	c.subLock.Unlock()
}

func (c *XMPPClient) pendingSubscriptionRequests() []string {
	c.subLock.Lock()
	defer c.subLock.Unlock()
	var list []string
	for bare, nick := range c.subRequests {
		if nick != "" {
			bare += " (" + nick + ")"
		}
		list = append(list, bare)
	}
	slices.Sort(list)
	return list
}

// acceptSubscription lets the contact see the user's presence, and asks to
// see theirs if the user doesn't already, as clients do.
func (c *XMPPClient) acceptSubscription(ctx context.Context, contact jid.JID) error {
	if err := c.sendPresenceType(ctx, contact, "subscribed"); err != nil {
		return err
	}
	c.forgetSubscriptionRequest(contact.Bare().String())
	item, inRoster := c.rosterItem(contact.Bare().String())
	if inRoster && (item.Subscription == "to" || item.Subscription == "both" || item.Ask == "subscribe") {
		return nil
	}
	return c.sendPresenceType(ctx, contact, "subscribe")
}

func (c *XMPPClient) denySubscription(ctx context.Context, contact jid.JID) error {
	if err := c.sendPresenceType(ctx, contact, "unsubscribed"); err != nil {
		return err
	}
	c.forgetSubscriptionRequest(contact.Bare().String())
	return nil
}

func (xc *XMPPConnector) registerCommands() {
	proc, ok := xc.Bridge.Commands.(*commands.Processor)
	if !ok {
		return
	}
	proc.AddHandlers(cmdAccept, cmdDeny, cmdContactRequests)
}

var cmdAccept = &commands.FullHandler{
	Func:    subscriptionCommand(true),
	Name:    "accept",
	Aliases: []string{"accept-contact"},
	Help: commands.HelpMeta{
		Section:     commands.HelpSectionChats,
		Description: "Accept an XMPP contact request, and add the contact back.",
		Args:        "[_address_]",
	},
	RequiresLogin: true,
}

var cmdDeny = &commands.FullHandler{
	Func:    subscriptionCommand(false),
	Name:    "deny",
	Aliases: []string{"deny-contact"},
	Help: commands.HelpMeta{
		Section:     commands.HelpSectionChats,
		Description: "Refuse an XMPP contact request.",
		Args:        "[_address_]",
	},
	RequiresLogin: true,
}

var cmdContactRequests = &commands.FullHandler{
	Func: func(ce *commands.Event) {
		client, ok := ce.User.GetDefaultLogin().Client.(*XMPPClient)
		if !ok {
			return
		}
		pending := client.pendingSubscriptionRequests()
		if len(pending) == 0 {
			ce.Reply("No pending contact requests.")
			return
		}
		ce.Reply("Pending contact requests:\n\n* %s", strings.Join(pending, "\n* "))
	},
	Name: "contact-requests",
	Help: commands.HelpMeta{
		Section:     commands.HelpSectionChats,
		Description: "List pending XMPP contact requests.",
	},
	RequiresLogin: true,
}

// subscriptionCommand handles accept and deny. Without an address it acts on
// the only pending request.
func subscriptionCommand(accept bool) func(*commands.Event) {
	return func(ce *commands.Event) {
		client, ok := ce.User.GetDefaultLogin().Client.(*XMPPClient)
		if !ok {
			return
		}
		var target string
		if len(ce.Args) > 0 {
			target = ce.Args[0]
		} else {
			client.subLock.Lock()
			for bare := range client.subRequests {
				if target != "" {
					target = ""
					break
				}
				target = bare
			}
			client.subLock.Unlock()
			if target == "" {
				ce.Reply("Usage: `$cmdprefix %s <address>` (see `$cmdprefix contact-requests`)", ce.Command)
				return
			}
		}
		contact, err := xmppid.ParseBareJID(target)
		if err != nil {
			ce.Reply("Invalid XMPP address: %v", err)
			return
		}
		if accept {
			err = client.acceptSubscription(ce.Ctx, contact)
		} else {
			err = client.denySubscription(ce.Ctx, contact)
		}
		switch {
		case err != nil:
			ce.Reply("Failed: %v", err)
		case accept:
			ce.Reply("Accepted %s as a contact.", contact)
		default:
			ce.Reply("Refused the contact request from %s.", contact)
		}
	}
}
