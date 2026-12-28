// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

func TestDWSBotReplyRuntime_BuildPrompt_AllThreeModes(t *testing.T) {
	route := DWSEventRouteDTO{TargetAgentID: "agent-qa", TargetAgentName: "答疑bot"}
	evO2O := dwsavatar.InboundEvent{
		TriggerSource: dwsavatar.TriggerO2OAll,
		SenderName:    "张三",
		Content:       "明天的周会改到几点？",
	}
	evGroup := dwsavatar.InboundEvent{
		TriggerSource: dwsavatar.TriggerAtMe,
		SenderName:    "李四",
		Content:       "请帮我确认发布清单",
	}

	pDirect := buildDWSBotPrompt(dwsavatar.ActionDirectReply, route, evO2O)
	if !strings.Contains(pDirect, "单聊") || !strings.Contains(pDirect, "张三") || !strings.Contains(pDirect, "明天的周会改到几点？") || !strings.Contains(pDirect, "直接输出发给对方的自然回复正文") {
		t.Fatalf("unexpected direct_reply prompt: %s", pDirect)
	}

	pDraft := buildDWSBotPrompt(dwsavatar.ActionDraftConfirm, route, evGroup)
	if !strings.Contains(pDraft, "群聊 @我") || !strings.Contains(pDraft, "李四") || !strings.Contains(pDraft, "请帮我确认发布清单") || !strings.Contains(pDraft, "建议回复正文") {
		t.Fatalf("unexpected draft_confirm prompt: %s", pDraft)
	}

	pSummary := buildDWSBotPrompt(dwsavatar.ActionSummaryOnly, route, evO2O)
	if !strings.Contains(pSummary, "简短的消息摘要") || !strings.Contains(pSummary, "不要使用直接回复对方的口吻") {
		t.Fatalf("unexpected summary_only prompt: %s", pSummary)
	}
}

func TestDWSBotReplyRuntime_AwaitEvents_FiltersProcessAndOldTurns(t *testing.T) {
	var pollCount atomic.Int32
	var sawToken, sawUser string
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/api/sessions/sess-1/events") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		sawToken = r.Header.Get("X-Builder-Internal-Token")
		sawUser = r.Header.Get("X-Builder-Internal-User")
		mu.Unlock()

		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		n := pollCount.Add(1)

		// Poll 1: returns an old-turn event (seq<=10, defensive test), user.message, thinking, tool_use,
		// intermediate pre-tool agent.message, and tool_result.
		var events []dwsSessionEventDTO
		if n == 1 {
			events = []dwsSessionEventDTO{
				{ID: "e-old", SessionID: "sess-1", Seq: 9, Type: "agent.message", Payload: map[string]any{"text": "旧轮次消息不应泄露"}},
				{ID: "e-11", SessionID: "sess-1", Seq: 11, Type: "user.message", Payload: map[string]any{"text": "prompt"}},
				{ID: "e-12", SessionID: "sess-1", Seq: 12, Type: "agent.thinking", Payload: map[string]any{"text": "内部思考过程"}},
				{ID: "e-13", SessionID: "sess-1", Seq: 13, Type: "agent.message", Payload: map[string]any{"text": "正在帮您查询日程..."}},
				{ID: "e-14", SessionID: "sess-1", Seq: 14, Type: "agent.tool_use", Payload: map[string]any{"name": "calendar_get"}},
				{ID: "e-15", SessionID: "sess-1", Seq: 15, Type: "agent.tool_result", Payload: map[string]any{"output": "14:00"}},
			}
		} else {
			if after < 15 {
				t.Errorf("expected second poll after>=15, got %d", after)
			}
			events = []dwsSessionEventDTO{
				{ID: "e-16", SessionID: "sess-1", Seq: 16, Type: "agent.thinking", Payload: map[string]any{"text": "整理最终答复"}},
				{ID: "e-17", SessionID: "sess-1", Seq: 17, Type: "agent.message", Payload: map[string]any{"text": "周会已确认改到明天下午 14:00，会议室 302。"}},
				{ID: "e-18", SessionID: "sess-1", Seq: 18, Type: "session.status_idle", Payload: map[string]any{}},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(events)
	}))
	defer srv.Close()

	s := &Server{
		cfg: Config{
			DataURL:       srv.URL,
			InternalToken: "tok-internal-test",
		},
		dwsBotReplyHTTPClient: srv.Client(),
	}

	reply, err := s.awaitDWSBotReplyFromDataPlane(context.Background(), "sess-1", "owner-bot", 10, 2*time.Second, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("awaitDWSBotReplyFromDataPlane failed: %v", err)
	}
	if reply != "周会已确认改到明天下午 14:00，会议室 302。" {
		t.Fatalf("expected clean final reply, got %q", reply)
	}
	mu.Lock()
	if sawToken != "tok-internal-test" || sawUser != "owner-bot" {
		t.Fatalf("unexpected internal auth headers: token=%q user=%q", sawToken, sawUser)
	}
	mu.Unlock()
}

func TestDWSBotReplyRuntime_ErrorCases_TimeoutSessionErrorRequiresActionEmpty(t *testing.T) {
	cases := []struct {
		name         string
		events       []dwsSessionEventDTO
		wantCategory string
	}{
		{
			name:         "timeout_no_terminal",
			events:       []dwsSessionEventDTO{{Seq: 2, Type: "agent.thinking", Payload: map[string]any{"text": "still thinking"}}},
			wantCategory: "timeout",
		},
		{
			name:         "session_error",
			events:       []dwsSessionEventDTO{{Seq: 2, Type: "session.error", Payload: map[string]any{"message": "upstream model 500"}}},
			wantCategory: "session_error",
		},
		{
			name:         "session_requires_action",
			events:       []dwsSessionEventDTO{{Seq: 2, Type: "session.requires_action", Payload: map[string]any{}}},
			wantCategory: "requires_action",
		},
		{
			name:         "session_status_terminated",
			events:       []dwsSessionEventDTO{{Seq: 2, Type: "session.status_terminated", Payload: map[string]any{}}},
			wantCategory: "session_terminated",
		},
		{
			name:         "empty_reply_on_idle",
			events:       []dwsSessionEventDTO{{Seq: 2, Type: "agent.thinking", Payload: map[string]any{"text": "only thinking"}}, {Seq: 3, Type: "session.status_idle"}},
			wantCategory: "empty_reply",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(tc.events)
			}))
			defer srv.Close()

			s := &Server{
				cfg:                   Config{DataURL: srv.URL, InternalToken: "tok-err"},
				dwsBotReplyHTTPClient: srv.Client(),
			}
			reply, err := s.awaitDWSBotReplyFromDataPlane(context.Background(), "sess-err", "owner-1", 1, 80*time.Millisecond, 15*time.Millisecond)
			if err == nil {
				t.Fatalf("expected error for %s, got reply=%q", tc.name, reply)
			}
			if strings.Contains(reply, "已收到您的消息") {
				t.Fatalf("must never fall back to echo template")
			}
			cat, summary := classifyDWSBotReplyError(err)
			if cat != tc.wantCategory || summary == "" {
				t.Fatalf("classifyDWSBotReplyError(%v) = (%q, %q), want category %q", err, cat, summary, tc.wantCategory)
			}
		})
	}
}

func TestDWSBotReplyRuntime_PerKeySerialization(t *testing.T) {
	s := &Server{}
	var active atomic.Int32
	var maxActive atomic.Int32
	var wg sync.WaitGroup

	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock := s.lockDWSSessionKey("dws|u1|cid1|agent1")
			defer unlock()
			cur := active.Add(1)
			for {
				prev := maxActive.Load()
				if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			active.Add(-1)
		}()
	}
	wg.Wait()
	if maxActive.Load() != 1 {
		t.Fatalf("expected strict serialization (maxActive=1), got %d", maxActive.Load())
	}
}

func TestDWSBotReplyRuntime_TimeoutConfig(t *testing.T) {
	s := &Server{}
	if got := s.resolveDWSBotReplyTimeout(); got != 120*time.Second {
		t.Fatalf("expected default 120s timeout, got %v", got)
	}
	t.Setenv("AISTIO_DWS_BOT_REPLY_TIMEOUT_MS", "45000")
	if got := s.resolveDWSBotReplyTimeout(); got != 45*time.Second {
		t.Fatalf("expected env 45s timeout, got %v", got)
	}
	s.dwsBotReplyTimeout = 5 * time.Second
	if got := s.resolveDWSBotReplyTimeout(); got != 5*time.Second {
		t.Fatalf("expected server override 5s timeout, got %v", got)
	}
}

func TestDWSBotReplyRuntime_EndToEnd_RealPath_FallbackSchemeA_And_IdentityBackfillAudit(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	botOwnerID := shortID("u-dws-botowner-")
	aliceID := shortID("u-dws-e2e-")
	agentID := shortID("ag-dws-e2e-")
	envID := shortID("env-dws-e2e-")

	for _, uid := range []string{botOwnerID, aliceID} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0) ON CONFLICT DO NOTHING", uid); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.enterprise_user_roles(user_id,role) VALUES($1,'member') ON CONFLICT DO NOTHING", uid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.environments(environment_id, owner_id, name, type, config_json, created_at, updated_at)
		VALUES($1, $2, 'default-env', 'local', '{}', 0, 0)
	`, envID, botOwnerID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.agents(agent_id, owner_id, name, head_version, default_environment_id, created_at, updated_at)
		VALUES($1, $2, '答疑bot', 1, $3, 0, 0)
	`, agentID, botOwnerID, envID); err != nil {
		t.Fatal(err)
	}

	// Mock data plane managing session events per sessionId.
	var dpMu sync.Mutex
	sessionEvents := make(map[string][]dwsSessionEventDTO)
	var failMode atomic.Bool
	var baselineFail500 atomic.Bool
	var postCount atomic.Int32
	var postedPrompts []string
	var seenSessionIDs []string

	dataPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) != 4 || parts[0] != "api" || parts[1] != "sessions" || parts[3] != "events" {
			http.NotFound(w, r)
			return
		}
		sid := parts[2]
		if r.Header.Get("X-Builder-Internal-User") != botOwnerID {
			http.Error(w, "wrong internal user", http.StatusForbidden)
			return
		}

		dpMu.Lock()
		defer dpMu.Unlock()

		switch r.Method {
		case http.MethodGet:
			afterStr := r.URL.Query().Get("after")
			if afterStr == "" && baselineFail500.Load() {
				http.Error(w, "baseline read failed", http.StatusInternalServerError)
				return
			}
			all := sessionEvents[sid]
			var out []dwsSessionEventDTO
			if afterStr == "" {
				out = append(out, all...)
			} else {
				after, _ := strconv.ParseInt(afterStr, 10, 64)
				for _, ev := range all {
					if ev.Seq > after {
						out = append(out, ev)
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		case http.MethodPost:
			var body struct {
				Events []struct {
					Type    string         `json:"type"`
					Payload map[string]any `json:"payload"`
				} `json:"events"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			prompt := ""
			if len(body.Events) > 0 {
				prompt, _ = body.Events[0].Payload["text"].(string)
			}
			postCount.Add(1)
			postedPrompts = append(postedPrompts, prompt)
			seenSessionIDs = append(seenSessionIDs, sid)
			nextSeq := int64(len(sessionEvents[sid])) + 1
			sessionEvents[sid] = append(sessionEvents[sid], dwsSessionEventDTO{
				ID: fmt.Sprintf("u-%d", nextSeq), SessionID: sid, Seq: nextSeq, Type: "user.message", Payload: map[string]any{"text": prompt},
			})
			if failMode.Load() {
				sessionEvents[sid] = append(sessionEvents[sid], dwsSessionEventDTO{
					ID: fmt.Sprintf("e-%d", nextSeq+1), SessionID: sid, Seq: nextSeq + 1, Type: "session.error", Payload: map[string]any{"message": "model backend unavailable"},
				})
			} else {
				sessionEvents[sid] = append(sessionEvents[sid],
					dwsSessionEventDTO{ID: fmt.Sprintf("t-%d", nextSeq+1), SessionID: sid, Seq: nextSeq + 1, Type: "agent.thinking", Payload: map[string]any{"text": "thinking..."}},
					dwsSessionEventDTO{ID: fmt.Sprintf("m-%d", nextSeq+2), SessionID: sid, Seq: nextSeq + 2, Type: "agent.message", Payload: map[string]any{"text": fmt.Sprintf("真实大模型答复 #%d", len(postedPrompts))}},
					dwsSessionEventDTO{ID: fmt.Sprintf("i-%d", nextSeq+3), SessionID: sid, Seq: nextSeq + 3, Type: "session.status_idle", Payload: map[string]any{}},
				)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("[]"))
		}
	}))
	defer dataPlane.Close()

	runner := &retryAndSelfMockRunner{
		mockDWSRunner: mockDWSRunner{
			available: true,
			authRes:   dwsavatar.AuthStatusResult{Authenticated: true, CorpID: "ding-e2e", UserID: "staff-e2e"},
		},
		getSelfRes: dwsavatar.SelfIdentity{
			CorpID:         "ding-e2e",
			UserID:         "staff-e2e",
			OpenDingTalkID: "D-E2E-999",
			DisplayName:    "实测员工",
		},
	}
	mgr := dwsavatar.NewManager(runner, t.TempDir())
	defer mgr.Close()

	cfg := DefaultConfig()
	cfg.InternalToken = "e2e-internal-tok"
	cfg.DataURL = dataPlane.URL

	// Production wiring: dwsBotReplyFn is deliberately nil!
	s := &Server{
		db:                      db,
		cfg:                     cfg,
		vaultKey:                vaultKey("dws-vault-master-key", "jwt-secret"),
		dwsAvatarManager:        mgr,
		dwsBotReplyTimeout:      3 * time.Second,
		dwsBotReplyPollInterval: 10 * time.Millisecond,
		dwsBotReplyHTTPClient:   dataPlane.Client(),
		dwsQueryRetryDelays:     []time.Duration{5 * time.Millisecond},
	}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{Store: st})

	// Seed connected account missing open_dingtalk_id & display_name -> verify backfill + sanitized audit
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_avatar_accounts (owner_user_id, status, corp_id, dingtalk_user_id, open_dingtalk_id, display_name)
		VALUES ($1, 'connected', 'ding-e2e', 'staff-e2e', '', '')
	`, aliceID); err != nil {
		t.Fatal(err)
	}
	acct, credsEnc, _, _, err := s.loadDWSAccount(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	backfilled := s.maybeBackfillDWSAccountIdentity(ctx, aliceID, acct, credsEnc)
	if backfilled.OpenDingTalkID != "D-E2E-999" || backfilled.DisplayName != "实测员工" {
		t.Fatalf("expected backfilled identity, got %+v", backfilled)
	}
	var auditDetail string
	if err := db.Pool.QueryRow(ctx, `
		SELECT detail_json::text FROM cp.dws_avatar_audit_logs
		WHERE owner_user_id = $1 AND event_type = 'identity_backfill'
		ORDER BY created_at DESC LIMIT 1
	`, aliceID).Scan(&auditDetail); err != nil {
		t.Fatalf("expected identity_backfill audit row: %v", err)
	}
	var auditFlags map[string]any
	if err := json.Unmarshal([]byte(auditDetail), &auditFlags); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if auditFlags["hasOpenDingTalkId"] != true || auditFlags["hasDisplayName"] != true || strings.Contains(auditDetail, "D-E2E-999") || strings.Contains(auditDetail, "实测员工") {
		t.Fatalf("identity_backfill audit must be sanitized booleans only, got: %s", auditDetail)
	}

	// Create direct_reply route pointing to real agentID
	routeID := shortID("rt-e2e-")
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_event_routes (id, owner_user_id, name, enabled, priority, trigger_source, action_mode, target_agent_id, target_agent_name, ai_flag_policy, schedule_mode)
		VALUES ($1, $2, 'real-bot-route', TRUE, 10, 'o2o_all', 'direct_reply', $3, '答疑bot', 'downgrade_to_draft', 'always')
	`, routeID, aliceID, agentID); err != nil {
		t.Fatal(err)
	}

	// Turn 1: real Bot direct_reply succeeds and sends clean agent.message
	res1, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID:              "ev-real-1",
		MessageID:            "msg-real-1",
		TriggerSource:        dwsavatar.TriggerO2OAll,
		ConversationID:       "cid-real-1",
		SenderOpenDingTalkID: "D-EXT-1",
		SenderName:           "外部同事",
		Content:              "请问报销流程怎么走？",
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.Decision != "replied" {
		t.Fatalf("expected decision=replied, got %+v", res1)
	}
	if len(runner.sentReqs) != 1 || runner.sentReqs[0].Content != "真实大模型答复 #1" {
		t.Fatalf("expected real Bot reply sent via DWS, got %+v", runner.sentReqs)
	}

	// Turn 2: same conversation reuses the exact same sessionId (multi-turn context preserved)
	res2, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID:              "ev-real-2",
		MessageID:            "msg-real-2",
		TriggerSource:        dwsavatar.TriggerO2OAll,
		ConversationID:       "cid-real-1",
		SenderOpenDingTalkID: "D-EXT-1",
		SenderName:           "外部同事",
		Content:              "需要发票原件吗？",
	}, time.Now().UTC())
	if err != nil || res2.Decision != "replied" {
		t.Fatalf("turn 2 failed: res=%+v err=%v", res2, err)
	}
	if len(seenSessionIDs) != 2 || seenSessionIDs[0] != seenSessionIDs[1] {
		t.Fatalf("expected multi-turn session reuse, got sessionIDs=%v", seenSessionIDs)
	}
	sharedSessionID := seenSessionIDs[0]

	// Session must be created under the target Bot's real cp.agents.owner_id with externalKey dws|owner|conv|agent.
	var sessOwner, sessAgent, sessExternalKey string
	if err := db.Pool.QueryRow(ctx, `SELECT owner_id, agent_id, COALESCE(external_key, '') FROM sessions WHERE session_id = $1`, sharedSessionID).Scan(&sessOwner, &sessAgent, &sessExternalKey); err != nil {
		t.Fatalf("load managed session row: %v", err)
	}
	wantKey := fmt.Sprintf("dws|%s|%s|%s", aliceID, "cid-real-1", agentID)
	if sessOwner != botOwnerID || sessAgent != agentID || sessExternalKey != wantKey {
		t.Fatalf("unexpected session binding: owner=%q agent=%q externalKey=%q (want owner=%q agent=%q key=%q)", sessOwner, sessAgent, sessExternalKey, botOwnerID, agentID, wantKey)
	}

	assertRealDraft := func(label, draftID, wantKind string, turn int) {
		t.Helper()
		var kind, status, suggested string
		if err := db.Pool.QueryRow(ctx, `SELECT kind, status, suggested_reply FROM cp.dws_avatar_drafts WHERE id = $1`, draftID).Scan(&kind, &status, &suggested); err != nil {
			t.Fatalf("%s: load draft: %v", label, err)
		}
		want := fmt.Sprintf("真实大模型答复 #%d", turn)
		if kind != wantKind || status != "pending" || suggested != want {
			t.Fatalf("%s: expected kind=%s pending suggested=%q, got kind=%s status=%s suggested=%q", label, wantKind, want, kind, status, suggested)
		}
	}

	// draft_confirm: real Bot suggested reply persisted, no external send, same session reused.
	if _, err := db.Pool.Exec(ctx, `UPDATE cp.dws_event_routes SET action_mode = 'draft_confirm' WHERE id = $1`, routeID); err != nil {
		t.Fatal(err)
	}
	sentBeforeDraft := len(runner.sentReqs)
	resDraft, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID: "ev-real-draft", MessageID: "msg-real-draft", TriggerSource: dwsavatar.TriggerO2OAll,
		ConversationID: "cid-real-1", SenderOpenDingTalkID: "D-EXT-1", SenderName: "外部同事", Content: "帮我拟一条回复",
	}, time.Now().UTC())
	if err != nil || resDraft.Decision != "draft" || resDraft.DraftID == "" {
		t.Fatalf("draft_confirm failed: res=%+v err=%v", resDraft, err)
	}
	assertRealDraft("draft_confirm", resDraft.DraftID, "draft", 3)
	if len(runner.sentReqs) != sentBeforeDraft {
		t.Fatalf("draft_confirm must not send externally")
	}
	dpMu.Lock()
	lastPrompt := postedPrompts[len(postedPrompts)-1]
	dpMu.Unlock()
	if !strings.Contains(lastPrompt, "建议回复正文") {
		t.Fatalf("draft_confirm prompt not used: %q", lastPrompt)
	}

	// summary_only: real Bot summary persisted as kind=summary, same session reused.
	if _, err := db.Pool.Exec(ctx, `UPDATE cp.dws_event_routes SET action_mode = 'summary_only' WHERE id = $1`, routeID); err != nil {
		t.Fatal(err)
	}
	resSummary, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID: "ev-real-summary", MessageID: "msg-real-summary", TriggerSource: dwsavatar.TriggerO2OAll,
		ConversationID: "cid-real-1", SenderOpenDingTalkID: "D-EXT-1", SenderName: "外部同事", Content: "请汇总一下这周的安排",
	}, time.Now().UTC())
	if err != nil || resSummary.Decision != "summary" || resSummary.DraftID == "" {
		t.Fatalf("summary_only failed: res=%+v err=%v", resSummary, err)
	}
	assertRealDraft("summary_only", resSummary.DraftID, "summary", 4)
	dpMu.Lock()
	lastPrompt = postedPrompts[len(postedPrompts)-1]
	allSameSession := true
	for _, sid := range seenSessionIDs {
		if sid != sharedSessionID {
			allSameSession = false
		}
	}
	nSessions := len(seenSessionIDs)
	dpMu.Unlock()
	if !strings.Contains(lastPrompt, "简短的消息摘要") {
		t.Fatalf("summary_only prompt not used: %q", lastPrompt)
	}
	if nSessions != 4 || !allSameSession {
		t.Fatalf("expected all 4 turns to reuse session %s, got %v", sharedSessionID, seenSessionIDs)
	}

	// Back to direct_reply for the failure-path turns.
	if _, err := db.Pool.Exec(ctx, `UPDATE cp.dws_event_routes SET action_mode = 'direct_reply' WHERE id = $1`, routeID); err != nil {
		t.Fatal(err)
	}

	// Turn 3: Scheme A fallback on Bot error -> NO external message sent, bot_reply_failed audit + pending draft created
	failMode.Store(true)
	sentBefore := len(runner.sentReqs)
	res3, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID:              "ev-real-3",
		MessageID:            "msg-real-3",
		TriggerSource:        dwsavatar.TriggerO2OAll,
		ConversationID:       "cid-real-1",
		SenderOpenDingTalkID: "D-EXT-1",
		SenderName:           "外部同事",
		Content:              "帮我查下审批进度",
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("turn 3 scheme A fallback returned err: %v", err)
	}
	if res3.Decision != "draft" || res3.Reason != "bot_reply_failed" || res3.DraftID == "" {
		t.Fatalf("expected scheme A draft fallback, got %+v", res3)
	}
	if len(runner.sentReqs) != sentBefore {
		t.Fatalf("scheme A must NEVER send external message on Bot failure; sent count changed %d -> %d", sentBefore, len(runner.sentReqs))
	}
	var draftSuggested string
	if err := db.Pool.QueryRow(ctx, "SELECT suggested_reply FROM cp.dws_avatar_drafts WHERE id = $1", res3.DraftID).Scan(&draftSuggested); err != nil {
		t.Fatalf("load fallback draft: %v", err)
	}
	if strings.Contains(draftSuggested, "已收到您的消息") || !strings.Contains(draftSuggested, "自动直回降级") {
		t.Fatalf("unexpected fallback draft suggested_reply: %q", draftSuggested)
	}
	var failAuditCount int
	if err := db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM cp.dws_avatar_audit_logs WHERE owner_user_id = $1 AND event_type = 'bot_reply_failed'", aliceID).Scan(&failAuditCount); err != nil || failAuditCount < 1 {
		t.Fatalf("expected bot_reply_failed audit row, count=%d err=%v", failAuditCount, err)
	}
	// Turn 4: baseline GET returns 500 -> must abort before posting, never reuse old-turn reply,
	// and follow Scheme A (no external send, bot_reply_failed audit, pending draft).
	failMode.Store(false)
	baselineFail500.Store(true)
	postsBefore := postCount.Load()
	sentBefore = len(runner.sentReqs)
	res4, err := s.processDWSInboundEvent(ctx, aliceID, dwsavatar.InboundEvent{
		EventID: "ev-real-4", MessageID: "msg-real-4", TriggerSource: dwsavatar.TriggerO2OAll,
		ConversationID: "cid-real-1", SenderOpenDingTalkID: "D-EXT-1", SenderName: "外部同事", Content: "基线读取失败场景",
	}, time.Now().UTC())
	baselineFail500.Store(false)
	if err != nil {
		t.Fatalf("turn 4 baseline failure returned err: %v", err)
	}
	if res4.Decision != "draft" || res4.Reason != "bot_reply_failed" || res4.DraftID == "" {
		t.Fatalf("expected scheme A draft fallback on baseline failure, got %+v", res4)
	}
	if postCount.Load() != postsBefore {
		t.Fatalf("baseline failure must abort before posting wake event: posts %d -> %d", postsBefore, postCount.Load())
	}
	if len(runner.sentReqs) != sentBefore {
		t.Fatalf("baseline failure must NEVER send external message")
	}
	if err := db.Pool.QueryRow(ctx, "SELECT suggested_reply FROM cp.dws_avatar_drafts WHERE id = $1", res4.DraftID).Scan(&draftSuggested); err != nil {
		t.Fatalf("load baseline-failure draft: %v", err)
	}
	if !strings.Contains(draftSuggested, "读取目标 Bot 会话事件基线失败") || strings.Contains(draftSuggested, "真实大模型答复") {
		t.Fatalf("unexpected baseline-failure draft suggested_reply: %q", draftSuggested)
	}
	var baselineAudit string
	if err := db.Pool.QueryRow(ctx, `SELECT detail_json::text FROM cp.dws_avatar_audit_logs WHERE owner_user_id = $1 AND event_type = 'bot_reply_failed' ORDER BY created_at DESC LIMIT 1`, aliceID).Scan(&baselineAudit); err != nil {
		t.Fatalf("expected bot_reply_failed audit: %v", err)
	}
	var baselineFlags map[string]any
	if err := json.Unmarshal([]byte(baselineAudit), &baselineFlags); err != nil {
		t.Fatalf("decode baseline audit: %v", err)
	}
	if baselineFlags["errorCategory"] != "baseline_unavailable" {
		t.Fatalf("expected baseline_unavailable audit category, got %s", baselineAudit)
	}
}

func TestDWSBotReplyRuntime_BaselineReadFailureReturnsError(t *testing.T) {
	t.Run("http_500", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		defer srv.Close()
		s := &Server{cfg: Config{DataURL: srv.URL, InternalToken: "tok"}, dwsBotReplyHTTPClient: srv.Client()}
		seq, err := s.loadDWSBaselineSeq(context.Background(), "sess-b", "owner-b")
		if err == nil || seq != 0 {
			t.Fatalf("expected baseline error, got seq=%d err=%v", seq, err)
		}
		if cat, _ := classifyDWSBotReplyError(err); cat != "baseline_unavailable" {
			t.Fatalf("expected baseline_unavailable, got %q (%v)", cat, err)
		}
	})
	t.Run("connection_failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		client := srv.Client()
		url := srv.URL
		srv.Close()
		s := &Server{cfg: Config{DataURL: url, InternalToken: "tok"}, dwsBotReplyHTTPClient: client}
		_, err := s.loadDWSBaselineSeq(context.Background(), "sess-b", "owner-b")
		if err == nil {
			t.Fatalf("expected connection failure error")
		}
		if cat, _ := classifyDWSBotReplyError(err); cat != "baseline_unavailable" {
			t.Fatalf("expected baseline_unavailable, got %q (%v)", cat, err)
		}
	})
	t.Run("ok_returns_max_seq", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode([]dwsSessionEventDTO{{Seq: 3}, {Seq: 7}, {Seq: 5}})
		}))
		defer srv.Close()
		s := &Server{cfg: Config{DataURL: srv.URL, InternalToken: "tok"}, dwsBotReplyHTTPClient: srv.Client()}
		seq, err := s.loadDWSBaselineSeq(context.Background(), "sess-b", "owner-b")
		if err != nil || seq != 7 {
			t.Fatalf("expected seq 7, got %d err=%v", seq, err)
		}
	})
}

// TestDWSIdentityBackfill_ExecRunnerStderrNoise_RestorePersistsPG drives the real
// ExecDWSRunner against a fake dws executable that writes stderr noise, through
// RestoreConnectedDWSAccounts, and asserts PG persistence plus sanitized audit.
func TestDWSIdentityBackfill_ExecRunnerStderrNoise_RestorePersistsPG(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	ownerID := shortID("u-dws-exec-")
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0) ON CONFLICT DO NOTHING", ownerID); err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	argsLog := filepath.Join(binDir, "args.log")
	fake := filepath.Join(binDir, "fake-dws")
	script := `#!/usr/bin/env bash
printf '%s\n' "$*" >> "` + argsLog + `"
if [[ "$1" == "--version" ]]; then
  echo 'dws v1.0.74-fake'
  exit 0
fi
if [[ "$1" == "auth" && "$2" == "status" ]]; then
  echo '[warn] stderr notice before status' >&2
  echo '{"authenticated":true,"corp_id":"ding-exec","user_id":"staff-exec","user_name":"状态姓名"}'
  exit 0
fi
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-self" ]]; then
  echo '[info] stderr noise from get-self' >&2
  echo 'NOTICE: loading profile'
  echo '{"ok":true,"result":[{"orgEmployeeModel":{"openDingTalkId":"D-EXEC-4242","orgUserName":"通讯录姓名","userId":"staff-exec","corpId":"ding-exec"}}]}'
  exit 0
fi
if [[ "$1" == "event" && "$2" == "consume" ]]; then
  echo '[event] ready' >&2
  trap 'exit 0' TERM
  while true; do sleep 0.2 & wait $!; done
fi
exit 1
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := dwsavatar.NewManager(dwsavatar.NewExecDWSRunner(fake), t.TempDir())
	defer mgr.Close()

	s := &Server{
		db:               db,
		cfg:              DefaultConfig(),
		vaultKey:         vaultKey("dws-vault-master-key", "jwt-secret"),
		dwsAvatarManager: mgr,
	}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{Store: st})

	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_avatar_accounts (owner_user_id, status, corp_id, dingtalk_user_id, open_dingtalk_id, display_name)
		VALUES ($1, 'connected', 'ding-exec', 'staff-exec', '', '')
	`, ownerID); err != nil {
		t.Fatal(err)
	}

	s.RestoreConnectedDWSAccounts(ctx)
	mgr.StopOwnerListeners(ownerID)

	var openID, displayName string
	if err := db.Pool.QueryRow(ctx, `SELECT open_dingtalk_id, display_name FROM cp.dws_avatar_accounts WHERE owner_user_id = $1`, ownerID).Scan(&openID, &displayName); err != nil {
		t.Fatal(err)
	}
	if openID != "D-EXEC-4242" || displayName != "状态姓名" {
		t.Fatalf("expected persisted identity from real ExecDWSRunner, got open=%q name=%q", openID, displayName)
	}
	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawArgs), "contact user get-self -f json") {
		t.Fatalf("expected fake dws get-self invocation, got: %s", string(rawArgs))
	}
	var detail string
	if err := db.Pool.QueryRow(ctx, `
		SELECT detail_json::text FROM cp.dws_avatar_audit_logs
		WHERE owner_user_id = $1 AND event_type = 'identity_backfill'
		ORDER BY created_at DESC LIMIT 1
	`, ownerID).Scan(&detail); err != nil {
		t.Fatalf("expected identity_backfill audit row: %v", err)
	}
	var auditFlags map[string]any
	if err := json.Unmarshal([]byte(detail), &auditFlags); err != nil {
		t.Fatalf("decode audit detail: %v", err)
	}
	if auditFlags["hasOpenDingTalkId"] != true || auditFlags["hasDisplayName"] != true || strings.Contains(detail, "D-EXEC-4242") || strings.Contains(detail, "状态姓名") || strings.Contains(detail, "通讯录姓名") {
		t.Fatalf("identity_backfill audit must contain booleans only, got: %s", detail)
	}
}
