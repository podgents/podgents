// Package vault implements envelope encryption (AES-256-GCM) for platform-managed secrets.
//
// Constraints:
//   - Plaintext exists only briefly inside the server: encrypted before storage on write, decrypted only when injecting for execution/deployment.
//   - Ciphertext carries its key version and a random nonce; encrypting the same plaintext twice yields different output.
//   - Keys come only from instance config (environment variables), never stored in the repo, returned by any API, or written to logs.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
)

// additionalData binds ciphertext to its purpose and format version, preventing reuse in other fields.
var additionalData = []byte("podgents/secrets/v1")

// ErrInvalidCiphertext means the ciphertext is corrupt, tampered with, or not produced by this instance.
var ErrInvalidCiphertext = errors.New("invalid ciphertext")

// Vault is the encrypter for the current key version. Only one key version is kept for now; the version in the ciphertext allows rotation later.
type Vault struct {
	version int
	aead    cipher.AEAD
}

// New builds an encrypter from a base64-encoded 32-byte key.
func New(encodedKey string, version int) (*Vault, error) {
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil {
		return nil, errors.New("secret encryption key must be valid base64")
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("secret encryption key must be 32 bytes, got %d", len(key))
	}
	if version < 1 {
		return nil, errors.New("secret key version must be positive")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Vault{version: version, aead: aead}, nil
}

// Version returns the current key version, stored alongside ciphertext on write.
func (v *Vault) Version() int { return v.version }

// Seal encrypts plaintext. Output format: version(1 byte) || nonce || ciphertext.
func (v *Vault) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, v.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	sealed := v.aead.Seal(nil, nonce, plaintext, additionalData)
	out := make([]byte, 0, 1+len(nonce)+len(sealed))
	out = append(out, byte(v.version))
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

// Open decrypts the output of Seal. Any corruption returns ErrInvalidCiphertext without leaking internals.
func (v *Vault) Open(blob []byte) ([]byte, error) {
	nonceSize := v.aead.NonceSize()
	if len(blob) < 1+nonceSize+v.aead.Overhead() {
		return nil, ErrInvalidCiphertext
	}
	if int(blob[0]) != v.version {
		return nil, ErrInvalidCiphertext
	}
	nonce := blob[1 : 1+nonceSize]
	plaintext, err := v.aead.Open(nil, nonce, blob[1+nonceSize:], additionalData)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	return plaintext, nil
}
