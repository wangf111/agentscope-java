// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	model "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
	_ "github.com/spring-ai-alibaba/aistio/internal/store/postgres"
)

func TestNormalizeAllowUnboundDmProperties(t *testing.T) {
	// Default false when omitted
	p1 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":    "k1",
		"appSecret": "s1",
	})
	if v, ok := p1["allowUnboundDm"].(bool); !ok || v {
		t.Fatalf("expected allowUnboundDm=false by default, got %#v", p1["allowUnboundDm"])
	}

	// Snake case allow_unbound_dm normalized to camelCase and removed
	p2 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":           "k2",
		"appSecret":        "s2",
		"allow_unbound_dm": true,
	})
	if v, ok := p2["allowUnboundDm"].(bool); !ok || !v {
		t.Fatalf("expected allowUnboundDm=true, got %#v", p2["allowUnboundDm"])
	}
	if _, exists := p2["allow_unbound_dm"]; exists {
		t.Fatalf("expected snake_case allow_unbound_dm to be removed")
	}

	// Updating existing allowUnboundDm=true with allow_unbound_dm=false turns it off
	existing := normalizeAllowUnboundDmInput(map[string]any{
		"appKey":         "k3",
		"appSecret":      "s3",
		"allowUnboundDm": true,
	})
	incoming := normalizeAllowUnboundDmInput(map[string]any{
		"allow_unbound_dm": false,
	})
	merged := normalizeDingTalkProperties("dingtalk", mergeChannelPropertiesMap(existing, incoming))
	if v, ok := merged["allowUnboundDm"].(bool); !ok || v {
		t.Fatalf("expected allowUnboundDm=false after update, got %#v", merged["allowUnboundDm"])
	}
}

func TestDingTalkPublicSpaceAllowUnboundDm(t *testing.T) {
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

	alice := shortID("dt3-alice-")
	bob := shortID("dt3-bob-")
	if _, err = db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$2,$3,'unused',0)", alice, "alice_"+alice, "张爱丽"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$2,$3,'unused',0)", bob, "bob_"+bob, "李鲍勃"); err != nil {
		t.Fatal(err)
	}

	pubNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "dt-v3-test",
		Name:        shortID("pub-"),
		Kind:        "shared",
		Owner:       alice,
		DisplayName: "Bot Plaza Public",
		Members:     map[string][]string{bob: {"member"}},
	}, 0, alice)
	if err != nil {
		t.Fatal(err)
	}
	pubOwner := "namespace:" + pubNS.Tenant + ":" + pubNS.Name

	otherNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "dt-v3-test",
		Name:        shortID("other-"),
		Kind:        "shared",
		Owner:       alice,
		DisplayName: "Other Shared Namespace",
	}, 0, alice)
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

	pubAgentID := shortID("ag-pub-")
	otherNsAgentID := shortID("ag-other-")
	alicePrivateAgentID := shortID("ag-alice-")
	bobPrivateAgentID := shortID("ag-bob-")
	for _, row := range [][3]string{
		{pubOwner, pubAgentID, "公共答疑助手"},
		{otherOwner, otherNsAgentID, "其他空间助手"},
		{alice, alicePrivateAgentID, "Alice私有助手"},
		{bob, bobPrivateAgentID, "Bob私有助手"},
	} {
		if _, err = db.Pool.Exec(ctx, "INSERT INTO agents(owner_id,agent_id,name,created_at,updated_at) VALUES($1,$2,$3,1,1)", row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}

	s := &Server{db: db, cfg: DefaultConfig()}
	ensureTestVaultMasterKey(s)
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
	r.POST("/api/agents/:id/channels/:channelId/default", s.setChannelDefault)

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

	// 1. Personal space channel cannot be created with allowUnboundDm=true
	personalChID := shortID("ch-personal-")
	w := doJSON("POST", "/api/channels", alice, alice, map[string]any{
		"channelId":      personalChID,
		"type":           "dingtalk",
		"defaultAgentId": alicePrivateAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":         "k-pers",
			"appSecret":      "s-pers",
			"allowUnboundDm": true,
		},
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 creating personal channel with allowUnboundDm=true, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Personal space channel created normally, then update to allowUnboundDm=true must be rejected
	w = doJSON("POST", "/api/channels", alice, alice, map[string]any{
		"channelId":      personalChID,
		"type":           "dingtalk",
		"defaultAgentId": alicePrivateAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":    "k-pers",
			"appSecret": "s-pers",
		},
	})
	if w.Code != 200 {
		t.Fatalf("create personal channel failed: %d %s", w.Code, w.Body.String())
	}
	w = doJSON("PUT", "/api/channels/"+personalChID, alice, alice, map[string]any{
		"properties": map[string]any{
			"allow_unbound_dm": true,
		},
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 updating personal channel with allow_unbound_dm=true, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Public space channel with allowUnboundDm=true cannot bind personal private agent or cross-space agent
	badPubChID := shortID("ch-bad-pub-")
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId":      badPubChID,
		"type":           "dingtalk",
		"defaultAgentId": alicePrivateAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":         "k-bad",
			"appSecret":      "s-bad",
			"allowUnboundDm": true,
		},
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 creating allowUnboundDm channel bound to private agent, got %d: %s", w.Code, w.Body.String())
	}
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId":      badPubChID,
		"type":           "dingtalk",
		"defaultAgentId": otherNsAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":         "k-bad",
			"appSecret":      "s-bad",
			"allowUnboundDm": true,
		},
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 creating allowUnboundDm channel bound to cross-space agent, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Public space channel with allowUnboundDm=false still asks unbound user to /bind
	strictPubChID := shortID("ch-strict-pub-")
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId":      strictPubChID,
		"type":           "dingtalk",
		"defaultAgentId": pubAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":    "k-strict",
			"appSecret": "s-strict",
		},
	})
	if w.Code != 200 {
		t.Fatalf("create strict public channel failed: %d %s", w.Code, w.Body.String())
	}
	w = doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     strictPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-unbound-1",
		"senderId":      "ding-unbound-1",
		"senderNick":    "未绑定甲",
		"senderStaffId": "staff-unbound-1",
		"messageId":     "msg-strict-1",
		"text":          "你好",
	})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "绑定码") {
		t.Fatalf("expected /bind prompt on strict channel, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Public space channel with allowUnboundDm=true allows two distinct unbound users with isolated sessions & speaker context
	openPubChID := shortID("ch-open-pub-")
	w = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId":      openPubChID,
		"type":           "dingtalk",
		"defaultAgentId": pubAgentID,
		"disabled":       false,
		"properties": map[string]any{
			"appKey":           "k-open",
			"appSecret":        "s-open",
			"allow_unbound_dm": true,
		},
	})
	if w.Code != 200 {
		t.Fatalf("create open public channel failed: %d %s", w.Code, w.Body.String())
	}

	// Cannot update open public channel to private agent or cross-space agent via PUT or setChannelDefault
	w = doJSON("PUT", "/api/channels/"+openPubChID, alice, pubOwner, map[string]any{
		"defaultAgentId": alicePrivateAgentID,
	})
	if w.Code != 403 {
		t.Fatalf("expected 403 updating open channel defaultAgentId to private agent, got %d: %s", w.Code, w.Body.String())
	}
	w = doJSON("POST", "/api/agents/"+alicePrivateAgentID+"/channels/"+openPubChID+"/default", alice, pubOwner, map[string]any{})
	if w.Code != 403 {
		t.Fatalf("expected 403 setChannelDefault to private agent on open channel, got %d: %s", w.Code, w.Body.String())
	}

	// Unbound user A
	wA := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-a",
		"senderId":      "ding-u-a",
		"senderNick":    "王测试A",
		"senderStaffId": "staff-unbound-a",
		"messageId":     "msg-open-a1",
		"text":          "我是谁？",
	})
	if wA.Code != 200 {
		t.Fatalf("unbound user A failed: %d %s", wA.Code, wA.Body.String())
	}
	var respA map[string]any
	_ = json.Unmarshal(wA.Body.Bytes(), &respA)
	if respA["chat"] != true || respA["ownerId"] != pubOwner || respA["agentId"] != pubAgentID {
		t.Fatalf("unexpected respA: %+v", respA)
	}
	extA, _ := respA["externalKey"].(string)
	if !strings.HasPrefix(extA, "unbound-channel:"+openPubChID+":staff-unbound-a:") {
		t.Fatalf("unexpected extA: %s", extA)
	}
	spA, _ := respA["speaker"].(map[string]any)
	if spA["dingtalkNick"] != "王测试A" || spA["senderStaffId"] != "staff-unbound-a" {
		t.Fatalf("unexpected speaker A: %+v", spA)
	}

	// Unbound user B
	wB := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-b",
		"senderId":      "ding-u-b",
		"senderNick":    "李测试B",
		"senderStaffId": "staff-unbound-b",
		"messageId":     "msg-open-b1",
		"text":          "我是谁？",
	})
	if wB.Code != 200 {
		t.Fatalf("unbound user B failed: %d %s", wB.Code, wB.Body.String())
	}
	var respB map[string]any
	_ = json.Unmarshal(wB.Body.Bytes(), &respB)
	extB, _ := respB["externalKey"].(string)
	if !strings.HasPrefix(extB, "unbound-channel:"+openPubChID+":staff-unbound-b:") {
		t.Fatalf("unexpected extB: %s", extB)
	}
	if extA == extB {
		t.Fatalf("unbound users A and B must have isolated externalKeys: %s", extA)
	}
	spB, _ := respB["speaker"].(map[string]any)
	if spB["dingtalkNick"] != "李测试B" || spB["senderStaffId"] != "staff-unbound-b" {
		t.Fatalf("unexpected speaker B: %+v", spB)
	}

	// Group message from unbound user is intercepted
	wGrp := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "GROUP",
		"peerId":        "grp-1",
		"senderId":      "ding-u-a",
		"senderNick":    "王测试A",
		"senderStaffId": "staff-unbound-a",
		"messageId":     "msg-open-grp1",
		"text":          "群里问一下",
	})
	if wGrp.Code != 200 || !strings.Contains(wGrp.Body.String(), "工作接待") {
		t.Fatalf("expected group message intercepted, got %d: %s", wGrp.Code, wGrp.Body.String())
	}

	// 6. /bind still works on allowUnboundDm=true channel and switches sender to verified-channel session
	wPair := doJSON("POST", "/api/channels/"+openPubChID+"/pairing", bob, pubOwner, map[string]any{})
	if wPair.Code != 200 {
		t.Fatalf("create pairing failed: %d %s", wPair.Code, wPair.Body.String())
	}
	var pairResp map[string]any
	_ = json.Unmarshal(wPair.Body.Bytes(), &pairResp)
	bindCmd, _ := pairResp["command"].(string)
	wBind := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-b",
		"senderId":      "ding-u-b",
		"senderNick":    "李测试B",
		"senderStaffId": "staff-unbound-b",
		"messageId":     "msg-open-bind",
		"text":          bindCmd,
	})
	if wBind.Code != 200 || !strings.Contains(wBind.Body.String(), "账号绑定成功") {
		t.Fatalf("expected /bind to succeed on open channel, got %d: %s", wBind.Code, wBind.Body.String())
	}
	wBVerified := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-b",
		"senderId":      "ding-u-b",
		"senderNick":    "李测试B",
		"senderStaffId": "staff-unbound-b",
		"messageId":     "msg-open-b2",
		"text":          "绑定后我是谁？",
	})
	if wBVerified.Code != 200 {
		t.Fatalf("bound user B failed: %d %s", wBVerified.Code, wBVerified.Body.String())
	}
	var respBV map[string]any
	_ = json.Unmarshal(wBVerified.Body.Bytes(), &respBV)
	extBV, _ := respBV["externalKey"].(string)
	if !strings.HasPrefix(extBV, "verified-channel:"+openPubChID+":"+bob+":") {
		t.Fatalf("expected verified-channel externalKey after /bind, got %s", extBV)
	}
	spBV, _ := respBV["speaker"].(map[string]any)
	if spBV["displayName"] != "李鲍勃" || spBV["dingtalkNick"] != "李测试B" {
		t.Fatalf("expected bound user speaker with displayName, got %+v", spBV)
	}

	// 7. Defense-in-depth: even if DB default_agent_id is tampered to private/cross-space agent, unbound inbound returns 403
	if _, err = db.Pool.Exec(ctx, "UPDATE channels SET default_agent_id=$1 WHERE channel_id=$2", bobPrivateAgentID, openPubChID); err != nil {
		t.Fatal(err)
	}
	wForbidden := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-a",
		"senderId":      "ding-u-a",
		"senderNick":    "王测试A",
		"senderStaffId": "staff-unbound-a",
		"messageId":     "msg-open-forbid-1",
		"text":          "尝试访问私有Agent",
	})
	if wForbidden.Code != 403 {
		t.Fatalf("expected 403 for unbound inbound targeting private agent, got %d: %s", wForbidden.Code, wForbidden.Body.String())
	}

	if _, err = db.Pool.Exec(ctx, "UPDATE channels SET default_agent_id=$1 WHERE channel_id=$2", otherNsAgentID, openPubChID); err != nil {
		t.Fatal(err)
	}
	wCross := doJSON("POST", "/api/internal/channels/inbound", "", "", map[string]any{
		"channelId":     openPubChID,
		"accountId":     "corp-1",
		"peerKind":      "DIRECT",
		"peerId":        "dm-a",
		"senderId":      "ding-u-a",
		"senderNick":    "王测试A",
		"senderStaffId": "staff-unbound-a",
		"messageId":     "msg-open-forbid-2",
		"text":          "尝试访问跨空间Agent",
	})
	if wCross.Code != 403 {
		t.Fatalf("expected 403 for unbound inbound targeting cross-space agent, got %d: %s", wCross.Code, wCross.Body.String())
	}
}
