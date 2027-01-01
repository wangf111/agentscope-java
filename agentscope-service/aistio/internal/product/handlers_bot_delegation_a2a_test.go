package product

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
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
