package connector

import (
	"context"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"
)

// Bump the date when the features below change, so clients refetch them.
const capID = "xmppmatrixbridge.capabilities.2026_12_11"

var fileCaps = &event.FileFeatures{
	MimeTypes: map[string]event.CapabilitySupportLevel{
		"*/*": event.CapLevelFullySupported,
	},
	Caption: event.CapLevelPartialSupport,
}

// XMPP has no stickers: they're sent as images, without the sticker's text.
var stickerCaps = &event.FileFeatures{
	MimeTypes: map[string]event.CapabilitySupportLevel{
		"image/*": event.CapLevelPartialSupport,
	},
}

// dmCaps describes 1:1 chats: text with XEP-0393 styling (bold, italic,
// strikethrough, code, code blocks and quotes),
// XEP-0363 files, XEP-0461 replies, XEP-0308 corrections, XEP-0424
// retractions, XEP-0444 reactions, XEP-0333 markers and XEP-0085 typing.
var dmCaps = &event.RoomFeatures{
	ID: capID,
	Formatting: event.FormattingFeatureMap{
		event.FmtBold:          event.CapLevelFullySupported,
		event.FmtItalic:        event.CapLevelFullySupported,
		event.FmtStrikethrough: event.CapLevelFullySupported,
		event.FmtInlineCode:    event.CapLevelFullySupported,
		event.FmtCodeBlock:     event.CapLevelFullySupported,
		event.FmtBlockquote:    event.CapLevelFullySupported,
		event.FmtInlineLink:    event.CapLevelPartialSupport,
		event.FmtUserLink:      event.CapLevelPartialSupport,
		event.FmtUnorderedList: event.CapLevelPartialSupport,
		event.FmtOrderedList:   event.CapLevelPartialSupport,
	},
	File: event.FileFeatureMap{
		event.MsgImage: fileCaps,
		event.MsgVideo: fileCaps,
		event.MsgAudio: fileCaps,
		event.MsgFile:  fileCaps,
		// Voice messages and GIFs are sent as plain audio and video files.
		event.CapMsgVoice:   fileCaps,
		event.CapMsgGIF:     fileCaps,
		event.CapMsgSticker: stickerCaps,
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
