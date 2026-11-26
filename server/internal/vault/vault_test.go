package vault_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/podgents/podgents/server/internal/vault"
)

func testKey(t *testing.T) string {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(key)
}

func TestSealOpenRoundTrip(t *testing.T) {
	v, err := vault.New(testKey(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	plaintext := []byte("tsk_live_secret_value")
	blob, err := v.Seal(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, plaintext) {
		t.Fatal("ciphertext must not contain plaintext")
	}
	if blob[0] != 1 {
		t.Fatalf("key version prefix = %d, want 1", blob[0])
	}
	got, err := v.Open(blob)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("round trip = %q, want %q", got, plaintext)
	}

	again, err := v.Seal(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(blob, again) {
		t.Fatal("sealing the same plaintext twice must produce different ciphertext (random nonce)")
	}
}

func TestOpenRejectsTamperedOrForeignCiphertext(t *testing.T) {
	v, err := vault.New(testKey(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := v.Seal([]byte("value"))
	if err != nil {
		t.Fatal(err)
	}
	tampered := append([]byte(nil), blob...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := v.Open(tampered); err == nil {
		t.Fatal("tampered ciphertext must be rejected")
	}
	if _, err := v.Open([]byte{1, 2, 3}); err == nil {
		t.Fatal("short ciphertext must be rejected")
	}

	other, err := vault.New(testKey(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(blob); err == nil {
		t.Fatal("ciphertext from another key must be rejected")
	}
	v2, err := vault.New(testKey(t), 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v2.Open(blob); err == nil {
		t.Fatal("key version mismatch must be rejected instead of silently decrypting")
	}
}

func TestNewRejectsWeakKeys(t *testing.T) {
	cases := map[string]string{
		"not base64": "not base64 !",
		"too short":  base64.StdEncoding.EncodeToString([]byte("short")),
		"empty":      "",
	}
	for name, key := range cases {
		if _, err := vault.New(key, 1); err == nil {
			t.Errorf("%s: key must be rejected", name)
		} else if strings.Contains(err.Error(), key) && key != "" {
			t.Errorf("%s: error must not echo the key material", name)
		}
	}
}
