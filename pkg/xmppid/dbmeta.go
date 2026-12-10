package xmppid

// UserLoginMetadata is stored with each logged in XMPP account.
type UserLoginMetadata struct {
	// Password is kept so the bridge can reconnect. XMPP has no standard
	// long-lived token yet (SASL2 FAST is not supported by the client library).
	Password string `json:"password"`
	// Resource is the resource the bridge asks for, kept stable across reconnects.
	Resource string `json:"resource"`
	// Host and DirectTLS override SRV lookup when set at login.
	Host      string `json:"host,omitempty"`
	DirectTLS bool   `json:"direct_tls,omitempty"`
	// ArchiveID and ArchiveTime (unix milliseconds) are the position in the
	// server's message archive (XEP-0313) up to which messages were bridged,
	// to catch up on the ones received while the bridge was offline.
	ArchiveID   string `json:"archive_id,omitempty"`
	ArchiveTime int64  `json:"archive_time,omitempty"`
}

type PortalMetadata struct {
	// IsMUC marks group chats (XEP-0045 rooms). Not used yet.
	IsMUC bool `json:"is_muc,omitempty"`
}

type GhostMetadata struct {
	// AvatarHash is the XEP-0153 SHA-1 of the contact's vCard photo, as
	// last seen in their presence.
	AvatarHash string `json:"avatar_hash,omitempty"`
}

type MessageMetadata struct {
	// StanzaID is the ID the user's server archive assigned (XEP-0359),
	// used to page the archive from this message when backfilling.
	StanzaID string `json:"stanza_id,omitempty"`
}
