package product

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Incremental schema extensions for A2A bot delegation and artifact handoff.
var botDelegationA2AMigrationSQL = `
ALTER TABLE cp.bot_delegation_steps ADD COLUMN IF NOT EXISTS a2a_task_id TEXT NOT NULL DEFAULT '';
ALTER TABLE cp.bot_delegation_steps ADD COLUMN IF NOT EXISTS a2a_context_id TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS cp.bot_delegation_artifacts (
    id              TEXT PRIMARY KEY,
    delegation_id   TEXT NOT NULL REFERENCES cp.bot_delegations(id) ON DELETE CASCADE,
    step_id         TEXT NOT NULL REFERENCES cp.bot_delegation_steps(id) ON DELETE CASCADE,
    chain_id        TEXT NOT NULL DEFAULT '',
    filename        TEXT NOT NULL,
    rel_path        TEXT NOT NULL,
    content_type    TEXT NOT NULL DEFAULT 'application/octet-stream',
    size_bytes      BIGINT NOT NULL DEFAULT 0,
    sha256          TEXT NOT NULL DEFAULT '',
    content_base64  TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_bot_delegation_artifacts_delegation
    ON cp.bot_delegation_artifacts (delegation_id, created_at);
CREATE INDEX IF NOT EXISTS idx_bot_delegation_artifacts_chain
    ON cp.bot_delegation_artifacts (chain_id, created_at);
`

func (s *Server) registerBotDelegationA2A(r gin.IRouter) {
	p := r.Group("/api/internal/plaza")
	p.POST("/delegations/:id/artifacts", s.plazaSaveDelegationArtifacts)
	p.GET("/delegations/:id/artifacts", s.plazaListDelegationArtifacts)
	p.GET("/delegation-chains/:chainId/artifacts", s.plazaListChainArtifacts)
	p.GET("/bots/:agentId/a2a-card", s.plazaGetBotA2ACard)
	p.POST("/delegation-steps/:id/ensure-session", s.plazaEnsureDelegationStepSession)
	p.POST("/delegations/:id/authorize-wake", s.plazaAuthorizeDelegationWake)
	p.GET("/sessions/:id/delegation-context", s.plazaGetSessionDelegationContext)
	p.POST("/tool-approval/evaluate-background", s.plazaEvaluateBackgroundToolApproval)
}

type delegationArtifactRow struct {
	ID            string    `json:"id"`
	DelegationID  string    `json:"delegationId"`
	StepID        string    `json:"stepId"`
	ChainID       string    `json:"chainId"`
	Filename      string    `json:"filename"`
	RelPath       string    `json:"relPath"`
	ContentType   string    `json:"contentType"`
	SizeBytes     int64     `json:"sizeBytes"`
	SHA256        string    `json:"sha256"`
	ContentBase64 string    `json:"contentBase64,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

func (s *Server) plazaSaveDelegationArtifacts(c *gin.Context) {
	delegID := strings.TrimSpace(c.Param("id"))
	var body struct {
		StepID string `json:"stepId"`
		Items  []struct {
			Filename      string `json:"filename"`
			RelPath       string `json:"relPath"`
			ContentType   string `json:"contentType"`
			ContentBase64 string `json:"contentBase64"`
			SHA256        string `json:"sha256"`
		} `json:"items"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	stepID := strings.TrimSpace(body.StepID)
	if delegID == "" || stepID == "" {
		writeErr(c, http.StatusBadRequest, "delegationId and stepId required")
		return
	}
	ctx := c.Request.Context()
	var chainID string
	if err := s.db.Pool.QueryRow(ctx, `SELECT chain_id FROM cp.bot_delegations WHERE id=$1`, delegID).Scan(&chainID); err != nil {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	saved := make([]delegationArtifactRow, 0, len(body.Items))
	for _, it := range body.Items {
		name := strings.TrimSpace(it.Filename)
		rel := strings.TrimSpace(it.RelPath)
		if name == "" && rel != "" {
			parts := strings.Split(rel, "/")
			name = parts[len(parts)-1]
		}
		if rel == "" {
			rel = name
		}
		if name == "" || strings.Contains(rel, "..") || strings.HasPrefix(rel, "/") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(it.ContentBase64))
		if err != nil {
			writeErr(c, http.StatusBadRequest, "invalid base64 for "+name)
			return
		}
		sum := strings.TrimSpace(it.SHA256)
		if sum == "" {
			h := sha256.Sum256(raw)
			sum = hex.EncodeToString(h[:])
		}
		ct := strings.TrimSpace(it.ContentType)
		if ct == "" {
			ct = "application/octet-stream"
		}
		artID := "dla_" + plazaNewID()[:16]
		var createdAt time.Time
		err = s.db.Pool.QueryRow(ctx, `INSERT INTO cp.bot_delegation_artifacts
 (id, delegation_id, step_id, chain_id, filename, rel_path, content_type, size_bytes, sha256, content_base64)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING created_at`,
			artID, delegID, stepID, chainID, name, rel, ct, int64(len(raw)), sum, strings.TrimSpace(it.ContentBase64)).Scan(&createdAt)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		saved = append(saved, delegationArtifactRow{
			ID:           artID,
			DelegationID: delegID,
			StepID:       stepID,
			ChainID:      chainID,
			Filename:     name,
			RelPath:      rel,
			ContentType:  ct,
			SizeBytes:    int64(len(raw)),
			SHA256:       sum,
			CreatedAt:    createdAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": saved})
}

func (s *Server) queryDelegationArtifacts(ctx context.Context, where string, arg string, includeContent bool) ([]delegationArtifactRow, error) {
	rows, err := s.db.Pool.Query(ctx, `SELECT id, delegation_id, step_id, chain_id, filename, rel_path, content_type, size_bytes, sha256, content_base64, created_at
 FROM cp.bot_delegation_artifacts WHERE `+where+` ORDER BY created_at ASC, id ASC`, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []delegationArtifactRow{}
	for rows.Next() {
		var r delegationArtifactRow
		var content string
		if err := rows.Scan(&r.ID, &r.DelegationID, &r.StepID, &r.ChainID, &r.Filename, &r.RelPath, &r.ContentType, &r.SizeBytes, &r.SHA256, &content, &r.CreatedAt); err != nil {
			return nil, err
		}
		if includeContent {
			r.ContentBase64 = content
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Server) plazaListDelegationArtifacts(c *gin.Context) {
	delegID := strings.TrimSpace(c.Param("id"))
	includeContent := strings.EqualFold(c.Query("includeContent"), "true") || c.Query("includeContent") == "1"
	items, err := s.queryDelegationArtifacts(c.Request.Context(), "delegation_id=$1", delegID, includeContent)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaListChainArtifacts(c *gin.Context) {
	chainID := strings.TrimSpace(c.Param("chainId"))
	includeContent := c.Query("includeContent") != "0" && !strings.EqualFold(c.Query("includeContent"), "false")
	items, err := s.queryDelegationArtifacts(c.Request.Context(), "chain_id=$1", chainID, includeContent)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

// plazaGetBotA2ACard validates visibility for the caller userId and returns Bot metadata for A2A AgentCard generation.
func (s *Server) plazaGetBotA2ACard(c *gin.Context) {
	botID := strings.TrimSpace(c.Param("agentId"))
	userID := strings.TrimSpace(c.Query("userId"))
	if userID == "" {
		userID = strings.TrimSpace(c.GetHeader("X-Aistio-Caller-User"))
	}
	if botID == "" {
		writeErr(c, http.StatusBadRequest, "botId required")
		return
	}
	if userID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "缺少发起用户身份", "code": "user_required"})
		return
	}
	visible, err := s.listVisibleBotsForUser(c.Request.Context(), userID, "")
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	for _, b := range visible {
		if b.BotID == botID {
			c.JSON(http.StatusOK, gin.H{
				"botId":       b.BotID,
				"name":        b.Name,
				"description": b.Description,
				"visible":     true,
			})
			return
		}
	}
	c.JSON(http.StatusForbidden, gin.H{"error": "目标 Bot 不可见或无访问权限", "code": "bot_not_visible"})
}

// plazaEnsureDelegationStepSession finds or creates the scoped runtime session for a delegation step
// using the originating userId recorded on cp.bot_delegations (never impersonating another user).
func (s *Server) plazaEnsureDelegationStepSession(c *gin.Context) {
	stepID := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()
	var delegID, targetBotID, scopeSessionID, userID string
	var seq int
	err := s.db.Pool.QueryRow(ctx, `SELECT st.delegation_id, st.seq, st.target_bot_id, st.scope_session_id, d.user_id
 FROM cp.bot_delegation_steps st
 JOIN cp.bot_delegations d ON d.id = st.delegation_id
 WHERE st.id=$1`, stepID).Scan(&delegID, &seq, &targetBotID, &scopeSessionID, &userID)
	if err != nil {
		writeErr(c, http.StatusNotFound, "step not found")
		return
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "派活记录缺少发起用户身份", "code": "user_missing"})
		return
	}
	visible, err := s.listVisibleBotsForUser(ctx, userID, "")
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	botVisible := false
	for _, b := range visible {
		if b.BotID == targetBotID {
			botVisible = true
			break
		}
	}
	if !botVisible {
		c.JSON(http.StatusForbidden, gin.H{"error": "目标 Bot 不可见或无访问权限", "code": "bot_not_visible"})
		return
	}
	if scopeSessionID != "" {
		if sess, err := s.loadSession(ctx, scopeSessionID); err == nil {
			s.ensureRuntimeSessionMirror(ctx, sess.SessionID, targetBotID, delegID)
			c.JSON(http.StatusOK, gin.H{
				"sessionId": sess.SessionID,
				"ownerId":   sess.OwnerID,
				"agentId":   sess.AgentID,
				"userId":    userID,
				"scope":     "deleg:" + delegID + ":s" + itoa(seq),
			})
			return
		}
	}
	// Resolve the agent's owning namespace/owner_id in cp.agents so FindOrCreateSession can bind it cleanly.
	agentOwner := userID
	var dbOwner string
	if err := s.db.Pool.QueryRow(ctx, `SELECT owner_id FROM agents WHERE agent_id=$1 ORDER BY (owner_id=$2) DESC, updated_at DESC LIMIT 1`, targetBotID, userID).Scan(&dbOwner); err == nil && strings.TrimSpace(dbOwner) != "" {
		agentOwner = strings.TrimSpace(dbOwner)
	}
	scopeKey := "deleg:" + delegID + ":s" + itoa(seq)
	sess, err := s.FindOrCreateSession(ctx, agentOwner, targetBotID, "", scopeKey)
	if err != nil {
		writeErr(c, http.StatusBadRequest, "failed to create delegation scope session: "+err.Error())
		return
	}
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegation_steps SET scope_session_id=$2, updated_at=NOW() WHERE id=$1`, stepID, sess.SessionID)
	s.ensureRuntimeSessionMirror(ctx, sess.SessionID, targetBotID, delegID)
	c.JSON(http.StatusOK, gin.H{
		"sessionId": sess.SessionID,
		"ownerId":   sess.OwnerID,
		"agentId":   sess.AgentID,
		"userId":    userID,
		"scope":     scopeKey,
	})
}

// ensureRuntimeSessionMirror ensures rt.sessions has a row matching cp.sessions.session_id
// so dataplane's POST /api/internal/runtime-sessions/:id/events persists child-Bot events into rt.session_events.
func (s *Server) ensureRuntimeSessionMirror(ctx context.Context, sessionID, targetBotID, delegID string) {
	if sessionID == "" || !s.pgTableExists(ctx, "rt.sessions") {
		return
	}
	agentName := targetBotID
	if s.pgTableExists(ctx, "rt.agents") {
		var dn string
		if err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(NULLIF(display_name,''), id::text) FROM rt.agents WHERE id::text=$1 LIMIT 1`, targetBotID).Scan(&dn); err == nil && dn != "" {
			agentName = dn
		}
	}
	_, _ = s.db.Pool.Exec(ctx, `
INSERT INTO rt.sessions (tenant, namespace, session_id, agent_id, agent_name, framework, phase, origin_type, origin_ref, started_at, last_active_at)
SELECT 'default', 'default', $1,
       CASE WHEN $2 ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$' THEN $2::uuid ELSE NULL END,
       $3, 'agentscope-java', 'active', 'bot_delegation', $4, NOW(), NOW()
WHERE NOT EXISTS (SELECT 1 FROM rt.sessions WHERE session_id = $1)
`, sessionID, targetBotID, agentName, delegID)
}

// plazaAuthorizeDelegationWake verifies that the delegation's recorded originating user
// actually has access to the recorded origin session (supporting both direct user-owned
// sessions and namespace-owned plaza sessions without ever loosening to anyone-can-wake).
func (s *Server) plazaAuthorizeDelegationWake(c *gin.Context) {
	delegID := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()
	var userID, originSessionID, coordBotID string
	err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(user_id,''), COALESCE(origin_session_id,''), COALESCE(coordinator_bot_id,'')
 FROM cp.bot_delegations WHERE id=$1`, delegID).Scan(&userID, &originSessionID, &coordBotID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"authorized": false, "error": "delegation not found"})
		return
	}
	userID = strings.TrimSpace(userID)
	originSessionID = strings.TrimSpace(originSessionID)
	if userID == "" || originSessionID == "" {
		c.JSON(http.StatusForbidden, gin.H{"authorized": false, "error": "派活记录缺少发起用户或原会话信息，拒绝唤醒"})
		return
	}
	sess, err := s.loadSession(ctx, originSessionID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"authorized": false, "error": "origin session not found"})
		return
	}
	authorized := false
	if sess.OwnerID == userID {
		authorized = true
	} else if strings.HasPrefix(sess.OwnerID, "namespace:") {
		// Verify the originating user actually has access to the session's Bot and
		// does not collide with another user's private chat on the same session.
		visible, err := s.listVisibleBotsForUser(ctx, userID, "")
		if err == nil {
			for _, b := range visible {
				if b.BotID == sess.AgentID {
					authorized = true
					break
				}
			}
		}
		if authorized && s.pgTableExists(ctx, "cp.plaza_chats") {
			var chatUser string
			if err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(user_id,'') FROM cp.plaza_chats WHERE session_id=$1 LIMIT 1`, originSessionID).Scan(&chatUser); err == nil {
				chatUser = strings.TrimSpace(chatUser)
				if chatUser != "" && chatUser != userID {
					authorized = false
				}
			}
		}
	}
	if !authorized {
		c.JSON(http.StatusForbidden, gin.H{
			"authorized":      false,
			"error":           "发起用户无权访问原会话，拒绝唤醒",
			"userId":          userID,
			"originSessionId": originSessionID,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"authorized":      true,
		"sessionOwnerId":  sess.OwnerID,
		"userId":          userID,
		"originSessionId": originSessionID,
		"agentId":         sess.AgentID,
	})
}

func (s *Server) plazaGetSessionDelegationContext(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	ctx := c.Request.Context()
	var delegID, stepID, userID string
	err := s.db.Pool.QueryRow(ctx, `SELECT st.delegation_id, st.id, d.user_id
 FROM cp.bot_delegation_steps st
 JOIN cp.bot_delegations d ON d.id = st.delegation_id
 WHERE st.scope_session_id=$1 AND st.scope_session_id <> ''
 ORDER BY st.created_at DESC LIMIT 1`, sessionID).Scan(&delegID, &stepID, &userID)
	if err != nil {
		isDeleg := s.sessionIsDelegScope(ctx, sessionID)
		c.JSON(http.StatusOK, gin.H{
			"isDelegated":       isDeleg,
			"originatingUserId": "",
			"delegationId":      "",
			"stepId":            "",
			"approvalMode":      approvalModeAutoReview,
		})
		return
	}
	mode := s.loadUserApprovalMode(ctx, userID)
	c.JSON(http.StatusOK, gin.H{
		"isDelegated":       true,
		"originatingUserId": userID,
		"delegationId":      delegID,
		"stepId":            stepID,
		"approvalMode":      mode,
	})
}

// plazaEvaluateBackgroundToolApproval enforces background delegation tool approval policy:
// - Hard boundaries are always denied in background (cannot interactively ask).
// - Enterprise/personal "ask" rules are denied in background (never auto-approve).
// - Enterprise/personal "never" rules or user mode "run_all" allow non-hard-boundary tools.
// - Otherwise, tools requiring "ask" (e.g. policy=always_ask) are denied with a clear reason.
func (s *Server) plazaEvaluateBackgroundToolApproval(c *gin.Context) {
	var req struct {
		SessionID       string `json:"sessionId"`
		ToolName        string `json:"toolName"`
		ToolCategory    string `json:"toolCategory"`
		Policy          string `json:"policy"`
		HardBoundary    bool   `json:"hardBoundary"`
		ResourceScope   string `json:"resourceScope"`
		IsDynamicPrompt bool   `json:"isDynamicPrompt"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.ToolName) == "" {
		writeErr(c, http.StatusBadRequest, "sessionId and toolName required")
		return
	}
	ctx := c.Request.Context()
	var uid string
	_ = s.db.Pool.QueryRow(ctx, `SELECT d.user_id
 FROM cp.bot_delegation_steps st
 JOIN cp.bot_delegations d ON d.id = st.delegation_id
 WHERE st.scope_session_id=$1 AND st.scope_session_id <> ''
 ORDER BY st.created_at DESC LIMIT 1`, strings.TrimSpace(req.SessionID)).Scan(&uid)
	uid = strings.TrimSpace(uid)
	if uid == "" {
		if sess, err := s.loadSession(ctx, strings.TrimSpace(req.SessionID)); err == nil {
			uid = s.resolveSessionCallerUserID(ctx, sess)
		}
	}
	if uid == "" {
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "background_guard", "reason": "后台派活缺少发起用户身份，已拒绝执行该工具"})
		return
	}
	if req.IsDynamicPrompt {
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "background_guard", "reason": "后台派活无法向用户弹窗提问，已拒绝执行"})
		return
	}
	if hb, hbReason := isHardBoundaryTool(req.ToolName, req.ToolCategory, req.ResourceScope, req.HardBoundary); hb {
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "hard_boundary", "reason": "后台派活不允许绕过安全红线：" + hbReason, "hardBoundary": true})
		return
	}
	// Check enterprise rules first (same precedence as interactive evaluate).
	entRules, _ := s.listApprovalRules(ctx, "enterprise", "")
	for _, r := range entRules {
		if ruleMatchesEval(r, req.ToolName, uid, "", req.ResourceScope, "") {
			if r.Effect == approvalEffectAsk {
				c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "enterprise_rule", "reason": "命中企业「先询问」规则，后台派活不允许自动放行"})
				return
			}
			if r.Effect == approvalEffectNever {
				c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "enterprise_rule", "reason": "命中企业「从不询问」规则"})
				return
			}
		}
	}
	// Check personal rules.
	personalRules, _ := s.listApprovalRules(ctx, "personal", uid)
	for _, r := range personalRules {
		if ruleMatchesEval(r, req.ToolName, uid, "", req.ResourceScope, "") {
			if r.Effect == approvalEffectAsk {
				c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "personal_rule", "reason": "命中个人「先询问」规则，后台派活不允许自动放行"})
				return
			}
			if r.Effect == approvalEffectNever {
				c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "personal_rule", "reason": "命中个人「从不询问」规则"})
				return
			}
		}
	}
	mode := s.loadUserApprovalMode(ctx, uid)
	if mode == approvalModeRunAll {
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "run_all", "reason": "发起用户当前为「全部运行」模式（非安全红线）"})
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.Policy), "always_ask") {
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "always_ask", "reason": "工具策略为「先询问」，后台派活不允许自动放行"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "auto_review", "reason": "符合发起用户审批设置"})
}

// enrichAvailableBotDescriptions fills empty Bot descriptions from cp.agents.sys_prompt so collaborating
// Bots can see each Bot's duties without keyword heuristics.
func (s *Server) enrichAvailableBotDescriptions(ctx context.Context, bots []availableBot) {
	if len(bots) == 0 {
		return
	}
	for i := range bots {
		if strings.TrimSpace(bots[i].Description) != "" {
			continue
		}
		var desc, sysPrompt string
		err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(description,''), COALESCE(sys_prompt,'') FROM agents WHERE agent_id=$1 ORDER BY updated_at DESC LIMIT 1`, bots[i].BotID).Scan(&desc, &sysPrompt)
		if err != nil {
			continue
		}
		text := strings.TrimSpace(desc)
		if text == "" {
			text = firstLineSummary(sysPrompt, 160)
		}
		bots[i].Description = text
	}
}

func firstLineSummary(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return ""
	}
	// Flatten newlines to spaces for a compact duty line.
	fields := strings.Fields(s)
	joined := strings.Join(fields, " ")
	runes := []rune(joined)
	if len(runes) <= maxRunes {
		return joined
	}
	return string(runes[:maxRunes]) + "…"
}

// helper to keep json import used if needed
var _ = json.Marshal
