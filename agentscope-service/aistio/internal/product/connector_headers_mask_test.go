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
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestMaskConnectorHeadersTemplate(t *testing.T) {
	in := map[string]string{
		"Authorization":       "Bearer sk-plain-9999abcdef",
		"X-API-Key":           "secret-key-8888",
		"X-Custom-Token":      "Token my-raw-token-777",
		"X-Template-Bearer":   "Bearer {{API_KEY}}",
		"X-Template-Plain":    "{{MY_SECRET}}",
		"X-Template-Basic":    "Basic {{BASIC_AUTH}}",
		"Content-Type":        "application/json",
		"X-Trace-Source":      "plaza",
		"X-NonSensitive-Leak": "sk-leaked-in-plain-header-12345",
	}

	got := maskConnectorHeadersTemplate(in)

	if got["Authorization"] != "Bearer ****" {
		t.Fatalf("expected Authorization masked as 'Bearer ****', got %q", got["Authorization"])
	}
	if got["X-API-Key"] != "****" {
		t.Fatalf("expected X-API-Key masked as '****', got %q", got["X-API-Key"])
	}
	if got["X-Custom-Token"] != "Token ****" {
		t.Fatalf("expected X-Custom-Token masked as 'Token ****', got %q", got["X-Custom-Token"])
	}
	if got["X-Template-Bearer"] != "Bearer {{API_KEY}}" {
		t.Fatalf("expected placeholder Bearer {{API_KEY}} preserved, got %q", got["X-Template-Bearer"])
	}
	if got["X-Template-Plain"] != "{{MY_SECRET}}" {
		t.Fatalf("expected placeholder {{MY_SECRET}} preserved, got %q", got["X-Template-Plain"])
	}
	if got["X-Template-Basic"] != "Basic {{BASIC_AUTH}}" {
		t.Fatalf("expected placeholder Basic {{BASIC_AUTH}} preserved, got %q", got["X-Template-Basic"])
	}
	if got["Content-Type"] != "application/json" {
		t.Fatalf("expected Content-Type preserved, got %q", got["Content-Type"])
	}
	if got["X-Trace-Source"] != "plaza" {
		t.Fatalf("expected X-Trace-Source preserved, got %q", got["X-Trace-Source"])
	}
	if got["X-NonSensitive-Leak"] != "****" {
		t.Fatalf("expected sk- literal in non-sensitive header masked, got %q", got["X-NonSensitive-Leak"])
	}

	// Verify preserveMaskedConnectorHeaders keeps DB original value when client sends back masked placeholder
	preserved := preserveMaskedConnectorHeaders(
		map[string]string{
			"Authorization": "Bearer ****",
			"X-API-Key":     "****",
			"X-Trace-Source": "plaza-v2",
		},
		in,
	)
	if preserved["Authorization"] != "Bearer sk-plain-9999abcdef" {
		t.Fatalf("expected existing Authorization preserved on masked update, got %q", preserved["Authorization"])
	}
	if preserved["X-API-Key"] != "secret-key-8888" {
		t.Fatalf("expected existing X-API-Key preserved on masked update, got %q", preserved["X-API-Key"])
	}
	if preserved["X-Trace-Source"] != "plaza-v2" {
		t.Fatalf("expected updated non-masked header applied, got %q", preserved["X-Trace-Source"])
	}
}

func TestConnectorTemplateHeadersMaskingAndPreserveOnUpdateDB(t *testing.T) {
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

	jwtSecret := "test-jwt-secret-connector-mask-32-chars"
	internalToken := "test-internal-token-connector-mask"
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

	adminID := "mask-admin-u1"
	memberID := "mask-member-u2"
	tplID := "tpl-mask-test-001"
	subID := "sub-mask-test-001"
	now := nowMillis()

	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, adminID, "mask_admin_u1", "x", "admin,user", now)
	_, _ = db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id) DO NOTHING`, memberID, "mask_member_u2", "x", "user", now)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.connector_templates WHERE template_id = $1`, tplID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.connector_submissions WHERE submission_id = $1`, subID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE target_id IN ($1, $2)`, tplID, subID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM cp.users WHERE user_id IN ($1, $2)`, adminID, memberID)
	})

	adminTok, err := issueToken(jwtSecret, adminID, "mask_admin_u1", []string{"admin", "user"})
	if err != nil {
		t.Fatal(err)
	}
	memberTok, err := issueToken(jwtSecret, memberID, "mask_member_u2", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}

	doReq := func(method, path, token string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Create template with literal secret + placeholder + non-sensitive headers
	createRes := doReq(http.MethodPost, "/api/connectors/templates", adminTok, map[string]any{
		"templateId":  tplID,
		"name":        "Mask Test Connector",
		"transport":   "streamable-http",
		"urlTemplate": "https://mcp.example.com/v1",
		"published":   true,
		"headersTemplate": map[string]string{
			"Authorization":     "Bearer sk-plain-9999abcdef",
			"X-API-Key":         "secret-key-8888",
			"X-Template-Header": "Bearer {{API_KEY}}",
			"Content-Type":      "application/json",
			"X-Trace-Source":    "plaza",
		},
	})
	if createRes.Code != http.StatusCreated {
		t.Fatalf("create template failed: %d %s", createRes.Code, createRes.Body.String())
	}
	if strings.Contains(createRes.Body.String(), "sk-plain-9999abcdef") || strings.Contains(createRes.Body.String(), "secret-key-8888") {
		t.Fatalf("create response leaked plaintext secret: %s", createRes.Body.String())
	}

	// 2. Member calls GET /api/connectors/templates -> 0 plaintext leak, placeholders preserved
	listRes := doReq(http.MethodGet, "/api/connectors/templates", memberTok, nil)
	if listRes.Code != http.StatusOK {
		t.Fatalf("list templates failed: %d %s", listRes.Code, listRes.Body.String())
	}
	listBody := listRes.Body.String()
	if strings.Contains(listBody, "sk-plain-9999abcdef") || strings.Contains(listBody, "secret-key-8888") {
		t.Fatalf("GET /api/connectors/templates leaked plaintext secret: %s", listBody)
	}
	var listParsed struct {
		Items []struct {
			TemplateID      string            `json:"templateId"`
			HeadersTemplate map[string]string `json:"headersTemplate"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listRes.Body.Bytes(), &listParsed); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, item := range listParsed.Items {
		if item.TemplateID == tplID {
			found = true
			if item.HeadersTemplate["Authorization"] != "Bearer ****" {
				t.Fatalf("expected Authorization 'Bearer ****', got %q", item.HeadersTemplate["Authorization"])
			}
			if item.HeadersTemplate["X-API-Key"] != "****" {
				t.Fatalf("expected X-API-Key '****', got %q", item.HeadersTemplate["X-API-Key"])
			}
			if item.HeadersTemplate["X-Template-Header"] != "Bearer {{API_KEY}}" {
				t.Fatalf("expected placeholder preserved, got %q", item.HeadersTemplate["X-Template-Header"])
			}
			if item.HeadersTemplate["Content-Type"] != "application/json" || item.HeadersTemplate["X-Trace-Source"] != "plaza" {
				t.Fatalf("expected non-sensitive headers preserved, got %+v", item.HeadersTemplate)
			}
		}
	}
	if !found {
		t.Fatalf("template %s not found in list", tplID)
	}

	// 3. PUT update sending back masked headers -> DB must preserve original secret, not overwrite with ****
	updRes := doReq(http.MethodPut, "/api/connectors/templates/"+tplID, adminTok, map[string]any{
		"name":        "Mask Test Connector Updated",
		"transport":   "streamable-http",
		"urlTemplate": "https://mcp.example.com/v1",
		"headersTemplate": map[string]string{
			"Authorization":     "Bearer ****",
			"X-API-Key":         "****",
			"X-Template-Header": "Bearer {{API_KEY}}",
			"Content-Type":      "application/json",
			"X-Trace-Source":    "plaza",
		},
	})
	if updRes.Code != http.StatusOK {
		t.Fatalf("update template failed: %d %s", updRes.Code, updRes.Body.String())
	}
	if strings.Contains(updRes.Body.String(), "sk-plain-9999abcdef") || strings.Contains(updRes.Body.String(), "secret-key-8888") {
		t.Fatalf("update response leaked plaintext secret: %s", updRes.Body.String())
	}
	loaded, err := srv.loadConnectorTemplate(ctx, tplID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.HeadersTemplate["Authorization"] != "Bearer sk-plain-9999abcdef" || loaded.HeadersTemplate["X-API-Key"] != "secret-key-8888" {
		t.Fatalf("expected DB original secrets preserved on masked PUT, got %+v", loaded.HeadersTemplate)
	}

	// 4. Legacy submission row with literal secret in manifest_json -> GET /api/connectors/submissions must mask it
	manifestJSON, _ := json.Marshal(connectorTemplateReq{
		TemplateID:  tplID,
		Name:        "Legacy Submission",
		Transport:   "streamable-http",
		URLTemplate: "https://mcp.example.com/v1",
		HeadersTemplate: map[string]string{
			"Authorization":     "Bearer sk-sub-secret-7777",
			"X-Template-Header": "Bearer {{SUB_TOKEN}}",
		},
	})
	if _, err := db.Pool.Exec(ctx,
		`INSERT INTO cp.connector_submissions (submission_id, template_id, action, manifest_json, status, submitted_by, submitted_by_name, created_at, updated_at)
		 VALUES ($1,$2,'create',$3,'pending',$4,'alice',$5,$5)`,
		subID, tplID, string(manifestJSON), memberID, now,
	); err != nil {
		t.Fatal(err)
	}
	subListRes := doReq(http.MethodGet, "/api/connectors/submissions?status=pending", adminTok, nil)
	if subListRes.Code != http.StatusOK {
		t.Fatalf("list submissions failed: %d %s", subListRes.Code, subListRes.Body.String())
	}
	if strings.Contains(subListRes.Body.String(), "sk-sub-secret-7777") {
		t.Fatalf("GET /api/connectors/submissions leaked plaintext secret: %s", subListRes.Body.String())
	}
	if !strings.Contains(subListRes.Body.String(), "Bearer {{SUB_TOKEN}}") {
		t.Fatalf("expected placeholder Bearer {{SUB_TOKEN}} preserved in submission response: %s", subListRes.Body.String())
	}
}
