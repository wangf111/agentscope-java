package product

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

func TestM1StrictMasterKeyAndChannelMCPEncryption(t *testing.T) {
	legacyJWT := "test-legacy-jwt-secret-for-compat"
	masterKey := "test-independent-vault-master-key"

	// 1. Server without BUILDER_VAULT_MASTER_KEY refuses new encryption writes
	sNoMaster := &Server{
		cfg:          Config{JWTSecret: legacyJWT},
		vaultKeyRing: newVaultKeyRing("", legacyJWT),
	}
	if _, err := sNoMaster.encryptSecret("my-pat"); !errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
		t.Fatalf("expected ErrVaultMasterKeyMissing, got %v", err)
	}

	// 2. Server with BUILDER_VAULT_MASTER_KEY decrypts legacy JWT ciphertext and writes ASV1
	s := &Server{
		cfg:          Config{JWTSecret: legacyJWT, VaultMasterKey: masterKey},
		vaultKeyRing: newVaultKeyRing(masterKey, legacyJWT),
	}
	legacyCT, err := encryptAESGCM(secretcrypto.DeriveKey(legacyJWT), "old-secret-token")
	if err != nil {
		t.Fatalf("encrypt legacy: %v", err)
	}
	if dec, err := s.decryptSecret(legacyCT); err != nil || dec != "old-secret-token" {
		t.Fatalf("decrypt legacy failed: %q %v", dec, err)
	}

	// 3. Channel properties split & encrypt: appKey, clientId, appSecret all moved out of properties_json
	cleanProps, secCT, err := s.splitEncryptChannelProperties(map[string]any{
		"appKey":         "ding-app-key-123",
		"appSecret":      "ding-app-secret-456",
		"clientId":       "ding-client-id-789",
		"allowGroupChat": true,
	})
	if err != nil {
		t.Fatalf("splitEncryptChannelProperties: %v", err)
	}
	for _, secret := range []string{"ding-app-key-123", "ding-app-secret-456", "ding-client-id-789"} {
		if strings.Contains(cleanProps, secret) {
			t.Fatalf("clean properties_json leaked secret %q: %s", secret, cleanProps)
		}
	}
	ch := channelRow{ChannelID: "ch-1", Type: "dingtalk", PropertiesJSON: &cleanProps, SecretsCiphertext: secCT}
	masked := s.channelDetailJSON(ch, true)
	maskedJSON := mustJSON(masked)
	for _, secret := range []string{"ding-app-key-123", "ding-app-secret-456", "ding-client-id-789"} {
		if strings.Contains(maskedJSON, secret) {
			t.Fatalf("masked channel response leaked secret %q", secret)
		}
	}
	decrypted := s.decryptChannelPropertiesMap(ch)
	if decrypted["appKey"] != "ding-app-key-123" || decrypted["appSecret"] != "ding-app-secret-456" || decrypted["clientId"] != "ding-client-id-789" {
		t.Fatalf("decrypted channel secrets mismatch: %+v", decrypted)
	}

	// 4. Manual MCP & snapshot_json encryption + masking + runtime decryption
	rawMCP := mustJSON([]map[string]any{{
		"name": "legacy-mcp",
		"url":  "https://mcp.example.com/sse?token=url-secret-1",
		"headers": map[string]any{
			"Authorization": "Bearer hdr-secret-2",
			"X-Custom":      "non-secret",
		},
		"env": map[string]any{
			"API_TOKEN": "env-secret-3",
			"LOG_LEVEL": "info",
		},
	}})
	encMCP, changed, err := encryptMCPServersJSONWithKeyRing(s.getKeyRing(), "", rawMCP)
	if err != nil || !changed {
		t.Fatalf("encryptMCPServersJSONWithKeyRing failed: changed=%v err=%v", changed, err)
	}
	for _, secret := range []string{"url-secret-1", "hdr-secret-2", "env-secret-3"} {
		if strings.Contains(encMCP, secret) {
			t.Fatalf("encrypted mcp_servers_json leaked %q", secret)
		}
	}
	maskedMCP := mustJSON(maskMCPServersAny(parseJSONRaw(encMCP)))
	for _, secret := range []string{"url-secret-1", "hdr-secret-2", "env-secret-3"} {
		if strings.Contains(maskedMCP, secret) {
			t.Fatalf("masked mcpServers leaked %q", secret)
		}
	}
	decMCP := mustJSON(s.decryptMCPServersAny(parseJSONRaw(encMCP)))
	for _, secret := range []string{"url-secret-1", "hdr-secret-2", "env-secret-3"} {
		if !strings.Contains(decMCP, secret) {
			t.Fatalf("decrypted runtime mcpServers missing %q", secret)
		}
	}

	// 5. DWS ephemeral 0700/0600 temp dir created & deleted immediately on cleanup
	baseDir := t.TempDir()
	dirs, cleanup, err := dwsavatar.CreateEphemeralUserDirs(baseDir, "staff_demo")
	if err != nil {
		t.Fatalf("CreateEphemeralUserDirs: %v", err)
	}
	st, err := os.Stat(dirs.RootDir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 root dir, got %v err=%v", st.Mode().Perm(), err)
	}
	bundle := mustJSON(map[string]any{
		"config":   map[string]string{"profile.json": encodeB64([]byte("{\"ok\":true}"))},
		"keychain": map[string]string{"tok.bin": encodeB64([]byte("ephemeral-tok"))},
	})
	if err := dwsavatar.RestoreCredentials(dirs, bundle); err != nil {
		t.Fatalf("RestoreCredentials: %v", err)
	}
	fst, err := os.Stat(filepath.Join(dirs.KeychainDir, "tok.bin"))
	if err != nil || fst.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 credential file, got %v err=%v", fst.Mode().Perm(), err)
	}
	cleanup()
	if _, err := os.Stat(dirs.RootDir); !os.IsNotExist(err) {
		t.Fatalf("expected ephemeral DWS dir to be removed on cleanup, err=%v", err)
	}
}

func TestM1ReencryptAllSecretsIdempotent(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("AISTIO_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := OpenDB(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer db.Close()
	if err := migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	legacyJWT := "reencrypt-legacy-jwt-secret-32chars"
	masterKey := "reencrypt-new-master-key-32chars"
	legacyKey := secretcrypto.DeriveKey(legacyJWT)
	ring := secretcrypto.NewKeyRing(masterKey, legacyJWT)

	// Seed legacy rows across cp.channels, cp.global_connectors (with plaintext client_id), cp.agents, cp.agent_versions
	chID := "test-reenc-ch-1"
	connID := "test-reenc-gc-1"
	agentID := "test-reenc-agent-1"
	ownerID := "test-reenc-owner"
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.channels WHERE channel_id=$1", chID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.global_connectors WHERE connector_id=$1", connID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.agent_versions WHERE owner_id=$1 AND agent_id=$2", ownerID, agentID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.agents WHERE owner_id=$1 AND agent_id=$2", ownerID, agentID)
	})

	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.channels(channel_id,owner_id,type,disabled,properties_json,created_at,updated_at) VALUES($1,$2,'dingtalk',false,$3,1,1) ON CONFLICT (channel_id) DO UPDATE SET properties_json=EXCLUDED.properties_json, secrets_ciphertext=NULL",
		chID, ownerID, mustJSON(map[string]any{"appKey": "legacy-ak", "appSecret": "legacy-as", "allowGroupChat": false}))
	if err != nil {
		t.Fatalf("seed channel: %v", err)
	}

	legacyGCSec, _ := encryptAESGCM(legacyKey, mustJSON(map[string]string{"subject_token": "legacy-pat"}))
	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.global_connectors(connector_id,template_id,scope,owner_id,server_name,display_name,params_json,secrets_ciphertext,enabled,created_at,updated_at) VALUES($1,'bgi-knowledge-base','personal',$2,'kb-reenc','KB Test',$3,$4,true,1,1) ON CONFLICT (connector_id) DO UPDATE SET params_json=EXCLUDED.params_json, secrets_ciphertext=EXCLUDED.secrets_ciphertext",
		connID, ownerID, mustJSON(map[string]string{"client_id": "legacy-cid", "token_url": "https://pas.example.com/token"}), legacyGCSec)
	if err != nil {
		t.Fatalf("seed global_connector: %v", err)
	}

	rawMCP := mustJSON([]map[string]any{{"name": "m1", "headers": map[string]any{"Authorization": "Bearer legacy-mcp-tok"}}})
	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.agents(owner_id,agent_id,name,mcp_servers_json,head_version,created_at,updated_at) VALUES($1,$2,'Reenc Agent',$3,1,1,1) ON CONFLICT (owner_id,agent_id) DO UPDATE SET mcp_servers_json=EXCLUDED.mcp_servers_json",
		ownerID, agentID, rawMCP)
	if err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	snapJSON := mustJSON(map[string]any{"agentId": agentID, "mcpServers": parseJSONRaw(rawMCP)})
	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.agent_versions(owner_id,agent_id,version,snapshot_json,created_at) VALUES($1,$2,1,$3,1) ON CONFLICT (owner_id,agent_id,version) DO UPDATE SET snapshot_json=EXCLUDED.snapshot_json",
		ownerID, agentID, snapJSON)
	if err != nil {
		t.Fatalf("seed agent_version: %v", err)
	}

	// First run: must update all 4 seeded rows with 0 errors
	rep1, err := ReencryptAllSecrets(ctx, db, ring, false)
	if err != nil {
		t.Fatalf("ReencryptAllSecrets run 1: %v", err)
	}
	seededTables := map[string]bool{"cp.channels": true, "cp.global_connectors": true, "cp.agents.mcp_servers_json": true, "cp.agent_versions.snapshot_json": true}
	seededUpdated := 0
	for _, tr := range rep1.Tables {
		if seededTables[tr.Table] {
			if tr.Errors != 0 {
				t.Fatalf("run 1 table %s had errors=%d", tr.Table, tr.Errors)
			}
			seededUpdated += tr.Updated
		}
	}
	if seededUpdated < 4 {
		t.Fatalf("run 1 expected >= 4 seeded updates, got %d", seededUpdated)
	}

	// Verify channel secrets moved & decryptable, global_connector client_id moved to encrypted secrets
	var chProps string
	var chCT []byte
	_ = db.Pool.QueryRow(ctx, "SELECT COALESCE(properties_json,''), secrets_ciphertext FROM cp.channels WHERE channel_id=$1", chID).Scan(&chProps, &chCT)
	if strings.Contains(chProps, "legacy-ak") || strings.Contains(chProps, "legacy-as") {
		t.Fatalf("channel properties_json still contains plaintext after reencrypt: %s", chProps)
	}
	plainCh, err := ring.Decrypt(chCT, nil)
	if err != nil || !strings.Contains(string(plainCh), "legacy-ak") {
		t.Fatalf("decrypted channel secrets invalid: %q err=%v", string(plainCh), err)
	}

	var gcParams string
	var gcCT []byte
	_ = db.Pool.QueryRow(ctx, "SELECT COALESCE(params_json,''), secrets_ciphertext FROM cp.global_connectors WHERE connector_id=$1", connID).Scan(&gcParams, &gcCT)
	if strings.Contains(gcParams, "legacy-cid") {
		t.Fatalf("global_connector params_json still contains plaintext client_id: %s", gcParams)
	}
	plainGC, err := ring.Decrypt(gcCT, nil)
	if err != nil {
		t.Fatalf("decrypt global_connector secrets: %v", err)
	}
	secMap := map[string]string{}
	_ = json.Unmarshal(plainGC, &secMap)
	if secMap["client_id"] != "legacy-cid" || secMap["subject_token"] != "legacy-pat" {
		t.Fatalf("reencrypted global_connector secrets mismatch: %+v", secMap)
	}

	// Second run: MUST be strictly idempotent (updated == 0, errors == 0)
	rep2, err := ReencryptAllSecrets(ctx, db, ring, false)
	if err != nil {
		t.Fatalf("ReencryptAllSecrets run 2: %v", err)
	}
	for _, tr := range rep2.Tables {
		if seededTables[tr.Table] && (tr.Errors != 0 || tr.Updated != 0) {
			t.Fatalf("run 2 table %s not idempotent: updated=%d errors=%d", tr.Table, tr.Updated, tr.Errors)
		}
	}
	if rep2.Updated != 0 {
		t.Fatalf("run 2 not idempotent overall: updated=%d", rep2.Updated)
	}
}
