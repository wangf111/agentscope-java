// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package secretcrypto provides the shared at-rest encryption primitive for
// control-plane secrets that must be recoverable by an authorized user.
package secretcrypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
)

// VersionedMagic prefixes versioned ciphertexts so decryption can route by key ID
// while still remaining backward compatible with legacy unversioned AES-GCM blobs.
var VersionedMagic = []byte("ASV1")

// DefaultKeyID identifies ciphertexts encrypted with BUILDER_VAULT_MASTER_KEY.
const DefaultKeyID = "vmk1"

// ErrVaultMasterKeyMissing is returned when a new write is attempted without
// BUILDER_VAULT_MASTER_KEY configured. Fallback to the JWT secret is forbidden.
var ErrVaultMasterKeyMissing = errors.New("BUILDER_VAULT_MASTER_KEY is not configured; refusing to encrypt secret")

// DeriveKey derives a 32-byte AES key from a deployment-managed master secret.
func DeriveKey(master string) []byte {
	sum := sha256.Sum256([]byte(master))
	return sum[:]
}

// Encrypt uses AES-GCM and prefixes the generated nonce to the ciphertext.
func Encrypt(key, plaintext, additionalData []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, ErrVaultMasterKeyMissing
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, additionalData), nil
}

// Decrypt verifies the optional additional authenticated data before
// returning plaintext.
func Decrypt(key, ciphertext, additionalData []byte) ([]byte, error) {
	if len(key) == 0 {
		return nil, fmt.Errorf("decryption key is empty")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return nil, fmt.Errorf("ciphertext too short")
	}
	nonce := ciphertext[:gcm.NonceSize()]
	return gcm.Open(nil, nonce, ciphertext[gcm.NonceSize():], additionalData)
}

// KeyRing manages versioned encryption with an independent primary master key
// and optional legacy decryption keys (such as the historical JWT secret fallback).
type KeyRing struct {
	PrimaryKeyID string
	PrimaryKey   []byte
	LegacyKey    []byte
	ExtraKeys    map[string][]byte
}

// NewKeyRing builds a KeyRing from BUILDER_VAULT_MASTER_KEY and optional legacy JWT secret.
// New writes always require masterSecret to be non-empty; legacyJWTSecret is only used
// to decrypt pre-existing legacy ciphertexts.
func NewKeyRing(masterSecret, legacyJWTSecret string) *KeyRing {
	kr := &KeyRing{
		PrimaryKeyID: DefaultKeyID,
		ExtraKeys:    make(map[string][]byte),
	}
	if trimmed := strings.TrimSpace(masterSecret); trimmed != "" {
		kr.PrimaryKey = DeriveKey(trimmed)
	}
	if trimmed := strings.TrimSpace(legacyJWTSecret); trimmed != "" {
		kr.LegacyKey = DeriveKey(trimmed)
	}
	return kr
}

// HasPrimaryKey reports whether a primary encryption key is configured for writes.
func (kr *KeyRing) HasPrimaryKey() bool {
	return kr != nil && len(kr.PrimaryKey) > 0
}

// Encrypt seals plaintext using the primary key and wraps it in the ASV1 key-id envelope:
// [4B "ASV1"][1B keyIDLen][keyID bytes][nonce+gcmCiphertext].
func (kr *KeyRing) Encrypt(plaintext, additionalData []byte) ([]byte, error) {
	if !kr.HasPrimaryKey() {
		return nil, ErrVaultMasterKeyMissing
	}
	keyID := strings.TrimSpace(kr.PrimaryKeyID)
	if keyID == "" {
		keyID = DefaultKeyID
	}
	if len(keyID) > 255 {
		return nil, fmt.Errorf("key id too long")
	}
	sealed, err := Encrypt(kr.PrimaryKey, plaintext, additionalData)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(VersionedMagic)+1+len(keyID)+len(sealed))
	out = append(out, VersionedMagic...)
	out = append(out, byte(len(keyID)))
	out = append(out, []byte(keyID)...)
	out = append(out, sealed...)
	return out, nil
}

// CiphertextKeyID returns the key ID and true if ciphertext uses the ASV1 envelope,
// or ("", false) if it is a legacy unversioned AES-GCM blob.
func CiphertextKeyID(ciphertext []byte) (string, bool) {
	if len(ciphertext) < len(VersionedMagic)+2 {
		return "", false
	}
	if !bytes.Equal(ciphertext[:len(VersionedMagic)], VersionedMagic) {
		return "", false
	}
	kidLen := int(ciphertext[len(VersionedMagic)])
	headerLen := len(VersionedMagic) + 1 + kidLen
	if kidLen == 0 || len(ciphertext) <= headerLen {
		return "", false
	}
	return string(ciphertext[len(VersionedMagic)+1 : headerLen]), true
}

// NeedsReencrypt reports whether ciphertext should be re-encrypted with the primary key.
func (kr *KeyRing) NeedsReencrypt(ciphertext []byte) bool {
	if len(ciphertext) == 0 {
		return false
	}
	kid, ok := CiphertextKeyID(ciphertext)
	if !ok {
		return true
	}
	target := strings.TrimSpace(kr.PrimaryKeyID)
	if target == "" {
		target = DefaultKeyID
	}
	return kid != target
}

// Decrypt opens either an ASV1 versioned envelope or a legacy unversioned ciphertext.
func (kr *KeyRing) Decrypt(ciphertext, additionalData []byte) ([]byte, error) {
	if kr == nil {
		return nil, fmt.Errorf("key ring is nil")
	}
	if kid, ok := CiphertextKeyID(ciphertext); ok {
		payload := ciphertext[len(VersionedMagic)+1+len(kid):]
		primaryID := strings.TrimSpace(kr.PrimaryKeyID)
		if primaryID == "" {
			primaryID = DefaultKeyID
		}
		if kid == primaryID && len(kr.PrimaryKey) > 0 {
			return Decrypt(kr.PrimaryKey, payload, additionalData)
		}
		if extra, exists := kr.ExtraKeys[kid]; exists && len(extra) > 0 {
			return Decrypt(extra, payload, additionalData)
		}
		return nil, fmt.Errorf("unknown encryption key id %q", kid)
	}
	// Legacy unversioned AES-GCM blob: try PrimaryKey first, then LegacyKey (JWT secret).
	var lastErr error
	if len(kr.PrimaryKey) > 0 {
		plain, err := Decrypt(kr.PrimaryKey, ciphertext, additionalData)
		if err == nil {
			return plain, nil
		}
		lastErr = err
	}
	if len(kr.LegacyKey) > 0 {
		plain, err := Decrypt(kr.LegacyKey, ciphertext, additionalData)
		if err == nil {
			return plain, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no decryption key available")
}
