package product

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

type retryAndSelfMockRunner struct {
	mockDWSRunner
	getSelfRes        dwsavatar.SelfIdentity
	getSelfCalls      atomic.Int32
	queryFailAttempts int32
	queryCalls        atomic.Int32
}

func (m *retryAndSelfMockRunner) GetSelf(_ context.Context, _ dwsavatar.UserDirs) (dwsavatar.SelfIdentity, error) {
	m.getSelfCalls.Add(1)
	return m.getSelfRes, nil
}

func (m *retryAndSelfMockRunner) QuerySendStatus(_ context.Context, _ dwsavatar.UserDirs, openTaskID string) (dwsavatar.SendMessageResult, error) {
	n := m.queryCalls.Add(1)
	if n <= m.queryFailAttempts {
		return dwsavatar.SendMessageResult{OpenTaskID: openTaskID}, nil
	}
	return dwsavatar.SendMessageResult{
		OpenTaskID:    openTaskID,
		OpenMessageID: fmt.Sprintf("omid-retried-%s-%d", openTaskID, n),
	}, nil
}

func TestDWSPersonalAvatar_SelfChat_TargetSelection_Backfill_And_QueryRetry(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	aliceID := shortID("u-dws-sc-")
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0) ON CONFLICT DO NOTHING", aliceID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.enterprise_user_roles(user_id,role) VALUES($1,'member') ON CONFLICT DO NOTHING", aliceID); err != nil {
		t.Fatal(err)
	}

	runner := &retryAndSelfMockRunner{
		mockDWSRunner: mockDWSRunner{
			available: true,
			authRes: dwsavatar.AuthStatusResult{
				Authenticated: true,
				CorpID:        "ding-corp-sc",
				UserID:        "staff-sc-1",
			},
		},
		getSelfRes: dwsavatar.SelfIdentity{
			CorpID:         "ding-corp-sc",
			UserID:         "staff-sc-1",
			OpenDingTalkID: "D100200300",
			DisplayName:    "自聊测试号",
		},
		queryFailAttempts: 2, // 1st & 2nd query return empty OpenMessageID, 3rd succeeds
	}
	mgr := dwsavatar.NewManager(runner, t.TempDir())
	defer mgr.Close()

	cfg := DefaultConfig()
	cfg.InternalToken = "dws-sc-tok"
	s := &Server{
		db:                  db,
		cfg:                 cfg,
		vaultKey:            vaultKey("dws-vault-master-key", "jwt-secret"),
		dwsAvatarManager:    mgr,
		dwsQueryRetryDelays: []time.Duration{5 * time.Millisecond, 5 * time.Millisecond},
		dwsBotReplyFn: func(_ context.Context, _ string, route DWSEventRouteDTO, ev dwsavatar.InboundEvent) (string, error) {
			return fmt.Sprintf("Echo(%s):%s", route.TargetAgentName, ev.Content), nil
		},
	}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{Store: st})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	p := r.Group("/api/internal/plaza")
	s.registerDWSAvatarRoutes(p)

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "/api/internal/plaza"+path, reader)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Builder-Internal-Token", "dws-sc-tok")
		req.Header.Set("X-Builder-Real-Actor", aliceID)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Seed legacy connected account with missing open_dingtalk_id & display_name -> verify auto-backfill on GET /account
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_avatar_accounts (owner_user_id, status, corp_id, dingtalk_user_id, open_dingtalk_id, display_name)
		VALUES ($1, 'connected', 'ding-corp-sc', 'staff-sc-1', '', '')
	`, aliceID); err != nil {
		t.Fatal(err)
	}
	w := doReq("GET", "/dws-avatar/account", nil)
	if w.Code != 200 {
		t.Fatalf("GET /account failed: %d %s", w.Code, w.Body.String())
	}
	var acctResp struct {
		Account DWSAccountDTO `json:"account"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &acctResp)
	if acctResp.Account.OpenDingTalkID != "D100200300" || acctResp.Account.DisplayName != "自聊测试号" {
		t.Fatalf("expected auto-backfilled identity, got: %+v", acctResp.Account)
	}
	if acctResp.Account.AllowSelfChatTest {
		t.Fatal("expected AllowSelfChatTest default false")
	}

	// Verify startup RestoreConnectedDWSAccounts also restores listeners
	s.RestoreConnectedDWSAccounts(ctx)
	if !mgr.IsListening(aliceID) {
		t.Fatal("expected RestoreConnectedDWSAccounts to start listeners for connected account")
	}

	// Create direct_reply route covering both o2o_all and at_me
	w = doReq("POST", "/dws-avatar/routes", map[string]any{
		"name":            "自聊测试直回",
		"enabled":         true,
		"priority":        10,
		"triggerSource":   "both",
		"scheduleMode":    "always",
		"targetAgentId":   "bot-sc-1",
		"targetAgentName": "测试助手",
		"actionMode":      "direct_reply",
		"aiFlagPolicy":    "downgrade_to_draft",
	})
	if w.Code != 201 {
		t.Fatalf("create route failed: %d %s", w.Code, w.Body.String())
	}

	// Set maxConsecutiveReplies = 2 for fast circuit breaker test, keep allowSelfChatTest = false first
	w = doReq("PUT", "/dws-avatar/account/settings", map[string]any{
		"maxConsecutiveReplies": 2,
		"allowSelfChatTest":     false,
	})
	if w.Code != 200 {
		t.Fatalf("update settings failed: %d %s", w.Code, w.Body.String())
	}

	baseTime := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

	// 2. Switch OFF: owner self o2o_all message -> muted (owner_manual_message)
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-off-1", MessageID: "msg-sc-off-1", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "测试关开关",
		},
		"now": baseTime.Format(time.RFC3339),
	})
	var resOff DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resOff)
	if resOff.Decision != "muted" || resOff.Reason != "owner_manual_message" {
		t.Fatalf("expected owner_manual_message when switch is off, got: %+v", resOff)
	}

	// 3. Turn switch ON
	w = doReq("PUT", "/dws-avatar/account/settings", map[string]any{
		"allowSelfChatTest": true,
	})
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"allowSelfChatTest":true`)) {
		t.Fatalf("enable allowSelfChatTest failed: %d %s", w.Code, w.Body.String())
	}

	// 4. Switch ON: group (@me) owner message must STILL mute (never bypass group anti-hijack)
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-grp-1", MessageID: "msg-sc-grp-1", TriggerSource: "at_me",
			ConversationID: "cid-grp-1", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "@我 群里自己说话",
		},
		"now": baseTime.Add(1 * time.Minute).Format(time.RFC3339),
	})
	var resGrp DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resGrp)
	if resGrp.Decision != "muted" || resGrp.Reason != "owner_manual_message" {
		t.Fatalf("expected group self message to stay muted, got: %+v", resGrp)
	}

	// 5. Switch ON: owner self o2o_all message -> direct_reply + query-send-status retry succeeds + 1:1 target params
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-on-1", MessageID: "msg-sc-on-1", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "自聊第一句",
		},
		"now": baseTime.Add(2 * time.Minute).Format(time.RFC3339),
	})
	var resOn1 DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resOn1)
	if resOn1.Decision != "replied" || resOn1.OpenMessageID == "" {
		t.Fatalf("expected self-chat replied with retried OpenMessageID, got: %+v", resOn1)
	}
	if runner.queryCalls.Load() != 3 {
		t.Fatalf("expected 3 query-send-status attempts (2 empty + 1 hit), got %d", runner.queryCalls.Load())
	}
	lastSent := runner.LastSent()
	if lastSent.IsGroup || lastSent.TargetOpenDingTalkID != "D100200300" || lastSent.TargetUserID != "staff-sc-1" {
		t.Fatalf("expected 1:1 target params on self-chat send, got: %+v", lastSent)
	}

	// 6. Guardrail #1: self_sent_receipt drops echo of bot's own sent OpenMessageID
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-echo", MessageID: resOn1.OpenMessageID, TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "Echo(测试助手):自聊第一句",
		},
		"now": baseTime.Add(2*time.Minute + 5*time.Second).Format(time.RFC3339),
	})
	var resEcho DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resEcho)
	if resEcho.Decision != "dropped" || resEcho.Reason != "self_sent_receipt" {
		t.Fatalf("expected self_sent_receipt drop, got: %+v", resEcho)
	}

	// 7. Guardrail #2: AI-tagged message in self-chat -> hard drop (self_chat_ai_flag_drop)
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-ai", MessageID: "msg-sc-ai", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "AI回声", MessageAiSendFlag: "openClaw",
		},
		"now": baseTime.Add(2*time.Minute + 10*time.Second).Format(time.RFC3339),
	})
	var resAI DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resAI)
	if resAI.Decision != "dropped" || resAI.Reason != "self_chat_ai_flag_drop" {
		t.Fatalf("expected self_chat_ai_flag_drop, got: %+v", resAI)
	}

	// 8. Guardrail #3: duplicate event -> duplicate_event
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-on-1", MessageID: "msg-sc-on-1", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "自聊第一句",
		},
		"now": baseTime.Add(2*time.Minute + 15*time.Second).Format(time.RFC3339),
	})
	var resDup DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resDup)
	if resDup.Decision != "dropped" || resDup.Reason != "duplicate_event" {
		t.Fatalf("expected duplicate_event drop, got: %+v", resDup)
	}

	// 9. Guardrail #4: 2nd reply succeeds, 3rd triggers circuit breaker (maxConsecutiveReplies=2), 4th skips
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-on-2", MessageID: "msg-sc-on-2", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "自聊第二句",
		},
		"now": baseTime.Add(3 * time.Minute).Format(time.RFC3339),
	})
	var resOn2 DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resOn2)
	if resOn2.Decision != "replied" {
		t.Fatalf("expected 2nd self-chat reply, got: %+v", resOn2)
	}

	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-sc-on-3", MessageID: "msg-sc-on-3", TriggerSource: "o2o_all",
			ConversationID: "cid-self-o2o", SenderOpenDingTalkID: "D100200300", SenderUserID: "staff-sc-1",
			Content: "自聊第三句触发熔断",
		},
		"now": baseTime.Add(4 * time.Minute).Format(time.RFC3339),
	})
	var resCB DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resCB)
	if resCB.Decision != "circuit_broken" || resCB.Reason != "max_consecutive_replies_reached" {
		t.Fatalf("expected circuit_broken on 3rd turn, got: %+v", resCB)
	}

	// 10. Group chat (@me) from another user -> IsGroup=true & ConversationID passed
	w = doReq("POST", "/dws-avatar/events/process", map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-grp-other-1", MessageID: "msg-grp-other-1", TriggerSource: "at_me",
			ConversationID: "cid-grp-other", SenderOpenDingTalkID: "D999888777", SenderUserID: "staff-other",
			Content: "@我 请看群消息",
		},
		"now": baseTime.Add(5 * time.Minute).Format(time.RFC3339),
	})
	var resGrpOther DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &resGrpOther)
	if resGrpOther.Decision != "replied" {
		t.Fatalf("expected group other user replied, got: %+v", resGrpOther)
	}
	grpSent := runner.LastSent()
	if !grpSent.IsGroup || grpSent.ConversationID != "cid-grp-other" {
		t.Fatalf("expected IsGroup=true and ConversationID=cid-grp-other, got: %+v", grpSent)
	}

	// Silence unused sync import guard if any
	var _ sync.Locker
}

func TestDWSAvatar_PureSelfChatGuard_TargetBuilder_And_QueryRetry(t *testing.T) {
	// 1. Self-chat guard matrix
	acctOff := DWSAccountDTO{OpenDingTalkID: "D-self", DingTalkUserID: "u-self", AllowSelfChatTest: false}
	acctOn := DWSAccountDTO{OpenDingTalkID: "D-self", DingTalkUserID: "u-self", AllowSelfChatTest: true}

	isSelf, allow := evaluateDWSSelfChatGuard(acctOff, dwsavatar.InboundEvent{TriggerSource: dwsavatar.TriggerO2OAll, SenderOpenDingTalkID: "D-self"})
	if !isSelf || allow {
		t.Fatalf("switch off must not allow self chat: isSelf=%v allow=%v", isSelf, allow)
	}
	isSelf, allow = evaluateDWSSelfChatGuard(acctOn, dwsavatar.InboundEvent{TriggerSource: dwsavatar.TriggerO2OAll, SenderOpenDingTalkID: "D-self"})
	if !isSelf || !allow {
		t.Fatalf("switch on + o2o_all must allow self chat: isSelf=%v allow=%v", isSelf, allow)
	}
	isSelf, allow = evaluateDWSSelfChatGuard(acctOn, dwsavatar.InboundEvent{TriggerSource: dwsavatar.TriggerAtMe, SenderOpenDingTalkID: "D-self"})
	if !isSelf || allow {
		t.Fatalf("switch on + group at_me must NOT allow self chat: isSelf=%v allow=%v", isSelf, allow)
	}
	isSelf, allow = evaluateDWSSelfChatGuard(acctOn, dwsavatar.InboundEvent{TriggerSource: dwsavatar.TriggerO2OAll, SenderOpenDingTalkID: "D-other", SenderUserID: "u-other"})
	if isSelf || allow {
		t.Fatalf("other sender must not be treated as self: isSelf=%v allow=%v", isSelf, allow)
	}

	// 2. Target builder
	o2oReq := buildDWSSendMessageRequest(dwsavatar.TriggerO2OAll, "cid-1", "D-peer", "u-peer", "hi", "idem-1")
	if o2oReq.IsGroup || o2oReq.TargetOpenDingTalkID != "D-peer" || o2oReq.TargetUserID != "u-peer" || o2oReq.ConversationID != "cid-1" || len(o2oReq.AtOpenDingTalkIDs) != 0 {
		t.Fatalf("unexpected o2o req: %+v", o2oReq)
	}
	grpReq := buildDWSSendMessageRequest(dwsavatar.TriggerAtMe, "cid-grp", "D-peer", "u-peer", "hi grp", "idem-2")
	if !grpReq.IsGroup || grpReq.ConversationID != "cid-grp" || len(grpReq.AtOpenDingTalkIDs) != 1 || grpReq.AtOpenDingTalkIDs[0] != "D-peer" {
		t.Fatalf("unexpected group req: %+v", grpReq)
	}

	// 3. QuerySendStatus retry backoff
	runner := &retryAndSelfMockRunner{queryFailAttempts: 2}
	dirs, err := dwsavatar.EnsureUserDirs(t.TempDir(), "u-pure-retry")
	if err != nil {
		t.Fatal(err)
	}
	msgID, _ := queryDWSMessageIDWithRetry(context.Background(), runner, dirs, "task-pure-1", []time.Duration{2 * time.Millisecond, 2 * time.Millisecond})
	if msgID == "" || runner.queryCalls.Load() != 3 {
		t.Fatalf("expected 3rd attempt to yield OpenMessageID, got msgID=%q calls=%d", msgID, runner.queryCalls.Load())
	}
}
