package main

import (
	"maunium.net/go/mautrix/bridgev2/matrix/mxmain"

	"xmppmatrixbridge/pkg/connector"
)

// Filled at build time with -ldflags "-X main.Tag=... -X main.Commit=... -X main.BuildTime=...".
var (
	Tag       = "unknown"
	Commit    = "unknown"
	BuildTime = "unknown"
)

var m = mxmain.BridgeMain{
	Name:        "xmpp-matrix-bridge",
	Description: "A double-puppeting Matrix-XMPP bridge.",
	Version:     "0.1.0",
	Connector:   &connector.XMPPConnector{},
}

func main() {
	m.InitVersion(Tag, Commit, BuildTime)
	connector.Version = m.Version
	m.Run()
}
