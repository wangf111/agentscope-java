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
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const userMemoryMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.user_memory_profiles (
    user_id            TEXT PRIMARY KEY,
    global_enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    auto_memory_mode   TEXT NOT NULL DEFAULT 'auto' CHECK (auto_memory_mode IN ('auto','confirm','off')),
    role_title         TEXT NOT NULL DEFAULT '',
    reply_style        TEXT NOT NULL DEFAULT 'concise' CHECK (reply_style IN ('concise','detailed','custom')),
    reply_style_custom TEXT NOT NULL DEFAULT '',
    custom_rules       TEXT NOT NULL DEFAULT '',
    created_at         BIGINT NOT NULL,
    updated_at         BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS cp.user_project_contexts (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL,
    name       TEXT NOT NULL,
    summary    TEXT NOT NULL,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order INT NOT NULL DEFAULT 0,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_user_project_contexts_user
    ON cp.user_project_contexts (user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS cp.user_memory_suggestions (
    id             TEXT PRIMARY KEY,
    user_id        TEXT NOT NULL,
    scope          TEXT NOT NULL CHECK (scope IN ('profile','behavior','project','bot_private')),
    agent_id       TEXT NOT NULL DEFAULT '',
    target_path    TEXT NOT NULL DEFAULT '',
    title          TEXT NOT NULL DEFAULT '',
    content        TEXT NOT NULL,
    source_excerpt TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','dismissed')),
    created_at     BIGINT NOT NULL,
    updated_at     BIGINT NOT NULL,
    resolved_at    BIGINT
);
CREATE INDEX IF NOT EXISTS idx_user_memory_suggestions_user
    ON cp.user_memory_suggestions (user_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS cp.user_memory_facts (
    id               TEXT PRIMARY KEY,
    user_id          TEXT NOT NULL,
    category         TEXT NOT NULL CHECK (category IN ('profile','behavior','project')),
    fact             TEXT NOT NULL,
    previous_fact    TEXT NOT NULL DEFAULT '',
    source           TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('auto','manual')),
    last_action      TEXT NOT NULL DEFAULT 'created' CHECK (last_action IN ('created','updated')),
    last_session_id  TEXT NOT NULL DEFAULT '',
    last_agent_id    TEXT NOT NULL DEFAULT '',
    notice_dismissed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at       BIGINT NOT NULL,
    updated_at       BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_user_memory_facts_user
    ON cp.user_memory_facts (user_id, updated_at DESC);
`

var extraUserMemorySecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`\bSEC[0-9a-fA-F]{32,}\b`),
	regexp.MustCompile(`(?i)(private[_-]?key|refresh[_-]?token|id[_-]?token|auth[_-]?token|dingtalk[_-]?secret)\s*[:=]\s*["']?[A-Za-z0-9._/+=-]{8,}["']?`),
}

var (
	cnMobilePattern         = regexp.MustCompile(`(^|[^0-9])(1[3-9][0-9]{9})([^0-9]|$)`)
	bankCardCandidateRe     = regexp.MustCompile(`(^|[^0-9])([0-9]{4}(?:[ -]?[0-9]{4}){3}(?:[ -]?[0-9]{1,3})?)([^0-9]|$)`)
	bankCardContextKeywordRe = regexp.MustCompile(`(?i)(银行卡|卡号|信用卡|借记卡|储蓄卡|bank[_\s-]?card|card[_\s-]?no)`)
)

func isValidLuhn(digits string) bool {
	if len(digits) < 16 || len(digits) > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := len(digits) - 1; i >= 0; i-- {
		ch := digits[i]
		if ch < '0' || ch > '9' {
			return false
		}
		n := int(ch - '0')
		if alt {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alt = !alt
	}
	return sum%10 == 0
}

func containsSensitivePIIOrCard(raw string) bool {
	if cnMobilePattern.MatchString(raw) {
		return true
	}
	hasCardCtx := bankCardContextKeywordRe.MatchString(raw)
	for _, m := range bankCardCandidateRe.FindAllStringSubmatch(raw, -1) {
		if len(m) < 3 {
			continue
		}
		digits := strings.ReplaceAll(strings.ReplaceAll(m[2], " ", ""), "-", "")
		if len(digits) < 16 || len(digits) > 19 {
			continue
		}
		if hasCardCtx || isValidLuhn(digits) {
			return true
		}
	}
	return false
}

func containsUserMemorySecret(values ...string) bool {
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if containsSensitiveSecret(trimmed) {
			return true
		}
		for _, re := range extraUserMemorySecretPatterns {
			if re.MatchString(trimmed) {
				return true
			}
		}
		if containsSensitivePIIOrCard(trimmed) {
			return true
		}
	}
	return false
}

type UserMemoryProfileDTO struct {
	UserID           string `json:"user_id"`
	GlobalEnabled    bool   `json:"global_enabled"`
	AutoMemoryMode   string `json:"auto_memory_mode"`
	RoleTitle        string `json:"role_title"`
	ReplyStyle       string `json:"reply_style"`
	ReplyStyleCustom string `json:"reply_style_custom"`
	CustomRules      string `json:"custom_rules"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

type UserProjectContextDTO struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Enabled   bool   `json:"enabled"`
	SortOrder int    `json:"sort_order"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type UserMemorySuggestionDTO struct {
	ID            string `json:"id"`
	UserID        string `json:"user_id"`
	Scope         string `json:"scope"`
	AgentID       string `json:"agent_id"`
	TargetPath    string `json:"target_path"`
	Title         string `json:"title"`
	Content       string `json:"content"`
	SourceExcerpt string `json:"source_excerpt"`
	Status        string `json:"status"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	ResolvedAt    *int64 `json:"resolved_at,omitempty"`
}

type UserMemoryFactDTO struct {
	ID              string `json:"id"`
	UserID          string `json:"user_id"`
	Category        string `json:"category"`
	Fact            string `json:"fact"`
	PreviousFact    string `json:"previous_fact"`
	Source          string `json:"source"`
	LastAction      string `json:"last_action"`
	LastSessionID   string `json:"last_session_id"`
	LastAgentID     string `json:"last_agent_id"`
	NoticeDismissed bool   `json:"notice_dismissed"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

type UserBotMemoryOverviewDTO struct {
	AgentID   string            `json:"agent_id"`
	BotName   string            `json:"bot_name"`
	Enabled   bool              `json:"enabled"`
	StoreID   string            `json:"store_id"`
	UpdatedAt int64             `json:"updated_at"`
	ItemCount int               `json:"item_count"`
	Items     []plazaMemoryItem `json:"items"`
}

func (s *Server) registerUserMemoryRoutes(p *gin.RouterGroup) {
	p.GET("/user-memory/:userId", s.plazaGetUserMemoryBundle)
	p.PUT("/user-memory/:userId/profile", s.plazaUpdateUserMemoryProfile)

	p.GET("/user-memory/:userId/facts", s.plazaListUserMemoryFacts)
	p.POST("/user-memory/:userId/facts", s.plazaUpsertUserMemoryFact)
	p.PATCH("/user-memory/:userId/facts/:id", s.plazaUpdateUserMemoryFact)
	p.DELETE("/user-memory/:userId/facts/:id", s.plazaDeleteUserMemoryFact)
	p.POST("/user-memory/:userId/facts/:id/undo", s.plazaUndoUserMemoryFact)

	p.GET("/user-memory/:userId/recent-notices", s.plazaGetUserMemoryRecentNotices)
	p.POST("/user-memory/:userId/notices/dismiss", s.plazaDismissUserMemoryNotices)
	p.POST("/user-memory/:userId/extract-llm", s.plazaExtractUserMemoryLLM)

	p.GET("/user-memory/:userId/projects", s.plazaListUserProjects)
	p.POST("/user-memory/:userId/projects", s.plazaCreateUserProject)
	p.PATCH("/user-memory/:userId/projects/:id", s.plazaUpdateUserProject)
	p.DELETE("/user-memory/:userId/projects/:id", s.plazaDeleteUserProject)

	p.GET("/user-memory/:userId/suggestions", s.plazaListUserMemorySuggestions)
	p.POST("/user-memory/:userId/suggestions", s.plazaCreateUserMemorySuggestion)
	p.POST("/user-memory/:userId/suggestions/:id/accept", s.plazaAcceptUserMemorySuggestion)
	p.POST("/user-memory/:userId/suggestions/:id/dismiss", s.plazaDismissUserMemorySuggestion)

	p.GET("/user-memory/:userId/bot-memories", s.plazaListUserBotMemories)
}

// resolveUserMemoryOwner strictly enforces owner-only isolation using X-Builder-Real-Actor.
// Admins and bot_admins have NO override on personal memory/preferences.
func (s *Server) resolveUserMemoryOwner(c *gin.Context) (string, bool) {
	realActor := strings.TrimSpace(c.GetHeader("X-Builder-Real-Actor"))
	if realActor == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未认证或缺少本人身份标识（X-Builder-Real-Actor）"})
		return "", false
	}
	pathUserID := strings.TrimSpace(c.Param("userId"))
	if pathUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 userId 参数"})
		return "", false
	}
	if realActor != pathUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "个人记忆与偏好严格仅本人可见与操作，禁止跨用户或管理员越权访问"})
		return "", false
	}
	return realActor, true
}

func (s *Server) ensureUserMemoryResourceOwner(ctx context.Context, table, id, actorUserID string) (int, error) {
	var query string
	var notFoundMsg string
	switch table {
	case "project":
		query = `SELECT user_id FROM cp.user_project_contexts WHERE id = $1`
		notFoundMsg = "项目背景不存在"
	case "suggestion":
		query = `SELECT user_id FROM cp.user_memory_suggestions WHERE id = $1`
		notFoundMsg = "待确认记忆建议不存在"
	case "fact":
		query = `SELECT user_id FROM cp.user_memory_facts WHERE id = $1`
		notFoundMsg = "记忆条目不存在"
	default:
		return http.StatusInternalServerError, errors.New("unsupported resource table")
	}
	var rowUserID string
	err := s.db.Pool.QueryRow(ctx, query, id).Scan(&rowUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return http.StatusNotFound, errors.New(notFoundMsg)
	}
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if strings.TrimSpace(rowUserID) != strings.TrimSpace(actorUserID) {
		return http.StatusForbidden, errors.New("个人记忆与偏好严格仅本人可见与操作，无权访问他人资源")
	}
	return http.StatusOK, nil
}

func isValidFactCategory(cat string) bool {
	return cat == "profile" || cat == "behavior" || cat == "project"
}

func defaultUserMemoryProfile(userID string) UserMemoryProfileDTO {
	return UserMemoryProfileDTO{
		UserID:           userID,
		GlobalEnabled:    true,
		AutoMemoryMode:   "auto",
		RoleTitle:        "",
		ReplyStyle:       "concise",
		ReplyStyleCustom: "",
		CustomRules:      "",
		CreatedAt:        0,
		UpdatedAt:        0,
	}
}

func (s *Server) loadUserMemoryProfile(ctx context.Context, userID string) (UserMemoryProfileDTO, error) {
	var p UserMemoryProfileDTO
	err := s.db.Pool.QueryRow(ctx, `
		SELECT user_id, global_enabled, auto_memory_mode, role_title, reply_style,
		       reply_style_custom, custom_rules, created_at, updated_at
		FROM cp.user_memory_profiles
		WHERE user_id = $1
	`, userID).Scan(
		&p.UserID, &p.GlobalEnabled, &p.AutoMemoryMode, &p.RoleTitle, &p.ReplyStyle,
		&p.ReplyStyleCustom, &p.CustomRules, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultUserMemoryProfile(userID), nil
	}
	return p, err
}

func (s *Server) loadUserProjects(ctx context.Context, userID string) ([]UserProjectContextDTO, error) {
	rows, err := s.db.Pool.Query(ctx, `
		SELECT id, user_id, name, summary, enabled, sort_order, created_at, updated_at
		FROM cp.user_project_contexts
		WHERE user_id = $1
		ORDER BY sort_order ASC, updated_at DESC, created_at DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []UserProjectContextDTO{}
	for rows.Next() {
		var item UserProjectContextDTO
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Name, &item.Summary,
			&item.Enabled, &item.SortOrder, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Server) loadUserMemoryFacts(ctx context.Context, userID, category, q string) ([]UserMemoryFactDTO, error) {
	var (
		rows pgx.Rows
		err  error
	)
	cat := strings.TrimSpace(strings.ToLower(category))
	kw := strings.TrimSpace(q)

	switch {
	case cat != "" && kw != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND category = $2 AND fact ILIKE $3
			ORDER BY updated_at DESC, created_at DESC
			LIMIT 200
		`, userID, cat, "%"+kw+"%")
	case cat != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND category = $2
			ORDER BY updated_at DESC, created_at DESC
			LIMIT 200
		`, userID, cat)
	case kw != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND fact ILIKE $2
			ORDER BY updated_at DESC, created_at DESC
			LIMIT 200
		`, userID, "%"+kw+"%")
	default:
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1
			ORDER BY updated_at DESC, created_at DESC
			LIMIT 200
		`, userID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []UserMemoryFactDTO{}
	for rows.Next() {
		var item UserMemoryFactDTO
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Category, &item.Fact, &item.PreviousFact,
			&item.Source, &item.LastAction, &item.LastSessionID, &item.LastAgentID,
			&item.NoticeDismissed, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Server) loadUserSuggestions(ctx context.Context, userID, status string) ([]UserMemorySuggestionDTO, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if status == "all" {
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, scope, agent_id, target_path, title, content, source_excerpt,
			       status, created_at, updated_at, resolved_at
			FROM cp.user_memory_suggestions
			WHERE user_id = $1
			ORDER BY created_at DESC
			LIMIT 100
		`, userID)
	} else {
		if status == "" {
			status = "pending"
		}
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, scope, agent_id, target_path, title, content, source_excerpt,
			       status, created_at, updated_at, resolved_at
			FROM cp.user_memory_suggestions
			WHERE user_id = $1 AND status = $2
			ORDER BY created_at DESC
			LIMIT 100
		`, userID, status)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []UserMemorySuggestionDTO{}
	for rows.Next() {
		var item UserMemorySuggestionDTO
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Scope, &item.AgentID, &item.TargetPath,
			&item.Title, &item.Content, &item.SourceExcerpt,
			&item.Status, &item.CreatedAt, &item.UpdatedAt, &item.ResolvedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Server) plazaGetUserMemoryBundle(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	profile, err := s.loadUserMemoryProfile(ctx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	facts, err := s.loadUserMemoryFacts(ctx, userID, "", "")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	projects, err := s.loadUserProjects(ctx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	suggestions, err := s.loadUserSuggestions(ctx, userID, "pending")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"profile":                   profile,
		"facts":                     facts,
		"projects":                  projects,
		"suggestions":               suggestions,
		"pending_suggestion_count":  len(suggestions),
		"pending_suggestions_count": len(suggestions),
	})
}

// --- Grok Bot Style Memory Facts Handlers ---

func (s *Server) plazaListUserMemoryFacts(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	category := strings.TrimSpace(strings.ToLower(c.Query("category")))
	if category != "" && !isValidFactCategory(category) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "category 仅支持 profile / behavior / project"})
		return
	}
	q := strings.TrimSpace(c.Query("q"))
	items, err := s.loadUserMemoryFacts(c.Request.Context(), userID, category, q)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"facts": items})
}

func (s *Server) plazaUpsertUserMemoryFact(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		Category   string `json:"category"`
		Fact       string `json:"fact"`
		Source     string `json:"source"`
		ReplacesID string `json:"replaces_id"`
		SessionID  string `json:"session_id"`
		AgentID    string `json:"agent_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	category := strings.TrimSpace(strings.ToLower(body.Category))
	if !isValidFactCategory(category) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "category 仅支持 profile / behavior / project"})
		return
	}
	fact := strings.TrimSpace(body.Fact)
	if fact == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "记忆内容不能为空"})
		return
	}
	if len([]rune(fact)) > 400 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "单条记忆长度不能超过 400 字"})
		return
	}
	if containsUserMemorySecret(fact) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "记忆内容疑似包含明文密钥、Token、手机号或银行卡号，已拦截保存"})
		return
	}
	source := strings.TrimSpace(strings.ToLower(body.Source))
	if source == "" {
		source = "manual"
	}
	if source != "auto" && source != "manual" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "source 仅支持 auto / manual"})
		return
	}
	replacesID := strings.TrimSpace(body.ReplacesID)
	sessionID := strings.TrimSpace(body.SessionID)
	agentID := strings.TrimSpace(body.AgentID)

	ctx := c.Request.Context()
	now := nowMillis()

	// Replace existing fact atomically while preserving previous_fact for one-click undo
	if replacesID != "" {
		if code, err := s.ensureUserMemoryResourceOwner(ctx, "fact", replacesID, userID); err != nil {
			c.JSON(code, gin.H{"error": err.Error()})
			return
		}
		var cur UserMemoryFactDTO
		err := s.db.Pool.QueryRow(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2
		`, replacesID, userID).Scan(
			&cur.ID, &cur.UserID, &cur.Category, &cur.Fact, &cur.PreviousFact,
			&cur.Source, &cur.LastAction, &cur.LastSessionID, &cur.LastAgentID,
			&cur.NoticeDismissed, &cur.CreatedAt, &cur.UpdatedAt,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		prevFact := cur.Fact
		if strings.TrimSpace(prevFact) == fact {
			// Idempotent refresh
			_, err = s.db.Pool.Exec(ctx, `
				UPDATE cp.user_memory_facts
				SET category = $1, source = $2, last_session_id = $3, last_agent_id = $4, updated_at = $5
				WHERE id = $6 AND user_id = $7
			`, category, source, sessionID, agentID, now, cur.ID, userID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			cur.Category = category
			cur.Source = source
			cur.LastSessionID = sessionID
			cur.LastAgentID = agentID
			cur.UpdatedAt = now
			c.JSON(http.StatusOK, gin.H{"fact": cur, "action": "unchanged"})
			return
		}
		_, err = s.db.Pool.Exec(ctx, `
			UPDATE cp.user_memory_facts
			SET category = $1, fact = $2, previous_fact = $3, source = $4, last_action = 'updated',
			    last_session_id = $5, last_agent_id = $6, notice_dismissed = FALSE, updated_at = $7
			WHERE id = $8 AND user_id = $9
		`, category, fact, prevFact, source, sessionID, agentID, now, cur.ID, userID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		cur.Category = category
		cur.Fact = fact
		cur.PreviousFact = prevFact
		cur.Source = source
		cur.LastAction = "updated"
		cur.LastSessionID = sessionID
		cur.LastAgentID = agentID
		cur.NoticeDismissed = false
		cur.UpdatedAt = now
		c.JSON(http.StatusOK, gin.H{"fact": cur, "action": "updated"})
		return
	}

	// Idempotent check on exact same normalized (user_id, category, fact)
	var existing UserMemoryFactDTO
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, user_id, category, fact, previous_fact, source, last_action,
		       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
		FROM cp.user_memory_facts
		WHERE user_id = $1 AND category = $2 AND BTRIM(fact) = $3
		LIMIT 1
	`, userID, category, fact).Scan(
		&existing.ID, &existing.UserID, &existing.Category, &existing.Fact, &existing.PreviousFact,
		&existing.Source, &existing.LastAction, &existing.LastSessionID, &existing.LastAgentID,
		&existing.NoticeDismissed, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if err == nil {
		_, updErr := s.db.Pool.Exec(ctx, `
			UPDATE cp.user_memory_facts SET updated_at = $1 WHERE id = $2 AND user_id = $3
		`, now, existing.ID, userID)
		if updErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": updErr.Error()})
			return
		}
		existing.UpdatedAt = now
		c.JSON(http.StatusOK, gin.H{"fact": existing, "deduplicated": true})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	item := UserMemoryFactDTO{
		ID:              shortID("umf_"),
		UserID:          userID,
		Category:        category,
		Fact:            fact,
		PreviousFact:    "",
		Source:          source,
		LastAction:      "created",
		LastSessionID:   sessionID,
		LastAgentID:     agentID,
		NoticeDismissed: source != "auto",
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if _, err := s.db.Pool.Exec(ctx, `
		INSERT INTO cp.user_memory_facts
			(id, user_id, category, fact, previous_fact, source, last_action,
			 last_session_id, last_agent_id, notice_dismissed, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'',$5,'created',$6,$7,$8,$9,$9)
	`, item.ID, item.UserID, item.Category, item.Fact, item.Source,
		item.LastSessionID, item.LastAgentID, item.NoticeDismissed, now); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"fact": item, "action": "created"})
}

func (s *Server) plazaUpdateUserMemoryFact(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	factID := strings.TrimSpace(c.Param("id"))
	if factID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少记忆 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "fact", factID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	var body struct {
		Category *string `json:"category"`
		Fact     *string `json:"fact"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	var cur UserMemoryFactDTO
	if err := s.db.Pool.QueryRow(ctx, `
		SELECT id, user_id, category, fact, previous_fact, source, last_action,
		       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
		FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2
	`, factID, userID).Scan(
		&cur.ID, &cur.UserID, &cur.Category, &cur.Fact, &cur.PreviousFact,
		&cur.Source, &cur.LastAction, &cur.LastSessionID, &cur.LastAgentID,
		&cur.NoticeDismissed, &cur.CreatedAt, &cur.UpdatedAt,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if body.Category != nil {
		cat := strings.TrimSpace(strings.ToLower(*body.Category))
		if !isValidFactCategory(cat) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "category 仅支持 profile / behavior / project"})
			return
		}
		cur.Category = cat
	}
	if body.Fact != nil {
		val := strings.TrimSpace(*body.Fact)
		if val == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "记忆内容不能为空"})
			return
		}
		if len([]rune(val)) > 400 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "单条记忆长度不能超过 400 字"})
			return
		}
		if containsUserMemorySecret(val) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "记忆内容疑似包含明文密钥、Token、手机号或银行卡号，已拦截保存"})
			return
		}
		if val != cur.Fact {
			cur.PreviousFact = cur.Fact
			cur.Fact = val
			cur.LastAction = "updated"
		}
	}
	cur.UpdatedAt = nowMillis()
	if _, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.user_memory_facts
		SET category = $1, fact = $2, previous_fact = $3, last_action = $4, updated_at = $5
		WHERE id = $6 AND user_id = $7
	`, cur.Category, cur.Fact, cur.PreviousFact, cur.LastAction, cur.UpdatedAt, cur.ID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"fact": cur})
}

func (s *Server) plazaDeleteUserMemoryFact(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	factID := strings.TrimSpace(c.Param("id"))
	if factID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少记忆 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "fact", factID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2`, factID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": factID})
}

func (s *Server) plazaUndoUserMemoryFact(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	factID := strings.TrimSpace(c.Param("id"))
	if factID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少记忆 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "fact", factID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	var cur UserMemoryFactDTO
	if err := s.db.Pool.QueryRow(ctx, `
		SELECT id, user_id, category, fact, previous_fact, source, last_action,
		       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
		FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2
	`, factID, userID).Scan(
		&cur.ID, &cur.UserID, &cur.Category, &cur.Fact, &cur.PreviousFact,
		&cur.Source, &cur.LastAction, &cur.LastSessionID, &cur.LastAgentID,
		&cur.NoticeDismissed, &cur.CreatedAt, &cur.UpdatedAt,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	now := nowMillis()
	if cur.LastAction == "updated" && strings.TrimSpace(cur.PreviousFact) != "" {
		restored := cur.PreviousFact
		if _, err := s.db.Pool.Exec(ctx, `
			UPDATE cp.user_memory_facts
			SET fact = $1, previous_fact = '', last_action = 'created', notice_dismissed = TRUE, updated_at = $2
			WHERE id = $3 AND user_id = $4
		`, restored, now, cur.ID, userID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		cur.Fact = restored
		cur.PreviousFact = ""
		cur.LastAction = "created"
		cur.NoticeDismissed = true
		cur.UpdatedAt = now
		c.JSON(http.StatusOK, gin.H{"undone": true, "action": "reverted", "item": cur})
		return
	}
	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2`, cur.ID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"undone": true, "action": "deleted", "deleted_id": cur.ID})
}

func (s *Server) plazaGetUserMemoryRecentNotices(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	sessionID := strings.TrimSpace(c.Query("session_id"))
	agentID := strings.TrimSpace(c.Query("agent_id"))

	profile, err := s.loadUserMemoryProfile(ctx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var (
		rows pgx.Rows
	)
	switch {
	case sessionID != "" && agentID != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND source = 'auto' AND notice_dismissed = FALSE
			  AND (last_session_id = $2 OR (last_session_id = '' AND last_agent_id = $3))
			ORDER BY updated_at DESC
			LIMIT 3
		`, userID, sessionID, agentID)
	case sessionID != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND source = 'auto' AND notice_dismissed = FALSE AND last_session_id = $2
			ORDER BY updated_at DESC
			LIMIT 3
		`, userID, sessionID)
	case agentID != "":
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND source = 'auto' AND notice_dismissed = FALSE AND last_agent_id = $2
			ORDER BY updated_at DESC
			LIMIT 3
		`, userID, agentID)
	default:
		rows, err = s.db.Pool.Query(ctx, `
			SELECT id, user_id, category, fact, previous_fact, source, last_action,
			       last_session_id, last_agent_id, notice_dismissed, created_at, updated_at
			FROM cp.user_memory_facts
			WHERE user_id = $1 AND source = 'auto' AND notice_dismissed = FALSE
			ORDER BY updated_at DESC
			LIMIT 3
		`, userID)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	facts := []UserMemoryFactDTO{}
	for rows.Next() {
		var item UserMemoryFactDTO
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.Category, &item.Fact, &item.PreviousFact,
			&item.Source, &item.LastAction, &item.LastSessionID, &item.LastAgentID,
			&item.NoticeDismissed, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		facts = append(facts, item)
	}

	var pendingCount int
	_ = s.db.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM cp.user_memory_suggestions WHERE user_id = $1 AND status = 'pending'
	`, userID).Scan(&pendingCount)

	c.JSON(http.StatusOK, gin.H{
		"facts":                     facts,
		"pending_suggestions_count": pendingCount,
		"auto_memory_mode":          profile.AutoMemoryMode,
		"global_enabled":            profile.GlobalEnabled,
	})
}

func (s *Server) plazaDismissUserMemoryNotices(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		FactIDs       []string `json:"fact_ids"`
		SuggestionIDs []string `json:"suggestion_ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	ctx := c.Request.Context()
	if len(body.FactIDs) > 0 {
		if _, err := s.db.Pool.Exec(ctx, `
			UPDATE cp.user_memory_facts
			SET notice_dismissed = TRUE
			WHERE user_id = $1 AND id = ANY($2)
		`, userID, body.FactIDs); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": true, "fact_count": len(body.FactIDs)})
}

// --- Internal Async LLM Memory Extraction Endpoint ---

type llmMemoryOperation struct {
	Action     string `json:"action"`
	Category   string `json:"category"`
	Fact       string `json:"fact"`
	ReplacesID string `json:"replaces_id,omitempty"`
}

type resolvedExtractModel struct {
	Protocol string
	ModelID  string
	BaseURL  string
	APIKey   string
}

func (s *Server) resolveModelForMemoryExtract(ctx context.Context, agentID string) (*resolvedExtractModel, error) {
	// 1. Check cp.bot_model_configs for agentID -> platform_models
	if strings.TrimSpace(agentID) != "" {
		var src, refID string
		err := s.db.Pool.QueryRow(ctx, `
			SELECT model_source, model_ref_id FROM cp.bot_model_configs WHERE agent_id = $1
		`, agentID).Scan(&src, &refID)
		if err == nil && strings.TrimSpace(src) == "platform" && strings.TrimSpace(refID) != "" {
			var m resolvedExtractModel
			var cipher string
			qErr := s.db.Pool.QueryRow(ctx, `
				SELECT protocol, model_id, base_url, api_key_ciphertext
				FROM cp.platform_models
				WHERE id = $1 AND enabled = TRUE
			`, refID).Scan(&m.Protocol, &m.ModelID, &m.BaseURL, &cipher)
			if qErr == nil && m.ModelID != "" {
				key, decErr := s.decryptModelAPIKey(cipher)
				if decErr == nil && key != "" {
					m.APIKey = key
					return &m, nil
				}
			}
		}
	}

	// 2. Fallback to default enabled platform model, then any enabled platform model
	var m resolvedExtractModel
	var cipher string
	err := s.db.Pool.QueryRow(ctx, `
		SELECT protocol, model_id, base_url, api_key_ciphertext
		FROM cp.platform_models
		WHERE enabled = TRUE
		ORDER BY is_default DESC, updated_at DESC
		LIMIT 1
	`).Scan(&m.Protocol, &m.ModelID, &m.BaseURL, &cipher)
	if err != nil {
		return nil, err
	}
	key, decErr := s.decryptModelAPIKey(cipher)
	if decErr != nil || strings.TrimSpace(key) == "" {
		return nil, errors.New("missing decrypted api key")
	}
	m.APIKey = key
	return &m, nil
}

func extractJSONObjectFromLLMText(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end != -1 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func (s *Server) plazaExtractUserMemoryLLM(c *gin.Context) {
	_, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		AgentID       string `json:"agent_id"`
		UserText      string `json:"user_text"`
		AssistantText string `json:"assistant_text"`
		ExistingFacts []struct {
			ID       string `json:"id"`
			Category string `json:"category"`
			Fact     string `json:"fact"`
		} `json:"existing_facts"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	userText := strings.TrimSpace(body.UserText)
	if userText == "" || containsUserMemorySecret(userText) {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "skipped_empty_or_sensitive", "operations": []llmMemoryOperation{}})
		return
	}

	ctx := c.Request.Context()
	model, err := s.resolveModelForMemoryExtract(ctx, body.AgentID)
	if err != nil || model == nil {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "no_model", "operations": []llmMemoryOperation{}})
		return
	}

	baseURL := strings.TrimSpace(model.BaseURL)
	if baseURL == "" && strings.ToLower(model.Protocol) == "dashscope" {
		baseURL = "https://dashscope.aliyuncs.com/compatible-mode/v1"
	}
	validBaseURL, ssrfErr := validateModelBaseURL(model.Protocol, baseURL)
	if ssrfErr != nil || validBaseURL == "" {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "ssrf_blocked", "operations": []llmMemoryOperation{}})
		return
	}

	existingLines := make([]string, 0, len(body.ExistingFacts))
	for _, ef := range body.ExistingFacts {
		existingLines = append(existingLines, fmt.Sprintf("- id=%s [%s] %s", ef.ID, ef.Category, ef.Fact))
	}
	existingBlock := "（当前暂无已存记忆）"
	if len(existingLines) > 0 {
		existingBlock = strings.Join(existingLines, "\n")
	}

	sysPrompt := `你是企业级个人记忆提炼器。只提炼几个月后仍然有价值的持久事实（profile=关于我 / behavior=偏好与规矩 / project=项目与决策），绝不记录日常碎聊、临时任务、情绪寒暄或任何密钥/Token/密码/手机号/银行卡号。如果新事实与已有记忆主题冲突或属于用户纠偏，必须在 JSON 中设置 action 为 replace 并填写被覆盖旧条的 replaces_id；若用户明确要求忘掉某条记忆，返回 action 为 delete 并填写 replaces_id；如果没有值得长期记住的新事实，返回空数组。严格只输出合法 JSON 对象：{"operations":[{"action":"upsert"|"replace"|"delete","category":"profile"|"behavior"|"project","fact":"...","replaces_id":"..."}]}`
	userPrompt := fmt.Sprintf("已有记忆：\n%s\n\n本轮用户消息：\n%s\n\n本轮助手回复摘要：\n%s",
		existingBlock, userText, strings.TrimSpace(body.AssistantText))

	reqPayload := map[string]any{
		"model":       model.ModelID,
		"temperature": 0.1,
		"max_tokens":  512,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	payloadBytes, _ := json.Marshal(reqPayload)
	endpoint := strings.TrimRight(validBaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "request_build_failed", "operations": []llmMemoryOperation{}})
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+model.APIKey)

	client := &http.Client{Timeout: 6 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "llm_timeout_or_error", "operations": []llmMemoryOperation{}})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": fmt.Sprintf("llm_http_%d", resp.StatusCode), "operations": []llmMemoryOperation{}})
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "llm_read_failed", "operations": []llmMemoryOperation{}})
		return
	}

	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rawBody, &completion); err != nil || len(completion.Choices) == 0 {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "llm_bad_response", "operations": []llmMemoryOperation{}})
		return
	}

	jsonStr := extractJSONObjectFromLLMText(completion.Choices[0].Message.Content)
	var parsed struct {
		Operations []llmMemoryOperation `json:"operations"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &parsed); err != nil {
		c.JSON(http.StatusOK, gin.H{"used_llm": false, "reason": "llm_invalid_json", "operations": []llmMemoryOperation{}})
		return
	}

	cleanOps := make([]llmMemoryOperation, 0, len(parsed.Operations))
	for _, op := range parsed.Operations {
		act := strings.TrimSpace(strings.ToLower(op.Action))
		cat := strings.TrimSpace(strings.ToLower(op.Category))
		fact := strings.TrimSpace(op.Fact)
		repID := strings.TrimSpace(op.ReplacesID)
		if act != "upsert" && act != "replace" && act != "delete" {
			continue
		}
		if act == "delete" {
			if repID == "" {
				continue
			}
			cleanOps = append(cleanOps, llmMemoryOperation{Action: "delete", ReplacesID: repID})
			continue
		}
		if !isValidFactCategory(cat) || fact == "" || len([]rune(fact)) > 400 || containsUserMemorySecret(fact) {
			continue
		}
		cleanOps = append(cleanOps, llmMemoryOperation{
			Action:     act,
			Category:   cat,
			Fact:       fact,
			ReplacesID: repID,
		})
	}
	c.JSON(http.StatusOK, gin.H{"used_llm": true, "operations": cleanOps})
}

func (s *Server) plazaUpdateUserMemoryProfile(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		GlobalEnabled    *bool   `json:"global_enabled"`
		AutoMemoryMode   *string `json:"auto_memory_mode"`
		RoleTitle        *string `json:"role_title"`
		ReplyStyle       *string `json:"reply_style"`
		ReplyStyleCustom *string `json:"reply_style_custom"`
		CustomRules      *string `json:"custom_rules"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	ctx := c.Request.Context()
	cur, err := s.loadUserMemoryProfile(ctx, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if body.GlobalEnabled != nil {
		cur.GlobalEnabled = *body.GlobalEnabled
	}
	if body.AutoMemoryMode != nil {
		mode := strings.TrimSpace(strings.ToLower(*body.AutoMemoryMode))
		if mode != "auto" && mode != "confirm" && mode != "off" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "auto_memory_mode 仅支持 auto / confirm / off"})
			return
		}
		cur.AutoMemoryMode = mode
	}
	if body.RoleTitle != nil {
		val := strings.TrimSpace(*body.RoleTitle)
		if len([]rune(val)) > 120 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "称呼与岗位长度不能超过 120 字"})
			return
		}
		cur.RoleTitle = val
	}
	if body.ReplyStyle != nil {
		style := strings.TrimSpace(strings.ToLower(*body.ReplyStyle))
		if style != "concise" && style != "detailed" && style != "custom" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "reply_style 仅支持 concise / detailed / custom"})
			return
		}
		cur.ReplyStyle = style
	}
	if body.ReplyStyleCustom != nil {
		val := strings.TrimSpace(*body.ReplyStyleCustom)
		if len([]rune(val)) > 200 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "自定义回复风格不能超过 200 字"})
			return
		}
		cur.ReplyStyleCustom = val
	}
	if body.CustomRules != nil {
		val := strings.TrimSpace(*body.CustomRules)
		if len([]rune(val)) > 2000 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "补充长期规则不能超过 2000 字"})
			return
		}
		cur.CustomRules = val
	}

	if containsUserMemorySecret(cur.RoleTitle, cur.ReplyStyleCustom, cur.CustomRules) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "疑似包含明文密钥、Token、手机号或银行卡号，已拦截保存"})
		return
	}

	now := nowMillis()
	if cur.CreatedAt == 0 {
		cur.CreatedAt = now
	}
	cur.UpdatedAt = now
	_, err = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.user_memory_profiles
			(user_id, global_enabled, auto_memory_mode, role_title, reply_style, reply_style_custom, custom_rules, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (user_id) DO UPDATE SET
			global_enabled     = EXCLUDED.global_enabled,
			auto_memory_mode   = EXCLUDED.auto_memory_mode,
			role_title         = EXCLUDED.role_title,
			reply_style        = EXCLUDED.reply_style,
			reply_style_custom = EXCLUDED.reply_style_custom,
			custom_rules       = EXCLUDED.custom_rules,
			updated_at         = EXCLUDED.updated_at
	`, cur.UserID, cur.GlobalEnabled, cur.AutoMemoryMode, cur.RoleTitle, cur.ReplyStyle, cur.ReplyStyleCustom, cur.CustomRules, cur.CreatedAt, cur.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"profile": cur})
}

func (s *Server) plazaListUserProjects(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	items, err := s.loadUserProjects(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"projects": items})
}

func (s *Server) plazaCreateUserProject(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		Name      string `json:"name"`
		Summary   string `json:"summary"`
		Enabled   *bool  `json:"enabled"`
		SortOrder *int   `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	name := strings.TrimSpace(body.Name)
	summary := strings.TrimSpace(body.Summary)
	if name == "" || summary == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写项目名称和一句话背景"})
		return
	}
	if len([]rune(name)) > 80 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目名称不能超过 80 字"})
		return
	}
	if len([]rune(summary)) > 600 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目背景不能超过 600 字"})
		return
	}
	if containsUserMemorySecret(name, summary) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"})
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	sortOrder := 0
	if body.SortOrder != nil {
		sortOrder = *body.SortOrder
	}
	now := nowMillis()
	item := UserProjectContextDTO{
		ID:        shortID("uprj_"),
		UserID:    userID,
		Name:      name,
		Summary:   summary,
		Enabled:   enabled,
		SortOrder: sortOrder,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.user_project_contexts (id, user_id, name, summary, enabled, sort_order, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, item.ID, item.UserID, item.Name, item.Summary, item.Enabled, item.SortOrder, item.CreatedAt, item.UpdatedAt); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"project": item})
}

func (s *Server) plazaUpdateUserProject(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	projectID := strings.TrimSpace(c.Param("id"))
	if projectID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少项目 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "project", projectID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	var body struct {
		Name      *string `json:"name"`
		Summary   *string `json:"summary"`
		Enabled   *bool   `json:"enabled"`
		SortOrder *int    `json:"sort_order"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	var cur UserProjectContextDTO
	if err := s.db.Pool.QueryRow(ctx, `
		SELECT id, user_id, name, summary, enabled, sort_order, created_at, updated_at
		FROM cp.user_project_contexts WHERE id = $1
	`, projectID).Scan(&cur.ID, &cur.UserID, &cur.Name, &cur.Summary, &cur.Enabled, &cur.SortOrder, &cur.CreatedAt, &cur.UpdatedAt); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if body.Name != nil {
		val := strings.TrimSpace(*body.Name)
		if val == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "项目名称不能为空"})
			return
		}
		if len([]rune(val)) > 80 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "项目名称不能超过 80 字"})
			return
		}
		cur.Name = val
	}
	if body.Summary != nil {
		val := strings.TrimSpace(*body.Summary)
		if val == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "项目背景不能为空"})
			return
		}
		if len([]rune(val)) > 600 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "项目背景不能超过 600 字"})
			return
		}
		cur.Summary = val
	}
	if body.Enabled != nil {
		cur.Enabled = *body.Enabled
	}
	if body.SortOrder != nil {
		cur.SortOrder = *body.SortOrder
	}
	if containsUserMemorySecret(cur.Name, cur.Summary) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"})
		return
	}
	cur.UpdatedAt = nowMillis()
	if _, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.user_project_contexts
		SET name = $1, summary = $2, enabled = $3, sort_order = $4, updated_at = $5
		WHERE id = $6 AND user_id = $7
	`, cur.Name, cur.Summary, cur.Enabled, cur.SortOrder, cur.UpdatedAt, cur.ID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"project": cur})
}

func (s *Server) plazaDeleteUserProject(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	projectID := strings.TrimSpace(c.Param("id"))
	if projectID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少项目 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "project", projectID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.user_project_contexts WHERE id = $1 AND user_id = $2`, projectID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": projectID})
}

func (s *Server) plazaListUserMemorySuggestions(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	status := strings.TrimSpace(strings.ToLower(c.Query("status")))
	if status == "" {
		status = "pending"
	}
	if status != "pending" && status != "accepted" && status != "dismissed" && status != "all" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status 仅支持 pending / accepted / dismissed / all"})
		return
	}
	items, err := s.loadUserSuggestions(c.Request.Context(), userID, status)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"suggestions": items})
}

func (s *Server) plazaCreateUserMemorySuggestion(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	var body struct {
		Scope         string `json:"scope"`
		AgentID       string `json:"agent_id"`
		TargetPath    string `json:"target_path"`
		Title         string `json:"title"`
		Content       string `json:"content"`
		SourceExcerpt string `json:"source_excerpt"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	scope := strings.TrimSpace(strings.ToLower(body.Scope))
	if scope != "profile" && scope != "behavior" && scope != "project" && scope != "bot_private" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope 仅支持 profile / behavior / project / bot_private"})
		return
	}
	agentID := strings.TrimSpace(body.AgentID)
	targetPath := strings.TrimSpace(body.TargetPath)
	title := strings.TrimSpace(body.Title)
	content := strings.TrimSpace(body.Content)
	excerpt := strings.TrimSpace(body.SourceExcerpt)
	if content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "建议内容不能为空"})
		return
	}
	if scope == "bot_private" && agentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bot 专属建议必须提供 agent_id"})
		return
	}
	if containsUserMemorySecret(title, content, excerpt, targetPath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "建议内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"})
		return
	}

	ctx := c.Request.Context()
	var existing UserMemorySuggestionDTO
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, user_id, scope, agent_id, target_path, title, content, source_excerpt,
		       status, created_at, updated_at, resolved_at
		FROM cp.user_memory_suggestions
		WHERE user_id = $1 AND status = 'pending' AND scope = $2 AND agent_id = $3 AND title = $4 AND content = $5
		LIMIT 1
	`, userID, scope, agentID, title, content).Scan(
		&existing.ID, &existing.UserID, &existing.Scope, &existing.AgentID, &existing.TargetPath,
		&existing.Title, &existing.Content, &existing.SourceExcerpt,
		&existing.Status, &existing.CreatedAt, &existing.UpdatedAt, &existing.ResolvedAt,
	)
	if err == nil {
		c.JSON(http.StatusOK, gin.H{"suggestion": existing, "deduplicated": true})
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	now := nowMillis()
	item := UserMemorySuggestionDTO{
		ID:            shortID("ums_"),
		UserID:        userID,
		Scope:         scope,
		AgentID:       agentID,
		TargetPath:    targetPath,
		Title:         title,
		Content:       content,
		SourceExcerpt: excerpt,
		Status:        "pending",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if _, err := s.db.Pool.Exec(ctx, `
		INSERT INTO cp.user_memory_suggestions
			(id, user_id, scope, agent_id, target_path, title, content, source_excerpt, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'pending', $9, $10)
	`, item.ID, item.UserID, item.Scope, item.AgentID, item.TargetPath, item.Title, item.Content, item.SourceExcerpt, item.CreatedAt, item.UpdatedAt); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"suggestion": item})
}

func appendUniqueRuleLine(existing, addition string) string {
	add := strings.TrimSpace(addition)
	if add == "" {
		return strings.TrimSpace(existing)
	}
	lines := strings.Split(strings.TrimSpace(existing), "\n")
	cleaned := make([]string, 0, len(lines)+1)
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if t == add {
			return strings.Join(lines, "\n")
		}
		cleaned = append(cleaned, t)
	}
	cleaned = append(cleaned, add)
	return strings.Join(cleaned, "\n")
}

func (s *Server) plazaAcceptUserMemorySuggestion(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	sugID := strings.TrimSpace(c.Param("id"))
	if sugID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少建议 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "suggestion", sugID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}

	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var sug UserMemorySuggestionDTO
	err = tx.QueryRow(ctx, `
		SELECT id, user_id, scope, agent_id, target_path, title, content, source_excerpt,
		       status, created_at, updated_at, resolved_at
		FROM cp.user_memory_suggestions
		WHERE id = $1 AND user_id = $2
		FOR UPDATE
	`, sugID, userID).Scan(
		&sug.ID, &sug.UserID, &sug.Scope, &sug.AgentID, &sug.TargetPath,
		&sug.Title, &sug.Content, &sug.SourceExcerpt,
		&sug.Status, &sug.CreatedAt, &sug.UpdatedAt, &sug.ResolvedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "待确认记忆建议不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if sug.Status != "pending" {
		c.JSON(http.StatusConflict, gin.H{"error": "该建议已处理，无需重复操作"})
		return
	}
	if containsUserMemorySecret(sug.Title, sug.Content) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "建议内容包含敏感凭据，已拦截采纳"})
		return
	}

	now := nowMillis()
	switch sug.Scope {
	case "profile", "behavior", "project":
		factText := strings.TrimSpace(sug.Content)
		if sug.Scope == "project" && strings.TrimSpace(sug.Title) != "" && !strings.Contains(factText, strings.TrimSpace(sug.Title)) {
			factText = fmt.Sprintf("%s：%s", strings.TrimSpace(sug.Title), factText)
		}
		// If target_path carries a replaces_id (umf_...), atomically overwrite that fact
		replacesID := ""
		if strings.HasPrefix(strings.TrimSpace(sug.TargetPath), "umf_") {
			replacesID = strings.TrimSpace(sug.TargetPath)
		}
		if replacesID != "" {
			var oldFact string
			rErr := tx.QueryRow(ctx, `SELECT fact FROM cp.user_memory_facts WHERE id = $1 AND user_id = $2 FOR UPDATE`, replacesID, userID).Scan(&oldFact)
			if rErr == nil {
				if _, err := tx.Exec(ctx, `
					UPDATE cp.user_memory_facts
					SET category = $1, fact = $2, previous_fact = $3, source = 'auto', last_action = 'updated',
					    notice_dismissed = TRUE, updated_at = $4
					WHERE id = $5 AND user_id = $6
				`, sug.Scope, factText, oldFact, now, replacesID, userID); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			} else {
				replacesID = ""
			}
		}
		if replacesID == "" {
			var existingFactID string
			fErr := tx.QueryRow(ctx, `
				SELECT id FROM cp.user_memory_facts
				WHERE user_id = $1 AND category = $2 AND BTRIM(fact) = $3
				LIMIT 1
			`, userID, sug.Scope, factText).Scan(&existingFactID)
			if errors.Is(fErr, pgx.ErrNoRows) {
				if _, err := tx.Exec(ctx, `
					INSERT INTO cp.user_memory_facts
						(id, user_id, category, fact, previous_fact, source, last_action,
						 last_session_id, last_agent_id, notice_dismissed, created_at, updated_at)
					VALUES ($1,$2,$3,$4,'','auto','created','',$5,TRUE,$6,$6)
				`, shortID("umf_"), userID, sug.Scope, factText, sug.AgentID, now); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			} else if fErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": fErr.Error()})
				return
			} else {
				if _, err := tx.Exec(ctx, `UPDATE cp.user_memory_facts SET updated_at = $1 WHERE id = $2`, now, existingFactID); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
		}
	case "bot_private":
		if strings.TrimSpace(sug.AgentID) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Bot 专属建议缺少 agent_id"})
			return
		}
		memPath := strings.TrimSpace(sug.TargetPath)
		if memPath == "" {
			memPath = "explicit-notes.md"
		}
		normPath, normErr := normalizeMemoryItemPath(memPath)
		if normErr != nil {
			normPath = "explicit-notes.md"
		}
		storeName := privateMemoryStoreName(sug.AgentID)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "store:"+userID+"/"+storeName); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		var storeID string
		err := tx.QueryRow(ctx, `
			SELECT store_id FROM cp.memory_stores
			WHERE owner_id = $1 AND name = $2 AND archived_at IS NULL
			ORDER BY row_id ASC LIMIT 1
		`, userID, storeName).Scan(&storeID)
		if errors.Is(err, pgx.ErrNoRows) {
			storeID = shortID("ms_")
			if _, err := tx.Exec(ctx, `
				INSERT INTO cp.memory_stores (store_id, owner_id, name, description, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $5)
			`, storeID, userID, storeName, nullStr("User private bot memory"), now); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		} else if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if _, _, err := upsertStoreMemoryItemInTx(ctx, tx, storeID, normPath, sug.Content); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	if _, err := tx.Exec(ctx, `
		UPDATE cp.user_memory_suggestions
		SET status = 'accepted', updated_at = $1, resolved_at = $1
		WHERE id = $2 AND user_id = $3
	`, now, sugID, userID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	sug.Status = "accepted"
	sug.UpdatedAt = now
	sug.ResolvedAt = &now
	c.JSON(http.StatusOK, gin.H{"suggestion": sug})
}

func (s *Server) plazaDismissUserMemorySuggestion(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	sugID := strings.TrimSpace(c.Param("id"))
	if sugID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少建议 ID"})
		return
	}
	ctx := c.Request.Context()
	if code, err := s.ensureUserMemoryResourceOwner(ctx, "suggestion", sugID, userID); err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	now := nowMillis()
	tag, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.user_memory_suggestions
		SET status = 'dismissed', updated_at = $1, resolved_at = $1
		WHERE id = $2 AND user_id = $3 AND status = 'pending'
	`, now, sugID, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "该建议已处理，无需重复忽略"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"dismissed": true, "id": sugID})
}

func (s *Server) plazaListUserBotMemories(c *gin.Context) {
	userID, ok := s.resolveUserMemoryOwner(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()

	rows, err := s.db.Pool.Query(ctx, `
		SELECT store_id, name, updated_at
		FROM cp.memory_stores
		WHERE owner_id = $1 AND name LIKE 'botmem:%' AND archived_at IS NULL
		ORDER BY updated_at DESC, row_id ASC
	`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	type storeRow struct {
		storeID   string
		agentID   string
		updatedAt int64
	}
	stores := []storeRow{}
	for rows.Next() {
		var sid, name string
		var upd int64
		if err := rows.Scan(&sid, &name, &upd); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		agentID := strings.TrimSpace(strings.TrimPrefix(name, "botmem:"))
		if agentID == "" {
			continue
		}
		stores = append(stores, storeRow{storeID: sid, agentID: agentID, updatedAt: upd})
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	botNames := map[string]string{}
	if len(stores) > 0 {
		agentIDs := make([]string, 0, len(stores))
		for _, st := range stores {
			agentIDs = append(agentIDs, st.agentID)
		}
		nameRows, err := s.db.Pool.Query(ctx, `
			SELECT DISTINCT ON (agent_id) agent_id, name
			FROM cp.agents
			WHERE agent_id = ANY($1) AND archived_at IS NULL
			ORDER BY agent_id, updated_at DESC
		`, agentIDs)
		if err == nil {
			for nameRows.Next() {
				var aid, aname string
				if scanErr := nameRows.Scan(&aid, &aname); scanErr == nil {
					botNames[aid] = aname
				}
			}
			nameRows.Close()
		}
	}

	result := make([]UserBotMemoryOverviewDTO, 0, len(stores))
	for _, st := range stores {
		enabled, err := s.getUserBotMemoryEnabled(ctx, userID, st.agentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items, err := s.listStoreMemoryItems(ctx, st.storeID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		latest := st.updatedAt
		for _, it := range items {
			if it.UpdatedAt > latest {
				latest = it.UpdatedAt
			}
		}
		bname := botNames[st.agentID]
		if bname == "" {
			bname = st.agentID
		}
		result = append(result, UserBotMemoryOverviewDTO{
			AgentID:   st.agentID,
			BotName:   bname,
			Enabled:   enabled,
			StoreID:   st.storeID,
			UpdatedAt: latest,
			ItemCount: len(items),
			Items:     items,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedAt > result[j].UpdatedAt
	})

	c.JSON(http.StatusOK, gin.H{
		"user_id": userID,
		"bots":    result,
	})
}
