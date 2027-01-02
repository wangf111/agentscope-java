package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/postgres"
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
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("test DSN must be a PostgreSQL URL")
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	// Other product tests install partial runtime fixtures in the shared database.
	// A dedicated database keeps this test on the real migrated schema and isolated.
	dbName := "schedule_writeback_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	quotedDB := pgx.Identifier{dbName}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+quotedDB); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE "+quotedDB+" WITH (FORCE)"); err != nil {
			t.Errorf("drop isolated test database: %v", err)
		}
	})
	u.Path = "/" + dbName
	q := u.Query()
	q.Set("search_path", "public")
	u.RawQuery = q.Encode()
	productDSN := u.String()

	initConn, err := pgx.Connect(ctx, productDSN)
	if err != nil {
		t.Fatalf("connect isolated test database: %v", err)
	}
	_, err = initConn.Exec(ctx, "CREATE SCHEMA rt")
	_ = initConn.Close(ctx)
	if err != nil {
		t.Fatalf("create runtime schema: %v", err)
	}

	q.Set("search_path", "rt")
	u.RawQuery = q.Encode()
	runtimeDSN := u.String()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: runtimeDSN})
	if err != nil {
		t.Fatalf("migrate runtime store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := Open(ctx, Config{DSN: productDSN, JWTSecret: "test-jwt-secret-for-isolated-pg-unit-test-0001", WorkspaceRoot: t.TempDir()})
	if err != nil {
		t.Fatalf("open product server: %v", err)
	}
	t.Cleanup(srv.Close)

	var idType string
	if err := srv.db.Pool.QueryRow(ctx,
		"SELECT data_type FROM information_schema.columns WHERE table_schema='rt' AND table_name='session_events' AND column_name='id'",
	).Scan(&idType); err != nil {
		t.Fatalf("inspect migrated session_events: %v", err)
	}
	if idType != "bigint" {
		t.Fatalf("expected rt.session_events.id to be bigint, got %s", idType)
	}

	bot1 := uuid.New()
	bot2 := uuid.New()
	userA := "user-pg-a-" + uuid.NewString()[:8]
	userB := "user-pg-b-" + uuid.NewString()[:8]

	seedChat := func(creator string, bot uuid.UUID, tenant, namespace string, status controlmodel.ChatStatus) uuid.UUID {
		t.Helper()
		sess := uuid.New()
		if _, err := srv.db.Pool.Exec(ctx,
			"INSERT INTO rt.sessions (id, tenant, namespace, session_id, agent_id, agent_name) VALUES ($1,$2,$3,$4,$5,'Bot')",
			sess, tenant, namespace, sess.String(), bot); err != nil {
			t.Fatalf("insert session: %v", err)
		}
		if _, err := st.Chats().Create(ctx, &controlmodel.Chat{
			Tenant: tenant, Namespace: namespace, CreatorRef: creator,
			AgentID: bot, AgentName: "Bot", SessionID: sess,
			RuntimeSession: sess.String(), Title: "Bot", Status: status,
		}); err != nil {
			t.Fatalf("insert chat_conversation: %v", err)
		}
		return sess
	}
	sessUserABot1 := seedChat(userA, bot1, "default", "default", controlmodel.ChatActive)
	otherSessions := []uuid.UUID{
		seedChat(userB, bot1, "default", "default", controlmodel.ChatActive),
		seedChat(userA, bot2, "default", "default", controlmodel.ChatActive),
		seedChat(userA, bot1, "other-tenant", "default", controlmodel.ChatActive),
		seedChat(userA, bot1, "default", "other-namespace", controlmodel.ChatActive),
		seedChat(userA, bot1, "default", "default", controlmodel.ChatArchived),
		seedChat(userA, bot1, "default", "default", controlmodel.ChatDeleted),
	}
	executedAt := time.Date(2027, 1, 2, 1, 0, 12, 0, time.UTC)
	prior := &store.SessionEvent{
		SessionFK: sessUserABot1, Seq: 1, EventType: "user.message",
		Role: "user", Content: "创建定时任务", OccurredAt: executedAt.Add(-time.Minute),
	}
	if err := st.Events().Append(ctx, prior); err != nil {
		t.Fatalf("append prior event: %v", err)
	}

	listener, err := pgx.Connect(ctx, runtimeDSN)
	if err != nil {
		t.Fatalf("connect event listener: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close(context.Background()) })
	if _, err := listener.Exec(ctx, "LISTEN aistio_session_events"); err != nil {
		t.Fatalf("listen for session events: %v", err)
	}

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

	written, err := srv.WriteAutomationRunToWebSession(ctx, run, "每日研发早报", "今日重点：定时任务闭环验收通过。", executedAt)
	if err != nil || !written {
		t.Fatalf("expected writeback=true, got written=%v err=%v", written, err)
	}
	notifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	notification, err := listener.WaitForNotification(notifyCtx)
	cancel()
	if err != nil {
		t.Fatalf("wait for session event notification: %v", err)
	}
	if notification.Channel != "aistio_session_events" || notification.Payload != sessUserABot1.String() {
		t.Fatalf("unexpected notification: channel=%s payload=%s", notification.Channel, notification.Payload)
	}
	waitCtx, cancelWait := context.WithTimeout(ctx, 5*time.Second)
	err = st.Events().WaitForNew(waitCtx, sessUserABot1, 1)
	cancelWait()
	if err != nil {
		t.Fatalf("runtime event store did not observe writeback: %v", err)
	}

	writtenAgain, err := srv.WriteAutomationRunToWebSession(ctx, run, "每日研发早报", "今日重点：定时任务闭环验收通过。", executedAt)
	if err != nil || writtenAgain {
		t.Fatalf("expected idempotent second writeback=false, got written=%v err=%v", writtenAgain, err)
	}

	events, err := st.Events().List(ctx, sessUserABot1)
	if err != nil {
		t.Fatalf("list runtime session events: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected prior event and one writeback in userA+bot1 session, got %d", len(events))
	}
	var writtenEvent *store.SessionEvent
	for _, e := range events {
		if e.Seq == 2 {
			writtenEvent = e
		}
	}
	if writtenEvent == nil || writtenEvent.ID <= prior.ID {
		t.Fatalf("expected writeback with bigint id after prior event, got %+v", writtenEvent)
	}
	var meta map[string]any
	if err := json.Unmarshal(writtenEvent.FrameworkMeta, &meta); err != nil {
		t.Fatalf("decode event metadata: %v", err)
	}
	if writtenEvent.EventType != "agent.message" || writtenEvent.Role != "assistant" ||
		meta["automationRunId"] != runID.String() ||
		!strings.Contains(writtenEvent.Content, "【定时任务回传 · 每日研发早报】") ||
		!strings.Contains(writtenEvent.Content, "今日重点：定时任务闭环验收通过。") ||
		!writtenEvent.OccurredAt.Equal(executedAt) {
		t.Fatalf("unexpected event row: %+v", writtenEvent)
	}
	for _, sess := range otherSessions {
		other, err := st.Events().List(ctx, sess)
		if err != nil {
			t.Fatalf("list other session events: %v", err)
		}
		if len(other) != 0 {
			t.Fatalf("session isolation failed: unrelated session got %d events", len(other))
		}
	}
}
