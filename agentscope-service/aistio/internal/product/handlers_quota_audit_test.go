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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	model "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

func TestAuditSanitizeValue(t *testing.T) {
	input := map[string]any{
		"apiKey":           "sk-live-secret-1234567890",
		"api_key":          "raw-key-value",
		"apiKeyConfigured": true,
		"limitTokens":      10000,
		"usedTokens":       8500,
		"displayName":      "Corp Qwen",
		"nested": map[string]any{
			"appSecret":     "ding-app-secret-xyz",
			"client_secret": "oauth-secret-abc",
			"password":      "P@ssw0rd!",
			"token":         "tok-abcdef",
			"authorization": "Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig",
			"note":          "debug header Bearer secretTokenValue99 and sk-abcdef12345678",
		},
		"items": []any{
			map[string]any{
				"cookie":     "sid=xyz",
				"privateKey": "-----BEGIN PRIVATE KEY-----",
				"safe":       "ok",
			},
		},
	}

	out, ok := SanitizeAuditValue(input).(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T", out)
	}
	if out["apiKey"] != auditRedactedPlaceholder {
		t.Fatalf("apiKey not redacted: %v", out["apiKey"])
	}
	if out["api_key"] != auditRedactedPlaceholder {
		t.Fatalf("api_key not redacted: %v", out["api_key"])
	}
	if out["apiKeyConfigured"] != true {
		t.Fatalf("apiKeyConfigured boolean should be preserved, got %v", out["apiKeyConfigured"])
	}
	if out["limitTokens"] != 10000 || out["usedTokens"] != 8500 {
		t.Fatalf("numeric token counters must not be redacted: limit=%v used=%v", out["limitTokens"], out["usedTokens"])
	}

	nested := out["nested"].(map[string]any)
	for _, k := range []string{"appSecret", "client_secret", "password", "token", "authorization"} {
		if nested[k] != auditRedactedPlaceholder {
			t.Fatalf("nested.%s not redacted: %v", k, nested[k])
		}
	}
	noteStr, _ := nested["note"].(string)
	if strings.Contains(noteStr, "secretTokenValue99") || strings.Contains(noteStr, "sk-abcdef12345678") {
		t.Fatalf("inline bearer/sk secrets were not masked: %q", noteStr)
	}

	items := out["items"].([]any)
	item0 := items[0].(map[string]any)
	if item0["cookie"] != auditRedactedPlaceholder || item0["privateKey"] != auditRedactedPlaceholder {
		t.Fatalf("slice nested secrets not redacted: %+v", item0)
	}
	if item0["safe"] != "ok" {
		t.Fatalf("safe field altered: %v", item0["safe"])
	}
}

func TestResolveAuditActorIDSpoofGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	makeCtx := func(internalTok, realActor string) *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodPost, "/test", nil)
		if internalTok != "" {
			req.Header.Set("X-Builder-Internal-Token", internalTok)
		}
		if realActor != "" {
			req.Header.Set("X-Builder-Real-Actor", realActor)
		}
		c.Request = req
		return c
	}

	const secret = "internal-secret-token-xyz"
	if got := ResolveAuditActorIDWithToken(makeCtx("", "spoof-admin"), secret, "jwt-user"); got != "jwt-user" {
		t.Fatalf("missing internal token must ignore X-Builder-Real-Actor, got %q", got)
	}
	if got := ResolveAuditActorIDWithToken(makeCtx("wrong-token", "spoof-admin"), secret, "jwt-user"); got != "jwt-user" {
		t.Fatalf("wrong internal token must ignore X-Builder-Real-Actor, got %q", got)
	}
	if got := ResolveAuditActorIDWithToken(makeCtx(secret, "real-admin"), secret, "jwt-user"); got != "real-admin" {
		t.Fatalf("matching internal token should accept X-Builder-Real-Actor, got %q", got)
	}
	if got := ResolveAuditActorIDWithToken(makeCtx(secret, ""), secret, "jwt-user"); got != "jwt-user" {
		t.Fatalf("empty X-Builder-Real-Actor should fall back to jwt-user, got %q", got)
	}
}

func TestQuotaRulesCRUDAndRBAC(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "qa-admin-" + suffix
	uBotAdmin := "qa-botadmin-" + suffix
	uMember := "qa-member-" + suffix
	botOwned := "qa-bot-owned-" + suffix
	botOther := "qa-bot-other-" + suffix

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role)
		 VALUES ($1, 'admin'), ($2, 'bot_admin'), ($3, 'member')
		 ON CONFLICT DO NOTHING`,
		uAdmin, uBotAdmin, uMember,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.agent_creator_meta (owner_id, agent_id, created_by, created_at)
		 VALUES ('public', $1, $2, 1), ('public', $3, $4, 1)
		 ON CONFLICT DO NOTHING`,
		botOwned, uBotAdmin, botOther, uAdmin,
	); err != nil {
		t.Fatalf("seed bot creator meta: %v", err)
	}

	var ruleIDs []string
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range ruleIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.token_quota_rules WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE actor_user_id IN ($1,$2,$3)`, uAdmin, uBotAdmin, uMember)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.agent_creator_meta WHERE agent_id IN ($1,$2)`, botOwned, botOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1,$2,$3)`, uAdmin, uBotAdmin, uMember)
	})

	// 1. Member cannot list or create rules -> 403 + denied audit
	w := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/quota/rules?actorUserId="+uMember, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member GET /quota/rules expected 403, got %d: %s", w.Code, w.Body.String())
	}
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", map[string]any{
		"actorUserId": uMember,
		"scopeType":   "user",
		"scopeId":     uMember,
		"period":      "daily",
		"limitTokens": 1000,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member POST /quota/rules expected 403, got %d", w.Code)
	}

	// 2. Admin creates agent rules for botOwned & botOther + user rule
	createRule := func(payload map[string]any) TokenQuotaRule {
		w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", payload)
		if w.Code != http.StatusCreated {
			t.Fatalf("create rule failed: %d %s", w.Code, w.Body.String())
		}
		var out TokenQuotaRule
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode rule: %v", err)
		}
		ruleIDs = append(ruleIDs, out.ID)
		return out
	}

	rOwned := createRule(map[string]any{
		"actorUserId": uAdmin, "scopeType": "agent", "scopeId": botOwned,
		"period": "daily", "limitTokens": 5000, "warnPercent": 80, "action": "block",
	})
	_ = createRule(map[string]any{
		"actorUserId": uAdmin, "scopeType": "agent", "scopeId": botOther,
		"period": "daily", "limitTokens": 5000, "warnPercent": 80, "action": "warn",
	})
	rUser := createRule(map[string]any{
		"actorUserId": uAdmin, "scopeType": "user", "scopeId": uMember,
		"period": "monthly", "limitTokens": 20000, "warnPercent": 75, "action": "warn",
	})

	// 3. Duplicate scope+period -> 409 Conflict
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", map[string]any{
		"actorUserId": uAdmin, "scopeType": "agent", "scopeId": botOwned,
		"period": "daily", "limitTokens": 9999,
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate rule expected 409, got %d: %s", w.Code, w.Body.String())
	}

	// 4. bot_admin only sees botOwned rule, cannot create/update/delete
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/quota/rules?actorUserId="+uBotAdmin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("bot_admin GET /quota/rules expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []TokenQuotaRule `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != rOwned.ID {
		t.Fatalf("bot_admin should only see botOwned rule %s, got %+v", rOwned.ID, listResp.Items)
	}

	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/quota/rules/"+rOwned.ID+"?actorUserId="+uBotAdmin, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("bot_admin DELETE expected 403, got %d", w.Code)
	}

	// 5. Admin updates & deletes rule
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/quota/rules/"+rUser.ID, map[string]any{
		"actorUserId": uAdmin, "limitTokens": 30000, "action": "block",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("admin PUT expected 200, got %d: %s", w.Code, w.Body.String())
	}
	w = plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/quota/rules/"+rUser.ID+"?actorUserId="+uAdmin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin DELETE expected 200, got %d: %s", w.Code, w.Body.String())
	}

	// Verify denied audit rows were recorded for member
	var deniedCnt int
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cp.admin_audit_logs WHERE actor_user_id = $1 AND status = 'denied'`, uMember,
	).Scan(&deniedCnt); err != nil || deniedCnt < 2 {
		t.Fatalf("expected >=2 denied audit rows for member, got %d err=%v", deniedCnt, err)
	}
}

func TestQuotaUsageAggregationAndRuntimeEnforcement(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "qe-admin-" + suffix
	uEmp1 := "qe-emp1-" + suffix
	uEmp2 := "qe-emp2-" + suffix
	uOther := "qe-other-" + suffix
	dept := "研发一部-" + suffix
	botID := "qe-bot-" + suffix
	chID := "qe-ch-" + suffix
	sessEmp1 := "qe-sess1-" + suffix
	sessEmp2 := "qe-sess2-" + suffix
	sessTask := "qe-sesstask-" + suffix

	hadDPTable := s.pgTableExists(ctx, "dp.builder_session_event")
	if !hadDPTable {
		// Verify missing dp.builder_session_event gracefully returns 0 usage without error.
		sMs, eMs, _ := quotaPeriodBounds("daily", time.Now(), loadShanghaiLocation())
		u0, err0 := s.computeQuotaUsageForPeriod(ctx, sMs, eMs)
		if err0 != nil || u0.globalTotal != 0 {
			t.Fatalf("expected graceful 0 usage when dp.builder_session_event missing, got %+v err=%v", u0, err0)
		}
		if _, err := s.db.Pool.Exec(ctx, `
			CREATE SCHEMA IF NOT EXISTS dp;
			CREATE TABLE IF NOT EXISTS dp.builder_session_event (
				row_id       BIGSERIAL PRIMARY KEY,
				event_id     VARCHAR(64) NOT NULL UNIQUE,
				session_id   VARCHAR(64) NOT NULL,
				seq          BIGINT NOT NULL,
				event_type   VARCHAR(64) NOT NULL,
				payload_json TEXT,
				processed_at BIGINT,
				created_at   BIGINT NOT NULL
			);
		`); err != nil {
			t.Fatalf("ensure dp.builder_session_event: %v", err)
		}
	}

	nowMs := time.Now().UnixMilli()
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.users (user_id, username, password_hash, created_at)
		 VALUES ($1, $1, 'x', $2) ON CONFLICT DO NOTHING`,
		uEmp1, nowMs,
	); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role)
		 VALUES ($1,'admin'), ($2,'member'), ($3,'member'), ($4,'member')
		 ON CONFLICT DO NOTHING`,
		uAdmin, uEmp1, uEmp2, uOther,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_profiles (user_id, employee_no, display_name, department)
		 VALUES ($1, 'E001', '张三', $4), ($2, 'E002', '李四', $4), ($3, 'E003', '王五', '')
		 ON CONFLICT (user_id) DO UPDATE SET department = EXCLUDED.department`,
		uEmp1, uEmp2, uOther, dept,
	); err != nil {
		t.Fatalf("seed profiles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.agents (owner_id, agent_id, name, created_at, updated_at)
		 VALUES ($1, $2, 'Quota Bot', $3, $3)
		 ON CONFLICT DO NOTHING`,
		uEmp1, botID, nowMs,
	); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.sessions (session_id, owner_id, agent_id, environment_id, status, created_at, updated_at)
		 VALUES ($1, $4, $6, 'env-test', 'idle', $7, $7), ($2, $5, $6, 'env-test', 'idle', $7, $7), ($3, $4, $6, 'env-test', 'idle', $7, $7)
		 ON CONFLICT DO NOTHING`,
		sessEmp1, sessEmp2, sessTask, uEmp1, uEmp2, botID, nowMs,
	); err != nil {
		t.Fatalf("seed sessions: %v", err)
	}
	// Seed token usage: emp1 = 6000, emp2 = 5000 -> dept total = 11000!
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO dp.builder_session_event (event_id, session_id, seq, event_type, payload_json, created_at)
		 VALUES
		   ($4, $1, 1, 'span.model_request_end', '{"usage":{"inputTokens":4000,"outputTokens":2000,"totalTokens":6000}}', $3),
		   ($5, $2, 1, 'span.model_request_end', '{"usage":{"inputTokens":3000,"outputTokens":2000,"totalTokens":5000}}', $3)`,
		sessEmp1, sessEmp2, nowMs, "qe-ev1-"+suffix, "qe-ev2-"+suffix,
	); err != nil {
		t.Fatalf("seed usage events: %v", err)
	}

	var ruleIDs []string
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range ruleIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.token_quota_rules WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM dp.builder_session_event WHERE session_id IN ($1,$2,$3)`, sessEmp1, sessEmp2, sessTask)
		if !hadDPTable {
			_, _ = s.db.Pool.Exec(bg, `DROP TABLE IF EXISTS dp.builder_session_event`)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.sessions WHERE session_id IN ($1,$2,$3)`, sessEmp1, sessEmp2, sessTask)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.channel_identities WHERE channel_id = $1`, chID)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.channels WHERE channel_id = $1`, chID)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.agents WHERE agent_id = $1`, botID)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE actor_user_id IN ($1,$2,$3,$4) OR target_id = ANY($5)`, uAdmin, uEmp1, uEmp2, uOther, ruleIDs)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_profiles WHERE user_id IN ($1,$2,$3)`, uEmp1, uEmp2, uOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1,$2,$3,$4)`, uAdmin, uEmp1, uEmp2, uOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.users WHERE user_id = $1`, uEmp1)
	})

	// 1. Warn rule on user uEmp1: limit 7000, warn 80% (used 6000 = 85.7% -> warn, allowed=true)
	w := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", map[string]any{
		"actorUserId": uAdmin, "scopeType": "user", "scopeId": uEmp1,
		"period": "daily", "limitTokens": 7000, "warnPercent": 80, "action": "warn",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create warn rule: %d %s", w.Code, w.Body.String())
	}
	var rWarn TokenQuotaRule
	_ = json.Unmarshal(w.Body.Bytes(), &rWarn)
	ruleIDs = append(ruleIDs, rWarn.ID)

	eval1, err := s.EvaluateTokenQuota(ctx, uEmp1, botID, "web")
	if err != nil {
		t.Fatalf("EvaluateTokenQuota warn: %v", err)
	}
	if !eval1.Allowed || eval1.Blocked || !eval1.Warning {
		t.Fatalf("expected warn+allowed, got %+v", eval1)
	}
	// Repeat call -> deduped (still 1 audit row)
	_, _ = s.EvaluateTokenQuota(ctx, uEmp1, botID, "web")
	var warnAuditCnt int
	_ = s.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cp.admin_audit_logs WHERE action = 'quota.warned' AND target_id = $1`, rWarn.ID,
	).Scan(&warnAuditCnt)
	if warnAuditCnt != 1 {
		t.Fatalf("expected deduped 1 quota.warned row, got %d", warnAuditCnt)
	}

	// 2. Department block rule: limit 10000 (emp1 6000 + emp2 5000 = 11000 >= 10000 -> BLOCK!)
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", map[string]any{
		"actorUserId": uAdmin, "scopeType": "department", "scopeId": dept,
		"period": "monthly", "limitTokens": 10000, "warnPercent": 80, "action": "block",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create dept block rule: %d %s", w.Code, w.Body.String())
	}
	var rDept TokenQuotaRule
	_ = json.Unmarshal(w.Body.Bytes(), &rDept)
	ruleIDs = append(ruleIDs, rDept.ID)

	// Unassigned user uOther must NOT be affected by dept rule
	evalOther, err := s.EvaluateTokenQuota(ctx, uOther, "", "web")
	if err != nil || !evalOther.Allowed || evalOther.Blocked {
		t.Fatalf("unassigned user should not be blocked by dept rule: %+v err=%v", evalOther, err)
	}

	// Check endpoint for uEmp1 -> blocked=true
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/quota/check?actorUserId="+uEmp1+"&agentId="+botID+"&source=web", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("quota/check status %d: %s", w.Code, w.Body.String())
	}
	var checkResp QuotaEvaluationResult
	_ = json.Unmarshal(w.Body.Bytes(), &checkResp)
	if checkResp.Allowed || !checkResp.Blocked || !strings.Contains(checkResp.Message, "部门配额上限") {
		t.Fatalf("expected dept block, got %+v", checkResp)
	}

	// Hook 2: postSessionWakePayload (scheduled) must return QuotaExceededError without calling DataURL
	dataplaneHit := false
	dpSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		dataplaneHit = true
		rw.WriteHeader(http.StatusOK)
	}))
	defer dpSrv.Close()
	origDataURL := s.cfg.DataURL
	s.cfg.DataURL = dpSrv.URL
	defer func() { s.cfg.DataURL = origDataURL }()

	wakeErr := s.postSessionWakePayload(ctx, sessTask, uEmp1, map[string]any{"text": "cron trigger"})
	var qErr *QuotaExceededError
	if !errors.As(wakeErr, &qErr) {
		t.Fatalf("expected QuotaExceededError from postSessionWakePayload, got %v", wakeErr)
	}
	if dataplaneHit {
		t.Fatalf("dataplane must NOT be called when blocked by quota")
	}

	// Hook 4: receiveChannelInbound (DingTalk) must return 200 + {"reply": "..."} and NO chat:true
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.channels (channel_id, owner_id, type, default_agent_id, disabled, created_at, updated_at)
		 VALUES ($1, $2, 'dingtalk', $3, FALSE, $4, $4)`,
		chID, uEmp1, botID, nowMs,
	); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.channel_identities (channel_id, account_id, sender_id, user_id)
		 VALUES ($1, 'acc1', 'dt-staff-1', $2)`,
		chID, uEmp1,
	); err != nil {
		t.Fatalf("seed channel identity: %v", err)
	}
	st, stErr := store.Open(ctx, store.Config{Driver: store.DriverPostgres, PostgresDSN: os.Getenv("AISTIO_TEST_POSTGRES_DSN")})
	if stErr != nil {
		t.Fatalf("open store for channel work: %v", stErr)
	}
	t.Cleanup(func() { _ = st.Close() })
	origChWork := s.channelWork
	s.channelWork = &ChannelWorkRuntime{
		Store: st,
		Namespace: func(ctx context.Context, owner string) (*model.Namespace, error) {
			return &model.Namespace{Kind: "personal", Owner: uEmp1}, nil
		},
	}
	defer func() { s.channelWork = origChWork }()

	chRouter := gin.New()
	chRouter.POST("/api/internal/channels/inbound", s.receiveChannelInbound)
	inBody, _ := json.Marshal(ChannelInbound{
		ChannelID: chID,
		AccountID: "acc1",
		MessageID: "msg-" + suffix,
		SenderID:  "dt-staff-1",
		PeerKind:  "DIRECT",
		PeerID:    "dt-staff-1",
		Text:      "你好",
	})
	chReq := httptest.NewRequest(http.MethodPost, "/api/internal/channels/inbound", bytes.NewReader(inBody))
	chReq.Header.Set("Content-Type", "application/json")
	chW := httptest.NewRecorder()
	chRouter.ServeHTTP(chW, chReq)
	if chW.Code != http.StatusOK {
		t.Fatalf("dingtalk inbound expected 200, got %d: %s", chW.Code, chW.Body.String())
	}
	var chResp map[string]any
	_ = json.Unmarshal(chW.Body.Bytes(), &chResp)
	if chResp["chat"] == true {
		t.Fatalf("dingtalk inbound must NOT return chat:true when blocked, got %+v", chResp)
	}
	replyStr, _ := chResp["reply"].(string)
	if !strings.Contains(replyStr, "配额上限") {
		t.Fatalf("dingtalk inbound expected Chinese quota block reply, got %q", replyStr)
	}

	// Dedup check: quota.blocked audit row must be 1 for rDept
	var blockAuditCnt int
	_ = s.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cp.admin_audit_logs WHERE action = 'quota.blocked' AND target_id = $1`, rDept.ID,
	).Scan(&blockAuditCnt)
	if blockAuditCnt != 1 {
		t.Fatalf("expected deduped 1 quota.blocked row, got %d", blockAuditCnt)
	}

	// Member status endpoint must NOT leak allRules / managedBotRules
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/quota/status?actorUserId="+uEmp1, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member quota/status expected 200, got %d", w.Code)
	}
	var memStatus map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &memStatus)
	if _, hasAll := memStatus["allRules"]; hasAll {
		t.Fatalf("member quota/status must not expose allRules")
	}
	if _, hasManaged := memStatus["managedBotRules"]; hasManaged {
		t.Fatalf("member quota/status must not expose managedBotRules")
	}
}

func TestAuditLogsFiveCategoriesAndRBAC(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "al-admin-" + suffix
	uBotAdmin := "al-botadmin-" + suffix
	uMember := "al-member-" + suffix
	botOwned := "al-bot-owned-" + suffix
	botOther := "al-bot-other-" + suffix
	secretAPIKey := "sk-audit-test-never-leak-999999"
	secretAppSec := "ding-app-secret-never-leak-888888"

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role)
		 VALUES ($1,'admin'), ($2,'bot_admin'), ($3,'member')
		 ON CONFLICT DO NOTHING`,
		uAdmin, uBotAdmin, uMember,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.agent_creator_meta (owner_id, agent_id, created_by, created_at)
		 VALUES ('public', $1, $2, 1), ('public', $3, $4, 1)
		 ON CONFLICT DO NOTHING`,
		botOwned, uBotAdmin, botOther, uAdmin,
	); err != nil {
		t.Fatalf("seed bot creator meta: %v", err)
	}

	var modelID, ruleID string
	t.Cleanup(func() {
		bg := context.Background()
		if modelID != "" {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.platform_models WHERE id = $1`, modelID)
		}
		if ruleID != "" {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.token_quota_rules WHERE id = $1`, ruleID)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.bot_model_configs WHERE agent_id IN ($1,$2)`, botOwned, botOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE actor_user_id IN ($1,$2,$3) OR target_id IN ($4,$5)`, uAdmin, uBotAdmin, uMember, botOwned, botOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.agent_creator_meta WHERE agent_id IN ($1,$2)`, botOwned, botOther)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1,$2,$3)`, uAdmin, uBotAdmin, uMember)
	})

	// Category 1: Enterprise role change
	w := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/enterprise/users/"+uMember+"/roles", map[string]any{
		"roles":      []string{"member"},
		"granted_by": uAdmin,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("role update failed: %d %s", w.Code, w.Body.String())
	}

	// Category 2: Platform model + Bot model configs (with secret key that must never leak)
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/models/platform", map[string]any{
		"actorUserId": uAdmin, "displayName": "Audit Model", "protocol": "openai",
		"modelId": "qwen3-max", "baseUrl": "http://10.0.0.10:8000/v1", "apiKey": secretAPIKey,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create platform model failed: %d %s", w.Code, w.Body.String())
	}
	var pm platformModelView
	_ = json.Unmarshal(w.Body.Bytes(), &pm)
	modelID = pm.ID

	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botOwned, map[string]any{
		"actorUserId": uAdmin, "modelSource": "platform", "modelRefId": modelID, "locked": true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put botOwned model failed: %d %s", w.Code, w.Body.String())
	}
	w = plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/models/bots/"+botOther, map[string]any{
		"actorUserId": uAdmin, "modelSource": "platform", "modelRefId": modelID, "locked": false,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("put botOther model failed: %d %s", w.Code, w.Body.String())
	}

	// Category 3: Quota rule create
	w = plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/quota/rules", map[string]any{
		"actorUserId": uAdmin, "scopeType": "agent", "scopeId": botOwned,
		"period": "monthly", "limitTokens": 50000, "action": "warn",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create quota rule failed: %d %s", w.Code, w.Body.String())
	}
	var qr TokenQuotaRule
	_ = json.Unmarshal(w.Body.Bytes(), &qr)
	ruleID = qr.ID

	// Category 4 & 5: Connector & Channel audit entries (testing sanitization of appSecret)
	_ = s.RecordAdminAudit(ctx, AdminAuditEntry{
		ActorUserID: uAdmin, Action: "connector.template.create",
		TargetType: "connector_template", TargetID: "tpl-" + suffix,
		Summary: map[string]any{"templateId": "tpl-" + suffix, "token": "secret-conn-tok"},
		Status:  "success", Source: "api",
	})
	_ = s.RecordAdminAudit(ctx, AdminAuditEntry{
		ActorUserID: uAdmin, Action: "channel.create",
		TargetType: "channel", TargetID: "ch-" + suffix,
		Summary: map[string]any{"channelId": "ch-" + suffix, "appSecret": secretAppSec},
		Status:  "success", Source: "api",
	})

	// Admin queries audit logs with limit=500 -> clamped to 100, zero plaintext secrets
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/audit/logs?actorUserId="+uAdmin+"&actor="+uAdmin+"&limit=500", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin audit/logs failed: %d %s", w.Code, w.Body.String())
	}
	bodyStr := w.Body.String()
	if strings.Contains(bodyStr, secretAPIKey) || strings.Contains(bodyStr, secretAppSec) || strings.Contains(bodyStr, "secret-conn-tok") {
		t.Fatalf("audit logs leaked plaintext secret!")
	}
	var adminLogs struct {
		Total int                 `json:"total"`
		Limit int                 `json:"limit"`
		Items []adminAuditLogItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &adminLogs); err != nil {
		t.Fatalf("decode adminLogs: %v", err)
	}
	if adminLogs.Limit != 100 {
		t.Fatalf("expected limit clamped to 100, got %d", adminLogs.Limit)
	}
	if adminLogs.Total < 6 {
		t.Fatalf("expected >= 6 audit logs for admin, got %d", adminLogs.Total)
	}

	// bot_admin sees botOwned audit (model.bot.update on botOwned), MUST NOT see botOther or role/channel/model.platform
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/audit/logs?actorUserId="+uBotAdmin+"&limit=50", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("bot_admin audit/logs failed: %d %s", w.Code, w.Body.String())
	}
	var botAdminLogs struct {
		Items []adminAuditLogItem `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &botAdminLogs)
	foundOwned := false
	for _, it := range botAdminLogs.Items {
		if it.TargetID == botOther || it.Action == "enterprise.roles.update" || it.Action == "channel.create" {
			t.Fatalf("bot_admin leaked unauthorized audit row: %+v", it)
		}
		if it.TargetType == "agent" && it.TargetID == botOwned {
			foundOwned = true
		}
	}
	if !foundOwned {
		t.Fatalf("bot_admin should see audit log for owned bot %s", botOwned)
	}

	// member gets 403
	w = plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/audit/logs?actorUserId="+uMember, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member audit/logs expected 403, got %d", w.Code)
	}
}
