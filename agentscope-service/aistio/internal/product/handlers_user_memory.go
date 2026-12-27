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
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"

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
    scope          TEXT NOT NULL CHECK (scope IN ('profile','project','bot_private')),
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
`

var extraUserMemorySecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`\bSEC[0-9a-fA-F]{32,}\b`),
	regexp.MustCompile(`(?i)(private[_-]?key|refresh[_-]?token|id[_-]?token|auth[_-]?token|dingtalk[_-]?secret)\s*[:=]\s*["']?[A-Za-z0-9._/+=-]{8,}["']?`),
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
		"profile":                  profile,
		"projects":                 projects,
		"suggestions":              suggestions,
		"pending_suggestion_count": len(suggestions),
	})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "疑似包含明文密钥、Token 或敏感凭据，已拦截保存"})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目内容疑似包含明文密钥或敏感凭据，已拦截保存"})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "项目内容疑似包含明文密钥或敏感凭据，已拦截保存"})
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
	if scope != "profile" && scope != "project" && scope != "bot_private" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope 仅支持 profile / project / bot_private"})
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "建议内容疑似包含明文密钥或敏感凭据，已拦截保存"})
		return
	}

	ctx := c.Request.Context()
	// Deduplicate against existing pending suggestion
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
	case "profile":
		var existingRules string
		var createdAt int64
		err := tx.QueryRow(ctx, `SELECT custom_rules, created_at FROM cp.user_memory_profiles WHERE user_id = $1 FOR UPDATE`, userID).Scan(&existingRules, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			newRules := appendUniqueRuleLine("", sug.Content)
			if _, err := tx.Exec(ctx, `
				INSERT INTO cp.user_memory_profiles
					(user_id, global_enabled, auto_memory_mode, role_title, reply_style, reply_style_custom, custom_rules, created_at, updated_at)
				VALUES ($1, TRUE, 'auto', '', 'concise', '', $2, $3, $3)
			`, userID, newRules, now); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		} else if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		} else {
			newRules := appendUniqueRuleLine(existingRules, sug.Content)
			if _, err := tx.Exec(ctx, `
				UPDATE cp.user_memory_profiles SET custom_rules = $1, updated_at = $2 WHERE user_id = $3
			`, newRules, now, userID); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}
	case "project":
		projName := strings.TrimSpace(sug.Title)
		if projName == "" {
			projName = "日常项目背景"
		}
		var existingID string
		err := tx.QueryRow(ctx, `
			SELECT id FROM cp.user_project_contexts
			WHERE user_id = $1 AND LOWER(name) = LOWER($2)
			LIMIT 1
		`, userID, projName).Scan(&existingID)
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := tx.Exec(ctx, `
				INSERT INTO cp.user_project_contexts (id, user_id, name, summary, enabled, sort_order, created_at, updated_at)
				VALUES ($1, $2, $3, $4, TRUE, 0, $5, $5)
			`, shortID("uprj_"), userID, projName, sug.Content, now); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		} else if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		} else {
			if _, err := tx.Exec(ctx, `
				UPDATE cp.user_project_contexts SET summary = $1, enabled = TRUE, updated_at = $2 WHERE id = $3
			`, sug.Content, now, existingID); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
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

	// 1. Collect all native botmem:* stores owned by userID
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

	// 2. Load bot names for display (best-effort lookup from cp.agents)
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

	// 3. Build per-bot overview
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
