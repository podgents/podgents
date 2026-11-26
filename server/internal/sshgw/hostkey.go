package sshgw

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"

	"golang.org/x/crypto/ssh"
)

// HostKeyInfo is the public identity clients pin. The private key never leaves the process.
type HostKeyInfo struct {
	Signer      ssh.Signer
	Authorized  string
	Fingerprint string
}

// HostKey derives a stable Ed25519 host key from the instance secret so gateway restarts do not
// change the identity clients pin. The derivation is domain-separated from other uses of the
// same secret; an invalid secret fails closed instead of generating a throwaway key.
func HostKey(encodedSecret string) (HostKeyInfo, error) {
	secret, err := base64.StdEncoding.DecodeString(encodedSecret)
	if err != nil || len(secret) == 0 {
		return HostKeyInfo{}, errors.New("ssh gateway: instance secret is missing or invalid")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("podgents/ssh-host-key/ed25519/v1"))
	seed := mac.Sum(nil)
	if len(seed) != ed25519.SeedSize {
		return HostKeyInfo{}, fmt.Errorf("ssh gateway: derived seed length %d", len(seed))
	}
	key := ed25519.NewKeyFromSeed(seed)
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return HostKeyInfo{}, fmt.Errorf("ssh gateway: host key: %w", err)
	}
	public := signer.PublicKey()
	return HostKeyInfo{
		Signer:      signer,
		Authorized:  string(ssh.MarshalAuthorizedKey(public)),
		Fingerprint: ssh.FingerprintSHA256(public),
	}, nil
}
