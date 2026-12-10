package connector

import (
	"context"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"
)

// Bump the date when the features below change, so clients refetch them.
const capID = "xmppmatrixbridge.capabilities.2026_12_10"

var fileCaps = &event.FileFeatures{
	MimeTypes: map[string]event.CapabilitySupportLevel{
		"*/*": event.CapLevelFullySupported,
	},
	Caption: event.CapLevelPartialSupport,
}

// dmCaps describes 1:1 chats: plain text bodies (no formatting is sent),
// XEP-0363 files, XEP-0461 replies, XEP-0308 corrections, XEP-0424
// retractions, XEP-0444 reactions, XEP-0333 markers and XEP-0085 typing.
var dmCaps = &event.RoomFeatures{
	ID: capID,
	File: event.FileFeatureMap{
		event.MsgImage: fileCaps,
		event.MsgVideo: fileCaps,
		event.MsgAudio: fileCaps,
		event.MsgFile:  fileCaps,
	},
	LocationMessage:     event.CapLevelPartialSupport,
	Reply:               event.CapLevelFullySupported,
	Edit:                event.CapLevelFullySupported,
	Delete:              event.CapLevelFullySupported,
	Reaction:            event.CapLevelFullySupported,
	ReadReceipts:        true,
	TypingNotifications: true,
}

func (c *XMPPClient) GetCapabilities(ctx context.Context, portal *bridgev2.Portal) *event.RoomFeatures {
	return dmCaps
}
