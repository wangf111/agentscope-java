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

func TestNormalizeDingTalkPropertiesAndValidation(t *testing.T) {
	// 1. Omitted robotCode falls back to appKey
	p1 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":    "ding-key-1",
		"appSecret": "ding-sec-1",
	})
	if p1["robotCode"] != "ding-key-1" {
		t.Fatalf("expected robotCode=ding-key-1, got %v", p1["robotCode"])
	}
	if missing, err := validateChannelProperties("dingtalk", p1, nil, false); err != nil {
		t.Fatalf("unexpected validation error: %v (missing=%v)", err, missing)
	}

	// 2. Blank robotCode falls back to appKey
	p2 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":    "ding-key-2",
		"appSecret": "ding-sec-2",
		"robotCode": "   ",
	})
	if p2["robotCode"] != "ding-key-2" {
		t.Fatalf("expected blank robotCode to fall back to appKey, got %v", p2["robotCode"])
	}

	// 3. Explicit robotCode overrides appKey
	p3 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":    "ding-key-3",
		"appSecret": "ding-sec-3",
		"robotCode": "custom-robot-3",
	})
	if p3["robotCode"] != "custom-robot-3" {
		t.Fatalf("expected explicit robotCode preserved, got %v", p3["robotCode"])
	}

	// 4. robotCodeSameAsAppKey restores appKey and strips helper key
	p4 := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":                "ding-key-4",
		"appSecret":             "ding-sec-4",
		"robotCode":             "old-custom",
		"robotCodeSameAsAppKey": true,
	})
	if p4["robotCode"] != "ding-key-4" {
		t.Fatalf("expected robotCode restored to appKey, got %v", p4["robotCode"])
	}
	if _, exists := p4["robotCodeSameAsAppKey"]; exists {
		t.Fatalf("helper key robotCodeSameAsAppKey should be stripped")
	}
}

func TestDingTalkInboundSpeakerAndPublicSpaceRouting(t *testing.T) {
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

	alice := shortID("dt-alice-")
	bob := shortID("dt-bob-")
	if _, err = db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$2,$3,'unused',0)", alice, "alice_"+alice, "张爱丽"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO users(user_id,username,display_name,password_hash,created_at) VALUES($1,$2,$3,'unused',0)", bob, "bob_"+bob, "李鲍勃"); err != nil {
		t.Fatal(err)
	}

	pubNS, err := st.Access().PutNamespace(ctx, &model.Namespace{
		Tenant:      "dt-v2-test",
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
	bobPrivateAgentID := shortID("ag-bob-")
	if _, err = db.Pool.Exec(ctx, "INSERT INTO agents(owner_id,agent_id,name,created_at,updated_at) VALUES($1,$2,'公共助手',1,1)", pubOwner, pubAgentID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO agents(owner_id,agent_id,name,created_at,updated_at) VALUES($1,$2,'Bob私有助手',1,1)", bob, bobPrivateAgentID); err != nil {
		t.Fatal(err)
	}

	s := &Server{db: db, cfg: DefaultConfig()}
	ensureTestVaultMasterKey(s)
	s.SetChannelWorkRuntime(&ChannelWorkRuntime{
		Store: st,
		Namespace: func(ctx context.Context, owner string) (*model.Namespace, error) {
			if owner == pubOwner {
				return pubNS, nil
			}
			if owner == alice {
				return alicePersonalNS, nil
			}
			return nil, store.ErrNotFound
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
	r.PUT("/api/agents/:id/channels/:channelId/default", s.setChannelDefault)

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
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// 1. Create personal DingTalk channel bound to public agent, with robotCode omitted -> backfills appKey
	personalChID := shortID("dt-pers-")
	rec := doJSON("POST", "/api/channels", alice, alice, map[string]any{
		"channelId":      personalChID,
		"type":           "dingtalk",
		"disabled":       false,
		"defaultAgentId": pubAgentID,
		"properties": map[string]any{
			"appKey":    "app-key-pers",
			"appSecret": "app-sec-pers",
		},
	})
	if rec.Code != 200 {
		t.Fatalf("create personal channel bound to public agent failed: %d %s", rec.Code, rec.Body.String())
	}
	var chResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &chResp)
	propsMap, _ := chResp["properties"].(map[string]any)
	if propsMap["robotCode"] != "app-key-pers" {
		t.Fatalf("expected robotCode backfilled to app-key-pers, got %v", propsMap["robotCode"])
	}

	// 2. Update channel with explicit robotCode, then omit robotCode (preserve), then restore via robotCodeSameAsAppKey
	rec = doJSON("PUT", "/api/channels/"+personalChID, alice, alice, map[string]any{
		"properties": map[string]any{"robotCode": "custom-rc-99"},
	})
	if rec.Code != 200 {
		t.Fatalf("update explicit robotCode failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &chResp)
	if chResp["properties"].(map[string]any)["robotCode"] != "custom-rc-99" {
		t.Fatalf("expected custom-rc-99, got %v", chResp["properties"])
	}
	rec = doJSON("PUT", "/api/channels/"+personalChID, alice, alice, map[string]any{
		"properties": map[string]any{"robotCodeSameAsAppKey": true},
	})
	if rec.Code != 200 {
		t.Fatalf("restore robotCode failed: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &chResp)
	if chResp["properties"].(map[string]any)["robotCode"] != "app-key-pers" {
		t.Fatalf("expected robotCode restored to app-key-pers, got %v", chResp["properties"])
	}

	// 3. Reject binding another user's private agent (alice -> bobPrivateAgentID)
	rec = doJSON("PUT", "/api/channels/"+personalChID, alice, alice, map[string]any{
		"defaultAgentId": bobPrivateAgentID,
	})
	if rec.Code != 403 {
		t.Fatalf("expected 403 binding bob private agent, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON("PUT", "/api/agents/"+bobPrivateAgentID+"/channels/"+personalChID+"/default", alice, alice, map[string]any{})
	if rec.Code != 403 {
		t.Fatalf("expected 403 setChannelDefault to bob private agent, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. Pair alice on personal channel and verify inbound DM resolves public agent + speaker
	if _, err = db.Pool.Exec(ctx, "INSERT INTO channel_identities(channel_id,account_id,sender_id,user_id) VALUES($1,'app-key-pers','staff-alice',$2)", personalChID, alice); err != nil {
		t.Fatal(err)
	}
	rec = doJSON("POST", "/api/internal/channels/inbound", "", "", ChannelInbound{
		ChannelID:     personalChID,
		AccountID:     "app-key-pers",
		SenderID:      "staff-alice",
		SenderNick:    "钉钉爱丽",
		SenderStaffID: "staff-alice",
		PeerKind:      "DIRECT",
		PeerID:        "staff-alice",
		MessageID:     "m-pers-1",
		Text:          "我是谁",
	})
	if rec.Code != 200 {
		t.Fatalf("personal channel -> public agent inbound failed: %d %s", rec.Code, rec.Body.String())
	}
	var inResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &inResp)
	if inResp["chat"] != true || inResp["ownerId"] != pubOwner || inResp["agentId"] != pubAgentID {
		t.Fatalf("unexpected inbound routing: %v", inResp)
	}
	sp, _ := inResp["speaker"].(map[string]any)
	if sp["displayName"] != "张爱丽" || sp["dingtalkNick"] != "钉钉爱丽" || sp["senderStaffId"] != "staff-alice" {
		t.Fatalf("unexpected speaker payload: %v", sp)
	}

	// 5. Public-space channel bound to public agent: alice and bob both succeed with isolated externalKeys
	pubChID := shortID("dt-pub-")
	rec = doJSON("POST", "/api/channels", alice, pubOwner, map[string]any{
		"channelId":      pubChID,
		"type":           "dingtalk",
		"disabled":       false,
		"defaultAgentId": pubAgentID,
		"properties": map[string]any{
			"appKey":    "app-key-pub",
			"appSecret": "app-sec-pub",
		},
	})
	if rec.Code != 200 {
		t.Fatalf("create public channel failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO channel_identities(channel_id,account_id,sender_id,user_id) VALUES($1,'app-key-pub','staff-alice',$2),($1,'app-key-pub','staff-bob',$3)", pubChID, alice, bob); err != nil {
		t.Fatal(err)
	}
	recA := doJSON("POST", "/api/internal/channels/inbound", "", "", ChannelInbound{
		ChannelID: pubChID, AccountID: "app-key-pub", SenderID: "staff-alice",
		SenderNick: "钉钉爱丽", SenderStaffID: "staff-alice", PeerKind: "DIRECT", PeerID: "staff-alice", MessageID: "m-pub-a", Text: "我是谁",
	})
	recB := doJSON("POST", "/api/internal/channels/inbound", "", "", ChannelInbound{
		ChannelID: pubChID, AccountID: "app-key-pub", SenderID: "staff-bob",
		SenderNick: "钉钉鲍勃", SenderStaffID: "staff-bob", PeerKind: "DIRECT", PeerID: "staff-bob", MessageID: "m-pub-b", Text: "我是谁",
	})
	if recA.Code != 200 || recB.Code != 200 {
		t.Fatalf("public channel DM failed: A=%d(%s) B=%d(%s)", recA.Code, recA.Body.String(), recB.Code, recB.Body.String())
	}
	var respA, respB map[string]any
	_ = json.Unmarshal(recA.Body.Bytes(), &respA)
	_ = json.Unmarshal(recB.Body.Bytes(), &respB)
	if respA["ownerId"] != pubOwner || respB["ownerId"] != pubOwner {
		t.Fatalf("expected ownerId=%s, got A=%v B=%v", pubOwner, respA["ownerId"], respB["ownerId"])
	}
	extA, _ := respA["externalKey"].(string)
	extB, _ := respB["externalKey"].(string)
	if extA == "" || extB == "" || extA == extB || !strings.Contains(extA, alice) || !strings.Contains(extB, bob) {
		t.Fatalf("expected strictly isolated externalKeys per user: A=%q B=%q", extA, extB)
	}

	// 6. Direct DB tampering pointing alice's channel to bob's private agent -> inbound strictly 403
	if _, err = db.Pool.Exec(ctx, "UPDATE channels SET default_agent_id=$1 WHERE channel_id=$2", bobPrivateAgentID, personalChID); err != nil {
		t.Fatal(err)
	}
	recDeny := doJSON("POST", "/api/internal/channels/inbound", "", "", ChannelInbound{
		ChannelID: personalChID, AccountID: "app-key-pers", SenderID: "staff-alice",
		PeerKind: "DIRECT", PeerID: "staff-alice", MessageID: "m-deny-1", Text: "偷看私聊",
	})
	if recDeny.Code != 403 {
		t.Fatalf("expected 403 for cross-user private agent on inbound, got %d %s", recDeny.Code, recDeny.Body.String())
	}
}
