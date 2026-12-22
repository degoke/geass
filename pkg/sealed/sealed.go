// Package sealed encrypts a value to a public key, the way the dashboard does in the browser with WebCrypto, and
// decrypts it with the private key that only the customer's servers hold.
//
// A sealed value is "gsenc1:" and the standard base64 of: the sender's ephemeral P-256 public key (65 bytes,
// uncompressed), a 12-byte nonce, and the AES-256-GCM ciphertext. The AES key is HKDF-SHA256 of the ECDH secret,
// with no salt and with Info followed by the ephemeral public key as info.
package sealed

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

const (
	Prefix  = "gsenc1:"
	Info    = "geass sealed v1"
	pointSz = 65
	nonceSz = 12
)

// IsSealed says whether a value is a sealed one.
func IsSealed(value string) bool { return strings.HasPrefix(value, Prefix) }

// NewKey makes a private key.
func NewKey() (*ecdh.PrivateKey, error) { return ecdh.P256().GenerateKey(rand.Reader) }

// ParsePrivate reads a private key from its 32 bytes.
func ParsePrivate(raw []byte) (*ecdh.PrivateKey, error) { return ecdh.P256().NewPrivateKey(raw) }

// PublicKeyString is the public key as the browser imports it: base64 of the uncompressed point.
func PublicKeyString(key *ecdh.PublicKey) string {
	return base64.StdEncoding.EncodeToString(key.Bytes())
}

// ParsePublic reads a public key written by PublicKeyString.
func ParsePublic(text string) (*ecdh.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, err
	}
	return ecdh.P256().NewPublicKey(raw)
}

// Fingerprint names a public key in a few characters.
func Fingerprint(key *ecdh.PublicKey) string {
	sum := sha256.Sum256(key.Bytes())
	return hex.EncodeToString(sum[:8])
}

func aead(secret, ephemeral []byte) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, secret, nil, Info+string(ephemeral), 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts plaintext to a public key.
func Seal(to *ecdh.PublicKey, plaintext []byte) (string, error) {
	ephemeral, err := NewKey()
	if err != nil {
		return "", err
	}
	secret, err := ephemeral.ECDH(to)
	if err != nil {
		return "", err
	}
	point := ephemeral.PublicKey().Bytes()
	gcm, err := aead(secret, point)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, nonceSz)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := append(append(append([]byte{}, point...), nonce...), gcm.Seal(nil, nonce, plaintext, nil)...)
	return Prefix + base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts a sealed value with the private key.
func Open(key *ecdh.PrivateKey, value string) ([]byte, error) {
	if !IsSealed(value) {
		return nil, errors.New("the value is not sealed")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, Prefix))
	if err != nil {
		return nil, err
	}
	if len(raw) < pointSz+nonceSz+16 {
		return nil, errors.New("the sealed value is too short")
	}
	point, nonce, body := raw[:pointSz], raw[pointSz:pointSz+nonceSz], raw[pointSz+nonceSz:]
	ephemeral, err := ecdh.P256().NewPublicKey(point)
	if err != nil {
		return nil, err
	}
	secret, err := key.ECDH(ephemeral)
	if err != nil {
		return nil, err
	}
	gcm, err := aead(secret, point)
	if err != nil {
		return nil, err
	}
	plaintext, err := gcm.Open(nil, nonce, body, nil)
	if err != nil {
		return nil, errors.New("the value was sealed to another key, or changed")
	}
	return plaintext, nil
}
