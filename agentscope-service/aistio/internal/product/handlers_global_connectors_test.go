// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGlobalConnectors_SSRFValidation(t *testing.T) {
	allowFalse := false
	allowTrue := true

	cases := []struct {
		name          string
		rawURL        string
		allowLoopback *bool
		lookup        ipLookupFunc
		wantErr       bool
	}{
		{"cloud-metadata-blocked", "http://169.254.169.254/latest/meta-data", &allowFalse, nil, true},
		{"link-local-v6-blocked", "http://[fe80::1]/mcp", &allowFalse, nil, true},
		{"unspecified-blocked", "http://0.0.0.0:8080/mcp", &allowFalse, nil, true},
		{"multicast-blocked", "http://224.0.0.1/mcp", &allowFalse, nil, true},
		{"loopback-blocked-default", "http://127.0.0.1:8080/mcp", &allowFalse, nil, true},
		{"localhost-blocked-default", "http://localhost:8080/mcp", &allowFalse, nil, true},
		{"loopback-allowed-override", "http://127.0.0.1:8080/mcp", &allowTrue, nil, false},
		{"userinfo-blocked", "https://user:pass@mcp.example.com/mcp", &allowFalse, nil, true},
		{"ftp-scheme-blocked", "ftp://mcp.example.com/mcp", &allowFalse, nil, true},
		{"public-domain-allowed", "https://mcp.example.com/mcp", &allowFalse, func(host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}, false},
		{"dns-rebinding-to-metadata-blocked", "https://evil.example.com/mcp", &allowFalse, func(host string) ([]net.IP, error) {
			return []net.IP{net.ParseIP("169.254.169.254")}, nil
		}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := validateConnectorProbeURL(tc.rawURL, tc.allowLoopback, tc.lookup)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil", tc.rawURL)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.rawURL, err)
			}
		})
	}
}

func TestGlobalConnectors_CRUD_Isolation_Precedence_Policy_And_Probe(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set; skipping PG integration test")
	}
	ctx := t.Context()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(db.Close)
	if err = migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const jwtSecret = "test-global-conn-jwt-secret-32-chars"
	const internalToken = "test-global-conn-internal-token"
	srv := &Server{
		cfg: Config{
			JWTSecret:     jwtSecret,
			InternalToken: internalToken,
			WorkspaceRoot: t.TempDir(),
		},
		db:       db,
		vaultKey: vaultKey("test-product-vault-master-key", jwtSecret),
	}
	if err := seedUsers(ctx, db); err != nil {
		t.Fatalf("seedUsers: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(srv.Middlewares()...)
	srv.Register(r)

	now := nowMillis()
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, "gc-admin-1", "gc_admin", "x", "admin,user", now)
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, "gc-user-1", "gc_user1", "x", "user", now)
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, "gc-user-2", "gc_user2", "x", "user", now)

	adminTok, _ := issueToken(jwtSecret, "gc-admin-1", "gc_admin", []string{"admin", "user"})
	user1Tok, _ := issueToken(jwtSecret, "gc-user-1", "gc_user1", []string{"user"})
	user2Tok, _ := issueToken(jwtSecret, "gc-user-2", "gc_user2", []string{"user"})

	doReq := func(method, path, bearer, intTok, realActor string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if intTok != "" {
			req.Header.Set("X-Builder-Internal-Token", intTok)
		}
		if realActor != "" {
			req.Header.Set("X-Builder-Real-Actor", realActor)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Seed a custom connector template for testing
	_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.global_connectors WHERE server_name IN ('shared-srv','org-wiki')`)
	tplID := shortID("gctpl_")
	w := doReq(http.MethodPost, "/api/connectors/templates", adminTok, "", "", map[string]any{
		"templateId":      tplID,
		"name":            "通用 MCP 测试模板",
		"description":     "用于全局连接器全链路测试",
		"category":        "研发协同",
		"transport":       "streamable-http",
		"urlTemplate":     "{{baseUrl}}",
		"headersTemplate": map[string]string{"Authorization": "Bearer {{apiKey}}"},
		"paramsSchema": []map[string]any{
			{"key": "baseUrl", "label": "服务地址", "type": "url", "required": true, "secret": false},
			{"key": "apiKey", "label": "API Key", "type": "password", "required": true, "secret": true},
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create template failed: %d %s", w.Code, w.Body.String())
	}

	// 2. Normal user cannot create org global connector (403)
	w = doReq(http.MethodPost, "/api/global-connectors", user1Tok, "", "", map[string]any{
		"scope":      "org",
		"templateId": tplID,
		"serverName": "shared-srv",
		"params":     map[string]string{"baseUrl": "https://org.example.com/mcp"},
		"secrets":    map[string]string{"apiKey": "org-secret-1"},
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for normal user creating org connector, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Admin creates 2 org global connectors
	w = doReq(http.MethodPost, "/api/global-connectors", adminTok, "", "", map[string]any{
		"scope":       "org",
		"templateId":  tplID,
		"serverName":  "shared-srv",
		"displayName": "企业公共共享服务",
		"params":      map[string]string{"baseUrl": "https://org.example.com/mcp"},
		"secrets":     map[string]string{"apiKey": "org-secret-alpha"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create org connector 1 failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "org-secret-alpha") {
		t.Fatalf("plaintext secret leaked in create response: %s", w.Body.String())
	}
	var orgConn1 map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &orgConn1)
	orgConn1ID := orgConn1["connectorId"].(string)

	w = doReq(http.MethodPost, "/api/global-connectors", adminTok, "", "", map[string]any{
		"scope":       "org",
		"templateId":  tplID,
		"serverName":  "org-wiki",
		"displayName": "企业知识库",
		"params":      map[string]string{"baseUrl": "https://wiki.example.com/mcp"},
		"secrets":     map[string]string{"apiKey": "org-wiki-secret"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create org connector 2 failed: %d %s", w.Code, w.Body.String())
	}
	var orgConn2 map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &orgConn2)
	orgConn2ID := orgConn2["connectorId"].(string)

	// 4. User1 creates a personal global connector with same serverName "shared-srv"
	w = doReq(http.MethodPost, "/api/global-connectors", user1Tok, "", "", map[string]any{
		"scope":       "personal",
		"templateId":  tplID,
		"serverName":  "shared-srv",
		"displayName": "我的个人共享服务",
		"params":      map[string]string{"baseUrl": "https://personal.example.com/mcp"},
		"secrets":     map[string]string{"apiKey": "u1-personal-secret"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("user1 create personal connector failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "u1-personal-secret") {
		t.Fatalf("plaintext personal secret leaked: %s", w.Body.String())
	}
	var u1Conn map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &u1Conn)
	u1ConnID := u1Conn["connectorId"].(string)

	// 5. Isolation checks: user2 and admin MUST NOT see user1's personal connector in list
	for _, tc := range []struct {
		name string
		tok  string
	}{
		{"user2", user2Tok},
		{"admin", adminTok},
	} {
		w = doReq(http.MethodGet, "/api/global-connectors", tc.tok, "", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s list failed: %d", tc.name, w.Code)
		}
		if strings.Contains(w.Body.String(), u1ConnID) || strings.Contains(w.Body.String(), "u1-personal-secret") {
			t.Fatalf("%s saw user1 personal connector! body=%s", tc.name, w.Body.String())
		}
		// Cross-user PATCH / DELETE / TEST -> 403 (even for admin!)
		w = doReq(http.MethodPatch, "/api/global-connectors/"+u1ConnID, tc.tok, "", "", map[string]any{"enabled": false})
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s PATCH user1 personal expected 403, got %d", tc.name, w.Code)
		}
		w = doReq(http.MethodPost, "/api/global-connectors/"+u1ConnID+"/test", tc.tok, "", "", nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s TEST user1 personal expected 403, got %d", tc.name, w.Code)
		}
		w = doReq(http.MethodDelete, "/api/global-connectors/"+u1ConnID, tc.tok, "", "", nil)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s DELETE user1 personal expected 403, got %d", tc.name, w.Code)
		}
	}

	// Non-existent connector -> 404
	w = doReq(http.MethodPatch, "/api/global-connectors/gc_does_not_exist", adminTok, "", "", map[string]any{"enabled": false})
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing connector, got %d", w.Code)
	}

	// 6. Secret preservation on PATCH with masked secret
	w = doReq(http.MethodPatch, "/api/global-connectors/"+u1ConnID, user1Tok, "", "", map[string]any{
		"displayName": "我的个人共享服务-更新",
		"secrets":     map[string]string{"apiKey": connectorSecretMask},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("user1 PATCH own personal failed: %d %s", w.Code, w.Body.String())
	}

	// 7. Insert a personal bot for user1 in cp.agents
	u1AgentID := shortID("ag_gc_")
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO cp.agents (owner_id, agent_id, name, head_version, created_at, updated_at)
		 VALUES ($1, $2, $3, 1, $4, $4)`,
		"gc-user-1", u1AgentID, "User1 Personal Bot", now,
	); err != nil {
		t.Fatalf("insert test agent failed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.bot_connector_policies WHERE agent_id=$1`, u1AgentID)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.bot_connector_bindings WHERE agent_id=$1`, u1AgentID)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.agents WHERE agent_id=$1`, u1AgentID)
	})

	// Precedence check 1: inherit_all on user1's personal bot -> shared-srv should resolve to personal (> org), plus org-wiki
	getRuntime := func(ownerID, agentID string) (string, map[string]runtimeConnectorServer) {
		w := doReq(http.MethodGet, "/api/internal/agents/"+ownerID+"/"+agentID+"/connectors/runtime", "", internalToken, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("runtime fetch failed: %d %s", w.Code, w.Body.String())
		}
		var resp struct {
			Revision string                   `json:"revision"`
			Servers  []runtimeConnectorServer `json:"servers"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		m := map[string]runtimeConnectorServer{}
		for _, srv := range resp.Servers {
			m[srv.Name] = srv
		}
		return resp.Revision, m
	}

	rev1, srvs1 := getRuntime("gc-user-1", u1AgentID)
	if _, ok := srvs1["shared-srv"]; !ok {
		t.Fatalf("expected merged servers to include shared-srv, got %d: %+v", len(srvs1), srvs1)
	}
	if _, ok := srvs1["org-wiki"]; !ok {
		t.Fatalf("expected merged servers to include org-wiki, got %d: %+v", len(srvs1), srvs1)
	}
	if srvs1["shared-srv"].URL != "https://personal.example.com/mcp" {
		t.Fatalf("expected personal global to override org global for shared-srv, got %s", srvs1["shared-srv"].URL)
	}
	if srvs1["shared-srv"].Headers["Authorization"] != "Bearer u1-personal-secret" {
		t.Fatalf("expected preserved personal secret in runtime header, got %q", srvs1["shared-srv"].Headers["Authorization"])
	}

	// Precedence check 2: add historical bot binding with same serverName "shared-srv" -> MUST override personal & org
	w = doReq(http.MethodPost, "/api/agents/"+u1AgentID+"/connectors", user1Tok, "", "", map[string]any{
		"templateId": tplID,
		"serverName": "shared-srv",
		"enabled":    true,
		"params":     map[string]string{"baseUrl": "https://bot-binding.example.com/mcp"},
		"secrets":    map[string]string{"apiKey": "bot-binding-secret"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create bot binding failed: %d %s", w.Code, w.Body.String())
	}
	rev2, srvs2 := getRuntime("gc-user-1", u1AgentID)
	if rev2 == rev1 {
		t.Fatalf("expected revision to change after adding bot binding")
	}
	if srvs2["shared-srv"].URL != "https://bot-binding.example.com/mcp" {
		t.Fatalf("expected bot binding to override personal & org global, got %s", srvs2["shared-srv"].URL)
	}

	// 8. Policy switch to allowlist (only orgConn2ID) -> org-wiki kept, personal shared-srv excluded (bot binding still kept)
	w = doReq(http.MethodPut, "/api/agents/"+u1AgentID+"/connector-policy", user1Tok, "", "", map[string]any{
		"mode":                "allowlist",
		"allowedConnectorIds": []string{orgConn2ID},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put policy failed: %d %s", w.Code, w.Body.String())
	}
	var policyResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &policyResp)
	if policyResp["mode"] != "allowlist" {
		t.Fatalf("expected mode allowlist, got %v", policyResp["mode"])
	}
	eff := policyResp["effectiveGlobalConnectors"].([]any)
	if len(eff) != 1 {
		t.Fatalf("expected 1 effective global connector under allowlist, got %d", len(eff))
	}

	// Disable orgConn2 -> disappears from runtime and revision changes
	revBeforeDisable, _ := getRuntime("gc-user-1", u1AgentID)
	w = doReq(http.MethodPatch, "/api/global-connectors/"+orgConn2ID, adminTok, "", "", map[string]any{"enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("disable orgConn2 failed: %d", w.Code)
	}
	revAfterDisable, srvsAfterDisable := getRuntime("gc-user-1", u1AgentID)
	if revAfterDisable == revBeforeDisable {
		t.Fatalf("expected revision to change after disabling global connector")
	}
	if _, exists := srvsAfterDisable["org-wiki"]; exists {
		t.Fatalf("disabled org-wiki should not appear in runtime")
	}

	// Public bot runtime check: owner = "global" only inherits org global connectors (never personal!)
	_, pubSrvs := getRuntime("global", "any-public-bot")
	if pubSrvs["shared-srv"].URL != "https://org.example.com/mcp" {
		t.Fatalf("public bot must inherit org global connector only, got %+v", pubSrvs)
	}

	// 9. Connectivity probe: SSRF block + mock MCP server success
	allowFalse := false
	srv.connectorProbeAllowLoopback = &allowFalse
	w = doReq(http.MethodPost, "/api/global-connectors", user1Tok, "", "", map[string]any{
		"scope":      "personal",
		"templateId": tplID,
		"serverName": "ssrf-target",
		"params":     map[string]string{"baseUrl": "http://169.254.169.254/latest/meta-data"},
		"secrets":    map[string]string{"apiKey": "do-not-leak-secret"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create ssrf test connector failed: %d %s", w.Code, w.Body.String())
	}
	var ssrfConn map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &ssrfConn)
	ssrfConnID := ssrfConn["connectorId"].(string)

	w = doReq(http.MethodPost, "/api/global-connectors/"+ssrfConnID+"/test", user1Tok, "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("test ssrf connector HTTP status expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "do-not-leak-secret") {
		t.Fatalf("secret leaked in probe response: %s", w.Body.String())
	}
	var ssrfProbe map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &ssrfProbe)
	if ssrfProbe["ok"] != false || ssrfProbe["status"] != "error" {
		t.Fatalf("expected SSRF probe to fail, got %+v", ssrfProbe)
	}

	// Mock MCP server returning initialize + tools/list (2 tools)
	mockMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-mcp-secret" {
			w.WriteHeader(http.StatusUnauthorized)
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
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"protocolVersion": "2025-03-26"},
			})
		case "tools/list":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"tools": []map[string]string{{"name": "search_docs"}, {"name": "get_issue"}},
				},
			})
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	defer mockMCP.Close()

	allowTrue := true
	srv.connectorProbeAllowLoopback = &allowTrue
	w = doReq(http.MethodPost, "/api/global-connectors", user1Tok, "", "", map[string]any{
		"scope":      "personal",
		"templateId": tplID,
		"serverName": "mock-mcp-ok",
		"params":     map[string]string{"baseUrl": mockMCP.URL},
		"secrets":    map[string]string{"apiKey": "mock-mcp-secret"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create mock mcp connector failed: %d %s", w.Code, w.Body.String())
	}
	var mockConn map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &mockConn)
	mockConnID := mockConn["connectorId"].(string)

	w = doReq(http.MethodPost, "/api/global-connectors/"+mockConnID+"/test", user1Tok, "", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("test mock mcp failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "mock-mcp-secret") {
		t.Fatalf("secret leaked in mock probe response: %s", w.Body.String())
	}
	var okProbe map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &okProbe)
	if okProbe["ok"] != true || okProbe["status"] != "ok" || int(okProbe["toolCount"].(float64)) != 2 {
		t.Fatalf("expected mock MCP probe ok with 2 tools, got %+v", okProbe)
	}

	// Clean up created connectors via DELETE
	for _, pair := range []struct {
		id  string
		tok string
	}{
		{orgConn1ID, adminTok},
		{orgConn2ID, adminTok},
		{u1ConnID, user1Tok},
		{ssrfConnID, user1Tok},
		{mockConnID, user1Tok},
	} {
		w = doReq(http.MethodDelete, "/api/global-connectors/"+pair.id, pair.tok, "", "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("delete %s failed: %d %s", pair.id, w.Code, w.Body.String())
		}
	}
}
