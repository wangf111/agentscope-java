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

	// 2. Default bundle: global_enabled=true, auto_memory_mode=auto, facts=[]
	w := doReq(http.MethodGet, "/user-memory/"+aliceID, aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for alice bundle, got %d: %s", w.Code, w.Body.String())
	}
	var bundle struct {
		Profile                 UserMemoryProfileDTO      `json:"profile"`
		Facts                   []UserMemoryFactDTO       `json:"facts"`
		Projects                []UserProjectContextDTO   `json:"projects"`
		Suggestions             []UserMemorySuggestionDTO `json:"suggestions"`
		PendingSuggestionsCount int                       `json:"pending_suggestions_count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	if !bundle.Profile.GlobalEnabled || bundle.Profile.AutoMemoryMode != "auto" || len(bundle.Facts) != 0 {
		t.Fatalf("unexpected default bundle: %+v", bundle)
	}

	// 3. Sensitive secrets + China mobile phone + bank card blocked with 400
	for _, bad := range []string{
		"我的 key 是 sk-1234567890abcdefghij",
		"token: ghp_1234567890abcdefghijklmno",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk1234567890",
		"dingtalk SEC0123456789abcdef0123456789abcdef01234567",
		"access_token=super_secret_token_999",
		"我的手机号是 13812345678 请记住",
		"银行卡号 6222 0202 0001 2345",
		"卡号 4111111111111111",
	} {
		w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts", aliceID, map[string]any{
			"category": "profile",
			"fact":     bad,
		})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 blocking sensitive content %q, got %d: %s", bad, w.Code, w.Body.String())
		}
	}

	// Normal project year/code should NOT be falsely blocked
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts", aliceID, map[string]any{
		"category":   "behavior",
		"fact":       "汇报先用 Markdown 表格对比再给三点结论（2026 规范）",
		"source":     "auto",
		"session_id": "sess-1",
		"agent_id":   botID,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating fact, got %d: %s", w.Code, w.Body.String())
	}
	var createdFact struct {
		Fact UserMemoryFactDTO `json:"fact"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createdFact); err != nil {
		t.Fatal(err)
	}
	fact1ID := createdFact.Fact.ID
	if fact1ID == "" || createdFact.Fact.LastAction != "created" {
		t.Fatalf("unexpected created fact: %+v", createdFact.Fact)
	}

	// 4. Replace fact via replaces_id -> saves previous_fact & sets last_action=updated
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts", aliceID, map[string]any{
		"category":    "behavior",
		"fact":        "以后不要用表格，直接用三点短句结论",
		"source":      "auto",
		"replaces_id": fact1ID,
		"session_id":  "sess-1",
		"agent_id":    botID,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 replacing fact, got %d: %s", w.Code, w.Body.String())
	}
	var replacedFact struct {
		Fact   UserMemoryFactDTO `json:"fact"`
		Action string            `json:"action"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &replacedFact); err != nil {
		t.Fatal(err)
	}
	if replacedFact.Action != "updated" || !strings.Contains(replacedFact.Fact.PreviousFact, "Markdown 表格") {
		t.Fatalf("expected updated fact with previous_fact preserved: %+v", replacedFact)
	}

	// 5. Recent notices returns the auto updated fact for sess-1
	w = doReq(http.MethodGet, "/user-memory/"+aliceID+"/recent-notices?session_id=sess-1&agent_id="+botID, aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for recent-notices, got %d: %s", w.Code, w.Body.String())
	}
	var notices struct {
		Facts []UserMemoryFactDTO `json:"facts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &notices); err != nil {
		t.Fatal(err)
	}
	if len(notices.Facts) != 1 || notices.Facts[0].ID != fact1ID {
		t.Fatalf("expected 1 recent notice for fact1, got %+v", notices.Facts)
	}

	// 6. Strict owner isolation on facts & notices: admin & bob get 403; nonexistent gets 404
	for _, intruder := range []string{adminID, bobID} {
		if w := doReq(http.MethodGet, "/user-memory/"+aliceID+"/facts", intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s listing alice facts, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodPatch, "/user-memory/"+intruder+"/facts/"+fact1ID, intruder, map[string]any{"fact": "tampered"}); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s patching alice fact ID, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodDelete, "/user-memory/"+intruder+"/facts/"+fact1ID, intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s deleting alice fact ID, got %d", intruder, w.Code)
		}
		if w := doReq(http.MethodPost, "/user-memory/"+intruder+"/facts/"+fact1ID+"/undo", intruder, nil); w.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s undoing alice fact ID, got %d", intruder, w.Code)
		}
	}
	if w := doReq(http.MethodPatch, "/user-memory/"+aliceID+"/facts/umf_missing", aliceID, map[string]any{"fact": "x"}); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent fact patch, got %d", w.Code)
	}
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts/umf_missing/undo", aliceID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent fact undo, got %d", w.Code)
	}

	// 7. Undo updated fact -> reverts to previous_fact
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts/"+fact1ID+"/undo", aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 undoing updated fact, got %d: %s", w.Code, w.Body.String())
	}
	var undoRevert struct {
		Undone bool              `json:"undone"`
		Action string            `json:"action"`
		Item   UserMemoryFactDTO `json:"item"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &undoRevert); err != nil {
		t.Fatal(err)
	}
	if !undoRevert.Undone || undoRevert.Action != "reverted" || !strings.Contains(undoRevert.Item.Fact, "Markdown 表格") {
		t.Fatalf("expected reverted fact, got %+v", undoRevert)
	}

	// 8. Undo a newly created fact -> deletes it
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts", aliceID, map[string]any{
		"category": "project",
		"fact":     "临时自动记住的项目事实",
		"source":   "auto",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating fact2, got %d", w.Code)
	}
	var f2 struct {
		Fact UserMemoryFactDTO `json:"fact"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &f2)
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/facts/"+f2.Fact.ID+"/undo", aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 undoing created fact, got %d: %s", w.Code, w.Body.String())
	}
	var undoDel struct {
		Undone    bool   `json:"undone"`
		Action    string `json:"action"`
		DeletedID string `json:"deleted_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &undoDel)
	if !undoDel.Undone || undoDel.Action != "deleted" || undoDel.DeletedID != f2.Fact.ID {
		t.Fatalf("expected deleted undo result, got %+v", undoDel)
	}

	// 9. Extract-LLM returns graceful used_llm=false when no model is configured
	w = doReq(http.MethodPost, "/user-memory/"+aliceID+"/extract-llm", aliceID, map[string]any{
		"agent_id":       botID,
		"user_text":      "我目前负责基因测序质控升级项目",
		"assistant_text": "好的，已了解。",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 graceful fallback from extract-llm, got %d: %s", w.Code, w.Body.String())
	}
	var llmRes struct {
		UsedLLM bool `json:"used_llm"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &llmRes)
	if llmRes.UsedLLM {
		t.Fatalf("expected used_llm=false without configured platform model")
	}

	// 10. Suggestions accept writes profile/behavior/project directly into cp.user_memory_facts & bot_private into cp.memories
	createSug := func(payload map[string]any) UserMemorySuggestionDTO {
		w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions", aliceID, payload)
		if w.Code != http.StatusCreated && w.Code != http.StatusOK {
			t.Fatalf("expected 201/200 creating suggestion, got %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			Suggestion UserMemorySuggestionDTO `json:"suggestion"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Suggestion
	}
	sugBehavior := createSug(map[string]any{
		"scope":   "behavior",
		"title":   "回复习惯",
		"content": "所有时间统一按北京时间展示",
	})
	sugBot := createSug(map[string]any{
		"scope":       "bot_private",
		"agent_id":    botID,
		"target_path": "lab-notes.md",
		"title":       "实验记录习惯",
		"content":     "周报固定按周一至周五汇总",
	})
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/"+sugBehavior.ID+"/accept", aliceID, nil); w.Code != http.StatusOK {
		t.Fatalf("expected 200 accepting behavior suggestion, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq(http.MethodPost, "/user-memory/"+aliceID+"/suggestions/"+sugBot.ID+"/accept", aliceID, nil); w.Code != http.StatusOK {
		t.Fatalf("expected 200 accepting bot suggestion, got %d: %s", w.Code, w.Body.String())
	}

	// Verify behavior suggestion landed in cp.user_memory_facts and bot_private landed in bot-memories
	w = doReq(http.MethodGet, "/user-memory/"+aliceID+"/facts?category=behavior&q=北京时间", aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 filtering facts, got %d", w.Code)
	}
	var filtered struct {
		Facts []UserMemoryFactDTO `json:"facts"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &filtered)
	if len(filtered.Facts) != 1 || !strings.Contains(filtered.Facts[0].Fact, "北京时间") {
		t.Fatalf("expected accepted behavior suggestion in facts, got %+v", filtered.Facts)
	}

	w = doReq(http.MethodGet, "/user-memory/"+aliceID+"/bot-memories", aliceID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for bot-memories, got %d", w.Code)
	}
	var botMemResp struct {
		Bots []UserBotMemoryOverviewDTO `json:"bots"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &botMemResp)
	if len(botMemResp.Bots) != 1 || botMemResp.Bots[0].BotName != "科研助理Bot" {
		t.Fatalf("unexpected bot-memories overview: %+v", botMemResp.Bots)
	}
}
