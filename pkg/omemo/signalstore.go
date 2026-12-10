package omemo

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"go.mau.fi/libsignal/ecc"
	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/serialize"
	"go.mau.fi/libsignal/state/record"
	"go.mau.fi/libsignal/state/store"
)

// signalStore adapts a Store to the interfaces of libsignal.
type signalStore struct {
	store    Store
	ser      *serialize.Serializer
	identity *identity.KeyPair
	regID    uint32
}

var _ store.SignalProtocol = (*signalStore)(nil)

// Prekeys are stored as their private key (and, for the signed prekey, the
// signature and timestamp) instead of libsignal's serialized records: those
// don't survive deserialization, which reads the first 32 bytes of the
// 33-byte public key, type byte included.

func encodePreKey(keyPair *ecc.ECKeyPair) []byte {
	priv := keyPair.PrivateKey().Serialize()
	return priv[:]
}

func decodePreKey(id uint32, data []byte, ser *serialize.Serializer) (*record.PreKey, error) {
	if len(data) != 32 {
		return nil, fmt.Errorf("invalid stored prekey %d", id)
	}
	return record.NewPreKey(id, ecc.CreateKeyPair(data), ser.PreKeyRecord), nil
}

func encodeSignedPreKey(rec *record.SignedPreKey) []byte {
	priv := rec.KeyPair().PrivateKey().Serialize()
	sig := rec.Signature()
	data := append(priv[:], sig[:]...)
	return binary.BigEndian.AppendUint64(data, uint64(rec.Timestamp()))
}

func decodeSignedPreKey(id uint32, data []byte, ser *serialize.Serializer) (*record.SignedPreKey, error) {
	if len(data) != 32+64+8 {
		return nil, fmt.Errorf("invalid stored signed prekey %d", id)
	}
	return record.NewSignedPreKey(
		id, int64(binary.BigEndian.Uint64(data[96:])),
		ecc.CreateKeyPair(data[:32]), [64]byte(data[32:96]), ser.SignedPreKeyRecord,
	), nil
}

func toAddress(addr *protocol.SignalAddress) Address {
	return Address{JID: addr.Name(), DeviceID: addr.DeviceID()}
}

func (s *signalStore) GetIdentityKeyPair() *identity.KeyPair {
	return s.identity
}

func (s *signalStore) GetLocalRegistrationID() uint32 {
	return s.regID
}

func (s *signalStore) SaveIdentity(ctx context.Context, address *protocol.SignalAddress, identityKey *identity.Key) error {
	return s.store.PutIdentity(ctx, toAddress(address), identityKey.Serialize())
}

// IsTrustedIdentity trusts every device: the bridge has no way to show
// fingerprints for verification, so it uses blind trust, like OMEMO clients
// do by default before the user verifies anything.
func (s *signalStore) IsTrustedIdentity(ctx context.Context, address *protocol.SignalAddress, identityKey *identity.Key) (bool, error) {
	return true, nil
}

func (s *signalStore) LoadPreKey(ctx context.Context, preKeyID uint32) (*record.PreKey, error) {
	data, err := s.store.GetPreKey(ctx, preKeyID)
	if err != nil || data == nil {
		return nil, err
	}
	return decodePreKey(preKeyID, data, s.ser)
}

func (s *signalStore) StorePreKey(ctx context.Context, preKeyID uint32, preKeyRecord *record.PreKey) error {
	return s.store.PutPreKey(ctx, preKeyID, encodePreKey(preKeyRecord.KeyPair()))
}

func (s *signalStore) ContainsPreKey(ctx context.Context, preKeyID uint32) (bool, error) {
	data, err := s.store.GetPreKey(ctx, preKeyID)
	return data != nil, err
}

func (s *signalStore) RemovePreKey(ctx context.Context, preKeyID uint32) error {
	return s.store.DeletePreKey(ctx, preKeyID)
}

func (s *signalStore) LoadSignedPreKey(ctx context.Context, signedPreKeyID uint32) (*record.SignedPreKey, error) {
	data, err := s.store.GetSignedPreKey(ctx, signedPreKeyID)
	if err != nil || data == nil {
		return nil, err
	}
	return decodeSignedPreKey(signedPreKeyID, data, s.ser)
}

func (s *signalStore) LoadSignedPreKeys(ctx context.Context) ([]*record.SignedPreKey, error) {
	all, err := s.store.GetSignedPreKeys(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]*record.SignedPreKey, 0, len(all))
	for id, data := range all {
		key, err := decodeSignedPreKey(id, data, s.ser)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func (s *signalStore) StoreSignedPreKey(ctx context.Context, signedPreKeyID uint32, rec *record.SignedPreKey) error {
	return s.store.PutSignedPreKey(ctx, signedPreKeyID, encodeSignedPreKey(rec))
}

func (s *signalStore) ContainsSignedPreKey(ctx context.Context, signedPreKeyID uint32) (bool, error) {
	data, err := s.store.GetSignedPreKey(ctx, signedPreKeyID)
	return data != nil, err
}

func (s *signalStore) RemoveSignedPreKey(ctx context.Context, signedPreKeyID uint32) error {
	return s.store.DeleteSignedPreKey(ctx, signedPreKeyID)
}

// LoadSession returns a fresh session record if there is none, as libsignal expects.
func (s *signalStore) LoadSession(ctx context.Context, address *protocol.SignalAddress) (*record.Session, error) {
	data, err := s.store.GetSession(ctx, toAddress(address))
	if err != nil {
		return nil, err
	} else if data == nil {
		return record.NewSession(s.ser.Session, s.ser.State), nil
	}
	return record.NewSessionFromBytes(data, s.ser.Session, s.ser.State)
}

func (s *signalStore) GetSubDeviceSessions(ctx context.Context, name string) ([]uint32, error) {
	return s.store.GetSessionDevices(ctx, name)
}

func (s *signalStore) StoreSession(ctx context.Context, remoteAddress *protocol.SignalAddress, rec *record.Session) error {
	return s.store.PutSession(ctx, toAddress(remoteAddress), rec.Serialize())
}

func (s *signalStore) ContainsSession(ctx context.Context, remoteAddress *protocol.SignalAddress) (bool, error) {
	data, err := s.store.GetSession(ctx, toAddress(remoteAddress))
	return data != nil, err
}

func (s *signalStore) DeleteSession(ctx context.Context, remoteAddress *protocol.SignalAddress) error {
	return s.store.DeleteSession(ctx, toAddress(remoteAddress))
}

func (s *signalStore) DeleteAllSessions(ctx context.Context) error {
	return errors.New("deleting all sessions is not supported")
}

var errNoGroups = errors.New("OMEMO doesn't use Signal group sessions")

func (s *signalStore) StoreSenderKey(ctx context.Context, senderKeyName *protocol.SenderKeyName, keyRecord *groupRecord.SenderKey) error {
	return errNoGroups
}

func (s *signalStore) LoadSenderKey(ctx context.Context, senderKeyName *protocol.SenderKeyName) (*groupRecord.SenderKey, error) {
	return nil, errNoGroups
}
