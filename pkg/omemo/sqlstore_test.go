package omemo

import (
	"context"
	"os"
	"testing"

	_ "github.com/lib/pq"
	"go.mau.fi/util/dbutil"
)

// testSQLStore runs two devices on SQL stores in the same database.
func testSQLStore(t *testing.T, db *dbutil.Database) {
	ctx := context.Background()
	for range 2 { // the second run must find the schema up to date
		if err := Upgrade(ctx, db); err != nil {
			t.Fatalf("Upgrade: %v", err)
		}
	}
	aliceStore, bobStore := NewSQLStore(db, "alice-login"), NewSQLStore(db, "bob-login")
	alice, bob := NewManager(aliceStore), NewManager(bobStore)
	for _, m := range []*Manager{alice, bob} {
		if created, err := m.Load(ctx); err != nil || !created {
			t.Fatalf("Load: %v %v", created, err)
		}
	}
	aliceAddr := Address{JID: "alice@example.org", DeviceID: alice.DeviceID()}
	bobAddr := Address{JID: "bob@example.org", DeviceID: bob.DeviceID()}
	bundle, err := bob.Bundle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = alice.BuildSession(ctx, bobAddr, bundle); err != nil {
		t.Fatalf("BuildSession: %v", err)
	}
	if devs, err := aliceStore.GetSessionDevices(ctx, bobAddr.JID); err != nil || len(devs) != 1 || devs[0] != bobAddr.DeviceID {
		t.Fatalf("GetSessionDevices: %v %v", devs, err)
	}
	exchange := func(from, to *Manager, fromAddr, toAddr Address, text string) *Decrypted {
		t.Helper()
		enc, _, err := from.Encrypt(ctx, []byte(text), []Address{toAddr})
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		dec, err := to.Decrypt(ctx, fromAddr.JID, enc)
		if err != nil || string(dec.Plaintext) != text {
			t.Fatalf("Decrypt %q: %v", text, err)
		}
		return dec
	}
	if !exchange(alice, bob, aliceAddr, bobAddr, "via sql").NewSession {
		t.Fatal("first message didn't start a session")
	}
	if keys, _ := bobStore.GetPreKeys(ctx); len(keys) != NumPreKeys-1 {
		t.Fatalf("%d prekeys", len(keys))
	}
	if added, err := bob.RefillPreKeys(ctx); err != nil || !added {
		t.Fatalf("RefillPreKeys: %v %v", added, err)
	}
	exchange(bob, alice, bobAddr, aliceAddr, "reply via sql")

	// Everything survives a reload from the database.
	bob2 := NewManager(bobStore)
	if created, err := bob2.Load(ctx); err != nil || created || bob2.DeviceID() != bob.DeviceID() {
		t.Fatalf("reload: %v %v", created, err)
	}
	if _, err = bob2.Bundle(ctx); err != nil {
		t.Fatalf("Bundle after reload: %v", err)
	}
	exchange(alice, bob2, aliceAddr, bobAddr, "after reload")
	if key, err := bobStore.GetIdentity(ctx, aliceAddr); err != nil || len(key) != 33 {
		t.Fatalf("GetIdentity: %x %v", key, err)
	}

	// Reset only deletes bob's data.
	if err = bob2.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if dev, _ := bobStore.GetDevice(ctx); dev != nil {
		t.Fatal("bob's device survived Reset")
	}
	if keys, _ := bobStore.GetPreKeys(ctx); len(keys) != 0 {
		t.Fatal("bob's prekeys survived Reset")
	}
	if dev, _ := aliceStore.GetDevice(ctx); dev == nil {
		t.Fatal("Reset deleted alice's device")
	}
}

// TestSQLStorePostgres needs a database: OMEMO_TEST_POSTGRES=postgres://...
func TestSQLStorePostgres(t *testing.T) {
	uri := os.Getenv("OMEMO_TEST_POSTGRES")
	if uri == "" {
		t.Skip("OMEMO_TEST_POSTGRES not set")
	}
	db, err := dbutil.NewWithDialect(uri, "postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	testSQLStore(t, db)
}
