package crypto

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCipherEncryptDecrypt(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, KeySize)
	c, err := NewCipher(key)
	if err != nil {
		t.Fatalf("NewCipher failed: %v", err)
	}

	plain := []byte("super-secret-smtp-auth-code")
	ct, nonce, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if bytes.Equal(ct, plain) {
		t.Fatalf("ciphertext must not equal plaintext")
	}

	got, err := c.Decrypt(ct, nonce)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("Decrypt mismatch: got %q want %q", got, plain)
	}

	// Tamper detection
	ctTampered := append([]byte(nil), ct...)
	ctTampered[0] ^= 0xff
	if _, err := c.Decrypt(ctTampered, nonce); err == nil {
		t.Fatalf("expected error on tampered ciphertext")
	}

	// Wrong key fails
	otherKey := bytes.Repeat([]byte{0x24}, KeySize)
	c2, _ := NewCipher(otherKey)
	if _, err := c2.Decrypt(ct, nonce); err == nil {
		t.Fatalf("expected error with wrong key")
	}
}

func TestLoadOrCreateMasterKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, ".master.key")

	// First call creates the key file
	k1, created, err := LoadOrCreateMasterKey("", keyPath)
	if err != nil {
		t.Fatalf("first LoadOrCreateMasterKey failed: %v", err)
	}
	if !created {
		t.Fatalf("expected created=true on first call")
	}
	if len(k1) != KeySize {
		t.Fatalf("expected %d bytes, got %d", KeySize, len(k1))
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(keyPath)
		if err != nil {
			t.Fatalf("stat key file: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected perm 0600, got %o", info.Mode().Perm())
		}
	}

	// Second call reloads the exact same key
	k2, created2, err := LoadOrCreateMasterKey("", keyPath)
	if err != nil {
		t.Fatalf("second LoadOrCreateMasterKey failed: %v", err)
	}
	if created2 {
		t.Fatalf("expected created=false on reload")
	}
	if !bytes.Equal(k1, k2) {
		t.Fatalf("reloaded key does not match created key")
	}

	// Explicit env key overrides file
	envRaw := bytes.Repeat([]byte{0x7a}, KeySize)
	envB64 := base64.StdEncoding.EncodeToString(envRaw)
	k3, created3, err := LoadOrCreateMasterKey(envB64, keyPath)
	if err != nil {
		t.Fatalf("env LoadOrCreateMasterKey failed: %v", err)
	}
	if created3 {
		t.Fatalf("expected created=false when env provided")
	}
	if !bytes.Equal(k3, envRaw) {
		t.Fatalf("env key mismatch")
	}
}
