package connector

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mau.fi/util/random"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/event"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/styling"
	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

var ErrNotConnected = errors.New("not connected to the XMPP server")

// xmppMessageID returns the ID to put in references to a bridged message.
func xmppMessageID(msg *database.Message) string {
	_, id, err := xmppid.ParseMessageID(msg.ID)
	if err != nil {
		return string(msg.ID)
	}
	return id
}

func (c *XMPPClient) connForSend() (*xmppclient.Client, error) {
	conn := c.conn.Load()
	if conn == nil {
		return nil, bridgev2.WrapErrorInStatus(ErrNotConnected).WithErrorAsMessage().WithIsCertain(true).WithSendNotice(true)
	}
	return conn, nil
}

// newMessage returns a 1:1 message stanza to the portal's contact, with a
// fresh ID that is also the XEP-0359 origin-id.
func (c *XMPPClient) newMessage(portal *bridgev2.Portal) (*xmppproto.Message, error) {
	contact, err := xmppid.ParsePortalID(portal.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid portal ID: %w", err)
	}
	id := random.String(20)
	return &xmppproto.Message{
		ID:       id,
		To:       contact.String(),
		Type:     "chat",
		OriginID: &xmppproto.OriginID{ID: id},
	}, nil
}

func (c *XMPPClient) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	conn, err := c.connForSend()
	if err != nil {
		return nil, err
	}
	out, err := c.newMessage(msg.Portal)
	if err != nil {
		return nil, err
	}
	out.Markable = &xmppproto.Empty{}
	out.ReceiptRequest = &xmppproto.Empty{}
	out.ChatActive = &xmppproto.Empty{}
	encrypt, err := c.shouldEncrypt(ctx, conn, jid.MustParse(out.To))
	if err != nil {
		return nil, sendError(err)
	}

	content := msg.Content
	var caption string
	switch content.MsgType {
	case event.MsgText, event.MsgNotice:
		out.Bodies = []xmppproto.Body{{Text: styledText(ctx, content)}}
	case event.MsgEmote:
		out.Bodies = []xmppproto.Body{{Text: "/me " + styledText(ctx, content)}}
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile, event.CapMsgSticker:
		// Voice messages and GIFs are audio and video files; stickers are images.
		fileURL, err := c.uploadMatrixMedia(ctx, conn, content, encrypt)
		if err != nil {
			return nil, sendError(err)
		}
		out.Bodies = []xmppproto.Body{{Text: fileURL}}
		if !encrypt {
			out.OOB = []xmppproto.OOB{{URL: fileURL}}
		}
		if content.MsgType != event.CapMsgSticker && content.FileName != "" && content.Body != content.FileName {
			caption = content.Body
		}
	case event.MsgLocation:
		out.Bodies = []xmppproto.Body{{Text: content.GeoURI}}
	default:
		return nil, bridgev2.ErrUnsupportedMessageType
	}
	if msg.ReplyTo != nil {
		out.Reply = &xmppproto.Reply{ID: xmppMessageID(msg.ReplyTo), To: c.replyTarget(msg.ReplyTo)}
	}
	if encrypt {
		if err = c.encryptMessage(ctx, conn, out); err != nil {
			return nil, sendError(err)
		}
	}

	if err = conn.Send(ctx, out); err != nil {
		return nil, fmt.Errorf("failed to send message: %w", err)
	}
	if caption != "" {
		// XMPP attachments have no caption: send it as a separate message.
		captionMsg, _ := c.newMessage(msg.Portal)
		captionMsg.Bodies = []xmppproto.Body{{Text: caption}}
		if encrypt {
			if err = c.encryptMessage(ctx, conn, captionMsg); err != nil {
				return nil, sendError(fmt.Errorf("failed to encrypt caption: %w", err))
			}
		}
		if err = conn.Send(ctx, captionMsg); err != nil {
			return nil, fmt.Errorf("failed to send caption: %w", err)
		}
	}
	return &bridgev2.MatrixMessageResponse{
		DB: &database.Message{
			ID:        xmppid.MakeMessageID(jid.MustParse(out.To), out.ID),
			SenderID:  xmppid.MakeUserID(c.JID),
			Timestamp: time.Now(),
			Metadata:  &xmppid.MessageMetadata{},
		},
	}, nil
}

// styledText returns the text of a Matrix message, with its formatting turned
// into XEP-0393 styling. Without formatting the body is used as is.
func styledText(ctx context.Context, content *event.MessageEventContent) string {
	if content.Format == event.FormatHTML && content.FormattedBody != "" {
		return styling.FromMatrixHTML(ctx, content.FormattedBody)
	}
	return content.Body
}

// sendError makes an error that Matrix shows as the reason the message failed.
func sendError(err error) error {
	return bridgev2.WrapErrorInStatus(err).WithErrorAsMessage().WithIsCertain(true).WithSendNotice(true)
}

// replyTarget returns the bare JID of the author of the replied-to message.
func (c *XMPPClient) replyTarget(replyTo *database.Message) string {
	if j, err := xmppid.ParseUserID(replyTo.SenderID); err == nil {
		return j.String()
	}
	return ""
}

// HandleMatrixEdit sends a XEP-0308 correction. Corrections always point to
// the first version of the message.
func (c *XMPPClient) HandleMatrixEdit(ctx context.Context, msg *bridgev2.MatrixEdit) error {
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	out, err := c.newMessage(msg.Portal)
	if err != nil {
		return err
	}
	body := styledText(ctx, msg.Content)
	if msg.Content.MsgType == event.MsgEmote {
		body = "/me " + body
	}
	out.Bodies = []xmppproto.Body{{Text: body}}
	out.Replace = &xmppproto.MsgRef{ID: xmppMessageID(msg.EditTarget)}
	encrypt, err := c.shouldEncrypt(ctx, conn, jid.MustParse(out.To))
	if err != nil {
		return sendError(err)
	}
	if encrypt {
		if err = c.encryptMessage(ctx, conn, out); err != nil {
			return sendError(err)
		}
	}
	return conn.Send(ctx, out)
}

func (c *XMPPClient) PreHandleMatrixReaction(ctx context.Context, msg *bridgev2.MatrixReaction) (bridgev2.MatrixReactionPreResponse, error) {
	emoji := msg.Content.RelatesTo.Key
	return bridgev2.MatrixReactionPreResponse{
		SenderID: xmppid.MakeUserID(c.JID),
		EmojiID:  xmppid.MakeEmojiID(emoji),
		Emoji:    emoji,
	}, nil
}

// HandleMatrixReaction sends the user's full reaction set on the message
// (XEP-0444 has no "add one reaction" operation).
func (c *XMPPClient) HandleMatrixReaction(ctx context.Context, msg *bridgev2.MatrixReaction) (*database.Reaction, error) {
	existing, err := c.Main.Bridge.DB.Reaction.GetAllToMessageBySender(ctx, c.UserLogin.ID, msg.TargetMessage.ID, xmppid.MakeUserID(c.JID))
	if err != nil {
		return nil, fmt.Errorf("failed to get existing reactions: %w", err)
	}
	emojis := []string{msg.PreHandleResp.Emoji}
	for _, r := range existing {
		if r.EmojiID != msg.PreHandleResp.EmojiID {
			emojis = append(emojis, r.Emoji)
		}
	}
	if err = c.sendReactions(ctx, msg.Portal, msg.TargetMessage, emojis); err != nil {
		return nil, err
	}
	return &database.Reaction{}, nil
}

func (c *XMPPClient) HandleMatrixReactionRemove(ctx context.Context, msg *bridgev2.MatrixReactionRemove) error {
	existing, err := c.Main.Bridge.DB.Reaction.GetAllToMessageBySender(ctx, c.UserLogin.ID, msg.TargetReaction.MessageID, xmppid.MakeUserID(c.JID))
	if err != nil {
		return fmt.Errorf("failed to get existing reactions: %w", err)
	}
	var emojis []string
	for _, r := range existing {
		if r.EmojiID != msg.TargetReaction.EmojiID {
			emojis = append(emojis, r.Emoji)
		}
	}
	target, err := c.Main.Bridge.DB.Message.GetFirstPartByID(ctx, c.UserLogin.ID, msg.TargetReaction.MessageID)
	if err != nil {
		return fmt.Errorf("failed to get reaction target: %w", err)
	} else if target == nil {
		return fmt.Errorf("reaction target not found")
	}
	return c.sendReactions(ctx, msg.Portal, target, emojis)
}

func (c *XMPPClient) sendReactions(ctx context.Context, portal *bridgev2.Portal, target *database.Message, emojis []string) error {
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	out, err := c.newMessage(portal)
	if err != nil {
		return err
	}
	out.Reactions = &xmppproto.Reactions{ID: xmppMessageID(target), Reactions: emojis}
	out.Store = &xmppproto.Empty{}
	return conn.Send(ctx, out)
}

// HandleMatrixMessageRemove sends a XEP-0424 retraction.
func (c *XMPPClient) HandleMatrixMessageRemove(ctx context.Context, msg *bridgev2.MatrixMessageRemove) error {
	if msg.TargetMessage.SenderID != xmppid.MakeUserID(c.JID) {
		return fmt.Errorf("can't retract other people's messages")
	}
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	out, err := c.newMessage(msg.Portal)
	if err != nil {
		return err
	}
	out.Retract = &xmppproto.Retract{ID: xmppMessageID(msg.TargetMessage)}
	out.Bodies = []xmppproto.Body{{Text: "This person attempted to retract a previous message, but it's unsupported by your client."}}
	out.Fallbacks = []xmppproto.Fallback{{For: xmppproto.NSRetract}}
	out.Store = &xmppproto.Empty{}
	return conn.Send(ctx, out)
}

// HandleMatrixReadReceipt sends a XEP-0333 displayed marker for the last
// message from the contact that the user has read.
func (c *XMPPClient) HandleMatrixReadReceipt(ctx context.Context, msg *bridgev2.MatrixReadReceipt) error {
	target := msg.ExactMessage
	if target == nil || target.SenderID == xmppid.MakeUserID(c.JID) {
		var err error
		target, err = c.Main.Bridge.DB.Message.GetLastNonFakePartAtOrBeforeTimeExcludingSender(ctx, msg.Portal.PortalKey, msg.ReadUpTo, xmppid.MakeUserID(c.JID))
		if err != nil || target == nil {
			return err
		}
	}
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	out, err := c.newMessage(msg.Portal)
	if err != nil {
		return err
	}
	out.MarkerDisplayed = &xmppproto.MsgRef{ID: xmppMessageID(target)}
	out.Store = &xmppproto.Empty{}
	return conn.Send(ctx, out)
}

// HandleMatrixTyping sends a XEP-0085 chat state.
func (c *XMPPClient) HandleMatrixTyping(ctx context.Context, msg *bridgev2.MatrixTyping) error {
	conn, err := c.connForSend()
	if err != nil {
		return err
	}
	out, err := c.newMessage(msg.Portal)
	if err != nil {
		return err
	}
	out.OriginID = nil
	if msg.IsTyping {
		out.ChatComposing = &xmppproto.Empty{}
	} else {
		out.ChatPaused = &xmppproto.Empty{}
	}
	out.NoStore = &xmppproto.Empty{}
	return conn.Send(ctx, out)
}
