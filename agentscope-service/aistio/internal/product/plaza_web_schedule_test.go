package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
)

type mockAutomationServer struct {
	mu          sync.Mutex
	automations map[string]map[string]any
	runs        map[string][]map[string]any
	lastTrigger struct {
		idemKey string
		test    string
	}
	srv *httptest.Server
}

func newMockAutomationServer(t *testing.T, botNames map[string]string) *mockAutomationServer {
	t.Helper()
	m := &mockAutomationServer{
		automations: map[string]map[string]any{},
		runs:        map[string][]map[string]any{},
	}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path

		// GET /api/v1/agents
		if r.Method == http.MethodGet && p == "/api/v1/agents" {
			items := []map[string]any{}
			for id, name := range botNames {
				items = append(items, map[string]any{"id": id, "displayName": name, "status": "active"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}

		// POST /api/v1/automations/schedule-preview
		if r.Method == http.MethodPost && p == "/api/v1/automations/schedule-preview" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.TrimSpace(plazaMapString(body["schedule"])) == "bad" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid schedule"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"nextRuns": []string{"2027-01-03T01:00:00Z"}})
			return
		}

		// GET /api/v1/automations
		if r.Method == http.MethodGet && p == "/api/v1/automations" {
			items := []map[string]any{}
			for _, a := range m.automations {
				if plazaMapString(a["archivedAt"]) == "" {
					items = append(items, a)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}

		// POST /api/v1/automations
		if r.Method == http.MethodPost && p == "/api/v1/automations" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			execMap := plazaMap(body["execution"])
			if plazaMapString(execMap["runbook"]) == "" || plazaMapString(execMap["assigneeRef"]) == "" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "execution.runbook and assigneeRef required"})
				return
			}
			triggers, _ := body["triggers"].([]any)
			if len(triggers) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "triggers required"})
				return
			}
			id := uuid.NewString()
			caller := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer token-")
			if caller == "" {
				caller = "user-a"
			}
			row := map[string]any{
				"id":          id,
				"tenant":      body["tenant"],
				"namespace":   body["namespace"],
				"name":        body["name"],
				"description": body["description"],
				"enabled":     body["enabled"],
				"version":     float64(1),
				"execution":   execMap,
				"triggers":    triggers,
				"createdBy":   map[string]any{"type": "human", "ref": caller},
			}
			m.automations[id] = row
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"automation": row})
			return
		}

		// Routes with /api/v1/automations/:id...
		rest := strings.TrimPrefix(p, "/api/v1/automations/")
		parts := strings.Split(rest, "/")
		id := parts[0]
		row, ok := m.automations[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "not found"})
			return
		}

		if len(parts) == 1 {
			switch r.Method {
			case http.MethodGet:
				_ = json.NewEncoder(w).Encode(map[string]any{"automation": row})
				return
			case http.MethodPatch:
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				ev := plazaMapInt64(body["expectedVersion"])
				curV := plazaMapInt64(row["version"])
				if ev <= 0 || ev != curV {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "positive expectedVersion matching current version is required"})
					return
				}
				if body["name"] != nil {
					row["name"] = body["name"]
				}
				if body["description"] != nil {
					row["description"] = body["description"]
				}
				if body["enabled"] != nil {
					row["enabled"] = body["enabled"]
				}
				if body["execution"] != nil {
					row["execution"] = body["execution"]
				}
				if body["triggers"] != nil {
					row["triggers"] = body["triggers"]
				}
				row["version"] = float64(curV + 1)
				_ = json.NewEncoder(w).Encode(map[string]any{"automation": row})
				return
			case http.MethodDelete:
				ev := plazaMapInt64(r.URL.Query().Get("expectedVersion"))
				curV := plazaMapInt64(row["version"])
				if ev <= 0 || ev != curV {
					w.WriteHeader(http.StatusBadRequest)
					_ = json.NewEncoder(w).Encode(map[string]any{"error": "positive expectedVersion is required"})
					return
				}
				row["archivedAt"] = time.Now().UTC().Format(time.RFC3339)
				_ = json.NewEncoder(w).Encode(map[string]any{"automation": row})
				return
			}
		}

		if len(parts) == 2 && parts[1] == "trigger" && r.Method == http.MethodPost {
			idem := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if idem == "" {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "idempotency key is required"})
				return
			}
			m.lastTrigger.idemKey = idem
			m.lastTrigger.test = r.URL.Query().Get("test")
			run := map[string]any{
				"id":           uuid.NewString(),
				"automationId": id,
				"status":       "completed",
				"source":       "manual",
				"createdAt":    "2027-01-02T01:00:00Z",
				"startedAt":    "2027-01-02T01:00:01Z",
				"completedAt":  "2027-01-02T01:00:05Z",
				"output":       map[string]any{"summary": strings.Repeat("早报内容行。", 350) + "END_MARKER"},
			}
			m.runs[id] = append([]map[string]any{run}, m.runs[id]...)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"run": run})
			return
		}

		if len(parts) == 2 && parts[1] == "runs" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"items": m.runs[id]})
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func TestPlazaScheduleCRUDAndCreatorIsolation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	botA := uuid.NewString()
	mock := newMockAutomationServer(t, map[string]string{botA: "研发助手"})
	t.Setenv("BUILDER_CONTROL_URL", mock.srv.URL)

	srv := &Server{}
	router := gin.New()
	p := router.Group("/api/plaza")
	p.Use(func(c *gin.Context) {
		uid := c.GetHeader("X-Test-User")
		c.Set(ctxUserID, uid)
		c.Request.Header.Set("Authorization", "Bearer token-"+uid)
		c.Next()
	})
	p.GET("/schedules", srv.plazaPublicListSchedules)
	p.POST("/schedules", srv.plazaPublicCreateSchedule)
	p.GET("/schedules/:id", srv.plazaPublicGetSchedule)
	p.PATCH("/schedules/:id", srv.plazaPublicPatchSchedule)
	p.PUT("/schedules/:id", srv.plazaPublicPatchSchedule)
	p.DELETE("/schedules/:id", srv.plazaPublicDeleteSchedule)
	p.POST("/schedules/:id/trigger", srv.plazaPublicTriggerSchedule)
	p.GET("/schedules/:id/runs", srv.plazaPublicScheduleRuns)

	doReq := func(method, path, uid string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", uid)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// 1. User A creates a schedule (default enabled=true, prompt saved in execution.runbook)
	w := doReq(http.MethodPost, "/api/plaza/schedules", "user-a", map[string]any{
		"name":            "每日研发早报",
		"agent_id":        botA,
		"cron_expression": "0 9 * * 1-5",
		"timezone":        "Asia/Shanghai",
		"prompt":          "汇总今日重点与阻塞项",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create schedule failed: %d %s", w.Code, w.Body.String())
	}
	var created map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	schedID := plazaMapString(created["id"])
	if schedID == "" || created["enabled"] != true || plazaMapString(created["prompt"]) != "汇总今日重点与阻塞项" {
		t.Fatalf("unexpected created schedule: %+v", created)
	}

	// 2. User B lists schedules on same Bot -> MUST be empty (strict createdBy isolation)
	w = doReq(http.MethodGet, "/api/plaza/schedules?agent_id="+botA, "user-b", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list user-b: %d", w.Code)
	}
	var listB struct {
		Schedules []map[string]any `json:"schedules"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listB)
	if len(listB.Schedules) != 0 {
		t.Fatalf("user-b must not see user-a schedule, got %d", len(listB.Schedules))
	}

	// 3. User B cannot get, edit, pause, trigger, read runs, or delete User A's schedule
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/plaza/schedules/" + schedID, nil},
		{http.MethodPatch, "/api/plaza/schedules/" + schedID, map[string]any{"enabled": false}},
		{http.MethodPut, "/api/plaza/schedules/" + schedID, map[string]any{"name": "hijack"}},
		{http.MethodPost, "/api/plaza/schedules/" + schedID + "/trigger", map[string]any{"test": true}},
		{http.MethodGet, "/api/plaza/schedules/" + schedID + "/runs", nil},
		{http.MethodDelete, "/api/plaza/schedules/" + schedID, nil},
	} {
		resp := doReq(tc.method, tc.path, "user-b", tc.body)
		if resp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for user-b %s %s, got %d %s", tc.method, tc.path, resp.Code, resp.Body.String())
		}
	}

	// 4. User A edits name, cron, prompt via PUT (forwarding expectedVersion=1 -> 2)
	w = doReq(http.MethodPut, "/api/plaza/schedules/"+schedID, "user-a", map[string]any{
		"name":            "工作日早报",
		"cron_expression": "30 9 * * 1-5",
		"prompt":          "更新后的早报执行指令",
		"enabled":         false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("edit schedule failed: %d %s", w.Code, w.Body.String())
	}
	var updated map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &updated)
	if plazaMapString(updated["name"]) != "工作日早报" ||
		plazaMapString(updated["cron_expression"]) != "30 9 * * 1-5" ||
		plazaMapString(updated["prompt"]) != "更新后的早报执行指令" ||
		updated["enabled"] != false {
		t.Fatalf("unexpected updated schedule: %+v", updated)
	}

	// 5. User A manually triggers -> server-side Idempotency-Key generated, ?test=true forwarded
	w = doReq(http.MethodPost, "/api/plaza/schedules/"+schedID+"/trigger", "user-a", map[string]any{"test": true})
	if w.Code != http.StatusOK {
		t.Fatalf("trigger failed: %d %s", w.Code, w.Body.String())
	}
	if mock.lastTrigger.idemKey == "" || mock.lastTrigger.test != "true" {
		t.Fatalf("expected Idempotency-Key and test=true, got %+v", mock.lastTrigger)
	}

	// 6. User A lists runs -> consistent created_at + createdAt, full untruncated output (>1200 chars)
	w = doReq(http.MethodGet, "/api/plaza/schedules/"+schedID+"/runs", "user-a", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("runs failed: %d %s", w.Code, w.Body.String())
	}
	var runsResp struct {
		Runs []map[string]any `json:"runs"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &runsResp)
	if len(runsResp.Runs) != 1 {
		t.Fatalf("expected 1 run, got %d", len(runsResp.Runs))
	}
	run0 := runsResp.Runs[0]
	if plazaMapString(run0["created_at"]) == "" || plazaMapString(run0["createdAt"]) == "" {
		t.Fatalf("expected both created_at and createdAt: %+v", run0)
	}
	outStr := plazaMapString(run0["output"])
	if len(outStr) <= 1200 || !strings.HasSuffix(outStr, "END_MARKER") {
		t.Fatalf("expected full untruncated output (>1200 chars ending with END_MARKER), got len=%d", len(outStr))
	}

	// 7. User A deletes schedule (expectedVersion forwarded)
	w = doReq(http.MethodDelete, "/api/plaza/schedules/"+schedID, "user-a", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", w.Code, w.Body.String())
	}
}

func TestPlazaExecuteScheduleToolsAndPrivateBotScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	botMain := uuid.NewString()
	botPrivate := uuid.NewString()
	botOther := uuid.NewString()
	mock := newMockAutomationServer(t, map[string]string{
		botMain:    "主助手",
		botPrivate: "我的私有Bot",
		botOther:   "别的Bot",
	})
	t.Setenv("BUILDER_CONTROL_URL", mock.srv.URL)
	srv := &Server{}

	makeCtx := func(uid string) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/internal/plaza/main-bot-tools/execute", nil)
		c.Request.Header.Set("Authorization", "Bearer token-"+uid)
		c.Set(ctxUserID, uid)
		return c
	}

	// 0. Permission checks: Main Bot + Private Bot owner allowed; non-owner denied
	for _, tool := range []string{"list_schedules", "create_schedule", "update_schedule", "set_schedule_enabled", "trigger_schedule", "list_schedule_runs", "delete_schedule", "set_schedule_delivery_targets", "deliver_schedule_briefing", "list_schedule_delivery_logs"} {
		if !ownerMayTrainCurrentBot(true, false, tool) {
			t.Fatalf("main bot should allow %s", tool)
		}
		if !ownerMayTrainCurrentBot(false, true, tool) {
			t.Fatalf("private bot owner should allow %s", tool)
		}
		if ownerMayTrainCurrentBot(false, false, tool) {
			t.Fatalf("non-owner must NOT allow %s", tool)
		}
	}

	// 1. Default branch MUST return explicit error (not fake ok:true 已受理)
	res, status, err := srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botMain, true, "unknown_future_tool", nil)
	if err == nil || status != http.StatusNotImplemented || res != nil {
		t.Fatalf("expected 501 error for unknown tool, got status=%d res=%+v err=%v", status, res, err)
	}

	// 2. Main Bot creates schedule on botOther
	res, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botMain, true, "create_schedule", map[string]any{
		"name":            "主Bot建的任务",
		"cron_expression": "0 8 * * *",
		"prompt":          "每天8点总结项目进展",
		"bot":             "别的Bot",
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("main bot create_schedule failed: status=%d err=%v", status, err)
	}
	otherSchedID := plazaMapString(plazaMap(res["schedule"])["id"])

	// 3. Private Bot owner creates schedule on own botPrivate
	res, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "create_schedule", map[string]any{
		"name":            "私有Bot早报",
		"cron_expression": "0 9 * * 1-5",
		"prompt":          "私有Bot每日巡检",
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("private bot create_schedule failed: status=%d err=%v", status, err)
	}
	privSchedID := plazaMapString(plazaMap(res["schedule"])["id"])

	// 4. Private Bot owner MUST be blocked from creating or mutating schedules on another Bot
	_, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "create_schedule", map[string]any{
		"name":            "越权任务",
		"cron_expression": "0 10 * * *",
		"prompt":          "越权",
		"bot":             botOther,
	})
	if err == nil || status != http.StatusForbidden {
		t.Fatalf("expected 403 when private bot creates schedule for another bot, got status=%d err=%v", status, err)
	}
	_, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "delete_schedule", map[string]any{
		"schedule": otherSchedID,
	})
	if err == nil || status != http.StatusForbidden {
		t.Fatalf("expected 403 when private bot deletes another bot schedule, got status=%d err=%v", status, err)
	}

	// 5. Private Bot owner can list (only own bot), update, pause, trigger, list runs, list delivery logs, delete own schedule
	res, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "list_schedules", nil)
	if err != nil || status != http.StatusOK || res["total"] != 1 {
		t.Fatalf("private bot list_schedules expected 1 item, got status=%d res=%+v err=%v", status, res, err)
	}
	res, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "update_schedule", map[string]any{
		"schedule": "私有Bot早报",
		"prompt":   "新的私有Bot巡检指令",
	})
	if err != nil || status != http.StatusOK || plazaMapString(plazaMap(res["schedule"])["prompt"]) != "新的私有Bot巡检指令" {
		t.Fatalf("update_schedule failed: status=%d res=%+v err=%v", status, res, err)
	}
	_, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "set_schedule_enabled", map[string]any{
		"schedule": privSchedID,
		"enabled":  false,
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("set_schedule_enabled failed: status=%d err=%v", status, err)
	}
	_, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "trigger_schedule", map[string]any{
		"schedule": privSchedID,
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("trigger_schedule failed: status=%d err=%v", status, err)
	}
	res, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "list_schedule_runs", map[string]any{
		"schedule": privSchedID,
	})
	if err != nil || status != http.StatusOK || res["total"] != 1 {
		t.Fatalf("list_schedule_runs failed: status=%d res=%+v err=%v", status, res, err)
	}
	_, status, err = srv.plazaExecuteMainBotToolWithScope(makeCtx("user-a"), "user-a", botPrivate, false, "delete_schedule", map[string]any{
		"schedule": privSchedID,
	})
	if err != nil || status != http.StatusOK {
		t.Fatalf("delete_schedule failed: status=%d err=%v", status, err)
	}
}

func TestWriteAutomationRunToWebSessionPG(t *testing.T) {
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if strings.TrimSpace(dsn) == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	srv, err := Open(ctx, Config{DSN: dsn, JWTSecret: "test-jwt-secret-for-isolated-pg-unit-test-0001", WorkspaceRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("open product server: %v", err)
	}
	defer srv.Close()

	// Ensure minimal rt schema tables exist for isolated PG test
	ddl := []string{
		"CREATE SCHEMA IF NOT EXISTS rt",
		"CREATE TABLE IF NOT EXISTS rt.sessions (id UUID PRIMARY KEY, tenant TEXT NOT NULL DEFAULT 'default', session_id TEXT NOT NULL DEFAULT '', agent_name TEXT NOT NULL DEFAULT '', namespace TEXT NOT NULL DEFAULT 'default', created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now())",
		"CREATE TABLE IF NOT EXISTS rt.chat_conversations (id UUID PRIMARY KEY, tenant TEXT NOT NULL, namespace TEXT NOT NULL, creator_ref TEXT NOT NULL, agent_id UUID NOT NULL, agent_name TEXT NOT NULL, session_fk UUID NOT NULL REFERENCES rt.sessions(id) ON DELETE CASCADE, runtime_session_id TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'active', created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now())",
		"CREATE TABLE IF NOT EXISTS rt.session_events (id UUID PRIMARY KEY DEFAULT gen_random_uuid(), session_fk UUID NOT NULL REFERENCES rt.sessions(id) ON DELETE CASCADE, seq INT NOT NULL, event_type TEXT NOT NULL, role TEXT, content TEXT, tool_name TEXT, tool_input JSONB, tool_output TEXT, tokens_in INT, tokens_out INT, duration_ms INT, framework_meta JSONB, occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(), UNIQUE (session_fk, seq))",
	}
	for _, q := range ddl {
		if _, err := srv.db.Pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed ddl %s: %v", q, err)
		}
	}

	bot1 := uuid.New()
	bot2 := uuid.New()
	sessUserABot1 := uuid.New()
	sessUserBBot1 := uuid.New()
	sessUserABot2 := uuid.New()
	userA := "user-pg-a-" + uuid.NewString()[:8]
	userB := "user-pg-b-" + uuid.NewString()[:8]

	for _, sid := range []uuid.UUID{sessUserABot1, sessUserBBot1, sessUserABot2} {
		_, err := srv.db.Pool.Exec(ctx, "INSERT INTO rt.sessions (id, session_id) VALUES ($1, $2)", sid, sid.String())
		if err != nil {
			t.Fatalf("insert session: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = srv.db.Pool.Exec(context.Background(), "DELETE FROM rt.sessions WHERE id = ANY($1)", []uuid.UUID{sessUserABot1, sessUserBBot1, sessUserABot2})
	})

	seedChat := func(creator string, bot uuid.UUID, sess uuid.UUID) {
		_, err := srv.db.Pool.Exec(ctx,
			"INSERT INTO rt.chat_conversations (id, tenant, namespace, creator_ref, agent_id, agent_name, session_fk, status) VALUES ($1,'default','default',$2,$3,'Bot',$4,'active')",
			uuid.New(), creator, bot, sess)
		if err != nil {
			t.Fatalf("insert chat_conversation: %v", err)
		}
	}
	seedChat(userA, bot1, sessUserABot1)
	seedChat(userB, bot1, sessUserBBot1)
	seedChat(userA, bot2, sessUserABot2)

	runID := uuid.New()
	autoID := uuid.New()
	run := &controlmodel.AutomationRun{
		ID:           runID,
		AutomationID: autoID,
		Tenant:       "default",
		Namespace:    "default",
		Status:       controlmodel.AutomationRunCompleted,
		AutomationRunDetails: controlmodel.AutomationRunDetails{
			Snapshot: &controlmodel.Automation{
				ID:        autoID,
				Name:      "每日研发早报",
				CreatedBy: controlmodel.Actor{Type: controlmodel.ActorHuman, Ref: userA},
				Execution: &controlmodel.AutomationExecution{AssigneeType: controlmodel.AssigneeAgent, AssigneeRef: bot1.String()},
			},
		},
	}

	written, err := srv.WriteAutomationRunToWebSession(ctx, run, "每日研发早报", "今日重点：定时任务闭环验收通过。", time.Date(2027, 1, 2, 1, 0, 12, 0, time.UTC))
	if err != nil || !written {
		t.Fatalf("expected writeback=true, got written=%v err=%v", written, err)
	}

	// Idempotent second call must NOT duplicate
	writtenAgain, err := srv.WriteAutomationRunToWebSession(ctx, run, "每日研发早报", "今日重点：定时任务闭环验收通过。", time.Date(2027, 1, 2, 1, 0, 12, 0, time.UTC))
	if err != nil || writtenAgain {
		t.Fatalf("expected idempotent second writeback=false, got written=%v err=%v", writtenAgain, err)
	}

	countEvents := func(sess uuid.UUID) int {
		var n int
		_ = srv.db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM rt.session_events WHERE session_fk = $1", sess).Scan(&n)
		return n
	}
	if countEvents(sessUserABot1) != 1 {
		t.Fatalf("expected 1 event in userA+bot1 session, got %d", countEvents(sessUserABot1))
	}
	if countEvents(sessUserBBot1) != 0 {
		t.Fatalf("cross-user leak! userB+bot1 session got %d events", countEvents(sessUserBBot1))
	}
	if countEvents(sessUserABot2) != 0 {
		t.Fatalf("cross-bot leak! userA+bot2 session got %d events", countEvents(sessUserABot2))
	}

	var evType, role, content, metaRunID string
	err = srv.db.Pool.QueryRow(ctx,
		"SELECT event_type, role, content, framework_meta->>'automationRunId' FROM rt.session_events WHERE session_fk = $1",
		sessUserABot1).Scan(&evType, &role, &content, &metaRunID)
	if err != nil {
		t.Fatalf("query event: %v", err)
	}
	if evType != "agent.message" || role != "assistant" || metaRunID != runID.String() || !strings.Contains(content, "【定时任务回传 · 每日研发早报】") {
		t.Fatalf("unexpected event row: type=%s role=%s meta=%s content=%s", evType, role, metaRunID, content)
	}
}
