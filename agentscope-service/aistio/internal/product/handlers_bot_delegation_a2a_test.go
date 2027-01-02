package product

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBotDelegationA2A_QueueClaimNoDoubleClaimAcrossInstances(t *testing.T) {
	s := delegationTestServer(t)
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()

	userID := "usr-a2a-claim-" + plazaNewID()[:8]
	coordID := "11111111-1111-4111-8111-111111111111"
	devID := "22222222-2222-4222-8222-222222222222"
	sessID := "sess-a2a-claim-" + plazaNewID()[:8]

	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.plaza_dispatch_queue WHERE user_id=$1`, userID)
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status)
 VALUES ($1,'default','default','coord','Demo-Coord','协调派活','active'),
        ($2,'default','default','dev','Demo-Dev','负责写代码','active')
 ON CONFLICT (id) DO UPDATE SET display_name=EXCLUDED.display_name, description=EXCLUDED.description, status='active'`, coordID, devID)
	if err != nil {
		t.Fatal(err)
	}
	seedDelegationSession(t, s, sessID, userID, coordID, "1对1会话")
	_, err = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels = jsonb_build_object('plaza.visibility','private','plaza.owner_id',$1::text) WHERE id::text IN ($2,$3)`, userID, coordID, devID)
	if err != nil {
		t.Fatal(err)
	}

	w := delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sessID+"/delegations", map[string]any{
		"targetBotId": devID,
		"task":        "write text_stats.py",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("create delegation: status=%d body=%s", w.Code, w.Body.String())
	}

	// Simulate 8 concurrent dataplane instances racing to claim the same delegation_step.
	const workers = 8
	var claimedCount int32
	var claimedIDs sync.Map
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{
				"lease_ms": 180000,
			})
			if resp.Code != http.StatusOK {
				t.Errorf("claim status=%d body=%s", resp.Code, resp.Body.String())
				return
			}
			var out struct {
				Item *struct {
					ID   string `json:"id"`
					Kind string `json:"kind"`
				} `json:"item"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
				t.Errorf("unmarshal claim: %v", err)
				return
			}
			if out.Item != nil && out.Item.Kind == "delegation_step" {
				atomic.AddInt32(&claimedCount, 1)
				if _, dup := claimedIDs.LoadOrStore(out.Item.ID, true); dup {
					t.Errorf("duplicate claim of queue item %s", out.Item.ID)
				}
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt32(&claimedCount); got != 1 {
		t.Fatalf("expected exactly 1 dataplane instance to claim delegation_step, got %d", got)
	}
}

func TestBotDelegationA2A_ArtifactsCardVisibilityAndBackgroundApproval(t *testing.T) {
	s := delegationTestServer(t)
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()

	ownerID := "usr-a2a-owner-" + plazaNewID()[:8]
	otherID := "usr-a2a-other-" + plazaNewID()[:8]
	coordID := "33333333-3333-4333-8333-333333333333"
	devID := "44444444-4444-4444-8444-444444444444"
	privID := "55555555-5555-4555-8555-555555555555"
	sessID := "sess-a2a-art-" + plazaNewID()[:8]

	_, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, labels, status)
 VALUES ($1,'default','default','coord2','Coord2','协调任务','{}'::jsonb,'active'),
        ($2,'default','default','dev2','Dev2','','{}'::jsonb,'active'),
        ($3,'default','default','priv2','Priv2','私有Bot',jsonb_build_object('plaza.visibility','private','plaza.owner_id',$4::text),'active')
 ON CONFLICT (id) DO UPDATE SET display_name=EXCLUDED.display_name, description=EXCLUDED.description, labels=EXCLUDED.labels, status='active'`, coordID, devID, privID, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	// Seed sys_prompt in agents for devID (which has empty description in rt.agents) to verify fallback.
	_, err = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels = jsonb_build_object('plaza.visibility','private','plaza.owner_id',$1::text) WHERE id::text IN ($2,$3)`, ownerID, coordID, devID)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Pool.Exec(ctx, `INSERT INTO agents (owner_id, agent_id, name, description, sys_prompt, model, max_iters, head_version, created_at, updated_at)
 VALUES ($1,$2,'Dev2','','负责编写 Python 代码和单元测试','default',10,1,$3,$3)
 ON CONFLICT (owner_id, agent_id) DO UPDATE SET sys_prompt=EXCLUDED.sys_prompt`, ownerID, devID, nowMillis())

	// 1. A2A card visibility: owner sees dev2 (with sys_prompt fallback) and priv2; other user gets 403 on priv2; missing user gets 403.
	wCard := delegationDo(t, s, http.MethodGet, "/api/internal/plaza/bots/"+devID+"/a2a-card?userId="+ownerID, nil)
	if wCard.Code != http.StatusOK {
		t.Fatalf("a2a-card dev2: %d %s", wCard.Code, wCard.Body.String())
	}
	var cardResp map[string]any
	_ = json.Unmarshal(wCard.Body.Bytes(), &cardResp)
	if cardResp["description"] == "" {
		t.Fatalf("expected sys_prompt fallback description, got empty: %v", cardResp)
	}
	wDenied := delegationDo(t, s, http.MethodGet, "/api/internal/plaza/bots/"+privID+"/a2a-card?userId="+otherID, nil)
	if wDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for hidden private bot, got %d %s", wDenied.Code, wDenied.Body.String())
	}
	wNoUser := delegationDo(t, s, http.MethodGet, "/api/internal/plaza/bots/"+devID+"/a2a-card", nil)
	if wNoUser.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without userId, got %d", wNoUser.Code)
	}

	// 2. Create delegation, patch a2aTaskId, save & list artifacts by delegation and by chain.
	seedDelegationSession(t, s, sessID, ownerID, coordID, "1对1会话")
	wCreate := delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+sessID+"/delegations", map[string]any{
		"targetBotId": devID,
		"task":        "write text_stats.py",
	})
	if wCreate.Code != http.StatusOK {
		t.Fatalf("create delegation: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created struct {
		DelegationID string   `json:"delegationId"`
		StepIDs      []string `json:"stepIds"`
		Delegation   struct {
			ChainID string `json:"chainId"`
		} `json:"delegation"`
	}
	_ = json.Unmarshal(wCreate.Body.Bytes(), &created)

	scopeSessID := "sess-scope-" + plazaNewID()[:8]
	wPatch := delegationDo(t, s, http.MethodPatch, "/api/internal/plaza/delegation-steps/"+created.StepIDs[0], map[string]any{
		"status":         "completed",
		"scopeSessionId": scopeSessID,
		"a2aTaskId":      "task-123",
		"a2aContextId":   "ctx-456",
		"outputSummary":  "done",
	})
	if wPatch.Code != http.StatusOK {
		t.Fatalf("patch step: %d %s", wPatch.Code, wPatch.Body.String())
	}

	pyContent := base64.StdEncoding.EncodeToString([]byte("def stats(s): return len(s)\n"))
	wArt := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/"+created.DelegationID+"/artifacts", map[string]any{
		"stepId": created.StepIDs[0],
		"items": []map[string]any{{
			"filename":      "text_stats.py",
			"relPath":       "text_stats.py",
			"contentType":   "text/x-python",
			"contentBase64": pyContent,
		}},
	})
	if wArt.Code != http.StatusOK {
		t.Fatalf("save artifacts: %d %s", wArt.Code, wArt.Body.String())
	}
	wChain := delegationDo(t, s, http.MethodGet, "/api/internal/plaza/delegation-chains/"+created.Delegation.ChainID+"/artifacts", nil)
	if wChain.Code != http.StatusOK {
		t.Fatalf("list chain artifacts: %d %s", wChain.Code, wChain.Body.String())
	}
	var chainOut struct {
		Items []delegationArtifactRow `json:"items"`
	}
	_ = json.Unmarshal(wChain.Body.Bytes(), &chainOut)
	if len(chainOut.Items) != 1 || chainOut.Items[0].Filename != "text_stats.py" || chainOut.Items[0].SHA256 == "" || chainOut.Items[0].ContentBase64 != pyContent {
		t.Fatalf("unexpected chain artifacts: %+v", chainOut.Items)
	}

	// 3. Background tool approval (Ruling #3):
	// Under default auto_review: always_ask -> deny; always_allow -> allow; hardBoundary -> deny.
	wAskDeny := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/tool-approval/evaluate-background", map[string]any{
		"sessionId": scopeSessID,
		"toolName":  "custom_mcp__write",
		"policy":    "always_ask",
	})
	var dec map[string]any
	_ = json.Unmarshal(wAskDeny.Body.Bytes(), &dec)
	if dec["decision"] != "deny" {
		t.Fatalf("expected deny for always_ask in auto_review background, got %v", dec)
	}

	// Under run_all: non-hard-boundary always_ask -> allow; hardBoundary -> still deny.
	_, _ = s.db.Pool.Exec(ctx, `INSERT INTO cp.user_tool_approval_settings (user_id, mode, updated_at) VALUES ($1,'run_all',NOW())
 ON CONFLICT (user_id) DO UPDATE SET mode='run_all'`, ownerID)
	wRunAll := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/tool-approval/evaluate-background", map[string]any{
		"sessionId": scopeSessID,
		"toolName":  "custom_mcp__write",
		"policy":    "always_ask",
	})
	dec = nil
	_ = json.Unmarshal(wRunAll.Body.Bytes(), &dec)
	if dec["decision"] != "allow" {
		t.Fatalf("expected allow for non-hard-boundary tool under run_all, got %v", dec)
	}
	wHard := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/tool-approval/evaluate-background", map[string]any{
		"sessionId":    scopeSessID,
		"toolName":     "delete_bot",
		"policy":       "always_ask",
		"hardBoundary": true,
	})
	dec = nil
	_ = json.Unmarshal(wHard.Body.Bytes(), &dec)
	if dec["decision"] != "deny" {
		t.Fatalf("expected deny for hardBoundary even under run_all, got %v", dec)
	}
}

func TestBotDelegationA2A_AuthorizeWakeNamespaceAndCrossUserDenied(t *testing.T) {
	s := delegationTestServer(t)
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()

	sharedBot := "44444444-4444-4444-8444-444444444444"
	aliceBot := "55555555-5555-4555-8555-555555555555"
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status, labels) VALUES
		($1, 'default', 'default', 'demo-coord-wk', 'Demo-协调员', '协调员', 'active', '{}'::jsonb),
		($2, 'default', 'default', 'alice-priv-wk', 'Alice私有', '私有', 'active', '{"plaza.visibility":"private","plaza.owner_id":"alice"}'::jsonb)
		ON CONFLICT (id) DO NOTHING`, sharedBot, aliceBot)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels = '{"plaza.visibility":"private","plaza.owner_id":"admin"}'::jsonb WHERE id::text=$1`, sharedBot)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO sessions (session_id, owner_id, agent_id, environment_id, status, version, created_at, updated_at) VALUES
		('sess-ns-shared-wk', 'namespace:default:default', $1, 'env-1', 'idle', 1, $3, $3),
		('sess-ns-alice-wk', 'namespace:default:default', $2, 'env-1', 'idle', 1, $3, $3),
		('sess-alice-direct-wk', 'alice', $2, 'env-1', 'idle', 1, $3, $3)
		ON CONFLICT (session_id) DO NOTHING`, sharedBot, aliceBot, now)
	if err != nil {
		t.Fatal(err)
	}

	// 1. admin waking namespace:default:default session for visible shared Bot -> 200 ALLOWED
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations (id, chain_id, user_id, coordinator_bot_id, origin_session_id, status, wake_state)
		VALUES ('dlg-ns-ok-wk', 'dlg-ns-ok-wk', 'admin', $1, 'sess-ns-shared-wk', 'waking', 'pending')
		ON CONFLICT (id) DO NOTHING`, sharedBot)
	if err != nil {
		t.Fatal(err)
	}
	w1 := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/dlg-ns-ok-wk/authorize-wake", map[string]any{})
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200 for authorized namespace wake, got %d: %s", w1.Code, w1.Body.String())
	}
	var resp1 struct {
		Authorized     bool   `json:"authorized"`
		SessionOwnerID string `json:"sessionOwnerId"`
		UserID         string `json:"userId"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	if !resp1.Authorized || resp1.SessionOwnerID != "namespace:default:default" || resp1.UserID != "admin" {
		t.Fatalf("unexpected authorize-wake response: %+v", resp1)
	}

	// 2. bob trying to wake alice's private bot namespace session -> 403 DENIED
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations (id, chain_id, user_id, coordinator_bot_id, origin_session_id, status, wake_state)
		VALUES ('dlg-ns-deny-wk', 'dlg-ns-deny-wk', 'bob', $1, 'sess-ns-alice-wk', 'waking', 'pending')
		ON CONFLICT (id) DO NOTHING`, aliceBot)
	if err != nil {
		t.Fatal(err)
	}
	w2 := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/dlg-ns-deny-wk/authorize-wake", map[string]any{})
	if w2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for unauthorized private bot namespace wake, got %d: %s", w2.Code, w2.Body.String())
	}

	// 3. bob trying to wake alice's direct user-owned session -> 403 DENIED
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations (id, chain_id, user_id, coordinator_bot_id, origin_session_id, status, wake_state)
		VALUES ('dlg-dir-deny-wk', 'dlg-dir-deny-wk', 'bob', $1, 'sess-alice-direct-wk', 'waking', 'pending')
		ON CONFLICT (id) DO NOTHING`, aliceBot)
	if err != nil {
		t.Fatal(err)
	}
	w3 := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/dlg-dir-deny-wk/authorize-wake", map[string]any{})
	if w3.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-user direct session wake, got %d: %s", w3.Code, w3.Body.String())
	}
}

func TestBotDelegationA2A_WakeMaxAttemptsStopsAt5(t *testing.T) {
	s := delegationTestServer(t)
	ensureDelegationRuntimeTables(t, s)
	ctx := context.Background()

	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.plaza_dispatch_queue`)
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations (id, chain_id, user_id, coordinator_bot_id, origin_session_id, status, wake_state)
		VALUES ('dlg-max5-wk', 'dlg-max5-wk', 'admin', 'bot-coord', 'sess-origin-max5', 'running', 'none')
		ON CONFLICT (id) DO UPDATE SET status='running', wake_state='none'`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegation_steps (id, delegation_id, seq, target_bot_id, target_bot_name, status, task_text)
		VALUES ('dls-max5-wk-1', 'dlg-max5-wk', 1, 'bot-dev', 'dev', 'completed', 't1')
		ON CONFLICT (id) DO UPDATE SET status='completed'`)
	if err != nil {
		t.Fatal(err)
	}

	mw := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/delegations/dlg-max5-wk/maybe-wake", map[string]any{})
	if mw.Code != http.StatusOK {
		t.Fatalf("maybe-wake failed: %d %s", mw.Code, mw.Body.String())
	}

	var qid string
	var maxAttempts int
	err = s.db.Pool.QueryRow(ctx, `SELECT id, max_attempts FROM cp.plaza_dispatch_queue WHERE kind='delegation_wake' AND payload_json->>'delegation_id'='dlg-max5-wk'`).Scan(&qid, &maxAttempts)
	if err != nil {
		t.Fatalf("wake queue item not found: %v", err)
	}
	if maxAttempts != 5 {
		t.Fatalf("expected delegation_wake max_attempts=5, got %d", maxAttempts)
	}

	for i := 1; i <= 5; i++ {
		cw := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{"lease_ms": 60000})
		if cw.Code != http.StatusOK {
			t.Fatalf("claim %d failed: %d %s", i, cw.Code, cw.Body.String())
		}
		var claimResp struct {
			Item *struct {
				ID       string `json:"id"`
				Attempts int    `json:"attempts"`
			} `json:"item"`
		}
		_ = json.Unmarshal(cw.Body.Bytes(), &claimResp)
		if claimResp.Item == nil || claimResp.Item.ID != qid {
			t.Fatalf("attempt %d: expected item %s, got %+v", i, qid, claimResp.Item)
		}
		rw := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/"+qid+"/retry", map[string]any{
			"delay_ms": 0,
			"error":    "simulated transient wake error",
		})
		if rw.Code != http.StatusOK {
			t.Fatalf("retry %d failed: %d %s", i, rw.Code, rw.Body.String())
		}
		var retryResp map[string]any
		_ = json.Unmarshal(rw.Body.Bytes(), &retryResp)
		if i < 5 && retryResp["status"] != "pending" {
			t.Fatalf("attempt %d: expected pending, got %+v", i, retryResp)
		}
		if i == 5 && retryResp["status"] != "dead_letter" {
			t.Fatalf("attempt 5: expected dead_letter, got %+v", retryResp)
		}
	}

	cw6 := delegationDo(t, s, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{"lease_ms": 60000})
	var claim6 struct {
		Item *struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	_ = json.Unmarshal(cw6.Body.Bytes(), &claim6)
	if claim6.Item != nil && claim6.Item.ID == qid {
		t.Fatalf("expected item %s to stop after max_attempts=5 dead_letter", qid)
	}
}

func TestBotDelegationA2A_PublicBotDelegationsReturnsCoordinatorAndChildSteps(t *testing.T) {
	s := delegationTestServer(t)
	ctx := context.Background()

	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations
		(id, chain_id, user_id, coordinator_bot_id, origin_session_id, title, status, round_no, max_rounds)
		VALUES ('dlg-pub-1', 'dlg-pub-1', 'user-a', 'bot-coord-1', 'sess-coord-1', '中文统计任务', 'completed', 1, 6)`)
	if err != nil {
		t.Fatalf("insert delegation: %v", err)
	}
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegation_steps
		(id, delegation_id, seq, target_bot_id, target_bot_name, role, status, scope_session_id, task_text, output_summary, duration_ms)
		VALUES ('step-pub-1', 'dlg-pub-1', 1, 'bot-testops-1', 'Demo-测试运维', 'reviewer', 'completed', 'sess-child-1', '运行单测', '42/42 PASSED', 12300)`)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}

	// Coordinator sees the delegation
	itemsCoord, err := s.listDelegations(ctx,
		"user_id=$1 AND (coordinator_bot_id=$2 OR EXISTS (SELECT 1 FROM cp.bot_delegation_steps s WHERE s.delegation_id = cp.bot_delegations.id AND s.target_bot_id=$2))",
		"user-a", "bot-coord-1")
	if err != nil || len(itemsCoord) != 1 {
		t.Fatalf("coordinator expected 1 delegation, got %d err=%v", len(itemsCoord), err)
	}
	// Child bot (Demo-测试运维) ALSO sees the delegation & its step!
	itemsChild, err := s.listDelegations(ctx,
		"user_id=$1 AND (coordinator_bot_id=$2 OR EXISTS (SELECT 1 FROM cp.bot_delegation_steps s WHERE s.delegation_id = cp.bot_delegations.id AND s.target_bot_id=$2))",
		"user-a", "bot-testops-1")
	if err != nil || len(itemsChild) != 1 || len(itemsChild[0].Steps) != 1 || itemsChild[0].Steps[0].OutputSummary != "42/42 PASSED" {
		t.Fatalf("child bot expected delegation execution record, got %+v err=%v", itemsChild, err)
	}
	// Other user cannot see user-a's delegations
	itemsOther, err := s.listDelegations(ctx,
		"user_id=$1 AND (coordinator_bot_id=$2 OR EXISTS (SELECT 1 FROM cp.bot_delegation_steps s WHERE s.delegation_id = cp.bot_delegations.id AND s.target_bot_id=$2))",
		"user-b", "bot-testops-1")
	if err != nil || len(itemsOther) != 0 {
		t.Fatalf("other user must see 0 delegations, got %d err=%v", len(itemsOther), err)
	}
}
