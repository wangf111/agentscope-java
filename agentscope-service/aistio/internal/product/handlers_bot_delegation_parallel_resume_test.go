package product

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func openIsolatedMigratedDelegationServer(t *testing.T) (*Server, *gin.Engine) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("AISTIO_TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("AISTIO_TEST_POSTGRES_DSN must be a PostgreSQL URL")
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	dbName := "deleg_parallel_resume_" + strings.ReplaceAll(uuid.NewString(), "-", "")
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
		t.Fatalf("create rt schema: %v", err)
	}

	q.Set("search_path", "rt")
	u.RawQuery = q.Encode()
	runtimeDSN := u.String()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: runtimeDSN})
	if err != nil {
		t.Fatalf("migrate runtime store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srv, err := Open(ctx, Config{
		DSN:           productDSN,
		JWTSecret:     "test-jwt-secret-parallel-delegation-resume-0001",
		WorkspaceRoot: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("open product server: %v", err)
	}
	t.Cleanup(srv.Close)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(srv.jwtMiddleware())
	srv.Register(r)
	return srv, r
}

func TestParallelDelegationAndExplicitResumePG(t *testing.T) {
	srv, r := openIsolatedMigratedDelegationServer(t)
	ctx := context.Background()

	// Verify real schema column types exist via real migrations.
	var stepStatusType string
	if err := srv.db.Pool.QueryRow(ctx,
		"SELECT data_type FROM information_schema.columns WHERE table_schema='cp' AND table_name='bot_delegation_steps' AND column_name='status'").
		Scan(&stepStatusType); err != nil || stepStatusType != "text" {
		t.Fatalf("expected cp.bot_delegation_steps.status to be text, got %q err=%v", stepStatusType, err)
	}

	ownerID := "usr-owner-" + plazaNewID()[:8]
	otherID := "usr-other-" + plazaNewID()[:8]
	coordID := "11111111-1111-4111-8111-111111111111"
	botA := "22222222-2222-4222-8222-222222222222"
	botB := "33333333-3333-4333-8333-333333333333"
	sessID := "sess-par-" + plazaNewID()[:8]

	_, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status)
 VALUES ($1,'default','default','coord','Coord-Bot','协调员','active'),
        ($2,'default','default','bota','Dev-A','开发A','active'),
        ($3,'default','default','botb','Dev-B','开发B','active')`, coordID, botA, botB)
	if err != nil {
		t.Fatalf("seed rt.agents: %v", err)
	}
	now := nowMillis()
	if _, err := srv.db.Pool.Exec(ctx, `INSERT INTO cp.users(user_id, username, password_hash, roles_csv, created_at) VALUES ($1,$2,'x','user',$5), ($3,$4,'x','user',$5) ON CONFLICT (user_id) DO NOTHING`, ownerID, "owner_user", otherID, "other_user", now); err != nil {
		t.Fatalf("seed cp.users: %v", err)
	}
		seedDelegationSession(t, srv, sessID, ownerID, coordID, "1对1会话")

	// 1. Create parallel delegation with 2 subtasks in one call.
	w := delegationDo(t, srv, http.MethodPost, "/api/internal/sessions/"+sessID+"/delegations", map[string]any{
		"title": "并行研发与测试",
		"tasks": []map[string]any{
			{"targetBotId": botA, "task": "任务A，产出 report.md", "role": "developer"},
			{"targetBotId": botB, "task": "任务B，产出 report.md", "role": "tester"},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create parallel delegation failed: status=%d body=%s", w.Code, w.Body.String())
	}
	var created struct {
		DelegationID string        `json:"delegationId"`
		StepIDs      []string      `json:"stepIds"`
		Delegation   delegationRow `json:"delegation"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.StepIDs) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(created.StepIDs))
	}
	if created.Delegation.Resumable {
		t.Fatalf("newly queued delegation must not be resumable")
	}

	// Verify bounded max_attempts = 3 on both queued steps.
	var maxAtt int
	if err := srv.db.Pool.QueryRow(ctx, `SELECT MIN(max_attempts) FROM cp.plaza_dispatch_queue WHERE kind='delegation_step' AND payload_json->>'delegation_id'=$1`, created.DelegationID).Scan(&maxAtt); err != nil || maxAtt != 3 {
		t.Fatalf("expected bounded max_attempts=3, got %d err=%v", maxAtt, err)
	}

	// 2. Two concurrent workers claim BOTH steps simultaneously (no cross-step serialization).
	var wg sync.WaitGroup
	claimedStepIDs := make([]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp := delegationDo(t, srv, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{"lease_ms": 120000})
			if resp.Code != http.StatusOK {
				t.Errorf("claim[%d] status=%d", idx, resp.Code)
				return
			}
			var out struct {
				Item *struct {
					ID      string         `json:"id"`
					Kind    string         `json:"kind"`
					Payload map[string]any `json:"payload"`
				} `json:"item"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil || out.Item == nil {
				t.Errorf("claim[%d] empty or invalid: %s", idx, resp.Body.String())
				return
			}
			claimedStepIDs[idx], _ = out.Item.Payload["step_id"].(string)
		}(i)
	}
	wg.Wait()
	if claimedStepIDs[0] == "" || claimedStepIDs[1] == "" || claimedStepIDs[0] == claimedStepIDs[1] {
		t.Fatalf("expected 2 distinct parallel steps claimed concurrently, got %+v", claimedStepIDs)
	}

	// 3. Step 1 completes with summary; Step 2 fails after keeping its scope_session_id.
	step1ID, step2ID := created.StepIDs[0], created.StepIDs[1]
	delegationDo(t, srv, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+step1ID, map[string]any{
		"status":         "completed",
		"scopeSessionId": "scope-s1-keep",
		"outputSummary":  "步骤1已完成\n[已交付文件] s1/report.md",
		"durationMs":     1500,
		"markEnded":      true,
	})
	// While step 2 is still running/queued, maybe-wake must NOT enqueue wake.
	wMid := delegationDo(t, srv, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", map[string]any{})
	if !strings.Contains(wMid.Body.String(), "steps_pending") {
		t.Fatalf("expected steps_pending while step 2 incomplete, got: %s", wMid.Body.String())
	}

	delegationDo(t, srv, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+step2ID, map[string]any{
		"status":         "failed",
		"scopeSessionId": "scope-s2-resume",
		"errorMessage":   "子 Bot 执行超时",
		"durationMs":     60000,
		"markEnded":      true,
	})
	delegationDo(t, srv, http.MethodPatch, "/api/internal/plaza/delegations/"+created.DelegationID, map[string]any{
		"status":       "failed",
		"wakeState":    "done",
		"errorMessage": "部分子任务执行失败",
		"completed":    true,
	})

	// 4. Verify non-creator is rejected with 403 on public POST /api/plaza/delegations/:id/resume.
	otherToken, err := issueToken(srv.cfg.JWTSecret, otherID, "other_user", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}
	reqOther := httptest.NewRequest(http.MethodPost, "/api/plaza/delegations/"+created.DelegationID+"/resume", strings.NewReader("{}"))
	reqOther.Header.Set("Authorization", "Bearer "+otherToken)
	reqOther.Header.Set("Content-Type", "application/json")
	recOther := httptest.NewRecorder()
	r.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-creator resume, got %d body=%s", recOther.Code, recOther.Body.String())
	}

	// 5. Creator calls public POST /api/plaza/delegations/:id/resume.
	ownerToken, err := issueToken(srv.cfg.JWTSecret, ownerID, "owner_user", []string{"user"})
	if err != nil {
		t.Fatal(err)
	}
	reqOwner := httptest.NewRequest(http.MethodPost, "/api/plaza/delegations/"+created.DelegationID+"/resume", strings.NewReader("{}"))
	reqOwner.Header.Set("Authorization", "Bearer "+ownerToken)
	reqOwner.Header.Set("Content-Type", "application/json")
	recOwner := httptest.NewRecorder()
	r.ServeHTTP(recOwner, reqOwner)
	if recOwner.Code != http.StatusOK {
		t.Fatalf("expected 200 for creator resume, got %d body=%s", recOwner.Code, recOwner.Body.String())
	}
	var resumedResp struct {
		Delegation     delegationRow `json:"delegation"`
		ResumedStepIDs []string      `json:"resumedStepIds"`
	}
	if err := json.Unmarshal(recOwner.Body.Bytes(), &resumedResp); err != nil {
		t.Fatal(err)
	}
	if len(resumedResp.ResumedStepIDs) != 1 || resumedResp.ResumedStepIDs[0] != step2ID {
		t.Fatalf("expected only step2 to be resumed, got %+v", resumedResp.ResumedStepIDs)
	}
	if resumedResp.Delegation.Steps[0].Status != "completed" || resumedResp.Delegation.Steps[0].OutputSummary == "" {
		t.Fatalf("step 1 must remain completed untouched: %+v", resumedResp.Delegation.Steps[0])
	}
	if resumedResp.Delegation.Steps[1].Status != "queued" || resumedResp.Delegation.Steps[1].ScopeSessionID != "scope-s2-resume" {
		t.Fatalf("step 2 must be queued with original scopeSessionId preserved: %+v", resumedResp.Delegation.Steps[1])
	}

	// Verify queued resume payload has resume=true.
	var resumeFlag bool
	if err := srv.db.Pool.QueryRow(ctx, `SELECT COALESCE((payload_json->>'resume')::boolean, false) FROM cp.plaza_dispatch_queue WHERE kind='delegation_step' AND status='pending' AND payload_json->>'step_id'=$1 ORDER BY created_at DESC LIMIT 1`, step2ID).Scan(&resumeFlag); err != nil || !resumeFlag {
		t.Fatalf("expected pending resume queue item with resume=true, got %v err=%v", resumeFlag, err)
	}

	// Active delegation cannot be resumed again (409 Conflict).
	reqAgain := httptest.NewRequest(http.MethodPost, "/api/plaza/delegations/"+created.DelegationID+"/resume", strings.NewReader("{}"))
	reqAgain.Header.Set("Authorization", "Bearer "+ownerToken)
	reqAgain.Header.Set("Content-Type", "application/json")
	recAgain := httptest.NewRecorder()
	r.ServeHTTP(recAgain, reqAgain)
	if recAgain.Code != http.StatusConflict {
		t.Fatalf("expected 409 when resuming active delegation, got %d body=%s", recAgain.Code, recAgain.Body.String())
	}

	// 6. Complete resumed step 2 -> maybe-wake enqueues consolidated wake!
	delegationDo(t, srv, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+step2ID, map[string]any{
		"status":        "completed",
		"outputSummary": "步骤2续跑完成\n[已交付文件] s2/report.md",
		"markEnded":     true,
	})
	wWake := delegationDo(t, srv, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", map[string]any{})
	if !strings.Contains(wWake.Body.String(), `"enqueued":true`) {
		t.Fatalf("expected consolidated wake after resumed step completed, got %s", wWake.Body.String())
	}
}

func TestOrphanRunningStepRecoveryPG(t *testing.T) {
	srv, _ := openIsolatedMigratedDelegationServer(t)
	ctx := context.Background()

	ownerID := "usr-orph-" + plazaNewID()[:8]
	coordID := "11111111-1111-4111-8111-111111111111"
	botA := "22222222-2222-4222-8222-222222222222"
	sessID := "sess-orph-" + plazaNewID()[:8]

	_, err := srv.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status)
 VALUES ($1,'default','default','coord','Coord-Bot','协调员','active'),
        ($2,'default','default','bota','Dev-A','开发A','active')`, coordID, botA)
	if err != nil {
		t.Fatal(err)
	}
	seedDelegationSession(t, srv, sessID, ownerID, coordID, "1对1会话")

	w := delegationDo(t, srv, http.MethodPost, "/api/internal/sessions/"+sessID+"/delegations", map[string]any{
		"targetBotId": botA,
		"task":        "长任务",
	})
	var created struct {
		DelegationID string   `json:"delegationId"`
		StepIDs      []string `json:"stepIds"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	stepID := created.StepIDs[0]

	// Simulate crash: step is 'running', but its queue row already finished ('done') without updating step.
	delegationDo(t, srv, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+stepID, map[string]any{
		"status":         "running",
		"scopeSessionId": "scope-orphan-1",
		"markStarted":    true,
	})
	_, err = srv.db.Pool.Exec(ctx, `UPDATE cp.plaza_dispatch_queue SET status='done', lease_until=NULL WHERE payload_json->>'step_id'=$1`, stepID)
	if err != nil {
		t.Fatal(err)
	}

	wRec := delegationDo(t, srv, http.MethodPost, "/api/internal/plaza/delegations/recover-orphans", map[string]any{})
	if wRec.Code != http.StatusOK {
		t.Fatalf("recover-orphans failed: status=%d body=%s", wRec.Code, wRec.Body.String())
	}
	var recOut struct {
		RecoveredSteps       []string `json:"recoveredSteps"`
		RecoveredDelegations []string `json:"recoveredDelegations"`
	}
	if err := json.Unmarshal(wRec.Body.Bytes(), &recOut); err != nil {
		t.Fatal(err)
	}
	if len(recOut.RecoveredSteps) != 1 || recOut.RecoveredSteps[0] != stepID {
		t.Fatalf("expected orphan step %s recovered, got %+v", stepID, recOut.RecoveredSteps)
	}
	if len(recOut.RecoveredDelegations) != 1 || recOut.RecoveredDelegations[0] != created.DelegationID {
		t.Fatalf("expected orphan delegation %s recovered, got %+v", created.DelegationID, recOut.RecoveredDelegations)
	}

	d, err := srv.loadDelegation(ctx, created.DelegationID)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != "interrupted" || !d.Resumable || d.Steps[0].Status != "interrupted" {
		t.Fatalf("expected interrupted+resumable after orphan recovery, got status=%s resumable=%v step=%s", d.Status, d.Resumable, d.Steps[0].Status)
	}
}
