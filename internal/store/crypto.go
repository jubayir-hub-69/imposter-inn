package store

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

const byokCipherDomain = "imposter-inn:byok-at-rest:v1"

// BYOKCipher encrypts and decrypts persisted BYOK API keys using AES-256-GCM
// bound with authenticated associated data (wallet address + provider + config ID)
// so ciphertext rows cannot be transplanted across players or providers.
type BYOKCipher struct {
	aead cipher.AEAD
}

func NewBYOKCipher(secret []byte) (*BYOKCipher, error) {
	if len(secret) == 0 {
		return nil, errors.New("encryption secret must not be empty")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(byokCipherDomain))
	derived := mac.Sum(nil) // 32 bytes for AES-256

	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return &BYOKCipher{aead: aead}, nil
}

func byokAAD(walletAddress, provider, configID string) []byte {
	return []byte(strings.TrimSpace(walletAddress) + "|" + strings.ToLower(strings.TrimSpace(provider)) + "|" + strings.TrimSpace(configID))
}

func (c *BYOKCipher) Encrypt(walletAddress, provider, configID, plaintext string) (string, error) {
	if c == nil || c.aead == nil {
		return "", errors.New("byok cipher not initialized")
	}
	clean := strings.TrimSpace(plaintext)
	if clean == "" {
		return "", errors.New("api key is empty")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}
	aad := byokAAD(walletAddress, provider, configID)
	sealed := c.aead.Seal(nonce, nonce, []byte(clean), aad)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

func (c *BYOKCipher) Decrypt(walletAddress, provider, configID, encoded string) (string, error) {
	if c == nil || c.aead == nil {
		return "", errors.New("byok cipher not initialized")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) <= nonceSize {
		return "", errors.New("ciphertext too short")
	}
	nonce := raw[:nonceSize]
	ciphertext := raw[nonceSize:]
	aad := byokAAD(walletAddress, provider, configID)
	plain, err := c.aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", errors.New("decrypt api key failed")
	}
	out := string(plain)
	for i := range plain {
		plain[i] = 0
	}
	return out, nil
}

// MaskAPIKey builds a non-sensitive visual hint for UI display (never revealing the key).
func MaskAPIKey(key string) string {
	k := strings.TrimSpace(key)
	if len(k) <= 8 {
		return "****"
	}
	return "..." + k[len(k)-4:]
}
