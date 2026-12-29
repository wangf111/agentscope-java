// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

// OpenDB opens a control-plane database pool for maintenance CLI commands.
func OpenDB(ctx context.Context, dsn string) (*DB, error) {
	return openDB(ctx, dsn)
}

// ReencryptTableReport records the counts for one table processed by ReencryptAllSecrets.
type ReencryptTableReport struct {
	Table   string `json:"table"`
	Scanned int    `json:"scanned"`
	Updated int    `json:"updated"`
	Skipped int    `json:"skipped"`
	Errors  int    `json:"errors"`
}

// ReencryptReport summarizes an idempotent re-encryption run across all cp secret tables.
type ReencryptReport struct {
	DryRun  bool                   `json:"dryRun"`
	KeyID   string                 `json:"keyId"`
	Tables  []ReencryptTableReport `json:"tables"`
	Updated int                    `json:"updated"`
	Skipped int                    `json:"skipped"`
	Errors  int                    `json:"errors"`
}

func (r *ReencryptReport) add(t ReencryptTableReport) {
	r.Tables = append(r.Tables, t)
	r.Updated += t.Updated
	r.Skipped += t.Skipped
	r.Errors += t.Errors
}

func reencryptBytes(kr *secretcrypto.KeyRing, ct []byte) ([]byte, bool, error) {
	if len(ct) == 0 || !kr.NeedsReencrypt(ct) {
		return ct, false, nil
	}
	plain, err := kr.Decrypt(ct, nil)
	if err != nil {
		return nil, false, err
	}
	next, err := kr.Encrypt(plain, nil)
	if err != nil {
		return nil, false, err
	}
	return next, true, nil
}

func reencryptB64(kr *secretcrypto.KeyRing, b64 string) (string, bool, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" {
		return b64, false, nil
	}
	raw, err := decodeB64(trimmed)
	if err != nil {
		return "", false, err
	}
	next, changed, err := reencryptBytes(kr, raw)
	if err != nil || !changed {
		return b64, false, err
	}
	return encodeB64(next), true, nil
}

// ReencryptAllSecrets migrates legacy ciphertexts (and newly encrypted plaintext fields)
// to the active primary key in kr. It is strictly idempotent: re-running after completion
// updates 0 rows.
func ReencryptAllSecrets(ctx context.Context, db *DB, kr *secretcrypto.KeyRing, dryRun bool) (*ReencryptReport, error) {
	if !kr.HasPrimaryKey() {
		return nil, secretcrypto.ErrVaultMasterKeyMissing
	}
	keyID := kr.PrimaryKeyID
	if strings.TrimSpace(keyID) == "" {
		keyID = secretcrypto.DefaultKeyID
	}
	rep := &ReencryptReport{DryRun: dryRun, KeyID: keyID}

	reencryptByteaTable := func(table, pkCol, ctCol string) {
		tr := ReencryptTableReport{Table: table + "." + ctCol}
		rows, err := db.Pool.Query(ctx, fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IS NOT NULL", pkCol, ctCol, table, ctCol))
		if err != nil {
			tr.Errors++
			rep.add(tr)
			return
		}
		type item struct {
			pk string
			ct []byte
		}
		var list []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.pk, &it.ct); err != nil {
				tr.Errors++
				continue
			}
			list = append(list, it)
		}
		rows.Close()
		for _, it := range list {
			tr.Scanned++
			next, changed, err := reencryptBytes(kr, it.ct)
			if err != nil {
				tr.Errors++
				continue
			}
			if !changed {
				tr.Skipped++
				continue
			}
			if !dryRun {
				if _, err := db.Pool.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", table, ctCol, pkCol), next, it.pk); err != nil {
					tr.Errors++
					continue
				}
			}
			tr.Updated++
		}
		rep.add(tr)
	}

	reencryptB64Table := func(table, pkCol, ctCol string) {
		tr := ReencryptTableReport{Table: table + "." + ctCol}
		rows, err := db.Pool.Query(ctx, fmt.Sprintf("SELECT %s, %s FROM %s WHERE %s IS NOT NULL AND %s <> ''", pkCol, ctCol, table, ctCol, ctCol))
		if err != nil {
			tr.Errors++
			rep.add(tr)
			return
		}
		type item struct {
			pk  string
			b64 string
		}
		var list []item
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.pk, &it.b64); err != nil {
				tr.Errors++
				continue
			}
			list = append(list, it)
		}
		rows.Close()
		for _, it := range list {
			tr.Scanned++
			next, changed, err := reencryptB64(kr, it.b64)
			if err != nil {
				tr.Errors++
				continue
			}
			if !changed {
				tr.Skipped++
				continue
			}
			if !dryRun {
				if _, err := db.Pool.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2", table, ctCol, pkCol), next, it.pk); err != nil {
					tr.Errors++
					continue
				}
			}
			tr.Updated++
		}
		rep.add(tr)
	}

	reencryptByteaTable("cp.vault_credentials", "credential_id", "ciphertext")
	reencryptByteaTable("cp.bot_connector_bindings", "binding_id", "secrets_ciphertext")
	reencryptByteaTable("cp.mcp_oauth_connections", "connection_id", "settings_ciphertext")
	reencryptByteaTable("cp.mcp_oauth_flows", "flow_id", "request_ciphertext")
	reencryptByteaTable("cp.mcp_oauth_flows", "flow_id", "token_ciphertext")
	reencryptByteaTable("cp.oauth_provider_apps", "provider", "settings_ciphertext")

	reencryptB64Table("cp.dingtalk_group_targets", "id", "webhook_url_enc")
	reencryptB64Table("cp.dingtalk_group_targets", "id", "webhook_secret_enc")
	reencryptB64Table("cp.dws_avatar_accounts", "owner_user_id", "credentials_enc")
	reencryptB64Table("cp.platform_models", "id", "api_key_ciphertext")
	reencryptB64Table("cp.user_custom_models", "id", "api_key_ciphertext")
	reencryptB64Table("cp.enterprise_sso_credentials", "user_id", "secret_ciphertext")

	// cp.global_connectors: re-encrypt secrets_ciphertext AND migrate plaintext client_id from params_json
	{
		tr := ReencryptTableReport{Table: "cp.global_connectors"}
		rows, err := db.Pool.Query(ctx, "SELECT connector_id, COALESCE(params_json, '{}'), secrets_ciphertext FROM cp.global_connectors")
		if err != nil {
			tr.Errors++
			rep.add(tr)
		} else {
			type row struct {
				id     string
				params string
				ct     []byte
			}
			var list []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.params, &r.ct); err != nil {
					tr.Errors++
					continue
				}
				list = append(list, r)
			}
			rows.Close()
			for _, r := range list {
				tr.Scanned++
				paramsMap := map[string]string{}
				_ = json.Unmarshal([]byte(r.params), &paramsMap)
				plainClientID := strings.TrimSpace(paramsMap["client_id"])
				needMoveClientID := plainClientID != ""
				needReencCT := len(r.ct) > 0 && kr.NeedsReencrypt(r.ct)
				if !needMoveClientID && !needReencCT {
					tr.Skipped++
					continue
				}
				secretsMap := map[string]string{}
				if len(r.ct) > 0 {
					plain, err := kr.Decrypt(r.ct, nil)
					if err != nil {
						tr.Errors++
						continue
					}
					_ = json.Unmarshal(plain, &secretsMap)
				}
				if needMoveClientID {
					if strings.TrimSpace(secretsMap["client_id"]) == "" {
						secretsMap["client_id"] = plainClientID
					}
					delete(paramsMap, "client_id")
				}
				rawSec, err := json.Marshal(secretsMap)
				if err != nil {
					tr.Errors++
					continue
				}
				nextCT, err := kr.Encrypt(rawSec, nil)
				if err != nil {
					tr.Errors++
					continue
				}
				if !dryRun {
					if _, err := db.Pool.Exec(ctx, "UPDATE cp.global_connectors SET params_json = $1, secrets_ciphertext = $2 WHERE connector_id = $3", mustJSON(paramsMap), nextCT, r.id); err != nil {
						tr.Errors++
						continue
					}
				}
				tr.Updated++
			}
			rep.add(tr)
		}
	}

	// cp.channels: migrate plaintext secrets from properties_json into secrets_ciphertext + re-encrypt
	{
		tr := ReencryptTableReport{Table: "cp.channels"}
		rows, err := db.Pool.Query(ctx, "SELECT channel_id, COALESCE(properties_json, '{}'), secrets_ciphertext FROM cp.channels")
		if err != nil {
			tr.Errors++
			rep.add(tr)
		} else {
			type row struct {
				id    string
				props string
				ct    []byte
			}
			var list []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.id, &r.props, &r.ct); err != nil {
					tr.Errors++
					continue
				}
				list = append(list, r)
			}
			rows.Close()
			for _, r := range list {
				tr.Scanned++
				propsMap := propsAsMap(parseJSONRaw(r.props))
				hasPlaintextSecret := false
				for k, v := range propsMap {
					if channelSecretKeys[k] {
						if str, ok := v.(string); ok && strings.TrimSpace(str) != "" && strings.TrimSpace(str) != secretMask {
							hasPlaintextSecret = true
							break
						}
					}
				}
				needReenc := len(r.ct) > 0 && kr.NeedsReencrypt(r.ct)
				if !hasPlaintextSecret && !needReenc {
					tr.Skipped++
					continue
				}
				secMap := map[string]any{}
				if len(r.ct) > 0 {
					plain, err := kr.Decrypt(r.ct, nil)
					if err != nil {
						tr.Errors++
						continue
					}
					_ = json.Unmarshal(plain, &secMap)
				}
				cleanMap := map[string]any{}
				for k, v := range propsMap {
					if channelSecretKeys[k] {
						if str, ok := v.(string); ok && strings.TrimSpace(str) != "" && strings.TrimSpace(str) != secretMask {
							secMap[k] = str
						}
						continue
					}
					cleanMap[k] = v
				}
				var nextCT []byte
				if len(secMap) > 0 {
					nextCT, err = kr.Encrypt([]byte(mustJSON(secMap)), nil)
					if err != nil {
						tr.Errors++
						continue
					}
				}
				if !dryRun {
					if _, err := db.Pool.Exec(ctx, "UPDATE cp.channels SET properties_json = $1, secrets_ciphertext = $2 WHERE channel_id = $3", mustJSON(cleanMap), nextCT, r.id); err != nil {
						tr.Errors++
						continue
					}
				}
				tr.Updated++
			}
			rep.add(tr)
		}
	}

	// cp.agents.mcp_servers_json
	{
		tr := ReencryptTableReport{Table: "cp.agents.mcp_servers_json"}
		rows, err := db.Pool.Query(ctx, "SELECT owner_id, agent_id, COALESCE(mcp_servers_json, '') FROM cp.agents WHERE mcp_servers_json IS NOT NULL AND mcp_servers_json <> ''")
		if err != nil {
			tr.Errors++
			rep.add(tr)
		} else {
			type row struct{ ownerID, agentID, mcp string }
			var list []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.ownerID, &r.agentID, &r.mcp); err != nil {
					tr.Errors++
					continue
				}
				list = append(list, r)
			}
			rows.Close()
			for _, r := range list {
				tr.Scanned++
				next, changed, err := encryptMCPServersJSONWithKeyRing(kr, "", r.mcp)
				if err != nil {
					tr.Errors++
					continue
				}
				if !changed {
					tr.Skipped++
					continue
				}
				if !dryRun {
					if _, err := db.Pool.Exec(ctx, "UPDATE cp.agents SET mcp_servers_json = $1 WHERE owner_id = $2 AND agent_id = $3", next, r.ownerID, r.agentID); err != nil {
						tr.Errors++
						continue
					}
				}
				tr.Updated++
			}
			rep.add(tr)
		}
	}

	// cp.agent_versions.snapshot_json
	{
		tr := ReencryptTableReport{Table: "cp.agent_versions.snapshot_json"}
		rows, err := db.Pool.Query(ctx, "SELECT owner_id, agent_id, version, snapshot_json FROM cp.agent_versions WHERE snapshot_json IS NOT NULL AND snapshot_json <> ''")
		if err != nil {
			tr.Errors++
			rep.add(tr)
		} else {
			type row struct {
				ownerID, agentID string
				version          int
				snap             string
			}
			var list []row
			for rows.Next() {
				var r row
				if err := rows.Scan(&r.ownerID, &r.agentID, &r.version, &r.snap); err != nil {
					tr.Errors++
					continue
				}
				list = append(list, r)
			}
			rows.Close()
			for _, r := range list {
				tr.Scanned++
				next, changed, err := encryptAgentSnapshotSecretsWithKeyRing(kr, r.snap)
				if err != nil {
					tr.Errors++
					continue
				}
				if !changed {
					tr.Skipped++
					continue
				}
				if !dryRun {
					if _, err := db.Pool.Exec(ctx, "UPDATE cp.agent_versions SET snapshot_json = $1 WHERE owner_id = $2 AND agent_id = $3 AND version = $4", next, r.ownerID, r.agentID, r.version); err != nil {
						tr.Errors++
						continue
					}
				}
				tr.Updated++
			}
			rep.add(tr)
		}
	}

	rep.add(reencryptConnectorTemplates(ctx, db, kr, dryRun))

	return rep, nil
}
