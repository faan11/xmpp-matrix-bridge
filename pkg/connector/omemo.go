package connector

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/random"
	"mellium.im/xmpp/jid"

	"xmppmatrixbridge/pkg/omemo"
	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppproto"
)

const (
	// deviceListTTL is how long a fetched device list is used before fetching
	// it again. Lists of contacts in the roster are also kept up to date by
	// PEP notifications.
	deviceListTTL = time.Hour
	// bundleRetryAfter is how long a device whose bundle couldn't be used is skipped.
	bundleRetryAfter = time.Hour
	omemoIQTimeout   = 20 * time.Second

	// omemoFallbackBody is the body for clients without OMEMO, as Dino sends it.
	omemoFallbackBody = "[This message is OMEMO encrypted]"
)

// omemoState is the OMEMO side of one XMPP account: the bridge is one of the
// account's OMEMO devices.
type omemoState struct {
	mgr *omemo.Manager

	lock          sync.Mutex
	devices       map[string]*deviceList // by bare JID
	failedBundles map[omemo.Address]time.Time

	publishLock sync.Mutex
}

type deviceList struct {
	ids     []uint32
	raw     *xmppproto.OMEMODeviceList
	fetched time.Time
}

func newOMEMOState(store omemo.Store) *omemoState {
	return &omemoState{
		mgr:           omemo.NewManager(store),
		devices:       make(map[string]*deviceList),
		failedBundles: make(map[omemo.Address]time.Time),
	}
}

func (o *omemoState) setDevices(bare string, raw *xmppproto.OMEMODeviceList) []uint32 {
	if raw == nil {
		raw = &xmppproto.OMEMODeviceList{}
	}
	ids := omemo.DeviceIDs(raw)
	o.lock.Lock()
	o.devices[bare] = &deviceList{ids: ids, raw: raw, fetched: time.Now()}
	o.lock.Unlock()
	return ids
}

func (o *omemoState) cachedDevices(bare string) *deviceList {
	o.lock.Lock()
	defer o.lock.Unlock()
	return o.devices[bare]
}

// rememberDevice adds a device that sent us a message, so that replies are
// encrypted even before its device list is fetched.
func (o *omemoState) rememberDevice(bare string, id uint32) {
	o.lock.Lock()
	defer o.lock.Unlock()
	list := o.devices[bare]
	if list == nil {
		o.devices[bare] = &deviceList{ids: []uint32{id}}
	} else if !slices.Contains(list.ids, id) {
		list.ids = append(slices.Clone(list.ids), id)
	}
}

func hasCondition(err error, condition string) bool {
	var stanzaErr *xmppproto.StanzaError
	if !errors.As(err, &stanzaErr) {
		return false
	}
	for _, c := range stanzaErr.Condition {
		if c.Local == condition {
			return true
		}
	}
	return false
}

// omemoLoad loads or creates the bridge's OMEMO device. It runs before the
// initial presence, so that it's ready for the first messages.
func (c *XMPPClient) omemoLoad(ctx context.Context) {
	created, err := c.omemo.mgr.Load(ctx)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Msg("Failed to load OMEMO device: encrypted messages won't be bridged")
		return
	}
	if created {
		zerolog.Ctx(ctx).Info().
			Uint32("device_id", c.omemo.mgr.DeviceID()).
			Str("fingerprint", c.omemo.mgr.Fingerprint()).
			Msg("Created OMEMO device")
	}
}

// omemoPublish makes sure the bridge's device is in the account's device
// list, and publishes its bundle.
func (c *XMPPClient) omemoPublish(ctx context.Context, conn *xmppclient.Client) {
	log := zerolog.Ctx(ctx)
	o := c.omemo
	id := o.mgr.DeviceID()
	if id == 0 {
		return
	}
	o.publishLock.Lock()
	defer o.publishLock.Unlock()
	own := c.JID.Bare().String()
	list, err := c.fetchDeviceList(ctx, conn, own)
	if err != nil {
		log.Err(err).Msg("Failed to fetch own OMEMO device list")
		return
	}
	if !slices.Contains(list.ids, id) {
		ids := append(slices.Clone(list.ids), id)
		if err = c.publishPEP(ctx, conn, xmppproto.NodeOMEMODevices, xmppproto.PubSubItem{
			ID: "current", DeviceList: omemo.DeviceList(ids, list.raw),
		}); err != nil {
			log.Err(err).Msg("Failed to add the bridge to the OMEMO device list")
			return
		}
		o.setDevices(own, omemo.DeviceList(ids, list.raw))
		log.Info().Uint32("device_id", id).Msg("Added the bridge to the account's OMEMO devices")
	}
	if err = c.publishBundle(ctx, conn); err != nil {
		log.Err(err).Msg("Failed to publish OMEMO bundle")
		return
	}
	log.Info().
		Uint32("device_id", id).
		Str("fingerprint", o.mgr.Fingerprint()).
		Interface("account_devices", o.cachedDevices(own).ids).
		Msg("OMEMO is ready")
}

func (c *XMPPClient) publishBundle(ctx context.Context, conn *xmppclient.Client) error {
	if _, err := c.omemo.mgr.RefillPreKeys(ctx); err != nil {
		return fmt.Errorf("failed to generate prekeys: %w", err)
	}
	bundle, err := c.omemo.mgr.Bundle(ctx)
	if err != nil {
		return err
	}
	node := xmppproto.NodeOMEMOBundlePrefix + strconv.FormatUint(uint64(c.omemo.mgr.DeviceID()), 10)
	return c.publishPEP(ctx, conn, node, xmppproto.PubSubItem{ID: "current", Bundle: bundle})
}

// publishPEP publishes an item on one of the account's PEP nodes, readable
// by anyone (contacts must be able to fetch the keys before writing). If the
// server rejects the publish options, it publishes with the node's settings.
func (c *XMPPClient) publishPEP(ctx context.Context, conn *xmppclient.Client, node string, item xmppproto.PubSubItem) error {
	ctx, cancel := context.WithTimeout(ctx, omemoIQTimeout)
	defer cancel()
	req := &xmppproto.PubSub{
		Publish:        &xmppproto.PubSubPublish{Node: node, Items: []xmppproto.PubSubItem{item}},
		PublishOptions: xmppproto.NewPublishOptions("open"),
	}
	err := conn.IQ(ctx, "", "set", req, nil)
	var stanzaErr *xmppproto.StanzaError
	if errors.As(err, &stanzaErr) {
		zerolog.Ctx(ctx).Debug().Err(err).Str("node", node).Msg("Publishing with options failed, retrying without")
		req.PublishOptions = nil
		err = conn.IQ(ctx, "", "set", req, nil)
	}
	return err
}

// fetchDeviceList fetches the OMEMO device list of an account. An account
// without the node has no devices.
func (c *XMPPClient) fetchDeviceList(ctx context.Context, conn *xmppclient.Client, bare string) (*deviceList, error) {
	ctx, cancel := context.WithTimeout(ctx, omemoIQTimeout)
	defer cancel()
	var res xmppproto.PubSub
	err := conn.IQ(ctx, bare, "get", &xmppproto.PubSub{Items: &xmppproto.PubSubItems{Node: xmppproto.NodeOMEMODevices}}, &res)
	var raw *xmppproto.OMEMODeviceList
	if hasCondition(err, "item-not-found") {
		raw = &xmppproto.OMEMODeviceList{}
	} else if err != nil {
		return nil, err
	} else if res.Items != nil && len(res.Items.Items) > 0 {
		raw = res.Items.Items[0].DeviceList
	}
	c.omemo.setDevices(bare, raw)
	return c.omemo.cachedDevices(bare), nil
}

// deviceIDs returns the OMEMO devices of an account, from the cache when it's
// fresh enough. If fetching fails, a stale list is better than none.
func (c *XMPPClient) deviceIDs(ctx context.Context, conn *xmppclient.Client, bare string) ([]uint32, error) {
	cached := c.omemo.cachedDevices(bare)
	if cached != nil && time.Since(cached.fetched) < deviceListTTL {
		return cached.ids, nil
	}
	list, err := c.fetchDeviceList(ctx, conn, bare)
	if err != nil {
		if cached != nil {
			zerolog.Ctx(ctx).Warn().Err(err).Str("jid", bare).Msg("Failed to refresh OMEMO device list, using the old one")
			return cached.ids, nil
		}
		return nil, err
	}
	return list.ids, nil
}

// handlePubSubEvent handles PEP notifications: OMEMO device list changes of
// contacts and of the account itself.
func (c *XMPPClient) handlePubSubEvent(ctx context.Context, msg *xmppproto.Message) {
	items := msg.Event.Items
	if c.omemo == nil || items == nil || items.Node != xmppproto.NodeOMEMODevices {
		return
	}
	from := c.JID.Bare()
	if msg.From != "" {
		parsed, err := jid.Parse(msg.From)
		if err != nil {
			return
		}
		from = parsed.Bare()
	}
	bare := from.String()
	if len(items.Items) == 0 || items.Items[0].DeviceList == nil {
		// A notification without the payload: fetch the list when it's needed.
		c.omemo.lock.Lock()
		delete(c.omemo.devices, bare)
		c.omemo.lock.Unlock()
		return
	}
	ids := c.omemo.setDevices(bare, items.Items[0].DeviceList)
	zerolog.Ctx(ctx).Debug().Str("jid", bare).Interface("device_ids", ids).Msg("OMEMO device list updated")
	if from.Equal(c.JID.Bare()) && c.omemo.mgr.DeviceID() != 0 && !slices.Contains(ids, c.omemo.mgr.DeviceID()) {
		// Another client of the account replaced the list without the bridge.
		if conn := c.conn.Load(); conn != nil {
			go c.omemoPublish(ctx, conn)
		}
	}
}

// decryptIncoming replaces the body of an OMEMO message with the decrypted
// text. It returns false if there is nothing to bridge, as for key transport
// messages. Messages that can't be decrypted get a notice as their body.
func (c *XMPPClient) decryptIncoming(ctx context.Context, msg *xmppproto.Message, from jid.JID, fromMe bool) bool {
	log := zerolog.Ctx(ctx)
	sender := from.Bare().String()
	dec, err := c.omemo.mgr.Decrypt(ctx, sender, msg.OMEMO)
	if err != nil {
		if !msg.HasBody() {
			// Key transport messages for other devices are expected.
			log.Debug().Err(err).Msg("Ignoring OMEMO message without body that can't be decrypted")
			return false
		}
		rids := make([]string, 0, len(msg.OMEMO.Header.Keys))
		for _, k := range msg.OMEMO.Header.Keys {
			rids = append(rids, k.RID)
		}
		log.Warn().Err(err).
			Str("sender", sender).
			Str("sender_device", msg.OMEMO.Header.SID).
			Bool("from_me", fromMe).
			Uint32("bridge_device", c.omemo.mgr.DeviceID()).
			Strs("encrypted_for_devices", rids).
			Msg("Failed to decrypt OMEMO message")
		text := "🔒 This message is encrypted with OMEMO, and the bridge couldn't decrypt it."
		if errors.Is(err, omemo.ErrNotForThisDevice) {
			text = "🔒 This message is encrypted with OMEMO, but not for the bridge: the sender's client " +
				"doesn't know or trust the bridge's device yet. It should work for the next messages."
		}
		msg.Bodies = []xmppproto.Body{{Text: text}}
		msg.Fallbacks = nil
		msg.Undecryptable = true
		return true
	}
	c.omemo.rememberDevice(sender, dec.SenderDevice.DeviceID)
	if dec.NewSession {
		go c.omemoAfterNewSession(ctx, dec.SenderDevice, fromMe)
	}
	if dec.Plaintext == nil {
		return false
	}
	msg.Bodies = []xmppproto.Body{{Text: string(dec.Plaintext)}}
	return true
}

// omemoAfterNewSession replaces the prekey the new session used, and answers
// a contact's device with a key transport message, which completes the
// session so that it stops sending prekey messages.
func (c *XMPPClient) omemoAfterNewSession(ctx context.Context, addr omemo.Address, fromMe bool) {
	log := zerolog.Ctx(ctx).With().Str("jid", addr.JID).Uint32("device_id", addr.DeviceID).Logger()
	conn := c.conn.Load()
	if conn == nil {
		return
	}
	c.omemo.publishLock.Lock()
	err := c.publishBundle(ctx, conn)
	c.omemo.publishLock.Unlock()
	if err != nil {
		log.Err(err).Msg("Failed to publish OMEMO bundle with new prekeys")
	}
	if fromMe {
		return
	}
	enc, _, err := c.omemo.mgr.Encrypt(ctx, nil, []omemo.Address{addr})
	if err != nil {
		log.Err(err).Msg("Failed to create OMEMO key transport message")
		return
	}
	err = conn.Send(ctx, &xmppproto.Message{
		ID:    random.String(16),
		To:    addr.JID,
		Type:  "chat",
		OMEMO: enc,
		Store: &xmppproto.Empty{},
	})
	if err != nil {
		log.Err(err).Msg("Failed to send OMEMO key transport message")
	}
}

// shouldEncrypt reports whether messages to the contact must be encrypted:
// OMEMO is enabled and the contact has OMEMO devices. If the contact uses
// OMEMO but the bridge's device isn't working, it returns an error rather
// than letting the message go out unencrypted.
func (c *XMPPClient) shouldEncrypt(ctx context.Context, conn *xmppclient.Client, contact jid.JID) (bool, error) {
	if c.omemo == nil {
		return false, nil
	}
	ids, err := c.deviceIDs(ctx, conn, contact.Bare().String())
	if err != nil {
		zerolog.Ctx(ctx).Warn().Err(err).Stringer("contact", contact).Msg("Failed to fetch contact's OMEMO devices, sending unencrypted")
		return false, nil
	}
	if len(ids) == 0 {
		return false, nil
	}
	if c.omemo.mgr.DeviceID() == 0 {
		return false, errors.New("the contact uses OMEMO encryption, but the bridge's OMEMO device couldn't be loaded")
	}
	return true, nil
}

// encryptMessage encrypts the body of out for the contact's devices and the
// account's other devices, and replaces it with a placeholder. Attachment
// links must already be aesgcm:// links: OOB data is dropped, as it would
// leak the link.
func (c *XMPPClient) encryptMessage(ctx context.Context, conn *xmppclient.Client, out *xmppproto.Message) error {
	contact, err := jid.Parse(out.To)
	if err != nil {
		return err
	}
	contactBare := contact.Bare().String()
	own := c.JID.Bare().String()
	ownID := c.omemo.mgr.DeviceID()

	var recipients []omemo.Address
	contactIDs, err := c.deviceIDs(ctx, conn, contactBare)
	if err != nil {
		return fmt.Errorf("failed to get the contact's OMEMO devices: %w", err)
	}
	for _, id := range contactIDs {
		recipients = append(recipients, omemo.Address{JID: contactBare, DeviceID: id})
	}
	if contactBare != own {
		ownIDs, err := c.deviceIDs(ctx, conn, own)
		if err != nil {
			zerolog.Ctx(ctx).Warn().Err(err).Msg("Failed to get own OMEMO devices, other clients won't be able to read the message")
		}
		for _, id := range ownIDs {
			if id != ownID {
				recipients = append(recipients, omemo.Address{JID: own, DeviceID: id})
			}
		}
	}
	c.ensureSessions(ctx, conn, recipients)
	enc, encryptedFor, err := c.omemo.mgr.Encrypt(ctx, []byte(out.Text()), recipients)
	if err != nil {
		return fmt.Errorf("OMEMO encryption failed: %w", err)
	}
	if !slices.ContainsFunc(encryptedFor, func(a omemo.Address) bool { return a.JID == contactBare }) {
		return errors.New("couldn't encrypt the message for any of the contact's OMEMO devices")
	}
	out.OMEMO = enc
	out.Bodies = []xmppproto.Body{{Text: omemoFallbackBody}}
	out.Encryption = &xmppproto.EME{Namespace: xmppproto.NSOMEMO, Name: "OMEMO"}
	out.Store = &xmppproto.Empty{}
	out.OOB = nil
	return nil
}

// ensureSessions builds sessions with the devices that don't have one yet,
// from their published bundles. Devices whose bundle is missing or broken are
// skipped for a while.
func (c *XMPPClient) ensureSessions(ctx context.Context, conn *xmppclient.Client, devices []omemo.Address) {
	log := zerolog.Ctx(ctx)
	for _, addr := range devices {
		if ok, err := c.omemo.mgr.HasSession(ctx, addr); err != nil || ok {
			continue
		}
		c.omemo.lock.Lock()
		failedAt, failed := c.omemo.failedBundles[addr]
		c.omemo.lock.Unlock()
		if failed && time.Since(failedAt) < bundleRetryAfter {
			continue
		}
		err := c.buildSession(ctx, conn, addr)
		if err != nil {
			log.Warn().Err(err).Str("jid", addr.JID).Uint32("device_id", addr.DeviceID).Msg("Failed to start OMEMO session with device")
			c.omemo.lock.Lock()
			c.omemo.failedBundles[addr] = time.Now()
			c.omemo.lock.Unlock()
		}
	}
}

func (c *XMPPClient) buildSession(ctx context.Context, conn *xmppclient.Client, addr omemo.Address) error {
	ctx, cancel := context.WithTimeout(ctx, omemoIQTimeout)
	defer cancel()
	node := xmppproto.NodeOMEMOBundlePrefix + strconv.FormatUint(uint64(addr.DeviceID), 10)
	var res xmppproto.PubSub
	if err := conn.IQ(ctx, addr.JID, "get", &xmppproto.PubSub{Items: &xmppproto.PubSubItems{Node: node}}, &res); err != nil {
		return fmt.Errorf("failed to fetch bundle: %w", err)
	}
	if res.Items == nil || len(res.Items.Items) == 0 || res.Items.Items[0].Bundle == nil {
		return errors.New("device has no bundle")
	}
	return c.omemo.mgr.BuildSession(ctx, addr, res.Items.Items[0].Bundle)
}

// omemoLogout removes the bridge from the account's device list, so that
// contacts stop encrypting for it, and deletes its keys.
func (c *XMPPClient) omemoLogout(ctx context.Context) {
	log := zerolog.Ctx(ctx)
	id := c.omemo.mgr.DeviceID()
	if conn := c.conn.Load(); conn != nil && id != 0 {
		own := c.JID.Bare().String()
		list, err := c.fetchDeviceList(ctx, conn, own)
		if err == nil && slices.Contains(list.ids, id) {
			ids := slices.DeleteFunc(slices.Clone(list.ids), func(d uint32) bool { return d == id })
			err = c.publishPEP(ctx, conn, xmppproto.NodeOMEMODevices, xmppproto.PubSubItem{
				ID: "current", DeviceList: omemo.DeviceList(ids, list.raw),
			})
		}
		if err != nil {
			log.Warn().Err(err).Msg("Failed to remove the bridge from the OMEMO device list")
		}
	}
	if err := c.omemo.mgr.Reset(ctx); err != nil {
		log.Err(err).Msg("Failed to delete OMEMO keys")
	}
}
