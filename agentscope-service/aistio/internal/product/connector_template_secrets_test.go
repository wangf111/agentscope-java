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
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
)

func TestConnectorTemplateSecretEncryptionLifecycle(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	id := "tpl-secret-encryption-test"
	legacyID := id + "-legacy"
	missingID := id + "-missing"
	adminID := "tpl-secret-encryption-admin"
	jwt := "test-jwt-template-encryption-32-chars"
	master := "test-master-template-encryption"
	ring := secretcrypto.NewKeyRing(master, jwt)

	cleanup := func() {
		for _, tid := range []string{id, legacyID, missingID} {
			_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.bot_connector_bindings WHERE template_id=$1", tid)
			_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.global_connectors WHERE template_id=$1", tid)
			_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.connector_templates WHERE template_id=$1", tid)
			_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.admin_audit_logs WHERE target_id=$1", tid)
		}
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.connector_submissions WHERE template_id=$1", id+"-sub")
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.users WHERE user_id=$1", adminID)
	}
	cleanup()
	t.Cleanup(cleanup)
	if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,$3,$4,$5)", adminID, adminID, "x", "admin,user", nowMillis()); err != nil {
		t.Fatal(err)
	}
	token, err := issueToken(jwt, adminID, adminID, []string{"admin", "user"})
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{cfg: Config{JWTSecret: jwt, InternalToken: "test-internal-template", WorkspaceRoot: t.TempDir()}, db: db, vaultKeyRing: ring}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(srv.Middlewares()...)
	srv.Register(router)
	req := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequest(method, path, &buf)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	readRaw := func(tid string) (string, string) {
		t.Helper()
		var h, q string
		if err := db.Pool.QueryRow(ctx, "SELECT headers_template_json, query_params_template_json FROM cp.connector_templates WHERE template_id=$1", tid).Scan(&h, &q); err != nil {
			t.Fatal(err)
		}
		return h, q
	}
	decode := func(raw string) map[string]string {
		t.Helper()
		var m map[string]string
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	assertEncrypted := func(stored, plain string) {
		t.Helper()
		if !strings.HasPrefix(stored, mcpEncryptedPrefix) || strings.Contains(stored, plain) {
			t.Fatalf("expected encrypted template value")
		}
		raw, err := decodeB64(strings.TrimPrefix(stored, mcpEncryptedPrefix))
		if err != nil {
			t.Fatal(err)
		}
		if kid, ok := secretcrypto.CiphertextKeyID(raw); !ok || kid != ring.PrimaryKeyID {
			t.Fatalf("expected current versioned encryption")
		}
		got, err := ring.Decrypt(raw, nil)
		if err != nil || string(got) != plain {
			t.Fatalf("encrypted template value does not decrypt to original: %v", err)
		}
	}
	assertMaskedResponse := func(w *httptest.ResponseRecorder) {
		t.Helper()
		for _, secret := range []string{"tpl-header-secret-111", "tpl-query-secret-222", "tpl-header-secret-new", mcpEncryptedPrefix} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatalf("API response exposed a secret or ciphertext")
			}
		}
	}
	type templateResponse struct {
		TemplateID          string            `json:"templateId"`
		HeadersTemplate     map[string]string `json:"headersTemplate"`
		QueryParamsTemplate map[string]string `json:"queryParamsTemplate"`
	}

	created := req(http.MethodPost, "/api/connectors/templates", map[string]any{
		"templateId": id, "name": "Encrypted template", "transport": "streamable-http",
		"urlTemplate": "https://mcp.example.com/v1", "published": true,
		"headersTemplate": map[string]string{
			"Authorization": "Bearer tpl-header-secret-111",
			"X-API-Key":     "{{personalKey}}",
			"Content-Type":  "application/json",
		},
		"queryParamsTemplate": map[string]string{
			"access_token": "tpl-query-secret-222",
			"token":        "{{personalKey}}",
			"format":       "json",
		},
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	assertMaskedResponse(created)

	h, q := readRaw(id)
	headers, query := decode(h), decode(q)
	assertEncrypted(headers["Authorization"], "Bearer tpl-header-secret-111")
	assertEncrypted(query["access_token"], "tpl-query-secret-222")
	if headers["X-API-Key"] != "{{personalKey}}" || query["token"] != "{{personalKey}}" || headers["Content-Type"] != "application/json" || query["format"] != "json" {
		t.Fatalf("placeholders or public fields changed")
	}

	var cr templateResponse
	if err := json.Unmarshal(created.Body.Bytes(), &cr); err != nil {
		t.Fatal(err)
	}
	if cr.HeadersTemplate["Authorization"] != "Bearer ****" || cr.QueryParamsTemplate["access_token"] != "****" {
		t.Fatalf("create response masking mismatch: %+v", cr)
	}
	listed := req(http.MethodGet, "/api/connectors/templates?includeUnpublished=true", nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("list: %d %s", listed.Code, listed.Body.String())
	}
	assertMaskedResponse(listed)
	var list struct {
		Items []templateResponse `json:"items"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range list.Items {
		if item.TemplateID == id {
			found = true
			if item.HeadersTemplate["Authorization"] != "Bearer ****" || item.QueryParamsTemplate["access_token"] != "****" {
				t.Fatal("list response masking mismatch")
			}
		}
	}
	if !found {
		t.Fatal("created template missing from list")
	}

	updated := req(http.MethodPut, "/api/connectors/templates/"+id, map[string]any{
		"headersTemplate": cr.HeadersTemplate, "queryParamsTemplate": cr.QueryParamsTemplate,
	})
	if updated.Code != http.StatusOK {
		t.Fatalf("masked update: %d %s", updated.Code, updated.Body.String())
	}
	assertMaskedResponse(updated)
	h, q = readRaw(id)
	assertEncrypted(decode(h)["Authorization"], "Bearer tpl-header-secret-111")
	assertEncrypted(decode(q)["access_token"], "tpl-query-secret-222")

	params := mustJSON(map[string]string{"personalKey": "personal-runtime-value"})
	if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.bot_connector_bindings(binding_id,owner_id,agent_id,template_id,server_name,enabled,params_json,created_at,updated_at) VALUES($1,$2,$3,$4,'tpl-secret-runtime',true,$5,1,1)",
		id+"-binding", adminID, id+"-agent", id, params); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.global_connectors(connector_id,template_id,scope,owner_id,server_name,display_name,params_json,enabled,created_at,updated_at) VALUES($1,$2,'personal',$3,'tpl-secret-global','Global test',$4,true,1,1)",
		id+"-global", id, adminID, params); err != nil {
		t.Fatal(err)
	}
	checkRuntime := func(expectedHeader string) {
		t.Helper()
		binding, err := srv.loadBotConnectorBinding(ctx, adminID, id+"-agent", id+"-binding")
		if err != nil {
			t.Fatal(err)
		}
		global, err := srv.loadGlobalConnector(ctx, id+"-global")
		if err != nil {
			t.Fatal(err)
		}
		for _, tpl := range []connectorTemplateRow{binding.Template, global.Template} {
			spec, err := renderConnectorSpec(tpl, "tpl-secret-runtime", map[string]string{"personalKey": "personal-runtime-value"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if spec.Headers["Authorization"] != expectedHeader || spec.QueryParams["access_token"] != "tpl-query-secret-222" || spec.Headers["X-API-Key"] != "personal-runtime-value" {
				t.Fatal("runtime did not render decrypted template secrets and placeholders")
			}
		}
		servers, _, _, err := srv.resolveRuntimeConnectors(ctx, adminID, id+"-agent", adminID)
		if err != nil {
			t.Fatal(err)
		}
		runtimeFound := false
		for _, server := range servers {
			if server.Name == "tpl-secret-runtime" {
				runtimeFound = true
				if server.Headers["Authorization"] != expectedHeader || server.QueryParams["access_token"] != "tpl-query-secret-222" {
					t.Fatal("runtime resolver returned incorrect template secrets")
				}
			}
		}
		if !runtimeFound {
			t.Fatal("runtime resolver did not return test connector")
		}
	}
	checkRuntime("Bearer tpl-header-secret-111")

	changed := req(http.MethodPut, "/api/connectors/templates/"+id, map[string]any{
		"headersTemplate": map[string]string{"Authorization": "Bearer tpl-header-secret-new", "X-API-Key": "{{personalKey}}"},
	})
	if changed.Code != http.StatusOK {
		t.Fatalf("change secret: %d %s", changed.Code, changed.Body.String())
	}
	assertMaskedResponse(changed)
	h, q = readRaw(id)
	assertEncrypted(decode(h)["Authorization"], "Bearer tpl-header-secret-new")
	assertEncrypted(decode(q)["access_token"], "tpl-query-secret-222")
	checkRuntime("Bearer tpl-header-secret-new")

	sub := req(http.MethodPost, "/api/connectors/submissions", map[string]any{
		"templateId": id + "-sub", "name": "Submitted template", "transport": "streamable-http",
		"urlTemplate":     "https://mcp.example.com/v1",
		"headersTemplate": map[string]string{"Authorization": "Bearer tpl-header-secret-111"},
	})
	if sub.Code != http.StatusBadRequest {
		t.Fatalf("submission with hardcoded secret: expected 400, got %d %s", sub.Code, sub.Body.String())
	}

	noMaster := secretcrypto.NewKeyRing("", jwt)
	if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.connector_templates(template_id,name,transport,url_template,headers_template_json,query_params_template_json,created_at,updated_at) VALUES($1,'Legacy template','streamable-http','https://mcp.example.com/v1',$2,'{}',1,1)",
		legacyID, mustJSON(map[string]string{"Authorization": "plaintext-header-secret"})); err != nil {
		t.Fatal(err)
	}
	srv.vaultKeyRing = noMaster
	missing := req(http.MethodPost, "/api/connectors/templates", map[string]any{
		"templateId": missingID, "name": "Missing master key", "transport": "streamable-http",
		"urlTemplate":         "https://mcp.example.com/v1",
		"queryParamsTemplate": map[string]string{"key": "tpl-query-secret-222"},
	})
	if missing.Code < 400 {
		t.Fatalf("expected missing master key error on create, got %d %s", missing.Code, missing.Body.String())
	}
	var count int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM cp.connector_templates WHERE template_id=$1", missingID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("template without master key was stored: count=%d err=%v", count, err)
	}
	legacyBefore, _ := readRaw(legacyID)
	for _, tid := range []string{id, legacyID} {
		w := req(http.MethodPut, "/api/connectors/templates/"+tid, map[string]any{
			"headersTemplate": map[string]string{"Authorization": "Bearer another-secret-value"},
		})
		if w.Code < 400 {
			t.Fatalf("update without master key succeeded: %d", w.Code)
		}
	}
	afterH, afterQ := readRaw(id)
	legacyAfter, _ := readRaw(legacyID)
	if afterH != h || afterQ != q || legacyAfter != legacyBefore {
		t.Fatal("rejected update changed stored template")
	}
	if _, err := ReencryptAllSecrets(ctx, db, noMaster, false); err == nil {
		t.Fatal("reencryption without master key succeeded")
	}
	srv.vaultKeyRing = ring

	legacy, err := encryptAESGCM(secretcrypto.DeriveKey(jwt), "legacy-header-secret")
	if err != nil {
		t.Fatal(err)
	}
	oldRing := secretcrypto.NewKeyRing("old-template-master-key", "")
	oldRing.PrimaryKeyID = "old-template-key"
	old, err := oldRing.Encrypt([]byte("legacy-query-secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	unprefixed, err := encryptAESGCM(secretcrypto.DeriveKey(jwt), "legacy-unprefixed-secret")
	if err != nil {
		t.Fatal(err)
	}
	legacyHeaders := mustJSON(map[string]string{
		"Authorization":   "Bearer plaintext-header-secret",
		"X-API-Key":       mcpEncryptedPrefix + encodeB64(legacy),
		"X-Access-Token":  encodeB64(unprefixed),
		"X-Client-Secret": "{{personalKey}}",
		"Content-Type":    "application/json",
	})
	legacyQuery := mustJSON(map[string]string{
		"key":          "plaintext-query-secret",
		"access_token": mcpEncryptedPrefix + encodeB64(old),
		"token":        "{{personalKey}}",
	})
	if _, err := db.Pool.Exec(ctx, "UPDATE cp.connector_templates SET headers_template_json=$2, query_params_template_json=$3 WHERE template_id=$1", legacyID, legacyHeaders, legacyQuery); err != nil {
		t.Fatal(err)
	}
	migrationRing := secretcrypto.NewKeyRing(master, jwt)
	migrationRing.ExtraKeys["old-template-key"] = oldRing.PrimaryKey
	if _, err := ReencryptAllSecrets(ctx, db, migrationRing, true); err != nil {
		t.Fatal(err)
	}
	lh, lq := readRaw(legacyID)
	if lh != legacyHeaders || lq != legacyQuery {
		t.Fatal("dry run changed stored templates")
	}

	report, err := ReencryptAllSecrets(ctx, db, migrationRing, false)
	if err != nil {
		t.Fatal(err)
	}
	tableFound := false
	for _, table := range report.Tables {
		if table.Table == "cp.connector_templates" {
			tableFound = true
			if table.Updated < 1 {
				t.Fatalf("legacy template was not migrated: %+v", table)
			}
		}
	}
	if !tableFound {
		t.Fatal("reencryption report does not include connector templates")
	}
	lh, lq = readRaw(legacyID)
	lmh, lmq := decode(lh), decode(lq)
	assertEncrypted(lmh["Authorization"], "Bearer plaintext-header-secret")
	assertEncrypted(lmh["X-API-Key"], "legacy-header-secret")
	assertEncrypted(lmh["X-Access-Token"], "legacy-unprefixed-secret")
	assertEncrypted(lmq["key"], "plaintext-query-secret")
	assertEncrypted(lmq["access_token"], "legacy-query-secret")
	if lmh["X-Client-Secret"] != "{{personalKey}}" || lmh["Content-Type"] != "application/json" || lmq["token"] != "{{personalKey}}" {
		t.Fatal("reencryption changed placeholders or public fields")
	}

	second, err := ReencryptAllSecrets(ctx, db, migrationRing, false)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, table := range second.Tables {
		if table.Table == "cp.connector_templates" {
			found = true
			if table.Updated != 0 {
				t.Fatalf("second template reencryption changed data: %+v", table)
			}
		}
	}
	if !found {
		t.Fatal("second reencryption report does not include connector templates")
	}
	lh2, lq2 := readRaw(legacyID)
	if lh2 != lh || lq2 != lq {
		t.Fatal("repeated reencryption changed ciphertext")
	}
}
