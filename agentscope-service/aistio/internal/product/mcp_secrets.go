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
	"encoding/json"
	"net/url"
	"strings"

	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

const mcpEncryptedPrefix = "__ASV1_ENC__:"

func isMCPSecretHeaderKey(k string) bool {
	lk := strings.ToLower(strings.TrimSpace(k))
	for _, needle := range []string{
		"authorization", "api-key", "apikey", "token", "secret", "password",
		"cookie", "client-id", "client_id", "app-key", "app_key", "pat",
	} {
		if strings.Contains(lk, needle) {
			return true
		}
	}
	return false
}

func isMCPSecretEnvKey(k string) bool {
	uk := strings.ToUpper(strings.TrimSpace(k))
	for _, needle := range []string{
		"TOKEN", "SECRET", "KEY", "PASS", "AUTH", "PAT", "CLIENT_ID", "APP_KEY", "CREDENTIAL",
	} {
		if strings.Contains(uk, needle) {
			return true
		}
	}
	return false
}

func isMCPSecretQueryKey(k string) bool {
	return isMCPSecretHeaderKey(k) || strings.EqualFold(strings.TrimSpace(k), "key")
}

func looksLikeEncryptedMCPValue(v string) bool {
	return strings.HasPrefix(strings.TrimSpace(v), mcpEncryptedPrefix)
}

func encryptMCPStringValue(kr *secretcrypto.KeyRing, val string) (string, bool, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" || trimmed == secretMask {
		return val, false, nil
	}
	if looksLikeEncryptedMCPValue(trimmed) {
		raw, err := decodeB64(strings.TrimPrefix(trimmed, mcpEncryptedPrefix))
		if err != nil {
			return val, false, nil
		}
		if !kr.NeedsReencrypt(raw) {
			return trimmed, false, nil
		}
		plain, err := kr.Decrypt(raw, nil)
		if err != nil {
			return "", false, err
		}
		ct, err := kr.Encrypt(plain, nil)
		if err != nil {
			return "", false, err
		}
		return mcpEncryptedPrefix + encodeB64(ct), true, nil
	}
	ct, err := kr.Encrypt([]byte(val), nil)
	if err != nil {
		return "", false, err
	}
	return mcpEncryptedPrefix + encodeB64(ct), true, nil
}

func decryptMCPStringValue(kr *secretcrypto.KeyRing, val string) string {
	trimmed := strings.TrimSpace(val)
	if !looksLikeEncryptedMCPValue(trimmed) {
		return val
	}
	raw, err := decodeB64(strings.TrimPrefix(trimmed, mcpEncryptedPrefix))
	if err != nil {
		return val
	}
	plain, err := kr.Decrypt(raw, nil)
	if err != nil {
		return val
	}
	return string(plain)
}

func encryptMCPURLSecrets(kr *secretcrypto.KeyRing, rawURL string) (string, bool, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || looksLikeEncryptedMCPValue(trimmed) {
		return encryptMCPStringValue(kr, trimmed)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u == nil {
		return rawURL, false, nil
	}
	hasSecret := false
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			hasSecret = true
		}
	}
	if !hasSecret {
		for k, vals := range u.Query() {
			if isMCPSecretQueryKey(k) {
				for _, v := range vals {
					if strings.TrimSpace(v) != "" {
						hasSecret = true
						break
					}
				}
			}
		}
	}
	if !hasSecret {
		return rawURL, false, nil
	}
	return encryptMCPStringValue(kr, trimmed)
}

func encryptMCPServerEntry(kr *secretcrypto.KeyRing, entry map[string]any, existingEntry map[string]any) (bool, error) {
	changed := false
	if hdrs, ok := entry["headers"].(map[string]any); ok {
		var prevHdrs map[string]any
		if existingEntry != nil {
			prevHdrs, _ = existingEntry["headers"].(map[string]any)
		}
		for k, v := range hdrs {
			str, ok := v.(string)
			if !ok || !isMCPSecretHeaderKey(k) {
				continue
			}
			if strings.TrimSpace(str) == secretMask && prevHdrs != nil {
				if prevVal, ok := prevHdrs[k].(string); ok && prevVal != "" {
					hdrs[k] = prevVal
					continue
				}
			}
			enc, ch, err := encryptMCPStringValue(kr, str)
			if err != nil {
				return false, err
			}
			if ch {
				hdrs[k] = enc
				changed = true
			}
		}
	}
	if envMap, ok := entry["env"].(map[string]any); ok {
		var prevEnv map[string]any
		if existingEntry != nil {
			prevEnv, _ = existingEntry["env"].(map[string]any)
		}
		for k, v := range envMap {
			str, ok := v.(string)
			if !ok || !isMCPSecretEnvKey(k) {
				continue
			}
			if strings.TrimSpace(str) == secretMask && prevEnv != nil {
				if prevVal, ok := prevEnv[k].(string); ok && prevVal != "" {
					envMap[k] = prevVal
					continue
				}
			}
			enc, ch, err := encryptMCPStringValue(kr, str)
			if err != nil {
				return false, err
			}
			if ch {
				envMap[k] = enc
				changed = true
			}
		}
	}
	for _, urlKey := range []string{"url", "endpoint"} {
		if rawURL, ok := entry[urlKey].(string); ok && strings.TrimSpace(rawURL) != "" {
			if strings.TrimSpace(rawURL) == secretMask && existingEntry != nil {
				if prevVal, ok := existingEntry[urlKey].(string); ok && prevVal != "" {
					entry[urlKey] = prevVal
					continue
				}
			}
			enc, ch, err := encryptMCPURLSecrets(kr, rawURL)
			if err != nil {
				return false, err
			}
			if ch {
				entry[urlKey] = enc
				changed = true
			}
		}
	}
	return changed, nil
}

func encryptMCPServersJSONWithKeyRing(kr *secretcrypto.KeyRing, existingJSON, incomingJSON string) (string, bool, error) {
	trimmed := strings.TrimSpace(incomingJSON)
	if trimmed == "" || trimmed == "null" || trimmed == "[]" || trimmed == "{}" {
		return incomingJSON, false, nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return incomingJSON, false, nil
	}
	existingByName := map[string]map[string]any{}
	if strings.TrimSpace(existingJSON) != "" {
		var prev any
		if err := json.Unmarshal([]byte(existingJSON), &prev); err == nil {
			if arr, ok := prev.([]any); ok {
				for _, item := range arr {
					if m, ok := item.(map[string]any); ok {
						if name, _ := m["name"].(string); name != "" {
							existingByName[name] = m
						}
					}
				}
			}
		}
	}
	changed := false
	switch v := parsed.(type) {
	case []any:
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := m["name"].(string)
			ch, err := encryptMCPServerEntry(kr, m, existingByName[name])
			if err != nil {
				return "", false, err
			}
			if ch {
				changed = true
			}
		}
	case map[string]any:
		for name, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			ch, err := encryptMCPServerEntry(kr, m, existingByName[name])
			if err != nil {
				return "", false, err
			}
			if ch {
				changed = true
			}
		}
	default:
		return incomingJSON, false, nil
	}
	if !changed {
		return incomingJSON, false, nil
	}
	return mustJSON(parsed), true, nil
}

func encryptAgentSnapshotSecretsWithKeyRing(kr *secretcrypto.KeyRing, snapshotJSON string) (string, bool, error) {
	trimmed := strings.TrimSpace(snapshotJSON)
	if trimmed == "" || trimmed == "null" {
		return snapshotJSON, false, nil
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(trimmed), &snap); err != nil {
		return snapshotJSON, false, nil
	}
	changed := false
	for _, key := range []string{"mcpServers", "mcp_servers"} {
		raw, exists := snap[key]
		if !exists || raw == nil {
			continue
		}
		encStr, ch, err := encryptMCPServersJSONWithKeyRing(kr, "", mustJSON(raw))
		if err != nil {
			return "", false, err
		}
		if ch {
			var reparsed any
			if err := json.Unmarshal([]byte(encStr), &reparsed); err == nil {
				snap[key] = reparsed
				changed = true
			}
		}
	}
	if !changed {
		return snapshotJSON, false, nil
	}
	return mustJSON(snap), true, nil
}

func (s *Server) decryptMCPServersAny(v any) any {
	kr := s.getKeyRing()
	switch x := v.(type) {
	case string:
		return decryptMCPStringValue(kr, x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = s.decryptMCPServersAny(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = s.decryptMCPServersAny(val)
		}
		return out
	default:
		return v
	}
}

func maskMCPServersAny(v any) any {
	switch x := v.(type) {
	case string:
		if looksLikeEncryptedMCPValue(x) {
			return secretMask
		}
		return x
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = maskMCPServersAny(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if k == "headers" {
				if hm, ok := val.(map[string]any); ok {
					mh := make(map[string]any, len(hm))
					for hk, hv := range hm {
						if hs, ok := hv.(string); ok && (looksLikeEncryptedMCPValue(hs) || (isMCPSecretHeaderKey(hk) && strings.TrimSpace(hs) != "")) {
							mh[hk] = secretMask
						} else {
							mh[hk] = hv
						}
					}
					out[k] = mh
					continue
				}
			}
			if k == "env" {
				if em, ok := val.(map[string]any); ok {
					me := make(map[string]any, len(em))
					for ek, ev := range em {
						if es, ok := ev.(string); ok && (looksLikeEncryptedMCPValue(es) || (isMCPSecretEnvKey(ek) && strings.TrimSpace(es) != "")) {
							me[ek] = secretMask
						} else {
							me[ek] = ev
						}
					}
					out[k] = me
					continue
				}
			}
			out[k] = maskMCPServersAny(val)
		}
		return out
	default:
		return v
	}
}
