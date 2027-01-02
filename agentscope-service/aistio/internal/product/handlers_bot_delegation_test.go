package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func ensureDelegationRuntimeTables(t *testing.T, s *Server) {
	t.Helper()
	ctx := context.Background()
	_, err := s.db.Pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS rt`)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the stub aligned with the production rt.agents registry columns.
	_, err = s.db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS rt.agents (
 id UUID PRIMARY KEY,
 tenant TEXT NOT NULL,
 namespace TEXT NOT NULL,
 agent_key TEXT NOT NULL,
 display_name TEXT NOT NULL,
 description TEXT,
 owner_type TEXT,
 owner_ref TEXT,
 status TEXT NOT NULL,
 capabilities JSONB,
 labels JSONB,
 metadata JSONB,
 version BIGINT NOT NULL DEFAULT 1,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 archived_at TIMESTAMPTZ
)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS owner_type TEXT",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS owner_ref TEXT",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS capabilities JSONB",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS labels JSONB",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS metadata JSONB",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now()",
		"ALTER TABLE rt.agents ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now()",
	} {
		if _, err = s.db.Pool.Exec(ctx, col); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS rt.chat_conversations (
 id UUID PRIMARY KEY,
 runtime_session_id TEXT NOT NULL,
 title TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`)
	if err != nil {
		t.Fatal(err)
	}
}

func delegationTestServer(t *testing.T) *Server {
	t.Helper()
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := context.Background()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db}
	ensureTestVaultMasterKey(s)
	s.cfg.InternalToken = "test-internal-token-32chars-0000"
	return s
}

func delegationDo(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	r := plazaTestRouter(s)
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func seedDelegationSession(t *testing.T, s *Server, sessionID, owner, agent, chatTitle string) {
	t.Helper()
	ctx := context.Background()
	now := nowMillis()
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO sessions
 (session_id, owner_id, agent_id, environment_id, status, version, created_at, updated_at)
 VALUES ($1,$2,$3,'env','idle',1,$4,$4)
 ON CONFLICT (session_id) DO UPDATE SET owner_id=EXCLUDED.owner_id, agent_id=EXCLUDED.agent_id`, sessionID, owner, agent, now)
	if err != nil {
		t.Fatal(err)
	}
	if chatTitle != "" && s.pgTableExists(ctx, "rt.chat_conversations") {
		var hasTenant bool
		_ = s.db.Pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema='rt' AND table_name='chat_conversations' AND column_name='tenant')`).Scan(&hasTenant)
		if hasTenant {
			var sessionFK string
			err = s.db.Pool.QueryRow(ctx, `INSERT INTO rt.sessions (tenant, session_id, agent_name, namespace)
				VALUES ('default', $1, 'deleg-test', 'default')
				RETURNING id::text`, sessionID).Scan(&sessionFK)
			if err != nil {
				// session_id may already exist from a previous seed
				err = s.db.Pool.QueryRow(ctx, `SELECT id::text FROM rt.sessions WHERE session_id=$1 ORDER BY created_at DESC LIMIT 1`, sessionID).Scan(&sessionFK)
			}
			if err == nil {
				_, err = s.db.Pool.Exec(ctx, `INSERT INTO rt.chat_conversations
					(id, tenant, namespace, creator_ref, agent_id, agent_name, session_fk, runtime_session_id, title)
					VALUES (gen_random_uuid(), 'default', 'default', $1, gen_random_uuid(), 'deleg-test', $2::uuid, $3, $4)
					ON CONFLICT (session_fk) DO UPDATE SET title=EXCLUDED.title, runtime_session_id=EXCLUDED.runtime_session_id`,
					owner, sessionFK, sessionID, chatTitle)
			}
		} else {
			_, err = s.db.Pool.Exec(ctx, `INSERT INTO rt.chat_conversations (id, runtime_session_id, title)
 VALUES (gen_random_uuid(), $1, $2)`, sessionID, chatTitle)
		}
		if err != nil {
			t.Logf("chat seed skipped: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(context.Background(), `DELETE FROM sessions WHERE session_id=$1`, sessionID)
	})
}

func TestBotDelegationCreateGuardsAndCancel(t *testing.T) {
	s := delegationTestServer(t)
	grantTestNamespaceDiscovery(t, s, "user-deleg-1", "user-deleg-2")
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()
	sid := "sess_deleg_test_origin"
	seedDelegationSession(t, s, sid, "user-deleg-1", "bot-coord", "Bot 对话")

	w := delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
		"targetBotId": "bot-coord",
		"task":        "self",
	})
	if w.Code != http.StatusForbidden || !bytes.Contains(w.Body.Bytes(), []byte("self_delegation_forbidden")) {
		t.Fatalf("self delegation: %d %s", w.Code, w.Body.String())
	}

	nested := "sess_deleg_test_nested"
	seedDelegationSession(t, s, nested, "user-deleg-1", "bot-child", "Bot 互聊 deleg:abc child")
	w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+nested+"/delegations", map[string]any{
		"targetBotId": "bot-other",
		"task":        "nested",
	})
	if w.Code != http.StatusForbidden || !bytes.Contains(w.Body.Bytes(), []byte("nested_delegation_forbidden")) {
		t.Fatalf("nested delegation: %d %s", w.Code, w.Body.String())
	}

	w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
		"tasks": []map[string]any{
			{"targetBotId": "bot-missing-xyz", "task": "do"},
		},
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("invisible bot: %d %s", w.Code, w.Body.String())
	}

	if !s.pgTableExists(ctx, "rt.agents") {
		t.Skip("rt.agents unavailable")
	}
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, status)
 VALUES ('11111111-1111-1111-1111-111111111111','default','default','deleg-a','协作甲','active')
 ON CONFLICT (id) DO NOTHING`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, status)
 VALUES ('22222222-2222-2222-2222-222222222222','default','default','deleg-b','协作乙','active')
 ON CONFLICT (id) DO NOTHING`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels='{"plaza.visibility":"private","plaza.owner_id":"user-deleg-1"}'::jsonb WHERE id::text IN ('11111111-1111-1111-1111-111111111111','22222222-2222-2222-2222-222222222222')`)
	if err != nil {
		t.Fatal(err)
	}

	w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
		"title": "并行派活",
		"tasks": []map[string]any{
			{"targetBotId": "11111111-1111-1111-1111-111111111111", "task": "产出A"},
			{"targetBotId": "22222222-2222-2222-2222-222222222222", "task": "产出B"},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var created struct {
		DelegationID string   `json:"delegationId"`
		StepIDs      []string `json:"stepIds"`
		Delegation   struct {
			ChainID string `json:"chainId"`
			Status  string `json:"status"`
			RoundNo int    `json:"roundNo"`
		} `json:"delegation"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.DelegationID == "" || len(created.StepIDs) != 2 || created.Delegation.Status != "queued" {
		t.Fatalf("unexpected create payload %s", w.Body.String())
	}
	var queued int
	if err := s.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM cp.plaza_dispatch_queue WHERE kind='delegation_step' AND payload_json->>'delegation_id'=$1`, created.DelegationID).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 2 {
		t.Fatalf("expected 2 queued steps, got %d", queued)
	}

	chain := created.Delegation.ChainID
	for i := 2; i <= 6; i++ {
		w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
			"chainId":     chain,
			"targetBotId": "11111111-1111-1111-1111-111111111111",
			"task":        "接力",
		})
		if w.Code != http.StatusOK {
			t.Fatalf("round %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
		"chainId":     chain,
		"targetBotId": "11111111-1111-1111-1111-111111111111",
		"task":        "超轮次",
	})
	if w.Code != http.StatusConflict || !bytes.Contains(w.Body.Bytes(), []byte("max_rounds_exceeded")) {
		t.Fatalf("max rounds: %d %s", w.Code, w.Body.String())
	}

	w = delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations/"+created.DelegationID+"/cancel", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	var status string
	var cancel bool
	if err := s.db.Pool.QueryRow(ctx, `SELECT status, cancel_requested FROM cp.bot_delegations WHERE id=$1`, created.DelegationID).Scan(&status, &cancel); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" || !cancel {
		t.Fatalf("cancel state %s %v", status, cancel)
	}
	var pending int
	_ = s.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM cp.plaza_dispatch_queue WHERE payload_json->>'delegation_id'=$1 AND status='pending'`, created.DelegationID).Scan(&pending)
	if pending != 0 {
		t.Fatalf("pending queue after cancel: %d", pending)
	}

	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", map[string]any{})
	if w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("cancelled")) {
		t.Fatalf("wake after cancel: %d %s", w.Code, w.Body.String())
	}

	w = delegationDo(t, s, http.MethodPatch, "/api/internal/plaza/delegations/"+created.DelegationID, map[string]any{"status": "completed"})
	if w.Code != http.StatusOK {
		t.Fatalf("patch cancelled: %d %s", w.Code, w.Body.String())
	}
	_ = s.db.Pool.QueryRow(ctx, `SELECT status FROM cp.bot_delegations WHERE id=$1`, created.DelegationID).Scan(&status)
	if status != "cancelled" {
		t.Fatalf("cancelled overwritten to %s", status)
	}
}

func TestBotDelegationWakeOnceAndToken(t *testing.T) {
	s := delegationTestServer(t)
	grantTestNamespaceDiscovery(t, s, "user-deleg-1", "user-deleg-2")
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()
	sid := "sess_deleg_wake_origin"
	seedDelegationSession(t, s, sid, "user-deleg-2", "bot-coord", "Bot 对话")
	if !s.pgTableExists(ctx, "rt.agents") {
		t.Skip("rt.agents unavailable")
	}
	_, _ = s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, status)
 VALUES ('33333333-3333-3333-3333-333333333333','default','default','deleg-c','协作丙','active')
 ON CONFLICT (id) DO NOTHING`)
	_, err := s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels='{"plaza.visibility":"private","plaza.owner_id":"user-deleg-2"}'::jsonb WHERE id::text='33333333-3333-3333-3333-333333333333'`)
	if err != nil {
		t.Fatal(err)
	}

	w := delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sid+"/delegations", map[string]any{
		"targetBotId": "33333333-3333-3333-3333-333333333333",
		"task":        "执行",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create %d %s", w.Code, w.Body.String())
	}
	var created struct {
		DelegationID string   `json:"delegationId"`
		StepIDs      []string `json:"stepIds"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)

	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", nil)
	if !bytes.Contains(w.Body.Bytes(), []byte("steps_pending")) {
		t.Fatalf("expected pending steps: %s", w.Body.String())
	}
	w = delegationDo(t, s, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+created.StepIDs[0], map[string]any{
		"status": "completed", "outputSummary": "ok", "durationMs": 12, "markEnded": true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("step patch %d %s", w.Code, w.Body.String())
	}
	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", nil)
	if !bytes.Contains(w.Body.Bytes(), []byte(`"enqueued":true`)) {
		t.Fatalf("wake enqueue: %s", w.Body.String())
	}
	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/maybe-wake", nil)
	if bytes.Contains(w.Body.Bytes(), []byte(`"enqueued":true`)) {
		t.Fatalf("duplicate wake: %s", w.Body.String())
	}
	var wakes int
	_ = s.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM cp.plaza_dispatch_queue WHERE kind='delegation_wake' AND payload_json->>'delegation_id'=$1`, created.DelegationID).Scan(&wakes)
	if wakes != 1 {
		t.Fatalf("wake rows %d", wakes)
	}

	var qid, token string
	if err := s.db.Pool.QueryRow(ctx, `SELECT id, execution_token FROM cp.plaza_dispatch_queue WHERE kind='delegation_step' AND payload_json->>'delegation_id'=$1 LIMIT 1`, created.DelegationID).Scan(&qid, &token); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.plaza_dispatch_queue SET status='running', execution_token='tok-current' WHERE id=$1`, qid)
	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/"+qid+"/complete", map[string]any{"execution_token": "tok-stale"})
	if !bytes.Contains(w.Body.Bytes(), []byte("stale")) {
		t.Fatalf("stale token should be ignored: %s", w.Body.String())
	}
	w = delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/"+qid+"/complete", map[string]any{"execution_token": "tok-current"})
	if !bytes.Contains(w.Body.Bytes(), []byte(`"ok":true`)) {
		t.Fatalf("current token complete: %s", w.Body.String())
	}
}
