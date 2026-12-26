package product

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

type mockDWSRunner struct {
	available   bool
	loginDoneCh chan error
	authRes     dwsavatar.AuthStatusResult

	mu          sync.Mutex
	sentReqs    []dwsavatar.SendMessageRequest
	sendSeq     atomic.Int32
	listenCount atomic.Int32
}

func (m *mockDWSRunner) CheckBinary(_ context.Context) dwsavatar.BinaryStatus {
	if !m.available {
		return dwsavatar.BinaryStatus{
			Available: false,
			Message:   "未检测到 dws CLI（测试降级态）",
		}
	}
	return dwsavatar.BinaryStatus{
		Available:  true,
		BinaryPath: "/mock/bin/dws",
		Version:    "dws v1.0.74-mock",
		Message:    "dws CLI 已就绪（dws v1.0.74-mock）",
	}
}

func (m *mockDWSRunner) StartDeviceLogin(_ context.Context, dirs dwsavatar.UserDirs, _ string) (*dwsavatar.DeviceLoginProcess, error) {
	if !m.available {
		return nil, dwsavatar.ErrDWSUnavailable
	}
	_ = os.WriteFile(filepath.Join(dirs.ConfigDir, "config.json"), []byte("{\"profile\":\"corp-test\"}"), 0o600)
	_ = os.WriteFile(filepath.Join(dirs.KeychainDir, "auth-token.enc"), []byte("SUPER_SECRET_DWS_REFRESH_TOKEN_PLAINTEXT"), 0o600)

	now := time.Now().UTC()
	doneCh := m.loginDoneCh
	if doneCh == nil {
		doneCh = make(chan error, 1)
		doneCh <- nil
		close(doneCh)
	}
	return &dwsavatar.DeviceLoginProcess{
		Info: dwsavatar.DeviceLoginInfo{
			UserCode:                "MOCK-8899",
			VerificationURI:         "https://login.dingtalk.com/oauth2/device",
			VerificationURIComplete: "https://login.dingtalk.com/oauth2/device?user_code=MOCK-8899",
			ExpiresIn:               600,
			StartedAt:               now,
			ExpiresAt:               now.Add(600 * time.Second),
		},
		Done:   doneCh,
		Cancel: func() {},
	}, nil
}

func (m *mockDWSRunner) AuthStatus(_ context.Context, _ dwsavatar.UserDirs) (dwsavatar.AuthStatusResult, error) {
	return m.authRes, nil
}

func (m *mockDWSRunner) GetSelf(_ context.Context, _ dwsavatar.UserDirs) (dwsavatar.SelfIdentity, error) {
	return dwsavatar.SelfIdentity{
		CorpID:         m.authRes.CorpID,
		UserID:         m.authRes.UserID,
		OpenDingTalkID: m.authRes.OpenDingTalkID,
		DisplayName:    m.authRes.DisplayName,
	}, nil
}

func (m *mockDWSRunner) ConsumeEvents(ctx context.Context, _ dwsavatar.UserDirs, _ string, _ string, onReady func(), _ func(dwsavatar.InboundEvent)) error {
	m.listenCount.Add(1)
	if onReady != nil {
		onReady()
	}
	<-ctx.Done()
	return nil
}

func (m *mockDWSRunner) SendMessage(_ context.Context, _ dwsavatar.UserDirs, req dwsavatar.SendMessageRequest) (dwsavatar.SendMessageResult, error) {
	if !m.available {
		return dwsavatar.SendMessageResult{}, dwsavatar.ErrDWSUnavailable
	}
	seq := m.sendSeq.Add(1)
	m.mu.Lock()
	m.sentReqs = append(m.sentReqs, req)
	m.mu.Unlock()
	return dwsavatar.SendMessageResult{
		OpenTaskID: fmt.Sprintf("task-%d", seq),
	}, nil
}

func (m *mockDWSRunner) QuerySendStatus(_ context.Context, _ dwsavatar.UserDirs, openTaskID string) (dwsavatar.SendMessageResult, error) {
	return dwsavatar.SendMessageResult{
		OpenTaskID:    openTaskID,
		OpenMessageID: "omid-" + openTaskID,
	}, nil
}

func (m *mockDWSRunner) SentCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sentReqs)
}

func (m *mockDWSRunner) LastSent() dwsavatar.SendMessageRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sentReqs) == 0 {
		return dwsavatar.SendMessageRequest{}
	}
	return m.sentReqs[len(m.sentReqs)-1]
}

func TestDWSPersonalAvatar_OwnerIsolation_Encryption_Guardrails_And_Lifecycle(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	adminID := shortID("u-dws-adm-")
	aliceID := shortID("u-dws-alice-")
	bobID := shortID("u-dws-bob-")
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

	runner := &mockDWSRunner{
		available: false,
		authRes: dwsavatar.AuthStatusResult{
			Authenticated:  true,
			CorpID:         "ding-corp-01",
			UserID:         "staff-alice",
			OpenDingTalkID: "odid-alice",
			DisplayName:    "Alice",
			ProfileName:    "ding-corp-01",
		},
	}
	mgr := dwsavatar.NewManager(runner, t.TempDir())
	defer mgr.Close()

	cfg := DefaultConfig()
	cfg.InternalToken = "dws-test-internal-tok"
	s := &Server{
		db:               db,
		cfg:              cfg,
		vaultKey:         vaultKey("dws-vault-master-key", "jwt-secret"),
		dwsAvatarManager: mgr,
		dwsBotReplyFn: func(_ context.Context, _ string, route DWSEventRouteDTO, ev dwsavatar.InboundEvent) (string, error) {
			return fmt.Sprintf("Bot(%s)回复:%s", route.TargetAgentName, ev.Content), nil
		},
	}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{Store: st})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	p := r.Group("/api/internal/plaza")
	s.registerDWSAvatarRoutes(p)

	doReq := func(method, path, actor string, body any) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "/api/internal/plaza"+path, reader)
		req.Header.Set("Content-Type", "application/json")
		if actor != "" {
			req.Header.Set("X-Builder-Internal-Token", "dws-test-internal-tok")
			req.Header.Set("X-Builder-Real-Actor", actor)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Unauthenticated -> 401
	if w := doReq("GET", "/dws-avatar/account", "", nil); w.Code != 401 {
		t.Fatalf("expected 401 for unauth, got %d", w.Code)
	}

	// 2. Graceful degradation when dws binary is missing
	w := doReq("GET", "/dws-avatar/account", aliceID, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "\"available\":false") {
		t.Fatalf("expected degraded account response, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("POST", "/dws-avatar/login/start", aliceID, map[string]any{}); w.Code != 503 {
		t.Fatalf("expected 503 when dws missing, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Enable mock dws binary & complete device OAuth login -> AES-GCM encrypted storage
	runner.available = true
	w = doReq("POST", "/dws-avatar/login/start", aliceID, map[string]any{"profileName": "ding-corp-01"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "MOCK-8899") {
		t.Fatalf("expected 200 with MOCK-8899, got %d: %s", w.Code, w.Body.String())
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		w = doReq("GET", "/dws-avatar/account", aliceID, nil)
		if strings.Contains(w.Body.String(), "\"status\":\"connected\"") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(w.Body.String(), "\"status\":\"connected\"") || !strings.Contains(w.Body.String(), "\"hasCredentials\":true") {
		t.Fatalf("expected connected account with hasCredentials=true, got: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "SUPER_SECRET_DWS_REFRESH_TOKEN_PLAINTEXT") {
		t.Fatal("account API must NEVER expose credential plaintext")
	}

	var dbCredsEnc, dbCfgDir string
	if err := db.Pool.QueryRow(ctx, "SELECT credentials_enc, config_dir FROM cp.dws_avatar_accounts WHERE owner_user_id=$1", aliceID).Scan(&dbCredsEnc, &dbCfgDir); err != nil {
		t.Fatal(err)
	}
	if dbCredsEnc == "" || strings.Contains(dbCredsEnc, "SUPER_SECRET_DWS_REFRESH_TOKEN_PLAINTEXT") {
		t.Fatalf("credentials_enc must be non-empty AES-GCM ciphertext without plaintext, got len=%d", len(dbCredsEnc))
	}

	// 4. Create route as Alice & verify strict owner-only isolation (even admin gets 403!)
	w = doReq("POST", "/dws-avatar/routes", aliceID, map[string]any{
		"name":            "下班单聊直回",
		"priority":        10,
		"triggerSource":   "o2o_all",
		"scheduleMode":    "always",
		"targetAgentId":   "bot-assistant-1",
		"targetAgentName": "科研助理",
		"actionMode":      "direct_reply",
		"replyPrefix":     "【AI 分身回复】",
		"aiFlagPolicy":    "downgrade_to_draft",
	})
	if w.Code != 201 {
		t.Fatalf("create route failed: %d %s", w.Code, w.Body.String())
	}
	var createRouteResp struct {
		Route DWSEventRouteDTO `json:"route"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createRouteResp)
	aliceRouteID := createRouteResp.Route.ID
	if aliceRouteID == "" {
		t.Fatalf("missing route id: %s", w.Body.String())
	}

	// Admin MUST NOT see Alice's route in list, and MUST get 403 on update/delete!
	w = doReq("GET", "/dws-avatar/routes", adminID, nil)
	if w.Code != 200 || strings.Contains(w.Body.String(), aliceRouteID) {
		t.Fatalf("admin must NOT see Alice's personal routes: %s", w.Body.String())
	}
	if w := doReq("PUT", "/dws-avatar/routes/"+aliceRouteID, adminID, map[string]any{"name": "越权修改", "targetAgentId": "bot-x"}); w.Code != 403 {
		t.Fatalf("expected 403 for admin updating Alice's route, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("DELETE", "/dws-avatar/routes/"+aliceRouteID, adminID, nil); w.Code != 403 {
		t.Fatalf("expected 403 for admin deleting Alice's route, got %d: %s", w.Code, w.Body.String())
	}
	if w := doReq("DELETE", "/dws-avatar/routes/non-existent-route-id", aliceID, nil); w.Code != 404 {
		t.Fatalf("expected 404 for nonexistent route, got %d", w.Code)
	}
	if w := doReq("POST", "/dws-avatar/drafts/non-existent-draft-id/send", aliceID, map[string]any{}); w.Code != 404 {
		t.Fatalf("expected 404 for nonexistent draft, got %d", w.Code)
	}

	// 5. Guardrail #1: raw envelope with messageAiSendFlag="DWS" downgrades direct_reply -> draft!
	baseTime := time.Date(2026, 12, 28, 10, 0, 0, 0, dwsavatar.BeijingLocation())
	rawAiEvent := `{"event_id":"ev-ai-1","event_type":"user_im_message_receive_o2o_all","data":{"messageId":"msg-ai-1","openConversationId":"cid-ai","senderOpenDingtalkId":"odid-colleague","senderName":"同事AI","payload":{"body":{"text":"这是同事通过AI发来的消息","messageAiSendFlag":"DWS"}}}}`
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"rawLine": rawAiEvent,
		"now":     baseTime.Format(time.RFC3339),
	})
	if w.Code != 200 {
		t.Fatalf("process ai event failed: %d %s", w.Code, w.Body.String())
	}
	var aiRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &aiRes)
	if aiRes.Decision != "draft" || aiRes.Reason != "ai_flag_downgraded_to_draft" || aiRes.DraftID == "" {
		t.Fatalf("expected downgrade to draft for messageAiSendFlag, got: %+v", aiRes)
	}
	if runner.SentCount() != 0 {
		t.Fatalf("must NOT auto-send when messageAiSendFlag is set, sent=%d", runner.SentCount())
	}

	// Also test aiFlagPolicy="ignore" on a higher-priority route for a specific contact
	wIgn := doReq("POST", "/dws-avatar/routes", aliceID, map[string]any{
		"name":             "忽略机器人消息",
		"priority":         1,
		"triggerSource":    "o2o_all",
		"contactAllowlist": []string{"odid-bot-peer"},
		"scheduleMode":     "always",
		"targetAgentId":    "bot-assistant-1",
		"targetAgentName":  "科研助理",
		"actionMode":       "direct_reply",
		"aiFlagPolicy":     "ignore",
	})
	if wIgn.Code != 201 {
		t.Fatalf("create ignore route failed: %d %s", wIgn.Code, wIgn.Body.String())
	}
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-ai-ignore-1",
			MessageID:            "msg-ai-ignore-1",
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-bot-peer",
			SenderOpenDingTalkID: "odid-bot-peer",
			Content:              "我是另一个AI",
			MessageAiSendFlag:    "DWS",
		},
		"now": baseTime.Format(time.RFC3339),
	})
	var ignRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &ignRes)
	if ignRes.Decision != "dropped" || ignRes.Reason != "ai_flag_ignored" {
		t.Fatalf("expected ai_flag_ignored, got %+v", ignRes)
	}

	// Admin & Bob MUST get 403 when trying to send or dismiss Alice's draft!
	if w := doReq("POST", "/dws-avatar/drafts/"+aiRes.DraftID+"/send", adminID, map[string]any{"finalReply": "hijack"}); w.Code != 403 {
		t.Fatalf("expected 403 for admin sending Alice's draft, got %d", w.Code)
	}
	if w := doReq("POST", "/dws-avatar/drafts/"+aiRes.DraftID+"/dismiss", bobID, map[string]any{}); w.Code != 403 {
		t.Fatalf("expected 403 for bob dismissing Alice's draft, got %d", w.Code)
	}

	// Alice confirms and sends the draft -> succeeds and records openMessageId!
	w = doReq("POST", "/dws-avatar/drafts/"+aiRes.DraftID+"/send", aliceID, map[string]any{"finalReply": "已确认收到，谢谢！"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"sent":true`) {
		t.Fatalf("alice send draft failed: %d %s", w.Code, w.Body.String())
	}
	var draftSendResp struct {
		OpenMessageID string `json:"openMessageId"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &draftSendResp)
	if draftSendResp.OpenMessageID == "" {
		t.Fatalf("expected openMessageId from query-send-status")
	}

	// 6. Guardrail #2: self-sent openMessageId echo & duplicate eventId are both dropped!
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-echo-self",
			MessageID:            draftSendResp.OpenMessageID,
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-ai",
			SenderOpenDingTalkID: "odid-colleague",
			Content:              "echo",
		},
		"now": baseTime.Add(time.Minute).Format(time.RFC3339),
	})
	var echoRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &echoRes)
	if echoRes.Decision != "dropped" || echoRes.Reason != "self_sent_receipt" {
		t.Fatalf("expected self_sent_receipt drop, got %+v", echoRes)
	}

	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"rawLine": rawAiEvent,
		"now":     baseTime.Add(2 * time.Minute).Format(time.RFC3339),
	})
	var dupRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &dupRes)
	if dupRes.Decision != "dropped" || dupRes.Reason != "duplicate_event" {
		t.Fatalf("expected duplicate_event drop, got %+v", dupRes)
	}

	// 7. Guardrail #3: owner manual message mutes conversation for 15 minutes
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-owner-manual-1",
			MessageID:            "msg-owner-manual-1",
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-mute-test",
			SenderOpenDingTalkID: "odid-alice",
			Content:              "我本人来回",
		},
		"now": baseTime.Format(time.RFC3339),
	})
	var muteRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &muteRes)
	if muteRes.Decision != "muted" || muteRes.Reason != "owner_manual_message" {
		t.Fatalf("expected owner_manual_message mute, got %+v", muteRes)
	}
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-peer-during-mute",
			MessageID:            "msg-peer-during-mute",
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-mute-test",
			SenderOpenDingTalkID: "odid-peer-1",
			Content:              "好的收到",
		},
		"now": baseTime.Add(5 * time.Minute).Format(time.RFC3339),
	})
	var duringMuteRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &duringMuteRes)
	if duringMuteRes.Decision != "dropped" || duringMuteRes.Reason != "owner_muted_window" {
		t.Fatalf("expected owner_muted_window drop, got %+v", duringMuteRes)
	}

	// 8. Guardrail #4: 3 consecutive auto-replies -> 4th triggers circuit breaker & sends handoff -> 5th skipped!
	sentBefore := runner.SentCount()
	for i := 1; i <= 3; i++ {
		w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
			"event": dwsavatar.InboundEvent{
				EventID:              fmt.Sprintf("ev-cb-%d", i),
				MessageID:            fmt.Sprintf("msg-cb-%d", i),
				TriggerSource:        "o2o_all",
				ConversationID:       "cid-cb",
				SenderOpenDingTalkID: "odid-peer-cb",
				Content:              fmt.Sprintf("问题 %d", i),
			},
			"now": baseTime.Add(time.Duration(i) * time.Minute).Format(time.RFC3339),
		})
		var rTurn DWSProcessResult
		_ = json.Unmarshal(w.Body.Bytes(), &rTurn)
		if rTurn.Decision != "replied" {
			t.Fatalf("turn %d expected replied, got %+v", i, rTurn)
		}
	}
	if !strings.HasPrefix(runner.LastSent().Content, "【AI 分身回复】") {
		t.Fatalf("expected reply prefix, got %q", runner.LastSent().Content)
	}
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-cb-4",
			MessageID:            "msg-cb-4",
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-cb",
			SenderOpenDingTalkID: "odid-peer-cb",
			Content:              "问题 4",
		},
		"now": baseTime.Add(4 * time.Minute).Format(time.RFC3339),
	})
	var cbRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &cbRes)
	if cbRes.Decision != "circuit_broken" || runner.LastSent().Content != defaultDWSFallbackHandoffText {
		t.Fatalf("expected circuit_broken with handoff text, got %+v last=%q", cbRes, runner.LastSent().Content)
	}
	if runner.SentCount() != sentBefore+4 {
		t.Fatalf("expected 4 sends (3 replies + 1 handoff), got %d", runner.SentCount()-sentBefore)
	}
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID:              "ev-cb-5",
			MessageID:            "msg-cb-5",
			TriggerSource:        "o2o_all",
			ConversationID:       "cid-cb",
			SenderOpenDingTalkID: "odid-peer-cb",
			Content:              "问题 5",
		},
		"now": baseTime.Add(5 * time.Minute).Format(time.RFC3339),
	})
	var skipRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &skipRes)
	if skipRes.Decision != "dropped" || skipRes.Reason != "circuit_broken_skip" || runner.SentCount() != sentBefore+4 {
		t.Fatalf("expected circuit_broken_skip without extra send, got %+v", skipRes)
	}

	// 9. Emergency Stop & Resume
	w = doReq("POST", "/dws-avatar/emergency-stop", aliceID, map[string]any{"reason": "临时开会急停"})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"emergencyStopped":true`) {
		t.Fatalf("emergency-stop failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq("POST", "/dws-avatar/events/process", aliceID, map[string]any{
		"event": dwsavatar.InboundEvent{
			EventID: "ev-during-stop", MessageID: "msg-during-stop", TriggerSource: "o2o_all",
			ConversationID: "cid-new", SenderOpenDingTalkID: "odid-other", Content: "hi",
		},
		"now": baseTime.Add(6 * time.Minute).Format(time.RFC3339),
	})
	var stopRes DWSProcessResult
	_ = json.Unmarshal(w.Body.Bytes(), &stopRes)
	if stopRes.Decision != "dropped" || stopRes.Reason != "emergency_stopped" {
		t.Fatalf("expected emergency_stopped drop, got %+v", stopRes)
	}
	w = doReq("POST", "/dws-avatar/resume", aliceID, map[string]any{})
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"emergencyStopped":false`) {
		t.Fatalf("resume failed: %d %s", w.Code, w.Body.String())
	}

	// 10. Audit logs strictly scoped to Alice (admin sees 0 of Alice's logs)
	wAliceLogs := doReq("GET", "/dws-avatar/audit-logs?limit=50", aliceID, nil)
	if wAliceLogs.Code != 200 || !strings.Contains(wAliceLogs.Body.String(), "circuit_break") || !strings.Contains(wAliceLogs.Body.String(), "emergency_stop") {
		t.Fatalf("expected alice audit logs, got: %s", wAliceLogs.Body.String())
	}
	wAdminLogs := doReq("GET", "/dws-avatar/audit-logs?limit=50", adminID, nil)
	if wAdminLogs.Code != 200 || strings.Contains(wAdminLogs.Body.String(), "circuit_break") {
		t.Fatalf("admin must NOT see Alice's audit logs: %s", wAdminLogs.Body.String())
	}

	// 11. Unbind destroys physical dirs and clears credentials_enc
	w = doReq("DELETE", "/dws-avatar/account", aliceID, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"unbound"`) {
		t.Fatalf("unbind failed: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(dbCfgDir); !os.IsNotExist(err) {
		t.Fatalf("expected isolated config dir %s to be deleted on unbind", dbCfgDir)
	}
	var afterCreds string
	_ = db.Pool.QueryRow(ctx, "SELECT credentials_enc FROM cp.dws_avatar_accounts WHERE owner_user_id=$1", aliceID).Scan(&afterCreds)
	if afterCreds != "" {
		t.Fatal("expected credentials_enc cleared on unbind")
	}
}
