package connector

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/random"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

// The server's message archive (XEP-0313) serves two purposes:
//   - catching up: after each (re)connection, the messages archived since the
//     last bridged one go through the normal message handling, so nothing
//     received or sent from other clients while the bridge was offline is lost;
//   - backfill: bridgev2 fetches recent history when it creates a room.

const (
	archivePageSize     = 100
	archiveMaxPages     = 50 // per catch-up: 5000 messages
	archiveSaveInterval = 2 * time.Minute
	archiveRecentIDs    = 2000
	archiveOverlap      = time.Minute
	backfillMaxPageSize = 100
)

// archiveState tracks the position in the archive and recently bridged
// archive IDs, to skip messages that were already bridged live.
type archiveState struct {
	lock    sync.Mutex
	id      string
	time    time.Time
	dirty   bool
	recent  map[string]struct{}
	order   []string
	conn    *xmppclient.Client // the connection enabled was checked on
	enabled bool
}

func (a *archiveState) init(meta *xmppid.UserLoginMetadata) {
	a.id = meta.ArchiveID
	if meta.ArchiveTime != 0 {
		a.time = time.UnixMilli(meta.ArchiveTime)
	}
	a.recent = make(map[string]struct{})
}

// note records that the message with the archive ID was handled.
func (a *archiveState) note(id string, ts time.Time) {
	a.lock.Lock()
	defer a.lock.Unlock()
	a.id, a.time, a.dirty = id, ts, true
	if id == "" {
		return
	}
	if _, ok := a.recent[id]; ok {
		return
	}
	a.recent[id] = struct{}{}
	a.order = append(a.order, id)
	if len(a.order) > archiveRecentIDs {
		delete(a.recent, a.order[0])
		a.order = a.order[1:]
	}
}

func (a *archiveState) seen(id string) bool {
	a.lock.Lock()
	defer a.lock.Unlock()
	_, ok := a.recent[id]
	return ok
}

// archiveSupported reports whether the account's server archives messages,
// checking once per connection.
func (c *XMPPClient) archiveSupported(ctx context.Context, conn *xmppclient.Client) bool {
	c.archive.lock.Lock()
	if c.archive.conn == conn {
		defer c.archive.lock.Unlock()
		return c.archive.enabled
	}
	c.archive.lock.Unlock()
	info, err := conn.DiscoInfo(ctx, c.JID.Bare().String())
	if err != nil {
		zerolog.Ctx(ctx).Warn().Err(err).Msg("Failed to query account features")
		return false
	}
	enabled := info.HasFeature(xmppproto.NSMAM)
	c.archive.lock.Lock()
	c.archive.conn, c.archive.enabled = conn, enabled
	c.archive.lock.Unlock()
	return enabled
}

// catchUpArchive queues the messages archived after the last known position
// for normal handling. On the first connection there is no position yet: it
// only records the end of the archive, and history comes from backfill.
func (c *XMPPClient) catchUpArchive(ctx context.Context, conn *xmppclient.Client) {
	log := zerolog.Ctx(ctx).With().Str("action", "archive catch-up").Logger()
	if !c.archiveSupported(ctx, conn) {
		log.Info().Msg("The server has no message archive (XEP-0313): messages received while the bridge is offline can't be recovered")
		return
	}
	c.archive.lock.Lock()
	after, since := c.archive.id, c.archive.time
	c.archive.lock.Unlock()
	if after == "" && since.IsZero() {
		page, err := conn.QueryArchive(ctx, xmppclient.ArchiveQuery{LastPage: true, Max: 1})
		if err != nil {
			log.Err(err).Msg("Failed to find the end of the archive")
			return
		}
		if len(page.Messages) > 0 {
			c.archive.note(page.Messages[0].ID, messageTime(page.Messages[0].Message))
		} else {
			c.archive.note("", time.Now())
		}
		c.saveArchivePosition(ctx)
		log.Info().Msg("Recorded the archive position: from now on, missed messages are caught up after reconnecting")
		return
	}
	q := xmppclient.ArchiveQuery{After: after, Max: archivePageSize}
	if after == "" {
		q.Start = since.Add(-archiveOverlap)
	}
	total := 0
	for pages := 0; pages < archiveMaxPages; pages++ {
		page, err := conn.QueryArchive(ctx, q)
		if err != nil && q.After != "" && hasCondition(err, "item-not-found") {
			// The position is no longer in the archive: go by time instead.
			log.Warn().Str("archive_id", q.After).Msg("Archive position not found, catching up by time")
			q = xmppclient.ArchiveQuery{Start: since.Add(-archiveOverlap), Max: archivePageSize}
			continue
		}
		if err != nil {
			log.Err(err).Msg("Failed to query the archive")
			return
		}
		own := c.JID.Bare().String()
		for _, archived := range page.Messages {
			msg := archived.Message
			msg.FromArchive = true
			msg.ArchiveID = archived.ID
			if msg.StanzaIDBy(own) == "" {
				msg.StanzaIDs = append(msg.StanzaIDs, xmppproto.StanzaID{ID: archived.ID, By: own})
			}
			conn.Inject(msg)
		}
		total += len(page.Messages)
		if page.Complete || page.Last == "" {
			log.Info().Int("messages", total).Msg("Caught up with the archive")
			return
		}
		q = xmppclient.ArchiveQuery{After: page.Last, Max: archivePageSize}
	}
	log.Warn().Int("messages", total).Msg("Stopped catching up after too many messages; the rest follows at the next connection")
}

// skipArchived records the position of an archived message, and reports
// whether it was already handled: bridged live, or sent by the bridge itself.
func (c *XMPPClient) skipArchived(msg *xmppproto.Message, from jid.JID) bool {
	seen := c.archive.seen(msg.ArchiveID)
	c.archive.note(msg.ArchiveID, messageTime(msg))
	if seen {
		return true
	}
	conn := c.conn.Load()
	return conn != nil && from.Equal(conn.JID)
}

// alreadyBridged reports whether a message with this ID is in the database.
func (c *XMPPClient) alreadyBridged(ctx context.Context, id networkid.MessageID) bool {
	existing, err := c.Main.Bridge.DB.Message.GetFirstPartByID(ctx, c.UserLogin.ID, id)
	return err == nil && existing != nil
}

func (c *XMPPClient) saveArchivePosition(ctx context.Context) {
	c.archive.lock.Lock()
	if !c.archive.dirty {
		c.archive.lock.Unlock()
		return
	}
	id, ts := c.archive.id, c.archive.time
	c.archive.dirty = false
	c.archive.lock.Unlock()
	meta := c.meta()
	meta.ArchiveID = id
	meta.ArchiveTime = ts.UnixMilli()
	if err := c.UserLogin.Save(ctx); err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to save archive position")
		c.archive.lock.Lock()
		c.archive.dirty = true
		c.archive.lock.Unlock()
	}
}

// archiveSaveLoop saves the archive position now and then, and once more
// when the connection ends.
func (c *XMPPClient) archiveSaveLoop(ctx context.Context) {
	ticker := time.NewTicker(archiveSaveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			c.saveArchivePosition(context.WithoutCancel(ctx))
			return
		case <-ticker.C:
			c.saveArchivePosition(ctx)
		}
	}
}

// messageID is the bridgev2 ID of a 1:1 message: the sending client's ID,
// else the archive's.
func (c *XMPPClient) messageID(msg *xmppproto.Message, chat jid.JID) networkid.MessageID {
	msgID := msg.ClientID()
	if msgID == "" {
		msgID = msg.StanzaIDBy(c.JID.String())
	}
	if msgID == "" {
		// Without any ID the message can't be deduplicated or referenced later.
		msgID = "bridge-" + random.String(16)
	}
	return xmppid.MakeMessageID(chat, msgID)
}

var _ bridgev2.BackfillingNetworkAPI = (*XMPPClient)(nil)

// FetchMessages backfills a chat from the archive. On standard Matrix
// servers bridgev2 only asks for the newest messages when it creates a room.
func (c *XMPPClient) FetchMessages(ctx context.Context, params bridgev2.FetchMessagesParams) (*bridgev2.FetchMessagesResponse, error) {
	conn := c.conn.Load()
	if conn == nil {
		return nil, ErrNotConnected
	}
	if !c.archiveSupported(ctx, conn) {
		return &bridgev2.FetchMessagesResponse{Forward: params.Forward}, nil
	}
	contact, err := xmppid.ParsePortalID(params.Portal.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid portal ID: %w", err)
	}
	q := xmppclient.ArchiveQuery{With: contact.String(), Max: min(max(params.Count, 1), backfillMaxPageSize)}
	var anchorID string
	if params.AnchorMessage != nil {
		if meta, ok := params.AnchorMessage.Metadata.(*xmppid.MessageMetadata); ok {
			anchorID = meta.StanzaID
		}
	}
	switch {
	case params.Forward && params.AnchorMessage != nil && anchorID != "":
		q.After = anchorID
	case params.Forward && params.AnchorMessage != nil:
		q.Start = params.AnchorMessage.Timestamp.Add(time.Millisecond)
	case params.Forward:
		q.LastPage = true
	case params.Cursor != "":
		q.Before = string(params.Cursor)
	case anchorID != "":
		q.Before = anchorID
	case params.AnchorMessage != nil:
		q.End = params.AnchorMessage.Timestamp.Add(-time.Millisecond)
		q.LastPage = true
	default:
		q.LastPage = true
	}
	page, err := conn.QueryArchive(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("failed to query the archive: %w", err)
	}
	resp := &bridgev2.FetchMessagesResponse{
		Messages: c.backfillMessages(ctx, contact, page.Messages, func(sender bridgev2.EventSender, msg *xmppproto.Message) *bridgev2.ConvertedMessage {
			return c.convertForBackfill(ctx, params.Portal, sender, msg)
		}),
		Forward:                 params.Forward,
		AggressiveDeduplication: true,
	}
	if !params.Forward || params.AnchorMessage == nil {
		resp.Cursor = networkid.PaginationCursor(page.First)
		resp.HasMore = !page.Complete && page.First != ""
		resp.UpdateBackfillTask = params.Forward
	}
	zerolog.Ctx(ctx).Debug().
		Int("archived", len(page.Messages)).
		Int("bridged", len(resp.Messages)).
		Bool("has_more", resp.HasMore).
		Msg("Fetched messages from the archive")
	return resp, nil
}

// backfillMessages converts a page of archived messages of a chat, oldest
// first, with convert. Corrections, retractions and reactions are applied to
// messages of the same page; OMEMO messages from history are left out, since
// the bridge's device can't decrypt messages older than the ones it already saw.
func (c *XMPPClient) backfillMessages(
	ctx context.Context, contact jid.JID, archived []xmppclient.ArchivedMessage,
	convert func(bridgev2.EventSender, *xmppproto.Message) *bridgev2.ConvertedMessage,
) []*bridgev2.BackfillMessage {
	log := zerolog.Ctx(ctx)
	own := c.JID.Bare().String()
	var out []*bridgev2.BackfillMessage
	byID := make(map[string]*bridgev2.BackfillMessage)
	reactions := make(map[*bridgev2.BackfillMessage]map[networkid.UserID][]*bridgev2.BackfillReaction)
	encrypted := 0
	for _, a := range archived {
		msg := a.Message
		if msg.StanzaIDBy(own) == "" {
			msg.StanzaIDs = append(msg.StanzaIDs, xmppproto.StanzaID{ID: a.ID, By: own})
		}
		from, err := jid.Parse(msg.From)
		if err != nil || msg.Type == "groupchat" || msg.Type == "error" || msg.MUCUser != nil {
			continue
		}
		sender := bridgev2.EventSender{Sender: xmppid.MakeUserID(from)}
		if c.isSelf(from) {
			sender = c.selfSender()
		}
		if msg.OMEMO != nil {
			encrypted++
			continue
		}
		switch {
		case msg.Retract != nil:
			if target := byID[msg.Retract.ID]; target != nil && target.Sender.Sender == sender.Sender {
				out = slices.DeleteFunc(out, func(m *bridgev2.BackfillMessage) bool { return m == target })
				delete(byID, msg.Retract.ID)
			}
		case msg.Reactions != nil:
			target := byID[msg.Reactions.ID]
			if target == nil {
				continue
			}
			var list []*bridgev2.BackfillReaction
			for _, emoji := range msg.Reactions.Reactions {
				list = append(list, &bridgev2.BackfillReaction{
					Timestamp: messageTime(msg),
					Sender:    sender,
					EmojiID:   xmppid.MakeEmojiID(emoji),
					Emoji:     emoji,
				})
			}
			if reactions[target] == nil {
				reactions[target] = make(map[networkid.UserID][]*bridgev2.BackfillReaction)
			}
			reactions[target][sender.Sender] = list
		case msg.Replace != nil && msg.HasBody():
			target := byID[msg.Replace.ID]
			if target == nil || target.Sender.Sender != sender.Sender {
				continue
			}
			if converted := convert(sender, msg); converted != nil {
				target.ConvertedMessage = converted
			}
		case msg.HasBody():
			converted := convert(sender, msg)
			if converted == nil {
				continue
			}
			bm := &bridgev2.BackfillMessage{
				ConvertedMessage: converted,
				Sender:           sender,
				ID:               c.messageID(msg, contact),
				Timestamp:        messageTime(msg),
			}
			out = append(out, bm)
			byID[msg.ClientID()] = bm
		}
	}
	for target, bySender := range reactions {
		for _, list := range bySender {
			target.Reactions = append(target.Reactions, list...)
		}
	}
	if encrypted > 0 {
		log.Debug().Int("count", encrypted).Msg("Skipped OMEMO messages from history")
	}
	return out
}

func (c *XMPPClient) convertForBackfill(ctx context.Context, portal *bridgev2.Portal, sender bridgev2.EventSender, msg *xmppproto.Message) *bridgev2.ConvertedMessage {
	intent, ok := portal.GetIntentFor(ctx, sender, c.UserLogin, bridgev2.RemoteEventBackfill)
	if !ok {
		return nil
	}
	converted, err := c.convertMessage(ctx, portal, intent, msg)
	if err != nil {
		zerolog.Ctx(ctx).Warn().Err(err).Str("xmpp_message_id", msg.ID).Msg("Failed to convert message from history")
		return nil
	}
	return converted
}
