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
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestModelConfigSSRFValidation(t *testing.T) {
	t.Setenv("MODEL_CONFIG_ALLOW_LOOPBACK", "")
	t.Setenv("MODEL_CONFIG_ALLOWED_HOSTS", "")

	// Protocol and empty base URL rules
	if _, err := validateModelBaseURL("openai", ""); err == nil {
		t.Fatalf("expected error for openai with empty baseUrl")
	}
	if got, err := validateModelBaseURL("dashscope", ""); err != nil || got != "" {
		t.Fatalf("expected dashscope empty baseUrl allowed, got %q err=%v", got, err)
	}
	if _, err := validateModelBaseURL("anthropic", "https://10.0.0.1/v1"); err == nil {
		t.Fatalf("expected error for unsupported protocol")
	}

	// Scheme and userinfo checks
	for _, bad := range []string{
		"file:///etc/passwd",
		"ftp://10.0.0.1/v1",
		"http://user:pass@10.0.0.1/v1",
		"http://169.254.169.254/latest/meta-data",
		"http://169.254.0.1/v1",
		"http://[fe80::1]/v1",
		"http://0.0.0.0/v1",
		"http://[::]/v1",
		"http://224.0.0.1/v1",
		"http://127.0.0.1:8080/v1",
		"http://[::1]:8080/v1",
		"http://localhost:8080/v1",
	} {
		if _, err := validateModelBaseURL("openai", bad); err == nil {
			t.Fatalf("expected SSRF rejection for %q", bad)
		}
	}

	// RFC1918 intranet gateways are allowed by default
	for _, ok := range []string{
		"http://10.10.1.5:8000/v1",
		"https://172.16.0.10/v1",
		"http://192.168.1.100:11434/v1",
	} {
		if _, err := validateModelBaseURL("openai", ok); err != nil {
			t.Fatalf("expected RFC1918 intranet URL %q to be allowed, got err=%v", ok, err)
		}
	}

	// DNS resolution checks with custom lookup
	if _, err := validateModelBaseURLWithLookup("openai", "https://evil.internal/v1", func(string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}); err == nil {
		t.Fatalf("expected rejection when domain resolves to cloud metadata IP")
	}
	if _, err := validateModelBaseURLWithLookup("openai", "https://gateway.corp/v1", func(string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("10.20.30.40")}, nil
	}); err != nil {
		t.Fatalf("expected intranet DNS resolution to pass, got %v", err)
	}

	// Explicit env var allows loopback for local tests, but NEVER allows 169.254 or 0.0.0.0
	t.Setenv("MODEL_CONFIG_ALLOW_LOOPBACK", "1")
	if _, err := validateModelBaseURL("openai", "http://127.0.0.1:18080/v1"); err != nil {
		t.Fatalf("expected loopback allowed when MODEL_CONFIG_ALLOW_LOOPBACK=1, got %v", err)
	}
	if _, err := validateModelBaseURL("openai", "http://169.254.169.254/latest"); err == nil {
		t.Fatalf("metadata IP must remain permanently blocked even when loopback is enabled")
	}
	if _, err := validateModelBaseURL("openai", "http://0.0.0.0:8080/v1"); err == nil {
		t.Fatalf("0.0.0.0 must remain permanently blocked even when loopback is enabled")
	}
}

func TestModelConfigPlatformCatalogAndRBAC(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "mc-admin-" + suffix
	uMember := "mc-member-" + suffix
	secretKey := "sk-platform-secret-value-9988"

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role) VALUES ($1, 'admin'), ($2, 'member') ON CONFLICT DO NOTHING`,
		uAdmin, uMember,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	var createdIDs []string
	t.Cleanup(func() {
		for _, id := range createdIDs {
			_, _ = s.db.Pool.Exec(context.Background(), `DELETE FROM cp.platform_models WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(context.Background(), `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1, $2)`, uAdmin, uMember)
	})

	// 1. Missing internal token -> 401
	w := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/models/platform", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d", w.Code)
	}

	// 2. Member cannot create platform model -> 403
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/platform", map[string]any{
		"actorUserId": uMember,
		"displayName": "Member Try",
		"protocol":    "openai",
		"modelId":     "gpt-4o",
		"baseUrl":     "http://10.0.0.8:8000/v1",
		"apiKey":      secretKey,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member creating platform model, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Admin creates platform model -> 201, zero plaintext key in response & DB
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/platform", map[string]any{
		"actorUserId":    uAdmin,
		"displayName":    "Corp Qwen",
		"protocol":       "openai",
		"modelId":        "qwen3-max",
		"baseUrl":        "http://10.0.0.8:8000/v1",
		"apiKey":         secretKey,
		"isDefault":      true,
		"maxTokensLimit": 4096,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for admin creating platform model, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secretKey) {
		t.Fatalf("response must never contain plaintext apiKey")
	}
	var pm1 platformModelView
	if err := json.Unmarshal(w.Body.Bytes(), &pm1); err != nil {
		t.Fatalf("decode pm1: %v", err)
	}
	createdIDs = append(createdIDs, pm1.ID)
	if !pm1.APIKeyConfigured || pm1.APIKeyMask != "sk-****9988" || !pm1.IsDefault || pm1.MaxTokensLimit != 4096 {
		t.Fatalf("unexpected pm1: %+v", pm1)
	}

	// Verify DB stores ciphertext, not plaintext
	var storedCT string
	if err := s.db.Pool.QueryRow(ctx, `SELECT api_key_ciphertext FROM cp.platform_models WHERE id = $1`, pm1.ID).Scan(&storedCT); err != nil {
		t.Fatalf("query stored ciphertext: %v", err)
	}
	if storedCT == "" || strings.Contains(storedCT, secretKey) {
		t.Fatalf("expected encrypted ciphertext in DB, got %q", storedCT)
	}

	// 4. Admin updates pm1 with empty apiKey -> preserves existing ciphertext
	enabledFalse := false
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/platform/"+pm1.ID, map[string]any{
		"actorUserId": uAdmin,
		"displayName": "Corp Qwen Updated",
		"enabled":     enabledFalse,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 updating pm1, got %d: %s", w.Code, w.Body.String())
	}
	var storedCTAfter string
	_ = s.db.Pool.QueryRow(ctx, `SELECT api_key_ciphertext FROM cp.platform_models WHERE id = $1`, pm1.ID).Scan(&storedCTAfter)
	if storedCTAfter != storedCT {
		t.Fatalf("empty apiKey on update should preserve existing ciphertext")
	}

	// 5. List platform models: non-admin cannot see disabled pm1; admin with includeDisabled=1 sees it
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/platform?actorUserId="+uMember+"&includeDisabled=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list platform as member: %d", w.Code)
	}
	if strings.Contains(w.Body.String(), pm1.ID) {
		t.Fatalf("disabled platform model must not be visible to non-admin")
	}
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/platform?actorUserId="+uAdmin+"&includeDisabled=1", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), pm1.ID) {
		t.Fatalf("admin with includeDisabled=1 should see disabled model: %d %s", w.Code, w.Body.String())
	}

	// 6. Member cannot delete -> 403; Admin deletes -> 200
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/models/platform/"+pm1.ID+"?actorUserId="+uMember, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member delete, got %d", w.Code)
	}
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/models/platform/"+pm1.ID+"?actorUserId="+uAdmin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin delete, got %d: %s", w.Code, w.Body.String())
	}
}

func TestModelConfigPersonalIsolation(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken

	suffix := plazaNewID()[:8]
	userA := "mc-userA-" + suffix
	userB := "mc-userB-" + suffix
	personalKey := "sk-personal-key-abcd"

	var createdIDs []string
	t.Cleanup(func() {
		for _, id := range createdIDs {
			_, _ = s.db.Pool.Exec(context.Background(), `DELETE FROM cp.user_custom_models WHERE id = $1`, id)
		}
	})

	// User A creates personal model
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/personal", map[string]any{
		"actorUserId": userA,
		"displayName": "My Local Model",
		"protocol":    "openai",
		"modelId":     "deepseek-chat",
		"baseUrl":     "http://192.168.10.20:8000/v1",
		"apiKey":      personalKey,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating personal model, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), personalKey) {
		t.Fatalf("personal model response must not echo plaintext apiKey")
	}
	var um personalModelView
	if err := json.Unmarshal(w.Body.Bytes(), &um); err != nil {
		t.Fatalf("decode um: %v", err)
	}
	createdIDs = append(createdIDs, um.ID)

	// User B cannot see User A's model
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/personal?actorUserId="+userB, nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), um.ID) {
		t.Fatalf("user B must not see user A's personal model: %d %s", w.Code, w.Body.String())
	}

	// User B cannot update or delete User A's model -> 403
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/personal/"+um.ID, map[string]any{
		"actorUserId": userB,
		"displayName": "Hijacked",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user B updating user A's model, got %d", w.Code)
	}
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/models/personal/"+um.ID+"?actorUserId="+userB, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user B deleting user A's model, got %d", w.Code)
	}

	// User B cannot reference User A's personal model in conversation pref -> 403
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/conversations/sess-"+suffix, map[string]any{
		"actorUserId": userB,
		"agentId":     "bot-" + suffix,
		"modelSource": "user",
		"modelRefId":  um.ID,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for user B referencing user A's personal model, got %d: %s", w.Code, w.Body.String())
	}

	// User A deletes own model -> 200
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/models/personal/"+um.ID+"?actorUserId="+userA, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for user A deleting own model, got %d", w.Code)
	}
}

func TestModelConfigBotLockAndResolvePrecedence(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "mcb-admin-" + suffix
	uBotAdmin := "mcb-botadm-" + suffix
	uMember := "mcb-member-" + suffix
	botManaged := "mcb-bot-m-" + suffix
	botOther := "mcb-bot-o-" + suffix
	sessID := "mcb-sess-" + suffix

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role) VALUES ($1, 'admin'), ($2, 'bot_admin'), ($3, 'member') ON CONFLICT DO NOTHING`,
		uAdmin, uBotAdmin, uMember,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.agent_creator_meta (owner_id, agent_id, created_by, created_at) VALUES ('public', $1, $2, 1), ('public', $3, $4, 1)`,
		botManaged, uBotAdmin, botOther, uAdmin,
	); err != nil {
		t.Fatalf("seed agent_creator_meta: %v", err)
	}

	var pmIDs, umIDs []string
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.conversation_model_prefs WHERE session_id = $1`, sessID)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.bot_model_configs WHERE agent_id IN ($1, $2)`, botManaged, botOther)
		for _, id := range pmIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.platform_models WHERE id = $1`, id)
		}
		for _, id := range umIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.user_custom_models WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.agent_creator_meta WHERE agent_id IN ($1, $2)`, botManaged, botOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1, $2, $3)`, uAdmin, uBotAdmin, uMember)
	})

	// Create platform model P1 (default, maxTokensLimit=4096)
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/platform", map[string]any{
		"actorUserId":    uAdmin,
		"displayName":    "P1 Default",
		"protocol":       "openai",
		"modelId":        "qwen3-plus",
		"baseUrl":        "http://10.1.2.3:8000/v1",
		"apiKey":         "sk-p1-secret-1111",
		"isDefault":      true,
		"maxTokensLimit": 4096,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create P1: %d %s", w.Code, w.Body.String())
	}
	var pm1 platformModelView
	_ = json.Unmarshal(w.Body.Bytes(), &pm1)
	pmIDs = append(pmIDs, pm1.ID)

	// Member creates personal model U1
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/personal", map[string]any{
		"actorUserId": uMember,
		"displayName": "Member U1",
		"protocol":    "openai",
		"modelId":     "my-custom-llm",
		"baseUrl":     "http://10.1.2.4:8000/v1",
		"apiKey":      "sk-u1-secret-2222",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create U1: %d %s", w.Code, w.Body.String())
	}
	var um1 personalModelView
	_ = json.Unmarshal(w.Body.Bytes(), &um1)
	umIDs = append(umIDs, um1.ID)

	// Bot RBAC: bot_admin cannot configure botOther -> 403; member cannot configure botManaged -> 403
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botOther, map[string]any{
		"actorUserId": uBotAdmin,
		"modelSource": "platform",
		"modelRefId":  pm1.ID,
		"locked":      false,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bot_admin configuring other bot, got %d", w.Code)
	}
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botManaged, map[string]any{
		"actorUserId": uMember,
		"modelSource": "platform",
		"modelRefId":  pm1.ID,
		"locked":      false,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member configuring bot, got %d", w.Code)
	}

	// bot_admin configures botManaged (unlocked, P1, temp=0.7)
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botManaged, map[string]any{
		"actorUserId": uBotAdmin,
		"modelSource": "platform",
		"modelRefId":  pm1.ID,
		"locked":      false,
		"params": map[string]any{
			"temperature":   0.7,
			"historyRounds": 10,
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for bot_admin configuring managed bot, got %d: %s", w.Code, w.Body.String())
	}

	// Member sets conversation pref on unlocked botManaged -> U1, temp=0.2, maxTokens=99999
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/conversations/"+sessID, map[string]any{
		"actorUserId": uMember,
		"agentId":     botManaged,
		"modelSource": "user",
		"modelRefId":  um1.ID,
		"params": map[string]any{
			"temperature": 0.2,
			"maxTokens":   99999,
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for member setting conv pref on unlocked bot, got %d: %s", w.Code, w.Body.String())
	}

	// Resolve while unlocked -> picks U1, temp=0.2, historyRounds=10 (inherited), maxTokens clamped to 4096
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/resolve?agentId="+botManaged+"&userId="+uMember+"&sessionId="+sessID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve unlocked: %d %s", w.Code, w.Body.String())
	}
	var res1 resolvedModelConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res1)
	if res1.UseEnvDefault || res1.ModelSource != "user" || res1.ModelID != "my-custom-llm" || res1.APIKey != "sk-u1-secret-2222" {
		t.Fatalf("unexpected res1 model: %+v", res1)
	}
	if res1.Params.Temperature == nil || *res1.Params.Temperature != 0.2 {
		t.Fatalf("expected temp 0.2, got %+v", res1.Params.Temperature)
	}
	if res1.Params.HistoryRounds == nil || *res1.Params.HistoryRounds != 10 {
		t.Fatalf("expected inherited historyRounds 10, got %+v", res1.Params.HistoryRounds)
	}
	if !res1.MaxTokensClamped || res1.Params.MaxTokens == nil || *res1.Params.MaxTokens != 4096 {
		t.Fatalf("expected maxTokens clamped to 4096, got %+v clamped=%v", res1.Params.MaxTokens, res1.MaxTokensClamped)
	}

	// Now bot_admin LOCKS botManaged!
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botManaged, map[string]any{
		"actorUserId": uBotAdmin,
		"modelSource": "platform",
		"modelRefId":  pm1.ID,
		"locked":      true,
		"params": map[string]any{
			"temperature": 0.7,
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("lock bot: %d %s", w.Code, w.Body.String())
	}

	// Member trying to update conv pref on LOCKED bot -> 403
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/conversations/"+sessID, map[string]any{
		"actorUserId": uMember,
		"agentId":     botManaged,
		"modelSource": "user",
		"modelRefId":  um1.ID,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member overriding locked bot, got %d: %s", w.Code, w.Body.String())
	}

	// Data-plane resolve on LOCKED bot MUST ignore historical conversation_model_prefs!
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/resolve?agentId="+botManaged+"&userId="+uMember+"&sessionId="+sessID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve locked: %d %s", w.Code, w.Body.String())
	}
	var res2 resolvedModelConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res2)
	if !res2.Locked || res2.ModelSource != "platform" || res2.ModelID != "qwen3-plus" || res2.APIKey != "sk-p1-secret-1111" {
		t.Fatalf("locked bot must ignore historical conv pref and use bot model P1, got %+v", res2)
	}
	if res2.Params.Temperature == nil || *res2.Params.Temperature != 0.7 {
		t.Fatalf("locked bot must use bot temperature 0.7, got %+v", res2.Params.Temperature)
	}

	// Non-web entrypoint (e.g. DingTalk / scheduled / group chat without userId/sessionId) falls back to bot -> platform default
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/resolve?agentId="+botOther, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("resolve non-web fallback: %d %s", w.Code, w.Body.String())
	}
	var res3 resolvedModelConfigResponse
	_ = json.Unmarshal(w.Body.Bytes(), &res3)
	if res3.UseEnvDefault || res3.ModelRefID != pm1.ID {
		t.Fatalf("expected fallback to platform default P1, got %+v", res3)
	}

	// Reset conversation pref -> 200
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/models/conversations/"+sessID+"?actorUserId="+uMember, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 resetting conv pref, got %d", w.Code)
	}

	// Secondary SSRF check at resolve time: if DB row has loopback URL while loopback env is disabled -> 400 and NO apiKey
	t.Setenv("MODEL_CONFIG_ALLOW_LOOPBACK", "")
	if _, err := s.db.Pool.Exec(ctx, `UPDATE cp.platform_models SET base_url = 'http://127.0.0.1:9999/v1' WHERE id = $1`, pm1.ID); err != nil {
		t.Fatalf("tamper base_url: %v", err)
	}
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/models/resolve?agentId="+botManaged, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on secondary SSRF check at resolve time, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-p1-secret-1111") {
		t.Fatalf("blocked resolve response must never leak apiKey")
	}
}
