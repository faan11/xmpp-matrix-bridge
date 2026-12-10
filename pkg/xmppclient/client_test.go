package xmppclient

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/xml"
	"errors"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/xmppproto"
)

func selfSignedCert(t *testing.T, host string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// testServer is a minimal XMPP server for one client: STARTTLS, SASL PLAIN
// for alice:secret, resource binding, and answers to ping, carbons and roster.
type testServer struct {
	listener net.Listener
	sessions chan *xmpp.Session
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &testServer{listener: l, sessions: make(chan *xmpp.Session, 4)}
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{selfSignedCert(t, "example.org")}}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				session, err := xmpp.ReceiveClientSession(ctx, jid.MustParse("example.org"), conn,
					xmpp.StartTLS(tlsConfig),
					xmpp.SASLServer(func(n *sasl.Negotiator) bool {
						user, pass, _ := n.Credentials()
						return string(user) == "alice" && string(pass) == "secret"
					}, sasl.Plain),
					xmpp.BindResource(),
				)
				if err != nil {
					_ = conn.Close()
					return
				}
				srv.sessions <- session
				_ = session.Serve(xmpp.HandlerFunc(srv.handle))
			}()
		}
	}()
	t.Cleanup(func() { _ = l.Close() })
	return srv
}

func (srv *testServer) handle(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	if start.Name.Local != "iq" {
		return nil
	}
	var iq struct {
		ID      string `xml:"id,attr"`
		From    string `xml:"from,attr"`
		Type    string `xml:"type,attr"`
		Payload struct {
			XMLName xml.Name
		} `xml:",any"`
	}
	if err := xml.NewTokenDecoder(xmlstream.MultiReader(xmlstream.Token(*start), t)).Decode(&iq); err != nil {
		return err
	}
	resp := &xmppproto.IQ{ID: iq.ID, To: iq.From, Type: "result"}
	switch iq.Payload.XMLName {
	case xml.Name{Space: xmppproto.NSPing, Local: "ping"}, xml.Name{Space: xmppproto.NSCarbons, Local: "enable"}:
	case xml.Name{Space: xmppproto.NSRoster, Local: "query"}:
		resp.Payload = &xmppproto.RosterQuery{Items: []xmppproto.RosterItem{{JID: "bob@example.net", Name: "Bob", Subscription: "both"}}}
	default:
		return nil
	}
	return t.Encode(resp)
}

func dialTest(t *testing.T, srv *testServer, password string) (*Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return Dial(ctx, jid.MustParse("alice@example.org"), password, DialConfig{
		Resource:           "bridge",
		Host:               srv.listener.Addr().String(),
		InsecureSkipVerify: true,
	}, Identity{Name: "test", Features: []string{xmppproto.NSReactions}}, zerolog.Nop())
}

func TestClientSession(t *testing.T) {
	srv := startTestServer(t)
	c, err := dialTest(t, srv, "secret")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	server := <-srv.sessions
	if got := c.JID.Bare().String(); got != "alice@example.org" {
		t.Errorf("bound JID = %s", c.JID)
	}

	messages := make(chan *xmppproto.Message, 1)
	served := make(chan error, 1)
	go func() {
		served <- c.Serve(Handlers{Message: func(m *xmppproto.Message) { messages <- m }})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = c.Ping(ctx); err != nil {
		t.Errorf("Ping: %v", err)
	}
	if err = c.EnableCarbons(ctx); err != nil {
		t.Errorf("EnableCarbons: %v", err)
	}
	roster, err := c.FetchRoster(ctx)
	if err != nil || len(roster) != 1 || roster[0].Name != "Bob" {
		t.Errorf("FetchRoster = %+v, %v", roster, err)
	}
	// The server doesn't answer vCard requests: the client must get an error, not hang.
	if _, err = c.FetchVCard(ctx, "bob@example.net"); err == nil {
		t.Error("FetchVCard: expected service-unavailable")
	}

	err = server.Encode(ctx, &xmppproto.Message{
		ID: "m1", From: "bob@example.net/pc", To: c.JID.String(), Type: "chat",
		Bodies: []xmppproto.Body{{Text: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-messages:
		if msg.Text() != "hi" || msg.From != "bob@example.net/pc" || msg.ID != "m1" {
			t.Errorf("unexpected message %+v", msg)
		}
	case <-ctx.Done():
		t.Fatal("message not received")
	}

	// The client must answer disco#info with the features it was given.
	resp, err := server.EncodeIQ(ctx, &xmppproto.IQ{ID: "d1", To: c.JID.String(), Type: "get", Payload: &xmppproto.DiscoInfo{}})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Type string               `xml:"type,attr"`
		Info *xmppproto.DiscoInfo `xml:"http://jabber.org/protocol/disco#info query"`
	}
	if err = xml.NewTokenDecoder(resp).Decode(&result); err != nil {
		t.Fatal(err)
	}
	_ = resp.Close()
	if result.Type != "result" || result.Info == nil || !result.Info.HasFeature(xmppproto.NSReactions) {
		t.Errorf("disco#info result = %+v", result)
	}

	_ = c.Close()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve didn't return after Close")
	}
}

func TestClientBadPassword(t *testing.T) {
	srv := startTestServer(t)
	_, err := dialTest(t, srv, "wrong")
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("expected ErrAuth, got %v", err)
	}
}
