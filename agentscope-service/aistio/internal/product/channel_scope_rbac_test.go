package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func channelScopeRouter(s *Server) *gin.Engine {
	if s.vaultKeyRing == nil && len(s.vaultKey) == 0 {
		s.vaultKeyRing = newVaultKeyRing("test-channel-rbac-vault-master-key", s.cfg.JWTSecret)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if u := c.GetHeader("X-Test-User"); u != "" {
			c.Set("userId", u)
		}
		if o := c.GetHeader("X-Test-Owner"); o != "" {
			SetResourceOwner(c, o)
		}
		c.Next()
	})
	s.registerChannels(r)
	return r
}

func channelScopeDo(t *testing.T, r http.Handler, method, path, user, owner string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", user)
	req.Header.Set("X-Test-Owner", owner)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func seedChannelScopeUsers(t *testing.T, s *Server) (staff, other, admin string) {
	t.Helper()
	ctx := t.Context()
	staff = "u_staff_scope_" + plazaNewID()[:8]
	other = "u_other_scope_" + plazaNewID()[:8]
	admin = "u_admin_scope_" + plazaNewID()[:8]
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,'x','user',1),($3,$4,'x','user',1),($5,$6,'x','admin',1)`,
		staff, "staff_"+staff, other, "other_"+other, admin, "admin_"+admin)
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.users WHERE user_id = ANY($1)`, []string{staff, other, admin})
	})
	return staff, other, admin
}

func dingPayload(id string) map[string]any {
	return map[string]any{
		"channelId": id,
		"type":      "dingtalk",
		"properties": map[string]any{
			"appKey":    "scope-key",
			"appSecret": "scope-secret",
		},
	}
}

func TestChannelScopeStaffEnterpriseForbidden(t *testing.T) {
	s := delegationTestServer(t)
	staff, _, _ := seedChannelScopeUsers(t, s)
	r := channelScopeRouter(s)
	ent := "namespace:default:default"
	id := "ch-ent-staff-" + plazaNewID()[:8]
	w := channelScopeDo(t, r, http.MethodPost, "/api/channels", staff, ent, dingPayload(id))
	if w.Code != http.StatusForbidden {
		t.Fatalf("staff create enterprise channel: %d %s", w.Code, w.Body.String())
	}
	_, err := s.db.Pool.Exec(t.Context(), `INSERT INTO channels(channel_id,owner_id,type,disabled,properties_json,created_at,updated_at) VALUES($1,$2,'dingtalk',false,'{}',0,0)`, id, ent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.db.Pool.Exec(t.Context(), `DELETE FROM channels WHERE channel_id=$1`, id) })
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/api/channels/" + id, map[string]any{"disabled": true}},
		{http.MethodPost, "/api/channels/" + id + "/disable", nil},
		{http.MethodDelete, "/api/channels/" + id, nil},
	} {
		w = channelScopeDo(t, r, tc.method, tc.path, staff, ent, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("staff %s %s enterprise: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

func TestChannelScopeStaffPersonalAllowed(t *testing.T) {
	s := delegationTestServer(t)
	staff, _, _ := seedChannelScopeUsers(t, s)
	r := channelScopeRouter(s)
	id := "ch-personal-" + plazaNewID()[:8]
	w := channelScopeDo(t, r, http.MethodPost, "/api/channels", staff, staff, dingPayload(id))
	if w.Code != http.StatusOK {
		t.Fatalf("staff create personal channel: %d %s", w.Code, w.Body.String())
	}
	t.Cleanup(func() { _, _ = s.db.Pool.Exec(t.Context(), `DELETE FROM channels WHERE channel_id=$1`, id) })
	w = channelScopeDo(t, r, http.MethodPut, "/api/channels/"+id, staff, staff, map[string]any{"disabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("staff update personal channel: %d %s", w.Code, w.Body.String())
	}
	w = channelScopeDo(t, r, http.MethodPost, "/api/channels/"+id+"/disable", staff, staff, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("staff disable personal channel: %d %s", w.Code, w.Body.String())
	}
	w = channelScopeDo(t, r, http.MethodDelete, "/api/channels/"+id, staff, staff, nil)
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("staff delete personal channel: %d %s", w.Code, w.Body.String())
	}
}

func TestChannelScopeAdminEnterpriseAllowed(t *testing.T) {
	s := delegationTestServer(t)
	_, _, admin := seedChannelScopeUsers(t, s)
	r := channelScopeRouter(s)
	ent := "namespace:default:default"
	id := "ch-ent-admin-" + plazaNewID()[:8]
	w := channelScopeDo(t, r, http.MethodPost, "/api/channels", admin, ent, dingPayload(id))
	if w.Code != http.StatusOK {
		t.Fatalf("admin create enterprise channel: %d %s", w.Code, w.Body.String())
	}
	t.Cleanup(func() { _, _ = s.db.Pool.Exec(t.Context(), `DELETE FROM channels WHERE channel_id=$1`, id) })
	w = channelScopeDo(t, r, http.MethodPut, "/api/channels/"+id, admin, ent, map[string]any{"disabled": true})
	if w.Code != http.StatusOK {
		t.Fatalf("admin update enterprise channel: %d %s", w.Code, w.Body.String())
	}
	w = channelScopeDo(t, r, http.MethodPost, "/api/channels/"+id+"/disable", admin, ent, nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("admin disable enterprise channel: %d %s", w.Code, w.Body.String())
	}
	w = channelScopeDo(t, r, http.MethodDelete, "/api/channels/"+id, admin, ent, nil)
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("admin delete enterprise channel: %d %s", w.Code, w.Body.String())
	}
}

func TestChannelScopeStaffCannotMutateOthersPersonalChannel(t *testing.T) {
	s := delegationTestServer(t)
	staff, other, _ := seedChannelScopeUsers(t, s)
	r := channelScopeRouter(s)
	id := "ch-other-personal-" + plazaNewID()[:8]
	w := channelScopeDo(t, r, http.MethodPost, "/api/channels", other, other, dingPayload(id))
	if w.Code != http.StatusOK {
		t.Fatalf("owner create personal channel: %d %s", w.Code, w.Body.String())
	}
	t.Cleanup(func() { _, _ = s.db.Pool.Exec(t.Context(), `DELETE FROM channels WHERE channel_id=$1`, id) })
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPut, "/api/channels/" + id, map[string]any{"disabled": true}},
		{http.MethodPost, "/api/channels/" + id + "/disable", nil},
		{http.MethodDelete, "/api/channels/" + id, nil},
	} {
		w = channelScopeDo(t, r, tc.method, tc.path, staff, staff, tc.body)
		if w.Code != http.StatusNotFound {
			t.Fatalf("staff %s other's personal channel: %d %s", tc.method, w.Code, w.Body.String())
		}
	}
}
