package product

import (
	"bytes"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestMissingMasterKeyRejectsNewWritesWith4xx(t *testing.T) {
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

	const secret = "test-write-only-secret-canary"
	const master = "test-product-vault-master-key"
	suffix := shortID("")
	name := "nokey-" + suffix
	chID := "ch-nokey-" + suffix
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(t.Context(), "DELETE FROM cp.global_connectors WHERE server_name IN ($1,$2)", name, name+"-new")
		_, _ = db.Pool.Exec(t.Context(), "DELETE FROM cp.channels WHERE channel_id IN ($1,$2)", chID, chID+"-new")
	})
	connBody := func(n string) map[string]any {
		return map[string]any{"scope": "org", "templateId": tplID, "serverName": n,
			"params":  map[string]string{"baseUrl": "https://org.example.com/mcp"},
			"secrets": map[string]string{"apiKey": secret}}
	}
	props := func(v string) map[string]any { return map[string]any{"appKey": "test-app-key", "appSecret": v} }
	req := func(method, path string, b any) *httptest.ResponseRecorder {
		return doReq(method, path, adminTok, "", "", b)
	}
	w = req(http.MethodPost, "/api/global-connectors", connBody(name))
	if w.Code != http.StatusCreated {
		t.Fatalf("create connector with key: %d %s", w.Code, w.Body.String())
	}
	var conn map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &conn)
	connID, _ := conn["connectorId"].(string)
	w = req(http.MethodPost, "/api/channels", map[string]any{"channelId": chID, "type": "dingtalk", "disabled": true, "properties": props(secret)})
	if w.Code < 200 || w.Code >= 300 {
		t.Fatalf("create channel with key: %d %s", w.Code, w.Body.String())
	}
	w = req(http.MethodPost, "/api/vaults", map[string]any{"displayName": "missing-key-test-" + suffix})
	if w.Code != http.StatusOK {
		t.Fatalf("create vault: %d %s", w.Code, w.Body.String())
	}
	var vault map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &vault)
	vaultID, _ := vault["id"].(string)
	t.Cleanup(func() { _, _ = db.Pool.Exec(t.Context(), "DELETE FROM vaults WHERE vault_id=$1", vaultID) })

	var beforeConn, beforeCh []byte
	_ = db.Pool.QueryRow(ctx, "SELECT secrets_ciphertext FROM cp.global_connectors WHERE connector_id=$1", connID).Scan(&beforeConn)
	_ = db.Pool.QueryRow(ctx, "SELECT secrets_ciphertext FROM cp.channels WHERE channel_id=$1", chID).Scan(&beforeCh)

	srv.cfg.VaultMasterKey = ""
	srv.vaultKey = nil
	srv.vaultKeyRing = newVaultKeyRing("", jwtSecret)
	cases := []struct {
		name, method, path string
		body               any
	}{
		{"create connector", http.MethodPost, "/api/global-connectors", connBody(name + "-new")},
		{"update connector", http.MethodPatch, "/api/global-connectors/" + connID, map[string]any{"secrets": map[string]string{"apiKey": secret + "-changed"}}},
		{"create channel", http.MethodPost, "/api/channels", map[string]any{"channelId": chID + "-new", "type": "dingtalk", "disabled": true, "properties": props(secret)}},
		{"update channel", http.MethodPut, "/api/channels/" + chID, map[string]any{"properties": props(secret + "-changed")}},
		{"create template", http.MethodPost, "/api/connectors/templates", map[string]any{
			"templateId": tplID + "b", "name": "主密钥测试模板", "transport": "streamable-http",
			"urlTemplate": "https://org.example.com/mcp", "headersTemplate": map[string]string{"Authorization": "Bearer " + secret},
		}},
		{"add vault credential", http.MethodPost, "/api/vaults/" + vaultID + "/credentials", map[string]any{"type": "bearer", "label": "test", "target": "https://org.example.com", "secret": secret}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := req(tc.method, tc.path, tc.body)
			if w.Code != http.StatusPreconditionFailed {
				t.Fatalf("got %d %s, want 412", w.Code, w.Body.String())
			}
			body := w.Body.String()
			if !strings.Contains(body, missingMasterKeyMessage) {
				t.Fatalf("missing Chinese message: %s", body)
			}
			for _, forbidden := range []string{secret, master, jwtSecret, "BUILDER_VAULT_MASTER_KEY"} {
				if strings.Contains(body, forbidden) {
					t.Fatal("response contains sensitive or internal key information")
				}
			}
		})
	}
	var count int
	if err := db.Pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM cp.global_connectors WHERE server_name=$1) + (SELECT count(*) FROM cp.channels WHERE channel_id=$2)", name+"-new", chID+"-new").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("rejected writes created %d rows", count)
	}
	var afterConn, afterCh []byte
	_ = db.Pool.QueryRow(ctx, "SELECT secrets_ciphertext FROM cp.global_connectors WHERE connector_id=$1", connID).Scan(&afterConn)
	_ = db.Pool.QueryRow(ctx, "SELECT secrets_ciphertext FROM cp.channels WHERE channel_id=$1", chID).Scan(&afterCh)
	if !bytes.Equal(beforeConn, afterConn) || !bytes.Equal(beforeCh, afterCh) {
		t.Fatal("rejected update changed stored ciphertext")
	}

	srv.cfg.VaultMasterKey = master
	srv.vaultKeyRing = newVaultKeyRing(master, jwtSecret)
	w = req(http.MethodPost, "/api/global-connectors", connBody(name+"-new"))
	if w.Code != http.StatusCreated {
		t.Fatalf("write after configuring master key: %d %s", w.Code, w.Body.String())
	}
}
