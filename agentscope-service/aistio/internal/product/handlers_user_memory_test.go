package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestUserMemory_OwnerIsolation_SecretBlock_Suggestions_And_BotOverview(t *testing.T) {
	db, _ := openTestBriefingDB(t)
	ctx := t.Context()

	adminID := shortID("u-umem-adm-")
	aliceID := shortID("u-umem-alice-")
	bobID := shortID("u-umem-bob-")
	botID := shortID("bot-umem-")

	for _, row := range [][2]string{
		{adminID, "admin"},
		{aliceID, "member"},
		{bobID, "member"},
	} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0) ON CONFLICT DO NOTHING", row[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.enterprise_user_roles(user_id,role) VALUES($1,$2) ON CONFLICT DO NOTHING", row[0], row[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.agents (owner_id, agent_id, name, created_at, updated_at)
		VALUES ($1, $2, '科研助理Bot', 1000, 1000)
		ON CONFLICT DO NOTHING
	`, adminID, botID); err != nil {
		t.Fatal(err)
	}

	cfg := DefaultConfig()
	cfg.InternalToken = "umem-test-internal-tok"
	s := &Server{
		db:  db,
		cfg: cfg,
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	p := r.Group("/api/internal/plaza")
	s.registerPlazaMemory(p)
	s.registerUserMemoryRoutes(p)

	doReq := func(method, path, realActor string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "/api/internal/plaza"+path, reader)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Builder-Internal-Token", cfg.InternalToken)
		if realActor != "" {
			req.Header.Set("X-Builder-Real-Actor", realActor)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Missing X-Builder-Real-Actor -> 401
	if w := doReq(http.MethodGet, "/user-memory/"+aliceID, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without X-Builder-Real-Actor, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Default new user profile: global_enabled=true, auto_memory_mode=auto, reply_style=concise
	w := doReq(http.MethodGet, "/user-memory/"+aliceID, aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for alice bundle, got %d: %s", w.Code, w.Body.String())
	}
	var bundle struct {
		Profile                UserMemoryProfileDTO      `json:"profile"`
		Projects               []UserProjectContextDTO   `json:"projects"`
		Suggestions            []UserMemorySuggestionDTO `json:"suggestions"`
		PendingSuggestionCount int                       `json:"pending_suggestion_count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	if !bundle.Profile.GlobalEnabled || bundle.Profile.AutoMemoryMode != "auto" || bundle.Profile.ReplyStyle != "concise" {
		t.Fatalf("unexpected default profile: %+v", bundle.Profile)
	}

	// 3. Profile update + secret blocking
	w = doReq(http.MethodPut, "/user-memory/"+aliceID+"/profile", aliceID, map[string]any{
		"role_title":       "生物信息研发负责人",
		"reply_style":      "concise",
		"auto_memory_mode": "confirm",
		"custom_rules":     "回复先给三点结论，时间统一用北京时间",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 updating profile, got %d: %s", w.Code, w.Body.String())
	}
	for _, secret := range []string{
		"我的 key 是 sk-1234567890abcdefghij",
		"token: ghp_1234567890abcdefghijklmno",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk1234567890",
		"dingtalk SEC0123456789abcdef0123456789abcdef01234567",
		"access_token=super_secret_token_999",
	} {
		w = doReq(http.MethodPut, "/user-memory/"+aliceID+"/profile", aliceID, map[string]any{
			"custom_rules": secret,
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 blocking secret %q, got %d: %s", secret, w.Code, w.Body.String())
		}
	}

	// 4. Create project + secret block
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/projects", aliceID, map[string]any{
		"name":    "智能体 Harness 平台",
		"summary": "基于 AgentScope-Java 建设企业内网 Bot 广场与多端协同",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating project, got %d: %s", w.Code, w.Body.String())
	}
	var projResp struct {
		Project UserProjectContextDTO `json:"project"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &projResp); err != nil {
		t.Fatal(err)
	}
	aliceProjID := projResp.Project.ID
	if aliceProjID == "" || !projResp.Project.Enabled {
		t.Fatalf("unexpected created project: %+v", projResp.Project)
	}

	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/projects", aliceID, map[string]any{
		"name":    "泄露测试",
		"summary": "api_key=abcdef1234567890",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 blocking secret in project, got %d", w.Code)
	}

	// 5. Strict owner isolation: admin and bob both get 403 on alice's endpoints and resource IDs
	for _, intruder := range []string{adminID, bobID} {
		if w := doReq(http.MethodGet, "/user-memory/"+aliceID, intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s reading alice bundle, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodPut, "/user-memory/"+aliceID+"/profile", intruder, map[string]any{"role_title": "hacked"}); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s updating alice profile, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodGet, "/user-memory/"+aliceID+"/bot-memories", intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s reading alice bot-memories, got %d", intruder, w.Code)
		}
		// Even when path userId matches intruder, accessing alice's project ID must return 403
		if w := doReq(http.MethodPatch, "/user-memory/"+intruder+"/projects/"+aliceProjID, intruder, map[string]any{"name": "stolen"}); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s patching alice project ID, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodDelete, "/user-memory/"+intruder+"/projects/"+aliceProjID, intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s deleting alice project ID, got %d", intruder, w.Code)
		}
	}

	// Non-existent project ID -> 404
	if w := doReq(http.MethodPatch, "/user-memory/"+aliceID+"/projects/uprj_missing", aliceID, map[string]any{"name": "x"}); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent project, got %d", w.Code)
	}
	if w := doReq(http.MethodDelete, "/user-memory/"+aliceID+"/projects/uprj_missing", aliceID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for deleting nonexistent project, got %d", w.Code)
	}

	// 6. Suggestions: create (profile, project, bot_private, dismissTarget), dedup, cross-user 403, 404, accept & dismiss
	createSug := func(payload map[string]any) UserMemorySuggestionDTO {
		w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions", aliceID, payload)
		if w.Code != http.StatusCreated && w.Code != http.StatusOK {
			t.Fatalf("expected 201/200 creating suggestion, got %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			Suggestion UserMemorySuggestionDTO `json:"suggestion"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Suggestion
	}

	sugProfile := createSug(map[string]any{
		"scope":   "profile",
		"title":   "回复偏好",
		"content": "表格优先展示核心指标",
	})
	// Duplicate returns 200 with same ID
	wDup := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions", aliceID, map[string]any{
		"scope":   "profile",
		"title":   "回复偏好",
		"content": "表格优先展示核心指标",
	})
	if wDup.Code != http.StatusOK {
		t.Fatalf("expected 200 on duplicate suggestion, got %d", wDup.Code)
	}

	sugProject := createSug(map[string]any{
		"scope":   "project",
		"title":   "基因测序质控升级",
		"content": "Q1 完成自动化质控流水线改造",
	})
	sugBot := createSug(map[string]any{
		"scope":       "bot_private",
		"agent_id":    botID,
		"target_path": "lab-notes.md",
		"title":       "实验记录习惯",
		"content":     "周报固定按周一至周五汇总",
	})
	sugDismiss := createSug(map[string]any{
		"scope":   "profile",
		"title":   "忽略项",
		"content": "临时测试建议",
	})

	// Admin cannot accept/dismiss alice's suggestion -> 403
	if w := doReq(http.MethodPost, "/user-memory/"+adminID+"/suggestions/"+sugProfile.ID+"/accept", adminID, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for admin accepting alice suggestion, got %d", w.Code)
	}
	if w := doReq(http.MethodPost, "/user-memory/"+adminID+"/suggestions/"+sugDismiss.ID+"/dismiss", adminID, nil); w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for admin dismissing alice suggestion, got %d", w.Code)
	}
	// Non-existent suggestion -> 404
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/ums_missing/accept", aliceID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent suggestion, got %d", w.Code)
	}

	// Accept all 3 scopes
	for _, id := range []string{sugProfile.ID, sugProject.ID, sugBot.ID} {
		if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/"+id+"/accept", aliceID, nil); w.Code != http.StatusOK {
			t.Fatalf("expected 200 accepting suggestion %s, got %d: %s", id, w.Code, w.Body.String())
		}
	}
	// Re-accepting -> 409
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/"+sugProfile.ID+"/accept", aliceID, nil); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 re-accepting suggestion, got %d", w.Code)
	}
	// Dismiss
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/"+sugDismiss.ID+"/dismiss", aliceID, nil); w.Code != http.StatusOK {
		t.Fatalf("expected 200 dismissing suggestion, got %d: %s", w.Code, w.Body.String())
	}

	// Verify profile custom_rules + projects updated
	w = doReq(http.MethodGet, "/user-memory/"+aliceID, aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 reloading bundle, got %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(bundle.Profile.CustomRules, "表格优先展示核心指标") {
		t.Fatalf("expected accepted profile suggestion in custom_rules, got %q", bundle.Profile.CustomRules)
	}
	if len(bundle.Projects) != 2 {
		t.Fatalf("expected 2 projects after accepting project suggestion, got %d", len(bundle.Projects))
	}
	if bundle.PendingSuggestionCount != 0 {
		t.Fatalf("expected 0 pending suggestions, got %d", bundle.PendingSuggestionCount)
	}

	// 7. Bot memory overview reflects native cp.memory_stores + cp.memories
	w = doReq(http.MethodGet, "/user-memory/"+aliceID+"/bot-memories", aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for bot-memories, got %d: %s", w.Code, w.Body.String())
	}
	var botMemResp struct {
		UserID string                     `json:"user_id"`
		Bots   []UserBotMemoryOverviewDTO `json:"bots"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &botMemResp); err != nil {
		t.Fatal(err)
	}
	if len(botMemResp.Bots) != 1 || botMemResp.Bots[0].AgentID != botID || botMemResp.Bots[0].BotName != "科研助理Bot" || len(botMemResp.Bots[0].Items) != 1 {
		t.Fatalf("unexpected bot-memories overview: %+v", botMemResp.Bots)
	}

	// Admin's own bot-memories overview must be empty (isolated from alice)
	w = doReq(http.MethodGet, "/user-memory/"+adminID+"/bot-memories", adminID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin own bot-memories, got %d", w.Code)
	}
	var adminBotMem struct {
		Bots []UserBotMemoryOverviewDTO `json:"bots"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &adminBotMem); err != nil {
		t.Fatal(err)
	}
	if len(adminBotMem.Bots) != 0 {
		t.Fatalf("expected 0 bot memories for admin, got %d", len(adminBotMem.Bots))
	}
}
