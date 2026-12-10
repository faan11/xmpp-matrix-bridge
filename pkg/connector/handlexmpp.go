package connector

import (
	"context"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/random"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/event"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/styling"
	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

// typingTimeout is how long a XEP-0085 "composing" state shows as typing in
// Matrix. XMPP clients send "paused" or "active" when the user stops.
const typingTimeout = 60 * time.Second

func (c *XMPPClient) handleMessage(ctx context.Context, msg *xmppproto.Message) {
	log := zerolog.Ctx(ctx).With().Str("xmpp_message_id", msg.ID).Str("from", msg.From).Logger()
	ctx = log.WithContext(ctx)

	if msg.Event != nil {
		// PEP notification (XEP-0163), such as a contact's new OMEMO device list.
		c.handlePubSubEvent(ctx, msg)
		return
	}
	if msg.CarbonSent != nil || msg.CarbonReceived != nil {
		// Carbons must come from our own account, or anyone could forge messages from us.
		from, err := jid.Parse(msg.From)
		if msg.From != "" && (err != nil || !from.Equal(c.JID)) {
			log.Warn().Msg("Ignoring carbon from another entity")
			return
		}
		carbon, sent := msg.CarbonReceived, false
		if msg.CarbonSent != nil {
			carbon, sent = msg.CarbonSent, true
		}
		inner := carbon.Forwarded.Message
		if inner == nil {
			return
		}
		if inner.Delay == nil {
			inner.Delay = carbon.Forwarded.Delay
		}
		c.handleChatMessage(ctx, inner, sent)
		return
	}
	if msg.MAMResult != nil {
		// Archive results are only requested by backfill, which isn't implemented yet.
		return
	}
	switch msg.Type {
	case "groupchat":
		// Group chats (XEP-0045) are not bridged yet.
		return
	case "error":
		log.Warn().Str("error", errString(msg.Error)).Msg("Received message error")
		return
	}
	c.handleChatMessage(ctx, msg, false)
}

func errString(err *xmppproto.StanzaError) string {
	if err == nil {
		return "unknown"
	}
	return err.Error()
}

// handleChatMessage bridges a 1:1 message. sentCarbon is true for messages the
// user sent from another XMPP client.
func (c *XMPPClient) handleChatMessage(ctx context.Context, msg *xmppproto.Message, sentCarbon bool) {
	log := zerolog.Ctx(ctx)
	if msg.Type == "groupchat" || msg.Type == "error" {
		return
	}
	if msg.MUCUser != nil {
		// Private messages from group chat occupants and room invites: not bridged yet.
		return
	}
	from, err := jid.Parse(msg.From)
	if err != nil || msg.From == "" {
		log.Debug().Msg("Ignoring message without valid sender")
		return
	}
	if msg.FromArchive {
		if c.skipArchived(msg, from) {
			return
		}
	} else if archiveID := msg.StanzaIDBy(c.JID.String()); archiveID != "" {
		c.archive.note(archiveID, messageTime(msg))
	}
	fromMe := sentCarbon || c.isSelf(from)
	contact := from.Bare()
	if fromMe {
		to, err := jid.Parse(msg.To)
		if err != nil || msg.To == "" {
			return
		}
		contact = to.Bare()
	}

	sender := bridgev2.EventSender{Sender: xmppid.MakeUserID(from)}
	if fromMe {
		sender = c.selfSender()
	}
	meta := simplevent.EventMeta{
		PortalKey: xmppid.MakeDMPortalKey(contact, c.UserLogin.ID),
		Sender:    sender,
		Timestamp: messageTime(msg),
		LogContext: func(lc zerolog.Context) zerolog.Context {
			return lc.Str("xmpp_message_id", msg.ID).Str("contact", contact.String()).Bool("from_me", fromMe)
		},
	}

	if msg.FromArchive && msg.Replace == nil && (msg.HasBody() || msg.OMEMO != nil) && c.alreadyBridged(ctx, c.messageID(msg, contact)) {
		// Bridged live before the last position was saved: don't decrypt OMEMO messages twice.
		return
	}
	if msg.OMEMO != nil && c.omemo != nil && !c.decryptIncoming(ctx, msg, from, fromMe) {
		return
	}

	if !msg.FromArchive {
		c.handleChatState(msg, meta, fromMe)
	}
	c.handleMarkers(msg, meta, contact)

	switch {
	case msg.Retract != nil:
		c.handleRetract(ctx, msg, meta, contact)
	case msg.Reactions != nil:
		c.handleReactions(msg, meta, contact)
	case msg.Replace != nil && msg.HasBody():
		c.handleCorrection(ctx, msg, meta, contact)
	case msg.HasBody():
		c.handleBody(msg, meta, contact)
		if !fromMe && !msg.FromArchive && msg.ReceiptRequest != nil && msg.ID != "" {
			c.sendDeliveryReceipt(ctx, from, msg.ID)
		}
	}
}

// messageTime returns the original send time of delayed (offline or
// forwarded) messages, and now otherwise.
func messageTime(msg *xmppproto.Message) time.Time {
	if msg.Delay != nil {
		if ts, err := time.Parse(time.RFC3339, msg.Delay.Stamp); err == nil {
			return ts
		}
	}
	return time.Now()
}

func (c *XMPPClient) handleChatState(msg *xmppproto.Message, meta simplevent.EventMeta, fromMe bool) {
	state := msg.ChatState()
	if state == "" || fromMe {
		return
	}
	timeout := time.Duration(0)
	if state == "composing" {
		timeout = typingTimeout
	}
	meta.Type = bridgev2.RemoteEventTyping
	meta.Timestamp = time.Time{}
	c.UserLogin.QueueRemoteEvent(&simplevent.Typing{
		EventMeta: meta,
		Timeout:   timeout,
		Type:      bridgev2.TypingTypeText,
	})
}

// handleMarkers bridges XEP-0333 "displayed" markers as read receipts and
// XEP-0184 receipts as delivery receipts. A displayed marker the user sent from
// another client marks the chat as read on Matrix too.
func (c *XMPPClient) handleMarkers(msg *xmppproto.Message, meta simplevent.EventMeta, chat jid.JID) {
	if msg.MarkerDisplayed != nil && msg.MarkerDisplayed.ID != "" {
		meta.Type = bridgev2.RemoteEventReadReceipt
		c.UserLogin.QueueRemoteEvent(&simplevent.Receipt{
			EventMeta:  meta,
			LastTarget: xmppid.MakeMessageID(chat, msg.MarkerDisplayed.ID),
		})
	}
	if msg.ReceiptReceived != nil && msg.ReceiptReceived.ID != "" && !meta.Sender.IsFromMe {
		meta.Type = bridgev2.RemoteEventDeliveryReceipt
		c.UserLogin.QueueRemoteEvent(&simplevent.Receipt{
			EventMeta: meta,
			Targets:   []networkid.MessageID{xmppid.MakeMessageID(chat, msg.ReceiptReceived.ID)},
		})
	}
}

// targetFromSameSender checks that a correction or retraction targets a
// message of its own sender, as XEP-0308 and XEP-0424 require.
func (c *XMPPClient) targetFromSameSender(ctx context.Context, target networkid.MessageID, sender bridgev2.EventSender) bool {
	existing, err := c.Main.Bridge.DB.Message.GetFirstPartByID(ctx, c.UserLogin.ID, target)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to get target message")
		return false
	} else if existing == nil {
		zerolog.Ctx(ctx).Debug().Str("target_id", string(target)).Msg("Target message not found")
		return false
	}
	return existing.SenderID == sender.Sender
}

func (c *XMPPClient) handleRetract(ctx context.Context, msg *xmppproto.Message, meta simplevent.EventMeta, chat jid.JID) {
	target := xmppid.MakeMessageID(chat, msg.Retract.ID)
	if !c.targetFromSameSender(ctx, target, meta.Sender) {
		zerolog.Ctx(ctx).Warn().Str("target_id", msg.Retract.ID).Msg("Ignoring retraction of unknown message or another sender's message")
		return
	}
	meta.Type = bridgev2.RemoteEventMessageRemove
	c.UserLogin.QueueRemoteEvent(&simplevent.MessageRemove{
		EventMeta:     meta,
		TargetMessage: target,
	})
}

// handleReactions bridges a XEP-0444 reaction update, which always holds the
// sender's full set of reactions on the target message.
func (c *XMPPClient) handleReactions(msg *xmppproto.Message, meta simplevent.EventMeta, chat jid.JID) {
	seen := make(map[string]struct{})
	user := &bridgev2.ReactionSyncUser{HasAllReactions: true}
	for _, emoji := range msg.Reactions.Reactions {
		emoji = strings.TrimSpace(emoji)
		emojiID := xmppid.MakeEmojiID(emoji)
		if _, dup := seen[string(emojiID)]; dup || emoji == "" {
			continue
		}
		seen[string(emojiID)] = struct{}{}
		user.Reactions = append(user.Reactions, &bridgev2.BackfillReaction{
			Timestamp: meta.Timestamp,
			Sender:    meta.Sender,
			EmojiID:   emojiID,
			Emoji:     emoji,
		})
	}
	meta.Type = bridgev2.RemoteEventReactionSync
	c.UserLogin.QueueRemoteEvent(&simplevent.ReactionSync{
		EventMeta:     meta,
		TargetMessage: xmppid.MakeMessageID(chat, msg.Reactions.ID),
		Reactions: &bridgev2.ReactionSyncData{
			Users: map[networkid.UserID]*bridgev2.ReactionSyncUser{meta.Sender.Sender: user},
		},
	})
}

func (c *XMPPClient) handleCorrection(ctx context.Context, msg *xmppproto.Message, meta simplevent.EventMeta, chat jid.JID) {
	target := xmppid.MakeMessageID(chat, msg.Replace.ID)
	if !c.targetFromSameSender(ctx, target, meta.Sender) {
		zerolog.Ctx(ctx).Warn().Str("target_id", msg.Replace.ID).Msg("Ignoring correction of unknown message or another sender's message")
		return
	}
	meta.Type = bridgev2.RemoteEventEdit
	c.UserLogin.QueueRemoteEvent(&simplevent.Message[*xmppproto.Message]{
		EventMeta:     meta,
		Data:          msg,
		ID:            xmppid.MakeMessageID(chat, msg.ClientID()),
		TargetMessage: target,
		ConvertEditFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, existing []*database.Message, data *xmppproto.Message) (*bridgev2.ConvertedEdit, error) {
			content := c.convertText(data)
			return &bridgev2.ConvertedEdit{
				ModifiedParts: []*bridgev2.ConvertedEditPart{{
					Part:    existing[0],
					Type:    event.EventMessage,
					Content: content,
				}},
			}, nil
		},
	})
}

func (c *XMPPClient) handleBody(msg *xmppproto.Message, meta simplevent.EventMeta, chat jid.JID) {
	meta.Type = bridgev2.RemoteEventMessage
	meta.CreatePortal = true
	c.UserLogin.QueueRemoteEvent(&simplevent.Message[*xmppproto.Message]{
		EventMeta:          meta,
		Data:               msg,
		ID:                 c.messageID(msg, chat),
		ConvertMessageFunc: c.convertMessage,
	})
}

func (c *XMPPClient) convertMessage(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, msg *xmppproto.Message) (*bridgev2.ConvertedMessage, error) {
	part := &bridgev2.ConvertedMessagePart{
		ID:      "",
		Type:    event.EventMessage,
		Content: c.convertText(msg),
		DBMetadata: &xmppid.MessageMetadata{
			StanzaID: msg.StanzaIDBy(c.JID.String()),
		},
	}
	if media := c.convertOOB(ctx, portal, intent, msg); media != nil {
		part.Content = media
	} else if media = c.convertAESGCM(ctx, portal, intent, msg); media != nil {
		part.Content = media
	}
	converted := &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{part}}
	if chat, err := xmppid.ParsePortalID(portal.ID); err == nil && msg.Reply != nil && msg.Reply.ID != "" {
		converted.ReplyTo = &networkid.MessageOptionalPartID{MessageID: xmppid.MakeMessageID(chat, msg.Reply.ID)}
	}
	return converted, nil
}

// convertText turns the body into a Matrix text message, without the
// fallback text added for clients that don't support replies.
func (c *XMPPClient) convertText(msg *xmppproto.Message) *event.MessageEventContent {
	body := msg.Text()
	if msg.Reply != nil {
		body = strings.TrimLeft(msg.TextWithoutFallback(xmppproto.NSReply), "\n")
	}
	content := &event.MessageEventContent{
		MsgType: event.MsgText,
		Body:    body,
	}
	if msg.Undecryptable {
		content.MsgType = event.MsgNotice
		return content
	} else if strings.HasPrefix(body, "/me ") {
		content.MsgType = event.MsgEmote
		content.Body = strings.TrimPrefix(body, "/me ")
	}
	if msg.Unstyled == nil {
		if formatted, styled := styling.ToMatrixHTML(content.Body); styled {
			content.Format = event.FormatHTML
			content.FormattedBody = formatted
		}
	}
	return content
}

func (c *XMPPClient) sendDeliveryReceipt(ctx context.Context, to jid.JID, id string) {
	conn := c.conn.Load()
	if conn == nil {
		return
	}
	err := conn.Send(ctx, &xmppproto.Message{
		ID:              random.String(16),
		To:              to.String(),
		Type:            "chat",
		ReceiptReceived: &xmppproto.MsgRef{ID: id},
		Store:           &xmppproto.Empty{},
	})
	if err != nil {
		zerolog.Ctx(ctx).Warn().Err(err).Msg("Failed to send delivery receipt")
	}
}
