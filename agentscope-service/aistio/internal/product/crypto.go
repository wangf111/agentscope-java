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

package product

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

// vaultKey derives a 32-byte AES key from BUILDER_VAULT_MASTER_KEY.
// For backward compatibility in unit tests that pass explicit test keys,
// if master is non-empty it derives from master; if master is empty it returns nil
// so new writes never silently fall back to jwtSecret.
func vaultKey(master, _ string) []byte {
	if strings.TrimSpace(master) == "" {
		return nil
	}
	return secretcrypto.DeriveKey(strings.TrimSpace(master))
}

func newVaultKeyRing(master, jwtSecret string) *secretcrypto.KeyRing {
	return secretcrypto.NewKeyRing(master, jwtSecret)
}

func (s *Server) getKeyRing() *secretcrypto.KeyRing {
	if s != nil && s.vaultKeyRing != nil {
		return s.vaultKeyRing
	}
	if s != nil && len(s.vaultKey) > 0 {
		// Unit tests that construct &Server{vaultKey: ...} directly.
		kr := &secretcrypto.KeyRing{
			PrimaryKeyID: secretcrypto.DefaultKeyID,
			PrimaryKey:   s.vaultKey,
			ExtraKeys:    make(map[string][]byte),
		}
		if strings.TrimSpace(s.cfg.JWTSecret) != "" {
			kr.LegacyKey = secretcrypto.DeriveKey(strings.TrimSpace(s.cfg.JWTSecret))
		}
		return kr
	}
	if s != nil {
		return newVaultKeyRing(s.cfg.VaultMasterKey, s.cfg.JWTSecret)
	}
	return newVaultKeyRing("", "")
}

func (s *Server) encryptSecret(plaintext string) ([]byte, error) {
	return s.getKeyRing().Encrypt([]byte(plaintext), nil)
}

func (s *Server) decryptSecret(ciphertext []byte) (string, error) {
	plain, err := s.getKeyRing().Decrypt(ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Server) encryptSecretB64(plaintext string) (string, error) {
	ct, err := s.encryptSecret(plaintext)
	if err != nil {
		return "", err
	}
	return encodeB64(ct), nil
}

func (s *Server) decryptSecretB64(encoded string) (string, error) {
	raw, err := decodeB64(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	return s.decryptSecret(raw)
}

func encryptAESGCM(key []byte, plaintext string) ([]byte, error) {
	return secretcrypto.Encrypt(key, []byte(plaintext), nil)
}

func decryptAESGCM(key []byte, ciphertext []byte) (string, error) {
	plain, err := secretcrypto.Decrypt(key, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func sha256Hex(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return fmt.Sprintf("%x", sum)
}

// encodeB64 is available if callers store ciphertext as text.
func encodeB64(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}

func decodeB64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}
