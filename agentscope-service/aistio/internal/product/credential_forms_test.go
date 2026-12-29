package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestM3CredentialFormLifecycleAntiReplayAndWriteOnly(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("AISTIO_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := OpenDB(ctx, dsn)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer db.Close()
	if err := migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cfg := DefaultConfig()
	cfg.VaultMasterKey = "test-m3-independent-vault-master-key"
	cfg.InternalToken = "test-m3-internal-tok"
	s := &Server{cfg: cfg, db: db, vaultKeyRing: newVaultKeyRing(cfg.VaultMasterKey, cfg.JWTSecret)}

	staffID := "u_m3_staff_" + plazaNewID()[:8]
	otherID := "u_m3_other_" + plazaNewID()[:8]
	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,'x','user',1),($3,$4,'x','user',1)",
		staffID, "m3s_"+staffID, otherID, "m3o_"+otherID)
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.credential_form_requests WHERE user_id IN ($1,$2)", staffID, otherID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.global_connectors WHERE owner_id IN ($1,$2)", staffID, otherID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.users WHERE user_id IN ($1,$2)", staffID, otherID)
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(s.internalMiddleware())
	s.registerCredentialForms(r)

	doReq := func(method, path, user, formTok string, body any) (int, string, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Builder-Internal-Token", cfg.InternalToken)
		req.Header.Set("X-Builder-Internal-User", user)
		if formTok != "" {
			req.Header.Set("X-Credential-Form-Token", formTok)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		raw := w.Body.String()
		var out map[string]any
		_ = json.Unmarshal([]byte(raw), &out)
		return w.Code, raw, out
	}

	// 1. Staff cannot request enterprise_channel credential card (403)
	code, _, _ := doReq("POST", "/api/internal/credential-forms", staffID, "", map[string]any{
		"sessionId": "sess-1", "targetType": "enterprise_channel", "operation": "replace", "targetName": "企微通道",
	})
	if code != 403 {
		t.Fatalf("expected 403 for staff requesting enterprise_channel card, got %d", code)
	}

	// 2. Staff creates personal_connector card for BGI KB
	code, _, created := doReq("POST", "/api/internal/credential-forms", staffID, "", map[string]any{
		"sessionId": "sess-kb-1", "targetType": "personal_connector", "operation": "create",
		"targetName": "华大知识库",
		"draft": map[string]any{
			"templateId": "bgi-knowledge-base",
			"serverName": "bgi-kb-m3-test",
			"tokenUrl":   "http://127.0.0.1:58999/oauth/token",
			"mcpUrl":     "http://127.0.0.1:58999/mcp",
		},
	})
	if code != 201 {
		t.Fatalf("create credential form failed: %d %+v", code, created)
	}
	formID, _ := created["formId"].(string)
	if !strings.HasPrefix(formID, "cf_") {
		t.Fatalf("invalid formId: %q", formID)
	}
	if _, hasTok := created["formToken"]; hasTok {
		t.Fatalf("create response must NOT include one-time formToken")
	}

	// 3. Another user trying to open or view status gets 404 (no existence leak)
	code, _, _ = doReq("POST", "/api/internal/credential-forms/"+formID+"/open", otherID, "", nil)
	if code != 404 {
		t.Fatalf("expected 404 for other user opening form, got %d", code)
	}

	// 4. Owner opens card -> receives 256-bit one-time formToken
	code, _, opened := doReq("POST", "/api/internal/credential-forms/"+formID+"/open", staffID, "", nil)
	if code != 200 {
		t.Fatalf("open form failed: %d", code)
	}
	formTok, _ := opened["formToken"].(string)
	if len(formTok) != 64 {
		t.Fatalf("expected 64-hex-char 256-bit formToken, got len=%d", len(formTok))
	}

	// 5. Submit PAT + client_id -> saved, encrypted in cp.global_connectors, NEVER echoed in response!
	secretPAT := "pm_pat_super_secret_do_not_echo_999"
	secretCID := "bgi_client_id_secret_888"
	code, rawResp, submitted := doReq("POST", "/api/internal/credential-forms/"+formID+"/submit", staffID, formTok, map[string]any{
		"values": map[string]string{
			"subject_token": secretPAT,
			"client_id":     secretCID,
		},
	})
	if code != 200 || submitted["status"] != "saved" {
		t.Fatalf("submit failed: %d %s", code, rawResp)
	}
	if strings.Contains(rawResp, secretPAT) || strings.Contains(rawResp, secretCID) {
		t.Fatalf("submit response leaked plaintext secret!")
	}
	credRef, _ := submitted["credentialRef"].(string)
	targetID, _ := submitted["targetId"].(string)
	if !strings.HasPrefix(credRef, "cref_") || targetID == "" {
		t.Fatalf("expected opaque credentialRef and targetId, got %+v", submitted)
	}

	// 6. Replay submit MUST return 409 Conflict!
	code, _, _ = doReq("POST", "/api/internal/credential-forms/"+formID+"/submit", staffID, formTok, map[string]any{
		"values": map[string]string{"subject_token": "replay-attempt"},
	})
	if code != 409 {
		t.Fatalf("expected 409 on replay submit, got %d", code)
	}

	// 7. Verify encrypted storage in cp.global_connectors and write-only status endpoint
	var paramsJSON string
	var secCT []byte
	if err := db.Pool.QueryRow(ctx, "SELECT params_json, secrets_ciphertext FROM cp.global_connectors WHERE connector_id = $1", targetID).Scan(&paramsJSON, &secCT); err != nil {
		t.Fatalf("query saved connector: %v", err)
	}
	if strings.Contains(paramsJSON, secretPAT) || strings.Contains(paramsJSON, secretCID) {
		t.Fatalf("params_json leaked secret: %s", paramsJSON)
	}
	decSec, err := s.decryptConnectorSecrets(secCT)
	if err != nil || decSec["subject_token"] != secretPAT || decSec["client_id"] != secretCID {
		t.Fatalf("decrypted connector secrets mismatch: %+v err=%v", decSec, err)
	}

	code, statusRaw, statusObj := doReq("GET", "/api/internal/credential-forms/"+formID+"/status", staffID, "", nil)
	if code != 200 || statusObj["status"] != "saved" || statusObj["credentialRef"] != credRef {
		t.Fatalf("status endpoint mismatch: %d %s", code, statusRaw)
	}
	if strings.Contains(statusRaw, secretPAT) || strings.Contains(statusRaw, secretCID) {
		t.Fatalf("status response leaked secret!")
	}
}
