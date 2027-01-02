package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// mockAgentControl 模拟控制面 /api/v1/agents 创建接口，但把 Bot 真实写入隔离 PG 的 rt.agents，
// 使后续名称解析与归属校验走真实数据库。
type mockAgentControl struct {
	srv *Server
	mu  sync.Mutex
}

func (m *mockAgentControl) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			id := uuid.NewString()
			labels, _ := json.Marshal(body["labels"])
			_, err := m.srv.db.Pool.Exec(r.Context(), `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, owner_type, owner_ref, status, labels)
				VALUES ($1::uuid, 'default', 'default', $2, $3, $4, 'user', 'namespace:default:default', 'active', $5::jsonb)`,
				id, "bot-"+id[:8], fmtSprint(body["displayName"]), fmtSprint(body["description"]), string(labels))
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"agent": map[string]any{"id": id}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
}

func fmtSprint(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

func oneSentenceSeedUser(t *testing.T, srv *Server, uid string) {
	t.Helper()
	if _, err := srv.db.Pool.Exec(context.Background(), `INSERT INTO cp.users(user_id,username,password_hash,created_at) VALUES($1,$1,'unused',0) ON CONFLICT DO NOTHING`, uid); err != nil {
		t.Fatalf("seed user %s: %v", uid, err)
	}
}

func oneSentenceSeedSession(t *testing.T, srv *Server, sessionID, userID, agentID string) {
	t.Helper()
	_, err := srv.db.Pool.Exec(context.Background(), `INSERT INTO cp.sessions (session_id, owner_id, agent_id, environment_id, status, created_at, updated_at)
		VALUES ($1,$2,$3,'env', 'idle', 0, 0) ON CONFLICT (session_id) DO NOTHING`, sessionID, userID, agentID)
	if err != nil {
		t.Fatalf("seed session: %v", err)
	}
}

func oneSentencePost(t *testing.T, r http.Handler, path string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(body)
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestOneSentenceCreateBotToolsPG(t *testing.T) {
	srv, r := openIsolatedLibraryServer(t)
	mock := &mockAgentControl{srv: srv}
	control := httptest.NewServer(mock.handler())
	t.Cleanup(control.Close)
	t.Setenv("BUILDER_CONTROL_URL", control.URL)
	gin.SetMode(gin.TestMode)

	const userA, userB = "user-onesent-a", "user-onesent-b"
	oneSentenceSeedUser(t, srv, userA)
	oneSentenceSeedUser(t, srv, userB)
	ctx := context.Background()

	// 主 Bot（A 的个人主 Bot）与会话
	mainA := uuid.NewString()
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, owner_type, owner_ref, status, labels)
		VALUES ($1::uuid,'default','default',$2,'主 Bot','user','namespace:default:default','active',$3::jsonb)`, mainA, "main-"+mainA[:8], `{"plaza.visibility":"private","plaza.owner_id":"`+userA+`"}`); err != nil {
		t.Fatalf("seed main bot: %v", err)
	}
	if err := srv.plazaKVPut(ctx, "user_primary_bot", userA, gin.H{"primary_bot_id": mainA, "owner_id": userA}); err != nil {
		t.Fatal(err)
	}
	oneSentenceSeedSession(t, srv, "sess-main-a", userA, mainA)

	exec := func(session, tool string, args map[string]any) (int, map[string]any) {
		return oneSentencePost(t, r, "/api/internal/plaza/main-bot-tools/execute", map[string]any{"sessionId": session, "toolName": tool, "args": args})
	}

	// 1. create_bot
	code, created := oneSentencePost(t, r, "/api/internal/plaza/bot-management/create-bot", map[string]any{"sessionId": "sess-main-a", "name": "周报助手", "description": "整理周报", "systemPrompt": "你是周报助手，负责整理每周工作进展。"})
	if code != 200 {
		t.Fatalf("create_bot status %d body %#v", code, created)
	}
	bot, _ := created["bot"].(map[string]any)
	newID := fmtSprint(bot["id"])
	if newID == "" {
		t.Fatalf("create_bot missing id: %#v", created)
	}

	// 2. update_bot_rules by name and by id
	code, res := exec("sess-main-a", "update_bot_rules", map[string]any{"bot": "周报助手", "rules": "用条目式输出，先给结论"})
	if code != 200 || fmtSprint(res["agent_id"]) != newID {
		t.Fatalf("update_bot_rules by name: %d %#v", code, res)
	}
	code, res = exec("sess-main-a", "update_bot_rules", map[string]any{"bot": newID, "rules": "用条目式输出，先给结论，语气简洁"})
	if code != 200 || fmtSprint(res["agent_id"]) != newID {
		t.Fatalf("update_bot_rules by id: %d %#v", code, res)
	}
	var rules string
	if err := srv.db.Pool.QueryRow(ctx, `SELECT rules FROM cp.plaza_user_bot_prefs WHERE user_id=$1 AND agent_id=$2`, userA, newID).Scan(&rules); err != nil || rules != "用条目式输出，先给结论，语气简洁" {
		t.Fatalf("rules not stored on new bot: %q err=%v", rules, err)
	}
	var wrongKey int
	_ = srv.db.Pool.QueryRow(ctx, `SELECT count(*) FROM cp.plaza_user_bot_prefs WHERE agent_id='周报助手'`).Scan(&wrongKey)
	if wrongKey != 0 {
		t.Fatalf("rules written under bot name instead of id")
	}

	// 3. add_bot_preference
	code, res = exec("sess-main-a", "add_bot_preference", map[string]any{"bot": "周报助手", "content": "不要使用表情符号"})
	if code != 200 {
		t.Fatalf("add_bot_preference: %d %#v", code, res)
	}
	var prefs string
	if err := srv.db.Pool.QueryRow(ctx, `SELECT preferences_json::text FROM cp.plaza_user_bot_prefs WHERE user_id=$1 AND agent_id=$2`, userA, newID).Scan(&prefs); err != nil || !strings.Contains(prefs, "不要使用表情符号") {
		t.Fatalf("preference not stored: %q err=%v", prefs, err)
	}

	// 4. add_bot_reference_link
	code, res = exec("sess-main-a", "add_bot_reference_link", map[string]any{"bot": newID, "title": "周报模板", "url": "https://example.com/weekly"})
	if code != 200 {
		t.Fatalf("add_bot_reference_link: %d %#v", code, res)
	}
	refs := srv.loadReferences(ctx, userA, newID)
	if len(refs.Links) != 1 || refs.Links[0].URL != "https://example.com/weekly" {
		t.Fatalf("reference link not stored: %#v", refs)
	}
	code, res = exec("sess-main-a", "add_bot_reference_link", map[string]any{"bot": newID, "url": "javascript:alert(1)"})
	if code != 400 {
		t.Fatalf("unsafe reference url should be rejected: %d %#v", code, res)
	}

	// 5. connectors
	tplID := "tpl-onesent"
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO cp.connector_templates (template_id, name, transport, url_template, published, created_by, created_at, updated_at)
		VALUES ($1, '示例连接器', 'http', 'https://example.com/mcp', TRUE, 'admin', 0, 0)`, tplID); err != nil {
		t.Fatalf("seed template: %v", err)
	}
	connID := "gconn-onesent"
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO cp.global_connectors (connector_id, scope, owner_id, template_id, server_name, display_name, enabled, created_by, created_at, updated_at)
		VALUES ($1, 'org', 'org', $2, 'demo', '示例连接器', TRUE, 'admin', 0, 0)`, connID, tplID); err != nil {
		t.Fatalf("seed global connector: %v", err)
	}
	code, res = exec("sess-main-a", "list_global_connectors", map[string]any{"scope": "all"})
	if code != 200 || !strings.Contains(toJSON(res), connID) {
		t.Fatalf("list_global_connectors: %d %#v", code, res)
	}
	code, res = exec("sess-main-a", "set_bot_connector_allowlist", map[string]any{"bot": "周报助手", "connectors": "示例连接器"})
	if code != 200 {
		t.Fatalf("set_bot_connector_allowlist: %d %#v", code, res)
	}
	var mode, allowed, policyOwner string
	if err := srv.db.Pool.QueryRow(ctx, `SELECT owner_id, mode, allowed_connector_ids_json FROM cp.bot_connector_policies WHERE agent_id=$1`, newID).Scan(&policyOwner, &mode, &allowed); err != nil || mode != "allowlist" || !strings.Contains(allowed, connID) {
		t.Fatalf("policy not stored: owner=%s mode=%s allowed=%s err=%v", policyOwner, mode, allowed, err)
	}
	if policyOwner != "namespace:default:default" {
		t.Fatalf("policy owner should match runtime resource owner, got %q", policyOwner)
	}
	code, res = exec("sess-main-a", "set_bot_connector_allowlist", map[string]any{"bot": newID, "connectors": "不存在的连接器"})
	if code != 404 {
		t.Fatalf("unknown connector should 404: %d %#v", code, res)
	}
	code, res = exec("sess-main-a", "add_bot_connector_binding", map[string]any{"bot": "周报助手", "template": tplID})
	if code != 200 {
		t.Fatalf("add_bot_connector_binding: %d %#v", code, res)
	}
	code, res = exec("sess-main-a", "list_bot_connectors", map[string]any{"bot": newID})
	if code != 200 || !strings.Contains(toJSON(res), tplID) {
		t.Fatalf("list_bot_connectors: %d %#v", code, res)
	}

	// 6. permission denial: B's private bot, and unowned public/system bot
	otherBot := uuid.NewString()
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, owner_type, owner_ref, status, labels)
		VALUES ($1::uuid,'default','default',$2,'别人的助手','user','namespace:default:default','active',$3::jsonb)`, otherBot, "other-"+otherBot[:8], `{"plaza.visibility":"private","plaza.owner_id":"`+userB+`"}`); err != nil {
		t.Fatal(err)
	}
	publicBot := uuid.NewString()
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, owner_type, owner_ref, status, labels)
		VALUES ($1::uuid,'default','default',$2,'公共助手','namespace','namespace:default:default','active','{}'::jsonb)`, publicBot, "pub-"+publicBot[:8]); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{otherBot, "别人的助手", publicBot, "公共助手"} {
		for _, tool := range []string{"update_bot_rules", "add_bot_preference", "add_bot_reference_link", "set_bot_connector_allowlist", "add_bot_connector_binding", "reset_bot_connector_policy"} {
			code, res = exec("sess-main-a", tool, map[string]any{"bot": target, "rules": "x", "content": "x", "url": "https://example.com/x", "connectors": connID, "template": tplID})
			if code != 403 {
				t.Fatalf("%s on %s should be 403, got %d %#v", tool, target, code, res)
			}
		}
	}
	var leaked int
	_ = srv.db.Pool.QueryRow(ctx, `SELECT count(*) FROM cp.plaza_user_bot_prefs WHERE agent_id IN ($1,$2)`, otherBot, publicBot).Scan(&leaked)
	if leaked != 0 {
		t.Fatalf("denied writes must not persist, got %d rows", leaked)
	}
	if got := srv.loadReferences(ctx, userA, otherBot); len(got.Links) != 0 {
		t.Fatalf("denied reference write persisted: %#v", got)
	}

	// 7. non-main owned bot session cannot configure another bot
	oneSentenceSeedSession(t, srv, "sess-new-a", userA, newID)
	if err := srv.plazaKVPut(ctx, "private_bot_meta", newID, gin.H{"visibility": "private", "owner_id": userA}); err != nil {
		t.Fatal(err)
	}
	code, res = exec("sess-new-a", "update_bot_rules", map[string]any{"bot": mainA, "rules": "y"})
	if code != 403 {
		t.Fatalf("non-main session targeting another bot should be 403, got %d %#v", code, res)
	}
	code, res = exec("sess-new-a", "update_bot_rules", map[string]any{"rules": "本 Bot 规则"})
	if code != 200 {
		t.Fatalf("owner training own bot should succeed, got %d %#v", code, res)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
