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
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

func isConnectorTemplatePlaceholder(v string) bool {
	t := strings.TrimSpace(v)
	onlyPlaceholders := func(s string) bool {
		return connectorPlaceholderRe.MatchString(s) && strings.TrimSpace(connectorPlaceholderRe.ReplaceAllString(s, "")) == ""
	}
	if onlyPlaceholders(t) {
		return true
	}
	if m := connectorAuthSchemeRe.FindStringSubmatch(t); len(m) == 3 {
		return onlyPlaceholders(strings.TrimSpace(m[2]))
	}
	return false
}

func isConnectorTemplateSecret(key, value string, query bool) bool {
	t := strings.TrimSpace(value)
	if t == "" || t == secretMask || isMaskedConnectorHeaderValue(t) || isConnectorTemplatePlaceholder(t) {
		return false
	}
	sensitive := isMCPSecretHeaderKey(key)
	if query {
		sensitive = isMCPSecretQueryKey(key)
	}
	if sensitive || isSensitiveConnectorHeaderKey(key) || isSensitiveFieldName(key) {
		return true
	}
	stripped := connectorPlaceholderRe.ReplaceAllString(t, "")
	if hardcodedSecretTokenRe.MatchString(stripped) {
		return true
	}
	if m := connectorAuthSchemeRe.FindStringSubmatch(t); len(m) == 3 {
		rest := strings.TrimSpace(m[2])
		return rest != "" && !connectorPlaceholderRe.MatchString(rest)
	}
	return false
}

func decodeConnectorTemplateCiphertext(kr *secretcrypto.KeyRing, value string, sensitive bool) ([]byte, bool, error) {
	t := strings.TrimSpace(value)
	if looksLikeEncryptedMCPValue(t) {
		raw, err := decodeB64(strings.TrimSpace(strings.TrimPrefix(t, mcpEncryptedPrefix)))
		if err != nil {
			return nil, true, fmt.Errorf("invalid encrypted connector template value")
		}
		return raw, true, nil
	}
	if !sensitive || t == "" {
		return nil, false, nil
	}
	// Older unprefixed ciphertexts are recognized only by their envelope or authenticated decryption.
	raw, err := decodeB64(t)
	if err != nil || len(raw) < 28 {
		return nil, false, nil
	}
	if _, versioned := secretcrypto.CiphertextKeyID(raw); versioned {
		return raw, true, nil
	}
	if kr != nil {
		if _, err := kr.Decrypt(raw, nil); err == nil {
			return raw, true, nil
		}
	}
	return nil, false, nil
}

func encryptConnectorTemplateValue(kr *secretcrypto.KeyRing, plain string) (string, error) {
	if !kr.HasPrimaryKey() {
		return "", secretcrypto.ErrVaultMasterKeyMissing
	}
	ct, err := kr.Encrypt([]byte(plain), nil)
	if err != nil {
		return "", err
	}
	return mcpEncryptedPrefix + encodeB64(ct), nil
}

// Template writes encrypt literal secrets only; placeholders and public fields stay unchanged.
func (s *Server) marshalConnectorTemplateSecrets(values map[string]string, query bool) ([]byte, error) {
	var out map[string]string
	for k, v := range values {
		if !isConnectorTemplateSecret(k, v, query) {
			continue
		}
		enc, err := encryptConnectorTemplateValue(s.getKeyRing(), v)
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = make(map[string]string, len(values))
			for key, value := range values {
				out[key] = value
			}
		}
		out[k] = enc
	}
	if out == nil {
		return json.Marshal(values)
	}
	return json.Marshal(out)
}

func (s *Server) decryptConnectorTemplateMap(values map[string]string, query bool) error {
	for k, v := range values {
		sensitive := isConnectorTemplateSecret(k, v, query)
		if !looksLikeEncryptedMCPValue(v) && !sensitive {
			continue
		}
		kr := s.getKeyRing()
		raw, encrypted, err := decodeConnectorTemplateCiphertext(kr, v, sensitive)
		if err != nil {
			return err
		}
		if !encrypted {
			continue
		}
		plain, err := kr.Decrypt(raw, nil)
		if err != nil {
			return fmt.Errorf("failed to decrypt connector template field %q: %w", k, err)
		}
		values[k] = string(plain)
	}
	return nil
}

func (s *Server) decryptConnectorTemplate(t *connectorTemplateRow) error {
	if err := s.decryptConnectorTemplateMap(t.HeadersTemplate, false); err != nil {
		return err
	}
	return s.decryptConnectorTemplateMap(t.QueryParamsTemplate, true)
}

func reencryptConnectorTemplateJSON(kr *secretcrypto.KeyRing, stored string, query bool) (string, bool, error) {
	t := strings.TrimSpace(stored)
	if t == "" || t == "null" {
		return stored, false, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal([]byte(t), &values); err != nil {
		return stored, false, err
	}
	changed := false
	for k, rawValue := range values {
		var v string
		if err := json.Unmarshal(rawValue, &v); err != nil {
			continue
		}
		sensitive := isConnectorTemplateSecret(k, v, query)
		raw, encrypted, err := decodeConnectorTemplateCiphertext(kr, v, sensitive)
		if err != nil {
			return stored, false, err
		}
		var plain string
		switch {
		case encrypted:
			dec, err := kr.Decrypt(raw, nil)
			if err != nil {
				return stored, false, fmt.Errorf("failed to decrypt connector template field %q: %w", k, err)
			}
			if looksLikeEncryptedMCPValue(v) && !kr.NeedsReencrypt(raw) {
				continue
			}
			plain = string(dec)
		case sensitive:
			plain = v
		default:
			continue
		}
		enc, err := encryptConnectorTemplateValue(kr, plain)
		if err != nil {
			return stored, false, err
		}
		encoded, err := json.Marshal(enc)
		if err != nil {
			return stored, false, err
		}
		values[k] = encoded
		changed = true
	}
	if !changed {
		return stored, false, nil
	}
	next, err := json.Marshal(values)
	return string(next), true, err
}

func reencryptConnectorTemplates(ctx context.Context, db *DB, kr *secretcrypto.KeyRing, dryRun bool) ReencryptTableReport {
	tr := ReencryptTableReport{Table: "cp.connector_templates"}
	var exists bool
	if err := db.Pool.QueryRow(ctx, "SELECT to_regclass('cp.connector_templates') IS NOT NULL").Scan(&exists); err != nil {
		tr.Errors++
		return tr
	}
	if !exists {
		return tr
	}
	rows, err := db.Pool.Query(ctx, "SELECT template_id, headers_template_json, query_params_template_json FROM cp.connector_templates ORDER BY template_id")
	if err != nil {
		tr.Errors++
		return tr
	}
	type row struct{ id, headers, query string }
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.headers, &r.query); err != nil {
			tr.Errors++
			continue
		}
		list = append(list, r)
	}
	if rows.Err() != nil {
		tr.Errors++
	}
	rows.Close()

	for _, r := range list {
		tr.Scanned++
		headers, hc, err := reencryptConnectorTemplateJSON(kr, r.headers, false)
		if err != nil {
			tr.Errors++
			continue
		}
		query, qc, err := reencryptConnectorTemplateJSON(kr, r.query, true)
		if err != nil {
			tr.Errors++
			continue
		}
		if !hc && !qc {
			tr.Skipped++
			continue
		}
		if !dryRun {
			tag, err := db.Pool.Exec(ctx,
				"UPDATE cp.connector_templates SET headers_template_json=$1, query_params_template_json=$2 WHERE template_id=$3 AND headers_template_json=$4 AND query_params_template_json=$5",
				headers, query, r.id, r.headers, r.query)
			if err != nil || tag.RowsAffected() != 1 {
				tr.Errors++
				continue
			}
		}
		tr.Updated++
	}
	return tr
}
