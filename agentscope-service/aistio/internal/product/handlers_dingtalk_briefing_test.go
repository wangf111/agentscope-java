// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	model "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func TestValidateDingTalkWebhookURL_SSRF(t *testing.T) {
	bad := []string{
		"",
		"http://oapi.dingtalk.com/robot/send?access_token=abc",
		"https://127.0.0.1/robot/send?access_token=abc",
		"https://169.254.169.254/latest/meta-data/?access_token=abc",
		"https://evil.example.com/robot/send?access_token=abc",
		"https://oapi.dingtalk.com.evil.com/robot/send?access_token=abc",
		"https://oapi.dingtalk.com:8443/robot/send?access_token=abc",
		"https://oapi.dingtalk.com/robot/other?access_token=abc",
		"https://oapi.dingtalk.com/robot/send",
		"https://user:pass@oapi.dingtalk.com/robot/send?access_token=abc",
	}
	for _, raw := range bad {
		if _, err := ValidateDingTalkWebhookURL(raw); err == nil {
			t.Fatalf("expected SSRF validation error for %q", raw)
		}
	}
	u, err := ValidateDingTalkWebhookURL("https://oapi.dingtalk.com/robot/send?access_token=tok_valid_123")
	if err != nil {
		t.Fatalf("expected valid DingTalk webhook URL, got err: %v", err)
	}
	if u.Hostname() != "oapi.dingtalk.com" || u.Path != "/robot/send" {
		t.Fatalf("unexpected parsed URL: %v", u)
	}
}

func TestSignDingTalkWebhookURL_HMACSHA256(t *testing.T) {
	now := time.UnixMilli(1700000000123)
	secret := "SEC_test_hmac_secret_987"
	signed, err := SignDingTalkWebhookURL("https://oapi.dingtalk.com/robot/send?access_token=tok1", secret, now)
	if err != nil {
		t.Fatalf("SignDingTalkWebhookURL failed: %v", err)
	}
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse signed URL: %v", err)
	}
	q := u.Query()
	if q.Get("timestamp") != "1700000000123" {
		t.Fatalf("expected timestamp 1700000000123, got %q", q.Get("timestamp"))
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("1700000000123\n" + secret))
	expectedSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if q.Get("sign") != expectedSign {
		t.Fatalf("HMAC sign mismatch: got %q, want %q", q.Get("sign"), expectedSign)
	}
	if q.Get("access_token") != "tok1" {
		t.Fatalf("expected access_token preserved, got %q", q.Get("access_token"))
	}
}

func TestFormatBriefingMarkdown_Safe4000RuneTruncation(t *testing.T) {
	longBody := strings.Repeat("华大智能体简报正文测试", 500)
	title, md := FormatBriefingMarkdown("每日研发简报", time.Date(2026, 12, 27, 1, 30, 0, 0, time.UTC), "completed", longBody)
	if !strings.Contains(title, "每日研发简报") {
		t.Fatalf("unexpected title: %q", title)
	}
	if !strings.Contains(md, "2026-12-27 09:30:00 (UTC+8)") {
		t.Fatalf("expected UTC+8 timestamp in markdown, got: %s", md[:200])
	}
	if !strings.Contains(md, "执行成功") {
		t.Fatalf("expected status label in markdown")
	}
	if !utf8.ValidString(md) {
		t.Fatalf("truncated markdown is not valid UTF-8")
	}
	if got := utf8.RuneCountInString(md); got > dingtalkBriefingMaxRunes {
		t.Fatalf("expected <= %d runes, got %d", dingtalkBriefingMaxRunes, got)
	}
	if !strings.HasSuffix(md, dingtalkBriefingTruncSuffix) {
		t.Fatalf("expected truncation suffix on overlong briefing")
	}
}

func openTestBriefingDB(t *testing.T) (*DB, store.Store) {
	t.Helper()
	dsn := os.Getenv("AISTIO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("AISTIO_TEST_POSTGRES_DSN not set")
	}
	ctx := t.Context()
	db, err := openDB(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err = migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: dsn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return db, st
}

func TestDingTalkGroupChatPolicyAndIsolation(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	alice := shortID("u-alice-")
	bob := shortID("u-bob-")

	pubNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "dtgrp-test",
		Name:        shortID("pub-"),
		Kind:        "shared",
		Owner:       alice,
		DisplayName: "Public Group Test",
		Members:     map[string][]string{bob: {"member"}},
	}, 0, alice)
	if err != nil {
		t.Fatal(err)
	}
	pubOwner := "namespace:" + pubNS.Tenant + ":" + pubNS.Name

	otherNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "dtgrp-test",
		Name:        shortID("other-"),
		Kind:        "shared",
		Owner:       bob,
		DisplayName: "Other Group Test",
	}, 0, bob)
	if err != nil {
		t.Fatal(err)
	}
	otherOwner := "namespace:" + otherNS.Tenant + ":" + otherNS.Name

	alicePersonalNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "personal",
		Name:        alice,
		Kind:        "personal",
		Owner:       alice,
		DisplayName: "Alice Personal",
	}, 0, alice)
	if err != nil {
		t.Fatal(err)
	}

	for _, u := range []string{alice, bob} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0)", u); err != nil {
			t.Fatal(err)
		}
	}
	pubAgentID := shortID("ag-pub-")
	alicePrivAgentID := shortID("ag-priv-")
	otherAgentID := shortID("ag-other-")
	for _, row := range [][3]string{{pubOwner, pubAgentID, "公共群聊助手"}, {alice, alicePrivAgentID, "Alice私有Bot"}, {otherOwner, otherAgentID, "跨空间Bot"}} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO agents(owner_id,agent_id,name,created_at,updated_at) VALUES($1,$2,$3,1,1)", row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}

	s := &Server{db: db, cfg: DefaultConfig(), vaultKey: vaultKey("test-master-key", "test-jwt")}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{
		Store: st,
		Namespace: func(ctx context.Context, owner string) (*model.Namespace, error) {
			switch owner {
			case pubOwner:
				return pubNS, nil
			case otherOwner:
				return otherNS, nil
			case alice:
				return alicePersonalNS, nil
			default:
				return nil, store.ErrNotFound
			}
		},
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if u := c.GetHeader("X-Test-User"); u != "" {
			c.Set(ctxUserID, u)
		}
		if o := c.GetHeader("X-Test-Owner"); o != "" {
			SetResourceOwner(c, o)
		}
		c.Next()
	})
	s.registerChannelWork(r)
	r.POST("/api/channels", s.createChannel)
	r.PUT("/api/channels/:channelId", s.updateChannel)

	doJSON := func(method, path, user, owner string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if user != "" {
			req.Header.Set("X-Test-User", user)
		}
		if owner != "" {
			req.Header.Set("X-Test-Owner", owner)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Personal private Bot MUST NOT allow allowUnboundGroup=true (403 on create)
	privChID := shortID("ch-priv-grp-")
	w := doJSON("POST", "/api/channels", alice, alice, map[string]any{
		"channelId": privChID, "type": "dingtalk", "defaultAgentId": alicePrivAgentID,
		"properties": map[string]any{"appKey": "k-priv", "appSecret": "s-priv", "allowGroupChat": true, "allowUnboundGroup": true},
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 creating personal channel with allowUnboundGroup=true, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Personal private Bot created with allowUnboundGroup=false succeeds, then update to true -> 403
	w = doJSON("POST", "/api/channels", alice, alice, map[string]any{
		"channelId": privChID, "type": "dingtalk", "defaultAgentId": alicePrivAgentID,
		"properties": map[string]any{"appKey": "k-priv", "appSecret": "s-priv", "allowGroupChat": true, "allowUnboundGroup": false},
	})
	if w.Code != 200 {
		t.Fatalf("expected 200 creating personal channel, got %d: %s", w.Code, w.Body.String())
	}
	w = doJSON("PUT", "/api/channels/"+privChID, alice, alice, map[string]any{"properties": map[string]any{"allowUnboundGroup": true}})
	if w.Code != 403 {
		t.Fatalf("expected 403 updating personal channel to allowUnboundGroup=true, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Tampered DB properties_json on personal Bot still rejected at inbound
	_, _ = db.Pool.Exec(ctx, "UPDATE channels SET properties_json=$2 WHERE channel_id=$1", privChID, `{"appKey":"k","appSecret":"s","allowGroupChat":true,"allowUnboundGroup":true}`)
	w = doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": privChID, "accountId": "acc-1", "messageId": "msg-priv-1",
		"peerKind": "GROUP", "peerId": "cid-group-A", "senderId": "dt-stranger-1",
		"senderNick": "陌生人", "senderStaffId": "staff-stranger", "text": "你好",
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "绑定") || strings.Contains(w.Body.String(), `"chat":true`) {
		t.Fatalf("expected unbound group sender rejected on personal bot, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Public channel with allowGroupChat=false rejects group @Bot
	pubChClosed := shortID("ch-pub-closed-")
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId": pubChClosed, "type": "dingtalk", "defaultAgentId": pubAgentID,
		"properties": map[string]any{"appKey": "k-pub1", "appSecret": "s-pub1", "allowGroupChat": false},
	})
	if w.Code != 200 {
		t.Fatalf("create pubChClosed failed: %d %s", w.Code, w.Body.String())
	}
	w = doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": pubChClosed, "accountId": "acc-1", "messageId": "m-closed",
		"peerKind": "GROUP", "peerId": "cid-group-1", "senderId": "u1", "text": "hi",
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "未开启群聊") {
		t.Fatalf("expected group chat disabled reply, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Public channel with allowGroupChat=true, allowUnboundGroup=true, allowedGroupIds
	pubChOpen := shortID("ch-pub-open-")
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId": pubChOpen, "type": "dingtalk", "defaultAgentId": pubAgentID,
		"properties": map[string]any{"appKey": "k-pub2", "appSecret": "s-pub2", "allowGroupChat": true, "allowUnboundGroup": true, "allowedGroupIds": "cid-ok-1, cid-ok-2"},
	})
	if w.Code != 200 {
		t.Fatalf("create pubChOpen failed: %d %s", w.Code, w.Body.String())
	}
	w = doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": pubChOpen, "accountId": "acc-1", "messageId": "m-blocked-grp",
		"peerKind": "GROUP", "peerId": "cid-not-allowed", "senderId": "dt-u1", "text": "hi",
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "白名单") {
		t.Fatalf("expected whitelist rejection, got %d: %s", w.Code, w.Body.String())
	}
	w1 := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": pubChOpen, "accountId": "acc-1", "messageId": "m-grp-1",
		"peerKind": "GROUP", "peerId": "cid-ok-1", "senderId": "dt-u1", "senderNick": "张三", "senderStaffId": "staff-001", "text": "总结一下",
	})
	w2 := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": pubChOpen, "accountId": "acc-1", "messageId": "m-grp-2",
		"peerKind": "GROUP", "peerId": "cid-ok-1", "senderId": "dt-u2", "senderNick": "李四", "senderStaffId": "staff-002", "text": "继续补充",
	})
	w3 := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId": pubChOpen, "accountId": "acc-1", "messageId": "m-grp-3",
		"peerKind": "GROUP", "peerId": "cid-ok-2", "senderId": "dt-u1", "senderNick": "张三", "senderStaffId": "staff-001", "text": "另一个群",
	})
	var r1, r2, r3 struct {
		Chat        bool           `json:"chat"`
		AgentID     string         `json:"agentId"`
		ExternalKey string         `json:"externalKey"`
		Speaker     ChannelSpeaker `json:"speaker"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &r1)
	_ = json.Unmarshal(w2.Body.Bytes(), &r2)
	_ = json.Unmarshal(w3.Body.Bytes(), &r3)
	if !r1.Chat || !r2.Chat || !r3.Chat {
		t.Fatalf("expected chat=true for whitelisted groups")
	}
	wantKey1 := "channel:" + pubChOpen + ":group:cid-ok-1:msg:m-grp-1"
	wantKey2 := "channel:" + pubChOpen + ":group:cid-ok-1:msg:m-grp-2"
	wantKey3 := "channel:" + pubChOpen + ":group:cid-ok-2:msg:m-grp-3"
	if r1.ExternalKey != wantKey1 || r2.ExternalKey != wantKey2 || r3.ExternalKey != wantKey3 {
		t.Fatalf("unexpected group externalKeys: %q, %q, %q", r1.ExternalKey, r2.ExternalKey, r3.ExternalKey)
	}
	if r1.Speaker.DingtalkNick != "张三" || r1.Speaker.SenderStaffID != "staff-001" || r2.Speaker.DingtalkNick != "李四" {
		t.Fatalf("unexpected speaker info: %+v %+v", r1.Speaker, r2.Speaker)
	}
}

func TestDingTalkBriefingTargets_RBAC_Encryption_Delivery_And_TimeoutIsolation(t *testing.T) {
	db, st := openTestBriefingDB(t)
	ctx := t.Context()

	adminID := shortID("u-dt-adm-")
	botAdminID := shortID("u-dt-badm-")
	memberID := shortID("u-dt-mem-")
	viewerID := shortID("u-dt-view-")
	for _, row := range [][3]string{
		{adminID, "admin", "研究院"},
		{botAdminID, "bot_admin", "生信部"},
		{memberID, "member", "生信部"},
		{viewerID, "viewer", "生信部"},
	} {
		if _, err := db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$1,$1,'unused',0) ON CONFLICT DO NOTHING", row[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.enterprise_user_roles(user_id,role) VALUES($1,$2) ON CONFLICT DO NOTHING", row[0], row[1]); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO cp.enterprise_user_profiles(user_id,provider,external_sub,employee_no,display_name,department) VALUES($1,'test',$1,'E1',$1,$2) ON CONFLICT (user_id) DO UPDATE SET department=EXCLUDED.department", row[0], row[2]); err != nil {
			t.Fatal(err)
		}
	}

	// Seed two real automations in PG (one owned by adminID, one owned by memberID)
	adminAutoID := uuid.New()
	memberAutoID := uuid.New()
	for _, pair := range []struct {
		id    uuid.UUID
		owner string
		name  string
	}{
		{adminAutoID, adminID, shortID("超管每日数据质检-")},
		{memberAutoID, memberID, shortID("成员个人巡检-")},
	} {
		if _, err := db.Pool.Exec(ctx, `
			INSERT INTO public.automations (id, tenant, namespace, name, description, enabled, trigger_type, trigger_config, action_type, action_config, created_by_type, created_by_ref)
			VALUES ($1, 'default', 'default', $2, 'test', true, 'cron', '{}'::jsonb, 'create_issue', '{}'::jsonb, 'human', $3)
		`, pair.id, pair.name, pair.owner); err != nil {
			t.Fatalf("seed automation: %v", err)
		}
		// Store connections follow the role search_path, which prefers dp.automations when that schema exists.
		var hasDP bool
		_ = db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema='dp' AND table_name='automations')`).Scan(&hasDP)
		if hasDP {
			if _, err := db.Pool.Exec(ctx, `
				INSERT INTO dp.automations (id, tenant, namespace, name, description, enabled, trigger_type, trigger_config, action_type, action_config, created_by_type, created_by_ref)
				VALUES ($1, 'default', 'default', $2, 'test', true, 'cron', '{}'::jsonb, 'create_issue', '{}'::jsonb, 'human', $3)
				ON CONFLICT (id) DO NOTHING
			`, pair.id, pair.name, pair.owner); err != nil {
				t.Fatalf("seed dp automation: %v", err)
			}
		}
	}

	var webhookHits atomic.Int32
	var receivedSign string
	var receivedBody string
	mockWebhook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookHits.Add(1)
		receivedSign = r.URL.Query().Get("sign")
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		receivedBody = buf.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer mockWebhook.Close()

	cfg := DefaultConfig()
	cfg.InternalToken = "test-internal-tok"
	s := &Server{
		db:                         db,
		cfg:                        cfg,
		vaultKey:                   vaultKey("briefing-test-key", "jwt-secret"),
		briefingHTTPClient:         mockWebhook.Client(),
		briefingWebhookURLOverride: mockWebhook.URL + "/robot/send",
	}
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{Store: st})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	p := r.Group("/api/internal/plaza")
	s.registerDingTalkBriefingRoutes(p)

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
			req.Header.Set("X-Builder-Internal-Token", "test-internal-tok")
			req.Header.Set("X-Builder-Real-Actor", actor)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	plainWebhook := "https://oapi.dingtalk.com/robot/send?access_token=tok_secret_xyz999"
	plainSecret := "SEC_super_secret_key_777"

	// 1. SSRF URL rejected on create
	w := doReq("POST", "/dingtalk-group-targets", adminID, map[string]any{
		"name": "恶意内网目标", "scope": "public", "targetType": "webhook", "webhookUrl": "http://127.0.0.1:8080/robot/send?access_token=x",
	})
	if w.Code != 400 {
		t.Fatalf("expected 400 for SSRF webhookUrl, got %d: %s", w.Code, w.Body.String())
	}

	// 2. RBAC: viewer cannot create; member cannot create public
	w = doReq("POST", "/dingtalk-group-targets", viewerID, map[string]any{"name": "Viewer目标", "scope": "personal", "targetType": "webhook", "webhookUrl": plainWebhook})
	if w.Code != 403 {
		t.Fatalf("expected 403 for viewer create, got %d", w.Code)
	}
	w = doReq("POST", "/dingtalk-group-targets", memberID, map[string]any{"name": "Member公共目标", "scope": "public", "targetType": "webhook", "webhookUrl": plainWebhook})
	if w.Code != 403 {
		t.Fatalf("expected 403 for member creating public target, got %d", w.Code)
	}

	// 3. Admin creates public webhook target -> AES-GCM encrypted, 0 plaintext in response or DB
	w = doReq("POST", "/dingtalk-group-targets", adminID, map[string]any{
		"name": "研发早报大群", "scope": "public", "targetType": "webhook", "webhookUrl": plainWebhook, "webhookSecret": plainSecret,
	})
	if w.Code != 201 {
		t.Fatalf("expected 201 creating public target, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "tok_secret_xyz999") || strings.Contains(w.Body.String(), plainSecret) {
		t.Fatalf("response leaked plaintext secret")
	}
	var created struct {
		Item DingTalkGroupTargetDTO `json:"item"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if !created.Item.HasWebhook || !created.Item.HasSecret {
		t.Fatalf("expected hasWebhook=true and hasSecret=true, got %+v", created.Item)
	}
	var urlEnc, secEnc string
	if err := db.Pool.QueryRow(ctx, "SELECT webhook_url_enc, webhook_secret_enc FROM cp.dingtalk_group_targets WHERE id=$1", created.Item.ID).Scan(&urlEnc, &secEnc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(urlEnc, "tok_secret_xyz999") || strings.Contains(secEnc, plainSecret) {
		t.Fatalf("DB stored plaintext secret!")
	}

	// 4. Test push verifies HMAC sign + Markdown payload + delivery log
	w = doReq("POST", "/dingtalk-group-targets/"+created.Item.ID+"/test", adminID, map[string]any{"message": "自动化测试推群消息"})
	if w.Code != 200 || webhookHits.Load() != 1 || receivedSign == "" || !strings.Contains(receivedBody, "自动化测试推群消息") {
		t.Fatalf("test push failed: code=%d hits=%d sign=%q body=%s", w.Code, webhookHits.Load(), receivedSign, receivedBody)
	}

	// 5. D3: Non-existent automation MUST return 404 on ALL 4 delivery endpoints
	missingID := "00000000-0000-0000-0000-000000000000"
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/automations/" + missingID + "/delivery-targets", nil},
		{"PUT", "/automations/" + missingID + "/delivery-targets", map[string]any{"targetIds": []string{created.Item.ID}}},
		{"GET", "/automations/" + missingID + "/delivery-logs", nil},
		{"POST", "/automations/" + missingID + "/deliver-briefing", map[string]any{"taskName": "x", "body": "y"}},
	} {
		w = doReq(tc.method, tc.path, adminID, tc.body)
		if w.Code != 404 {
			t.Fatalf("expected 404 for non-existent automation %s %s, got %d: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}

	// 6. Admin binds target to adminAutoID; member binds target to memberAutoID
	w = doReq("PUT", "/automations/"+adminAutoID.String()+"/delivery-targets", adminID, map[string]any{"targetIds": []string{created.Item.ID}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), created.Item.ID) {
		t.Fatalf("admin bind delivery targets failed: %d %s", w.Code, w.Body.String())
	}

	// 7. D3: Member MUST NOT read/modify/clear/trigger/view logs on admin's automation (all 403, bindings untouched!)
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{"GET", "/automations/" + adminAutoID.String() + "/delivery-targets", nil},
		{"PUT", "/automations/" + adminAutoID.String() + "/delivery-targets", map[string]any{"targetIds": []string{}}},
		{"GET", "/automations/" + adminAutoID.String() + "/delivery-logs", nil},
		{"POST", "/automations/" + adminAutoID.String() + "/deliver-briefing", map[string]any{"taskName": "越权触发", "body": "恶意"}},
	} {
		w = doReq(tc.method, tc.path, memberID, tc.body)
		if w.Code != 403 {
			t.Fatalf("expected 403 for cross-user %s %s, got %d: %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	// Confirm admin's binding is still intact after member's rejected clear attempt
	w = doReq("GET", "/automations/"+adminAutoID.String()+"/delivery-targets", adminID, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), created.Item.ID) {
		t.Fatalf("admin binding was unexpectedly altered: %d %s", w.Code, w.Body.String())
	}

	// 8. Member CAN bind and deliver on own automation (memberAutoID)
	w = doReq("PUT", "/automations/"+memberAutoID.String()+"/delivery-targets", memberID, map[string]any{"targetIds": []string{created.Item.ID}})
	if w.Code != 200 || !strings.Contains(w.Body.String(), created.Item.ID) {
		t.Fatalf("member bind own automation failed: %d %s", w.Code, w.Body.String())
	}
	w = doReq("POST", "/automations/"+memberAutoID.String()+"/deliver-briefing", memberID, map[string]any{
		"runId": "run-001", "taskName": "每日数据质检", "status": "completed", "body": "今日 12 项流水线全部通过。", "async": false,
	})
	if w.Code != 200 || webhookHits.Load() != 2 {
		t.Fatalf("deliver briefing failed: code=%d hits=%d", w.Code, webhookHits.Load())
	}
	w = doReq("GET", "/automations/"+memberAutoID.String()+"/delivery-logs", memberID, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"sent"`) {
		t.Fatalf("expected sent log in delivery-logs, got %d: %s", w.Code, w.Body.String())
	}

	// 9. SSRF redirect hardening: 302 redirect must be refused
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:9999/secret", http.StatusFound)
	}))
	defer redirSrv.Close()
	s.briefingWebhookURLOverride = redirSrv.URL + "/robot/send"
	redirLogs, err := s.DeliverAutomationBriefing(ctx, memberAutoID.String(), "run-redir", "重定向测试", "completed", "body", time.Now())
	if err != nil || len(redirLogs) != 1 || redirLogs[0].Status != "failed" || !strings.Contains(redirLogs[0].ErrorMessage, "重定向") {
		t.Fatalf("expected redirect blocked in delivery log, got err=%v logs=%+v", err, redirLogs)
	}

	// 10. Failure/timeout isolation: failing endpoint records failed log without returning error
	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer failServer.Close()
	s.briefingWebhookURLOverride = failServer.URL + "/robot/send"
	logs, err := s.DeliverAutomationBriefing(ctx, memberAutoID.String(), "run-002", "每日数据质检", "completed", "容错测试", time.Now())
	if err != nil {
		t.Fatalf("DeliverAutomationBriefing must not fail caller on downstream error: %v", err)
	}
	if len(logs) != 1 || logs[0].Status != "failed" || logs[0].HTTPStatus != 502 {
		t.Fatalf("expected 1 failed log with HTTP 502, got %+v", logs)
	}

	// 10b. Slow endpoint async isolation: async=true returns 202 immediately without blocking on slow webhook
	slowDone := make(chan struct{})
	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(1200 * time.Millisecond):
		case <-slowDone:
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer func() {
		close(slowDone)
		slowServer.Close()
	}()
	s.briefingWebhookURLOverride = slowServer.URL + "/robot/send"
	start := time.Now()
	w = doReq("POST", "/automations/"+memberAutoID.String()+"/deliver-briefing", memberID, map[string]any{
		"runId": "run-slow", "taskName": "慢端点异步隔离", "status": "completed", "body": "异步返回验证", "async": true,
	})
	elapsed := time.Since(start)
	if w.Code != 202 || elapsed > 500*time.Millisecond {
		t.Fatalf("expected async 202 within 500ms, got code=%d elapsed=%v body=%s", w.Code, elapsed, w.Body.String())
	}

	// 11. Verify audit logs recorded
	var auditCount int
	if err := db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM cp.admin_audit_logs WHERE action LIKE 'dingtalk_target.%' OR action LIKE 'automation_delivery.%'").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount < 4 {
		t.Fatalf("expected >= 4 audit log entries, got %d", auditCount)
	}
}

func TestNormalizeDingTalkGroupProperties(t *testing.T) {
	p1 := normalizeDingTalkProperties("dingtalk", map[string]any{"appKey": "k1", "appSecret": "s1"})
	if v, ok := p1["allowGroupChat"].(bool); !ok || v {
		t.Fatalf("expected allowGroupChat=false by default, got %#v", p1["allowGroupChat"])
	}
	if v, ok := p1["allowUnboundGroup"].(bool); !ok || v {
		t.Fatalf("expected allowUnboundGroup=false by default, got %#v", p1["allowUnboundGroup"])
	}
	if ids, ok := p1["allowedGroupIds"].([]string); !ok || len(ids) != 0 {
		t.Fatalf("expected empty allowedGroupIds by default, got %#v", p1["allowedGroupIds"])
	}

	p2 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":              "k2",
		"appSecret":           "s2",
		"allow_group_chat":    true,
		"allow_unbound_group": true,
		"allowed_group_ids":   "cid-a, cid-b , cid-a, ",
	})
	if p2["allowGroupChat"] != true || p2["allowUnboundGroup"] != true {
		t.Fatalf("expected snake_case group booleans normalized, got %#v", p2)
	}
	ids := p2["allowedGroupIds"].([]string)
	if len(ids) != 2 || ids[0] != "cid-a" || ids[1] != "cid-b" {
		t.Fatalf("expected deduplicated [cid-a cid-b], got %#v", ids)
	}
}

func TestDingTalkBriefing_AESGCM_And_WebhookDelivery_And_Timeout(t *testing.T) {
	var hits atomic.Int32
	var gotSign, gotTS, gotPayload string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotSign = r.URL.Query().Get("sign")
		gotTS = r.URL.Query().Get("timestamp")
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		gotPayload = buf.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer srv.Close()

	s := &Server{
		cfg:                        DefaultConfig(),
		vaultKey:                   vaultKey("unit-test-master", "unit-test-jwt"),
		briefingHTTPClient:         srv.Client(),
		briefingWebhookURLOverride: srv.URL + "/robot/send",
	}

	plainURL := "https://oapi.dingtalk.com/robot/send?access_token=tok_unit_999"
	plainSecret := "SEC_unit_secret_555"
	urlEnc, err := s.encryptBriefingSecret(plainURL)
	if err != nil || strings.Contains(urlEnc, "tok_unit_999") {
		t.Fatalf("encryptBriefingSecret failed or leaked plaintext: err=%v enc=%q", err, urlEnc)
	}
	secEnc, err := s.encryptBriefingSecret(plainSecret)
	if err != nil || strings.Contains(secEnc, plainSecret) {
		t.Fatalf("encryptBriefingSecret secret failed: err=%v", err)
	}

	target := dingtalkGroupTargetRow{
		ID:               "dtg_unit",
		Name:             "测试群",
		TargetType:       "webhook",
		WebhookURLEnc:    urlEnc,
		WebhookSecretEnc: secEnc,
	}
	dto := target.toDTO()
	if !dto.HasWebhook || !dto.HasSecret {
		t.Fatalf("expected HasWebhook & HasSecret true")
	}
	dtoRaw, _ := json.Marshal(dto)
	if strings.Contains(string(dtoRaw), "tok_unit_999") || strings.Contains(string(dtoRaw), plainSecret) {
		t.Fatalf("DTO leaked plaintext secret: %s", string(dtoRaw))
	}

	title, md := FormatBriefingMarkdown("单元测试简报", time.Now(), "completed", "全部检查通过")
	code, err := s.deliverWebhookTarget(context.Background(), target, title, md)
	if err != nil || code != 200 || hits.Load() != 1 || gotSign == "" || gotTS == "" {
		t.Fatalf("deliverWebhookTarget failed: code=%d err=%v hits=%d sign=%q ts=%q", code, err, hits.Load(), gotSign, gotTS)
	}
	if !strings.Contains(gotPayload, `"msgtype":"markdown"`) || !strings.Contains(gotPayload, "全部检查通过") {
		t.Fatalf("unexpected webhook payload: %s", gotPayload)
	}

	// Verify timeout isolation with a slow server and short client timeout
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer slowSrv.Close()
	s.briefingHTTPClient = &http.Client{Timeout: 80 * time.Millisecond}
	s.briefingWebhookURLOverride = slowSrv.URL + "/robot/send"
	if _, err := s.deliverWebhookTarget(context.Background(), target, title, md); err == nil {
		t.Fatalf("expected timeout error from slow server")
	}
}

func TestDingTalkBriefing_RBACHelpers(t *testing.T) {
	admin := templateKBActor{UserID: "u-admin", Department: "研究院", Tier: "admin"}
	botAdmin := templateKBActor{UserID: "u-badm", Department: "生信部", Tier: "bot_admin"}
	member := templateKBActor{UserID: "u-mem", Department: "生信部", Tier: "member"}
	otherMember := templateKBActor{UserID: "u-mem2", Department: "测序部", Tier: "member"}
	viewer := templateKBActor{UserID: "u-view", Department: "生信部", Tier: "viewer"}

	if ok, _ := canWriteDingTalkTargetScope(admin, "public", "", admin.UserID); !ok {
		t.Fatalf("admin should write public target")
	}
	if ok, _ := canWriteDingTalkTargetScope(botAdmin, "public", "", botAdmin.UserID); ok {
		t.Fatalf("bot_admin must not write public target")
	}
	if ok, _ := canWriteDingTalkTargetScope(botAdmin, "department", "生信部", botAdmin.UserID); !ok {
		t.Fatalf("bot_admin should write own department target")
	}
	if ok, _ := canWriteDingTalkTargetScope(botAdmin, "department", "测序部", botAdmin.UserID); ok {
		t.Fatalf("bot_admin must not write other department target")
	}
	if ok, _ := canWriteDingTalkTargetScope(member, "personal", "", member.UserID); !ok {
		t.Fatalf("member should write own personal target")
	}
	if ok, _ := canWriteDingTalkTargetScope(member, "personal", "", otherMember.UserID); ok {
		t.Fatalf("member must not write other user's personal target")
	}
	if ok, _ := canWriteDingTalkTargetScope(viewer, "personal", "", viewer.UserID); ok {
		t.Fatalf("viewer must not write any target")
	}

	deptTarget := dingtalkGroupTargetRow{Scope: "department", Department: "生信部", Status: "active"}
	if !canReadDingTalkTarget(member, deptTarget) {
		t.Fatalf("member in same department should read active dept target")
	}
	if canReadDingTalkTarget(otherMember, deptTarget) {
		t.Fatalf("member in other department must not read dept target")
	}
}

func TestChannelGroupTargetRouting(t *testing.T) {
	defAgent := "ag-default"
	ch := channelRow{
		ChannelID:      "ch-dt-live",
		DefaultAgentID: &defAgent,
	}
	props := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":         "k1",
		"appSecret":      "s1",
		"group_bindings": map[string]any{" cid-alpha ": " ag-alpha ", "cid-empty": "  "},
	})
	gb, ok := props["groupBindings"].(map[string]string)
	if !ok || len(gb) != 1 || gb["cid-alpha"] != "ag-alpha" {
		t.Fatalf("expected normalized groupBindings map[cid-alpha:ag-alpha], got %#v", props["groupBindings"])
	}
	gotMapped := channelGroupTarget(ch, props, ChannelInbound{PeerKind: "GROUP", PeerID: "cid-alpha"})
	if gotMapped != "ag-alpha" {
		t.Fatalf("expected mapped agent ag-alpha, got %q", gotMapped)
	}
	gotFallback := channelGroupTarget(ch, props, ChannelInbound{PeerKind: "GROUP", PeerID: "cid-other"})
	if gotFallback != "ag-default" {
		t.Fatalf("expected fallback default agent ag-default, got %q", gotFallback)
	}
}
