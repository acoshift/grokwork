// Package webpush sends notifications to browsers: the message encryption of
// RFC 8291, the server's identity (VAPID, RFC 8292), and the record of which
// device belongs to whom. It has no dependency outside the standard library.
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	recordSize = 4096
	// headerSize is the salt, the record size, the key's length, and the key.
	headerSize = 16 + 4 + 1 + 65
	// MaxPayload is the most that fits in one message: push services need to take
	// only 4096 bytes, and the padding mark and the GCM tag take 17.
	MaxPayload = recordSize - headerSize - 17
)

var b64 = base64.RawURLEncoding

// decodeKey reads base64url with or without padding.
func decodeKey(s string) ([]byte, error) {
	return b64.DecodeString(strings.TrimRight(strings.TrimSpace(s), "="))
}

// checkKeys parses a browser's public key and its authentication secret.
func checkKeys(p256dh, auth string) (*ecdh.PublicKey, []byte, error) {
	raw, err := decodeKey(p256dh)
	if err != nil {
		return nil, nil, errors.New("the device's key is not valid")
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, errors.New("the device's key is not valid")
	}
	secret, err := decodeKey(auth)
	if err != nil || len(secret) != 16 {
		return nil, nil, errors.New("the device's secret is not valid")
	}
	return pub, secret, nil
}

// Encrypt makes the body of one push message that only the browser can read.
func Encrypt(payload []byte, p256dh, auth string) ([]byte, error) {
	pub, secret, err := checkKeys(p256dh, auth)
	if err != nil {
		return nil, err
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return encrypt(payload, pub, secret, key, salt)
}

func encrypt(payload []byte, pub *ecdh.PublicKey, secret []byte, key *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, fmt.Errorf("webpush: payload is %d bytes, over %d", len(payload), MaxPayload)
	}
	shared, err := key.ECDH(pub)
	if err != nil {
		return nil, err
	}
	own := key.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(pub.Bytes()) + string(own)
	ikm, err := hkdf.Key(sha256.New, shared, secret, info, 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, headerSize+len(payload)+17)
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(own)))
	out = append(out, own...)
	// 2 marks the last record (RFC 8188).
	return gcm.Seal(out, nonce, append(payload[:len(payload):len(payload)], 2), nil), nil
}
