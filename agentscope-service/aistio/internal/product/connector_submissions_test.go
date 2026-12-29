// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestValidateNoHardcodedSecrets(t *testing.T) {
	good := connectorTemplateReq{
		TemplateID:          "good-mcp",
		Name:                "Good MCP",
		Transport:           "streamable-http",
		URLTemplate:         "{{baseUrl}}/mcp",
		HeadersTemplate:     map[string]string{"Authorization": "Bearer {{apiKey}}", "X-Tenant": "bgi"},
		QueryParamsTemplate: map[string]string{"token": "{{apiKey}}", "mode": "fast"},
		ParamsSchema: []ConnectorParamSchema{
			{Key: "baseUrl", Label: "Base URL", Type: "url", Required: true},
			{Key: "apiKey", Label: "API Key", Type: "password", Required: true, Secret: true},
		},
	}
	if err := validateNoHardcodedSecrets(good); err != nil {
		t.Fatalf("expected valid placeholder manifest to pass, got %v", err)
	}

	badBearer := good
	badBearer.HeadersTemplate = map[string]string{"Authorization": "Bearer sk-1234567890abcdef"}
	if err := validateNoHardcodedSecrets(badBearer); err == nil {
		t.Fatalf("expected hardcoded Bearer sk-... to be rejected")
	}

	badGhp := good
	badGhp.URLTemplate = "https://mcp.example.com/mcp?token=ghp_1234567890abcdef"
	if err := validateNoHardcodedSecrets(badGhp); err == nil {
		t.Fatalf("expected hardcoded ghp_... in URL to be rejected")
	}

	badHeader := good
	badHeader.HeadersTemplate = map[string]string{"X-API-Key": "plain-literal-secret-12345"}
	if err := validateNoHardcodedSecrets(badHeader); err == nil {
		t.Fatalf("expected literal sensitive header to be rejected")
	}
}

func TestConnectorPermissionsAndSubmissionsDB(t *testing.T) {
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

	jwtSecret := "test-jwt-secret-connector-p2-at-least-32-chars"
	internalToken := "test-internal-token-connector-p2-32-chars"
	srv := &Server{
		cfg: Config{
			JWTSecret:     jwtSecret,
			InternalToken: internalToken,
			WorkspaceRoot: t.TempDir(),
		},
		db:       db,
		vaultKey: vaultKey("test-product-vault-master-key", jwtSecret),
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if owner := c.GetHeader("X-Test-Owner"); owner != "" {
			SetResourceOwner(c, owner)
		}
		c.Next()
	})
	r.Use(srv.Middlewares()...)
	srv.Register(r)

	nowInit := nowMillis()
	for _, u := range []struct{ id, name, roles string }{
		{"u-admin-p2", "admin_p2_test", "admin,user"},
		{"u-creator-p2", "creator_p2_test", "user"},
		{"u-alice-p2", "alice_p2_test", "user"},
		{"u-bob-p2", "bob_p2_test", "user"},
	} {
		_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, u.id, u.name, "x", u.roles, nowInit)
	}

	adminTok, err := issueToken(jwtSecret, "u-admin-p2", "admin_p2_test", []string{"admin", "user"})
	if err != nil {
		t.Fatal(err)
	}
	creatorTok, err := issueToken(jwtSecret, "u-creator-p2", "creator_p2_test", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}
	aliceTok, err := issueToken(jwtSecret, "u-alice-p2", "alice_p2_test", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}
	bobTok, err := issueToken(jwtSecret, "u-bob-p2", "bob_p2_test", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}

	doReq := func(method, path, tok, owner string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if owner != "" {
			req.Header.Set("X-Test-Owner", owner)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	cleanTestData := func() {
		bg := context.Background()
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.bot_connector_bindings WHERE agent_id IN ('bot-pub-creator', 'bot-pub-legacy', 'bot-alice-priv')`)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.agent_creator_meta WHERE agent_id IN ('bot-pub-creator', 'bot-pub-legacy', 'bot-alice-priv')`)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.agents WHERE agent_id IN ('bot-pub-creator', 'bot-pub-legacy', 'bot-alice-priv')`)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.connector_submissions WHERE template_id LIKE 'p2-sub-%' OR template_id = 'github-mcp'`)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.connector_templates WHERE template_id LIKE 'p2-sub-%'`)
	}
	cleanTestData()
	t.Cleanup(cleanTestData)

	// Seed 3 agents directly: public bot with creator, legacy public bot without creator, alice personal bot
	now := nowMillis()
	seedAgent := func(owner, agentID, creator string) {
		_, err := db.Pool.Exec(ctx,
			`INSERT INTO cp.agents (owner_id, agent_id, workspace_path, name, head_version, created_at, updated_at)
			 VALUES ($1,$2,$3,$4,1,$5,$5) ON CONFLICT (owner_id, agent_id) DO NOTHING`,
			owner, agentID, t.TempDir(), agentID, now,
		)
		if err != nil {
			t.Fatal(err)
		}
		if creator != "" {
			srv.recordAgentCreator(ctx, owner, agentID, creator, now)
		}
	}
	seedAgent("namespace:public", "bot-pub-creator", "u-creator-p2")
	seedAgent("namespace:public", "bot-pub-legacy", "")
	seedAgent("u-alice-p2", "bot-alice-priv", "u-alice-p2")

	// === Part 1: Public Bot Connector Write Permission Hardening ===
	// 1a. Creator can POST/PATCH on their public bot
	w := doReq("POST", "/api/agents/bot-pub-creator/connectors", creatorTok, "namespace:public", map[string]any{
		"templateId": "fetch-mcp",
		"serverName": "creator-fetch",
		"params":     map[string]string{"baseUrl": "https://fetch.example.com/sse"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("creator POST public bot expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var createdBinding struct {
		BindingID string `json:"bindingId"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createdBinding)

	// 1b. Ordinary user alice gets 403 on POST/PATCH/DELETE, 200 with canManage=false on GET
	if w := doReq("POST", "/api/agents/bot-pub-creator/connectors", aliceTok, "namespace:public", map[string]any{
		"templateId": "fetch-mcp",
		"serverName": "alice-attempt",
		"params":     map[string]string{"baseUrl": "https://fetch.example.com/sse"},
	}); w.Code != http.StatusForbidden {
		t.Fatalf("alice POST public bot expected 403, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("PATCH", "/api/agents/bot-pub-creator/connectors/"+createdBinding.BindingID, aliceTok, "namespace:public", map[string]any{
		"enabled": false,
	}); w.Code != http.StatusForbidden {
		t.Fatalf("alice PATCH public bot expected 403, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("DELETE", "/api/agents/bot-pub-creator/connectors/"+createdBinding.BindingID, aliceTok, "namespace:public", nil); w.Code != http.StatusForbidden {
		t.Fatalf("alice DELETE public bot expected 403, got %d: %s", w.Code, w.Body.String())
	}
	w = doReq("GET", "/api/agents/bot-pub-creator/connectors", aliceTok, "namespace:public", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("alice GET public bot expected 200, got %d", w.Code)
	}
	var listResp struct {
		CanManage bool `json:"canManage"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if listResp.CanManage {
		t.Fatalf("expected canManage=false for alice on public bot")
	}

	// 1c. Admin can PATCH/DELETE on public bot AND legacy public bot without creator
	if w := doReq("PATCH", "/api/agents/bot-pub-creator/connectors/"+createdBinding.BindingID, adminTok, "namespace:public", map[string]any{
		"enabled": false,
	}); w.Code != http.StatusOK {
		t.Fatalf("admin PATCH public bot expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("POST", "/api/agents/bot-pub-legacy/connectors", creatorTok, "namespace:public", map[string]any{
		"templateId": "fetch-mcp",
		"params":     map[string]string{"baseUrl": "https://fetch.example.com/sse"},
	}); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin POST legacy public bot expected 403, got %d", w.Code)
	}
	if w := doReq("POST", "/api/agents/bot-pub-legacy/connectors", adminTok, "namespace:public", map[string]any{
		"templateId": "fetch-mcp",
		"params":     map[string]string{"baseUrl": "https://fetch.example.com/sse"},
	}); w.Code != http.StatusCreated {
		t.Fatalf("admin POST legacy public bot expected 201, got %d: %s", w.Code, w.Body.String())
	}

	// 1d. Alice can manage her own personal bot
	if w := doReq("POST", "/api/agents/bot-alice-priv/connectors", aliceTok, "u-alice-p2", map[string]any{
		"templateId": "fetch-mcp",
		"params":     map[string]string{"baseUrl": "https://fetch.example.com/sse"},
	}); w.Code != http.StatusCreated {
		t.Fatalf("alice POST personal bot expected 201, got %d: %s", w.Code, w.Body.String())
	}

	// === Part 2: Connector Submissions & Approval Flow ===
	// 2a. Hardcoded secret rejected with 400
	if w := doReq("POST", "/api/connectors/submissions", aliceTok, "", map[string]any{
		"templateId":      "p2-sub-bad",
		"name":            "Bad Secret MCP",
		"transport":       "streamable-http",
		"urlTemplate":     "{{baseUrl}}",
		"headersTemplate": map[string]string{"Authorization": "Bearer sk-1234567890abcdef"},
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("expected hardcoded secret submission 400, got %d: %s", w.Code, w.Body.String())
	}

	// 2b. Non-admin cannot submit update for builtin template
	if w := doReq("POST", "/api/connectors/submissions", aliceTok, "", map[string]any{
		"templateId":  "github-mcp",
		"name":        "Hijack GitHub",
		"transport":   "streamable-http",
		"urlTemplate": "{{baseUrl}}",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("expected non-admin builtin update 403, got %d: %s", w.Code, w.Body.String())
	}

	// 2c. Alice submits valid manifest as pending
	w = doReq("POST", "/api/connectors/submissions", aliceTok, "", map[string]any{
		"status": "pending",
		"manifest": map[string]any{
			"templateId":      "p2-sub-alpha",
			"name":            "Alpha Bio MCP v1",
			"description":     "v1 description",
			"category":        "生物信息",
			"transport":       "streamable-http",
			"urlTemplate":     "{{baseUrl}}/mcp",
			"headersTemplate": map[string]string{"Authorization": "Bearer {{apiKey}}"},
			"paramsSchema": []map[string]any{
				{"key": "baseUrl", "label": "服务地址", "type": "url", "required": true},
				{"key": "apiKey", "label": "API Key", "type": "password", "required": true, "secret": true},
			},
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("alice create submission expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var sub1 struct {
		SubmissionID string `json:"submissionId"`
		Status       string `json:"status"`
		Action       string `json:"action"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sub1)
	if sub1.Status != "pending" || sub1.Action != "create" {
		t.Fatalf("unexpected sub1: %+v", sub1)
	}

	// 2d. Alice cannot approve her own submission -> 403
	if w := doReq("POST", "/api/connectors/submissions/"+sub1.SubmissionID+"/approve", aliceTok, "", map[string]any{}); w.Code != http.StatusForbidden {
		t.Fatalf("alice self-approve expected 403, got %d", w.Code)
	}

	// 2e. Admin reject without reviewNote -> 400
	if w := doReq("POST", "/api/connectors/submissions/"+sub1.SubmissionID+"/reject", adminTok, "", map[string]any{"reviewNote": "   "}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty reject note expected 400, got %d", w.Code)
	}

	// 2f. Admin rejects with reason -> rejected & NOT in connector_templates
	if w := doReq("POST", "/api/connectors/submissions/"+sub1.SubmissionID+"/reject", adminTok, "", map[string]any{"reviewNote": "请补充更清晰的简介"}); w.Code != http.StatusOK {
		t.Fatalf("admin reject expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := srv.loadConnectorTemplate(ctx, "p2-sub-alpha"); err == nil {
		t.Fatalf("rejected submission must not be written to cp.connector_templates")
	}

	// 2g. Alice edits rejected submission & resubmits as pending
	if w := doReq("PUT", "/api/connectors/submissions/"+sub1.SubmissionID, aliceTok, "", map[string]any{
		"status": "pending",
		"manifest": map[string]any{
			"templateId":      "p2-sub-alpha",
			"name":            "Alpha Bio MCP v1",
			"description":     "已补充完整简介",
			"category":        "生物信息",
			"transport":       "streamable-http",
			"urlTemplate":     "{{baseUrl}}/mcp",
			"headersTemplate": map[string]string{"Authorization": "Bearer {{apiKey}}"},
			"paramsSchema": []map[string]any{
				{"key": "baseUrl", "label": "服务地址", "type": "url", "required": true},
				{"key": "apiKey", "label": "API Key", "type": "password", "required": true, "secret": true},
			},
		},
	}); w.Code != http.StatusOK {
		t.Fatalf("alice resubmit expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// 2h. Admin approves -> published in cp.connector_templates with created_by=u-alice-p2
	if w := doReq("POST", "/api/connectors/submissions/"+sub1.SubmissionID+"/approve", adminTok, "", map[string]any{"reviewNote": "合规通过"}); w.Code != http.StatusOK {
		t.Fatalf("admin approve expected 200, got %d: %s", w.Code, w.Body.String())
	}
	tpl1, err := srv.loadConnectorTemplate(ctx, "p2-sub-alpha")
	if err != nil {
		t.Fatalf("approved template not found: %v", err)
	}
	if tpl1.CreatedBy != "u-alice-p2" || !tpl1.Published || tpl1.Description != "已补充完整简介" {
		t.Fatalf("unexpected approved template: %+v", tpl1)
	}

	// 2i. Bob tries to submit update for Alice's published template -> 403
	if w := doReq("POST", "/api/connectors/submissions", bobTok, "", map[string]any{
		"templateId":  "p2-sub-alpha",
		"name":        "Bob Hijack",
		"transport":   "streamable-http",
		"urlTemplate": "{{baseUrl}}/mcp",
	}); w.Code != http.StatusForbidden {
		t.Fatalf("bob update alice template expected 403, got %d: %s", w.Code, w.Body.String())
	}

	// 2j. Alice submits update -> online v1 unchanged before approval, updated after approval
	w = doReq("POST", "/api/connectors/submissions", aliceTok, "", map[string]any{
		"status": "pending",
		"manifest": map[string]any{
			"templateId":  "p2-sub-alpha",
			"name":        "Alpha Bio MCP v2",
			"description": "升级 v2",
			"category":    "生物信息",
			"transport":   "streamable-http",
			"urlTemplate": "{{baseUrl}}/v2/mcp",
			"paramsSchema": []map[string]any{
				{"key": "baseUrl", "label": "服务地址", "type": "url", "required": true},
			},
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("alice update submission expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var sub2 struct {
		SubmissionID string `json:"submissionId"`
		Action       string `json:"action"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sub2)
	if sub2.Action != "update" {
		t.Fatalf("expected action=update, got %s", sub2.Action)
	}
	// Still v1 online before approval!
	tplBefore, _ := srv.loadConnectorTemplate(ctx, "p2-sub-alpha")
	if tplBefore.Name != "Alpha Bio MCP v1" {
		t.Fatalf("expected online template still v1 before approval, got %s", tplBefore.Name)
	}
	// Approve v2 -> now v2 online
	if w := doReq("POST", "/api/connectors/submissions/"+sub2.SubmissionID+"/approve", adminTok, "", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("admin approve v2 expected 200, got %d: %s", w.Code, w.Body.String())
	}
	tplAfter, _ := srv.loadConnectorTemplate(ctx, "p2-sub-alpha")
	if tplAfter.Name != "Alpha Bio MCP v2" || tplAfter.URLTemplate != "{{baseUrl}}/v2/mcp" {
		t.Fatalf("expected online template v2 after approval, got %+v", tplAfter)
	}
}
