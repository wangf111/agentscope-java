// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestPrivateBotCallerConnectors_AllPathsAndFailClosed(t *testing.T) {
	s := delegationTestServer(t)
	ctx := t.Context()
	s.cfg.JWTSecret = "test-jwt-secret-private-bot-caller-32chars"
	s.vaultKey = vaultKey("test-product-vault-master-key", s.cfg.JWTSecret)
	ensureDelegationRuntimeTables(t, s)
	// delegationTestServer already ran migrate, which creates the connector,
	// DWS avatar and enterprise tables used below.

	// Ensure automation tables exist in rt schema for scheduled task caller tests.
	_, _ = s.db.Pool.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS rt`)
	_, _ = s.db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS rt.automations (
		id UUID PRIMARY KEY,
		tenant TEXT NOT NULL DEFAULT 'default',
		namespace TEXT NOT NULL DEFAULT 'default',
		name TEXT NOT NULL DEFAULT '',
		created_by_type TEXT NOT NULL DEFAULT '',
		created_by_ref TEXT
	)`)
	_, _ = s.db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS rt.automation_runs (
		id UUID PRIMARY KEY,
		automation_id UUID NOT NULL,
		agent_task_id UUID,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	_, _ = s.db.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS rt.agent_tasks (
		id UUID PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		accountable_human_ref TEXT NOT NULL DEFAULT ''
	)`)

	const nsOwner = "namespace:default:default"
	suffix := plazaNewID()[:6]
	creatorID := "u_creator_" + suffix
	otherID := "u_other_" + suffix
	adminID := "u_admin_" + suffix
	grantTestNamespaceDiscovery(t, s, creatorID, otherID, adminID)
	privBotID := uuid.New().String()
	createBotID := uuid.New().String()
	pubBotID := uuid.New().String()
	mismatchBotID := uuid.New().String()
	now := nowMillis()

	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.users (user_id, username, password_hash, roles_csv, created_at)
		VALUES ($1, $2, 'x', 'user', $7), ($3, $4, 'x', 'user', $7), ($5, $6, 'x', 'admin', $7)`,
		creatorID, "creator_"+suffix, otherID, "other_"+suffix, adminID, "admin_"+suffix, now)
	if err != nil {
		t.Fatalf("seed users: %v", err)
	}

	seedBot := func(agentID, name, labelsJSON, metaCreator string) {
		_, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.agents (owner_id, agent_id, name, head_version, created_at, updated_at)
			 VALUES ($1, $2, $3, 1, $4, $4)`,
			nsOwner, agentID, name, now)
		if err != nil {
			t.Fatalf("seed cp.agents %s: %v", name, err)
		}
		_, err = s.db.Pool.Exec(ctx,
			`INSERT INTO rt.agents (id, tenant, namespace, agent_key, display_name, description, status, labels)
			 VALUES ($1, 'default', 'default', $2, $3, $3, 'active', $4::jsonb)`,
			agentID, "k-"+agentID[:8], name, labelsJSON)
		if err != nil {
			t.Fatalf("seed rt.agents %s: %v", name, err)
		}
		if metaCreator != "" {
			s.recordAgentCreator(ctx, nsOwner, agentID, metaCreator, now)
		}
	}

	seedBot(privBotID, "UI Private Bot", `{"plaza.visibility":"private","plaza.owner_id":"`+creatorID+`"}`, creatorID)
	seedBot(createBotID, "create_bot Private Bot", `{"plaza.visibility":"private","plaza.owner_id":"`+creatorID+`"}`, creatorID)
	seedBot(pubBotID, "Public Space Bot", `{}`, adminID)
	seedBot(mismatchBotID, "Mismatched Creator Bot", `{"plaza.visibility":"private","plaza.owner_id":"`+creatorID+`"}`, otherID)

	// Seed a connector template + 1 org connector + 1 creator personal connector with a secret.
	tplID := "tpl_pbc_" + suffix
	orgConnID := "gc_org_" + suffix
	personalConnID := "gc_pers_" + suffix
	secretVal := "SUPER_SECRET_PERSONAL_TOKEN_" + suffix

	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.connector_templates
		(template_id, name, description, icon, category, transport, url_template, headers_template_json, query_params_template_json, params_schema_json, allowed_scopes_json, auth_config_json, builtin, published, created_by, created_at, updated_at)
		VALUES ($1, 'Test MCP', 'desc', 'plug', 'test', 'streamable-http', '{{baseUrl}}', '{"Authorization":"Bearer {{apiKey}}"}', '{}', '[{"key":"baseUrl","label":"URL","type":"string","required":true},{"key":"apiKey","label":"Key","type":"secret","required":true}]', '["org","personal"]', '{}', FALSE, TRUE, $2, $3, $3)`,
		tplID, adminID, now)
	if err != nil {
		t.Fatalf("seed template: %v", err)
	}
	orgSec, err := s.encryptConnectorSecrets(map[string]string{"apiKey": "ORG_KEY_" + suffix})
	if err != nil {
		t.Fatalf("encrypt org secret: %v", err)
	}
	persSec, err := s.encryptConnectorSecrets(map[string]string{"apiKey": secretVal})
	if err != nil {
		t.Fatalf("encrypt personal secret: %v", err)
	}
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.global_connectors WHERE (scope='org' AND owner_id='org' AND server_name='org-search') OR (scope='personal' AND owner_id=$1 AND server_name='creator-kb')`, creatorID)
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.global_connectors
		(connector_id, scope, owner_id, template_id, display_name, server_name, params_json, secrets_ciphertext, enabled, created_by, created_at, updated_at)
		VALUES
		($1, 'org', 'org', $3, '企业全局检索', 'org-search', '{"baseUrl":"https://org.example.test/mcp"}', $4, TRUE, $6, $7, $7),
		($2, 'personal', $5, $3, '创建人个人知识库', 'creator-kb', '{"baseUrl":"https://personal.example.test/mcp"}', $8, TRUE, $5, $7, $7)`,
		orgConnID, personalConnID, tplID, orgSec, creatorID, adminID, now, persSec)
	if err != nil {
		t.Fatalf("seed global connectors: %v", err)
	}

	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.bot_connector_policies WHERE agent_id IN ($1,$2,$3,$4)`, privBotID, createBotID, pubBotID, mismatchBotID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.agent_creator_meta WHERE agent_id IN ($1,$2,$3,$4)`, privBotID, createBotID, pubBotID, mismatchBotID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.agents WHERE agent_id IN ($1,$2,$3,$4)`, privBotID, createBotID, pubBotID, mismatchBotID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.agents WHERE id::text IN ($1,$2,$3,$4)`, privBotID, createBotID, pubBotID, mismatchBotID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.global_connectors WHERE connector_id IN ($1,$2)`, orgConnID, personalConnID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.connector_templates WHERE template_id = $1`, tplID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.users WHERE user_id IN ($1,$2,$3)`, creatorID, otherID, adminID)
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	authSim := func(c *gin.Context) {
		if u := c.GetHeader("X-Test-User"); u != "" {
			c.Set(ctxUserID, u)
			if u == adminID {
				c.Set(ctxRoles, []string{"admin"})
			} else {
				c.Set(ctxRoles, []string{"user"})
			}
			SetResourceOwner(c, nsOwner)
		}
		c.Next()
	}
	r.GET("/api/agents/:id/connector-policy", authSim, s.getBotConnectorPolicy)
	r.PUT("/api/agents/:id/connector-policy", authSim, s.updateBotConnectorPolicy)
	r.GET("/api/internal/agents/:ownerId/:agentId/connectors/runtime", s.internalAgentConnectorsRuntime)

	getPolicy := func(user, botID string) (int, map[string]any, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/agents/"+botID+"/connector-policy", nil)
		req.Header.Set("X-Test-User", user)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}

	putPolicy := func(user, botID, mode string, allowed []string) int {
		b, _ := json.Marshal(map[string]any{"mode": mode, "allowedConnectorIds": allowed})
		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+botID+"/connector-policy", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User", user)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	getRuntime := func(token, botID, caller string) (int, bool, []string, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/internal/agents/"+nsOwner+"/"+botID+"/connectors/runtime", nil)
		if token != "" {
			req.Header.Set("X-Builder-Internal-Token", token)
		}
		if caller != "" {
			req.Header.Set(headerCallerUser, caller)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var out struct {
			PersonalInjected bool                     `json:"personalInjected"`
			Servers          []runtimeConnectorServer `json:"servers"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		names := make([]string, 0, len(out.Servers))
		for _, srv := range out.Servers {
			names = append(names, srv.Name)
		}
		return w.Code, out.PersonalInjected, names, w.Body.String()
	}

	hasServer := func(names []string, target string) bool {
		for _, n := range names {
			if n == target {
				return true
			}
		}
		return false
	}

	hasPolicyConn := func(m map[string]any, key, targetID string) bool {
		arr, _ := m[key].([]any)
		for _, it := range arr {
			obj, _ := it.(map[string]any)
			if obj["connectorId"] == targetID {
				return true
			}
		}
		return false
	}

	// 1. Web/Policy: creator sees personal + org, isPublicBot=false, NO plaintext secrets in JSON.
	code, pol, rawPol := getPolicy(creatorID, privBotID)
	if code != http.StatusOK {
		t.Fatalf("creator policy status=%d body=%s", code, rawPol)
	}
	if pol["isPublicBot"] != false {
		t.Fatalf("expected isPublicBot=false for creator private bot, got %v", pol["isPublicBot"])
	}
	if !hasPolicyConn(pol, "effectiveGlobalConnectors", personalConnID) || !hasPolicyConn(pol, "effectiveGlobalConnectors", orgConnID) {
		t.Fatalf("expected both org and personal connectors in creator effective list: %s", rawPol)
	}
	if !hasPolicyConn(pol, "availableGlobalConnectors", personalConnID) {
		t.Fatalf("expected personal connector in availableGlobalConnectors for allowlist")
	}
	if strings.Contains(rawPol, secretVal) || strings.Contains(rawPol, "ORG_KEY_"+suffix) || strings.Contains(rawPol, "secretsCiphertext") {
		t.Fatalf("policy response leaked credential material: %s", rawPol)
	}

	// 2. Other employee and admin NEVER see creator's personal connector in policy or runtime.
	for _, nonCreator := range []string{otherID, adminID} {
		code, p2, raw2 := getPolicy(nonCreator, privBotID)
		if code != http.StatusOK {
			t.Fatalf("nonCreator policy status=%d", code)
		}
		if hasPolicyConn(p2, "effectiveGlobalConnectors", personalConnID) || hasPolicyConn(p2, "availableGlobalConnectors", personalConnID) {
			t.Fatalf("non-creator %s saw creator personal connector in policy: %s", nonCreator, raw2)
		}
		rCode, pInj, names, _ := getRuntime(s.cfg.InternalToken, privBotID, nonCreator)
		if rCode != http.StatusOK || pInj || hasServer(names, "creator-kb") {
			t.Fatalf("non-creator %s got personal connector in runtime: code=%d personalInjected=%v names=%v", nonCreator, rCode, pInj, names)
		}
	}

	// 3. Creator runtime gets personalInjected=true + creator-kb; create_bot private bot works identically.
	for _, bid := range []string{privBotID, createBotID} {
		rCode, pInj, names, _ := getRuntime(s.cfg.InternalToken, bid, creatorID)
		if rCode != http.StatusOK || !pInj || !hasServer(names, "creator-kb") || !hasServer(names, "org-search") {
			t.Fatalf("creator runtime on %s expected personal+org: code=%d pInj=%v names=%v", bid, rCode, pInj, names)
		}
	}

	// 4. Missing/forged caller header, bad internal token, and creator mismatch all fail-closed.
	for _, badCaller := range []string{"", nsOwner, "unbound-dingtalk:staff1", "global", "shared"} {
		rCode, pInj, names, _ := getRuntime(s.cfg.InternalToken, privBotID, badCaller)
		if rCode != http.StatusOK || pInj || hasServer(names, "creator-kb") {
			t.Fatalf("bad caller %q should not get personal connector: code=%d pInj=%v names=%v", badCaller, rCode, pInj, names)
		}
	}
	if rCode, _, _, _ := getRuntime("wrong-token", privBotID, creatorID); rCode != http.StatusUnauthorized {
		t.Fatalf("wrong internal token expected 401, got %d", rCode)
	}
	if rCode, _, _, _ := getRuntime("", privBotID, creatorID); rCode != http.StatusUnauthorized {
		t.Fatalf("missing internal token expected 401, got %d", rCode)
	}
	if _, pInj, names, _ := getRuntime(s.cfg.InternalToken, mismatchBotID, creatorID); pInj || hasServer(names, "creator-kb") {
		t.Fatalf("mismatched creator meta must fail-closed: pInj=%v names=%v", pInj, names)
	}

	// 5. Public bot keeps existing behavior (org only, isPublicBot=true) even for admin/creator.
	for _, u := range []string{creatorID, adminID} {
		_, pPub, _ := getPolicy(u, pubBotID)
		if pPub["isPublicBot"] != true || hasPolicyConn(pPub, "effectiveGlobalConnectors", personalConnID) {
			t.Fatalf("public bot behavior changed for %s", u)
		}
		_, pInj, names, _ := getRuntime(s.cfg.InternalToken, pubBotID, u)
		if pInj || hasServer(names, "creator-kb") || !hasServer(names, "org-search") {
			t.Fatalf("public bot runtime changed for %s: pInj=%v names=%v", u, pInj, names)
		}
	}

	// 6. Allowlist selecting only the 1 personal connector -> only personal connector is effective.
	if code := putPolicy(creatorID, privBotID, "allowlist", []string{personalConnID}); code != http.StatusOK {
		t.Fatalf("allowlist PUT failed: %d", code)
	}
	_, pAllow, _ := getPolicy(creatorID, privBotID)
	if !hasPolicyConn(pAllow, "effectiveGlobalConnectors", personalConnID) || hasPolicyConn(pAllow, "effectiveGlobalConnectors", orgConnID) {
		t.Fatalf("allowlist policy should keep only personal connector")
	}
	_, pInj, names, _ := getRuntime(s.cfg.InternalToken, privBotID, creatorID)
	if !pInj || !hasServer(names, "creator-kb") || hasServer(names, "org-search") {
		t.Fatalf("allowlist runtime should keep only creator-kb: pInj=%v names=%v", pInj, names)
	}
	_ = putPolicy(creatorID, privBotID, "inherit_all", []string{})

	// 7. Visibility change private -> public immediately stops personal connector injection (no cache).
	_, err = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels = '{"plaza.visibility":"public"}'::jsonb WHERE id::text = $1`, privBotID)
	if err != nil {
		t.Fatalf("update visibility to public: %v", err)
	}
	_, pAfterPub, _ := getPolicy(creatorID, privBotID)
	if pAfterPub["isPublicBot"] != true || hasPolicyConn(pAfterPub, "effectiveGlobalConnectors", personalConnID) {
		t.Fatalf("visibility change to public did not immediately drop personal connector in policy")
	}
	_, pInj, names, _ = getRuntime(s.cfg.InternalToken, privBotID, creatorID)
	if pInj || hasServer(names, "creator-kb") {
		t.Fatalf("visibility change to public did not immediately drop personal connector in runtime: pInj=%v names=%v", pInj, names)
	}
	// Restore private visibility for subsequent path tests.
	_, _ = s.db.Pool.Exec(ctx, `UPDATE rt.agents SET labels = $2::jsonb WHERE id::text = $1`,
		privBotID, `{"plaza.visibility":"private","plaza.owner_id":"`+creatorID+`"}`)

	// 8. DingTalk caller resolution (bound via channel_identities, enterprise_user_profiles, dws_avatar_accounts; unbound -> "").
	chID := "ch_pbc_" + suffix
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.channels (channel_id, owner_id, type, created_at, updated_at) VALUES ($1, $2, 'dingtalk', $3, $3)`, chID, nsOwner, now); err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.enterprise_user_profiles WHERE dingtalk_staff_id='dt_other_ep' AND user_id<>$1`, otherID)
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.dws_avatar_accounts WHERE dingtalk_user_id='dt_creator_dws' AND owner_user_id<>$1`, creatorID)
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.channel_identities (channel_id, account_id, sender_id, user_id) VALUES ($1, 'default', 'dt_creator_ci', $2) ON CONFLICT DO NOTHING`, chID, creatorID); err != nil {
		t.Fatalf("seed fixture: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.enterprise_user_profiles (user_id, employee_no, display_name, department, dingtalk_staff_id, updated_at) VALUES ($1, 'E1', 'Other', 'Dept', 'dt_other_ep', NOW()) ON CONFLICT (user_id) DO UPDATE SET dingtalk_staff_id='dt_other_ep'`, otherID); err != nil {
		t.Fatalf("seed fixture: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.dws_avatar_accounts (owner_user_id, status, dingtalk_user_id, open_dingtalk_id) VALUES ($1, 'connected', 'dt_creator_dws', 'open_creator_dws') ON CONFLICT (owner_user_id) DO UPDATE SET status='connected', dingtalk_user_id='dt_creator_dws'`, creatorID); err != nil {
		t.Fatalf("seed fixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.channels WHERE channel_id = $1`, chID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.enterprise_user_profiles WHERE user_id = $1`, otherID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.dws_avatar_accounts WHERE owner_user_id = $1`, creatorID)
	})
	if got := s.resolveDingTalkCallerUserID(ctx, chID, "", "dt_creator_ci"); got != creatorID {
		t.Fatalf("channel_identities binding expected %s, got %q", creatorID, got)
	}
	if got := s.resolveDingTalkCallerUserID(ctx, chID, "dt_creator_dws", ""); got != creatorID {
		t.Fatalf("dws_avatar_accounts binding expected %s, got %q", creatorID, got)
	}
	if got := s.resolveDingTalkCallerUserID(ctx, chID, "dt_other_ep", ""); got != otherID {
		t.Fatalf("enterprise_user_profiles binding expected %s, got %q", otherID, got)
	}
	if got := s.resolveDingTalkCallerUserID(ctx, chID, "dt_unknown_person", "dt_unknown_person"); got != "" {
		t.Fatalf("unbound DingTalk sender expected empty caller, got %q", got)
	}
	groupKey := "channel:" + chID + ":group:cidGROUP1"
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: "s_grp_" + suffix, OwnerID: nsOwner, ExternalKey: &groupKey}); got != "" {
		t.Fatalf("shared group session must return empty static caller, got %q", got)
	}

	// 9. Scheduled tasks (automations): creator matches -> creator; different -> other; empty -> "".
	autoCreatorID := uuid.New()
	autoOtherID := uuid.New()
	autoEmptyID := uuid.New()
	taskCreatorID := uuid.New()
	taskOtherID := uuid.New()
	taskEmptyID := uuid.New()
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.automations WHERE name IN ('auto-creator','auto-other','auto-legacy')`)
	_, errAuto := s.db.Pool.Exec(ctx, `INSERT INTO rt.automations (id, name, created_by_type, created_by_ref) VALUES
		($1, 'auto-creator', 'human', $4),
		($2, 'auto-other', 'human', $5),
		($3, 'auto-legacy', 'system', NULL)`, autoCreatorID, autoOtherID, autoEmptyID, creatorID, otherID)
	if errAuto != nil {
		_, errAuto = s.db.Pool.Exec(ctx, `INSERT INTO rt.automations (id, tenant, namespace, name, trigger_type, action_type, action_config, created_by_type, created_by_ref) VALUES
			($1, 'default', 'default', 'auto-creator', 'cron', 'create_issue', '{}'::jsonb, 'human', $4),
			($2, 'default', 'default', 'auto-other', 'cron', 'create_issue', '{}'::jsonb, 'human', $5),
			($3, 'default', 'default', 'auto-legacy', 'cron', 'create_issue', '{}'::jsonb, 'system', NULL)`, autoCreatorID, autoOtherID, autoEmptyID, creatorID, otherID)
		if errAuto != nil {
			t.Fatalf("seed rt.automations: %v", errAuto)
		}
	}
	_, errRun := s.db.Pool.Exec(ctx, `INSERT INTO rt.automation_runs (id, automation_id, agent_task_id) VALUES
		($1, $4, $7), ($2, $5, $8), ($3, $6, $9)`,
		uuid.New(), uuid.New(), uuid.New(), autoCreatorID, autoOtherID, autoEmptyID, taskCreatorID, taskOtherID, taskEmptyID)
	if errRun != nil {
		_, errRun = s.db.Pool.Exec(ctx, `INSERT INTO rt.automation_runs (id, automation_id, tenant, namespace, trigger_type, idempotency_key, status, agent_task_id) VALUES
			($1, $4, 'default', 'default', 'cron', $1::uuid::text, 'completed', $7),
			($2, $5, 'default', 'default', 'cron', $2::uuid::text, 'completed', $8),
			($3, $6, 'default', 'default', 'cron', $3::uuid::text, 'completed', $9)`,
			uuid.New(), uuid.New(), uuid.New(), autoCreatorID, autoOtherID, autoEmptyID, taskCreatorID, taskOtherID, taskEmptyID)
		if errRun != nil {
			t.Fatalf("seed rt.automation_runs: %v", errRun)
		}
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.automation_runs WHERE automation_id IN ($1,$2,$3)`, autoCreatorID, autoOtherID, autoEmptyID)
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM rt.automations WHERE id IN ($1,$2,$3)`, autoCreatorID, autoOtherID, autoEmptyID)
	})
	extCreator := "agent-task|" + taskCreatorID.String()
	extOther := "agent-task|" + taskOtherID.String()
	extEmpty := "agent-task|" + taskEmptyID.String()
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: "s_a1", OwnerID: nsOwner, ExternalKey: &extCreator}); got != creatorID {
		t.Fatalf("automation creator expected %s, got %q", creatorID, got)
	}
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: "s_a2", OwnerID: nsOwner, ExternalKey: &extOther}); got != otherID {
		t.Fatalf("automation other expected %s, got %q", otherID, got)
	}
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: "s_a3", OwnerID: nsOwner, ExternalKey: &extEmpty}); got != "" {
		t.Fatalf("legacy automation with empty creator expected empty, got %q", got)
	}

	// 11. Real delegation entry point from a public Bot.
	t.Run("delegation entry from public bot", func(t *testing.T) {
		if _, err := s.db.Pool.Exec(ctx, "ALTER TABLE rt.chat_conversations ADD COLUMN IF NOT EXISTS creator_ref TEXT"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = s.db.Pool.Exec(ctx, "DELETE FROM cp.plaza_dispatch_queue WHERE user_id IN ($1,$2,$3)", creatorID, otherID, adminID)
			_, _ = s.db.Pool.Exec(ctx, "DELETE FROM cp.bot_delegations WHERE coordinator_bot_id=$1", pubBotID)
		})
		for i, user := range []string{creatorID, otherID, adminID} {
			origin := "sess_pbc_origin_" + suffix + "_" + itoa(i)
			seedDelegationSession(t, s, origin, nsOwner, pubBotID, "")
			var hasTenant bool
			_ = s.db.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='rt' AND table_name='chat_conversations' AND column_name='tenant')`).Scan(&hasTenant)
			if hasTenant {
				var sessionFK string
				if err := s.db.Pool.QueryRow(ctx, `INSERT INTO rt.sessions (tenant, session_id, agent_name, namespace) VALUES ('default', $1, 'deleg-test', 'default') RETURNING id::text`, origin).Scan(&sessionFK); err != nil {
					if err := s.db.Pool.QueryRow(ctx, `SELECT id::text FROM rt.sessions WHERE session_id=$1 ORDER BY created_at DESC LIMIT 1`, origin).Scan(&sessionFK); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.db.Pool.Exec(ctx, `INSERT INTO rt.chat_conversations (id, tenant, namespace, creator_ref, agent_id, agent_name, session_fk, runtime_session_id, title) VALUES (gen_random_uuid(), 'default', 'default', $1, gen_random_uuid(), 'deleg-test', $2::uuid, $3, 'public chat')`, user, sessionFK, origin); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.db.Pool.Exec(ctx, "INSERT INTO rt.chat_conversations (id, runtime_session_id, title, creator_ref) VALUES (gen_random_uuid(),$1,'public chat',$2)", origin, user); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = s.db.Pool.Exec(ctx, "DELETE FROM rt.chat_conversations WHERE runtime_session_id=$1", origin)
			})
			list := delegationDo(t, s, http.MethodGet, "/api/internal/sessions/"+origin+"/available-bots", nil)
			if list.Code != http.StatusOK {
				t.Fatalf("available bots status=%d", list.Code)
			}
			if listed := strings.Contains(list.Body.String(), privBotID); listed != (user == creatorID) {
				t.Fatalf("private bot listing mismatch for caller case %d: listed=%v", i, listed)
			}
			w := delegationDo(t, s, http.MethodPost, "/api/internal/sessions/"+origin+"/delegations", map[string]any{
				"targetBotId": privBotID,
				"task":        "summarize documents",
			})
			var count int
			if err := s.db.Pool.QueryRow(ctx, "SELECT count(*) FROM cp.bot_delegations WHERE origin_session_id=$1", origin).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if user != creatorID {
				if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "bot_not_visible") || count != 0 {
					t.Fatalf("non-creator delegation must be rejected before creating a delegation: status=%d body=%s count=%d", w.Code, w.Body.String(), count)
				}
				continue
			}
			if w.Code != http.StatusOK || count != 1 {
				t.Fatalf("creator delegation: status=%d body=%s count=%d", w.Code, w.Body.String(), count)
			}
			var recorded string
			if err := s.db.Pool.QueryRow(ctx, "SELECT user_id FROM cp.bot_delegations WHERE origin_session_id=$1", origin).Scan(&recorded); err != nil || recorded != creatorID {
				t.Fatalf("delegation caller mismatch: err=%v", err)
			}
		}
	})

	// 10. delegate_to_bot: trace back to originating human caller, never intermediate bot owner.
	delCreator := "del_c_" + suffix
	delOther := "del_o_" + suffix
	scopeCreator := "sess_scope_c_" + suffix
	scopeOther := "sess_scope_o_" + suffix
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations (id, chain_id, user_id, coordinator_bot_id, origin_session_id) VALUES
		($1, 'ch1', $3, $5, 'orig1'), ($2, 'ch2', $4, $5, 'orig2')`, delCreator, delOther, creatorID, otherID, pubBotID); err != nil {
		t.Fatalf("seed delegation fixture: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegation_steps (id, delegation_id, seq, target_bot_id, scope_session_id) VALUES
		($1, $3, 1, $5, $6), ($2, $4, 1, $5, $7)`, "st_c_"+suffix, "st_o_"+suffix, delCreator, delOther, privBotID, scopeCreator, scopeOther); err != nil {
		t.Fatalf("seed delegation fixture: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.bot_delegations WHERE id IN ($1,$2)`, delCreator, delOther)
	})
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: scopeCreator, OwnerID: nsOwner}); got != creatorID {
		t.Fatalf("delegation from creator expected %s, got %q", creatorID, got)
	}
	if got := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: scopeOther, OwnerID: nsOwner}); got != otherID {
		t.Fatalf("delegation from other expected %s, got %q", otherID, got)
	}
	// Defensive runtime check: even if a child delegation existed for another user,
	// the creator's personal connectors must not be injected.
	for _, tc := range []struct {
		session string
		inject  bool
	}{{scopeCreator, true}, {scopeOther, false}} {
		caller := s.resolveSessionCallerUserID(ctx, sessionRow{SessionID: tc.session, OwnerID: nsOwner})
		code, injected, servers, _ := getRuntime(s.cfg.InternalToken, privBotID, caller)
		if code != http.StatusOK || injected != tc.inject || hasServer(servers, "creator-kb") != tc.inject || !hasServer(servers, "org-search") {
			t.Fatalf("delegated child runtime: status=%d injected=%v servers=%v want injected=%v", code, injected, servers, tc.inject)
		}
	}
}
