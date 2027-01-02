package product

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	model "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
)

// Incremental tables for 1:1 async bot delegation. Does not alter existing tables.
var botDelegationMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.bot_delegations (
    id                  TEXT PRIMARY KEY,
    chain_id            TEXT NOT NULL,
    user_id             TEXT NOT NULL,
    coordinator_bot_id  TEXT NOT NULL,
    origin_session_id   TEXT NOT NULL,
    origin_chat_id      TEXT NOT NULL DEFAULT '',
    title               TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'queued',
    stage               TEXT NOT NULL DEFAULT 'execute',
    round_no            INT NOT NULL DEFAULT 1,
    max_rounds          INT NOT NULL DEFAULT 6,
    cancel_requested    BOOLEAN NOT NULL DEFAULT FALSE,
    wake_state          TEXT NOT NULL DEFAULT 'none',
    error_message       TEXT NOT NULL DEFAULT '',
    summary             TEXT NOT NULL DEFAULT '',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at        TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_bot_delegations_origin
    ON cp.bot_delegations (origin_session_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_delegations_user_bot
    ON cp.bot_delegations (user_id, coordinator_bot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_bot_delegations_chain
    ON cp.bot_delegations (chain_id, round_no);

CREATE TABLE IF NOT EXISTS cp.bot_delegation_steps (
    id                  TEXT PRIMARY KEY,
    delegation_id       TEXT NOT NULL REFERENCES cp.bot_delegations(id) ON DELETE CASCADE,
    seq                 INT NOT NULL,
    target_bot_id       TEXT NOT NULL,
    target_bot_name     TEXT NOT NULL DEFAULT '',
    role                TEXT NOT NULL DEFAULT 'executor',
    status              TEXT NOT NULL DEFAULT 'queued',
    scope_session_id    TEXT NOT NULL DEFAULT '',
    task_text           TEXT NOT NULL DEFAULT '',
    output_summary      TEXT NOT NULL DEFAULT '',
    error_message       TEXT NOT NULL DEFAULT '',
    duration_ms         BIGINT NOT NULL DEFAULT 0,
    started_at          TIMESTAMPTZ,
    ended_at            TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (delegation_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_bot_delegation_steps_delegation
    ON cp.bot_delegation_steps (delegation_id, seq);
CREATE INDEX IF NOT EXISTS idx_bot_delegation_steps_scope
    ON cp.bot_delegation_steps (scope_session_id);
`

func (s *Server) registerBotDelegations(r gin.IRouter) {
	r.GET("/api/internal/sessions/:id/available-bots", s.internalAvailableBots)
	r.POST("/api/internal/sessions/:id/delegations", s.internalCreateDelegation)
	r.GET("/api/internal/sessions/:id/delegations", s.internalListSessionDelegations)
	r.POST("/api/internal/sessions/:id/delegations/:delegationId/cancel", s.internalCancelDelegation)

	p := r.Group("/api/internal/plaza")
	p.GET("/delegations", s.plazaListDelegations)
	p.GET("/delegations/:id", s.plazaGetDelegation)
	p.PATCH("/delegations/:id", s.plazaPatchDelegation)
	p.POST("/delegations/:id/maybe-wake", s.plazaMaybeWakeDelegation)
	p.PATCH("/delegation-steps/:id", s.plazaPatchDelegationStep)
	p.POST("/delegations/:id/cancel", s.plazaCancelDelegationByID)
	p.POST("/delegations/:id/resume", s.plazaResumeDelegationByID)
	p.POST("/delegations/recover-orphans", s.plazaRecoverOrphanDelegationSteps)
	s.registerBotDelegationA2A(r)
}

type delegationTaskIn struct {
	TargetBotID   string `json:"targetBotId"`
	TargetBotID2  string `json:"target_bot_id"`
	TargetBotName string `json:"targetBotName"`
	TargetName2   string `json:"target_bot_name"`
	Task          string `json:"task"`
	TaskText      string `json:"taskText"`
	Role          string `json:"role"`
}

func (t delegationTaskIn) botID() string {
	if strings.TrimSpace(t.TargetBotID) != "" {
		return strings.TrimSpace(t.TargetBotID)
	}
	return strings.TrimSpace(t.TargetBotID2)
}

func (t delegationTaskIn) botName() string {
	if strings.TrimSpace(t.TargetBotName) != "" {
		return strings.TrimSpace(t.TargetBotName)
	}
	return strings.TrimSpace(t.TargetName2)
}

func (t delegationTaskIn) task() string {
	if strings.TrimSpace(t.Task) != "" {
		return strings.TrimSpace(t.Task)
	}
	return strings.TrimSpace(t.TaskText)
}

type delegationRow struct {
	ID               string     `json:"id"`
	ChainID          string     `json:"chainId"`
	UserID           string     `json:"userId"`
	CoordinatorBotID string     `json:"coordinatorBotId"`
	OriginSessionID  string     `json:"originSessionId"`
	OriginChatID     string     `json:"originChatId"`
	Title            string     `json:"title"`
	Status           string     `json:"status"`
	Stage            string     `json:"stage"`
	RoundNo          int        `json:"roundNo"`
	MaxRounds        int        `json:"maxRounds"`
	CancelRequested  bool       `json:"cancelRequested"`
	WakeState        string     `json:"wakeState"`
	ErrorMessage     string     `json:"errorMessage"`
	Summary          string     `json:"summary"`
	CreatedAt        time.Time  `json:"createdAt"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	CompletedAt      *time.Time `json:"completedAt,omitempty"`
	Resumable        bool       `json:"resumable"`
	Steps            []stepRow  `json:"steps"`
}

type stepRow struct {
	ID             string     `json:"id"`
	DelegationID   string     `json:"delegationId"`
	Seq            int        `json:"seq"`
	TargetBotID    string     `json:"targetBotId"`
	TargetBotName  string     `json:"targetBotName"`
	Role           string     `json:"role"`
	Status         string     `json:"status"`
	ScopeSessionID string     `json:"scopeSessionId"`
	TaskText       string     `json:"taskText"`
	OutputSummary  string     `json:"outputSummary"`
	ErrorMessage   string     `json:"errorMessage"`
	DurationMs     int64      `json:"durationMs"`
	A2ATaskID      string     `json:"a2aTaskId,omitempty"`
	A2AContextID   string     `json:"a2aContextId,omitempty"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	EndedAt        *time.Time `json:"endedAt,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time             `json:"updatedAt"`
	ToolEvents     []delegationToolEvent `json:"toolEvents,omitempty"`
}

type delegationToolEvent struct {
	ID            string          `json:"id"`
	Seq           int             `json:"seq"`
	EventType     string          `json:"eventType"`
	ToolName      string          `json:"toolName,omitempty"`
	ToolInput     json.RawMessage `json:"toolInput,omitempty"`
	ToolOutput    string          `json:"toolOutput,omitempty"`
	DurationMs    *int            `json:"durationMs,omitempty"`
	FrameworkMeta json.RawMessage `json:"frameworkMeta,omitempty"`
	OccurredAt    time.Time       `json:"occurredAt"`
}

const delegationSelect = `SELECT id, chain_id, user_id, coordinator_bot_id, origin_session_id, origin_chat_id, title,
 status, stage, round_no, max_rounds, cancel_requested, wake_state, error_message, summary, created_at, updated_at, completed_at
 FROM cp.bot_delegations`

func scanDelegation(row pgx.Row) (delegationRow, error) {
	var d delegationRow
	err := row.Scan(&d.ID, &d.ChainID, &d.UserID, &d.CoordinatorBotID, &d.OriginSessionID, &d.OriginChatID, &d.Title,
		&d.Status, &d.Stage, &d.RoundNo, &d.MaxRounds, &d.CancelRequested, &d.WakeState, &d.ErrorMessage, &d.Summary,
		&d.CreatedAt, &d.UpdatedAt, &d.CompletedAt)
	d.Steps = []stepRow{}
	return d, err
}

func (s *Server) loadDelegation(ctx context.Context, id string) (delegationRow, error) {
	d, err := scanDelegation(s.db.Pool.QueryRow(ctx, delegationSelect+` WHERE id=$1`, id))
	if err != nil {
		return d, err
	}
	steps, err := s.loadDelegationSteps(ctx, id)
	if err != nil {
		return d, err
	}
	d.Steps = steps
	d.Resumable = isDelegationResumable(d)
	return d, nil
}

func (s *Server) loadDelegationSteps(ctx context.Context, delegationID string) ([]stepRow, error) {
	rows, err := s.db.Pool.Query(ctx, `SELECT id, delegation_id, seq, target_bot_id, target_bot_name, role, status,
 scope_session_id, task_text, output_summary, error_message, duration_ms, a2a_task_id, a2a_context_id, started_at, ended_at, created_at, updated_at
 FROM cp.bot_delegation_steps WHERE delegation_id=$1 ORDER BY seq`, delegationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []stepRow{}
	for rows.Next() {
		var st stepRow
		if err := rows.Scan(&st.ID, &st.DelegationID, &st.Seq, &st.TargetBotID, &st.TargetBotName, &st.Role, &st.Status,
			&st.ScopeSessionID, &st.TaskText, &st.OutputSummary, &st.ErrorMessage, &st.DurationMs, &st.A2ATaskID, &st.A2AContextID, &st.StartedAt, &st.EndedAt,
			&st.CreatedAt, &st.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

type originChat struct {
	ChatID string
	Title  string
	Agent  string
}

func (s *Server) lookupOriginChat(ctx context.Context, runtimeSessionID string) originChat {
	var c originChat
	if !s.pgTableExists(ctx, "rt.chat_conversations") {
		return c
	}
	_ = s.db.Pool.QueryRow(ctx, `SELECT id::text, title FROM rt.chat_conversations
 WHERE runtime_session_id=$1 ORDER BY created_at DESC LIMIT 1`, runtimeSessionID).Scan(&c.ChatID, &c.Title)
	return c
}

func isDelegScopeTitle(title string) bool {
	t := strings.TrimSpace(title)
	return strings.Contains(t, "deleg:")
}

func (s *Server) sessionIsDelegScope(ctx context.Context, sessionID string) bool {
	chat := s.lookupOriginChat(ctx, sessionID)
	if isDelegScopeTitle(chat.Title) {
		return true
	}
	var n int
	_ = s.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM cp.bot_delegation_steps WHERE scope_session_id=$1 AND scope_session_id <> ''`, sessionID).Scan(&n)
	return n > 0
}

type availableBot struct {
	BotID       string `json:"botId"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Server) loadPrivateBotOwners(ctx context.Context) map[string]string {
	owners := map[string]string{}
	if s.pgTableExists(ctx, "cp.plaza_kv") {
		rows, err := s.db.Pool.Query(ctx, `SELECT key, value_json FROM cp.plaza_kv WHERE ns = 'private_bot_meta'`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var k string
				var raw []byte
				if rows.Scan(&k, &raw) == nil {
					var m map[string]any
					if json.Unmarshal(raw, &m) == nil {
						if vis, _ := m["visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "private") {
							owner, _ := m["owner_id"].(string)
							owners[strings.TrimSpace(k)] = strings.TrimSpace(owner)
						}
					}
				}
			}
		}
	}
	if s.pgTableExists(ctx, "cp.user_primary_bots") {
		rows, err := s.db.Pool.Query(ctx, `SELECT agent_id, user_id FROM cp.user_primary_bots`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var aid, uid string
				if rows.Scan(&aid, &uid) == nil && strings.TrimSpace(aid) != "" {
					owners[strings.TrimSpace(aid)] = strings.TrimSpace(uid)
				}
			}
		}
	}
	return owners
}

func (s *Server) listVisibleBotsForUser(ctx context.Context, userID, coordinatorBotID string) ([]availableBot, error) {
	out := []availableBot{}
	if !s.pgTableExists(ctx, "rt.agents") {
		return out, nil
	}
	// Older or partial rt.agents tables may not have labels. Private ownership can
	// still be resolved from cp.private_bot_meta, so omit labels instead of failing with 42703.
	labelsExpr := "COALESCE(labels, '{}'::jsonb)"
	if !s.pgColumnExists(ctx, "rt", "agents", "labels") {
		labelsExpr = "'{}'::jsonb"
	}
	rows, err := s.db.Pool.Query(ctx, `SELECT id::text, display_name, COALESCE(description, ''), `+labelsExpr+`
 FROM rt.agents WHERE status='active' AND archived_at IS NULL ORDER BY display_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type item struct {
		id, name, desc string
		labelsRaw      []byte
	}
	items := []item{}
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.name, &it.desc, &it.labelsRaw); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	privateOwners := s.loadPrivateBotOwners(ctx)

	var ns model.Namespace
	havePolicy := false
	if s.pgTableExists(ctx, "rt.access_namespaces") {
		var payload []byte
		err := s.db.Pool.QueryRow(ctx, `SELECT payload FROM rt.access_namespaces WHERE tenant='default' AND name='default'`).Scan(&payload)
		if err == nil && len(payload) > 0 && json.Unmarshal(payload, &ns) == nil {
			havePolicy = true
		}
	}
	for _, it := range items {
		if coordinatorBotID != "" && it.id == coordinatorBotID {
			continue
		}
		// Enforce private Bot visibility isolation: only the owning user can see or delegate to a private Bot.
		isPrivate := false
		privateOwner := ""
		if len(it.labelsRaw) > 0 {
			var labels map[string]any
			if json.Unmarshal(it.labelsRaw, &labels) == nil {
				if vis, _ := labels["plaza.visibility"].(string); strings.EqualFold(strings.TrimSpace(vis), "private") {
					isPrivate = true
					if o, _ := labels["plaza.owner_id"].(string); strings.TrimSpace(o) != "" {
						privateOwner = strings.TrimSpace(o)
					}
				}
			}
		}
		if kvOwner, ok := privateOwners[it.id]; ok {
			isPrivate = true
			if privateOwner == "" {
				privateOwner = kvOwner
			}
		}
		if isPrivate && (privateOwner == "" || privateOwner != strings.TrimSpace(userID)) {
			continue
		}
		if havePolicy {
			if !ns.Decide(userID, "agent:"+it.id, "discover").Allowed {
				continue
			}
		}
		out = append(out, availableBot{BotID: it.id, Name: it.name, Description: it.desc})
	}
	s.enrichAvailableBotDescriptions(ctx, out)
	return out, nil
}

func (s *Server) internalAvailableBots(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	sess, err := s.loadSession(c.Request.Context(), sessionID)
	if err != nil {
		writeErr(c, http.StatusNotFound, "session not found")
		return
	}
	userID := s.resolveSessionCallerUserID(c.Request.Context(), sess)
	if userID == "" {
		c.JSON(http.StatusOK, gin.H{"sessionId": sessionID, "resolvedUserId": "", "coordinatorBotId": sess.AgentID, "bots": []availableBot{}})
		return
	}
	bots, err := s.listVisibleBotsForUser(c.Request.Context(), userID, sess.AgentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"sessionId":        sessionID,
		"resolvedUserId":   userID,
		"coordinatorBotId": sess.AgentID,
		"nested":           s.sessionIsDelegScope(c.Request.Context(), sessionID),
		"bots":             bots,
	})
}

func (s *Server) internalCreateDelegation(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	var body struct {
		Title        string             `json:"title"`
		ChainID      string             `json:"chainId"`
		ChainID2     string             `json:"chain_id"`
		MaxRounds    int                `json:"maxRounds"`
		Stage        string             `json:"stage"`
		TargetBotID  string             `json:"targetBotId"`
		TargetBotID2 string             `json:"target_bot_id"`
		Task         string             `json:"task"`
		Tasks        []delegationTaskIn `json:"tasks"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	tasks := body.Tasks
	single := strings.TrimSpace(body.TargetBotID)
	if single == "" {
		single = strings.TrimSpace(body.TargetBotID2)
	}
	if len(tasks) == 0 && single != "" {
		tasks = []delegationTaskIn{{TargetBotID: single, Task: body.Task}}
	}
	if len(tasks) == 0 {
		writeErr(c, http.StatusBadRequest, "tasks required")
		return
	}
	ctx := c.Request.Context()
	sess, err := s.loadSession(ctx, sessionID)
	if err != nil {
		writeErr(c, http.StatusNotFound, "session not found")
		return
	}
	if s.sessionIsDelegScope(ctx, sessionID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "禁止在派活子会话中再次派活", "code": "nested_delegation_forbidden"})
		return
	}
	userID := s.resolveSessionCallerUserID(ctx, sess)
	if userID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "无法解析会话所属用户", "code": "user_unresolved"})
		return
	}
	coordinator := sess.AgentID
	visible, err := s.listVisibleBotsForUser(ctx, userID, "")
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	visibleSet := map[string]availableBot{}
	for _, b := range visible {
		visibleSet[b.BotID] = b
	}
	for _, t := range tasks {
		id := t.botID()
		if id == "" || t.task() == "" {
			writeErr(c, http.StatusBadRequest, "targetBotId and task required")
			return
		}
		if id == coordinator {
			c.JSON(http.StatusForbidden, gin.H{"error": "禁止 Bot 派活给自己", "code": "self_delegation_forbidden"})
			return
		}
		if _, ok := visibleSet[id]; !ok {
			c.JSON(http.StatusForbidden, gin.H{"error": "目标 Bot 不可见或无访问权限：" + id, "code": "bot_not_visible"})
			return
		}
	}

	chainID := strings.TrimSpace(body.ChainID)
	if chainID == "" {
		chainID = strings.TrimSpace(body.ChainID2)
	}
	maxRounds := body.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 6
	}
	roundNo := 1
	if chainID != "" {
		var prevMax, prevLimit int
		var prevUser, prevStatus string
		err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(round_no),0), COALESCE(MAX(max_rounds),6),
 COALESCE(MIN(user_id),''), COALESCE((ARRAY_AGG(status ORDER BY round_no DESC))[1], '')
 FROM cp.bot_delegations WHERE chain_id=$1`, chainID).Scan(&prevMax, &prevLimit, &prevUser, &prevStatus)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		if prevMax == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "chain not found", "code": "chain_not_found"})
			return
		}
		if prevUser != "" && prevUser != userID {
			c.JSON(http.StatusForbidden, gin.H{"error": "无权继续该接力链", "code": "chain_forbidden"})
			return
		}
		if prevStatus == "cancelled" {
			c.JSON(http.StatusConflict, gin.H{"error": "接力链已取消", "code": "chain_cancelled"})
			return
		}
		if prevLimit > 0 {
			maxRounds = prevLimit
		}
		roundNo = prevMax + 1
		if roundNo > maxRounds {
			c.JSON(http.StatusConflict, gin.H{"error": "已达接力轮次上限", "code": "max_rounds_exceeded", "roundNo": roundNo, "maxRounds": maxRounds})
			return
		}
	}

	origin := s.lookupOriginChat(ctx, sessionID)
	delegID := "dlg_" + plazaNewID()[:16]
	if chainID == "" {
		chainID = delegID
	}
	stage := strings.TrimSpace(body.Stage)
	if stage == "" {
		stage = "execute"
	}
	title := strings.TrimSpace(body.Title)
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO cp.bot_delegations
 (id, chain_id, user_id, coordinator_bot_id, origin_session_id, origin_chat_id, title, status, stage, round_no, max_rounds, wake_state)
 VALUES ($1,$2,$3,$4,$5,$6,$7,'queued',$8,$9,$10,'none')`,
		delegID, chainID, userID, coordinator, sessionID, origin.ChatID, title, stage, roundNo, maxRounds)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	stepIDs := []string{}
	for i, t := range tasks {
		stepID := "dls_" + plazaNewID()[:16]
		name := t.botName()
		if name == "" {
			name = visibleSet[t.botID()].Name
		}
		role := strings.TrimSpace(t.Role)
		if role == "" {
			role = "executor"
		}
		_, err = tx.Exec(ctx, `INSERT INTO cp.bot_delegation_steps
 (id, delegation_id, seq, target_bot_id, target_bot_name, role, status, task_text)
 VALUES ($1,$2,$3,$4,$5,$6,'queued',$7)`, stepID, delegID, i+1, t.botID(), name, role, t.task())
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"delegation_id": delegID,
			"step_id":       stepID,
			"user_id":       userID,
			"target_bot_id": t.botID(),
			"seq":           i + 1,
		})
		qid := "q_" + plazaNewID()[:16]
		_, err = tx.Exec(ctx, `INSERT INTO cp.plaza_dispatch_queue
 (id, kind, partition_key, user_id, target_bot_id, payload_json, status, attempts, max_attempts, next_run_at)
 VALUES ($1,'delegation_step',$2,$3,$4,$5::jsonb,'pending',0,3,NOW())`,
			qid, "deleg-step:"+stepID, userID, t.botID(), string(payload))
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		stepIDs = append(stepIDs, stepID)
	}
	if err := tx.Commit(ctx); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	d, err := s.loadDelegation(ctx, delegID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegationId": delegID, "stepIds": stepIDs, "delegation": d})
}

func (s *Server) listDelegations(ctx context.Context, where string, args ...any) ([]delegationRow, error) {
	rows, err := s.db.Pool.Query(ctx, delegationSelect+" WHERE "+where+" ORDER BY created_at DESC LIMIT 50", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []delegationRow{}
	for rows.Next() {
		d, err := scanDelegation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		steps, err := s.loadDelegationSteps(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Steps = steps
		out[i].Resumable = isDelegationResumable(out[i])
	}
	return out, nil
}

func (s *Server) internalListSessionDelegations(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	items, err := s.listDelegations(c.Request.Context(), "origin_session_id=$1", sessionID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaListDelegations(c *gin.Context) {
	userID := strings.TrimSpace(c.Query("user_id"))
	botID := strings.TrimSpace(c.Query("coordinator_bot_id"))
	sessionID := strings.TrimSpace(c.Query("origin_session_id"))
	if userID == "" {
		writeErr(c, http.StatusBadRequest, "user_id required")
		return
	}
	where := "user_id=$1"
	args := []any{userID}
	if botID != "" {
		args = append(args, botID)
		where += " AND coordinator_bot_id=$2"
	}
	if sessionID != "" {
		args = append(args, sessionID)
		where += " AND origin_session_id=$" + itoa(len(args))
	}
	items, err := s.listDelegations(c.Request.Context(), where, args...)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (s *Server) plazaGetDelegation(c *gin.Context) {
	d, err := s.loadDelegation(c.Request.Context(), c.Param("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegation": d})
}

func (s *Server) plazaPatchDelegation(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Status       *string `json:"status"`
		Stage        *string `json:"stage"`
		WakeState    *string `json:"wakeState"`
		ErrorMessage *string `json:"errorMessage"`
		Summary      *string `json:"summary"`
		Completed    bool    `json:"completed"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	ctx := c.Request.Context()
	cur, err := s.loadDelegation(ctx, id)
	if err != nil {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if cur.Status == "cancelled" || cur.CancelRequested {
		c.JSON(http.StatusOK, gin.H{"delegation": cur, "ignored": true})
		return
	}
	status := cur.Status
	if body.Status != nil && strings.TrimSpace(*body.Status) != "" {
		status = strings.TrimSpace(*body.Status)
	}
	stage := cur.Stage
	if body.Stage != nil {
		stage = *body.Stage
	}
	wake := cur.WakeState
	if body.WakeState != nil && strings.TrimSpace(*body.WakeState) != "" {
		wake = strings.TrimSpace(*body.WakeState)
	}
	errMsg := cur.ErrorMessage
	if body.ErrorMessage != nil {
		errMsg = *body.ErrorMessage
	}
	summary := cur.Summary
	if body.Summary != nil {
		summary = *body.Summary
	}
	completed := body.Completed || status == "completed" || status == "failed" || status == "cancelled"
	_, err = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegations SET status=$2, stage=$3, wake_state=$4, error_message=$5, summary=$6,
 updated_at=NOW(), completed_at=CASE WHEN $7 THEN COALESCE(completed_at, NOW()) ELSE completed_at END
 WHERE id=$1 AND status <> 'cancelled' AND cancel_requested=FALSE`, id, status, stage, wake, errMsg, summary, completed)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	d, _ := s.loadDelegation(ctx, id)
	c.JSON(http.StatusOK, gin.H{"delegation": d})
}

func (s *Server) plazaPatchDelegationStep(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Status         *string `json:"status"`
		ScopeSessionID *string `json:"scopeSessionId"`
		OutputSummary  *string `json:"outputSummary"`
		ErrorMessage   *string `json:"errorMessage"`
		DurationMs     *int64  `json:"durationMs"`
		A2ATaskID      *string `json:"a2aTaskId"`
		A2AContextID   *string `json:"a2aContextId"`
		MarkStarted    bool    `json:"markStarted"`
		MarkEnded      bool    `json:"markEnded"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	ctx := c.Request.Context()
	var delegID, curStatus string
	err := s.db.Pool.QueryRow(ctx, `SELECT delegation_id, status FROM cp.bot_delegation_steps WHERE id=$1`, id).Scan(&delegID, &curStatus)
	if err != nil {
		writeErr(c, http.StatusNotFound, "step not found")
		return
	}
	var cancel bool
	var delegStatus string
	_ = s.db.Pool.QueryRow(ctx, `SELECT cancel_requested, status FROM cp.bot_delegations WHERE id=$1`, delegID).Scan(&cancel, &delegStatus)
	status := curStatus
	if body.Status != nil && strings.TrimSpace(*body.Status) != "" {
		status = strings.TrimSpace(*body.Status)
	}
	if cancel || delegStatus == "cancelled" {
		if status != "cancelled" {
			status = "cancelled"
		}
	}
	_, err = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegation_steps SET
 status=$2,
 scope_session_id=COALESCE($3, scope_session_id),
 output_summary=COALESCE($4, output_summary),
 error_message=COALESCE($5, error_message),
 duration_ms=COALESCE($6, duration_ms),
 a2a_task_id=COALESCE($9, a2a_task_id),
 a2a_context_id=COALESCE($10, a2a_context_id),
 started_at=CASE WHEN $7 THEN COALESCE(started_at, NOW()) ELSE started_at END,
 ended_at=CASE WHEN $8 OR $2 IN ('completed','failed','cancelled') THEN COALESCE(ended_at, NOW()) ELSE ended_at END,
 updated_at=NOW()
 WHERE id=$1`, id, status, body.ScopeSessionID, body.OutputSummary, body.ErrorMessage, body.DurationMs, body.MarkStarted, body.MarkEnded, body.A2ATaskID, body.A2AContextID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if status == "running" && !cancel {
		_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegations SET status='running', updated_at=NOW()
 WHERE id=$1 AND status='queued' AND cancel_requested=FALSE`, delegID)
	}
	d, _ := s.loadDelegation(ctx, delegID)
	c.JSON(http.StatusOK, gin.H{"delegation": d})
}

func (s *Server) plazaMaybeWakeDelegation(c *gin.Context) {
	id := c.Param("id")
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer tx.Rollback(ctx)
	var status, wake, origin, userID string
	var cancel bool
	err = tx.QueryRow(ctx, `SELECT status, wake_state, origin_session_id, user_id, cancel_requested
 FROM cp.bot_delegations WHERE id=$1 FOR UPDATE`, id).Scan(&status, &wake, &origin, &userID, &cancel)
	if err != nil {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if cancel || status == "cancelled" {
		_, _ = tx.Exec(ctx, `UPDATE cp.bot_delegations SET wake_state='skipped', updated_at=NOW() WHERE id=$1`, id)
		_ = tx.Commit(ctx)
		c.JSON(http.StatusOK, gin.H{"enqueued": false, "reason": "cancelled"})
		return
	}
	var open int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM cp.bot_delegation_steps WHERE delegation_id=$1 AND status NOT IN ('completed','failed','cancelled')`, id).Scan(&open); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if open > 0 {
		_ = tx.Commit(ctx)
		c.JSON(http.StatusOK, gin.H{"enqueued": false, "reason": "steps_pending"})
		return
	}
	if wake == "pending" || wake == "waking" || wake == "done" || status == "waking" || status == "completed" {
		_ = tx.Commit(ctx)
		c.JSON(http.StatusOK, gin.H{"enqueued": false, "reason": "already_" + wake})
		return
	}
	payload, _ := json.Marshal(map[string]any{"delegation_id": id, "user_id": userID, "origin_session_id": origin})
	qid := "q_" + plazaNewID()[:16]
	_, err = tx.Exec(ctx, `INSERT INTO cp.plaza_dispatch_queue
 (id, kind, partition_key, user_id, payload_json, status, attempts, max_attempts, next_run_at)
 VALUES ($1,'delegation_wake',$2,$3,$4::jsonb,'pending',0,5,NOW())`, qid, "deleg-wake:"+origin, userID, string(payload))
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	_, err = tx.Exec(ctx, `UPDATE cp.bot_delegations SET status='waking', wake_state='pending', updated_at=NOW() WHERE id=$1`, id)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(ctx); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"enqueued": true, "queueId": qid})
}

func (s *Server) cancelDelegation(ctx context.Context, id, expectUser string) (delegationRow, []string, error) {
	d, err := s.loadDelegation(ctx, id)
	if err != nil {
		return d, nil, err
	}
	if expectUser != "" && d.UserID != expectUser {
		return d, nil, errForbidden
	}
	_, err = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegations SET cancel_requested=TRUE, status='cancelled',
 wake_state=CASE WHEN wake_state='done' THEN wake_state ELSE 'skipped' END,
 updated_at=NOW(), completed_at=COALESCE(completed_at, NOW()) WHERE id=$1`, id)
	if err != nil {
		return d, nil, err
	}
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegation_steps SET status='cancelled', ended_at=COALESCE(ended_at, NOW()), updated_at=NOW()
 WHERE delegation_id=$1 AND status IN ('queued','running')`, id)
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.plaza_dispatch_queue SET status='canceled', updated_at=NOW()
 WHERE status IN ('pending','running') AND payload_json->>'delegation_id'=$1`, id)
	rows, err := s.db.Pool.Query(ctx, `SELECT scope_session_id FROM cp.bot_delegation_steps WHERE delegation_id=$1 AND scope_session_id <> ''`, id)
	if err != nil {
		return d, nil, err
	}
	defer rows.Close()
	scopes := []string{}
	for rows.Next() {
		var sid string
		if err := rows.Scan(&sid); err == nil && sid != "" {
			scopes = append(scopes, sid)
		}
	}
	d, err = s.loadDelegation(ctx, id)
	return d, scopes, err
}

var errForbidden = errors.New("forbidden")

func (s *Server) internalCancelDelegation(c *gin.Context) {
	sessionID := strings.TrimSpace(c.Param("id"))
	id := c.Param("delegationId")
	d, err := s.loadDelegation(c.Request.Context(), id)
	if err != nil {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if d.OriginSessionID != sessionID {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	d, scopes, err := s.cancelDelegation(c.Request.Context(), id, "")
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegation": d, "scopeSessionIds": scopes})
}

func (s *Server) plazaCancelDelegationByID(c *gin.Context) {
	var body struct {
		UserID string `json:"user_id"`
	}
	_ = c.ShouldBindJSON(&body)
	d, scopes, err := s.cancelDelegation(c.Request.Context(), c.Param("id"), strings.TrimSpace(body.UserID))
	if errors.Is(err, errForbidden) {
		writeErr(c, http.StatusForbidden, "无权取消该派活")
		return
	}
	if err != nil {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegation": d, "scopeSessionIds": scopes})
}

var errNotResumable = errors.New("delegation not resumable")

func isDelegationResumable(d delegationRow) bool {
	if d.CancelRequested || d.Status == "cancelled" {
		return false
	}
	if d.Status == "queued" || d.Status == "running" || d.Status == "waking" || d.Status == "completed" {
		return false
	}
	if d.Status == "failed" || d.Status == "interrupted" {
		return true
	}
	for _, st := range d.Steps {
		if st.Status == "failed" || st.Status == "interrupted" {
			return true
		}
	}
	return false
}

func (s *Server) resumeDelegation(ctx context.Context, id, expectUser string) (delegationRow, []string, error) {
	id = strings.TrimSpace(id)
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		return delegationRow{}, nil, err
	}
	defer tx.Rollback(ctx)

	var d delegationRow
	err = tx.QueryRow(ctx, delegationSelect+` WHERE id=$1 FOR UPDATE`, id).Scan(
		&d.ID, &d.ChainID, &d.UserID, &d.CoordinatorBotID, &d.OriginSessionID, &d.OriginChatID, &d.Title,
		&d.Status, &d.Stage, &d.RoundNo, &d.MaxRounds, &d.CancelRequested, &d.WakeState, &d.ErrorMessage, &d.Summary,
		&d.CreatedAt, &d.UpdatedAt, &d.CompletedAt,
	)
	if err != nil {
		return delegationRow{}, nil, err
	}
	if expectUser != "" && strings.TrimSpace(d.UserID) != strings.TrimSpace(expectUser) {
		return delegationRow{}, nil, errForbidden
	}
	if d.CancelRequested || d.Status == "cancelled" || d.Status == "queued" || d.Status == "running" || d.Status == "waking" || d.Status == "completed" {
		return delegationRow{}, nil, errNotResumable
	}

	rows, err := tx.Query(ctx, `SELECT id, seq, target_bot_id, status, scope_session_id
 FROM cp.bot_delegation_steps WHERE delegation_id=$1 ORDER BY seq`, id)
	if err != nil {
		return delegationRow{}, nil, err
	}
	type stepResumeInfo struct {
		id, targetBotID, status, scopeSessionID string
		seq                                     int
	}
	var allSteps []stepResumeInfo
	for rows.Next() {
		var st stepResumeInfo
		if err := rows.Scan(&st.id, &st.seq, &st.targetBotID, &st.status, &st.scopeSessionID); err != nil {
			rows.Close()
			return delegationRow{}, nil, err
		}
		allSteps = append(allSteps, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return delegationRow{}, nil, err
	}

	resumedStepIDs := []string{}
	for _, st := range allSteps {
		if st.status == "completed" {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE cp.bot_delegation_steps
 SET status='queued', error_message='', ended_at=NULL, updated_at=NOW()
 WHERE id=$1`, st.id); err != nil {
			return delegationRow{}, nil, err
		}
		_, _ = tx.Exec(ctx, `UPDATE cp.plaza_dispatch_queue
 SET status='canceled', updated_at=NOW()
 WHERE kind='delegation_step' AND status IN ('pending','running') AND payload_json->>'step_id'=$1`, st.id)

		payload, _ := json.Marshal(map[string]any{
			"delegation_id": id,
			"step_id":       st.id,
			"user_id":       d.UserID,
			"target_bot_id": st.targetBotID,
			"seq":           st.seq,
			"resume":        true,
		})
		qid := "q_" + plazaNewID()[:16]
		if _, err := tx.Exec(ctx, `INSERT INTO cp.plaza_dispatch_queue
 (id, kind, partition_key, user_id, target_bot_id, payload_json, status, attempts, max_attempts, next_run_at)
 VALUES ($1,'delegation_step',$2,$3,$4,$5::jsonb,'pending',0,3,NOW())`,
			qid, "deleg-step:"+st.id, d.UserID, st.targetBotID, string(payload)); err != nil {
			return delegationRow{}, nil, err
		}
		resumedStepIDs = append(resumedStepIDs, st.id)
	}

	if len(resumedStepIDs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE cp.bot_delegations
 SET status='queued', wake_state='none', error_message='', completed_at=NULL, updated_at=NOW()
 WHERE id=$1`, id); err != nil {
			return delegationRow{}, nil, err
		}
	} else {
		// All steps already completed; re-enqueue coordinator wake so results are consolidated.
		_, _ = tx.Exec(ctx, `UPDATE cp.plaza_dispatch_queue
 SET status='canceled', updated_at=NOW()
 WHERE kind='delegation_wake' AND status IN ('pending','running') AND payload_json->>'delegation_id'=$1`, id)
		payload, _ := json.Marshal(map[string]any{
			"delegation_id":     id,
			"user_id":           d.UserID,
			"origin_session_id": d.OriginSessionID,
		})
		qid := "q_" + plazaNewID()[:16]
		if _, err := tx.Exec(ctx, `INSERT INTO cp.plaza_dispatch_queue
 (id, kind, partition_key, user_id, payload_json, status, attempts, max_attempts, next_run_at)
 VALUES ($1,'delegation_wake',$2,$3,$4::jsonb,'pending',0,5,NOW())`,
			qid, "deleg-wake:"+d.OriginSessionID, d.UserID, string(payload)); err != nil {
			return delegationRow{}, nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE cp.bot_delegations
 SET status='waking', wake_state='pending', error_message='', completed_at=NULL, updated_at=NOW()
 WHERE id=$1`, id); err != nil {
			return delegationRow{}, nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return delegationRow{}, nil, err
	}
	reloaded, err := s.loadDelegation(ctx, id)
	return reloaded, resumedStepIDs, err
}

func (s *Server) plazaResumeDelegationByID(c *gin.Context) {
	var body struct {
		UserID string `json:"user_id"`
	}
	_ = c.ShouldBindJSON(&body)
	d, resumed, err := s.resumeDelegation(c.Request.Context(), c.Param("id"), strings.TrimSpace(body.UserID))
	if errors.Is(err, errForbidden) {
		writeErr(c, http.StatusForbidden, "无权续跑该派活")
		return
	}
	if errors.Is(err, errNotResumable) {
		writeErr(c, http.StatusConflict, "当前状态不支持续跑")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegation": d, "resumedStepIds": resumed})
}

// plazaRecoverOrphanDelegationSteps marks any step stuck in 'running' whose queue job has
// already finished/dead-lettered/disappeared as 'interrupted' so it never hangs forever.
func (s *Server) plazaRecoverOrphanDelegationSteps(c *gin.Context) {
	ctx := c.Request.Context()
	rows, err := s.db.Pool.Query(ctx, `
SELECT st.id, st.delegation_id
FROM cp.bot_delegation_steps st
JOIN cp.bot_delegations d ON d.id = st.delegation_id
WHERE st.status = 'running'
  AND d.cancel_requested = FALSE
  AND d.status NOT IN ('cancelled', 'completed')
  AND NOT EXISTS (
    SELECT 1 FROM cp.plaza_dispatch_queue q
    WHERE q.kind = 'delegation_step'
      AND q.payload_json->>'step_id' = st.id
      AND q.status IN ('pending', 'running')
  )`)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	type orphanRow struct{ stepID, delegID string }
	var orphans []orphanRow
	for rows.Next() {
		var o orphanRow
		if err := rows.Scan(&o.stepID, &o.delegID); err == nil {
			orphans = append(orphans, o)
		}
	}
	rows.Close()

	recoveredSteps := make([]string, 0, len(orphans))
	affectedDelegs := map[string]struct{}{}
	for _, o := range orphans {
		tag, err := s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegation_steps
 SET status='interrupted',
     error_message=CASE WHEN error_message='' THEN '执行进程异常中断，已保留进度，可点击续跑继续' ELSE error_message END,
     ended_at=COALESCE(ended_at, NOW()),
     updated_at=NOW()
 WHERE id=$1 AND status='running'`, o.stepID)
		if err == nil && tag.RowsAffected() > 0 {
			recoveredSteps = append(recoveredSteps, o.stepID)
			affectedDelegs[o.delegID] = struct{}{}
		}
	}

	recoveredDelegs := make([]string, 0, len(affectedDelegs))
	for delegID := range affectedDelegs {
		var active int
		if err := s.db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM cp.bot_delegation_steps
 WHERE delegation_id=$1 AND status IN ('queued','running')`, delegID).Scan(&active); err == nil && active == 0 {
			tag, err := s.db.Pool.Exec(ctx, `UPDATE cp.bot_delegations
 SET status='interrupted',
     error_message=CASE WHEN error_message='' THEN '部分子任务因服务中断未完成，可点击续跑继续' ELSE error_message END,
     updated_at=NOW()
 WHERE id=$1 AND status IN ('queued','running') AND cancel_requested=FALSE`, delegID)
			if err == nil && tag.RowsAffected() > 0 {
				recoveredDelegs = append(recoveredDelegs, delegID)
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"recoveredSteps":       recoveredSteps,
		"recoveredDelegations": recoveredDelegs,
	})
}
