// Package xmppclient is a small XMPP client built on mellium.im/xmpp for the
// bridge: it dials and authenticates one account, decodes incoming stanzas
// into xmppproto types and hands them to the caller in order, and answers the
// IQ requests every client must answer (ping, disco#info, version, roster pushes).
package xmppclient

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strings"
	"sync"

	"github.com/rs/zerolog"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/dial"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"

	"xmppmatrixbridge/pkg/xmppproto"
)

// DialConfig controls how the client connects.
type DialConfig struct {
	// Resource is the resource to request when binding. The server may assign another.
	Resource string
	// Host overrides SRV lookup with a fixed host or host:port.
	Host string
	// DirectTLS makes Host use implicit TLS (XEP-0368) instead of STARTTLS.
	DirectTLS bool
	// InsecureSkipVerify disables TLS certificate checks. Only for testing.
	InsecureSkipVerify bool
}

// Handlers receive decoded stanzas. They run one at a time, in the order the
// stanzas arrived, on a goroutine that may send stanzas and IQs.
type Handlers struct {
	Message    func(*xmppproto.Message)
	Presence   func(*xmppproto.Presence)
	RosterPush func(xmppproto.RosterItem)
}

// Identity is what the client answers to disco#info and version queries.
type Identity struct {
	Name     string
	Version  string
	Features []string
}

type Client struct {
	// JID is the full JID bound by the server.
	JID jid.JID

	session  *xmpp.Session
	log      zerolog.Logger
	identity Identity
	disco    *xmppproto.DiscoInfo

	queue     *queue
	closeOnce sync.Once

	archiveLock    sync.Mutex
	archiveQueries map[string]*archiveCollector
}

// ErrAuth wraps errors caused by the server refusing the credentials.
var ErrAuth = errors.New("authentication failed")

// Dial connects to the server of addr (a bare JID), authenticates with the
// password and binds a resource.
func Dial(ctx context.Context, addr jid.JID, password string, cfg DialConfig, identity Identity, log zerolog.Logger) (*Client, error) {
	origin := addr.Bare()
	if cfg.Resource != "" {
		var err error
		origin, err = origin.WithResource(cfg.Resource)
		if err != nil {
			return nil, fmt.Errorf("invalid resource: %w", err)
		}
	}
	tlsConfig := &tls.Config{
		ServerName:         origin.Domainpart(),
		MinVersion:         tls.VersionTLS12,
		NextProtos:         []string{"xmpp-client"},
		InsecureSkipVerify: cfg.InsecureSkipVerify,
	}
	conn, err := dialConn(ctx, origin, cfg, tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to connect: %w", err)
	}
	session, err := xmpp.NewClientSession(ctx, origin, conn,
		xmpp.StartTLS(tlsConfig),
		xmpp.SASL("", password, sasl.ScramSha256Plus, sasl.ScramSha1Plus, sasl.ScramSha256, sasl.ScramSha1, sasl.Plain),
		xmpp.BindResource(),
	)
	if err != nil {
		_ = conn.Close()
		if isSASLError(err) {
			return nil, fmt.Errorf("%w: %w", ErrAuth, err)
		}
		return nil, fmt.Errorf("failed to negotiate session: %w", err)
	}
	c := &Client{
		JID:      session.LocalAddr(),
		session:  session,
		log:      log,
		identity: identity,
		queue:    newQueue(),

		archiveQueries: make(map[string]*archiveCollector),
	}
	c.disco = c.buildDisco()
	return c, nil
}

func dialConn(ctx context.Context, origin jid.JID, cfg DialConfig, tlsConfig *tls.Config) (net.Conn, error) {
	if cfg.Host == "" {
		d := dial.Dialer{TLSConfig: tlsConfig}
		return d.Dial(ctx, "tcp", origin)
	}
	hostPort := cfg.Host
	if _, _, err := net.SplitHostPort(hostPort); err != nil {
		if cfg.DirectTLS {
			hostPort = net.JoinHostPort(hostPort, "5223")
		} else {
			hostPort = net.JoinHostPort(hostPort, "5222")
		}
	}
	if cfg.DirectTLS {
		d := tls.Dialer{Config: tlsConfig}
		return d.DialContext(ctx, "tcp", hostPort)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", hostPort)
}

// isSASLError detects SASL <failure/> errors, whose type is internal to mellium.
func isSASLError(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		t := reflect.TypeOf(e)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if strings.HasSuffix(t.PkgPath(), "/internal/saslerr") {
			return true
		}
	}
	return false
}

func (c *Client) buildDisco() *xmppproto.DiscoInfo {
	di := &xmppproto.DiscoInfo{
		Identities: []xmppproto.DiscoIdentity{{Category: "client", Type: "bot", Name: c.identity.Name}},
	}
	features := append([]string{
		xmppproto.NSDiscoInfo, xmppproto.NSPing, xmppproto.NSVersion, xmppproto.NSCaps,
	}, c.identity.Features...)
	seen := make(map[string]struct{}, len(features))
	for _, f := range features {
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		di.Features = append(di.Features, xmppproto.DiscoFeature{Var: f})
	}
	return di
}

// Caps returns the XEP-0115 element to put in outgoing presences.
func (c *Client) Caps(node string) *xmppproto.Caps {
	return &xmppproto.Caps{Hash: "sha-1", Node: node, Ver: c.disco.CapsVer()}
}

// Serve reads stanzas until the session ends and returns why it ended.
func (c *Client) Serve(h Handlers) error {
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		c.runWorker(h)
	}()
	err := c.session.Serve(xmpp.HandlerFunc(c.handleXMPP))
	c.queue.close()
	<-workerDone
	return err
}

func (c *Client) runWorker(h Handlers) {
	for {
		item, ok := c.queue.pop()
		if !ok {
			return
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.log.Error().Any("panic", r).Msg("Panic while handling XMPP stanza")
				}
			}()
			switch evt := item.(type) {
			case *xmppproto.Message:
				if h.Message != nil {
					h.Message(evt)
				}
			case *xmppproto.Presence:
				if h.Presence != nil {
					h.Presence(evt)
				}
			case xmppproto.RosterItem:
				if h.RosterPush != nil {
					h.RosterPush(evt)
				}
			}
		}()
	}
}

// handleXMPP runs on the session's read loop with the stream locked:
// it must not send through the session, only through t.
func (c *Client) handleXMPP(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	// t starts after the start element, but encoding/xml needs to see it to
	// match the end element.
	d := xml.NewTokenDecoder(xmlstream.MultiReader(xmlstream.Token(*start), t))
	switch start.Name.Local {
	case "message":
		var msg xmppproto.Message
		if err := d.Decode(&msg); err != nil {
			c.log.Warn().Err(err).Msg("Failed to decode message stanza")
			return nil
		}
		if isResult, err := c.collectArchiveResult(&msg); isResult {
			if err != nil {
				c.log.Warn().Err(err).Str("from", msg.From).Msg("Dropping archive result")
			}
			return nil
		}
		c.queue.push(&msg)
	case "presence":
		var pres xmppproto.Presence
		if err := d.Decode(&pres); err != nil {
			c.log.Warn().Err(err).Msg("Failed to decode presence stanza")
			return nil
		}
		c.queue.push(&pres)
	case "iq":
		var iq xmppproto.IncomingIQ
		if err := d.Decode(&iq); err != nil {
			c.log.Warn().Err(err).Msg("Failed to decode IQ stanza")
			return nil
		}
		return c.handleIQ(t, &iq)
	}
	return nil
}

func (c *Client) handleIQ(t xmlstream.TokenReadEncoder, iq *xmppproto.IncomingIQ) error {
	result := &xmppproto.IQ{ID: iq.ID, To: iq.From, Type: "result"}
	switch {
	case iq.Type == "get" && iq.Ping != nil:
	case iq.Type == "get" && iq.DiscoInfo != nil:
		info := *c.disco
		info.Node = iq.DiscoInfo.Node
		result.Payload = &info
	case iq.Type == "get" && iq.Version != nil:
		result.Payload = &xmppproto.Version{Name: c.identity.Name, Version: c.identity.Version}
	case iq.Type == "set" && iq.Roster != nil:
		// Roster pushes are only valid from our own account (RFC 6121 § 2.1.6).
		if iq.From != "" && !strings.EqualFold(iq.From, c.JID.Bare().String()) {
			return nil
		}
		for _, item := range iq.Roster.Items {
			c.queue.push(item)
		}
	default:
		// Unanswered get/set IQs get a service-unavailable error from mellium.
		return nil
	}
	return t.Encode(result)
}

// Close ends the session; Serve returns once the server closes its stream.
func (c *Client) Close() error {
	var err error
	c.closeOnce.Do(func() {
		err = c.session.Close()
		if conn := c.session.Conn(); conn != nil {
			_ = conn.Close()
		}
	})
	return err
}

// Send marshals v (a xmppproto.Message, Presence or similar) and sends it.
func (c *Client) Send(ctx context.Context, v any) error {
	return c.session.Encode(ctx, v)
}

// IQ sends an IQ request and decodes the first child of the result into
// result (which may be nil). Error responses are returned as *xmppproto.StanzaError.
func (c *Client) IQ(ctx context.Context, to, typ string, payload, result any) error {
	iq := stanza.IQ{Type: stanza.IQType(typ)}
	if to != "" {
		var err error
		iq.To, err = jid.Parse(to)
		if err != nil {
			return fmt.Errorf("invalid IQ target: %w", err)
		}
	}
	resp, err := c.session.EncodeIQElement(ctx, payload, iq)
	if err != nil {
		return err
	}
	if resp == nil {
		return fmt.Errorf("no response to IQ")
	}
	defer resp.Close()
	d := xml.NewTokenDecoder(resp)
	tok, err := d.Token()
	if err != nil {
		return fmt.Errorf("failed to read IQ response: %w", err)
	}
	start, ok := tok.(xml.StartElement)
	if !ok {
		return fmt.Errorf("unexpected token %T in IQ response", tok)
	}
	var respType string
	for _, a := range start.Attr {
		if a.Name.Local == "type" {
			respType = a.Value
		}
	}
	if respType == "error" {
		var errResp struct {
			Error *xmppproto.StanzaError `xml:"error"`
		}
		if err = d.DecodeElement(&errResp, &start); err != nil {
			return fmt.Errorf("failed to decode IQ error: %w", err)
		}
		if errResp.Error == nil {
			return &xmppproto.StanzaError{Type: "cancel", Condition: []xml.Name{{Local: "undefined-condition"}}}
		}
		return errResp.Error
	}
	for {
		tok, err = d.Token()
		if err != nil {
			return fmt.Errorf("failed to read IQ response: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if result == nil {
				if err = d.Skip(); err != nil {
					return err
				}
				continue
			}
			if err = d.DecodeElement(result, &t); err != nil {
				return fmt.Errorf("failed to decode IQ result: %w", err)
			}
			result = nil
		case xml.EndElement:
			return nil
		}
	}
}

// Ping sends a XEP-0199 ping to the user's server.
func (c *Client) Ping(ctx context.Context) error {
	return c.IQ(ctx, c.JID.Domainpart(), "get", &xmppproto.PingRequest{}, nil)
}

// EnableCarbons asks the server to copy messages sent and received by the
// account's other clients to this one (XEP-0280).
func (c *Client) EnableCarbons(ctx context.Context) error {
	return c.IQ(ctx, "", "set", &xmppproto.CarbonsEnable{}, nil)
}

// FetchRoster returns the account's contact list.
func (c *Client) FetchRoster(ctx context.Context) ([]xmppproto.RosterItem, error) {
	var roster xmppproto.RosterQuery
	err := c.IQ(ctx, "", "get", &xmppproto.RosterQuery{}, &roster)
	return roster.Items, err
}

// FetchVCard returns the vcard-temp of a bare JID.
func (c *Client) FetchVCard(ctx context.Context, bare string) (*xmppproto.VCard, error) {
	var vcard xmppproto.VCard
	err := c.IQ(ctx, bare, "get", &xmppproto.VCard{}, &vcard)
	if err != nil {
		return nil, err
	}
	return &vcard, nil
}

// DiscoInfo queries the features of an entity.
func (c *Client) DiscoInfo(ctx context.Context, to string) (*xmppproto.DiscoInfo, error) {
	var info xmppproto.DiscoInfo
	err := c.IQ(ctx, to, "get", &xmppproto.DiscoInfo{}, &info)
	if err != nil {
		return nil, err
	}
	return &info, nil
}
