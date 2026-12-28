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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func bgiKBTestTemplate() connectorTemplateRow {
	for _, tpl := range builtinConnectorTemplates(1) {
		if tpl.TemplateID == "bgi-kb-mcp" {
			return tpl
		}
	}
	panic("bgi-kb-mcp builtin template not found")
}

func TestRFC8693TokenExchangeBasicAndPostAuth(t *testing.T) {
	var mu sync.Mutex
	type capturedReq struct {
		contentType string
		authHeader  string
		grantType   string
		subjectType string
		subjectTok  string
		resource    string
		scope       string
		clientID    string
		clientSec   string
	}
	var captured []capturedReq

	pasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/token" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		mu.Lock()
		captured = append(captured, capturedReq{
			contentType: r.Header.Get("Content-Type"),
			authHeader:  r.Header.Get("Authorization"),
			grantType:   r.Form.Get("grant_type"),
			subjectType: r.Form.Get("subject_token_type"),
			subjectTok:  r.Form.Get("subject_token"),
			resource:    r.Form.Get("resource"),
			scope:       r.Form.Get("scope"),
			clientID:    r.Form.Get("client_id"),
			clientSec:   r.Form.Get("client_secret"),
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mock-mcp-tok-basic",
				"token_type":   "Bearer",
				"expires_in":   600,
			})
		} else {
			// Also verify camelCase compatibility + missing expires_in default 300s -> 270s
			_ = json.NewEncoder(w).Encode(map[string]any{
				"accessToken": "mock-mcp-tok-post",
			})
		}
	}))
	defer pasSrv.Close()

	// 1. client_secret_basic
	tokBasic, ttlBasic, err := executeRFC8693TokenExchange(context.Background(), resolvedTokenExchangeConfig{
		TokenURL:         pasSrv.URL + "/token",
		ClientID:         "cid-basic",
		ClientSecret:     "csec-basic",
		ClientAuthMethod: clientAuthMethodBasic,
		Resource:         "http://10.224.26.148:8080/mcp",
		Scope:            "mcp",
		SubjectToken:     "pm_pat_mock_basic",
		GrantType:        defaultRFC8693GrantType,
		SubjectTokenType: defaultRFC8693SubjectTokenType,
	}, pasSrv.Client())
	if err != nil {
		t.Fatalf("basic exchange failed: %v", err)
	}
	if tokBasic != "mock-mcp-tok-basic" {
		t.Fatalf("unexpected basic token: %q", tokBasic)
	}
	if ttlBasic != 570*time.Second {
		t.Fatalf("expected ttl 570s (600-30), got %v", ttlBasic)
	}

	// 2. client_secret_post
	tokPost, ttlPost, err := executeRFC8693TokenExchange(context.Background(), resolvedTokenExchangeConfig{
		TokenURL:         pasSrv.URL + "/token",
		ClientID:         "cid-post",
		ClientSecret:     "csec-post",
		ClientAuthMethod: clientAuthMethodPost,
		Resource:         "http://10.224.26.148:8080/mcp",
		Scope:            "mcp",
		SubjectToken:     "pm_pat_mock_post",
		GrantType:        defaultRFC8693GrantType,
		SubjectTokenType: defaultRFC8693SubjectTokenType,
	}, pasSrv.Client())
	if err != nil {
		t.Fatalf("post exchange failed: %v", err)
	}
	if tokPost != "mock-mcp-tok-post" {
		t.Fatalf("unexpected post token: %q", tokPost)
	}
	if ttlPost != 270*time.Second {
		t.Fatalf("expected default ttl 270s (300-30), got %v", ttlPost)
	}

	if len(captured) != 2 {
		t.Fatalf("expected 2 captured requests, got %d", len(captured))
	}
	c0 := captured[0]
	expectedBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("cid-basic:csec-basic"))
	if !strings.HasPrefix(c0.contentType, "application/x-www-form-urlencoded") {
		t.Fatalf("unexpected content-type: %q", c0.contentType)
	}
	if c0.authHeader != expectedBasic {
		t.Fatalf("unexpected basic auth header: %q", c0.authHeader)
	}
	if c0.grantType != defaultRFC8693GrantType || c0.subjectType != defaultRFC8693SubjectTokenType ||
		c0.subjectTok != "pm_pat_mock_basic" || c0.resource != "http://10.224.26.148:8080/mcp" || c0.scope != "mcp" {
		t.Fatalf("unexpected basic form fields: %+v", c0)
	}
	if c0.clientID != "" || c0.clientSec != "" {
		t.Fatalf("basic auth must not send client credentials in body: %+v", c0)
	}

	c1 := captured[1]
	if c1.authHeader != "" || c1.clientID != "cid-post" || c1.clientSec != "csec-post" {
		t.Fatalf("unexpected post auth fields: %+v", c1)
	}
}

func TestTokenCacheIsolationAndAutoRenewal(t *testing.T) {
	var seq atomic.Int64
	pasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sub := r.Form.Get("subject_token")
		n := seq.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("tok-%s-%d", sub, n),
			"expires_in":   100, // cached for 70s
		})
	}))
	defer pasSrv.Close()

	cache := newConnectorTokenCache()
	now := time.Date(2026, 12, 28, 23, 0, 0, 0, time.UTC)
	cache.nowFn = func() time.Time { return now }

	cfgA := resolvedTokenExchangeConfig{
		TokenURL: pasSrv.URL + "/token", ClientID: "cid", ClientSecret: "csec",
		ClientAuthMethod: clientAuthMethodBasic, SubjectToken: "patA",
		GrantType: defaultRFC8693GrantType, SubjectTokenType: defaultRFC8693SubjectTokenType,
	}
	cfgB := resolvedTokenExchangeConfig{
		TokenURL: pasSrv.URL + "/token", ClientID: "cid", ClientSecret: "csec",
		ClientAuthMethod: clientAuthMethodBasic, SubjectToken: "patB",
		GrantType: defaultRFC8693GrantType, SubjectTokenType: defaultRFC8693SubjectTokenType,
	}

	// User A first call -> exchanges
	tokA1, err := cache.GetOrExchange(context.Background(), "gc_1", "user-a", cfgA, pasSrv.Client(), false)
	if err != nil {
		t.Fatalf("user A exchange 1 failed: %v", err)
	}
	// User B first call -> isolated cache key -> exchanges separately
	tokB1, err := cache.GetOrExchange(context.Background(), "gc_1", "user-b", cfgB, pasSrv.Client(), false)
	if err != nil {
		t.Fatalf("user B exchange 1 failed: %v", err)
	}
	if tokA1 == tokB1 || !strings.Contains(tokA1, "patA") || !strings.Contains(tokB1, "patB") {
		t.Fatalf("user isolation violated: A=%q B=%q", tokA1, tokB1)
	}

	// User A within TTL (+69s) -> cache hit
	now = now.Add(69 * time.Second)
	tokA2, err := cache.GetOrExchange(context.Background(), "gc_1", "user-a", cfgA, pasSrv.Client(), false)
	if err != nil {
		t.Fatalf("user A cached call failed: %v", err)
	}
	if tokA2 != tokA1 {
		t.Fatalf("expected cache hit for user A, got %q != %q", tokA2, tokA1)
	}
	if seq.Load() != 2 {
		t.Fatalf("expected 2 total exchanges so far, got %d", seq.Load())
	}

	// Advance past expires_in - 30s (+2s => +71s total) -> auto-renewal
	now = now.Add(2 * time.Second)
	tokA3, err := cache.GetOrExchange(context.Background(), "gc_1", "user-a", cfgA, pasSrv.Client(), false)
	if err != nil {
		t.Fatalf("user A renewal failed: %v", err)
	}
	if tokA3 == tokA1 {
		t.Fatalf("expected renewed token after expiry, still got %q", tokA3)
	}
	if seq.Load() != 3 {
		t.Fatalf("expected 3 total exchanges after renewal, got %d", seq.Load())
	}
}

func TestTokenExchangeEnvFallbackAndScopeValidation(t *testing.T) {
	tpl := bgiKBTestTemplate()

	// Scope validation: org must be rejected, personal allowed
	if err := validateTemplateAllowedScope(tpl, globalConnectorScopeOrg); err == nil {
		t.Fatalf("expected bgi-kb-mcp to reject org scope")
	}
	if err := validateTemplateAllowedScope(tpl, globalConnectorScopePersonal); err != nil {
		t.Fatalf("expected bgi-kb-mcp to allow personal scope, got %v", err)
	}

	// Without env vars and without form client creds -> error
	t.Setenv("BGI_KB_PAS_CLIENT_ID", "")
	t.Setenv("BGI_KB_PAS_CLIENT_SECRET", "")
	if _, err := resolveTokenExchangeConfig(tpl, map[string]string{}, map[string]string{"subject_token": "pm_pat_mock"}, true); err == nil {
		t.Fatalf("expected error when both form and env client credentials are missing")
	}
	j0 := tpl.toJSON()
	ac0 := j0["authConfig"].(gin.H)
	env0 := ac0["envFallbackStatus"].(gin.H)
	if env0["clientIdConfigured"].(bool) || env0["clientSecretConfigured"].(bool) {
		t.Fatalf("expected envFallbackStatus false when env unset: %+v", env0)
	}

	// With env vars set and form client creds omitted -> fallback succeeds
	t.Setenv("BGI_KB_PAS_CLIENT_ID", "env-pas-client")
	t.Setenv("BGI_KB_PAS_CLIENT_SECRET", "env-pas-secret")
	cfg, err := resolveTokenExchangeConfig(tpl, map[string]string{}, map[string]string{"subject_token": "pm_pat_mock"}, true)
	if err != nil {
		t.Fatalf("expected env fallback to succeed, got: %v", err)
	}
	if cfg.ClientID != "env-pas-client" || cfg.ClientSecret != "env-pas-secret" {
		t.Fatalf("unexpected env fallback creds: %+v", cfg)
	}
	j1 := tpl.toJSON()
	ac1 := j1["authConfig"].(gin.H)
	env1 := ac1["envFallbackStatus"].(gin.H)
	if !env1["clientIdConfigured"].(bool) || !env1["clientSecretConfigured"].(bool) {
		t.Fatalf("expected envFallbackStatus true when env set: %+v", env1)
	}
	rawJSON, _ := json.Marshal(j1)
	if strings.Contains(string(rawJSON), "env-pas-secret") || strings.Contains(string(rawJSON), "env-pas-client") {
		t.Fatalf("template JSON must never leak env credentials")
	}
}

func TestInternalConnectorProxy401RetrySessionSSEAndAuthGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var exchangeCount atomic.Int32
	pasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := exchangeCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("fresh-token-%d", n),
			"expires_in":   300,
		})
	}))
	defer pasSrv.Close()

	var mcpCalls atomic.Int32
	var seenSessionHeader atomic.Value
	var seenInternalTokenHeader atomic.Value
	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenInternalTokenHeader.Store(r.Header.Get("X-Builder-Internal-Token"))
		auth := r.Header.Get("Authorization")
		call := mcpCalls.Add(1)

		// GET SSE streaming test
		if r.Method == http.MethodGet {
			if auth != "Bearer fresh-token-2" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Mcp-Session-Id", "sess-stream-99")
			w.WriteHeader(http.StatusOK)
			flusher, _ := w.(http.Flusher)
			_, _ = w.Write([]byte("event: message\ndata: {\"ok\":true}\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			return
		}

		// POST 401 retry test: first token rejected with 401, second token succeeds
		if auth == "Bearer fresh-token-1" {
			http.Error(w, "token expired", http.StatusUnauthorized)
			return
		}
		seenSessionHeader.Store(r.Header.Get("Mcp-Session-Id"))
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "sess-mcp-42")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"call": call,
				"echo": string(body),
			},
		})
	}))
	defer mcpSrv.Close()

	allowLoopback := true
	s := &Server{
		cfg: Config{
			InternalToken:   "test-internal-secret-token",
			InternalBaseURL: "http://127.0.0.1:8081",
		},
		connectorProbeAllowLoopback: &allowLoopback,
		connectorTokenClient:        pasSrv.Client(),
		connectorProxyClient:        mcpSrv.Client(),
	}

	router := gin.New()
	router.Use(s.internalMiddleware())
	router.Any("/api/internal/connector-proxy/:handle", s.internalConnectorProxy)

	tpl := bgiKBTestTemplate()
	params := map[string]string{
		"auth_mode":          connectorAuthModeOAuth2TokenExchange,
		"mcp_url":            mcpSrv.URL + "/mcp",
		"token_url":          pasSrv.URL + "/token",
		"client_id":          "cid-proxy",
		"client_auth_method": clientAuthMethodBasic,
	}
	secrets := map[string]string{
		"client_secret": "csec-proxy",
		"subject_token": "pm_pat_proxy_user",
	}
	exCfg, err := resolveTokenExchangeConfig(tpl, params, secrets, true)
	if err != nil {
		t.Fatalf("resolveTokenExchangeConfig failed: %v", err)
	}
	handle := s.proxyRegistry().Register(connectorProxyEntry{
		connectorID: "gc_proxy_1",
		ownerUserID: "user-alice",
		serverName:  "bgi-kb-mcp",
		upstreamURL: mcpSrv.URL + "/mcp",
		template:    tpl,
		params:      params,
		secrets:     secrets,
		configHash:  exCfg.hash(),
	})

	// 1. Missing internal token -> 401
	reqNoAuth := httptest.NewRequest(http.MethodPost, "/api/internal/connector-proxy/"+handle, strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}"))
	wNoAuth := httptest.NewRecorder()
	router.ServeHTTP(wNoAuth, reqNoAuth)
	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d", wNoAuth.Code)
	}

	// 2. Wrong internal token -> 401
	reqBadAuth := httptest.NewRequest(http.MethodPost, "/api/internal/connector-proxy/"+handle, strings.NewReader("{}"))
	reqBadAuth.Header.Set("X-Builder-Internal-Token", "wrong-token")
	wBadAuth := httptest.NewRecorder()
	router.ServeHTTP(wBadAuth, reqBadAuth)
	if wBadAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong internal token, got %d", wBadAuth.Code)
	}

	// 3. Valid POST -> upstream returns 401 on fresh-token-1 -> proxy invalidates cache, re-exchanges fresh-token-2, retries ONCE -> 200
	payload := "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}"
	reqPost := httptest.NewRequest(http.MethodPost, "/api/internal/connector-proxy/"+handle, bytes.NewBufferString(payload))
	reqPost.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	reqPost.Header.Set("Content-Type", "application/json")
	reqPost.Header.Set("Accept", "application/json, text/event-stream")
	reqPost.Header.Set("Mcp-Session-Id", "sess-client-7")
	wPost := httptest.NewRecorder()
	router.ServeHTTP(wPost, reqPost)

	if wPost.Code != http.StatusOK {
		t.Fatalf("expected 200 after 401 retry, got %d body=%s", wPost.Code, wPost.Body.String())
	}
	if exchangeCount.Load() != 2 {
		t.Fatalf("expected exactly 2 token exchanges (initial + 1 retry), got %d", exchangeCount.Load())
	}
	if mcpCalls.Load() != 2 {
		t.Fatalf("expected 2 upstream MCP attempts, got %d", mcpCalls.Load())
	}
	if wPost.Header().Get("Mcp-Session-Id") != "sess-mcp-42" {
		t.Fatalf("expected Mcp-Session-Id passthrough, got %q", wPost.Header().Get("Mcp-Session-Id"))
	}
	if got, _ := seenSessionHeader.Load().(string); got != "sess-client-7" {
		t.Fatalf("expected incoming Mcp-Session-Id forwarded, got %q", got)
	}
	if got, _ := seenInternalTokenHeader.Load().(string); got != "" {
		t.Fatalf("proxy must never forward X-Builder-Internal-Token upstream, got %q", got)
	}

	// 4. Subsequent GET SSE stream reuses cached fresh-token-2 (no extra exchange) and streams SSE
	reqSSE := httptest.NewRequest(http.MethodGet, "/api/internal/connector-proxy/"+handle, nil)
	reqSSE.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	reqSSE.Header.Set("Accept", "text/event-stream")
	wSSE := httptest.NewRecorder()
	router.ServeHTTP(wSSE, reqSSE)
	if wSSE.Code != http.StatusOK {
		t.Fatalf("expected 200 on SSE stream, got %d", wSSE.Code)
	}
	if !strings.HasPrefix(wSSE.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected text/event-stream content type, got %q", wSSE.Header().Get("Content-Type"))
	}
	if !strings.Contains(wSSE.Body.String(), "event: message") {
		t.Fatalf("expected SSE body streamed, got %q", wSSE.Body.String())
	}
	if exchangeCount.Load() != 2 {
		t.Fatalf("expected cached token reuse on SSE stream (still 2 exchanges), got %d", exchangeCount.Load())
	}

	// 5. Persistent 401 -> proxy retries at most ONCE (total 2 attempts) and returns 401
	always401MCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "still unauthorized", http.StatusUnauthorized)
	}))
	defer always401MCP.Close()
	handle401 := s.proxyRegistry().Register(connectorProxyEntry{
		connectorID: "gc_proxy_401",
		ownerUserID: "user-bob",
		serverName:  "bgi-kb-mcp",
		upstreamURL: always401MCP.URL + "/mcp",
		template:    tpl,
		params:      params,
		secrets:     secrets,
		configHash:  exCfg.hash() + "-401",
	})
	beforeEx := exchangeCount.Load()
	req401 := httptest.NewRequest(http.MethodPost, "/api/internal/connector-proxy/"+handle401, strings.NewReader("{}"))
	req401.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	w401 := httptest.NewRecorder()
	router.ServeHTTP(w401, req401)
	if w401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when upstream rejects both attempts, got %d", w401.Code)
	}
	if exchangeCount.Load()-beforeEx != 2 {
		t.Fatalf("expected exactly 2 token exchanges on persistent 401, got %d", exchangeCount.Load()-beforeEx)
	}
}

func TestProbeMCPConnectorOAuth2TokenExchangeAndStaticBearer15Tools(t *testing.T) {
	// Build 15 mock BGI KB tools
	tools := make([]map[string]any, 0, 15)
	for i := 1; i <= 15; i++ {
		tools = append(tools, map[string]any{"name": fmt.Sprintf("kb_tool_%02d", i)})
	}

	var exCount atomic.Int32
	pasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := exCount.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": fmt.Sprintf("probe-tok-%d", n),
			"expires_in":   300,
		})
	}))
	defer pasSrv.Close()

	mcpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		// Reject first exchanged token once to test probe 401 retry; accept second exchanged token & static bearer
		if auth == "Bearer probe-tok-1" {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		if auth != "Bearer probe-tok-2" && auth != "Bearer static-gateway-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "probe-sess-1")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"protocolVersion": "2025-03-26"},
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"tools": tools},
			})
		}
	}))
	defer mcpSrv.Close()

	allowLoopback := true
	s := &Server{
		connectorProbeAllowLoopback: &allowLoopback,
		connectorProbeClient:        mcpSrv.Client(),
		connectorTokenClient:        pasSrv.Client(),
	}

	tpl := bgiKBTestTemplate()

	// 1. oauth2_token_exchange mode probe (with 401 retry + 15 tools)
	paramsEx := map[string]string{
		"auth_mode": connectorAuthModeOAuth2TokenExchange,
		"mcp_url":   mcpSrv.URL + "/mcp",
		"token_url": pasSrv.URL + "/token",
		"client_id": "cid-probe",
	}
	secretsEx := map[string]string{
		"client_secret": "csec-probe",
		"subject_token": "pm_pat_probe",
	}
	specEx, err := renderConnectorSpec(tpl, "bgi-kb-mcp", paramsEx, secretsEx)
	if err != nil {
		t.Fatalf("renderConnectorSpec oauth2 failed: %v", err)
	}
	exCfg, err := resolveTokenExchangeConfig(tpl, paramsEx, secretsEx, true)
	if err != nil {
		t.Fatalf("resolveTokenExchangeConfig failed: %v", err)
	}
	countEx, err := s.probeMCPConnectorWithAuth(context.Background(), specEx, func(ctx context.Context, forceRefresh bool) (string, error) {
		if forceRefresh {
			s.tokenCache().Invalidate("gc_probe", "user-probe")
		}
		return s.tokenCache().GetOrExchange(ctx, "gc_probe", "user-probe", exCfg, pasSrv.Client(), forceRefresh)
	})
	if err != nil {
		t.Fatalf("oauth2 probe failed: %v", err)
	}
	if countEx != 15 {
		t.Fatalf("expected 15 tools in oauth2 mode, got %d", countEx)
	}
	if exCount.Load() != 2 {
		t.Fatalf("expected 2 token exchanges during 401 retry probe, got %d", exCount.Load())
	}

	// 2. static_bearer mode probe (15 tools)
	paramsStatic := map[string]string{
		"auth_mode": connectorAuthModeStaticBearer,
		"mcp_url":   mcpSrv.URL + "/mcp",
	}
	secretsStatic := map[string]string{
		"bearer_token": "static-gateway-token",
	}
	specStatic, err := renderConnectorSpec(tpl, "bgi-kb-mcp", paramsStatic, secretsStatic)
	if err != nil {
		t.Fatalf("renderConnectorSpec static_bearer failed: %v", err)
	}
	countStatic, err := s.probeMCPConnector(context.Background(), specStatic)
	if err != nil {
		t.Fatalf("static_bearer probe failed: %v", err)
	}
	if countStatic != 15 {
		t.Fatalf("expected 15 tools in static_bearer mode, got %d", countStatic)
	}
}
