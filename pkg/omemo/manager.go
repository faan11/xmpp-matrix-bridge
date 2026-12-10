// Package omemo implements OMEMO 0.3 (XEP-0384, namespace
// eu.siacs.conversations.axolotl), the end-to-end encryption that
// Conversations, Dino, Gajim and Monal use, on top of the Signal protocol
// implementation in go.mau.fi/libsignal.
//
// The bridge acts as one more OMEMO device of the user's XMPP account: it
// publishes its keys, decrypts the messages that other devices encrypt for
// it, and encrypts messages for the devices of contacts and of the user.
package omemo

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/keys/prekey"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/serialize"
	"go.mau.fi/libsignal/session"
	"go.mau.fi/libsignal/util/keyhelper"
	"go.mau.fi/libsignal/util/optional"

	"xmppmatrixbridge/pkg/xmppproto"
)

// NumPreKeys is how many one-time prekeys the bundle offers. Each new
// session uses one up, and a new one replaces it.
const NumPreKeys = 100

// maxPreKeyID is the largest prekey ID; libsignal treats IDs as 24-bit.
const maxPreKeyID = 0xFFFFFF

var (
	ErrNotLoaded        = errors.New("OMEMO device not loaded")
	ErrNotForThisDevice = errors.New("message is not encrypted for this device")
	ErrNoSession        = errors.New("no OMEMO session with device")
)

// Manager is the OMEMO device of one XMPP account. It is safe for concurrent use.
type Manager struct {
	store  Store
	ser    *serialize.Serializer
	lock   sync.Mutex
	device *Device
	signal *signalStore
}

func NewManager(store Store) *Manager {
	return &Manager{store: store, ser: serialize.NewProtoBufSerializer()}
}

// Load loads the account's device, or creates one with new keys. created
// reports whether it was created. Calling it again does nothing.
func (m *Manager) Load(ctx context.Context) (created bool, err error) {
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device != nil {
		return false, nil
	}
	dev, err := m.store.GetDevice(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to load OMEMO device: %w", err)
	}
	if dev == nil {
		if dev, err = m.createDevice(ctx); err != nil {
			return false, fmt.Errorf("failed to create OMEMO device: %w", err)
		}
		created = true
	}
	if len(dev.IdentityKey) != 32 {
		return false, fmt.Errorf("invalid stored identity key")
	}
	keyPair := ecc.CreateKeyPair(dev.IdentityKey)
	m.device = dev
	m.signal = &signalStore{
		store:    m.store,
		ser:      m.ser,
		identity: identity.NewKeyPair(identity.NewKey(keyPair.PublicKey()), keyPair.PrivateKey()),
		regID:    dev.ID,
	}
	return created, nil
}

// createDevice generates the identity key, a signed prekey and the one-time
// prekeys. The device row is written last, so that an interrupted creation
// is simply done again.
func (m *Manager) createDevice(ctx context.Context) (*Device, error) {
	identityKeyPair, err := keyhelper.GenerateIdentityKeyPair()
	if err != nil {
		return nil, err
	}
	signedPreKey, err := keyhelper.GenerateSignedPreKey(identityKeyPair, 1, m.ser.SignedPreKeyRecord)
	if err != nil {
		return nil, err
	}
	if err = m.store.PutSignedPreKey(ctx, signedPreKey.ID(), encodeSignedPreKey(signedPreKey)); err != nil {
		return nil, err
	}
	priv := identityKeyPair.PrivateKey().Serialize()
	dev := &Device{
		ID:             randomDeviceID(),
		IdentityKey:    priv[:],
		SignedPreKeyID: signedPreKey.ID(),
		NextPreKeyID:   1,
	}
	if err = m.generatePreKeys(ctx, dev, NumPreKeys); err != nil {
		return nil, err
	}
	if err = m.store.PutDevice(ctx, dev); err != nil {
		return nil, err
	}
	return dev, nil
}

func (m *Manager) generatePreKeys(ctx context.Context, dev *Device, count int) error {
	for range count {
		keyPair, err := ecc.GenerateKeyPair()
		if err != nil {
			return err
		}
		id := dev.NextPreKeyID
		if id == 0 || id > maxPreKeyID {
			id = 1
		}
		dev.NextPreKeyID = id + 1
		if err = m.store.PutPreKey(ctx, id, encodePreKey(keyPair)); err != nil {
			return err
		}
	}
	return nil
}

// randomDeviceID returns a device ID in 1..2³¹-1, as OMEMO clients use.
func randomDeviceID() uint32 {
	var b [4]byte
	for {
		_, _ = rand.Read(b[:])
		if id := binary.BigEndian.Uint32(b[:]) & 0x7fffffff; id != 0 {
			return id
		}
	}
}

// Reset deletes the device and all sessions, e.g. when the user logs out.
func (m *Manager) Reset(ctx context.Context) error {
	m.lock.Lock()
	defer m.lock.Unlock()
	m.device = nil
	m.signal = nil
	return m.store.DeleteAll(ctx)
}

// DeviceID returns the device's ID, or 0 if it's not loaded.
func (m *Manager) DeviceID() uint32 {
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return 0
	}
	return m.device.ID
}

// Fingerprint returns the identity key fingerprint as OMEMO clients show it:
// the public key in hex, in groups of 8 digits.
func (m *Manager) Fingerprint() string {
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.signal == nil {
		return ""
	}
	return FormatFingerprint(m.signal.identity.PublicKey().Serialize())
}

// FormatFingerprint formats a serialized public identity key for display.
func FormatFingerprint(key []byte) string {
	if len(key) == 33 && key[0] == ecc.DjbType {
		key = key[1:]
	}
	h := hex.EncodeToString(key)
	var parts []string
	for i := 0; i < len(h); i += 8 {
		parts = append(parts, h[i:min(i+8, len(h))])
	}
	return strings.Join(parts, " ")
}

// RefillPreKeys tops the one-time prekeys up to NumPreKeys after sessions
// used some. It reports whether it added any, in which case the bundle must
// be published again.
func (m *Manager) RefillPreKeys(ctx context.Context) (bool, error) {
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return false, ErrNotLoaded
	}
	existing, err := m.store.GetPreKeys(ctx)
	if err != nil {
		return false, err
	}
	missing := NumPreKeys - len(existing)
	if missing <= 0 {
		return false, nil
	}
	dev := *m.device
	if err = m.generatePreKeys(ctx, &dev, missing); err != nil {
		return false, err
	}
	if err = m.store.PutDevice(ctx, &dev); err != nil {
		return false, err
	}
	m.device = &dev
	return true, nil
}

// Bundle returns the public keys to publish on the device's bundle node.
func (m *Manager) Bundle(ctx context.Context) (*xmppproto.OMEMOBundle, error) {
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return nil, ErrNotLoaded
	}
	spk, err := m.signal.LoadSignedPreKey(ctx, m.device.SignedPreKeyID)
	if err != nil {
		return nil, err
	} else if spk == nil {
		return nil, fmt.Errorf("signed prekey %d not found", m.device.SignedPreKeyID)
	}
	sig := spk.Signature()
	bundle := &xmppproto.OMEMOBundle{
		SignedPreKeyPublic: xmppproto.OMEMOSignedPreKey{
			ID:    strconv.FormatUint(uint64(spk.ID()), 10),
			Value: b64(spk.KeyPair().PublicKey().Serialize()),
		},
		SignedPreKeySignature: b64(sig[:]),
		IdentityKey:           b64(m.signal.identity.PublicKey().Serialize()),
	}
	preKeys, err := m.store.GetPreKeys(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uint32, 0, len(preKeys))
	for id := range preKeys {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		pk, err := decodePreKey(id, preKeys[id], m.ser)
		if err != nil {
			return nil, err
		}
		bundle.PreKeys = append(bundle.PreKeys, xmppproto.OMEMOPreKey{
			ID:    strconv.FormatUint(uint64(id), 10),
			Value: b64(pk.KeyPair().PublicKey().Serialize()),
		})
	}
	return bundle, nil
}

// HasSession reports whether there is a session with the device.
func (m *Manager) HasSession(ctx context.Context, addr Address) (bool, error) {
	m.lock.Lock()
	defer m.lock.Unlock()
	data, err := m.store.GetSession(ctx, addr)
	return data != nil, err
}

// BuildSession starts a session with a device from its published bundle,
// using one of its prekeys at random.
func (m *Manager) BuildSession(ctx context.Context, addr Address, bundle *xmppproto.OMEMOBundle) error {
	parsed, err := parseBundle(addr.DeviceID, bundle)
	if err != nil {
		return fmt.Errorf("invalid bundle: %w", err)
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return ErrNotLoaded
	}
	sa := protocol.NewSignalAddress(addr.JID, addr.DeviceID)
	return session.NewBuilderFromSignal(m.signal, sa, m.ser).ProcessBundle(ctx, parsed)
}

func parseBundle(deviceID uint32, bundle *xmppproto.OMEMOBundle) (*prekey.Bundle, error) {
	identityKey, err := decodePublicKey(bundle.IdentityKey)
	if err != nil {
		return nil, fmt.Errorf("identity key: %w", err)
	}
	signedPreKey, err := decodePublicKey(bundle.SignedPreKeyPublic.Value)
	if err != nil {
		return nil, fmt.Errorf("signed prekey: %w", err)
	}
	signedPreKeyID, err := strconv.ParseUint(strings.TrimSpace(bundle.SignedPreKeyPublic.ID), 10, 32)
	if err != nil {
		return nil, fmt.Errorf("signed prekey ID: %w", err)
	}
	sigBytes, err := decodeB64(bundle.SignedPreKeySignature)
	if err != nil || len(sigBytes) != 64 {
		return nil, fmt.Errorf("invalid signed prekey signature")
	}
	type preKey struct {
		id  uint32
		key ecc.ECPublicKeyable
	}
	var preKeys []preKey
	for _, pk := range bundle.PreKeys {
		id, err := strconv.ParseUint(strings.TrimSpace(pk.ID), 10, 32)
		if err != nil {
			continue
		}
		key, err := decodePublicKey(pk.Value)
		if err != nil {
			continue
		}
		preKeys = append(preKeys, preKey{uint32(id), key})
	}
	if len(preKeys) == 0 {
		return nil, errors.New("no usable prekeys")
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	chosen := preKeys[int(binary.BigEndian.Uint32(b[:])%uint32(len(preKeys)))]
	return prekey.NewBundle(
		0, deviceID,
		optional.NewOptionalUint32(chosen.id), uint32(signedPreKeyID),
		chosen.key, signedPreKey, [64]byte(sigBytes),
		identity.NewKey(identityKey),
	), nil
}

// Encrypt encrypts plaintext for the given devices, which must all have a
// session (see BuildSession). With an empty plaintext it makes a key
// transport message, which carries no text and only moves sessions forward.
// Devices that fail are left out; encryptedFor lists the ones that worked.
func (m *Manager) Encrypt(ctx context.Context, plaintext []byte, devices []Address) (enc *xmppproto.OMEMOEncrypted, encryptedFor []Address, err error) {
	var keyMaterial, iv, payload []byte
	if len(plaintext) == 0 {
		plaintext = nil
		keyMaterial = make([]byte, 32)
		iv = make([]byte, 12)
		_, _ = rand.Read(keyMaterial)
		_, _ = rand.Read(iv)
	} else if keyMaterial, iv, payload, err = encryptPayload(plaintext); err != nil {
		return nil, nil, err
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return nil, nil, ErrNotLoaded
	}
	enc = &xmppproto.OMEMOEncrypted{
		Header: xmppproto.OMEMOHeader{
			SID: strconv.FormatUint(uint64(m.device.ID), 10),
			IV:  b64(iv),
		},
	}
	if plaintext != nil {
		enc.Payload = b64(payload)
	}
	var errs []error
	for _, addr := range devices {
		if exists, err := m.store.GetSession(ctx, addr); err != nil || exists == nil {
			errs = append(errs, fmt.Errorf("%s/%d: %w", addr.JID, addr.DeviceID, ErrNoSession))
			continue
		}
		sa := protocol.NewSignalAddress(addr.JID, addr.DeviceID)
		msg, err := session.NewCipher(session.NewBuilderFromSignal(m.signal, sa, m.ser), sa).Encrypt(ctx, keyMaterial)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s/%d: %w", addr.JID, addr.DeviceID, err))
			continue
		}
		key := xmppproto.OMEMOKey{
			RID:   strconv.FormatUint(uint64(addr.DeviceID), 10),
			Value: b64(msg.Serialize()),
		}
		if msg.Type() == protocol.PREKEY_TYPE {
			key.PreKey = "true"
		}
		enc.Header.Keys = append(enc.Header.Keys, key)
		encryptedFor = append(encryptedFor, addr)
	}
	if len(encryptedFor) == 0 {
		return nil, nil, fmt.Errorf("couldn't encrypt for any device: %w", errors.Join(errs...))
	}
	return enc, encryptedFor, nil
}

// Decrypted is the result of decrypting an OMEMO message.
type Decrypted struct {
	// Plaintext is the message body; nil for key transport messages.
	Plaintext []byte
	// SenderDevice is the address of the device that sent the message.
	SenderDevice Address
	// NewSession is set when the message started a session from our bundle.
	// It used a prekey, so the bundle must be published again, and the sender
	// should get a key transport message to confirm the session.
	NewSession bool
}

// Decrypt decrypts a message from the bare JID sender.
func (m *Manager) Decrypt(ctx context.Context, sender string, enc *xmppproto.OMEMOEncrypted) (*Decrypted, error) {
	sid, err := ParseDeviceID(enc.Header.SID)
	if err != nil {
		return nil, fmt.Errorf("invalid sender device ID: %w", err)
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if m.device == nil {
		return nil, ErrNotLoaded
	}
	var key *xmppproto.OMEMOKey
	for i, k := range enc.Header.Keys {
		if rid, err := ParseDeviceID(k.RID); err == nil && rid == m.device.ID {
			key = &enc.Header.Keys[i]
			break
		}
	}
	if key == nil {
		return nil, ErrNotForThisDevice
	}
	data, err := decodeB64(key.Value)
	if err != nil {
		return nil, fmt.Errorf("invalid key encoding: %w", err)
	}
	res := &Decrypted{SenderDevice: Address{JID: sender, DeviceID: sid}}
	sa := protocol.NewSignalAddress(sender, sid)
	cipher := session.NewCipher(session.NewBuilderFromSignal(m.signal, sa, m.ser), sa)
	var keyMaterial []byte
	if key.IsPreKey() {
		msg, err := protocol.NewPreKeySignalMessageFromBytes(data, m.ser.PreKeySignalMessage, m.ser.SignalMessage)
		if err != nil {
			return nil, fmt.Errorf("invalid prekey message: %w", err)
		}
		if keyMaterial, err = cipher.DecryptMessage(ctx, msg); err != nil {
			return nil, fmt.Errorf("failed to decrypt prekey message: %w", err)
		}
		res.NewSession = true
	} else {
		msg, err := protocol.NewSignalMessageFromBytes(data, m.ser.SignalMessage)
		if err != nil {
			return nil, fmt.Errorf("invalid message: %w", err)
		}
		if keyMaterial, err = cipher.Decrypt(ctx, msg); err != nil {
			return nil, fmt.Errorf("failed to decrypt message: %w", err)
		}
	}
	if strings.TrimSpace(enc.Payload) == "" {
		return res, nil
	}
	iv, err := decodeB64(enc.Header.IV)
	if err != nil {
		return nil, fmt.Errorf("invalid IV encoding: %w", err)
	}
	payload, err := decodeB64(enc.Payload)
	if err != nil {
		return nil, fmt.Errorf("invalid payload encoding: %w", err)
	}
	if res.Plaintext, err = decryptPayload(keyMaterial, iv, payload); err != nil {
		return nil, fmt.Errorf("failed to decrypt payload: %w", err)
	}
	if res.Plaintext == nil {
		res.Plaintext = []byte{}
	}
	return res, nil
}

// ParseDeviceID parses a device ID attribute.
func ParseDeviceID(s string) (uint32, error) {
	id, err := strconv.ParseUint(strings.TrimSpace(s), 10, 32)
	if err != nil {
		return 0, err
	} else if id == 0 {
		return 0, errors.New("device ID 0")
	}
	return uint32(id), nil
}

// DeviceIDs returns the valid device IDs of a device list, without duplicates.
func DeviceIDs(list *xmppproto.OMEMODeviceList) []uint32 {
	if list == nil {
		return nil
	}
	var ids []uint32
	for _, dev := range list.Devices {
		if id, err := ParseDeviceID(dev.ID); err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// DeviceList returns the device list element for the IDs. Labels of devices
// in old are kept.
func DeviceList(ids []uint32, old *xmppproto.OMEMODeviceList) *xmppproto.OMEMODeviceList {
	labels := make(map[uint32]string)
	if old != nil {
		for _, dev := range old.Devices {
			if id, err := ParseDeviceID(dev.ID); err == nil && dev.Label != "" {
				labels[id] = dev.Label
			}
		}
	}
	list := &xmppproto.OMEMODeviceList{}
	for _, id := range ids {
		list.Devices = append(list.Devices, xmppproto.OMEMODevice{
			ID:    strconv.FormatUint(uint64(id), 10),
			Label: labels[id],
		})
	}
	return list
}

func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

func decodeB64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, s)
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	}
	return data, err
}

func decodePublicKey(s string) (ecc.ECPublicKeyable, error) {
	data, err := decodeB64(s)
	if err != nil {
		return nil, err
	}
	switch len(data) {
	case 33:
		return ecc.DecodePoint(data, 0)
	case 32:
		return ecc.NewDjbECPublicKey([32]byte(data)), nil
	default:
		return nil, fmt.Errorf("unexpected key length %d", len(data))
	}
}
