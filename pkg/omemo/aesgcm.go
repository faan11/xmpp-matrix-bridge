package omemo

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const gcmTagSize = 16

// encryptPayload encrypts a message body with AES-128-GCM as OMEMO 0.3 does:
// the key material sent to each device is the key followed by the GCM tag.
func encryptPayload(plaintext []byte) (keyMaterial, iv, payload []byte, err error) {
	key := make([]byte, 16)
	iv = make([]byte, 12)
	if _, err = rand.Read(key); err != nil {
		return
	}
	if _, err = rand.Read(iv); err != nil {
		return
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return
	}
	sealed := gcm.Seal(nil, iv, plaintext, nil)
	payload = sealed[:len(sealed)-gcmTagSize]
	keyMaterial = append(key, sealed[len(sealed)-gcmTagSize:]...)
	return keyMaterial, iv, payload, nil
}

// decryptPayload reverses encryptPayload. It also accepts the 16-byte key
// material of old clients, which append the tag to the payload instead, and
// their 16-byte IVs.
func decryptPayload(keyMaterial, iv, payload []byte) ([]byte, error) {
	var key, ciphertext []byte
	switch len(keyMaterial) {
	case 32:
		key = keyMaterial[:16]
		ciphertext = append(append([]byte{}, payload...), keyMaterial[16:]...)
	case 16:
		key = keyMaterial
		ciphertext = payload
	default:
		return nil, fmt.Errorf("unexpected key length %d", len(keyMaterial))
	}
	if len(iv) != 12 && len(iv) != 16 {
		return nil, fmt.Errorf("unexpected IV length %d", len(iv))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, iv, ciphertext, nil)
}

// AESGCMScheme is the URL scheme of files encrypted for OMEMO chats (XEP-0454).
const AESGCMScheme = "aesgcm"

// EncryptFile encrypts a file to upload for an OMEMO chat with AES-256-GCM,
// the tag appended. The returned fragment goes after the # of the aesgcm:// URL.
func EncryptFile(data []byte) (ciphertext []byte, fragment string, err error) {
	key := make([]byte, 32)
	iv := make([]byte, 12)
	if _, err = rand.Read(key); err != nil {
		return
	}
	if _, err = rand.Read(iv); err != nil {
		return
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return
	}
	return gcm.Seal(nil, iv, data, nil), hex.EncodeToString(iv) + hex.EncodeToString(key), nil
}

// DecryptFile decrypts a file downloaded from an aesgcm:// URL. The fragment
// is the hex IV (12 or, from old clients, 16 bytes) followed by the 32-byte key.
func DecryptFile(data []byte, fragment string) ([]byte, error) {
	raw, err := hex.DecodeString(fragment)
	if err != nil {
		return nil, fmt.Errorf("invalid key in URL: %w", err)
	}
	ivLen := len(raw) - 32
	if ivLen != 12 && ivLen != 16 {
		return nil, fmt.Errorf("unexpected key and IV length %d", len(raw))
	}
	block, err := aes.NewCipher(raw[ivLen:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, ivLen)
	if err != nil {
		return nil, err
	}
	if len(data) < gcmTagSize {
		return nil, errors.New("file too short")
	}
	return gcm.Open(nil, raw[:ivLen], data, nil)
}

// ParseAESGCMURL splits an aesgcm:// URL into the https:// URL to download
// and the fragment with the key. ok is false if s is not such a URL.
func ParseAESGCMURL(s string) (httpsURL, fragment string, ok bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, AESGCMScheme+"://") || strings.ContainsAny(s, " \n\t") {
		return "", "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Fragment == "" || u.Host == "" {
		return "", "", false
	}
	fragment = u.Fragment
	u.Scheme = "https"
	u.Fragment = ""
	u.RawFragment = ""
	return u.String(), fragment, true
}

// MakeAESGCMURL turns the https:// URL of an uploaded encrypted file into
// the aesgcm:// URL to send.
func MakeAESGCMURL(httpsURL, fragment string) (string, error) {
	u, err := url.Parse(httpsURL)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" {
		return "", fmt.Errorf("upload URL is not https: %s", httpsURL)
	}
	u.Scheme = AESGCMScheme
	u.Fragment = ""
	return u.String() + "#" + fragment, nil
}
