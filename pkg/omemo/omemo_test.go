package omemo

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/xml"
	"errors"
	"strings"
	"testing"

	"xmppmatrixbridge/pkg/xmppproto"
)

type testDevice struct {
	jid   string
	store *MemoryStore
	mgr   *Manager
}

func newTestDevice(t *testing.T, jid string) *testDevice {
	t.Helper()
	store := NewMemoryStore()
	mgr := NewManager(store)
	created, err := mgr.Load(context.Background())
	if err != nil || !created {
		t.Fatalf("Load: created=%v err=%v", created, err)
	}
	return &testDevice{jid: jid, store: store, mgr: mgr}
}

func (d *testDevice) addr() Address {
	return Address{JID: d.jid, DeviceID: d.mgr.DeviceID()}
}

// roundTrip marshals v to XML and back, as it would travel over the network.
func roundTrip[T any](t *testing.T, v *T) *T {
	t.Helper()
	data, err := xml.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out T
	if err = xml.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal %s: %v", data, err)
	}
	return &out
}

// bundleItem publishes and fetches a bundle through the PEP item XML.
func bundleItem(t *testing.T, d *testDevice) *xmppproto.OMEMOBundle {
	t.Helper()
	bundle, err := d.mgr.Bundle(context.Background())
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	ps := roundTrip(t, &xmppproto.PubSub{Publish: &xmppproto.PubSubPublish{
		Node:  xmppproto.NodeOMEMOBundlePrefix + "1",
		Items: []xmppproto.PubSubItem{{ID: "current", Bundle: bundle}},
	}})
	return ps.Publish.Items[0].Bundle
}

func sendMessage(t *testing.T, from *testDevice, body []byte, to ...Address) *xmppproto.Message {
	t.Helper()
	enc, encryptedFor, err := from.mgr.Encrypt(context.Background(), body, to)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if len(encryptedFor) != len(to) {
		t.Fatalf("encrypted for %v, want %v", encryptedFor, to)
	}
	return roundTrip(t, &xmppproto.Message{From: from.jid + "/res", Type: "chat", OMEMO: enc})
}

func TestSessionRoundTrip(t *testing.T) {
	ctx := context.Background()
	alice := newTestDevice(t, "alice@example.org")
	bob := newTestDevice(t, "bob@example.org")

	bundle := bundleItem(t, bob)
	if len(bundle.PreKeys) != NumPreKeys {
		t.Fatalf("bundle has %d prekeys", len(bundle.PreKeys))
	}
	if err := alice.mgr.BuildSession(ctx, bob.addr(), bundle); err != nil {
		t.Fatalf("BuildSession: %v", err)
	}

	// The first message starts the session with a prekey.
	msg := sendMessage(t, alice, []byte("hello bob"), bob.addr())
	if len(msg.OMEMO.Header.Keys) != 1 || !msg.OMEMO.Header.Keys[0].IsPreKey() {
		t.Fatalf("expected one prekey key, got %+v", msg.OMEMO.Header.Keys)
	}
	dec, err := bob.mgr.Decrypt(ctx, alice.jid, msg.OMEMO)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if string(dec.Plaintext) != "hello bob" || !dec.NewSession || dec.SenderDevice != alice.addr() {
		t.Fatalf("unexpected result %+v (%q)", dec, dec.Plaintext)
	}
	// The used prekey is gone; refilling brings the count back.
	if keys, _ := bob.store.GetPreKeys(ctx); len(keys) != NumPreKeys-1 {
		t.Fatalf("%d prekeys left", len(keys))
	}
	if added, err := bob.mgr.RefillPreKeys(ctx); err != nil || !added {
		t.Fatalf("RefillPreKeys: %v %v", added, err)
	}
	if keys, _ := bob.store.GetPreKeys(ctx); len(keys) != NumPreKeys {
		t.Fatalf("%d prekeys after refill", len(keys))
	}

	// Bob confirms the session with a key transport message.
	kt := sendMessage(t, bob, nil, alice.addr())
	if kt.OMEMO.Payload != "" || kt.OMEMO.Header.Keys[0].IsPreKey() {
		t.Fatalf("unexpected key transport %+v", kt.OMEMO)
	}
	dec, err = alice.mgr.Decrypt(ctx, bob.jid, kt.OMEMO)
	if err != nil || dec.Plaintext != nil || dec.NewSession {
		t.Fatalf("key transport: %+v %v", dec, err)
	}

	// From now on alice's messages are normal Signal messages.
	for _, text := range []string{"second", "third 🎉"} {
		msg = sendMessage(t, alice, []byte(text), bob.addr())
		if msg.OMEMO.Header.Keys[0].IsPreKey() {
			t.Fatalf("message %q still uses a prekey", text)
		}
		dec, err = bob.mgr.Decrypt(ctx, alice.jid, msg.OMEMO)
		if err != nil || string(dec.Plaintext) != text || dec.Plaintext == nil {
			t.Fatalf("Decrypt %q: %q %v", text, dec.Plaintext, err)
		}
	}

	// A message for another device can't be decrypted here.
	carol := newTestDevice(t, "carol@example.org")
	if err = alice.mgr.BuildSession(ctx, carol.addr(), bundleItem(t, carol)); err != nil {
		t.Fatal(err)
	}
	msg = sendMessage(t, alice, []byte("for carol"), carol.addr())
	if _, err = bob.mgr.Decrypt(ctx, alice.jid, msg.OMEMO); !errors.Is(err, ErrNotForThisDevice) {
		t.Fatalf("expected ErrNotForThisDevice, got %v", err)
	}

	// Encrypting for a device without a session leaves it out.
	enc, encryptedFor, err := alice.mgr.Encrypt(ctx, []byte("x"), []Address{bob.addr(), {JID: "dave@example.org", DeviceID: 42}})
	if err != nil || len(encryptedFor) != 1 || len(enc.Header.Keys) != 1 {
		t.Fatalf("partial Encrypt: %v %v", encryptedFor, err)
	}
	if _, _, err = alice.mgr.Encrypt(ctx, []byte("x"), []Address{{JID: "dave@example.org", DeviceID: 42}}); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expected ErrNoSession, got %v", err)
	}
}

func TestReloadKeepsDevice(t *testing.T) {
	ctx := context.Background()
	alice := newTestDevice(t, "alice@example.org")
	bob := newTestDevice(t, "bob@example.org")
	if err := alice.mgr.BuildSession(ctx, bob.addr(), bundleItem(t, bob)); err != nil {
		t.Fatal(err)
	}
	msg := sendMessage(t, alice, []byte("before restart"), bob.addr())

	// A new manager on the same store is the same device and can decrypt.
	reloaded := NewManager(bob.store)
	if created, err := reloaded.Load(ctx); err != nil || created {
		t.Fatalf("reload: created=%v err=%v", created, err)
	}
	if reloaded.DeviceID() != bob.mgr.DeviceID() || reloaded.Fingerprint() != bob.mgr.Fingerprint() {
		t.Fatal("reloaded device differs")
	}
	dec, err := reloaded.Decrypt(ctx, alice.jid, msg.OMEMO)
	if err != nil || string(dec.Plaintext) != "before restart" {
		t.Fatalf("Decrypt after reload: %v", err)
	}
	fp := reloaded.Fingerprint()
	if len(strings.ReplaceAll(fp, " ", "")) != 64 || strings.Count(fp, " ") != 7 {
		t.Fatalf("unexpected fingerprint format %q", fp)
	}
}

// TestOldClientFormat decrypts the layout of old clients: 16-byte key
// material with the tag at the end of the payload, and a 16-byte IV.
func TestOldClientFormat(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	iv := bytes.Repeat([]byte{9}, 16)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCMWithNonceSize(block, len(iv))
	ct := gcm.Seal(nil, iv, []byte("old style"), nil)
	pt, err := decryptPayload(key, iv, ct)
	if err != nil || string(pt) != "old style" {
		t.Fatalf("decryptPayload: %q %v", pt, err)
	}
	if _, err = decryptPayload(key[:15], iv, ct); err == nil {
		t.Fatal("expected error for bad key length")
	}
}

func TestEncryptedFiles(t *testing.T) {
	data := []byte("a picture, presumably")
	ct, fragment, err := EncryptFile(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(fragment) != 88 {
		t.Fatalf("fragment length %d", len(fragment))
	}
	link, err := MakeAESGCMURL("https://upload.example.org/abc/photo%20one.jpg", fragment)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(link, "aesgcm://upload.example.org/abc/photo%20one.jpg#") {
		t.Fatalf("unexpected link %s", link)
	}
	httpsURL, frag, ok := ParseAESGCMURL(link)
	if !ok || httpsURL != "https://upload.example.org/abc/photo%20one.jpg" || frag != fragment {
		t.Fatalf("ParseAESGCMURL: %q %q %v", httpsURL, frag, ok)
	}
	pt, err := DecryptFile(ct, frag)
	if err != nil || !bytes.Equal(pt, data) {
		t.Fatalf("DecryptFile: %v", err)
	}
	ct[0] ^= 1
	if _, err = DecryptFile(ct, frag); err == nil {
		t.Fatal("tampered file decrypted")
	}
	for _, bad := range []string{"https://x/y#abc", "aesgcm://x/y", "aesgcm://x/y#abc and text"} {
		if _, _, ok := ParseAESGCMURL(bad); ok {
			t.Fatalf("%q parsed as aesgcm URL", bad)
		}
	}
	if _, err = MakeAESGCMURL("http://insecure/x", fragment); err == nil {
		t.Fatal("http upload URL accepted")
	}
}

func TestDeviceLists(t *testing.T) {
	old := &xmppproto.OMEMODeviceList{Devices: []xmppproto.OMEMODevice{
		{ID: "12"}, {ID: "x"}, {ID: "0"}, {ID: "34", Label: "Phone"}, {ID: "12"},
	}}
	ids := DeviceIDs(roundTrip(t, old))
	if len(ids) != 2 || ids[0] != 12 || ids[1] != 34 {
		t.Fatalf("DeviceIDs: %v", ids)
	}
	list := DeviceList(append(ids, 56), old)
	data, _ := xml.Marshal(&xmppproto.PubSubItem{ID: "current", DeviceList: list})
	want := `<PubSubItem id="current"><list xmlns="eu.siacs.conversations.axolotl"><device id="12"></device><device id="34" label="Phone"></device><device id="56"></device></list></PubSubItem>`
	if string(data) != want {
		t.Fatalf("got  %s\nwant %s", data, want)
	}
}
