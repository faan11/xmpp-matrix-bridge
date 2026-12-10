package connector

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

// capsNode identifies the bridge's software in XEP-0115 entity capabilities.
const capsNode = "urn:xmppmatrixbridge"

func (c *XMPPClient) selfSender() bridgev2.EventSender {
	return bridgev2.EventSender{
		IsFromMe:    true,
		SenderLogin: c.UserLogin.ID,
		Sender:      xmppid.MakeUserID(c.JID),
	}
}

func (c *XMPPClient) isSelf(j jid.JID) bool {
	return j.Bare().Equal(c.JID)
}

func (c *XMPPClient) GetChatInfo(ctx context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	contact, err := xmppid.ParsePortalID(portal.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid portal ID: %w", err)
	}
	members := bridgev2.ChatMemberMap{}
	members.Set(bridgev2.ChatMember{EventSender: c.selfSender(), Membership: event.MembershipJoin})
	if !c.isSelf(contact) {
		members.Set(bridgev2.ChatMember{
			EventSender: bridgev2.EventSender{Sender: xmppid.MakeUserID(contact)},
			Membership:  event.MembershipJoin,
		})
	}
	return &bridgev2.ChatInfo{
		Type: ptr.Ptr(database.RoomTypeDM),
		Members: &bridgev2.ChatMemberList{
			IsFull:      true,
			OtherUserID: xmppid.MakeUserID(contact),
			MemberMap:   members,
		},
	}, nil
}

func (c *XMPPClient) GetUserInfo(ctx context.Context, ghost *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	contact, err := xmppid.ParseUserID(ghost.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid ghost ID: %w", err)
	}
	return c.fetchUserInfo(ctx, contact, true)
}

// fetchUserInfo builds the ghost profile from the roster and, if withVCard
// is set and the account is connected, the contact's vCard.
func (c *XMPPClient) fetchUserInfo(ctx context.Context, contact jid.JID, withVCard bool) (*bridgev2.UserInfo, error) {
	bare := contact.Bare().String()
	params := DisplaynameParams{JID: bare}
	if item, ok := c.rosterItem(bare); ok {
		params.Name = item.Name
	}
	info := &bridgev2.UserInfo{
		Identifiers: []string{"xmpp:" + bare},
	}
	if conn := c.conn.Load(); conn != nil && withVCard {
		vcardCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		vcard, err := conn.FetchVCard(vcardCtx, bare)
		cancel()
		if err != nil {
			zerolog.Ctx(ctx).Debug().Err(err).Str("jid", bare).Msg("Failed to fetch vCard")
		} else {
			params.Nick = strings.TrimSpace(vcard.Nickname)
			if params.Nick == "" {
				params.Nick = strings.TrimSpace(vcard.FN)
			}
			info.Avatar = vcardAvatar(vcard)
		}
	}
	name, err := c.Main.Config.FormatDisplayname(params)
	if err != nil {
		return nil, err
	}
	info.Name = &name
	return info, nil
}

func vcardAvatar(vcard *xmppproto.VCard) *bridgev2.Avatar {
	if vcard.Photo == nil || vcard.Photo.BinVal == "" {
		return &bridgev2.Avatar{Remove: true}
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(vcard.Photo.BinVal), ""))
	if err != nil {
		return nil
	}
	hash := sha1.Sum(data)
	return &bridgev2.Avatar{
		ID: networkid.AvatarID(hex.EncodeToString(hash[:])),
		Get: func(ctx context.Context) ([]byte, error) {
			return data, nil
		},
	}
}

// updateGhostName refreshes a ghost's name after a roster change, without a vCard round trip.
func (c *XMPPClient) updateGhostName(ctx context.Context, contact jid.JID) {
	ghost, err := c.Main.Bridge.GetGhostByID(ctx, xmppid.MakeUserID(contact))
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to get ghost")
		return
	}
	info, err := c.fetchUserInfo(ctx, contact, false)
	if err != nil {
		return
	}
	if ghost.Name != "" && ghost.NameSet {
		// Keep a vCard nickname if the roster has no name for the contact.
		if item, ok := c.rosterItem(contact.Bare().String()); !ok || item.Name == "" {
			return
		}
	}
	ghost.UpdateInfo(ctx, &bridgev2.UserInfo{Name: info.Name})
}

// syncRosterGhosts makes sure every roster contact has a ghost with a profile.
func (c *XMPPClient) syncRosterGhosts(ctx context.Context) {
	c.rosterLock.RLock()
	contacts := make([]string, 0, len(c.roster))
	for bare := range c.roster {
		contacts = append(contacts, bare)
	}
	c.rosterLock.RUnlock()
	for _, bare := range contacts {
		if ctx.Err() != nil {
			return
		}
		ghost, err := c.Main.Bridge.GetGhostByID(ctx, networkid.UserID(bare))
		if err != nil {
			zerolog.Ctx(ctx).Err(err).Str("jid", bare).Msg("Failed to get ghost for roster contact")
			continue
		}
		ghost.UpdateInfoIfNecessary(ctx, c.UserLogin, bridgev2.RemoteEventUnknown)
	}
}

// handlePresence tracks avatar changes announced in presences (XEP-0153).
// Subscription requests are not handled yet.
func (c *XMPPClient) handlePresence(ctx context.Context, pres *xmppproto.Presence) {
	from, err := jid.Parse(pres.From)
	if err != nil || c.isSelf(from) || pres.MUCUser != nil {
		return
	}
	if pres.Type == "subscribe" {
		c.handleSubscriptionRequest(ctx, from, pres)
		return
	}
	if pres.Type != "" {
		return
	}
	if pres.VCardUpdate == nil || pres.VCardUpdate.Photo == nil {
		return
	}
	ghost, err := c.Main.Bridge.GetExistingGhostByID(ctx, xmppid.MakeUserID(from))
	if err != nil || ghost == nil {
		return
	}
	newHash := strings.ToLower(strings.TrimSpace(*pres.VCardUpdate.Photo))
	meta := ghost.Metadata.(*xmppid.GhostMetadata)
	if meta.AvatarHash == newHash {
		return
	}
	info, err := c.fetchUserInfo(ctx, from.Bare(), true)
	if err != nil {
		return
	}
	meta.AvatarHash = newHash
	ghost.UpdateInfo(ctx, info)
	if err = c.Main.Bridge.DB.Ghost.Update(ctx, ghost.Ghost); err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to save ghost avatar hash")
	}
}

func (c *XMPPClient) ResolveIdentifier(ctx context.Context, identifier string, createChat bool) (*bridgev2.ResolveIdentifierResponse, error) {
	contact, err := xmppid.ParseBareJID(strings.TrimSpace(identifier))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", bridgev2.ErrResolveIdentifierTryNext, err)
	}
	userID := xmppid.MakeUserID(contact)
	ghost, err := c.Main.Bridge.GetGhostByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get ghost: %w", err)
	}
	info, err := c.fetchUserInfo(ctx, contact, true)
	if err != nil {
		return nil, err
	}
	resp := &bridgev2.ResolveIdentifierResponse{
		Ghost:    ghost,
		UserID:   userID,
		UserInfo: info,
	}
	if createChat {
		resp.Chat = &bridgev2.CreateChatResponse{
			PortalKey: xmppid.MakeDMPortalKey(contact, c.UserLogin.ID),
		}
		if _, inRoster := c.rosterItem(contact.String()); !inRoster {
			// Like clients do when starting a chat with someone new: add them
			// to the contacts and ask to see their presence.
			if err = c.sendPresenceType(ctx, contact, "subscribe"); err != nil {
				zerolog.Ctx(ctx).Warn().Err(err).Stringer("contact", contact).Msg("Failed to send contact request")
			}
		}
	}
	return resp, nil
}

func (c *XMPPClient) GetContactList(ctx context.Context) ([]*bridgev2.ResolveIdentifierResponse, error) {
	c.rosterLock.RLock()
	items := make([]xmppproto.RosterItem, 0, len(c.roster))
	for _, item := range c.roster {
		items = append(items, item)
	}
	c.rosterLock.RUnlock()
	resp := make([]*bridgev2.ResolveIdentifierResponse, 0, len(items))
	for _, item := range items {
		contact, err := xmppid.ParseBareJID(item.JID)
		if err != nil {
			continue
		}
		userID := xmppid.MakeUserID(contact)
		ghost, err := c.Main.Bridge.GetGhostByID(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("failed to get ghost: %w", err)
		}
		info, err := c.fetchUserInfo(ctx, contact, false)
		if err != nil {
			return nil, err
		}
		resp = append(resp, &bridgev2.ResolveIdentifierResponse{
			Ghost:    ghost,
			UserID:   userID,
			UserInfo: info,
			Chat:     &bridgev2.CreateChatResponse{PortalKey: xmppid.MakeDMPortalKey(contact, c.UserLogin.ID)},
		})
	}
	return resp, nil
}
