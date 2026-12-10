package xmppproto

import "encoding/xml"

const NSRSM = "http://jabber.org/protocol/rsm" // XEP-0059

// MAMQuery queries a message archive (XEP-0313). Results arrive as messages
// with a <result/> carrying QueryID, followed by the IQ result with MAMFin.
type MAMQuery struct {
	XMLName xml.Name  `xml:"urn:xmpp:mam:2 query"`
	QueryID string    `xml:"queryid,attr,omitempty"`
	Form    *DataForm `xml:"jabber:x:data x"`
	Set     *RSMSet   `xml:"http://jabber.org/protocol/rsm set"`
}

// RSMSet pages through results (XEP-0059). In requests, After pages forward
// from an archive ID and Before backward; a Before pointing to "" asks for
// the last page. In results, First and Last are the IDs at the page edges.
type RSMSet struct {
	Max    int       `xml:"max,omitempty"`
	After  string    `xml:"after,omitempty"`
	Before *string   `xml:"before"`
	First  *RSMFirst `xml:"first"`
	Last   string    `xml:"last,omitempty"`
}

type RSMFirst struct {
	Index *int   `xml:"index,attr"`
	ID    string `xml:",chardata"`
}

type MAMFin struct {
	XMLName  xml.Name `xml:"urn:xmpp:mam:2 fin"`
	Complete bool     `xml:"complete,attr"`
	Set      *RSMSet  `xml:"http://jabber.org/protocol/rsm set"`
}
