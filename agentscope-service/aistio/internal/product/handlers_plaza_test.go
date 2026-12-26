// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func plazaTestRouter(s *Server) *gin.Engine {
	if s.cfg.InternalToken == "" {
		s.cfg.InternalToken = "test-internal-token-32chars-0000"
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	for _, mw := range s.Middlewares() {
		r.Use(mw)
	}
	s.Register(r)
	return r
}

func plazaReq(t *testing.T, r *gin.Engine, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Builder-Internal-Token", token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestPlazaInternalAuthRequired(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	w := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/queue/stats", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d: %s", w.Code, w.Body.String())
	}
}

func TestPlazaUserBotPrefsIsolation(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	botID := "pub-bot-" + plazaNewID()[:8]
	userA := "uA-" + plazaNewID()[:6]
	userB := "uB-" + plazaNewID()[:6]

	w := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/prefs/"+userA+"/"+botID, map[string]any{
		"rules":       "User A private rule",
		"subscribed":  true,
		"preferences": []string{"prefer Chinese"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put pref A failed: %d %s", w.Code, w.Body.String())
	}
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/prefs/"+userB+"/"+botID, map[string]any{
		"rules": "User B secret rule",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put pref B failed: %d %s", w.Code, w.Body.String())
	}

	wA := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/prefs/"+userA+"/"+botID, nil)
	var prefA plazaUserBotPref
	if err := json.Unmarshal(wA.Body.Bytes(), &prefA); err != nil {
		t.Fatal(err)
	}
	if prefA.Rules != "User A private rule" || !prefA.Subscribed {
		t.Fatalf("unexpected prefA: %+v", prefA)
	}

	wB := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/prefs/"+userB+"/"+botID, nil)
	var prefB plazaUserBotPref
	if err := json.Unmarshal(wB.Body.Bytes(), &prefB); err != nil {
		t.Fatal(err)
	}
	if prefB.Rules != "User B secret rule" || prefB.Subscribed {
		t.Fatalf("unexpected prefB (cross-user leak!): %+v", prefB)
	}
}

func TestPlazaDispatchQueuePartitionSerializationAndRetryDeadLetter(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	partA := "comm:u1:botA-" + plazaNewID()[:6]
	partB := "comm:u1:botB-" + plazaNewID()[:6]
	// Isolate repeated runs (-count=N): earlier iterations leave pending rows behind, and the
	// global claim would pick those older rows first, starving this iteration's partitions.
	_, _ = s.db.Pool.Exec(t.Context(), `DELETE FROM cp.plaza_dispatch_queue`)

	// Enqueue 2 items on partA and 1 item on partB
	for i := 0; i < 2; i++ {
		w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/enqueue", map[string]any{
			"kind":          "bot_wakeup",
			"partition_key": partA,
			"user_id":       "u1",
			"target_bot_id": "botA",
			"max_attempts":  2,
			"payload":       map[string]any{"idx": i},
		})
		if w.Code != http.StatusOK {
			t.Fatalf("enqueue failed: %d %s", w.Code, w.Body.String())
		}
	}
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/enqueue", map[string]any{
		"kind":          "bot_wakeup",
		"partition_key": partB,
		"user_id":       "u1",
		"target_bot_id": "botB",
		"max_attempts":  2,
		"payload":       map[string]any{"idx": 99},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("enqueue partB failed: %d %s", w.Code, w.Body.String())
	}

	// Claim concurrently with 6 workers: at most 1 item from partA and 1 from partB should be active at once.
	var mu sync.Mutex
	claimedByPart := map[string][]plazaQueueItem{}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{"lease_ms": 5000})
			if cw.Code != http.StatusOK {
				return
			}
			var resp struct {
				Item *plazaQueueItem `json:"item"`
			}
			if json.Unmarshal(cw.Body.Bytes(), &resp) == nil && resp.Item != nil {
				mu.Lock()
				claimedByPart[resp.Item.PartitionKey] = append(claimedByPart[resp.Item.PartitionKey], *resp.Item)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(claimedByPart[partA]) != 1 {
		t.Fatalf("expected exactly 1 active claim on partA (partition serialization), got %d", len(claimedByPart[partA]))
	}
	if len(claimedByPart[partB]) != 1 {
		t.Fatalf("expected 1 parallel claim on partB, got %d", len(claimedByPart[partB]))
	}

	// Simulate 409 Conflict retry on partA item #1, then second failure -> dead_letter
	itemA1 := claimedByPart[partA][0]
	rw1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/"+itemA1.ID+"/retry", map[string]any{
		"delay_ms": 10,
		"error":    "HTTP 409 Conflict",
	})
	if rw1.Code != http.StatusOK {
		t.Fatalf("retry 1 failed: %d %s", rw1.Code, rw1.Body.String())
	}
	var rr1 map[string]any
	_ = json.Unmarshal(rw1.Body.Bytes(), &rr1)
	if rr1["status"] != "pending" {
		t.Fatalf("expected pending after 1st retry, got %v", rr1)
	}

	time.Sleep(25 * time.Millisecond)
	// Complete partB
	plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/"+claimedByPart[partB][0].ID+"/complete", nil)

	// Re-claim itemA1 (attempt 2 of 2) -> retry should move it to dead_letter
	cw2 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/claim", map[string]any{"lease_ms": 5000})
	var resp2 struct {
		Item *plazaQueueItem `json:"item"`
	}
	_ = json.Unmarshal(cw2.Body.Bytes(), &resp2)
	if resp2.Item == nil {
		t.Fatalf("expected to claim an item from partA")
	}
	// If it claimed itemA1 (attempts==2), retry -> dead_letter; complete the other one.
	if resp2.Item.ID == itemA1.ID {
		rw2 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/"+itemA1.ID+"/retry", map[string]any{
			"delay_ms": 10,
			"error":    "HTTP 409 persistent",
		})
		var rr2 map[string]any
		_ = json.Unmarshal(rw2.Body.Bytes(), &rr2)
		if rr2["status"] != "dead_letter" {
			t.Fatalf("expected dead_letter after max attempts, got %v", rr2)
		}
	}
}

func TestPlazaGroupRoundHopsAndHalt(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	owner := "uOwner-" + plazaNewID()[:6]

	cw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups", map[string]any{
		"owner_id":           owner,
		"owner_name":         "Owner",
		"name":               "TestGroup-" + plazaNewID()[:6],
		"coordinator_bot_id": "bot1",
		"max_hops":           2,
		"members": []map[string]any{
			{"member_type": "bot", "member_id": "bot1", "display_name": "Bot1"},
			{"member_type": "bot", "member_id": "bot2", "display_name": "Bot2"},
		},
	})
	if cw.Code != http.StatusOK {
		t.Fatalf("create group failed: %d %s", cw.Code, cw.Body.String())
	}
	var gResp struct {
		Group plazaGroup `json:"group"`
	}
	_ = json.Unmarshal(cw.Body.Bytes(), &gResp)
	gid := gResp.Group.ID

	// Post user message starting round 1
	mw1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/messages", map[string]any{
		"start_round": true,
		"sender_type": "user",
		"sender_id":   owner,
		"sender_name": "Owner",
		"content":     "@Bot1 hello",
	})
	var mResp1 struct {
		RoundID string `json:"round_id"`
	}
	_ = json.Unmarshal(mw1.Body.Bytes(), &mResp1)
	if mResp1.RoundID == "" {
		t.Fatalf("expected non-empty round_id")
	}

	// Increment hops up to max_hops=2, 3rd must fail with max_hops_exceeded
	for i := 1; i <= 2; i++ {
		hw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/increment-hop", map[string]any{"round_id": mResp1.RoundID})
		var hr map[string]any
		_ = json.Unmarshal(hw.Body.Bytes(), &hr)
		if hr["allowed"] != true {
			t.Fatalf("hop %d should be allowed, got %v", i, hr)
		}
	}
	hw3 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/increment-hop", map[string]any{"round_id": mResp1.RoundID})
	var hr3 map[string]any
	_ = json.Unmarshal(hw3.Body.Bytes(), &hr3)
	if hr3["allowed"] != false || hr3["reason"] != "max_hops_exceeded" {
		t.Fatalf("expected max_hops_exceeded, got %v", hr3)
	}

	// Enqueue pending relay and halt group -> pending should be canceled
	plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/queue/enqueue", map[string]any{
		"kind":          "group_relay",
		"partition_key": "group:" + gid,
		"group_id":      gid,
		"round_id":      mResp1.RoundID,
		"target_bot_id": "bot2",
	})
	haltW := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/halt", nil)
	var haltR map[string]any
	_ = json.Unmarshal(haltW.Body.Bytes(), &haltR)
	if haltR["canceled_pending"].(float64) < 1 {
		t.Fatalf("expected at least 1 canceled pending task on halt, got %v", haltR)
	}
}

func TestPlazaBotMessagesAndHandoffLifecycle(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	u := "uMsg-" + plazaNewID()[:6]

	// Priority=false silent message
	w1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-messages", map[string]any{
		"user_id":     u,
		"from_bot_id": "botA",
		"to_bot_id":   "botB",
		"priority":    false,
		"content":     "FYI background note",
	})
	if w1.Code != http.StatusOK {
		t.Fatalf("create silent msg failed: %d %s", w1.Code, w1.Body.String())
	}
	var r1 map[string]any
	_ = json.Unmarshal(w1.Body.Bytes(), &r1)
	if r1["status"] != "silent_unread" {
		t.Fatalf("expected silent_unread, got %v", r1)
	}

	// Inbox for botB returns it
	iw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-messages/inbox?userId="+u+"&toBotId=botB", nil)
	var inboxResp struct {
		Items []plazaBotMessage `json:"items"`
	}
	_ = json.Unmarshal(iw.Body.Bytes(), &inboxResp)
	if len(inboxResp.Items) != 1 {
		t.Fatalf("expected 1 unread inbox item, got %d", len(inboxResp.Items))
	}

	// Reply updates handoff to replied
	askID := r1["ask_id"].(string)
	plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-messages/"+askID+"/reply", map[string]any{
		"user_id": u,
		"reply":   "Noted and done",
	})
	hw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/handoffs?userId="+u+"&agentId=botA", nil)
	var hResp struct {
		Items []plazaHandoff `json:"items"`
	}
	_ = json.Unmarshal(hw.Body.Bytes(), &hResp)
	if len(hResp.Items) != 1 || hResp.Items[0].Status != "replied" || hResp.Items[0].Reply != "Noted and done" {
		t.Fatalf("unexpected handoff state: %+v", hResp.Items)
	}
}

func TestPlazaMigrateJSONIdempotent(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	// Clear prior migration marker if any in test DB
	_, _ = s.db.Pool.Exec(t.Context(), "DELETE FROM cp.plaza_kv WHERE ns = 'migration' AND key = 'plaza_json'")

	gid := "grp-mig-" + plazaNewID()[:6]
	payload := map[string]any{
		"groups": []map[string]any{
			{"id": gid, "owner_id": "u-mig", "name": "Migrated Group", "default_bot_id": "b1"},
		},
		"groupMembers": []map[string]any{
			{"group_id": gid, "member_type": "user", "member_id": "u-mig", "display_name": "Alice"},
			{"group_id": gid, "member_type": "bot", "member_id": "b1", "display_name": "Bot1"},
		},
		"groupMessages": []map[string]any{
			{"id": "m-" + plazaNewID()[:6], "group_id": gid, "sender_type": "user", "sender_id": "u-mig", "sender_name": "Alice", "content": "hello migrated"},
		},
		"handoffs": []map[string]any{
			{"id": "h-" + plazaNewID()[:6], "ask_id": "ask-mig-" + plazaNewID()[:6], "user_id": "u-mig", "from_bot_id": "b1", "to_bot_id": "b2", "task": "check report", "reply": "ok"},
		},
	}
	w1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/migrate-json", payload)
	if w1.Code != http.StatusOK {
		t.Fatalf("migrate 1 failed: %d %s", w1.Code, w1.Body.String())
	}
	var res1 map[string]any
	_ = json.Unmarshal(w1.Body.Bytes(), &res1)
	if res1["already_migrated"] != false {
		t.Fatalf("expected already_migrated=false, got %v", res1)
	}

	// Second call must be idempotent
	w2 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/migrate-json", payload)
	var res2 map[string]any
	_ = json.Unmarshal(w2.Body.Bytes(), &res2)
	if res2["already_migrated"] != true {
		t.Fatalf("expected already_migrated=true on second call, got %v", res2)
	}

	// Verify group exists in Postgres
	gw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/groups/"+gid, nil)
	if gw.Code != http.StatusOK {
		t.Fatalf("migrated group not found in PG: %d %s", gw.Code, gw.Body.String())
	}
}

func TestPlazaMigrateJSONKeepsReplyContent(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	_, _ = s.db.Pool.Exec(t.Context(), "DELETE FROM cp.plaza_kv WHERE ns = 'migration' AND key = 'plaza_json'")

	suffix := plazaNewID()[:6]
	user := "u-migrc-" + suffix
	askRC := "ask-rc-" + suffix
	askReply := "ask-rp-" + suffix
	askBoth := "ask-both-" + suffix
	payload := map[string]any{
		"handoffs": []map[string]any{
			// Legacy record storing the reply under reply_content (DB column / API field name).
			{"id": "h-rc-" + suffix, "ask_id": askRC, "user_id": user, "from_bot_id": "b1", "to_bot_id": "b2", "task": "legacy rc", "status": "replied", "reply_content": "历史回复内容"},
			// Legacy record storing the reply under reply.
			{"id": "h-rp-" + suffix, "ask_id": askReply, "user_id": user, "from_bot_id": "b1", "to_bot_id": "b2", "task": "legacy reply", "reply": "reply字段内容"},
			// Both present: non-empty reply wins, reply_content is the fallback.
			{"id": "h-both-" + suffix, "ask_id": askBoth, "user_id": user, "from_bot_id": "b1", "to_bot_id": "b2", "task": "both", "reply": "", "reply_content": "回退内容"},
		},
	}
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/migrate-json", payload)
	if w.Code != http.StatusOK {
		t.Fatalf("migrate failed: %d %s", w.Code, w.Body.String())
	}
	hw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/handoffs?userId="+user, nil)
	var hResp struct {
		Items []plazaHandoff `json:"items"`
	}
	_ = json.Unmarshal(hw.Body.Bytes(), &hResp)
	got := map[string]plazaHandoff{}
	for _, h := range hResp.Items {
		got[h.AskID] = h
	}
	want := map[string]string{askRC: "历史回复内容", askReply: "reply字段内容", askBoth: "回退内容"}
	for ask, text := range want {
		h, ok := got[ask]
		if !ok {
			t.Fatalf("migrated handoff %s missing; got %+v", ask, hResp.Items)
		}
		if h.ReplyContent != text {
			t.Fatalf("handoff %s reply lost: want %q, got reply_content=%q reply=%q", ask, text, h.ReplyContent, h.Reply)
		}
	}
	if got[askRC].Status != "replied" {
		t.Fatalf("expected replied status preserved, got %q", got[askRC].Status)
	}
	if got[askReply].Status != "replied" {
		t.Fatalf("expected replied inferred from reply, got %q", got[askReply].Status)
	}
}

func TestPlazaMaxHopsFusePersistsHalted(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	owner := "uFuse-" + plazaNewID()[:6]
	cw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups", map[string]any{
		"owner_id": owner, "owner_name": "Owner", "name": "Fuse-" + plazaNewID()[:6], "coordinator_bot_id": "bot1", "max_hops": 2,
		"members": []map[string]any{
			{"member_type": "bot", "member_id": "bot1", "display_name": "Bot1"},
			{"member_type": "bot", "member_id": "bot2", "display_name": "Bot2"},
		},
	})
	var gResp struct {
		Group plazaGroup `json:"group"`
	}
	_ = json.Unmarshal(cw.Body.Bytes(), &gResp)
	gid := gResp.Group.ID
	mw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/messages", map[string]any{
		"start_round": true, "sender_type": "user", "sender_id": owner, "sender_name": "Owner", "content": "@Bot1 go",
	})
	var mResp struct {
		RoundID string `json:"round_id"`
	}
	_ = json.Unmarshal(mw.Body.Bytes(), &mResp)
	for i := 0; i < 2; i++ {
		plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/increment-hop", map[string]any{"round_id": mResp.RoundID})
	}
	hw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/groups/"+gid+"/increment-hop", map[string]any{"round_id": mResp.RoundID})
	var hr map[string]any
	_ = json.Unmarshal(hw.Body.Bytes(), &hr)
	if hr["reason"] != "max_hops_exceeded" {
		t.Fatalf("expected max_hops_exceeded, got %v", hr)
	}
	var halted bool
	if err := s.db.Pool.QueryRow(t.Context(), `SELECT halted FROM cp.plaza_groups WHERE id = $1`, gid).Scan(&halted); err != nil {
		t.Fatal(err)
	}
	if !halted {
		t.Fatalf("expected halted=true persisted after max hops fuse")
	}
	gw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/groups/"+gid, nil)
	_ = json.Unmarshal(gw.Body.Bytes(), &gResp)
	if !gResp.Group.Halted {
		t.Fatalf("expected group detail halted=true after fuse, got %s", gw.Body.String())
	}
}

func TestPlazaSilentMessageReadUpdatesHandoff(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	u := "uSilent-" + plazaNewID()[:6]
	w1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-messages", map[string]any{
		"user_id": u, "from_bot_id": "botA", "to_bot_id": "botB", "priority": false, "content": "FYI silent",
	})
	var r1 map[string]any
	_ = json.Unmarshal(w1.Body.Bytes(), &r1)
	askID, _ := r1["ask_id"].(string)
	if r1["status"] != "silent_unread" || askID == "" {
		t.Fatalf("expected silent_unread, got %v", r1)
	}
	mw := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-messages/mark-read", map[string]any{
		"user_id": u, "ids": []string{askID},
	})
	if mw.Code != http.StatusOK {
		t.Fatalf("mark-read failed: %d %s", mw.Code, mw.Body.String())
	}
	hw := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/handoffs?userId="+u, nil)
	var hResp struct {
		Items []plazaHandoff `json:"items"`
	}
	_ = json.Unmarshal(hw.Body.Bytes(), &hResp)
	if len(hResp.Items) != 1 || hResp.Items[0].Status != "read" {
		t.Fatalf("expected handoff status read after silent consumption, got %+v", hResp.Items)
	}
}
