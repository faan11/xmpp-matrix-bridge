package omemo

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"

	"go.mau.fi/util/dbutil"
)

// VersionTable is the table holding the schema version of the OMEMO tables,
// which live in the bridge's database next to its own.
const VersionTable = "xmpp_omemo_version"

//go:embed upgrades/*.sql
var upgrades embed.FS

var upgradeTable = dbutil.BuildUpgradeTable().WithFSPath(upgrades, "upgrades").Finish()

// Upgrade creates or updates the OMEMO tables.
func Upgrade(ctx context.Context, db *dbutil.Database) error {
	return db.Child(VersionTable, upgradeTable, nil).Upgrade(ctx)
}

// SQLStore is a Store in the bridge's database, for one user login.
type SQLStore struct {
	db      *dbutil.Database
	loginID string
}

var _ Store = (*SQLStore)(nil)

func NewSQLStore(db *dbutil.Database, loginID string) *SQLStore {
	return &SQLStore{db: db, loginID: loginID}
}

func (s *SQLStore) GetDevice(ctx context.Context) (*Device, error) {
	var dev Device
	err := s.db.QueryRow(ctx,
		"SELECT device_id, identity_key, signed_prekey_id, next_prekey_id FROM xmpp_omemo_device WHERE login_id=$1",
		s.loginID,
	).Scan(&dev.ID, &dev.IdentityKey, &dev.SignedPreKeyID, &dev.NextPreKeyID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return &dev, nil
}

func (s *SQLStore) PutDevice(ctx context.Context, dev *Device) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO xmpp_omemo_device (login_id, device_id, identity_key, signed_prekey_id, next_prekey_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (login_id) DO UPDATE SET
			device_id=excluded.device_id, identity_key=excluded.identity_key,
			signed_prekey_id=excluded.signed_prekey_id, next_prekey_id=excluded.next_prekey_id
	`, s.loginID, int64(dev.ID), dev.IdentityKey, int64(dev.SignedPreKeyID), int64(dev.NextPreKeyID))
	return err
}

func (s *SQLStore) getRecord(ctx context.Context, table string, id uint32) ([]byte, error) {
	var record []byte
	err := s.db.QueryRow(ctx, fmt.Sprintf("SELECT record FROM %s WHERE login_id=$1 AND key_id=$2", table), s.loginID, int64(id)).Scan(&record)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return record, err
}

func (s *SQLStore) getRecords(ctx context.Context, table string) (map[uint32][]byte, error) {
	rows, err := s.db.Query(ctx, fmt.Sprintf("SELECT key_id, record FROM %s WHERE login_id=$1", table), s.loginID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make(map[uint32][]byte)
	for rows.Next() {
		var id uint32
		var record []byte
		if err = rows.Scan(&id, &record); err != nil {
			return nil, err
		}
		records[id] = record
	}
	return records, rows.Err()
}

func (s *SQLStore) putRecord(ctx context.Context, table string, id uint32, record []byte) error {
	_, err := s.db.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %s (login_id, key_id, record) VALUES ($1, $2, $3)
		ON CONFLICT (login_id, key_id) DO UPDATE SET record=excluded.record
	`, table), s.loginID, int64(id), record)
	return err
}

func (s *SQLStore) deleteRecord(ctx context.Context, table string, id uint32) error {
	_, err := s.db.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE login_id=$1 AND key_id=$2", table), s.loginID, int64(id))
	return err
}

func (s *SQLStore) GetPreKey(ctx context.Context, id uint32) ([]byte, error) {
	return s.getRecord(ctx, "xmpp_omemo_prekey", id)
}

func (s *SQLStore) GetPreKeys(ctx context.Context) (map[uint32][]byte, error) {
	return s.getRecords(ctx, "xmpp_omemo_prekey")
}

func (s *SQLStore) PutPreKey(ctx context.Context, id uint32, record []byte) error {
	return s.putRecord(ctx, "xmpp_omemo_prekey", id, record)
}

func (s *SQLStore) DeletePreKey(ctx context.Context, id uint32) error {
	return s.deleteRecord(ctx, "xmpp_omemo_prekey", id)
}

func (s *SQLStore) GetSignedPreKey(ctx context.Context, id uint32) ([]byte, error) {
	return s.getRecord(ctx, "xmpp_omemo_signed_prekey", id)
}

func (s *SQLStore) GetSignedPreKeys(ctx context.Context) (map[uint32][]byte, error) {
	return s.getRecords(ctx, "xmpp_omemo_signed_prekey")
}

func (s *SQLStore) PutSignedPreKey(ctx context.Context, id uint32, record []byte) error {
	return s.putRecord(ctx, "xmpp_omemo_signed_prekey", id, record)
}

func (s *SQLStore) DeleteSignedPreKey(ctx context.Context, id uint32) error {
	return s.deleteRecord(ctx, "xmpp_omemo_signed_prekey", id)
}

func (s *SQLStore) GetSession(ctx context.Context, addr Address) ([]byte, error) {
	var record []byte
	err := s.db.QueryRow(ctx,
		"SELECT record FROM xmpp_omemo_session WHERE login_id=$1 AND jid=$2 AND device_id=$3",
		s.loginID, addr.JID, int64(addr.DeviceID),
	).Scan(&record)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return record, err
}

func (s *SQLStore) GetSessionDevices(ctx context.Context, jid string) ([]uint32, error) {
	rows, err := s.db.Query(ctx, "SELECT device_id FROM xmpp_omemo_session WHERE login_id=$1 AND jid=$2 ORDER BY device_id", s.loginID, jid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uint32
	for rows.Next() {
		var id uint32
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *SQLStore) PutSession(ctx context.Context, addr Address, record []byte) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO xmpp_omemo_session (login_id, jid, device_id, record) VALUES ($1, $2, $3, $4)
		ON CONFLICT (login_id, jid, device_id) DO UPDATE SET record=excluded.record
	`, s.loginID, addr.JID, int64(addr.DeviceID), record)
	return err
}

func (s *SQLStore) DeleteSession(ctx context.Context, addr Address) error {
	_, err := s.db.Exec(ctx, "DELETE FROM xmpp_omemo_session WHERE login_id=$1 AND jid=$2 AND device_id=$3", s.loginID, addr.JID, int64(addr.DeviceID))
	return err
}

func (s *SQLStore) GetIdentity(ctx context.Context, addr Address) ([]byte, error) {
	var key []byte
	err := s.db.QueryRow(ctx,
		"SELECT identity_key FROM xmpp_omemo_identity WHERE login_id=$1 AND jid=$2 AND device_id=$3",
		s.loginID, addr.JID, int64(addr.DeviceID),
	).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return key, err
}

func (s *SQLStore) PutIdentity(ctx context.Context, addr Address, key []byte) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO xmpp_omemo_identity (login_id, jid, device_id, identity_key) VALUES ($1, $2, $3, $4)
		ON CONFLICT (login_id, jid, device_id) DO UPDATE SET identity_key=excluded.identity_key
	`, s.loginID, addr.JID, int64(addr.DeviceID), key)
	return err
}

func (s *SQLStore) DeleteAll(ctx context.Context) error {
	return s.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		for _, table := range []string{
			"xmpp_omemo_device", "xmpp_omemo_prekey", "xmpp_omemo_signed_prekey",
			"xmpp_omemo_session", "xmpp_omemo_identity",
		} {
			if _, err := s.db.Exec(ctx, fmt.Sprintf("DELETE FROM %s WHERE login_id=$1", table), s.loginID); err != nil {
				return err
			}
		}
		return nil
	})
}
