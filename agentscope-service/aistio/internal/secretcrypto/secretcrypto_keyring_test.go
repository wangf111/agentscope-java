package secretcrypto

import (
	"errors"
	"testing"
)

func TestKeyRingStrictMasterKeyAndLegacyCompat(t *testing.T) {
	legacyJWT := "legacy-jwt-secret-32-chars-minimum"
	masterKey := "independent-vault-master-key-v1"

	// 1. Without BUILDER_VAULT_MASTER_KEY, new writes MUST fail (no fallback to JWT secret)
	noMaster := NewKeyRing("", legacyJWT)
	if noMaster.HasPrimaryKey() {
		t.Fatalf("expected HasPrimaryKey() == false when master key is empty")
	}
	if _, err := noMaster.Encrypt([]byte("secret-val"), nil); !errors.Is(err, ErrVaultMasterKeyMissing) {
		t.Fatalf("expected ErrVaultMasterKeyMissing, got %v", err)
	}

	// 2. Legacy ciphertext encrypted directly with JWT secret still decrypts with KeyRing
	legacyKey := DeriveKey(legacyJWT)
	legacyCT, err := Encrypt(legacyKey, []byte("legacy-pat-value"), nil)
	if err != nil {
		t.Fatalf("legacy encrypt: %v", err)
	}
	if _, ok := CiphertextKeyID(legacyCT); ok {
		t.Fatalf("legacy ciphertext should not have versioned key id")
	}

	ring := NewKeyRing(masterKey, legacyJWT)
	if !ring.NeedsReencrypt(legacyCT) {
		t.Fatalf("legacy ciphertext must report NeedsReencrypt == true")
	}
	plain, err := ring.Decrypt(legacyCT, nil)
	if err != nil || string(plain) != "legacy-pat-value" {
		t.Fatalf("decrypt legacy ciphertext failed: plain=%q err=%v", string(plain), err)
	}

	// 3. New writes use ASV1 + key ID and report NeedsReencrypt == false
	newCT, err := ring.Encrypt([]byte("new-pat-value"), nil)
	if err != nil {
		t.Fatalf("ring encrypt: %v", err)
	}
	kid, ok := CiphertextKeyID(newCT)
	if !ok || kid != DefaultKeyID {
		t.Fatalf("expected key id %q, got %q (ok=%v)", DefaultKeyID, kid, ok)
	}
	if ring.NeedsReencrypt(newCT) {
		t.Fatalf("fresh ciphertext must report NeedsReencrypt == false")
	}
	plain2, err := ring.Decrypt(newCT, nil)
	if err != nil || string(plain2) != "new-pat-value" {
		t.Fatalf("decrypt versioned ciphertext failed: plain=%q err=%v", string(plain2), err)
	}
}
