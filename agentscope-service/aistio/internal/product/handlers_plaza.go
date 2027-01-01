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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var plazaMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.plaza_kv (
    ns         TEXT NOT NULL,
    key        TEXT NOT NULL,
    value_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (ns, key)
);

CREATE TABLE IF NOT EXISTS cp.plaza_user_bot_prefs (
    user_id              TEXT NOT NULL,
    agent_id             TEXT NOT NULL,
    rules                TEXT NOT NULL DEFAULT '',
    subscribed           BOOLEAN NOT NULL DEFAULT FALSE,
    preferences_json     JSONB NOT NULL DEFAULT '[]'::jsonb,
    scoped_sessions_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, agent_id)
);
CREATE INDEX IF NOT EXISTS idx_plaza_user_bot_prefs_user ON cp.plaza_user_bot_prefs (user_id);

CREATE TABLE IF NOT EXISTS cp.plaza_groups (
    id                 TEXT PRIMARY KEY,
    tenant_id          TEXT NOT NULL DEFAULT 'tenant-default',
    owner_id           TEXT NOT NULL,
    name               TEXT NOT NULL,
    avatar_url         TEXT NOT NULL DEFAULT '',
    coordinator_bot_id TEXT NOT NULL DEFAULT '',
    max_hops           INT NOT NULL DEFAULT 6,
    current_round_id   TEXT NOT NULL DEFAULT '',
    round_hops         INT NOT NULL DEFAULT 0,
    halted             BOOLEAN NOT NULL DEFAULT FALSE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_groups_owner ON cp.plaza_groups (owner_id);

CREATE TABLE IF NOT EXISTS cp.plaza_group_members (
    group_id             TEXT NOT NULL REFERENCES cp.plaza_groups(id) ON DELETE CASCADE,
    member_type          TEXT NOT NULL,
    member_id            TEXT NOT NULL,
    display_name         TEXT NOT NULL DEFAULT '',
    last_seen_message_id TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (group_id, member_type, member_id)
);
CREATE INDEX IF NOT EXISTS idx_plaza_group_members_member ON cp.plaza_group_members (member_type, member_id);

CREATE TABLE IF NOT EXISTS cp.plaza_group_messages (
    id            TEXT PRIMARY KEY,
    seq           BIGSERIAL,
    group_id      TEXT NOT NULL REFERENCES cp.plaza_groups(id) ON DELETE CASCADE,
    round_id      TEXT NOT NULL DEFAULT '',
    sender_type   TEXT NOT NULL,
    sender_id     TEXT NOT NULL DEFAULT '',
    sender_name   TEXT NOT NULL DEFAULT '',
    content       TEXT NOT NULL DEFAULT '',
    mentions_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_group_messages_group_seq ON cp.plaza_group_messages (group_id, seq);

CREATE TABLE IF NOT EXISTS cp.plaza_duo_chats (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL,
    bot_a_id      TEXT NOT NULL,
    bot_b_id      TEXT NOT NULL,
    topic         TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'done',
    messages_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_duo_chats_user ON cp.plaza_duo_chats (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS cp.plaza_bot_messages (
    id          TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL,
    from_bot_id TEXT NOT NULL,
    to_bot_id   TEXT NOT NULL,
    priority    BOOLEAN NOT NULL DEFAULT TRUE,
    replying_to TEXT NOT NULL DEFAULT '',
    content     TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'pending',
    hop_count   INT NOT NULL DEFAULT 0,
    read_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    replied_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_messages_inbox ON cp.plaza_bot_messages (user_id, to_bot_id, status, created_at);

CREATE TABLE IF NOT EXISTS cp.plaza_handoffs (
    id            TEXT PRIMARY KEY,
    ask_id        TEXT NOT NULL UNIQUE,
    user_id       TEXT NOT NULL,
    from_bot_id   TEXT NOT NULL,
    to_bot_id     TEXT NOT NULL,
    priority      BOOLEAN NOT NULL DEFAULT TRUE,
    summary       TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'pending',
    reply_content TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_handoffs_user ON cp.plaza_handoffs (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS cp.plaza_dispatch_queue (
    id            TEXT PRIMARY KEY,
    kind          TEXT NOT NULL,
    partition_key TEXT NOT NULL,
    user_id       TEXT NOT NULL DEFAULT '',
    group_id      TEXT NOT NULL DEFAULT '',
    round_id      TEXT NOT NULL DEFAULT '',
    ask_id        TEXT NOT NULL DEFAULT '',
    target_bot_id TEXT NOT NULL DEFAULT '',
    payload_json  JSONB NOT NULL DEFAULT '{}'::jsonb,
    status        TEXT NOT NULL DEFAULT 'pending',
    attempts      INT NOT NULL DEFAULT 0,
    max_attempts  INT NOT NULL DEFAULT 5,
    next_run_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_until   TIMESTAMPTZ,
    last_error    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_dispatch_queue_claim ON cp.plaza_dispatch_queue (status, next_run_at, created_at);
CREATE INDEX IF NOT EXISTS idx_plaza_dispatch_queue_partition ON cp.plaza_dispatch_queue (partition_key, status, lease_until);
CREATE INDEX IF NOT EXISTS idx_plaza_dispatch_queue_group_round ON cp.plaza_dispatch_queue (group_id, round_id, status);
` + plazaPortalMigrationSQL + plazaMemoryMigrationSQL + plazaProcessMigrationSQL + botDelegationMigrationSQL + botDelegationA2AMigrationSQL

func (s *Server) registerPlaza(r gin.IRouter) {
	p := r.Group("/api/internal/plaza")
	{
		p.POST("/migrate-json", s.plazaMigrateJSON)

		p.GET("/kv/:ns", s.plazaListKV)
		p.PUT("/kv/:ns/:key", s.plazaPutKV)
		p.DELETE("/kv/:ns/:key", s.plazaDeleteKV)
		p.GET("/bots/:agentId/owner", s.plazaGetBotOwner)

		p.GET("/prefs/:userId", s.plazaListUserPrefs)
		p.GET("/prefs/:userId/:agentId", s.plazaGetUserPref)
		p.PUT("/prefs/:userId/:agentId", s.plazaPutUserPref)

		p.GET("/groups", s.plazaListGroups)
		p.POST("/groups", s.plazaCreateGroup)
		p.GET("/groups/:id", s.plazaGetGroup)
		p.PATCH("/groups/:id", s.plazaUpdateGroup)
		p.DELETE("/groups/:id", s.plazaDeleteGroup)
		p.POST("/groups/:id/members", s.plazaAddGroupMembers)
		p.PATCH("/groups/:id/members/:memberType/:memberId/cursor", s.plazaUpdateMemberCursor)
		p.POST("/groups/:id/messages", s.plazaPostGroupMessage)
		p.POST("/groups/:id/increment-hop", s.plazaIncrementGroupHop)
		p.POST("/groups/:id/halt", s.plazaHaltGroup)
		p.PUT("/groups/:id/rounds/:roundId/plan", s.plazaUpsertRoundPlan)
		p.GET("/groups/:id/rounds/:roundId/plan", s.plazaGetRoundPlan)
		p.POST("/groups/:id/rounds/:roundId/process", s.plazaUpsertRoundProcess)
		p.GET("/groups/:id/rounds/:roundId/process", s.plazaListRoundProcess)

		p.GET("/duo-chats", s.plazaListDuoChats)
		p.POST("/duo-chats", s.plazaCreateDuoChat)
		p.GET("/duo-chats/:id", s.plazaGetDuoChat)
		p.PATCH("/duo-chats/:id", s.plazaUpdateDuoChat)

		p.POST("/bot-messages", s.plazaCreateBotMessage)
		p.GET("/bot-messages/inbox", s.plazaBotInbox)
		p.POST("/bot-messages/mark-read", s.plazaMarkBotMessagesRead)
		p.POST("/bot-messages/:askId/reply", s.plazaReplyBotMessage)
		p.GET("/handoffs", s.plazaListHandoffs)
		p.PATCH("/handoffs/:askId", s.plazaUpdateHandoff)

		p.POST("/queue/enqueue", s.plazaQueueEnqueue)
		p.POST("/queue/claim", s.plazaQueueClaim)
		p.POST("/queue/:id/renew", s.plazaQueueRenew)
		p.POST("/queue/:id/complete", s.plazaQueueComplete)
		p.POST("/queue/:id/retry", s.plazaQueueRetry)
		p.POST("/queue/:id/dead-letter", s.plazaQueueDeadLetter)
		p.POST("/queue/cancel", s.plazaQueueCancel)
		p.GET("/queue/stats", s.plazaQueueStats)
		p.POST("/groups/:id/rounds/:roundId/claim-conclusion", s.plazaClaimRoundConclusion)

		s.registerPlazaPortal(p)
		s.registerPlazaMemory(p)
		s.registerEnterpriseAuth(p)
		s.registerTokenUsage(p)
		s.registerModelConfigRoutes(p)
		s.registerQuotaAuditRoutes(p)
		s.registerTemplatesKBRoutes(p)
		s.registerDingTalkBriefingRoutes(p)
		s.registerDWSAvatarRoutes(p)
		s.registerUserMemoryRoutes(p)
	}
}

func plazaNewID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")
}

func plazaMarshalJSON(v any, fallback string) []byte {
	if v == nil {
		return []byte(fallback)
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return []byte(fallback)
	}
	return b
}

// --- KV ---

func (s *Server) plazaListKV(c *gin.Context) {
	ns := c.Param("ns")
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT key, value_json FROM cp.plaza_kv WHERE ns = $1 ORDER BY key`, ns)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := map[string]json.RawMessage{}
	for rows.Next() {
		var k string
		var raw []byte
		if err := rows.Scan(&k, &raw); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items[k] = json.RawMessage(raw)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaPutKV(c *gin.Context) {
	ns, key := c.Param("ns"), c.Param("key")
	var body struct {
		Value json.RawMessage `json:"value"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	val := body.Value
	if len(val) == 0 {
		val = json.RawMessage("{}")
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_kv (ns, key, value_json, updated_at)
		 VALUES ($1, $2, $3::jsonb, NOW())
		 ON CONFLICT (ns, key) DO UPDATE SET value_json = EXCLUDED.value_json, updated_at = NOW()`,
		ns, key, string(val))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaDeleteKV(c *gin.Context) {
	ns, key := c.Param("ns"), c.Param("key")
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM cp.plaza_kv WHERE ns = $1 AND key = $2`, ns, key)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// --- User-Bot Prefs (isolated per user_id + agent_id) ---

type plazaUserBotPref struct {
	UserID         string          `json:"user_id"`
	AgentID        string          `json:"agent_id"`
	Rules          string          `json:"rules"`
	Subscribed     bool            `json:"subscribed"`
	Preferences    json.RawMessage `json:"preferences"`
	ScopedSessions json.RawMessage `json:"scoped_sessions"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

func (s *Server) plazaListUserPrefs(c *gin.Context) {
	userID := c.Param("userId")
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT user_id, agent_id, rules, subscribed, preferences_json, scoped_sessions_json, updated_at
		 FROM cp.plaza_user_bot_prefs WHERE user_id = $1 ORDER BY agent_id`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	out := []plazaUserBotPref{}
	for rows.Next() {
		var p plazaUserBotPref
		var prefsRaw, sessRaw []byte
		if err := rows.Scan(&p.UserID, &p.AgentID, &p.Rules, &p.Subscribed, &prefsRaw, &sessRaw, &p.UpdatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		p.Preferences = json.RawMessage(prefsRaw)
		p.ScopedSessions = json.RawMessage(sessRaw)
		out = append(out, p)
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) plazaGetUserPref(c *gin.Context) {
	userID, agentID := c.Param("userId"), c.Param("agentId")
	var p plazaUserBotPref
	var prefsRaw, sessRaw []byte
	err := s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT user_id, agent_id, rules, subscribed, preferences_json, scoped_sessions_json, updated_at
		 FROM cp.plaza_user_bot_prefs WHERE user_id = $1 AND agent_id = $2`, userID, agentID).
		Scan(&p.UserID, &p.AgentID, &p.Rules, &p.Subscribed, &prefsRaw, &sessRaw, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusOK, plazaUserBotPref{
			UserID:         userID,
			AgentID:        agentID,
			Preferences:    json.RawMessage("[]"),
			ScopedSessions: json.RawMessage("{}"),
		})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	p.Preferences = json.RawMessage(prefsRaw)
	p.ScopedSessions = json.RawMessage(sessRaw)
	c.JSON(http.StatusOK, p)
}

func (s *Server) plazaPutUserPref(c *gin.Context) {
	userID, agentID := c.Param("userId"), c.Param("agentId")
	var body struct {
		Rules          *string          `json:"rules"`
		Subscribed     *bool            `json:"subscribed"`
		Preferences    *json.RawMessage `json:"preferences"`
		ScopedSessions *json.RawMessage `json:"scoped_sessions"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	// Load existing if present so partial updates preserve other fields.
	var cur plazaUserBotPref
	var prefsRaw, sessRaw []byte
	err := s.db.Pool.QueryRow(ctx,
		`SELECT rules, subscribed, preferences_json, scoped_sessions_json
		 FROM cp.plaza_user_bot_prefs WHERE user_id = $1 AND agent_id = $2`, userID, agentID).
		Scan(&cur.Rules, &cur.Subscribed, &prefsRaw, &sessRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		prefsRaw = []byte("[]")
		sessRaw = []byte("{}")
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if body.Rules != nil {
		cur.Rules = *body.Rules
	}
	if body.Subscribed != nil {
		cur.Subscribed = *body.Subscribed
	}
	if body.Preferences != nil && len(*body.Preferences) > 0 {
		prefsRaw = *body.Preferences
	}
	if body.ScopedSessions != nil && len(*body.ScopedSessions) > 0 {
		sessRaw = *body.ScopedSessions
	}
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.plaza_user_bot_prefs (user_id, agent_id, rules, subscribed, preferences_json, scoped_sessions_json, updated_at)
		 VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, NOW())
		 ON CONFLICT (user_id, agent_id) DO UPDATE SET
		   rules = EXCLUDED.rules,
		   subscribed = EXCLUDED.subscribed,
		   preferences_json = EXCLUDED.preferences_json,
		   scoped_sessions_json = EXCLUDED.scoped_sessions_json,
		   updated_at = NOW()`,
		userID, agentID, cur.Rules, cur.Subscribed, string(prefsRaw), string(sessRaw))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, plazaUserBotPref{
		UserID:         userID,
		AgentID:        agentID,
		Rules:          cur.Rules,
		Subscribed:     cur.Subscribed,
		Preferences:    json.RawMessage(prefsRaw),
		ScopedSessions: json.RawMessage(sessRaw),
		UpdatedAt:      time.Now().UTC(),
	})
}

// --- Groups ---

type plazaGroup struct {
	ID               string    `json:"id"`
	TenantID         string    `json:"tenant_id"`
	OwnerID          string    `json:"owner_id"`
	Name             string    `json:"name"`
	AvatarURL        string    `json:"avatar_url"`
	CoordinatorBotID string    `json:"coordinator_bot_id"`
	DefaultBotID     string    `json:"default_bot_id"`
	MaxHops          int       `json:"max_hops"`
	CurrentRoundID   string    `json:"current_round_id"`
	RoundHops        int       `json:"round_hops"`
	Halted           bool      `json:"halted"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type plazaGroupMember struct {
	GroupID           string    `json:"group_id"`
	MemberType        string    `json:"member_type"`
	MemberID          string    `json:"member_id"`
	DisplayName       string    `json:"display_name"`
	LastSeenMessageID string    `json:"last_seen_message_id"`
	CreatedAt         time.Time `json:"created_at"`
}

type plazaGroupMessage struct {
	ID         string          `json:"id"`
	Seq        int64           `json:"seq"`
	GroupID    string          `json:"group_id"`
	RoundID    string          `json:"round_id"`
	SenderType string          `json:"sender_type"`
	SenderID   string          `json:"sender_id"`
	SenderName string          `json:"sender_name"`
	Content    string          `json:"content"`
	Mentions   json.RawMessage `json:"mentions"`
	CreatedAt  time.Time       `json:"created_at"`
}

func (s *Server) loadPlazaGroup(ctx context.Context, groupID string) (*plazaGroup, []plazaGroupMember, []plazaGroupMessage, error) {
	var g plazaGroup
	err := s.db.Pool.QueryRow(ctx,
		`SELECT id, tenant_id, owner_id, name, avatar_url, coordinator_bot_id, max_hops, current_round_id, round_hops, halted, created_at, updated_at
		 FROM cp.plaza_groups WHERE id = $1`, groupID).
		Scan(&g.ID, &g.TenantID, &g.OwnerID, &g.Name, &g.AvatarURL, &g.CoordinatorBotID, &g.MaxHops, &g.CurrentRoundID, &g.RoundHops, &g.Halted, &g.CreatedAt, &g.UpdatedAt)
	if err != nil {
		return nil, nil, nil, err
	}
	g.DefaultBotID = g.CoordinatorBotID

	mRows, err := s.db.Pool.Query(ctx,
		`SELECT group_id, member_type, member_id, display_name, last_seen_message_id, created_at
		 FROM cp.plaza_group_members WHERE group_id = $1 ORDER BY created_at ASC, member_type DESC, member_id ASC`, groupID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer mRows.Close()
	members := []plazaGroupMember{}
	for mRows.Next() {
		var m plazaGroupMember
		if err := mRows.Scan(&m.GroupID, &m.MemberType, &m.MemberID, &m.DisplayName, &m.LastSeenMessageID, &m.CreatedAt); err != nil {
			return nil, nil, nil, err
		}
		members = append(members, m)
	}

	msgRows, err := s.db.Pool.Query(ctx,
		`SELECT id, seq, group_id, round_id, sender_type, sender_id, sender_name, content, mentions_json, created_at
		 FROM cp.plaza_group_messages WHERE group_id = $1 ORDER BY seq ASC`, groupID)
	if err != nil {
		return nil, nil, nil, err
	}
	defer msgRows.Close()
	messages := []plazaGroupMessage{}
	for msgRows.Next() {
		var m plazaGroupMessage
		var mentionsRaw []byte
		if err := msgRows.Scan(&m.ID, &m.Seq, &m.GroupID, &m.RoundID, &m.SenderType, &m.SenderID, &m.SenderName, &m.Content, &mentionsRaw, &m.CreatedAt); err != nil {
			return nil, nil, nil, err
		}
		m.Mentions = json.RawMessage(mentionsRaw)
		messages = append(messages, m)
	}
	return &g, members, messages, nil
}

func (s *Server) plazaListGroups(c *gin.Context) {
	userID := c.Query("userId")
	ctx := c.Request.Context()
	rows, err := s.db.Pool.Query(ctx,
		`SELECT g.id, g.tenant_id, g.owner_id, g.name, g.avatar_url, g.coordinator_bot_id, g.max_hops, g.current_round_id, g.round_hops, g.halted, g.created_at, g.updated_at
		 FROM cp.plaza_groups g
		 JOIN cp.plaza_group_members m ON m.group_id = g.id AND m.member_type = 'user' AND m.member_id = $1
		 ORDER BY g.updated_at DESC`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	groups := []plazaGroup{}
	for rows.Next() {
		var g plazaGroup
		if err := rows.Scan(&g.ID, &g.TenantID, &g.OwnerID, &g.Name, &g.AvatarURL, &g.CoordinatorBotID, &g.MaxHops, &g.CurrentRoundID, &g.RoundHops, &g.Halted, &g.CreatedAt, &g.UpdatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		g.DefaultBotID = g.CoordinatorBotID
		groups = append(groups, g)
	}
	// Load all members for these groups so sidebar can render group avatars without N+1.
	allMembers := []plazaGroupMember{}
	if len(groups) > 0 {
		ids := make([]string, len(groups))
		for i, g := range groups {
			ids[i] = g.ID
		}
		mRows, err := s.db.Pool.Query(ctx,
			`SELECT group_id, member_type, member_id, display_name, last_seen_message_id, created_at
			 FROM cp.plaza_group_members WHERE group_id = ANY($1) ORDER BY created_at ASC`, ids)
		if err == nil {
			defer mRows.Close()
			for mRows.Next() {
				var m plazaGroupMember
				if err := mRows.Scan(&m.GroupID, &m.MemberType, &m.MemberID, &m.DisplayName, &m.LastSeenMessageID, &m.CreatedAt); err == nil {
					allMembers = append(allMembers, m)
				}
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"groups": groups, "members": allMembers})
}

func (s *Server) plazaCreateGroup(c *gin.Context) {
	var body struct {
		ID               string `json:"id"`
		TenantID         string `json:"tenant_id"`
		OwnerID          string `json:"owner_id"`
		OwnerName        string `json:"owner_name"`
		Name             string `json:"name"`
		AvatarURL        string `json:"avatar_url"`
		CoordinatorBotID string `json:"coordinator_bot_id"`
		MaxHops          int    `json:"max_hops"`
		Members          []struct {
			MemberType  string `json:"member_type"`
			MemberID    string `json:"member_id"`
			DisplayName string `json:"display_name"`
		} `json:"members"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(body.OwnerID) == "" || strings.TrimSpace(body.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "owner_id and name are required"})
		return
	}
	ctx := c.Request.Context()
	// Check if owner already has a group with same name (preserving legacy idempotent behavior).
	var existingID string
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT id FROM cp.plaza_groups WHERE owner_id = $1 AND name = $2 LIMIT 1`,
		body.OwnerID, body.Name).Scan(&existingID); err == nil && existingID != "" {
		g, members, messages, err := s.loadPlazaGroup(ctx, existingID)
		if err == nil {
			c.JSON(http.StatusOK, gin.H{"group": g, "members": members, "messages": messages})
			return
		}
	}

	groupID := body.ID
	if groupID == "" {
		groupID = plazaNewID()
	}
	tenantID := body.TenantID
	if tenantID == "" {
		tenantID = "tenant-default"
	}
	maxHops := body.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx,
		`INSERT INTO cp.plaza_groups (id, tenant_id, owner_id, name, avatar_url, coordinator_bot_id, max_hops, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())`,
		groupID, tenantID, body.OwnerID, body.Name, body.AvatarURL, body.CoordinatorBotID, maxHops)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	ownerName := body.OwnerName
	if ownerName == "" {
		ownerName = body.OwnerID
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO cp.plaza_group_members (group_id, member_type, member_id, display_name)
		 VALUES ($1, 'user', $2, $3) ON CONFLICT DO NOTHING`,
		groupID, body.OwnerID, ownerName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for _, m := range body.Members {
		if m.MemberID == "" {
			continue
		}
		mType := m.MemberType
		if mType == "" {
			mType = "bot"
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO cp.plaza_group_members (group_id, member_type, member_id, display_name)
			 VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			groupID, mType, m.MemberID, m.DisplayName)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	g, members, messages, err := s.loadPlazaGroup(ctx, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"group": g, "members": members, "messages": messages})
}

func (s *Server) plazaGetGroup(c *gin.Context) {
	groupID := c.Param("id")
	g, members, messages, err := s.loadPlazaGroup(c.Request.Context(), groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "group not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"group": g, "members": members, "messages": messages})
}

func (s *Server) plazaUpdateGroup(c *gin.Context) {
	groupID := c.Param("id")
	var body struct {
		Name             *string `json:"name"`
		CoordinatorBotID *string `json:"coordinator_bot_id"`
		MaxHops          *int    `json:"max_hops"`
		Halted           *bool   `json:"halted"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	g, _, _, err := s.loadPlazaGroup(ctx, groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "group not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if body.Name != nil {
		g.Name = *body.Name
	}
	if body.CoordinatorBotID != nil {
		next := strings.TrimSpace(*body.CoordinatorBotID)
		if next == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "coordinator_bot_id 不能为空"})
			return
		}
		// New coordinator must already be a bot member of this group
		var n int
		err = s.db.Pool.QueryRow(ctx,
			`SELECT COUNT(1) FROM cp.plaza_group_members WHERE group_id = $1 AND member_type = 'bot' AND member_id = $2`,
			groupID, next).Scan(&n)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if n == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "新协调 Bot 必须是该群的 Bot 成员"})
			return
		}
		g.CoordinatorBotID = next
	}
	if body.MaxHops != nil && *body.MaxHops > 0 {
		g.MaxHops = *body.MaxHops
	}
	if body.Halted != nil {
		g.Halted = *body.Halted
	}
	_, err = s.db.Pool.Exec(ctx,
		`UPDATE cp.plaza_groups SET name = $2, coordinator_bot_id = $3, max_hops = $4, halted = $5, updated_at = NOW() WHERE id = $1`,
		groupID, g.Name, g.CoordinatorBotID, g.MaxHops, g.Halted)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	g, members, messages, err := s.loadPlazaGroup(ctx, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"group": g, "members": members, "messages": messages})
}

func (s *Server) plazaDeleteGroup(c *gin.Context) {
	groupID := c.Param("id")
	userID := c.Query("userId")
	ctx := c.Request.Context()
	var ownerID string
	err := s.db.Pool.QueryRow(ctx, `SELECT owner_id FROM cp.plaza_groups WHERE id = $1`, groupID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "group not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if userID != "" && ownerID != userID {
		_, err = s.db.Pool.Exec(ctx,
			`DELETE FROM cp.plaza_group_members WHERE group_id = $1 AND member_type = 'user' AND member_id = $2`,
			groupID, userID)
	} else {
		_, err = s.db.Pool.Exec(ctx, `DELETE FROM cp.plaza_groups WHERE id = $1`, groupID)
		_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.plaza_dispatch_queue SET status = 'canceled', updated_at = NOW() WHERE group_id = $1 AND status = 'pending'`, groupID)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaAddGroupMembers(c *gin.Context) {
	groupID := c.Param("id")
	var body struct {
		Members []struct {
			MemberType  string `json:"member_type"`
			MemberID    string `json:"member_id"`
			DisplayName string `json:"display_name"`
		} `json:"members"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	for _, m := range body.Members {
		if m.MemberID == "" {
			continue
		}
		mType := m.MemberType
		if mType == "" {
			mType = "bot"
		}
		_, err := s.db.Pool.Exec(ctx,
			`INSERT INTO cp.plaza_group_members (group_id, member_type, member_id, display_name)
			 VALUES ($1, $2, $3, $4)
			 ON CONFLICT (group_id, member_type, member_id) DO UPDATE SET display_name = EXCLUDED.display_name`,
			groupID, mType, m.MemberID, m.DisplayName)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	g, members, messages, err := s.loadPlazaGroup(ctx, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"group": g, "members": members, "messages": messages})
}

func (s *Server) plazaUpdateMemberCursor(c *gin.Context) {
	groupID := c.Param("id")
	memberType := c.Param("memberType")
	memberID := c.Param("memberId")
	var body struct {
		LastSeenMessageID string `json:"last_seen_message_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_group_members SET last_seen_message_id = $4 WHERE group_id = $1 AND member_type = $2 AND member_id = $3`,
		groupID, memberType, memberID, body.LastSeenMessageID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPostGroupMessage(c *gin.Context) {
	groupID := c.Param("id")
	var body struct {
		ID         string   `json:"id"`
		RoundID    string   `json:"round_id"`
		StartRound bool     `json:"start_round"`
		SenderType string   `json:"sender_type"`
		SenderID   string   `json:"sender_id"`
		SenderName string   `json:"sender_name"`
		Content    string   `json:"content"`
		Mentions   []string `json:"mentions"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	msgID := body.ID
	if msgID == "" {
		msgID = plazaNewID()
	}
	roundID := body.RoundID
	if body.StartRound && roundID == "" {
		roundID = "rnd_" + plazaNewID()[:12]
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var canceledCount int64
	if body.StartRound {
		tag, err := tx.Exec(ctx,
			`UPDATE cp.plaza_dispatch_queue
			 SET status = 'canceled', last_error = 'superseded_by_new_user_round', updated_at = NOW()
			 WHERE group_id = $1 AND status = 'pending'`, groupID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		canceledCount = tag.RowsAffected()
		_, err = tx.Exec(ctx,
			`UPDATE cp.plaza_groups
			 SET current_round_id = $2, round_hops = 0, halted = FALSE, updated_at = NOW()
			 WHERE id = $1`, groupID, roundID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	} else {
		if roundID == "" {
			_ = tx.QueryRow(ctx, `SELECT current_round_id FROM cp.plaza_groups WHERE id = $1`, groupID).Scan(&roundID)
		}
		_, _ = tx.Exec(ctx, `UPDATE cp.plaza_groups SET updated_at = NOW() WHERE id = $1`, groupID)
	}

	var msg plazaGroupMessage
	var mentionsRaw []byte
	err = tx.QueryRow(ctx,
		`INSERT INTO cp.plaza_group_messages (id, group_id, round_id, sender_type, sender_id, sender_name, content, mentions_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
		 RETURNING id, seq, group_id, round_id, sender_type, sender_id, sender_name, content, mentions_json, created_at`,
		msgID, groupID, roundID, body.SenderType, body.SenderID, body.SenderName, body.Content, string(plazaMarshalJSON(body.Mentions, "[]"))).
		Scan(&msg.ID, &msg.Seq, &msg.GroupID, &msg.RoundID, &msg.SenderType, &msg.SenderID, &msg.SenderName, &msg.Content, &mentionsRaw, &msg.CreatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	msg.Mentions = json.RawMessage(mentionsRaw)
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": msg, "round_id": roundID, "canceled_pending": canceledCount})
}

func (s *Server) plazaIncrementGroupHop(c *gin.Context) {
	groupID := c.Param("id")
	var body struct {
		RoundID string `json:"round_id"`
	}
	_ = c.ShouldBindJSON(&body)
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var currentRound string
	var roundHops, maxHops int
	var halted bool
	err = tx.QueryRow(ctx,
		`SELECT current_round_id, round_hops, max_hops, halted FROM cp.plaza_groups WHERE id = $1 FOR UPDATE`,
		groupID).Scan(&currentRound, &roundHops, &maxHops, &halted)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "group not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if halted {
		c.JSON(http.StatusOK, gin.H{"allowed": false, "reason": "halted", "round_hops": roundHops, "max_hops": maxHops})
		return
	}
	if body.RoundID != "" && currentRound != "" && body.RoundID != currentRound {
		c.JSON(http.StatusOK, gin.H{"allowed": false, "reason": "stale_round", "round_hops": roundHops, "max_hops": maxHops})
		return
	}
	if roundHops >= maxHops {
		// Hard fuse reached: persist halted = TRUE so the stopped state survives reloads.
		if _, err = tx.Exec(ctx, `UPDATE cp.plaza_groups SET halted = TRUE, updated_at = NOW() WHERE id = $1`, groupID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if err := tx.Commit(ctx); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"allowed": false, "reason": "max_hops_exceeded", "round_hops": roundHops, "max_hops": maxHops, "halted": true})
		return
	}
	roundHops++
	_, err = tx.Exec(ctx, `UPDATE cp.plaza_groups SET round_hops = $2, updated_at = NOW() WHERE id = $1`, groupID, roundHops)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"allowed": true, "round_hops": roundHops, "max_hops": maxHops})
}

func (s *Server) plazaHaltGroup(c *gin.Context) {
	groupID := c.Param("id")
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `UPDATE cp.plaza_groups SET halted = TRUE, updated_at = NOW() WHERE id = $1`, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	tag, err := tx.Exec(ctx,
		`UPDATE cp.plaza_dispatch_queue SET status = 'canceled', last_error = 'group_halted_by_user', updated_at = NOW()
		 WHERE group_id = $1 AND status = 'pending'`, groupID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "canceled_pending": tag.RowsAffected()})
}

// --- Duo Chats ---

type plazaDuoChat struct {
	ID        string          `json:"id"`
	UserID    string          `json:"user_id"`
	BotAID    string          `json:"bot_a_id"`
	BotBID    string          `json:"bot_b_id"`
	Topic     string          `json:"topic"`
	Status    string          `json:"status"`
	Messages  json.RawMessage `json:"messages"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func (s *Server) plazaListDuoChats(c *gin.Context) {
	userID := c.Query("userId")
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, user_id, bot_a_id, bot_b_id, topic, status, messages_json, created_at, updated_at
		 FROM cp.plaza_duo_chats WHERE user_id = $1 ORDER BY created_at DESC`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []plazaDuoChat{}
	for rows.Next() {
		var d plazaDuoChat
		var msgs []byte
		if err := rows.Scan(&d.ID, &d.UserID, &d.BotAID, &d.BotBID, &d.Topic, &d.Status, &msgs, &d.CreatedAt, &d.UpdatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		d.Messages = json.RawMessage(msgs)
		items = append(items, d)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaCreateDuoChat(c *gin.Context) {
	var body struct {
		ID       string          `json:"id"`
		UserID   string          `json:"user_id"`
		BotAID   string          `json:"bot_a_id"`
		BotBID   string          `json:"bot_b_id"`
		Topic    string          `json:"topic"`
		Status   string          `json:"status"`
		Messages json.RawMessage `json:"messages"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.ID == "" {
		body.ID = plazaNewID()
	}
	if body.Status == "" {
		body.Status = "running"
	}
	if len(body.Messages) == 0 {
		body.Messages = json.RawMessage("[]")
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_duo_chats (id, user_id, bot_a_id, bot_b_id, topic, status, messages_json)
		 VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)`,
		body.ID, body.UserID, body.BotAID, body.BotBID, body.Topic, body.Status, string(body.Messages))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": body.ID, "status": body.Status})
}

func (s *Server) plazaGetDuoChat(c *gin.Context) {
	var d plazaDuoChat
	var msgs []byte
	err := s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT id, user_id, bot_a_id, bot_b_id, topic, status, messages_json, created_at, updated_at
		 FROM cp.plaza_duo_chats WHERE id = $1`, c.Param("id")).
		Scan(&d.ID, &d.UserID, &d.BotAID, &d.BotBID, &d.Topic, &d.Status, &msgs, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "duo chat not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	d.Messages = json.RawMessage(msgs)
	c.JSON(http.StatusOK, d)
}

func (s *Server) plazaUpdateDuoChat(c *gin.Context) {
	var body struct {
		Status   *string          `json:"status"`
		Messages *json.RawMessage `json:"messages"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	var status string
	var msgs []byte
	err := s.db.Pool.QueryRow(ctx, `SELECT status, messages_json FROM cp.plaza_duo_chats WHERE id = $1`, c.Param("id")).Scan(&status, &msgs)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "duo chat not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if body.Status != nil {
		status = *body.Status
	}
	if body.Messages != nil && len(*body.Messages) > 0 {
		msgs = *body.Messages
	}
	_, err = s.db.Pool.Exec(ctx,
		`UPDATE cp.plaza_duo_chats SET status = $2, messages_json = $3::jsonb, updated_at = NOW() WHERE id = $1`,
		c.Param("id"), status, string(msgs))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// --- Bot Messages & Handoffs ---

type plazaBotMessage struct {
	ID         string     `json:"id"`
	AskID      string     `json:"ask_id"`
	UserID     string     `json:"user_id"`
	FromBotID  string     `json:"from_bot_id"`
	ToBotID    string     `json:"to_bot_id"`
	Priority   bool       `json:"priority"`
	ReplyingTo string     `json:"replying_to"`
	Content    string     `json:"content"`
	Status     string     `json:"status"`
	HopCount   int        `json:"hop_count"`
	ReadAt     *time.Time `json:"read_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	RepliedAt  *time.Time `json:"replied_at,omitempty"`
}

type plazaHandoff struct {
	ID           string    `json:"id"`
	AskID        string    `json:"ask_id"`
	UserID       string    `json:"user_id"`
	FromBotID    string    `json:"from_bot_id"`
	ToBotID      string    `json:"to_bot_id"`
	Priority     bool      `json:"priority"`
	Summary      string    `json:"summary"`
	Task         string    `json:"task"`
	Status       string    `json:"status"`
	ReplyContent string    `json:"reply_content"`
	Reply        string    `json:"reply"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func (s *Server) plazaCreateBotMessage(c *gin.Context) {
	var body struct {
		AskID      string `json:"ask_id"`
		UserID     string `json:"user_id"`
		FromBotID  string `json:"from_bot_id"`
		ToBotID    string `json:"to_bot_id"`
		Priority   *bool  `json:"priority"`
		ReplyingTo string `json:"replying_to"`
		Content    string `json:"content"`
		HopCount   int    `json:"hop_count"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.UserID == "" || body.FromBotID == "" || body.ToBotID == "" || strings.TrimSpace(body.Content) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "user_id, from_bot_id, to_bot_id, content required"})
		return
	}
	priority := true
	if body.Priority != nil {
		priority = *body.Priority
	}
	askID := body.AskID
	if askID == "" {
		askID = "ask_" + plazaNewID()[:12]
	}
	status := "pending"
	if !priority {
		status = "silent_unread"
	}
	summary := body.Content
	if len([]rune(summary)) > 240 {
		summary = string([]rune(summary)[:240]) + "…"
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx,
		`INSERT INTO cp.plaza_bot_messages (id, user_id, from_bot_id, to_bot_id, priority, replying_to, content, status, hop_count)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		askID, body.UserID, body.FromBotID, body.ToBotID, priority, body.ReplyingTo, body.Content, status, body.HopCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	handoffID := plazaNewID()
	if body.ReplyingTo != "" {
		// Mark original ask as replied and update original handoff.
		_, _ = tx.Exec(ctx,
			`UPDATE cp.plaza_bot_messages SET status = 'replied', replied_at = NOW() WHERE id = $1 AND user_id = $2`,
			body.ReplyingTo, body.UserID)
		_, _ = tx.Exec(ctx,
			`UPDATE cp.plaza_handoffs SET status = 'replied', reply_content = $3, updated_at = NOW() WHERE ask_id = $1 AND user_id = $2`,
			body.ReplyingTo, body.UserID, body.Content)
	} else {
		_, err = tx.Exec(ctx,
			`INSERT INTO cp.plaza_handoffs (id, ask_id, user_id, from_bot_id, to_bot_id, priority, summary, status)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 ON CONFLICT (ask_id) DO UPDATE SET status = EXCLUDED.status, updated_at = NOW()`,
			handoffID, askID, body.UserID, body.FromBotID, body.ToBotID, priority, summary, status)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ask_id": askID, "handoff_id": handoffID, "status": status, "priority": priority})
}

func (s *Server) plazaBotInbox(c *gin.Context) {
	userID := c.Query("userId")
	toBotID := c.Query("toBotId")
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, user_id, from_bot_id, to_bot_id, priority, replying_to, content, status, hop_count, read_at, created_at, replied_at
		 FROM cp.plaza_bot_messages
		 WHERE user_id = $1 AND to_bot_id = $2 AND read_at IS NULL AND status IN ('pending', 'silent_unread', 'delivered')
		 ORDER BY created_at ASC LIMIT $3`,
		userID, toBotID, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []plazaBotMessage{}
	for rows.Next() {
		var m plazaBotMessage
		if err := rows.Scan(&m.ID, &m.UserID, &m.FromBotID, &m.ToBotID, &m.Priority, &m.ReplyingTo, &m.Content, &m.Status, &m.HopCount, &m.ReadAt, &m.CreatedAt, &m.RepliedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		m.AskID = m.ID
		items = append(items, m)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaMarkBotMessagesRead(c *gin.Context) {
	var body struct {
		UserID string   `json:"user_id"`
		IDs    []string `json:"ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(body.IDs) == 0 {
		c.JSON(http.StatusOK, gin.H{"updated": 0})
		return
	}
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_bot_messages SET read_at = NOW(), status = CASE WHEN status = 'silent_unread' THEN 'read' ELSE status END
		 WHERE user_id = $1 AND id = ANY($2) AND read_at IS NULL`,
		body.UserID, body.IDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// Silent (priority=false) messages consumed by the target bot: move the matching
	// handoff out of silent_unread so the sender no longer sees "已静默留存".
	htag, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_handoffs SET status = 'read', updated_at = NOW()
		 WHERE user_id = $1 AND ask_id = ANY($2) AND status = 'silent_unread'`,
		body.UserID, body.IDs)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"updated": tag.RowsAffected(), "handoffs_read": htag.RowsAffected()})
}

func (s *Server) plazaReplyBotMessage(c *gin.Context) {
	askID := c.Param("askId")
	var body struct {
		UserID string `json:"user_id"`
		Reply  string `json:"reply"`
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	status := body.Status
	if status == "" {
		status = "replied"
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx,
		`UPDATE cp.plaza_bot_messages SET status = $3, read_at = COALESCE(read_at, NOW()), replied_at = NOW()
		 WHERE id = $1 AND ($2 = '' OR user_id = $2)`, askID, body.UserID, status)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	_, err = tx.Exec(ctx,
		`UPDATE cp.plaza_handoffs SET status = $3, reply_content = $4, updated_at = NOW()
		 WHERE ask_id = $1 AND ($2 = '' OR user_id = $2)`, askID, body.UserID, status, body.Reply)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaListHandoffs(c *gin.Context) {
	userID := c.Query("userId")
	agentID := c.Query("agentId")
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, ask_id, user_id, from_bot_id, to_bot_id, priority, summary, status, reply_content, created_at, updated_at
		 FROM cp.plaza_handoffs
		 WHERE user_id = $1 AND ($2 = '' OR from_bot_id = $2 OR to_bot_id = $2)
		 ORDER BY created_at DESC LIMIT 50`, userID, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []plazaHandoff{}
	for rows.Next() {
		var h plazaHandoff
		if err := rows.Scan(&h.ID, &h.AskID, &h.UserID, &h.FromBotID, &h.ToBotID, &h.Priority, &h.Summary, &h.Status, &h.ReplyContent, &h.CreatedAt, &h.UpdatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		h.Task = h.Summary
		h.Reply = h.ReplyContent
		items = append(items, h)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaUpdateHandoff(c *gin.Context) {
	askID := c.Param("askId")
	var body struct {
		Status       string `json:"status"`
		ReplyContent string `json:"reply_content"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_handoffs
		 SET status = CASE WHEN $2 <> '' THEN $2 ELSE status END,
		     reply_content = CASE WHEN $3 <> '' THEN $3 ELSE reply_content END,
		     updated_at = NOW()
		 WHERE ask_id = $1`, askID, body.Status, body.ReplyContent)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// --- Dispatch Queue (PostgreSQL FOR UPDATE SKIP LOCKED + Partition Serialization) ---

type plazaQueueItem struct {
	ID             string          `json:"id"`
	Kind           string          `json:"kind"`
	PartitionKey   string          `json:"partition_key"`
	UserID         string          `json:"user_id"`
	GroupID        string          `json:"group_id"`
	RoundID        string          `json:"round_id"`
	AskID          string          `json:"ask_id"`
	TargetBotID    string          `json:"target_bot_id"`
	Payload        json.RawMessage `json:"payload"`
	Status         string          `json:"status"`
	Attempts       int             `json:"attempts"`
	MaxAttempts    int             `json:"max_attempts"`
	NextRunAt      time.Time       `json:"next_run_at"`
	LeaseUntil     *time.Time      `json:"lease_until,omitempty"`
	ExecutionToken string          `json:"execution_token"`
	LastError      string          `json:"last_error"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

func (s *Server) plazaQueueEnqueue(c *gin.Context) {
	var body struct {
		ID           string          `json:"id"`
		Kind         string          `json:"kind"`
		PartitionKey string          `json:"partition_key"`
		UserID       string          `json:"user_id"`
		GroupID      string          `json:"group_id"`
		RoundID      string          `json:"round_id"`
		AskID        string          `json:"ask_id"`
		TargetBotID  string          `json:"target_bot_id"`
		Payload      json.RawMessage `json:"payload"`
		MaxAttempts  int             `json:"max_attempts"`
		DelayMs      int             `json:"delay_ms"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if body.Kind == "" || body.PartitionKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind and partition_key required"})
		return
	}
	if body.ID == "" {
		body.ID = "q_" + plazaNewID()[:16]
	}
	if body.MaxAttempts <= 0 {
		body.MaxAttempts = 5
	}
	if len(body.Payload) == 0 {
		body.Payload = json.RawMessage("{}")
	}
	nextRun := time.Now().UTC().Add(time.Duration(body.DelayMs) * time.Millisecond)
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_dispatch_queue
		 (id, kind, partition_key, user_id, group_id, round_id, ask_id, target_bot_id, payload_json, status, attempts, max_attempts, next_run_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, 'pending', 0, $10, $11)`,
		body.ID, body.Kind, body.PartitionKey, body.UserID, body.GroupID, body.RoundID, body.AskID, body.TargetBotID, string(body.Payload), body.MaxAttempts, nextRun)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": body.ID, "status": "pending"})
}

func (s *Server) plazaQueueClaim(c *gin.Context) {
	var body struct {
		LeaseMs int `json:"lease_ms"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.LeaseMs <= 0 {
		body.LeaseMs = 60000
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var item plazaQueueItem
	var payloadRaw []byte

	// Partition serialization under READ COMMITTED:
	// FOR UPDATE SKIP LOCKED only locks the candidate row, so two concurrent claimers could
	// each lock a different pending row of the same partition and neither would see the
	// other's uncommitted 'running' state. To prevent that, each claimer first takes a
	// transaction-scoped advisory lock keyed by the partition (try-lock, never waits, so no
	// cross-partition deadlocks and unrelated partitions are never blocked), and only then
	// re-checks that the partition has no active running lease before claiming.
	rows, err := tx.Query(ctx,
		`SELECT q.id, q.partition_key
		 FROM cp.plaza_dispatch_queue q
		 WHERE (
			(q.status = 'pending' AND q.next_run_at <= NOW())
			OR (q.status = 'running' AND q.lease_until IS NOT NULL AND q.lease_until <= NOW())
		 )
		 AND NOT EXISTS (
			SELECT 1 FROM cp.plaza_dispatch_queue r
			WHERE r.partition_key = q.partition_key
			  AND r.status = 'running'
			  AND r.lease_until > NOW()
			  AND r.id <> q.id
		 )
		 ORDER BY q.next_run_at ASC, q.created_at ASC
		 LIMIT 64`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	type plazaClaimCandidate struct{ id, partition string }
	var candidates []plazaClaimCandidate
	for rows.Next() {
		var cd plazaClaimCandidate
		if err := rows.Scan(&cd.id, &cd.partition); err != nil {
			rows.Close()
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		candidates = append(candidates, cd)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	claimed := false
	triedPartitions := map[string]bool{}
	for _, cd := range candidates {
		if triedPartitions[cd.partition] {
			continue
		}
		triedPartitions[cd.partition] = true

		// Step 1: try the partition advisory lock (released automatically at tx end).
		var locked bool
		if err := tx.QueryRow(ctx,
			`SELECT pg_try_advisory_xact_lock(hashtextextended('cp.plaza_dispatch_queue:' || $1, 0))`,
			cd.partition).Scan(&locked); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !locked {
			// Another claimer is currently claiming within this partition; skip it.
			continue
		}

		// Step 2: re-check (fresh snapshot per statement) and claim one due row of this partition.
		err = tx.QueryRow(ctx,
			`WITH candidate AS (
				SELECT q.id
				FROM cp.plaza_dispatch_queue q
				WHERE q.partition_key = $2
				AND (
					(q.status = 'pending' AND q.next_run_at <= NOW())
					OR (q.status = 'running' AND q.lease_until IS NOT NULL AND q.lease_until <= NOW())
				)
				AND NOT EXISTS (
					SELECT 1 FROM cp.plaza_dispatch_queue r
					WHERE r.partition_key = q.partition_key
					  AND r.status = 'running'
					  AND r.lease_until > NOW()
					  AND r.id <> q.id
				)
				ORDER BY q.next_run_at ASC, q.created_at ASC
				FOR UPDATE OF q SKIP LOCKED
				LIMIT 1
			)
			UPDATE cp.plaza_dispatch_queue q
			SET status = 'running',
			    attempts = q.attempts + 1,
			    lease_until = NOW() + ($1::bigint * INTERVAL '1 millisecond'),
			    execution_token = md5(random()::text || clock_timestamp()::text || q.id),
			    updated_at = NOW()
			FROM candidate
			WHERE q.id = candidate.id
			RETURNING q.id, q.kind, q.partition_key, q.user_id, q.group_id, q.round_id, q.ask_id, q.target_bot_id,
			          q.payload_json, q.status, q.attempts, q.max_attempts, q.next_run_at, q.lease_until, COALESCE(q.execution_token, ''), q.last_error, q.created_at, q.updated_at`,
			body.LeaseMs, cd.partition).
			Scan(&item.ID, &item.Kind, &item.PartitionKey, &item.UserID, &item.GroupID, &item.RoundID, &item.AskID, &item.TargetBotID,
				&payloadRaw, &item.Status, &item.Attempts, &item.MaxAttempts, &item.NextRunAt, &item.LeaseUntil, &item.ExecutionToken, &item.LastError, &item.CreatedAt, &item.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		claimed = true
		break
	}
	if !claimed {
		c.JSON(http.StatusOK, gin.H{"item": nil})
		return
	}
	item.Payload = json.RawMessage(payloadRaw)
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"item": item})
}

func (s *Server) plazaQueueRenew(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		LeaseMs        int    `json:"lease_ms"`
		ExecutionToken string `json:"execution_token"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.LeaseMs <= 0 {
		body.LeaseMs = 180000
	}
	ctx := c.Request.Context()
	tag, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.plaza_dispatch_queue
		SET lease_until = NOW() + ($2::bigint * INTERVAL '1 millisecond'), updated_at = NOW()
		WHERE id = $1
		  AND status = 'running'
		  AND ($3 = '' OR execution_token = $3)
	`, id, body.LeaseMs, body.ExecutionToken)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": false, "stale": true})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaQueueComplete(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		ExecutionToken string `json:"execution_token"`
	}
	_ = c.ShouldBindJSON(&body)
	ctx := c.Request.Context()
	tag, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.plaza_dispatch_queue
		SET status = 'done', lease_until = NULL, updated_at = NOW()
		WHERE id = $1
		  AND status = 'running'
		  AND ($2 = '' OR execution_token = $2)
	`, id, body.ExecutionToken)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusOK, gin.H{"ok": false, "stale": true, "ignored": true})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaQueueRetry(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		DelayMs        int    `json:"delay_ms"`
		Error          string `json:"error"`
		ExecutionToken string `json:"execution_token"`
		Busy           bool   `json:"busy"`
	}
	_ = c.ShouldBindJSON(&body)
	if body.DelayMs < 0 {
		body.DelayMs = 500
	}
	ctx := c.Request.Context()
	var attempts, maxAttempts int
	err := s.db.Pool.QueryRow(ctx,
		`SELECT attempts, max_attempts FROM cp.plaza_dispatch_queue WHERE id = $1`, id).
		Scan(&attempts, &maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "queue item not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if attempts >= maxAttempts && !body.Busy {
		_, err = s.db.Pool.Exec(ctx,
			`UPDATE cp.plaza_dispatch_queue SET status = 'dead_letter', lease_until = NULL, last_error = $2, updated_at = NOW() WHERE id = $1`,
			id, body.Error)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "dead_letter", "attempts": attempts, "max_attempts": maxAttempts})
		return
	}
	// Busy: keep retrying and ease the attempt counter so lease races do not dead-letter.
	if body.Busy && attempts >= maxAttempts {
		_, _ = s.db.Pool.Exec(ctx,
			`UPDATE cp.plaza_dispatch_queue SET attempts = GREATEST(attempts - 1, 1), updated_at = NOW() WHERE id = $1`, id)
	}
	nextRun := time.Now().UTC().Add(time.Duration(body.DelayMs) * time.Millisecond)
	tag, err := s.db.Pool.Exec(ctx,
		`UPDATE cp.plaza_dispatch_queue SET status = 'pending', lease_until = NULL, next_run_at = $2, last_error = $3, updated_at = NOW() WHERE id = $1 AND ($4 = '' OR execution_token = $4 OR status <> 'running')`,
		id, nextRun, body.Error, body.ExecutionToken)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusOK, gin.H{"status": "stale", "ignored": true, "attempts": attempts, "max_attempts": maxAttempts})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "pending", "attempts": attempts, "max_attempts": maxAttempts, "next_run_at": nextRun, "busy": body.Busy})
}

func (s *Server) plazaQueueDeadLetter(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Error string `json:"error"`
	}
	_ = c.ShouldBindJSON(&body)
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_dispatch_queue SET status = 'dead_letter', lease_until = NULL, last_error = $2, updated_at = NOW() WHERE id = $1`,
		id, body.Error)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "dead_letter"})
}

func (s *Server) plazaQueueCancel(c *gin.Context) {
	var body struct {
		GroupID        string `json:"group_id"`
		ExcludeRoundID string `json:"exclude_round_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.plaza_dispatch_queue
		 SET status = 'canceled', updated_at = NOW()
		 WHERE group_id = $1 AND status = 'pending' AND ($2 = '' OR round_id <> $2)`,
		body.GroupID, body.ExcludeRoundID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"canceled": tag.RowsAffected()})
}

func (s *Server) plazaQueueStats(c *gin.Context) {
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT status, COUNT(*) FROM cp.plaza_dispatch_queue GROUP BY status`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var st string
		var cnt int64
		if err := rows.Scan(&st, &cnt); err == nil {
			counts[st] = cnt
		}
	}
	c.JSON(http.StatusOK, gin.H{"counts": counts})
}

// --- Idempotent migration from legacy plaza.json ---

func (s *Server) plazaMigrateJSON(c *gin.Context) {
	var raw map[string]json.RawMessage
	if err := c.ShouldBindJSON(&raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var already int
	_ = tx.QueryRow(ctx, `SELECT 1 FROM cp.plaza_kv WHERE ns = 'migration' AND key = 'plaza_json'`).Scan(&already)
	if already == 1 {
		c.JSON(http.StatusOK, gin.H{"already_migrated": true})
		return
	}

	imported := map[string]int{}
	// 1. Groups
	if b, ok := raw["groups"]; ok {
		var groups []struct {
			ID           string `json:"id"`
			TenantID     string `json:"tenant_id"`
			OwnerID      string `json:"owner_id"`
			Name         string `json:"name"`
			AvatarURL    string `json:"avatar_url"`
			DefaultBotID string `json:"default_bot_id"`
		}
		if json.Unmarshal(b, &groups) == nil {
			for _, g := range groups {
				if g.ID == "" {
					continue
				}
				if g.TenantID == "" {
					g.TenantID = "tenant-default"
				}
				_, err = tx.Exec(ctx,
					`INSERT INTO cp.plaza_groups (id, tenant_id, owner_id, name, avatar_url, coordinator_bot_id)
					 VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`,
					g.ID, g.TenantID, g.OwnerID, g.Name, g.AvatarURL, g.DefaultBotID)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("migrate group: %v", err)})
					return
				}
				imported["groups"]++
			}
		}
	}
	// 2. Group members
	if b, ok := raw["groupMembers"]; ok {
		var members []struct {
			GroupID     string `json:"group_id"`
			MemberType  string `json:"member_type"`
			MemberID    string `json:"member_id"`
			DisplayName string `json:"display_name"`
		}
		if json.Unmarshal(b, &members) == nil {
			for _, m := range members {
				if m.GroupID == "" || m.MemberID == "" {
					continue
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_group_members (group_id, member_type, member_id, display_name)
					 VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
					m.GroupID, m.MemberType, m.MemberID, m.DisplayName)
				imported["groupMembers"]++
			}
		}
	}
	// 3. Group messages
	if b, ok := raw["groupMessages"]; ok {
		var msgs []struct {
			ID         string `json:"id"`
			GroupID    string `json:"group_id"`
			SenderType string `json:"sender_type"`
			SenderID   string `json:"sender_id"`
			SenderName string `json:"sender_name"`
			Content    string `json:"content"`
		}
		if json.Unmarshal(b, &msgs) == nil {
			for _, m := range msgs {
				if m.ID == "" || m.GroupID == "" {
					continue
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_group_messages (id, group_id, sender_type, sender_id, sender_name, content)
					 VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`,
					m.ID, m.GroupID, m.SenderType, m.SenderID, m.SenderName, m.Content)
				imported["groupMessages"]++
			}
		}
	}
	// 4. Preferences & subscriptions -> cp.plaza_user_bot_prefs
	if b, ok := raw["subscriptions"]; ok {
		var subs []struct {
			UserID  string `json:"user_id"`
			AgentID string `json:"agent_id"`
		}
		if json.Unmarshal(b, &subs) == nil {
			for _, sub := range subs {
				if sub.UserID == "" || sub.AgentID == "" {
					continue
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_user_bot_prefs (user_id, agent_id, subscribed)
					 VALUES ($1, $2, TRUE)
					 ON CONFLICT (user_id, agent_id) DO UPDATE SET subscribed = TRUE`,
					sub.UserID, sub.AgentID)
				imported["subscriptions"]++
			}
		}
	}
	if b, ok := raw["preferences"]; ok {
		var prefs []struct {
			UserID  string `json:"user_id"`
			AgentID string `json:"agent_id"`
			Content string `json:"content"`
		}
		if json.Unmarshal(b, &prefs) == nil {
			grouped := map[string][]string{}
			for _, p := range prefs {
				k := p.UserID + "\x00" + p.AgentID
				grouped[k] = append(grouped[k], p.Content)
			}
			for k, list := range grouped {
				parts := strings.SplitN(k, "\x00", 2)
				if parts[0] == "" || parts[1] == "" {
					continue
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_user_bot_prefs (user_id, agent_id, preferences_json)
					 VALUES ($1, $2, $3::jsonb)
					 ON CONFLICT (user_id, agent_id) DO UPDATE SET preferences_json = EXCLUDED.preferences_json`,
					parts[0], parts[1], string(plazaMarshalJSON(list, "[]")))
				imported["preferences"] += len(list)
			}
		}
	}
	// 5. Duo chats (legacy threads + threadMessages)
	if b, ok := raw["threads"]; ok {
		var threads []struct {
			ID     string `json:"id"`
			UserID string `json:"user_id"`
			BotAID string `json:"bot_a_id"`
			BotBID string `json:"bot_b_id"`
			Topic  string `json:"topic"`
			Status string `json:"status"`
		}
		var tMsgs []map[string]any
		if mb, mok := raw["threadMessages"]; mok {
			_ = json.Unmarshal(mb, &tMsgs)
		}
		if json.Unmarshal(b, &threads) == nil {
			for _, t := range threads {
				var ownMsgs []map[string]any
				for _, m := range tMsgs {
					if m["thread_id"] == t.ID {
						ownMsgs = append(ownMsgs, m)
					}
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_duo_chats (id, user_id, bot_a_id, bot_b_id, topic, status, messages_json)
					 VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb) ON CONFLICT (id) DO NOTHING`,
					t.ID, t.UserID, t.BotAID, t.BotBID, t.Topic, t.Status, string(plazaMarshalJSON(ownMsgs, "[]")))
				imported["duoChats"]++
			}
		}
	}
	// 6. Handoffs
	if b, ok := raw["handoffs"]; ok {
		var handoffs []struct {
			ID           string `json:"id"`
			AskID        string `json:"ask_id"`
			UserID       string `json:"user_id"`
			FromBotID    string `json:"from_bot_id"`
			ToBotID      string `json:"to_bot_id"`
			Task         string `json:"task"`
			Summary      string `json:"summary"`
			Status       string `json:"status"`
			Reply        string `json:"reply"`
			ReplyContent string `json:"reply_content"`
		}
		if json.Unmarshal(b, &handoffs) == nil {
			for _, h := range handoffs {
				if h.ID == "" {
					h.ID = plazaNewID()
				}
				if h.AskID == "" {
					h.AskID = h.ID
				}
				sum := h.Summary
				if sum == "" {
					sum = h.Task
				}
				// Legacy plaza.json stored the reply either as "reply" or as "reply_content"
				// (the DB column / API field name). Keep whichever is non-empty.
				reply := h.Reply
				if reply == "" {
					reply = h.ReplyContent
				}
				st := h.Status
				if st == "" {
					if reply != "" {
						st = "replied"
					} else {
						st = "pending"
					}
				}
				_, _ = tx.Exec(ctx,
					`INSERT INTO cp.plaza_handoffs (id, ask_id, user_id, from_bot_id, to_bot_id, summary, status, reply_content)
					 VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (ask_id) DO NOTHING`,
					h.ID, h.AskID, h.UserID, h.FromBotID, h.ToBotID, sum, st, reply)
				imported["handoffs"]++
			}
		}
	}
	// 7. Store remaining legacy collections into cp.plaza_kv for lossless compatibility.
	for _, key := range []string{"users", "listings", "reviews", "ratings", "profiles", "folders", "folderItems", "inbox", "sidebar", "sessions", "schedules", "ssoAccounts", "templates"} {
		if val, ok := raw[key]; ok && len(val) > 0 {
			_, _ = tx.Exec(ctx,
				`INSERT INTO cp.plaza_kv (ns, key, value_json, updated_at)
				 VALUES ('legacy', $1, $2::jsonb, NOW())
				 ON CONFLICT (ns, key) DO UPDATE SET value_json = EXCLUDED.value_json, updated_at = NOW()`,
				key, string(val))
		}
	}
	// 8. Mark migrated
	_, err = tx.Exec(ctx,
		`INSERT INTO cp.plaza_kv (ns, key, value_json, updated_at)
		 VALUES ('migration', 'plaza_json', $1::jsonb, NOW())`,
		string(plazaMarshalJSON(map[string]any{"migrated_at": time.Now().UTC().Format(time.RFC3339), "imported": imported}, "{}")))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"already_migrated": false, "imported": imported})
}
