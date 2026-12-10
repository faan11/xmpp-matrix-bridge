package omemo

import (
	"context"
	"maps"
	"slices"
	"sync"
)

// Address is one OMEMO device of an XMPP account.
type Address struct {
	JID      string // bare JID
	DeviceID uint32
}

// Device is the account's own OMEMO device.
type Device struct {
	ID uint32
	// IdentityKey is the Curve25519 private identity key; the public key is derived from it.
	IdentityKey    []byte
	SignedPreKeyID uint32
	NextPreKeyID   uint32
}

// Store persists the OMEMO state of one XMPP account. Records are opaque
// serialized libsignal structures. Getters return nil without an error when
// the record doesn't exist.
type Store interface {
	GetDevice(ctx context.Context) (*Device, error)
	PutDevice(ctx context.Context, dev *Device) error

	GetPreKey(ctx context.Context, id uint32) ([]byte, error)
	GetPreKeys(ctx context.Context) (map[uint32][]byte, error)
	PutPreKey(ctx context.Context, id uint32, record []byte) error
	DeletePreKey(ctx context.Context, id uint32) error

	GetSignedPreKey(ctx context.Context, id uint32) ([]byte, error)
	GetSignedPreKeys(ctx context.Context) (map[uint32][]byte, error)
	PutSignedPreKey(ctx context.Context, id uint32, record []byte) error
	DeleteSignedPreKey(ctx context.Context, id uint32) error

	GetSession(ctx context.Context, addr Address) ([]byte, error)
	GetSessionDevices(ctx context.Context, jid string) ([]uint32, error)
	PutSession(ctx context.Context, addr Address, record []byte) error
	DeleteSession(ctx context.Context, addr Address) error

	// Identity keys of remote devices, as seen when a session was built.
	GetIdentity(ctx context.Context, addr Address) ([]byte, error)
	PutIdentity(ctx context.Context, addr Address, key []byte) error

	// DeleteAll removes all OMEMO state of the account.
	DeleteAll(ctx context.Context) error
}

// MemoryStore is a Store that keeps everything in memory, for tests.
type MemoryStore struct {
	lock          sync.Mutex
	device        *Device
	preKeys       map[uint32][]byte
	signedPreKeys map[uint32][]byte
	sessions      map[Address][]byte
	identities    map[Address][]byte
}

var _ Store = (*MemoryStore)(nil)

func NewMemoryStore() *MemoryStore {
	s := &MemoryStore{}
	s.reset()
	return s
}

func (s *MemoryStore) reset() {
	s.device = nil
	s.preKeys = make(map[uint32][]byte)
	s.signedPreKeys = make(map[uint32][]byte)
	s.sessions = make(map[Address][]byte)
	s.identities = make(map[Address][]byte)
}

func (s *MemoryStore) GetDevice(ctx context.Context) (*Device, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.device == nil {
		return nil, nil
	}
	dev := *s.device
	dev.IdentityKey = slices.Clone(dev.IdentityKey)
	return &dev, nil
}

func (s *MemoryStore) PutDevice(ctx context.Context, dev *Device) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	cp := *dev
	cp.IdentityKey = slices.Clone(dev.IdentityKey)
	s.device = &cp
	return nil
}

func (s *MemoryStore) GetPreKey(ctx context.Context, id uint32) ([]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.preKeys[id]), nil
}

func (s *MemoryStore) GetPreKeys(ctx context.Context) (map[uint32][]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return maps.Clone(s.preKeys), nil
}

func (s *MemoryStore) PutPreKey(ctx context.Context, id uint32, record []byte) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.preKeys[id] = slices.Clone(record)
	return nil
}

func (s *MemoryStore) DeletePreKey(ctx context.Context, id uint32) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.preKeys, id)
	return nil
}

func (s *MemoryStore) GetSignedPreKey(ctx context.Context, id uint32) ([]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.signedPreKeys[id]), nil
}

func (s *MemoryStore) GetSignedPreKeys(ctx context.Context) (map[uint32][]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return maps.Clone(s.signedPreKeys), nil
}

func (s *MemoryStore) PutSignedPreKey(ctx context.Context, id uint32, record []byte) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.signedPreKeys[id] = slices.Clone(record)
	return nil
}

func (s *MemoryStore) DeleteSignedPreKey(ctx context.Context, id uint32) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.signedPreKeys, id)
	return nil
}

func (s *MemoryStore) GetSession(ctx context.Context, addr Address) ([]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.sessions[addr]), nil
}

func (s *MemoryStore) GetSessionDevices(ctx context.Context, jid string) ([]uint32, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	var ids []uint32
	for addr := range s.sessions {
		if addr.JID == jid {
			ids = append(ids, addr.DeviceID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (s *MemoryStore) PutSession(ctx context.Context, addr Address, record []byte) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.sessions[addr] = slices.Clone(record)
	return nil
}

func (s *MemoryStore) DeleteSession(ctx context.Context, addr Address) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.sessions, addr)
	return nil
}

func (s *MemoryStore) GetIdentity(ctx context.Context, addr Address) ([]byte, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return slices.Clone(s.identities[addr]), nil
}

func (s *MemoryStore) PutIdentity(ctx context.Context, addr Address, key []byte) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.identities[addr] = slices.Clone(key)
	return nil
}

func (s *MemoryStore) DeleteAll(ctx context.Context) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.reset()
	return nil
}
