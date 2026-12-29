// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestConnectorRenderAndValidation(t *testing.T) {
	tpl := connectorTemplateRow{
		TemplateID:          "fetch-mcp",
		Name:                "Fetch",
		Transport:           "sse",
		URLTemplate:         "{{baseUrl}}",
		HeadersTemplate:     map[string]string{"Authorization": "Bearer {{apiKey}}", "X-Static": "ok"},
		QueryParamsTemplate: map[string]string{"token": "{{apiKey}}", "mode": "fast"},
		ParamsSchema: []ConnectorParamSchema{
			{Key: "baseUrl", Label: "Base URL", Type: "url", Required: true, Secret: false},
			{Key: "apiKey", Label: "API Key", Type: "password", Required: false, Secret: true},
		},
	}

	// Optional secret empty -> Authorization header and token query param omitted, static ones kept
	spec1, err := renderConnectorSpec(tpl, "fetch-1", map[string]string{"baseUrl": "https://mcp.example.com/sse"}, map[string]string{})
	if err != nil {
		t.Fatalf("unexpected render error: %v", err)
	}
	if spec1.URL != "https://mcp.example.com/sse" || spec1.Required {
		t.Fatalf("unexpected spec1: %+v", spec1)
	}
	if _, hasAuth := spec1.Headers["Authorization"]; hasAuth {
		t.Fatalf("expected Authorization header to be omitted when optional apiKey is empty")
	}
	if spec1.Headers["X-Static"] != "ok" {
		t.Fatalf("expected X-Static header preserved, got %+v", spec1.Headers)
	}
	if _, hasToken := spec1.QueryParams["token"]; hasToken {
		t.Fatalf("expected token query param omitted when optional apiKey is empty")
	}
	if spec1.QueryParams["mode"] != "fast" {
		t.Fatalf("expected mode query param preserved, got %+v", spec1.QueryParams)
	}

	// With secret provided -> rendered properly
	spec2, err := renderConnectorSpec(tpl, "fetch-1", map[string]string{"baseUrl": "https://mcp.example.com/sse"}, map[string]string{"apiKey": "secret-xyz"})
	if err != nil {
		t.Fatalf("unexpected render error: %v", err)
	}
	if spec2.Headers["Authorization"] != "Bearer secret-xyz" {
		t.Fatalf("expected rendered Authorization header, got %q", spec2.Headers["Authorization"])
	}
	if spec2.QueryParams["token"] != "secret-xyz" {
		t.Fatalf("expected rendered token query param, got %q", spec2.QueryParams["token"])
	}

	// Userinfo in URL rejected
	if _, err := renderConnectorSpec(tpl, "fetch-1", map[string]string{"baseUrl": "https://user:pass@mcp.example.com/sse"}, nil); err == nil {
		t.Fatalf("expected URL with userinfo to fail validation")
	}

	// Secret preservation on empty or mask
	params, secrets := splitConnectorInputs(
		tpl.ParamsSchema,
		map[string]string{"baseUrl": "https://old.example.com/sse"},
		map[string]string{"apiKey": "keep-me"},
		map[string]string{"baseUrl": "https://new.example.com/sse"},
		map[string]string{"apiKey": connectorSecretMask},
		nil,
	)
	if params["baseUrl"] != "https://new.example.com/sse" || secrets["apiKey"] != "keep-me" {
		t.Fatalf("expected secret preserved on mask, got params=%+v secrets=%+v", params, secrets)
	}
}

func TestConnectorMarketplaceEndToEndDB(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := t.Context()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = migrate(ctx, db); err != nil {
		t.Fatal(err)
	}

	jwtSecret := "test-jwt-secret-connector-marketplace-32-chars"
	internalToken := "test-internal-token-connector-marketplace"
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
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(srv.Middlewares()...)
	srv.Register(r)

	// Mint admin & normal user tokens
	adminTok, err := issueToken(jwtSecret, "admin-u1", "admin", []string{"admin", "user"})
	if err != nil {
		t.Fatal(err)
	}
	userTok, err := issueToken(jwtSecret, "normal-u2", "alice", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}
	// Ensure users exist in cp.users for JWT live check if needed
	now := nowMillis()
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, "admin-u1", "admin_cm_test", "x", "admin,user", now)
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, "normal-u2", "alice_cm_test", "x", "user", now)

	doReq := func(method, path, token, internal string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if internal != "" {
			req.Header.Set("X-Builder-Internal-Token", internal)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Builtin templates seeded (at least 4)
	w := doReq(http.MethodGet, "/api/connectors/templates", userTok, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list templates failed: %d %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Items) < 4 {
		t.Fatalf("expected >=4 builtin templates, got %d", len(listResp.Items))
	}

	// 2. Non-admin cannot create template -> 403
	customTplID := "test-stub-" + shortID("t")
	customTplID = strings.ToLower(strings.ReplaceAll(customTplID, "_", "-"))
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.bot_connector_bindings WHERE template_id=$1`, customTplID)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.connector_templates WHERE template_id=$1`, customTplID)
	})
	w = doReq(http.MethodPost, "/api/connectors/templates", userTok, "", map[string]any{
		"templateId":  customTplID,
		"name":        "User Forbidden",
		"transport":   "streamable-http",
		"urlTemplate": "http://127.0.0.1:18100/mcp",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin create template, got %d %s", w.Code, w.Body.String())
	}

	// 3. Admin creates custom template
	w = doReq(http.MethodPost, "/api/connectors/templates", adminTok, "", map[string]any{
		"templateId":      customTplID,
		"name":            "Local Stub MCP",
		"description":     "Test stub connector",
		"category":        "测试",
		"transport":       "streamable-http",
		"urlTemplate":     "{{baseUrl}}",
		"headersTemplate": map[string]string{"Authorization": "Bearer {{apiKey}}"},
		"paramsSchema": []map[string]any{
			{"key": "baseUrl", "label": "URL", "type": "url", "required": true, "secret": false},
			{"key": "apiKey", "label": "API Key", "type": "password", "required": true, "secret": true},
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create template failed: %d %s", w.Code, w.Body.String())
	}

	// 4. Insert an agent for normal user in cp.agents
	agentID := shortID("ag_cm_")
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO cp.agents (owner_id, agent_id, name, head_version, created_at, updated_at)
		 VALUES ($1, $2, $3, 1, $4, $4)`,
		"normal-u2", agentID, "Connector Test Bot", now,
	); err != nil {
		t.Fatalf("insert test agent failed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.bot_connector_bindings WHERE agent_id=$1`, agentID)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM cp.agents WHERE agent_id=$1`, agentID)
	})

	// 5. Bind connector with secret -> check DB ciphertext has no plaintext, response has mask
	secretVal := "super-secret-token-998877"
	w = doReq(http.MethodPost, "/api/agents/"+agentID+"/connectors", userTok, "", map[string]any{
		"templateId": customTplID,
		"serverName": "stub-mcp-1",
		"values": map[string]string{
			"baseUrl": "http://127.0.0.1:18100/mcp",
			"apiKey":  secretVal,
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("bind connector failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secretVal) {
		t.Fatalf("create binding response leaked secret plaintext!")
	}
	var bindResp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &bindResp)
	bindingID, _ := bindResp["bindingId"].(string)
	secretsMap, _ := bindResp["secrets"].(map[string]any)
	if secretsMap["apiKey"] != connectorSecretMask {
		t.Fatalf("expected masked apiKey, got %#v", secretsMap)
	}

	// Verify DB row does not contain plaintext in params_json or secrets_ciphertext
	var dbParams string
	var dbCipher []byte
	if err := db.Pool.QueryRow(ctx, `SELECT params_json, secrets_ciphertext FROM cp.bot_connector_bindings WHERE binding_id=$1`, bindingID).Scan(&dbParams, &dbCipher); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dbParams, secretVal) || bytes.Contains(dbCipher, []byte(secretVal)) || len(dbCipher) == 0 {
		t.Fatalf("DB secret storage check failed: params=%s cipherLen=%d", dbParams, len(dbCipher))
	}

	// 6. Internal runtime returns enabled server with decrypted Authorization header + revision1
	w = doReq(http.MethodGet, "/api/internal/agents/normal-u2/"+agentID+"/connectors/runtime", "", internalToken, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("runtime failed: %d %s", w.Code, w.Body.String())
	}
	var rt1 struct {
		Revision string                   `json:"revision"`
		Servers  []runtimeConnectorServer `json:"servers"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rt1)
	var matched *runtimeConnectorServer
	for i := range rt1.Servers {
		if rt1.Servers[i].Headers["Authorization"] == "Bearer "+secretVal {
			matched = &rt1.Servers[i]
			break
		}
	}
	if matched == nil || matched.Required {
		t.Fatalf("unexpected runtime1: %+v", rt1)
	}

	// 7. PATCH disable -> runtime returns 0 servers, revision changes, secret preserved
	enabledFalse := false
	w = doReq(http.MethodPatch, "/api/agents/"+agentID+"/connectors/"+bindingID, userTok, "", map[string]any{
		"enabled": enabledFalse,
		"secrets": map[string]string{"apiKey": ""},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch disable failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), secretVal) {
		t.Fatalf("patch response leaked secret!")
	}
	w = doReq(http.MethodGet, "/api/internal/agents/normal-u2/"+agentID+"/connectors/runtime", "", internalToken, nil)
	var rt2 struct {
		Revision string                   `json:"revision"`
		Servers  []runtimeConnectorServer `json:"servers"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rt2)
	stillPresent := false
	for _, srv := range rt2.Servers {
		if srv.Headers["Authorization"] == "Bearer "+secretVal {
			stillPresent = true
		}
	}
	if stillPresent || rt2.Revision == rt1.Revision {
		t.Fatalf("expected disabled connector absent & changed revision, got %+v vs rev1=%s", rt2, rt1.Revision)
	}

	// 8. PATCH re-enable without re-entering secret -> secret still intact in runtime
	enabledTrue := true
	w = doReq(http.MethodPatch, "/api/agents/"+agentID+"/connectors/"+bindingID, userTok, "", map[string]any{
		"enabled": enabledTrue,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch re-enable failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq(http.MethodGet, "/api/internal/agents/normal-u2/"+agentID+"/connectors/runtime", "", internalToken, nil)
	var rt3 struct {
		Revision string                   `json:"revision"`
		Servers  []runtimeConnectorServer `json:"servers"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &rt3)
	preserved := false
	for _, srv := range rt3.Servers {
		if srv.Headers["Authorization"] == "Bearer "+secretVal {
			preserved = true
		}
	}
	if !preserved {
		t.Fatalf("expected secret preserved after re-enable, got %+v", rt3)
	}

	// 9. Builtin template cannot be hard deleted
	w = doReq(http.MethodDelete, "/api/connectors/templates/github-mcp", adminTok, "", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting builtin template, got %d %s", w.Code, w.Body.String())
	}
}
