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

func TestM2ToolApprovalPrecedenceAndHardBoundaries(t *testing.T) {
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
	cfg.VaultMasterKey = "test-m2-vault-master-key"
	cfg.InternalToken = "test-internal-tok"
	s := &Server{cfg: cfg, db: db, vaultKeyRing: newVaultKeyRing(cfg.VaultMasterKey, cfg.JWTSecret)}

	staffID := "u_m2_staff_" + plazaNewID()[:8]
	adminID := "u_m2_admin_" + plazaNewID()[:8]
	_, err = db.Pool.Exec(ctx, "INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,'x','user',1),($3,$4,'x','admin',1)",
		staffID, "m2s_"+staffID, adminID, "m2a_"+adminID)
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.tool_approval_rules WHERE owner_user_id=$1 OR created_by IN ($1,$2)", staffID, adminID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.user_tool_approval_settings WHERE user_id IN ($1,$2)", staffID, adminID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM cp.users WHERE user_id IN ($1,$2)", staffID, adminID)
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(s.internalMiddleware())
	s.registerToolApproval(r)

	doJSON := func(method, path, user string, body any) (int, map[string]any) {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Builder-Internal-Token", cfg.InternalToken)
		req.Header.Set("X-Builder-Internal-User", user)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// 1. Set staff mode to run_all
	code, _ := doJSON("PUT", "/api/internal/tool-approval/mode", staffID, map[string]any{"mode": "run_all"})
	if code != 200 {
		t.Fatalf("set mode run_all: %d", code)
	}

	// 2. Hard boundary delete_bot MUST STILL ASK even under run_all!
	code, out := doJSON("POST", "/api/internal/tool-approval/evaluate", staffID, map[string]any{
		"userId": staffID, "toolName": "delete_bot", "resourceOwner": staffID, "isMainBot": true, "isDelegated": false,
	})
	if code != 200 || out["decision"] != "ask" || out["source"] != "hard_boundary" || out["hardBoundary"] != true {
		t.Fatalf("expected hard_boundary ask for delete_bot under run_all, got %d %+v", code, out)
	}

	// 3. Attempting to add personal "never" rule for delete_bot is rejected
	code, _ = doJSON("POST", "/api/internal/tool-approval/rules", staffID, map[string]any{
		"scope": "personal", "effect": "never", "rawText": "删除 Bot 从不询问",
	})
	if code != 400 {
		t.Fatalf("expected 400 rejecting never rule on hard boundary, got %d", code)
	}

	// 4. Staff cannot create enterprise rule (403)
	code, _ = doJSON("POST", "/api/internal/tool-approval/rules", staffID, map[string]any{
		"scope": "enterprise", "effect": "ask", "rawText": "创建 Bot 先询问",
	})
	if code != 403 {
		t.Fatalf("expected 403 for staff creating enterprise rule, got %d", code)
	}

	// 5. Staff calling admin-only update_enterprise_channel is DENIED
	code, out = doJSON("POST", "/api/internal/tool-approval/evaluate", staffID, map[string]any{
		"userId": staffID, "toolName": "update_enterprise_channel", "isMainBot": true, "isDelegated": false,
	})
	if code != 200 || out["decision"] != "deny" {
		t.Fatalf("expected deny for staff calling admin tool, got %d %+v", code, out)
	}

	// 6. Admin calling update_enterprise_channel -> hard_boundary ask
	code, out = doJSON("POST", "/api/internal/tool-approval/evaluate", adminID, map[string]any{
		"userId": adminID, "toolName": "update_enterprise_channel", "isMainBot": true, "isDelegated": false,
	})
	if code != 200 || out["decision"] != "ask" || out["hardBoundary"] != true {
		t.Fatalf("expected ask for admin calling update_enterprise_channel, got %d %+v", code, out)
	}

	// 7. Non-main-bot may create a bot; delegated subsession still DENIED
	code, out = doJSON("POST", "/api/internal/tool-approval/evaluate", staffID, map[string]any{
		"userId": staffID, "toolName": "create_bot", "isMainBot": false, "isDelegated": false,
	})
	if code != 200 || out["decision"] == "deny" {
		t.Fatalf("expected non-main-bot create_bot to pass the main-bot guard, got %d %+v", code, out)
	}
	code, out = doJSON("POST", "/api/internal/tool-approval/evaluate", staffID, map[string]any{
		"userId": staffID, "toolName": "create_bot", "isMainBot": true, "isDelegated": true,
	})
	if code != 200 || out["decision"] != "deny" {
		t.Fatalf("expected deny for delegated subsession, got %d %+v", code, out)
	}

	// 8. Admin creates enterprise "ask" rule for create_bot -> overrides staff's run_all!
	code, _ = doJSON("POST", "/api/internal/tool-approval/rules", adminID, map[string]any{
		"scope": "enterprise", "effect": "ask", "rawText": "创建 Bot 先询问",
	})
	if code != 201 {
		t.Fatalf("admin create enterprise rule: %d", code)
	}
	code, out = doJSON("POST", "/api/internal/tool-approval/evaluate", staffID, map[string]any{
		"userId": staffID, "toolName": "create_bot", "isMainBot": true, "isDelegated": false,
	})
	if code != 200 || out["decision"] != "ask" || out["source"] != "enterprise_rule" {
		t.Fatalf("expected enterprise_rule ask overriding run_all, got %d %+v", code, out)
	}
}
