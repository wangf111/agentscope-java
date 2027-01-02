package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestWriteErrSanitizes500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/err-json", func(c *gin.Context) {
		writeErr(c, http.StatusInternalServerError, `ERROR: duplicate key value violates unique constraint "idx_automations_name" (SQLSTATE 23505)`)
	})
	r.GET("/err-text", func(c *gin.Context) {
		writeTextErr(c, http.StatusInternalServerError, `pq: relation "secret_table" does not exist`)
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/err-json", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	body := w.Body.String()
	if strings.Contains(body, "SQLSTATE") || strings.Contains(body, "idx_automations_name") {
		t.Fatalf("500 JSON response leaked raw SQL: %s", body)
	}
	if !strings.Contains(body, "服务内部异常") {
		t.Fatalf("expected sanitized Chinese message, got: %s", body)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/err-text", nil))
	if w2.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w2.Code)
	}
	if strings.Contains(w2.Body.String(), "secret_table") {
		t.Fatalf("500 text response leaked raw SQL: %s", w2.Body.String())
	}
}

func TestStaffCannotManageEnterpriseChannels(t *testing.T) {
	s := delegationTestServer(t)
	ctx := t.Context()

	staffID := "u_staff_ch_" + plazaNewID()[:8]
	adminID := "u_admin_ch_" + plazaNewID()[:8]
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1, $2, 'x', 'user', 1), ($3, $4, 'x', 'admin', 1)`,
		staffID, "staff_"+staffID, adminID, "admin_"+adminID)
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/channels", func(c *gin.Context) {
		c.Set("userId", c.GetHeader("X-Test-User"))
		c.Set("resourceOwner", "namespace:default:default")
		s.createChannel(c)
	})

	payload, _ := json.Marshal(map[string]any{
		"type": "dingtalk",
		"properties": map[string]any{
			"clientId":     "ding_test_key",
			"clientSecret": "ding_test_secret",
		},
	})

	req := httptest.NewRequest(http.MethodPost, "/api/channels", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", staffID)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for staff createChannel, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestPrivateBotVisibilityAndDelegationIsolation(t *testing.T) {
	s := delegationTestServer(t)
	ctx := t.Context()
	ensureDelegationRuntimeTables(t, s)
	if !s.pgTableExists(ctx, "rt.agents") {
		t.Fatal("rt.agents not present")
	}

	staff1 := "u_staff1_" + plazaNewID()[:6]
	staff2 := "u_staff2_" + plazaNewID()[:6]
	admin := "u_admin_" + plazaNewID()[:6]
	privBotID := uuid.New().String()
	pubBotID := uuid.New().String()

	_, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status, labels)
		VALUES ($1, 'default', 'default', $2, 'Staff1 Private Bot', 'private', 'active', $3::jsonb),
		       ($4, 'default', 'default', $5, 'Public Bot', 'public', 'active', '{}'::jsonb)`,
		privBotID, "priv-"+privBotID[:8], `{"plaza.visibility":"private","plaza.owner_id":"`+staff1+`"}`,
		pubBotID, "pub-"+pubBotID[:8])
	if err != nil {
		t.Fatalf("seed rt.agents: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.agents WHERE id::text IN ($1, $2)`, privBotID, pubBotID)
	})

	hasBot := func(bots []availableBot, id string) bool {
		for _, b := range bots {
			if b.BotID == id {
				return true
			}
		}
		return false
	}

	grantTestNamespaceDiscovery(t, s, staff1, staff2, admin)
	b1, err := s.listVisibleBotsForUser(ctx, staff1, "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasBot(b1, privBotID) || hasBot(b1, pubBotID) {
		t.Fatalf("owner staff1 should see own private bot and not unowned public bot, got %+v", b1)
	}

	b2, err := s.listVisibleBotsForUser(ctx, staff2, "")
	if err != nil {
		t.Fatal(err)
	}
	if hasBot(b2, privBotID) {
		t.Fatalf("staff2 must NOT see staff1 private bot")
	}
	if hasBot(b2, pubBotID) {
		t.Fatalf("staff2 must NOT see unowned public bot")
	}

	bAdmin, err := s.listVisibleBotsForUser(ctx, admin, "")
	if err != nil {
		t.Fatal(err)
	}
	if hasBot(bAdmin, privBotID) {
		t.Fatalf("other user (even admin) must NOT see staff1 personal private bot in delegation list")
	}
}
