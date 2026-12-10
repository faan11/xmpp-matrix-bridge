package xmppproto

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/xml"
	"sort"
	"strings"
)

// IQ is an <iq/> stanza used for both requests and responses.
// Payload is marshaled as the only child; leave it nil for an empty result.
type IQ struct {
	XMLName xml.Name `xml:"iq"`
	ID      string   `xml:"id,attr,omitempty"`
	From    string   `xml:"from,attr,omitempty"`
	To      string   `xml:"to,attr,omitempty"`
	Type    string   `xml:"type,attr"`
	Payload any
	Error   *StanzaError `xml:"error"`
}

// IncomingIQ is an <iq/> stanza received from the server, decoded with the
// request payloads the bridge answers.
type IncomingIQ struct {
	XMLName xml.Name `xml:"iq"`
	ID      string   `xml:"id,attr"`
	From    string   `xml:"from,attr"`
	To      string   `xml:"to,attr"`
	Type    string   `xml:"type,attr"`

	Ping      *Empty       `xml:"urn:xmpp:ping ping"`
	DiscoInfo *DiscoInfo   `xml:"http://jabber.org/protocol/disco#info query"`
	Roster    *RosterQuery `xml:"jabber:iq:roster query"`
	Version   *Version     `xml:"jabber:iq:version query"`
}

type RosterQuery struct {
	XMLName xml.Name     `xml:"jabber:iq:roster query"`
	Ver     string       `xml:"ver,attr,omitempty"`
	Items   []RosterItem `xml:"item"`
}

type RosterItem struct {
	JID          string   `xml:"jid,attr"`
	Name         string   `xml:"name,attr,omitempty"`
	Subscription string   `xml:"subscription,attr,omitempty"`
	Ask          string   `xml:"ask,attr,omitempty"`
	Groups       []string `xml:"group"`
}

type Version struct {
	XMLName xml.Name `xml:"jabber:iq:version query"`
	Name    string   `xml:"name,omitempty"`
	Version string   `xml:"version,omitempty"`
	OS      string   `xml:"os,omitempty"`
}

type PingRequest struct {
	XMLName xml.Name `xml:"urn:xmpp:ping ping"`
}

type CarbonsEnable struct {
	XMLName xml.Name `xml:"urn:xmpp:carbons:2 enable"`
}

// VCard is the subset of vcard-temp (XEP-0054) the bridge reads.
type VCard struct {
	XMLName  xml.Name    `xml:"vcard-temp vCard"`
	FN       string      `xml:"FN,omitempty"`
	Nickname string      `xml:"NICKNAME,omitempty"`
	Photo    *VCardPhoto `xml:"PHOTO"`
}

type VCardPhoto struct {
	Type   string `xml:"TYPE,omitempty"`
	BinVal string `xml:"BINVAL,omitempty"`
	ExtVal string `xml:"EXTVAL,omitempty"`
}

// DiscoInfo is a service discovery info query or result (XEP-0030).
type DiscoInfo struct {
	XMLName    xml.Name        `xml:"http://jabber.org/protocol/disco#info query"`
	Node       string          `xml:"node,attr,omitempty"`
	Identities []DiscoIdentity `xml:"identity"`
	Features   []DiscoFeature  `xml:"feature"`
	Forms      []DataForm      `xml:"jabber:x:data x"`
}

// DataForm is a XEP-0004 data form, as used in XEP-0128 extended disco info.
type DataForm struct {
	Type   string          `xml:"type,attr"`
	Fields []DataFormField `xml:"field"`
}

type DataFormField struct {
	Var    string   `xml:"var,attr"`
	Type   string   `xml:"type,attr,omitempty"`
	Values []string `xml:"value"`
}

type DiscoIdentity struct {
	Category string `xml:"category,attr"`
	Type     string `xml:"type,attr"`
	Name     string `xml:"name,attr,omitempty"`
	Lang     string `xml:"http://www.w3.org/XML/1998/namespace lang,attr,omitempty"`
}

type DiscoFeature struct {
	Var string `xml:"var,attr"`
}

// HasFeature reports whether the disco#info result lists the feature.
func (di *DiscoInfo) HasFeature(feature string) bool {
	for _, f := range di.Features {
		if f.Var == feature {
			return true
		}
	}
	return false
}

// CapsVer computes the XEP-0115 verification string of a disco#info result
// without data forms.
func (di *DiscoInfo) CapsVer() string {
	ids := make([]string, 0, len(di.Identities))
	for _, id := range di.Identities {
		ids = append(ids, id.Category+"/"+id.Type+"/"+id.Lang+"/"+id.Name)
	}
	sort.Strings(ids)
	features := make([]string, 0, len(di.Features))
	for _, f := range di.Features {
		features = append(features, f.Var)
	}
	sort.Strings(features)
	var sb strings.Builder
	for _, id := range ids {
		sb.WriteString(id)
		sb.WriteByte('<')
	}
	for _, f := range features {
		sb.WriteString(f)
		sb.WriteByte('<')
	}
	sum := sha1.Sum([]byte(sb.String()))
	return base64.StdEncoding.EncodeToString(sum[:])
}
