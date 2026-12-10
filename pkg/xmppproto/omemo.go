package xmppproto

import "encoding/xml"

const (
	NSPubSub         = "http://jabber.org/protocol/pubsub"
	NSPubSubEvent    = "http://jabber.org/protocol/pubsub#event"
	NSPublishOptions = "http://jabber.org/protocol/pubsub#publish-options"
	NSDataForms      = "jabber:x:data"
	NSEME            = "urn:xmpp:eme:0" // XEP-0380

	// NSOMEMO is the namespace of OMEMO 0.3 (XEP-0384 "legacy" OMEMO), the
	// version that Conversations, Dino, Gajim and Monal use.
	NSOMEMO = "eu.siacs.conversations.axolotl"
	// NodeOMEMODevices is the PEP node listing an account's OMEMO devices.
	NodeOMEMODevices = NSOMEMO + ".devicelist"
	// NodeOMEMOBundlePrefix followed by a device ID is the PEP node with that device's keys.
	NodeOMEMOBundlePrefix = NSOMEMO + ".bundles:"
)

// OMEMOEncrypted is the <encrypted/> element of an OMEMO message. Without a
// payload it is a key transport message, used to set up or confirm sessions.
type OMEMOEncrypted struct {
	Header  OMEMOHeader `xml:"header"`
	Payload string      `xml:"payload,omitempty"`
}

type OMEMOHeader struct {
	// SID is the sender's device ID.
	SID  string     `xml:"sid,attr"`
	Keys []OMEMOKey `xml:"key"`
	IV   string     `xml:"iv"`
}

// OMEMOKey is the message key encrypted for one recipient device (RID).
type OMEMOKey struct {
	RID    string `xml:"rid,attr"`
	PreKey string `xml:"prekey,attr,omitempty"`
	Value  string `xml:",chardata"`
}

// IsPreKey reports whether the key is a PreKeySignalMessage, which starts a new session.
func (k *OMEMOKey) IsPreKey() bool {
	return k.PreKey == "true" || k.PreKey == "1"
}

// EME tells clients without support for the encryption why the body is only
// a placeholder (XEP-0380).
type EME struct {
	Namespace string `xml:"namespace,attr"`
	Name      string `xml:"name,attr,omitempty"`
}

// PubSub is a XEP-0060 request or result, as used for PEP (XEP-0163).
type PubSub struct {
	XMLName        xml.Name        `xml:"http://jabber.org/protocol/pubsub pubsub"`
	Items          *PubSubItems    `xml:"items"`
	Publish        *PubSubPublish  `xml:"publish"`
	PublishOptions *PublishOptions `xml:"publish-options"`
}

type PubSubItems struct {
	Node     string       `xml:"node,attr"`
	MaxItems int          `xml:"max_items,attr,omitempty"`
	Items    []PubSubItem `xml:"item"`
}

type PubSubPublish struct {
	Node  string       `xml:"node,attr"`
	Items []PubSubItem `xml:"item"`
}

// PubSubItem holds the payloads of the nodes the bridge uses.
type PubSubItem struct {
	ID         string           `xml:"id,attr,omitempty"`
	DeviceList *OMEMODeviceList `xml:"eu.siacs.conversations.axolotl list"`
	Bundle     *OMEMOBundle     `xml:"eu.siacs.conversations.axolotl bundle"`
}

type PublishOptions struct {
	Form DataForm `xml:"jabber:x:data x"`
}

// NewPublishOptions returns publish options that set the node's access model.
func NewPublishOptions(accessModel string) *PublishOptions {
	return &PublishOptions{Form: DataForm{
		Type: "submit",
		Fields: []DataFormField{
			{Var: "FORM_TYPE", Type: "hidden", Values: []string{NSPublishOptions}},
			{Var: "pubsub#access_model", Values: []string{accessModel}},
		},
	}}
}

// PubSubEvent is a PEP notification (<event/> in a message).
type PubSubEvent struct {
	Items *PubSubItems `xml:"items"`
}

type OMEMODeviceList struct {
	Devices []OMEMODevice `xml:"device"`
}

type OMEMODevice struct {
	ID    string `xml:"id,attr"`
	Label string `xml:"label,attr,omitempty"`
}

// OMEMOBundle is the public key material of one device. Keys are base64.
type OMEMOBundle struct {
	SignedPreKeyPublic    OMEMOSignedPreKey `xml:"signedPreKeyPublic"`
	SignedPreKeySignature string            `xml:"signedPreKeySignature"`
	IdentityKey           string            `xml:"identityKey"`
	PreKeys               []OMEMOPreKey     `xml:"prekeys>preKeyPublic"`
}

type OMEMOSignedPreKey struct {
	ID    string `xml:"signedPreKeyId,attr"`
	Value string `xml:",chardata"`
}

type OMEMOPreKey struct {
	ID    string `xml:"preKeyId,attr"`
	Value string `xml:",chardata"`
}
