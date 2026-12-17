package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const KeySize = 32

// Cipher wraps AES-256-GCM authenticated encryption.
type Cipher struct {
	aead cipher.AEAD
}

// NewCipher creates an AES-256-GCM cipher from a 32-byte key.
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("master key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// Encrypt encrypts plaintext with a fresh random 96-bit nonce.
func (c *Cipher) Encrypt(plaintext []byte) (ciphertext []byte, nonce []byte, err error) {
	nonce = make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext = c.aead.Seal(nil, nonce, plaintext, nil)
	return ciphertext, nonce, nil
}

// Decrypt authenticates and decrypts ciphertext using nonce.
func (c *Cipher) Decrypt(ciphertext, nonce []byte) ([]byte, error) {
	if len(nonce) != c.aead.NonceSize() {
		return nil, fmt.Errorf("invalid nonce length: %d", len(nonce))
	}
	plaintext, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt failed: %w", err)
	}
	return plaintext, nil
}

// DecodeKeyB64 decodes a base64-encoded 32-byte key.
func DecodeKeyB64(b64 string) ([]byte, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" {
		return nil, errors.New("empty master key")
	}
	key, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("decode base64 master key: %w", err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("decoded master key must be %d bytes, got %d", KeySize, len(key))
	}
	return key, nil
}

// LoadOrCreateMasterKey loads the 32-byte master key from MASTER_KEY_B64 if provided,
// otherwise reads keyFilePath (e.g. /data/.master.key), or atomically creates it with mode 0600.
func LoadOrCreateMasterKey(envKeyB64 string, keyFilePath string) ([]byte, bool, error) {
	if strings.TrimSpace(envKeyB64) != "" {
		key, err := DecodeKeyB64(envKeyB64)
		if err != nil {
			return nil, false, err
		}
		return key, false, nil
	}

	if data, err := os.ReadFile(keyFilePath); err == nil {
		if len(data) == KeySize {
			return data, false, nil
		}
		key, err := DecodeKeyB64(string(data))
		if err != nil {
			return nil, false, fmt.Errorf("invalid master key file %s: %w", keyFilePath, err)
		}
		return key, false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, fmt.Errorf("read master key file %s: %w", keyFilePath, err)
	}

	if err := os.MkdirAll(filepath.Dir(keyFilePath), 0o700); err != nil {
		return nil, false, fmt.Errorf("mkdir for master key: %w", err)
	}

	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, false, fmt.Errorf("generate master key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key) + "\n"

	// Create atomically with O_CREATE|O_EXCL and mode 0600 so concurrent startups cannot overwrite.
	f, err := os.OpenFile(keyFilePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			// Another instance wrote it first; read it back.
			data, readErr := os.ReadFile(keyFilePath)
			if readErr != nil {
				return nil, false, readErr
			}
			k, decErr := DecodeKeyB64(string(data))
			return k, false, decErr
		}
		return nil, false, fmt.Errorf("create master key file: %w", err)
	}
	if _, err := f.WriteString(encoded); err != nil {
		_ = f.Close()
		_ = os.Remove(keyFilePath)
		return nil, false, fmt.Errorf("write master key file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("sync master key file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, false, fmt.Errorf("close master key file: %w", err)
	}
	return key, true, nil
}
