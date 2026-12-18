package enbase

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

const ciphertextPrefix = "enc:v1:"

// Cipher performs AES-256-GCM authenticated encryption scoped to a session/tenant
// and bound via AAD to the exact (scope, table, column) tuple.
type Cipher struct {
	masterKey []byte
}

// NewCipher constructs a Cipher from a non-empty master key string.
func NewCipher(masterKey string) (*Cipher, error) {
	if strings.TrimSpace(masterKey) == "" {
		return nil, errors.New("enbase cipher: master key cannot be empty")
	}
	return &Cipher{masterKey: []byte(masterKey)}, nil
}

func (c *Cipher) deriveAES256Key(scope string) []byte {
	mac := hmac.New(sha256.New, c.masterKey)
	mac.Write([]byte("dolfin-enbase-v1:"))
	mac.Write([]byte(scope))
	return mac.Sum(nil) // 32 bytes -> AES-256
}

// EncryptField encrypts plaintext using AES-256-GCM with a fresh 96-bit nonce
// and AAD binding the ciphertext to its exact (scope, table, column).
func (c *Cipher) EncryptField(scope, table, column, plaintext string) (string, error) {
	key := c.deriveAES256Key(scope)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("enbase encrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("enbase encrypt: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("enbase encrypt: failed generating nonce: %w", err)
	}

	aad := buildFieldAAD(scope, table, column)
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), aad)
	return ciphertextPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptField authenticates and decrypts an encoded field value.
func (c *Cipher) DecryptField(scope, table, column, encoded string) (string, error) {
	if !strings.HasPrefix(encoded, ciphertextPrefix) {
		return "", errors.New("enbase decrypt: missing ciphertext version prefix")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, ciphertextPrefix))
	if err != nil {
		return "", fmt.Errorf("enbase decrypt: invalid base64 ciphertext: %w", err)
	}

	key := c.deriveAES256Key(scope)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("enbase decrypt: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("enbase decrypt: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("enbase decrypt: truncated ciphertext")
	}

	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	aad := buildFieldAAD(scope, table, column)
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", fmt.Errorf("enbase decrypt: authentication failed (wrong key, session scope, or tampered ciphertext)")
	}
	return string(plaintext), nil
}

func buildFieldAAD(scope, table, column string) []byte {
	return []byte("dolfin-aad-v1|" + scope + "|" + table + "|" + column)
}
