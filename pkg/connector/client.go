package connector

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/status"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/omemo"
	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppid"
	"xmppmatrixbridge/pkg/xmppproto"
)

// XMPPClient is the connection of one Matrix user's XMPP account.
type XMPPClient struct {
	Main      *XMPPConnector
	UserLogin *bridgev2.UserLogin
	// JID is the bare JID of the account.
	JID jid.JID

	conn atomic.Pointer[xmppclient.Client]

	runLock sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}

	rosterLock sync.RWMutex
	roster     map[string]xmppproto.RosterItem

	// subRequests holds pending contact requests (bare JID → nickname).
	subLock     sync.Mutex
	subRequests map[string]string

	uploadLock        sync.Mutex
	uploadService     *xmppclient.UploadService
	uploadServiceConn *xmppclient.Client

	// omemo is nil when OMEMO is disabled in the config.
	omemo *omemoState

	archive archiveState
}

var (
	_ bridgev2.NetworkAPI                    = (*XMPPClient)(nil)
	_ bridgev2.EditHandlingNetworkAPI        = (*XMPPClient)(nil)
	_ bridgev2.ReactionHandlingNetworkAPI    = (*XMPPClient)(nil)
	_ bridgev2.RedactionHandlingNetworkAPI   = (*XMPPClient)(nil)
	_ bridgev2.ReadReceiptHandlingNetworkAPI = (*XMPPClient)(nil)
	_ bridgev2.TypingHandlingNetworkAPI      = (*XMPPClient)(nil)
	_ bridgev2.IdentifierResolvingNetworkAPI = (*XMPPClient)(nil)
	_ bridgev2.ContactListingNetworkAPI      = (*XMPPClient)(nil)
)

func newClient(xc *XMPPConnector, login *bridgev2.UserLogin) *XMPPClient {
	addr, err := xmppid.ParseUserLoginID(login.ID)
	if err != nil {
		login.Log.Err(err).Msg("Login ID is not a valid bare JID")
	}
	c := &XMPPClient{
		Main:        xc,
		UserLogin:   login,
		JID:         addr,
		roster:      make(map[string]xmppproto.RosterItem),
		subRequests: make(map[string]string),
	}
	if xc.Config.OMEMO.Enabled {
		c.omemo = newOMEMOState(omemo.NewSQLStore(xc.Bridge.DB.Database, string(login.ID)))
	}
	c.archive.init(c.meta())
	return c
}

func (xc *XMPPConnector) dialConfig(meta *xmppid.UserLoginMetadata) xmppclient.DialConfig {
	return xmppclient.DialConfig{
		Resource:           meta.Resource,
		Host:               meta.Host,
		DirectTLS:          meta.DirectTLS,
		InsecureSkipVerify: xc.Config.InsecureSkipVerify,
	}
}

// identity is what the bridge's XMPP resources advertise in disco#info.
func (xc *XMPPConnector) identity() xmppclient.Identity {
	id := xmppclient.Identity{
		Name:    "Matrix bridge",
		Version: Version,
		Features: []string{
			xmppproto.NSReceipts,
			xmppproto.NSChatStates,
			xmppproto.NSChatMarkers,
			xmppproto.NSCorrect,
			xmppproto.NSReactions,
			xmppproto.NSRetract,
			xmppproto.NSReply,
			xmppproto.NSOOB,
			xmppproto.NSStyling,
		},
	}
	if xc.Config.OMEMO.Enabled {
		// Asks the server for PEP notifications of contacts' OMEMO device lists.
		id.Features = append(id.Features, xmppproto.NodeOMEMODevices+"+notify")
	}
	return id
}

func (c *XMPPClient) meta() *xmppid.UserLoginMetadata {
	return c.UserLogin.Metadata.(*xmppid.UserLoginMetadata)
}

func (c *XMPPClient) Connect(ctx context.Context) {
	c.runLock.Lock()
	defer c.runLock.Unlock()
	if c.cancel != nil {
		return
	}
	if c.meta().Password == "" || c.JID.Localpart() == "" {
		c.UserLogin.BridgeState.Send(status.BridgeState{
			StateEvent: status.StateBadCredentials,
			Error:      "xmpp-no-credentials",
			Message:    "No stored credentials, please log in again",
		})
		return
	}
	loopCtx, cancel := context.WithCancel(c.UserLogin.Log.WithContext(c.Main.Bridge.BackgroundCtx))
	c.cancel = cancel
	c.done = make(chan struct{})
	go c.runLoop(loopCtx, c.done)
}

func (c *XMPPClient) Disconnect() {
	defer c.saveArchivePosition(c.UserLogin.Log.WithContext(context.Background()))
	c.runLock.Lock()
	cancel, done := c.cancel, c.done
	c.cancel, c.done = nil, nil
	c.runLock.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	if conn := c.conn.Load(); conn != nil {
		_ = conn.Close()
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		c.UserLogin.Log.Warn().Msg("Timed out waiting for XMPP connection to stop")
	}
}

func (c *XMPPClient) IsLoggedIn() bool {
	return c.conn.Load() != nil
}

func (c *XMPPClient) LogoutRemote(ctx context.Context) {
	// XMPP has no session to revoke: dropping the connection and the stored
	// password is all there is, besides the bridge's OMEMO device.
	if c.omemo != nil {
		c.omemoLogout(ctx)
	}
	c.Disconnect()
	c.meta().Password = ""
}

func (c *XMPPClient) IsThisUser(ctx context.Context, userID networkid.UserID) bool {
	return userID == xmppid.MakeUserID(c.JID)
}

// runLoop keeps the account connected until the context is cancelled or the
// server rejects the credentials.
func (c *XMPPClient) runLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	log := zerolog.Ctx(ctx)
	const minBackoff = 2 * time.Second
	backoff := minBackoff
	for ctx.Err() == nil {
		c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnecting})
		dialCtx, cancel := context.WithTimeout(ctx, time.Minute)
		conn, err := xmppclient.Dial(dialCtx, c.JID, c.meta().Password, c.Main.dialConfig(c.meta()), c.Main.identity(), *log)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, xmppclient.ErrAuth) {
				log.Warn().Err(err).Msg("XMPP server rejected credentials")
				c.UserLogin.BridgeState.Send(status.BridgeState{
					StateEvent: status.StateBadCredentials,
					Error:      "xmpp-auth-failed",
					Message:    err.Error(),
				})
				return
			}
			log.Warn().Err(err).Dur("retry_in", backoff).Msg("Failed to connect to XMPP server")
			c.UserLogin.BridgeState.Send(status.BridgeState{
				StateEvent: status.StateTransientDisconnect,
				Error:      "xmpp-connect-failed",
				Message:    err.Error(),
			})
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 5*time.Minute)
			continue
		}
		log.Info().Stringer("jid", conn.JID).Msg("Connected to XMPP server")
		backoff = minBackoff
		c.conn.Store(conn)
		err = c.serve(ctx, conn)
		c.conn.CompareAndSwap(conn, nil)
		if ctx.Err() != nil {
			return
		}
		msg := "connection closed"
		if err != nil {
			msg = err.Error()
		}
		log.Warn().Err(err).Msg("Disconnected from XMPP server")
		c.UserLogin.BridgeState.Send(status.BridgeState{
			StateEvent: status.StateTransientDisconnect,
			Error:      "xmpp-disconnected",
			Message:    msg,
		})
		if !sleepCtx(ctx, backoff) {
			return
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// serve handles one connection until it ends.
func (c *XMPPClient) serve(ctx context.Context, conn *xmppclient.Client) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go c.afterConnect(ctx, conn)
	go c.pingLoop(ctx, conn)
	go c.archiveSaveLoop(ctx)
	return conn.Serve(xmppclient.Handlers{
		Message:    func(msg *xmppproto.Message) { c.handleMessage(ctx, msg) },
		Presence:   func(pres *xmppproto.Presence) { c.handlePresence(ctx, pres) },
		RosterPush: func(item xmppproto.RosterItem) { c.handleRosterItem(ctx, item) },
	})
}

// afterConnect does the RFC 6121 session start: fetch the roster, then send
// the initial presence. Carbons are enabled before the presence so that no
// message sent from another client is missed.
func (c *XMPPClient) afterConnect(ctx context.Context, conn *xmppclient.Client) {
	log := zerolog.Ctx(ctx)
	if err := conn.EnableCarbons(ctx); err != nil {
		log.Warn().Err(err).Msg("Failed to enable carbons: messages sent from other XMPP clients won't be bridged")
	}
	items, err := conn.FetchRoster(ctx)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to fetch roster")
	} else {
		c.rosterLock.Lock()
		clear(c.roster)
		for _, item := range items {
			if j, err := jid.Parse(item.JID); err == nil {
				c.roster[j.Bare().String()] = item
			}
		}
		c.rosterLock.Unlock()
		log.Debug().Int("contacts", len(items)).Msg("Fetched roster")
	}
	if c.omemo != nil {
		c.omemoLoad(ctx)
	}
	cfg := c.Main.Config.Presence
	err = conn.Send(ctx, &xmppproto.Presence{
		Show:     cfg.Show,
		Status:   cfg.Status,
		Priority: &cfg.Priority,
		Caps:     conn.Caps(capsNode),
	})
	if err != nil {
		log.Err(err).Msg("Failed to send initial presence")
		_ = conn.Close()
		return
	}
	c.UserLogin.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
	go c.syncRosterGhosts(ctx)
	go c.catchUpArchive(ctx, conn)
	if c.omemo != nil {
		go c.omemoPublish(ctx, conn)
	}
}

func (c *XMPPClient) pingLoop(ctx context.Context, conn *xmppclient.Client) {
	ticker := time.NewTicker(c.Main.Config.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		pingCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := conn.Ping(pingCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			var stanzaErr *xmppproto.StanzaError
			if errors.As(err, &stanzaErr) {
				// The server answered, so the connection is alive.
				continue
			}
			zerolog.Ctx(ctx).Warn().Err(err).Msg("Ping to XMPP server failed, reconnecting")
			_ = conn.Close()
			return
		}
	}
}

func (c *XMPPClient) rosterItem(bare string) (xmppproto.RosterItem, bool) {
	c.rosterLock.RLock()
	defer c.rosterLock.RUnlock()
	item, ok := c.roster[bare]
	return item, ok
}

func (c *XMPPClient) handleRosterItem(ctx context.Context, item xmppproto.RosterItem) {
	j, err := jid.Parse(item.JID)
	if err != nil {
		return
	}
	bare := j.Bare().String()
	c.rosterLock.Lock()
	old, existed := c.roster[bare]
	if item.Subscription == "remove" {
		delete(c.roster, bare)
	} else {
		c.roster[bare] = item
	}
	c.rosterLock.Unlock()
	if item.Subscription == "from" || item.Subscription == "both" {
		// Accepted, maybe from another client.
		c.forgetSubscriptionRequest(bare)
	}
	if item.Subscription != "remove" && (!existed || old.Name != item.Name) {
		c.updateGhostName(ctx, j.Bare())
	}
}
