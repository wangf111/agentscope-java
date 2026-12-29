// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestTokenUsageInternalTokenAndValidation(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken

	// 1. Missing internal token -> 401
	w := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId=u1&scope=member", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Missing actorUserId -> 400
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?scope=member", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without actorUserId, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Invalid custom range: bad date format
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId=u1&scope=member&range=custom&from=2026-13-40&to=2026-12-26", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid date, got %d: %s", w.Code, w.Body.String())
	}

	// 4. Invalid custom range: from > to
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId=u1&scope=member&range=custom&from=2026-12-26&to=2026-12-20", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for from > to, got %d: %s", w.Code, w.Body.String())
	}

	// 5. Invalid custom range: span > 366 days
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId=u1&scope=member&range=custom&from=2025-01-01&to=2026-12-26", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for span > 366 days, got %d: %s", w.Code, w.Body.String())
	}

	// 6. Empty DB without dp.builder_session_event -> graceful 200 zero summary
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId=u1&scope=admin&range=7d", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected graceful 200 when dp.builder_session_event absent, got %d: %s", w.Code, w.Body.String())
	}
	var resp tokenUsageSummaryResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode empty summary: %v", err)
	}
	var usageRows int
	if s.pgTableExists(t.Context(), "dp.builder_session_event") {
		_ = s.db.Pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM dp.builder_session_event`).Scan(&usageRows)
	}
	if usageRows == 0 && (resp.Overview.TotalTokens != 0 || resp.Overview.CallCount != 0) {
		t.Fatalf("unexpected empty summary: %+v", resp)
	}
	if len(resp.DailyTrend) != 7 {
		t.Fatalf("unexpected empty summary: %+v", resp)
	}
}

func TestTokenUsageCrossChannelAndThreeTierRBAC(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "tu-admin-" + suffix
	uBotAdmin := "tu-botadm-" + suffix
	uMember := "tu-member-" + suffix
	botManaged := "tu-bot-m-" + suffix
	botOther := "tu-bot-o-" + suffix
	staffBound := "dt-staff-bound-" + suffix
	staffUnbound := "dt-staff-unbound-" + suffix

	sessWeb := "tu-sess-web-" + suffix
	sessDtVerified := "tu-sess-dtv-" + suffix
	sessDtUnboundMerged := "tu-sess-dtum-" + suffix
	sessDtUnboundRaw := "tu-sess-dtur-" + suffix
	sessScheduled := "tu-sess-sched-" + suffix

	evIDs := []string{
		"tu-ev-1-" + suffix,
		"tu-ev-2-" + suffix,
		"tu-ev-3-" + suffix,
		"tu-ev-4-" + suffix,
		"tu-ev-5-" + suffix,
	}

	hadDPEvent := s.pgTableExists(ctx, "dp.builder_session_event")
	hadRTAgentTasks := s.pgTableExists(ctx, "rt.agent_tasks")

	if !hadDPEvent {
		if _, err := s.db.Pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS dp`); err != nil {
			t.Fatalf("create schema dp: %v", err)
		}
		if _, err := s.db.Pool.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS dp.builder_session_event (
				row_id       BIGSERIAL PRIMARY KEY,
				event_id     VARCHAR(64) NOT NULL UNIQUE,
				session_id   VARCHAR(64) NOT NULL,
				seq          BIGINT NOT NULL,
				event_type   VARCHAR(64) NOT NULL,
				payload_json TEXT,
				processed_at BIGINT,
				created_at   BIGINT NOT NULL
			)
		`); err != nil {
			t.Fatalf("create dp.builder_session_event: %v", err)
		}
	}
	if !hadRTAgentTasks {
		if _, err := s.db.Pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS rt`); err != nil {
			t.Fatalf("create schema rt: %v", err)
		}
		if _, err := s.db.Pool.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS rt.agent_tasks (
				id                    TEXT PRIMARY KEY,
				agent_id              TEXT NOT NULL,
				accountable_human_ref TEXT,
				session_id            TEXT
			)
		`); err != nil {
			t.Fatalf("create rt.agent_tasks: %v", err)
		}
	}

	t.Cleanup(func() {
		for _, eid := range evIDs {
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM dp.builder_session_event WHERE event_id = $1`, eid)
		}
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.agent_tasks WHERE session_id = $1`, sessScheduled)
		for _, sid := range []string{sessWeb, sessDtVerified, sessDtUnboundMerged, sessDtUnboundRaw, sessScheduled} {
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.sessions WHERE session_id = $1`, sid)
		}
		for _, aid := range []string{botManaged, botOther} {
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.agent_creator_meta WHERE agent_id = $1`, aid)
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.agents WHERE agent_id = $1`, aid)
		}
		for _, uid := range []string{uAdmin, uBotAdmin, uMember} {
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.enterprise_user_profiles WHERE user_id = $1`, uid)
			_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.users WHERE user_id = $1`, uid)
		}
		if !hadDPEvent {
			_, _ = s.db.Pool.Exec(ctx, `DROP TABLE IF EXISTS dp.builder_session_event`)
		}
		if !hadRTAgentTasks {
			_, _ = s.db.Pool.Exec(ctx, `DROP TABLE IF EXISTS rt.agent_tasks`)
		}
	})

	nowMs := time.Now().UnixMilli()
	for _, u := range []struct {
		id, username, empNo, name, dept, staffID string
	}{
		{uAdmin, "tu_admin_" + suffix, "BGI001", "王超管", "研究院平台部", ""},
		{uBotAdmin, "tu_botadm_" + suffix, "BGI002", "李Bot管", "研究院算法部", ""},
		{uMember, "tu_member_" + suffix, "BGI003", "张员工", "临床生信部", staffBound},
	} {
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at) VALUES ($1, $2, 'x', 'user', $3)`,
			u.id, u.username, nowMs); err != nil {
			t.Fatalf("insert user %s: %v", u.id, err)
		}
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.enterprise_user_profiles (user_id, employee_no, display_name, department, dingtalk_staff_id) VALUES ($1, $2, $3, $4, $5)`,
			u.id, u.empNo, u.name, u.dept, u.staffID); err != nil {
			t.Fatalf("insert profile %s: %v", u.id, err)
		}
	}

	for _, b := range []struct{ id, owner, creator, name string }{
		{botManaged, "public", uBotAdmin, "科研审批助手"},
		{botOther, "public", uAdmin, "财务报销助手"},
	} {
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.agents (owner_id, agent_id, name, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)`,
			b.owner, b.id, b.name, nowMs); err != nil {
			t.Fatalf("insert agent %s: %v", b.id, err)
		}
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.agent_creator_meta (owner_id, agent_id, created_by, created_at) VALUES ($1, $2, $3, $4)`,
			b.owner, b.id, b.creator, nowMs); err != nil {
			t.Fatalf("insert creator_meta %s: %v", b.id, err)
		}
	}

	for _, sess := range []struct{ sid, owner, aid, extKey string }{
		{sessWeb, uBotAdmin, botOther, ""},
		{sessDtVerified, "public", botManaged, "verified-channel:ch-dt:" + uMember + ":slot1"},
		{sessDtUnboundMerged, "public", botManaged, "unbound-channel:ch-dt:" + staffBound + ":slot1"},
		{sessDtUnboundRaw, "public", botManaged, "unbound-channel:ch-dt:" + staffUnbound + ":slot1"},
		{sessScheduled, "system", botManaged, ""},
	} {
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.sessions (session_id, owner_id, agent_id, environment_id, external_key, created_at, updated_at)
			 VALUES ($1, $2, $3, 'env-local', $4, $5, $5)`,
			sess.sid, sess.owner, sess.aid, sess.extKey, nowMs); err != nil {
			t.Fatalf("insert session %s: %v", sess.sid, err)
		}
	}

	var taskIDType string
	_ = s.db.Pool.QueryRow(ctx, `SELECT data_type FROM information_schema.columns WHERE table_schema='rt' AND table_name='agent_tasks' AND column_name='tenant'`).Scan(&taskIDType)
	if taskIDType == "text" {
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO rt.agent_tasks (id, tenant, namespace, issue_id, orchestration_run_id, run_node_id, agent_id, status, priority, trigger_type, is_leader_task, originator_type, hop_count, team_depth, version, created_at, accountable_human_ref, session_id)
			 VALUES (gen_random_uuid(), 'default', 'default', gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), $1, 'completed', 0, 'schedule', false, 'system', 0, 0, 1, NOW(), $2, $3)`,
			botManaged, uBotAdmin, sessScheduled); err != nil {
			t.Fatalf("insert agent_task: %v", err)
		}
	} else if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO rt.agent_tasks (id, agent_id, accountable_human_ref, session_id) VALUES ($1, $2, $3, $4)`,
		"tu-task-"+suffix, botManaged, uBotAdmin, sessScheduled); err != nil {
		t.Fatalf("insert agent_task: %v", err)
	}

	loc := loadShanghaiLocation()
	tsDay1 := time.Date(2026, 12, 24, 23, 30, 0, 0, loc).UnixMilli()
	tsDay2 := time.Date(2026, 12, 25, 0, 30, 0, 0, loc).UnixMilli()

	for i, ev := range []struct {
		id, sid string
		in, out int64
		ts      int64
	}{
		{evIDs[0], sessWeb, 100, 50, tsDay1},
		{evIDs[1], sessDtVerified, 200, 100, tsDay1},
		{evIDs[2], sessDtUnboundMerged, 400, 100, tsDay2},
		{evIDs[3], sessDtUnboundRaw, 600, 200, tsDay2},
		{evIDs[4], sessScheduled, 300, 150, tsDay2},
	} {
		payload := fmt.Sprintf(`{"usage":{"inputTokens":%d,"outputTokens":%d,"totalTokens":%d}}`, ev.in, ev.out, ev.in+ev.out)
		if _, err := s.db.Pool.Exec(ctx,
			`INSERT INTO dp.builder_session_event (event_id, session_id, seq, event_type, payload_json, created_at)
			 VALUES ($1, $2, $3, 'span.model_request_end', $4, $5)`,
			ev.id, ev.sid, int64(i+1), payload, ev.ts); err != nil {
			t.Fatalf("insert event %s: %v", ev.id, err)
		}
	}

	qs := "&range=custom&from=2026-12-24&to=2026-12-25"

	// 1. Admin view
	wAdmin := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId="+uAdmin+"&scope=admin"+qs, nil)
	if wAdmin.Code != http.StatusOK {
		t.Fatalf("admin summary failed: %d %s", wAdmin.Code, wAdmin.Body.String())
	}
	var adminResp tokenUsageSummaryResponse
	if err := json.Unmarshal(wAdmin.Body.Bytes(), &adminResp); err != nil {
		t.Fatalf("decode admin resp: %v", err)
	}
	if adminResp.Overview.TotalTokens != 2200 || adminResp.Overview.CallCount != 5 {
		t.Fatalf("admin total mismatch: got %+v", adminResp.Overview)
	}
	if len(adminResp.DailyTrend) != 2 || adminResp.DailyTrend[0].TotalTokens != 450 || adminResp.DailyTrend[1].TotalTokens != 1750 {
		t.Fatalf("admin dailyTrend timezone bucket mismatch: %+v", adminResp.DailyTrend)
	}
	foundMember, foundUnbound := false, false
	for _, u := range adminResp.ByUser {
		if u.UserID == uMember && u.TotalTokens == 800 && u.Department == "临床生信部" && !u.IsUnboundDingTalk {
			foundMember = true
		}
		if u.IsUnboundDingTalk && u.TotalTokens == 800 && strings.Contains(u.DisplayName, staffUnbound) {
			foundUnbound = true
		}
	}
	if !foundMember || !foundUnbound {
		t.Fatalf("admin byUser missing expected entries: %+v", adminResp.ByUser)
	}

	// 2. bot_admin view
	wBA := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId="+uBotAdmin+"&scope=bot_admin"+qs, nil)
	if wBA.Code != http.StatusOK {
		t.Fatalf("bot_admin summary failed: %d %s", wBA.Code, wBA.Body.String())
	}
	rawBABody := wBA.Body.String()
	if strings.Contains(rawBABody, uMember) || strings.Contains(rawBABody, "张员工") || strings.Contains(rawBABody, staffUnbound) {
		t.Fatalf("bot_admin response leaked other user info: %s", rawBABody)
	}
	var baResp tokenUsageSummaryResponse
	if err := json.Unmarshal(wBA.Body.Bytes(), &baResp); err != nil {
		t.Fatalf("decode bot_admin resp: %v", err)
	}
	if baResp.Overview.TotalTokens != 600 || baResp.Overview.CallCount != 2 {
		t.Fatalf("bot_admin personal overview mismatch: %+v", baResp.Overview)
	}
	if len(baResp.ByUser) != 0 || len(baResp.ByDepartment) != 0 {
		t.Fatalf("bot_admin must not receive byUser/byDepartment: %+v", baResp)
	}
	if len(baResp.ManagedBots) != 1 || baResp.ManagedBots[0].AgentID != botManaged || baResp.ManagedBots[0].TotalTokens != 2050 {
		t.Fatalf("bot_admin managedBots mismatch: %+v", baResp.ManagedBots)
	}
	wBA403 := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId="+uBotAdmin+"&scope=bot_admin&filterAgentId="+botOther+qs, nil)
	if wBA403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bot_admin querying non-managed bot, got %d: %s", wBA403.Code, wBA403.Body.String())
	}

	// 3. member / reviewer view
	wMem := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId="+uMember+"&scope=member"+qs, nil)
	if wMem.Code != http.StatusOK {
		t.Fatalf("member summary failed: %d %s", wMem.Code, wMem.Body.String())
	}
	rawMemBody := wMem.Body.String()
	if strings.Contains(rawMemBody, uBotAdmin) || strings.Contains(rawMemBody, "李Bot管") || strings.Contains(rawMemBody, staffUnbound) {
		t.Fatalf("member response leaked other user info: %s", rawMemBody)
	}
	var memResp tokenUsageSummaryResponse
	if err := json.Unmarshal(wMem.Body.Bytes(), &memResp); err != nil {
		t.Fatalf("decode member resp: %v", err)
	}
	if memResp.Overview.TotalTokens != 800 || memResp.Overview.CallCount != 2 || len(memResp.ManagedBots) != 0 || len(memResp.ByUser) != 0 {
		t.Fatalf("member overview mismatch: %+v", memResp)
	}
	wMem403 := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/usage/summary?actorUserId="+uMember+"&scope=member&filterUserId="+uBotAdmin+qs, nil)
	if wMem403.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member querying other user, got %d: %s", wMem403.Code, wMem403.Body.String())
	}
}
