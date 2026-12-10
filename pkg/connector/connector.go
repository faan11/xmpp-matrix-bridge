// Package connector implements the bridgev2 network connector for XMPP:
// each Matrix user logs in with their own XMPP account, and the bridge
// relays their 1:1 chats in both directions.
package connector

import (
	"context"
	"fmt"
	"net/http"

	"go.mau.fi/util/l10n"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"

	"xmppmatrixbridge/pkg/omemo"
	"xmppmatrixbridge/pkg/xmppid"
)

type XMPPConnector struct {
	Bridge *bridgev2.Bridge
	Config Config

	maxFileSize int64
	httpClient  *http.Client
}

var _ bridgev2.NetworkConnector = (*XMPPConnector)(nil)

// Version is reported to XMPP entities that ask (XEP-0092). main sets it at startup.
var Version = "dev"

// L is the localization namespace for the bridge's user-facing strings.
var L = l10n.NewNamespace("xmpp-matrix-bridge")

func (xc *XMPPConnector) GetName() bridgev2.BridgeName {
	return bridgev2.BridgeName{
		DisplayName:          "XMPP",
		NetworkURL:           "https://xmpp.org",
		NetworkID:            "xmpp",
		BeeperBridgeType:     "xmpp",
		DefaultPort:          29345,
		DefaultCommandPrefix: "!xmpp",
	}
}

func (xc *XMPPConnector) Init(bridge *bridgev2.Bridge) {
	xc.Bridge = bridge
	xc.httpClient = newMediaHTTPClient(xc.Config.MediaAllowPrivateIPs)
	xc.registerCommands()
}

// Start creates the OMEMO tables, which live in the bridge's database.
func (xc *XMPPConnector) Start(ctx context.Context) error {
	if err := omemo.Upgrade(ctx, xc.Bridge.DB.Database); err != nil {
		return fmt.Errorf("failed to upgrade OMEMO tables: %w", err)
	}
	return nil
}

func (xc *XMPPConnector) GetDBMetaTypes() database.MetaTypes {
	return database.MetaTypes{
		Ghost:     func() any { return &xmppid.GhostMetadata{} },
		Message:   func() any { return &xmppid.MessageMetadata{} },
		Portal:    func() any { return &xmppid.PortalMetadata{} },
		UserLogin: func() any { return &xmppid.UserLoginMetadata{} },
	}
}

func (xc *XMPPConnector) GetCapabilities() *bridgev2.NetworkGeneralCapabilities {
	return &bridgev2.NetworkGeneralCapabilities{}
}

func (xc *XMPPConnector) GetBridgeInfoVersion() (info, capabilities int) {
	return 1, 1
}

func (xc *XMPPConnector) LoadUserLogin(ctx context.Context, login *bridgev2.UserLogin) error {
	login.Client = newClient(xc, login)
	return nil
}
