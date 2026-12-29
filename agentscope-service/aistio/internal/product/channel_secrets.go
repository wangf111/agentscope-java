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
	"strings"

	"github.com/gin-gonic/gin"
)

// decryptChannelPropertiesMap returns the full merged properties map for ch,
// combining non-secret properties_json with decrypted secrets_ciphertext.
// Legacy rows that still have plaintext secrets in properties_json are seamlessly supported.
func (s *Server) decryptChannelPropertiesMap(ch channelRow) map[string]any {
	out := propsAsMap(parseJSONRaw(deref(ch.PropertiesJSON)))
	if len(ch.SecretsCiphertext) == 0 {
		return out
	}
	plain, err := s.decryptSecret(ch.SecretsCiphertext)
	if err != nil || strings.TrimSpace(plain) == "" {
		return out
	}
	sec := map[string]any{}
	if err := json.Unmarshal([]byte(plain), &sec); err != nil {
		return out
	}
	for k, v := range sec {
		if str, ok := v.(string); ok && strings.TrimSpace(str) != "" {
			out[k] = str
		}
	}
	return out
}

// splitEncryptChannelProperties separates secret keys (including appKey, clientId, appSecret, etc.)
// from non-secret properties and encrypts the secret map with BUILDER_VAULT_MASTER_KEY.
func (s *Server) splitEncryptChannelProperties(merged map[string]any) (string, []byte, error) {
	clean := make(map[string]any, len(merged))
	secrets := make(map[string]any)
	for k, v := range merged {
		if channelSecretKeys[k] {
			if str, ok := v.(string); ok && strings.TrimSpace(str) != "" && strings.TrimSpace(str) != secretMask {
				secrets[k] = str
			}
			continue
		}
		clean[k] = v
	}
	var ct []byte
	if len(secrets) > 0 {
		var err error
		ct, err = s.encryptSecret(mustJSON(secrets))
		if err != nil {
			return "", nil, err
		}
	}
	return mustJSON(clean), ct, nil
}

// channelMaskedProperties returns properties with every secret key (from either
// encrypted secrets_ciphertext or legacy plaintext properties_json) replaced by secretMask.
func (s *Server) channelMaskedProperties(ch channelRow) any {
	return maskChannelProperties(s.decryptChannelPropertiesMap(ch))
}

func (s *Server) channelDetailJSON(ch channelRow, maskSecrets bool) gin.H {
	var props any
	if maskSecrets {
		props = s.channelMaskedProperties(ch)
	} else {
		props = s.decryptChannelPropertiesMap(ch)
	}
	bindings := parseJSONArray(deref(ch.BindingsJSON))
	return gin.H{
		"channelId":      ch.ChannelID,
		"type":           ch.Type,
		"dmScope":        nullStrPtr(ch.DmScope),
		"defaultAgentId": nullStrPtr(ch.DefaultAgentID),
		"disabled":       ch.Disabled,
		"started":        ch.RuntimeStarted,
		"lastError":      nullStrPtr(ch.RuntimeError),
		"properties":     props,
		"bindings":       bindings,
	}
}

func (s *Server) channelFullConfigJSON(ch channelRow) gin.H {
	return gin.H{
		"channelId":      ch.ChannelID,
		"type":           ch.Type,
		"ownerId":        ch.OwnerID,
		"dmScope":        nullStrPtr(ch.DmScope),
		"defaultAgentId": nullStrPtr(ch.DefaultAgentID),
		"disabled":       ch.Disabled,
		"properties":     s.decryptChannelPropertiesMap(ch),
		"bindings":       parseJSONArray(deref(ch.BindingsJSON)),
	}
}

func (s *Server) channelPresenceJSON(ch channelRow, maskSecrets bool) gin.H {
	var creds any
	if maskSecrets {
		creds = s.channelMaskedProperties(ch)
	} else {
		creds = s.decryptChannelPropertiesMap(ch)
	}
	return gin.H{
		"channelId":   ch.ChannelID,
		"platform":    ch.Type,
		"enabled":     !ch.Disabled,
		"isolation":   dmScopeToIsolation(ch.DmScope),
		"credentials": creds,
		"started":     ch.RuntimeStarted,
		"lastError":   nullStrPtr(ch.RuntimeError),
	}
}
