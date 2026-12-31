// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

func TestDWSCredentialFingerprintChangesWhenTokenRotates(t *testing.T) {
	root := t.TempDir()
	dirs := dwsavatar.UserDirs{
		RootDir:     root,
		ConfigDir:   filepath.Join(root, "config"),
		KeychainDir: filepath.Join(root, "keychain"),
	}
	if err := os.MkdirAll(dirs.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirs.KeychainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirs.ConfigDir, "token.json"), []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirs.KeychainDir, "auth-token.enc"), []byte("old-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := dwsCredentialFingerprint(dirs)
	if before == "" {
		t.Fatal("expected fingerprint for credential files")
	}
	if err := os.WriteFile(filepath.Join(dirs.KeychainDir, "auth-token.enc"), []byte("rotated-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	after := dwsCredentialFingerprint(dirs)
	if after == "" || after == before {
		t.Fatalf("rotated credentials must change fingerprint: before=%s after=%s", before, after)
	}
}

func TestDWSCredentialFingerprintIgnoresRuntimeLogs(t *testing.T) {
	root := t.TempDir()
	dirs := dwsavatar.UserDirs{
		RootDir:     root,
		ConfigDir:   filepath.Join(root, "config"),
		KeychainDir: filepath.Join(root, "keychain"),
	}
	if err := os.MkdirAll(filepath.Join(dirs.ConfigDir, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirs.KeychainDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirs.ConfigDir, "token.json"), []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before := dwsCredentialFingerprint(dirs)
	if err := os.WriteFile(filepath.Join(dirs.ConfigDir, "logs", "dws.log"), []byte("poll ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	after := dwsCredentialFingerprint(dirs)
	if before != after {
		t.Fatal("runtime logs must not trigger credential persistence")
	}
}
