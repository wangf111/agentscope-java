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
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const (
	defaultPlatformMaxTokensLimit = 8192
	fallbackGlobalMaxTokensLimit  = 32768
	maxAllowedTokensLimit         = 262144
)

type modelParams struct {
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"topP,omitempty"`
	MaxTokens       *int     `json:"maxTokens,omitempty"`
	HistoryRounds   *int     `json:"historyRounds,omitempty"`
	EnableThinking  *bool    `json:"enableThinking,omitempty"`
	ThinkingBudget  *int     `json:"thinkingBudget,omitempty"`
	ReasoningEffort *string  `json:"reasoningEffort,omitempty"`
}

type platformModelView struct {
	ID               string `json:"id"`
	DisplayName      string `json:"displayName"`
	Protocol         string `json:"protocol"`
	ModelID          string `json:"modelId"`
	BaseURL          string `json:"baseUrl"`
	APIKeyConfigured bool   `json:"apiKeyConfigured"`
	APIKeyMask       string `json:"apiKeyMask"`
	Enabled          bool   `json:"enabled"`
	IsDefault        bool   `json:"isDefault"`
	MaxTokensLimit   int    `json:"maxTokensLimit"`
	CreatedBy        string `json:"createdBy"`
	UpdatedBy        string `json:"updatedBy"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type personalModelView struct {
	ID               string `json:"id"`
	UserID           string `json:"userId"`
	DisplayName      string `json:"displayName"`
	Protocol         string `json:"protocol"`
	ModelID          string `json:"modelId"`
	BaseURL          string `json:"baseUrl"`
	APIKeyConfigured bool   `json:"apiKeyConfigured"`
	APIKeyMask       string `json:"apiKeyMask"`
	Enabled          bool   `json:"enabled"`
	CreatedAt        string `json:"createdAt"`
	UpdatedAt        string `json:"updatedAt"`
}

type botModelConfigView struct {
	AgentID     string      `json:"agentId"`
	ModelSource string      `json:"modelSource"`
	ModelRefID  string      `json:"modelRefId"`
	Params      modelParams `json:"params"`
	Locked      bool        `json:"locked"`
	UpdatedBy   string      `json:"updatedBy"`
	UpdatedAt   string      `json:"updatedAt"`
}

type conversationModelPrefView struct {
	UserID      string      `json:"userId"`
	SessionID   string      `json:"sessionId"`
	AgentID     string      `json:"agentId"`
	ModelSource string      `json:"modelSource"`
	ModelRefID  string      `json:"modelRefId"`
	Params      modelParams `json:"params"`
	UpdatedAt   string      `json:"updatedAt"`
}

type resolvedModelConfigResponse struct {
	UseEnvDefault    bool        `json:"useEnvDefault"`
	ModelSource      string      `json:"modelSource"`
	ModelRefID       string      `json:"modelRefId"`
	Protocol         string      `json:"protocol"`
	ModelID          string      `json:"modelId"`
	BaseURL          string      `json:"baseUrl"`
	APIKey           string      `json:"apiKey,omitempty"`
	Params           modelParams `json:"params"`
	MaxTokensLimit   int         `json:"maxTokensLimit"`
	MaxTokensClamped bool        `json:"maxTokensClamped"`
	Locked           bool        `json:"locked"`
}

func (s *Server) registerModelConfigRoutes(p *gin.RouterGroup) {
	// Platform model catalog (admin write, all authenticated read)
	p.GET("/models/platform", s.plazaListPlatformModels)
	p.POST("/models/platform", s.plazaCreatePlatformModel)
	p.PUT("/models/platform/:id", s.plazaUpdatePlatformModel)
	p.DELETE("/models/platform/:id", s.plazaDeletePlatformModel)

	// Personal custom models (strictly user_id isolated)
	p.GET("/models/personal", s.plazaListPersonalModels)
	p.POST("/models/personal", s.plazaCreatePersonalModel)
	p.PUT("/models/personal/:id", s.plazaUpdatePersonalModel)
	p.DELETE("/models/personal/:id", s.plazaDeletePersonalModel)

	// Bot default model & lock toggle (admin or bot_admin of that bot)
	p.GET("/models/bots/:agentId", s.plazaGetBotModelConfig)
	p.PUT("/models/bots/:agentId", s.plazaPutBotModelConfig)

	// Conversation-level override & reset
	p.GET("/models/conversations/:sessionId", s.plazaGetConversationModelPref)
	p.PUT("/models/conversations/:sessionId", s.plazaPutConversationModelPref)
	p.DELETE("/models/conversations/:sessionId", s.plazaDeleteConversationModelPref)

	// Internal data-plane resolve endpoint (never exposed externally)
	p.GET("/models/resolve", s.plazaResolveModelConfig)
}

func maskModelAPIKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	if len(s) <= 12 {
		return s[:2] + "****" + s[len(s)-2:]
	}
	return s[:3] + "****" + s[len(s)-4:]
}

func (s *Server) encryptModelAPIKey(plain string) (string, string, error) {
	trimmed := strings.TrimSpace(plain)
	if trimmed == "" {
		return "", "", nil
	}
	ct, err := s.encryptSecret(trimmed)
	if err != nil {
		return "", "", err
	}
	return encodeB64(ct), maskModelAPIKey(trimmed), nil
}

func (s *Server) decryptModelAPIKey(ciphertextB64 string) (string, error) {
	trimmed := strings.TrimSpace(ciphertextB64)
	if trimmed == "" {
		return "", nil
	}
	raw, err := decodeB64(trimmed)
	if err != nil {
		return "", err
	}
	return s.decryptSecret(raw)
}

func (s *Server) isEnterpriseAdmin(ctx context.Context, userID string) (bool, error) {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return false, nil
	}
	roles, isPlatformAdmin, err := queryEffectiveEnterpriseRoles(ctx, s.db.Pool, uid)
	if err != nil {
		return false, err
	}
	if isPlatformAdmin {
		return true, nil
	}
	for _, r := range roles {
		if r == "admin" {
			return true, nil
		}
	}
	return false, nil
}

func validateModelParams(p modelParams) error {
	if p.Temperature != nil {
		v := *p.Temperature
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 2 {
			return fmt.Errorf("temperature 必须在 0 到 2 之间")
		}
	}
	if p.TopP != nil {
		v := *p.TopP
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return fmt.Errorf("topP 必须在 0 到 1 之间")
		}
	}
	if p.MaxTokens != nil {
		v := *p.MaxTokens
		if v < 1 || v > maxAllowedTokensLimit {
			return fmt.Errorf("maxTokens 必须在 1 到 %d 之间", maxAllowedTokensLimit)
		}
	}
	if p.HistoryRounds != nil {
		v := *p.HistoryRounds
		if v < 1 || v > 100 {
			return fmt.Errorf("historyRounds 必须在 1 到 100 之间")
		}
	}
	if p.ThinkingBudget != nil {
		v := *p.ThinkingBudget
		if v < 0 || v > 131072 {
			return fmt.Errorf("thinkingBudget 必须在 0 到 131072 之间")
		}
	}
	if p.ReasoningEffort != nil {
		v := strings.ToLower(strings.TrimSpace(*p.ReasoningEffort))
		if v != "" && v != "low" && v != "medium" && v != "high" {
			return fmt.Errorf("reasoningEffort 仅允许 low、medium 或 high")
		}
	}
	return nil
}

func normalizeModelParams(p modelParams) modelParams {
	if p.ReasoningEffort != nil {
		v := strings.ToLower(strings.TrimSpace(*p.ReasoningEffort))
		if v == "" {
			p.ReasoningEffort = nil
		} else {
			p.ReasoningEffort = &v
		}
	}
	return p
}

func parseModelParamsJSON(raw string) modelParams {
	var p modelParams
	if strings.TrimSpace(raw) == "" {
		return p
	}
	_ = json.Unmarshal([]byte(raw), &p)
	return normalizeModelParams(p)
}

func marshalModelParamsJSON(p modelParams) string {
	b, err := json.Marshal(normalizeModelParams(p))
	if err != nil {
		return "{}"
	}
	return string(b)
}

func mergeModelParams(base, override modelParams) modelParams {
	out := base
	if override.Temperature != nil {
		v := *override.Temperature
		out.Temperature = &v
	}
	if override.TopP != nil {
		v := *override.TopP
		out.TopP = &v
	}
	if override.MaxTokens != nil {
		v := *override.MaxTokens
		out.MaxTokens = &v
	}
	if override.HistoryRounds != nil {
		v := *override.HistoryRounds
		out.HistoryRounds = &v
	}
	if override.EnableThinking != nil {
		v := *override.EnableThinking
		out.EnableThinking = &v
	}
	if override.ThinkingBudget != nil {
		v := *override.ThinkingBudget
		out.ThinkingBudget = &v
	}
	if override.ReasoningEffort != nil {
		v := *override.ReasoningEffort
		out.ReasoningEffort = &v
	}
	return out
}

func resolveActorUserID(c *gin.Context, bodyActor string) string {
	if uid := currentUserID(c); uid != "" {
		return uid
	}
	if s := strings.TrimSpace(bodyActor); s != "" {
		return s
	}
	if s := strings.TrimSpace(c.Query("actorUserId")); s != "" {
		return s
	}
	return strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
}

// ---------- 1. Platform Model Catalog ----------

func (s *Server) queryPlatformModels(ctx context.Context, includeDisabled bool) ([]platformModelView, error) {
	query := `
		SELECT id, display_name, protocol, model_id, base_url,
		       (api_key_ciphertext <> '') AS api_key_configured,
		       api_key_mask, enabled, is_default, max_tokens_limit,
		       created_by, updated_by, created_at, updated_at
		  FROM cp.platform_models`
	if !includeDisabled {
		query += ` WHERE enabled = TRUE`
	}
	query += ` ORDER BY is_default DESC, created_at ASC`

	rows, err := s.db.Pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []platformModelView{}
	for rows.Next() {
		var m platformModelView
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&m.ID, &m.DisplayName, &m.Protocol, &m.ModelID, &m.BaseURL,
			&m.APIKeyConfigured, &m.APIKeyMask, &m.Enabled, &m.IsDefault, &m.MaxTokensLimit,
			&m.CreatedBy, &m.UpdatedBy, &createdAt, &updatedAt,
		); err != nil {
			return nil, err
		}
		m.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		m.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		items = append(items, m)
	}
	return items, rows.Err()
}

func (s *Server) plazaListPlatformModels(c *gin.Context) {
	ctx := c.Request.Context()
	includeDisabled := strings.TrimSpace(c.Query("includeDisabled")) == "1" || strings.EqualFold(strings.TrimSpace(c.Query("includeDisabled")), "true")
	if includeDisabled {
		actorUserID := resolveActorUserID(c, "")
		isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !isAdmin {
			includeDisabled = false
		}
	}

	items, err := s.queryPlatformModels(ctx, includeDisabled)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type platformModelUpsertReq struct {
	ActorUserID    string `json:"actorUserId"`
	DisplayName    string `json:"displayName"`
	Protocol       string `json:"protocol"`
	ModelID        string `json:"modelId"`
	BaseURL        string `json:"baseUrl"`
	APIKey         string `json:"apiKey"`
	ClearAPIKey    bool   `json:"clearApiKey"`
	Enabled        *bool  `json:"enabled"`
	IsDefault      *bool  `json:"isDefault"`
	MaxTokensLimit *int   `json:"maxTokensLimit"`
}

func (s *Server) plazaCreatePlatformModel(c *gin.Context) {
	ctx := c.Request.Context()
	var req platformModelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可管理平台模型目录"})
		return
	}

	displayName := strings.TrimSpace(req.DisplayName)
	modelID := strings.TrimSpace(req.ModelID)
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	if displayName == "" || modelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "displayName 和 modelId 不能为空"})
		return
	}
	baseURL, err := validateModelBaseURL(protocol, req.BaseURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	isDefault := false
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}
	maxTokensLimit := defaultPlatformMaxTokensLimit
	if req.MaxTokensLimit != nil {
		maxTokensLimit = *req.MaxTokensLimit
	}
	if maxTokensLimit < 1 || maxTokensLimit > maxAllowedTokensLimit {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("maxTokensLimit 必须在 1 到 %d 之间", maxAllowedTokensLimit)})
		return
	}

	ciphertext, mask, err := s.encryptModelAPIKey(req.APIKey)
	if err != nil {
		if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加密模型 API Key 失败"})
		}
		return
	}

	id := "pm_" + plazaNewID()[:16]
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if isDefault {
		if _, err := tx.Exec(ctx, `UPDATE cp.platform_models SET is_default = FALSE WHERE is_default = TRUE`); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	var createdAt, updatedAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO cp.platform_models
			(id, display_name, protocol, model_id, base_url, api_key_ciphertext, api_key_mask,
			 enabled, is_default, max_tokens_limit, created_by, updated_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
		RETURNING created_at, updated_at`,
		id, displayName, protocol, modelID, baseURL, ciphertext, mask,
		enabled, isDefault, maxTokensLimit, actorUserID,
	).Scan(&createdAt, &updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.platform.create", "platform_model", id, "success", "api", map[string]any{
		"id": id, "displayName": displayName, "protocol": protocol, "modelId": modelID,
		"baseUrl": baseURL, "enabled": enabled, "isDefault": isDefault,
		"maxTokensLimit": maxTokensLimit, "apiKeyConfigured": ciphertext != "",
	})
	c.JSON(http.StatusCreated, platformModelView{
		ID:               id,
		DisplayName:      displayName,
		Protocol:         protocol,
		ModelID:          modelID,
		BaseURL:          baseURL,
		APIKeyConfigured: ciphertext != "",
		APIKeyMask:       mask,
		Enabled:          enabled,
		IsDefault:        isDefault,
		MaxTokensLimit:   maxTokensLimit,
		CreatedBy:        actorUserID,
		UpdatedBy:        actorUserID,
		CreatedAt:        createdAt.UTC().Format(time.RFC3339),
		UpdatedAt:        updatedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) plazaUpdatePlatformModel(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少模型 ID"})
		return
	}
	var req platformModelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可管理平台模型目录"})
		return
	}

	var cur struct {
		displayName string
		protocol    string
		modelID     string
		baseURL     string
		ciphertext  string
		mask        string
		enabled     bool
		isDefault   bool
		maxTokens   int
		createdBy   string
		createdAt   time.Time
	}
	err = s.db.Pool.QueryRow(ctx, `
		SELECT display_name, protocol, model_id, base_url, api_key_ciphertext, api_key_mask,
		       enabled, is_default, max_tokens_limit, created_by, created_at
		  FROM cp.platform_models
		 WHERE id = $1`, id,
	).Scan(
		&cur.displayName, &cur.protocol, &cur.modelID, &cur.baseURL,
		&cur.ciphertext, &cur.mask, &cur.enabled, &cur.isDefault,
		&cur.maxTokens, &cur.createdBy, &cur.createdAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "平台模型不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	displayName := cur.displayName
	if strings.TrimSpace(req.DisplayName) != "" {
		displayName = strings.TrimSpace(req.DisplayName)
	}
	protocol := cur.protocol
	if strings.TrimSpace(req.Protocol) != "" {
		protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
	}
	modelID := cur.modelID
	if strings.TrimSpace(req.ModelID) != "" {
		modelID = strings.TrimSpace(req.ModelID)
	}
	rawBaseURL := cur.baseURL
	if req.BaseURL != "" || (strings.TrimSpace(req.Protocol) != "" && protocol == "dashscope") {
		rawBaseURL = req.BaseURL
	}
	baseURL, err := validateModelBaseURL(protocol, rawBaseURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	enabled := cur.enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	isDefault := cur.isDefault
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}
	maxTokensLimit := cur.maxTokens
	if req.MaxTokensLimit != nil {
		maxTokensLimit = *req.MaxTokensLimit
	}
	if maxTokensLimit < 1 || maxTokensLimit > maxAllowedTokensLimit {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("maxTokensLimit 必须在 1 到 %d 之间", maxAllowedTokensLimit)})
		return
	}

	ciphertext := cur.ciphertext
	mask := cur.mask
	if req.ClearAPIKey {
		ciphertext = ""
		mask = ""
	} else if strings.TrimSpace(req.APIKey) != "" {
		ciphertext, mask, err = s.encryptModelAPIKey(req.APIKey)
		if err != nil {
			if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "加密模型 API Key 失败"})
			}
			return
		}
	}

	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if isDefault {
		if _, err := tx.Exec(ctx, `UPDATE cp.platform_models SET is_default = FALSE WHERE is_default = TRUE AND id <> $1`, id); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}

	var updatedAt time.Time
	err = tx.QueryRow(ctx, `
		UPDATE cp.platform_models
		   SET display_name = $2,
		       protocol = $3,
		       model_id = $4,
		       base_url = $5,
		       api_key_ciphertext = $6,
		       api_key_mask = $7,
		       enabled = $8,
		       is_default = $9,
		       max_tokens_limit = $10,
		       updated_by = $11,
		       updated_at = NOW()
		 WHERE id = $1
		 RETURNING updated_at`,
		id, displayName, protocol, modelID, baseURL, ciphertext, mask,
		enabled, isDefault, maxTokensLimit, actorUserID,
	).Scan(&updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.platform.update", "platform_model", id, "success", "api", map[string]any{
		"id": id, "displayName": displayName, "protocol": protocol, "modelId": modelID,
		"baseUrl": baseURL, "enabled": enabled, "isDefault": isDefault,
		"maxTokensLimit": maxTokensLimit, "apiKeyConfigured": ciphertext != "",
	})
	c.JSON(http.StatusOK, platformModelView{
		ID:               id,
		DisplayName:      displayName,
		Protocol:         protocol,
		ModelID:          modelID,
		BaseURL:          baseURL,
		APIKeyConfigured: ciphertext != "",
		APIKeyMask:       mask,
		Enabled:          enabled,
		IsDefault:        isDefault,
		MaxTokensLimit:   maxTokensLimit,
		CreatedBy:        cur.createdBy,
		UpdatedBy:        actorUserID,
		CreatedAt:        cur.createdAt.UTC().Format(time.RFC3339),
		UpdatedAt:        updatedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) plazaDeletePlatformModel(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少模型 ID"})
		return
	}
	actorUserID := resolveActorUserID(c, "")
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可删除平台模型"})
		return
	}

	tag, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.platform_models WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "平台模型不存在"})
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.platform.delete", "platform_model", id, "success", "api", map[string]any{"id": id})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id})
}

// ---------- 2. Personal Custom Models ----------

func (s *Server) queryPersonalModels(ctx context.Context, userID string, onlyEnabled bool) ([]personalModelView, error) {
	query := `
		SELECT id, user_id, display_name, protocol, model_id, base_url,
		       (api_key_ciphertext <> '') AS api_key_configured,
		       api_key_mask, enabled, created_at, updated_at
		  FROM cp.user_custom_models
		 WHERE user_id = $1`
	if onlyEnabled {
		query += ` AND enabled = TRUE`
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.Pool.Query(ctx, query, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []personalModelView{}
	for rows.Next() {
		var m personalModelView
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&m.ID, &m.UserID, &m.DisplayName, &m.Protocol, &m.ModelID, &m.BaseURL,
			&m.APIKeyConfigured, &m.APIKeyMask, &m.Enabled, &createdAt, &updatedAt,
		); err != nil {
			return nil, err
		}
		m.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		m.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		items = append(items, m)
	}
	return items, rows.Err()
}

func (s *Server) plazaListPersonalModels(c *gin.Context) {
	ctx := c.Request.Context()
	actorUserID := resolveActorUserID(c, "")
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	items, err := s.queryPersonalModels(ctx, actorUserID, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type personalModelUpsertReq struct {
	ActorUserID string `json:"actorUserId"`
	DisplayName string `json:"displayName"`
	Protocol    string `json:"protocol"`
	ModelID     string `json:"modelId"`
	BaseURL     string `json:"baseUrl"`
	APIKey      string `json:"apiKey"`
	ClearAPIKey bool   `json:"clearApiKey"`
	Enabled     *bool  `json:"enabled"`
}

func (s *Server) plazaCreatePersonalModel(c *gin.Context) {
	ctx := c.Request.Context()
	var req personalModelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	displayName := strings.TrimSpace(req.DisplayName)
	modelID := strings.TrimSpace(req.ModelID)
	protocol := strings.ToLower(strings.TrimSpace(req.Protocol))
	if displayName == "" || modelID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "displayName 和 modelId 不能为空"})
		return
	}
	baseURL, err := validateModelBaseURL(protocol, req.BaseURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ciphertext, mask, err := s.encryptModelAPIKey(req.APIKey)
	if err != nil {
		if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "加密个人 API Key 失败"})
		}
		return
	}

	id := "um_" + plazaNewID()[:16]
	var createdAt, updatedAt time.Time
	err = s.db.Pool.QueryRow(ctx, `
		INSERT INTO cp.user_custom_models
			(id, user_id, display_name, protocol, model_id, base_url, api_key_ciphertext, api_key_mask, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING created_at, updated_at`,
		id, actorUserID, displayName, protocol, modelID, baseURL, ciphertext, mask, enabled,
	).Scan(&createdAt, &updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.personal.create", "personal_model", id, "success", "api", map[string]any{
		"id": id, "displayName": displayName, "protocol": protocol, "modelId": modelID,
		"baseUrl": baseURL, "enabled": enabled, "apiKeyConfigured": ciphertext != "",
	})
	c.JSON(http.StatusCreated, personalModelView{
		ID:               id,
		UserID:           actorUserID,
		DisplayName:      displayName,
		Protocol:         protocol,
		ModelID:          modelID,
		BaseURL:          baseURL,
		APIKeyConfigured: ciphertext != "",
		APIKeyMask:       mask,
		Enabled:          enabled,
		CreatedAt:        createdAt.UTC().Format(time.RFC3339),
		UpdatedAt:        updatedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) plazaUpdatePersonalModel(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少模型 ID"})
		return
	}
	var req personalModelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	var cur struct {
		userID      string
		displayName string
		protocol    string
		modelID     string
		baseURL     string
		ciphertext  string
		mask        string
		enabled     bool
		createdAt   time.Time
	}
	err := s.db.Pool.QueryRow(ctx, `
		SELECT user_id, display_name, protocol, model_id, base_url,
		       api_key_ciphertext, api_key_mask, enabled, created_at
		  FROM cp.user_custom_models
		 WHERE id = $1`, id,
	).Scan(
		&cur.userID, &cur.displayName, &cur.protocol, &cur.modelID, &cur.baseURL,
		&cur.ciphertext, &cur.mask, &cur.enabled, &cur.createdAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "个人模型不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if cur.userID != actorUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改他人的个人自定义模型"})
		return
	}

	displayName := cur.displayName
	if strings.TrimSpace(req.DisplayName) != "" {
		displayName = strings.TrimSpace(req.DisplayName)
	}
	protocol := cur.protocol
	if strings.TrimSpace(req.Protocol) != "" {
		protocol = strings.ToLower(strings.TrimSpace(req.Protocol))
	}
	modelID := cur.modelID
	if strings.TrimSpace(req.ModelID) != "" {
		modelID = strings.TrimSpace(req.ModelID)
	}
	rawBaseURL := cur.baseURL
	if req.BaseURL != "" || (strings.TrimSpace(req.Protocol) != "" && protocol == "dashscope") {
		rawBaseURL = req.BaseURL
	}
	baseURL, err := validateModelBaseURL(protocol, rawBaseURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	enabled := cur.enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	ciphertext := cur.ciphertext
	mask := cur.mask
	if req.ClearAPIKey {
		ciphertext = ""
		mask = ""
	} else if strings.TrimSpace(req.APIKey) != "" {
		ciphertext, mask, err = s.encryptModelAPIKey(req.APIKey)
		if err != nil {
			if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "加密个人 API Key 失败"})
			}
			return
		}
	}

	var updatedAt time.Time
	err = s.db.Pool.QueryRow(ctx, `
		UPDATE cp.user_custom_models
		   SET display_name = $2,
		       protocol = $3,
		       model_id = $4,
		       base_url = $5,
		       api_key_ciphertext = $6,
		       api_key_mask = $7,
		       enabled = $8,
		       updated_at = NOW()
		 WHERE id = $1 AND user_id = $9
		 RETURNING updated_at`,
		id, displayName, protocol, modelID, baseURL, ciphertext, mask, enabled, actorUserID,
	).Scan(&updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.personal.update", "personal_model", id, "success", "api", map[string]any{
		"id": id, "displayName": displayName, "protocol": protocol, "modelId": modelID,
		"baseUrl": baseURL, "enabled": enabled, "apiKeyConfigured": ciphertext != "",
	})
	c.JSON(http.StatusOK, personalModelView{
		ID:               id,
		UserID:           actorUserID,
		DisplayName:      displayName,
		Protocol:         protocol,
		ModelID:          modelID,
		BaseURL:          baseURL,
		APIKeyConfigured: ciphertext != "",
		APIKeyMask:       mask,
		Enabled:          enabled,
		CreatedAt:        cur.createdAt.UTC().Format(time.RFC3339),
		UpdatedAt:        updatedAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) plazaDeletePersonalModel(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少模型 ID"})
		return
	}
	actorUserID := resolveActorUserID(c, "")
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	var ownerID string
	err := s.db.Pool.QueryRow(ctx, `SELECT user_id FROM cp.user_custom_models WHERE id = $1`, id).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "个人模型不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ownerID != actorUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权删除他人的个人自定义模型"})
		return
	}

	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.user_custom_models WHERE id = $1 AND user_id = $2`, id, actorUserID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.personal.delete", "personal_model", id, "success", "api", map[string]any{"id": id})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id})
}

// ---------- 3. Bot Default Model & Lock ----------

func (s *Server) loadBotModelConfig(ctx context.Context, agentID string) (botModelConfigView, bool, error) {
	cfg := botModelConfigView{
		AgentID: agentID,
	}
	if strings.TrimSpace(agentID) == "" {
		return cfg, false, nil
	}
	var paramsRaw string
	var updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx, `
		SELECT model_source, model_ref_id, params_json, locked, updated_by, updated_at
		  FROM cp.bot_model_configs
		 WHERE agent_id = $1`, agentID,
	).Scan(&cfg.ModelSource, &cfg.ModelRefID, &paramsRaw, &cfg.Locked, &cfg.UpdatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return cfg, false, nil
	}
	if err != nil {
		return cfg, false, err
	}
	cfg.Params = parseModelParamsJSON(paramsRaw)
	cfg.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return cfg, true, nil
}

func (s *Server) loadPlatformDefaultModelView(ctx context.Context) (*platformModelView, error) {
	var m platformModelView
	var createdAt, updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, display_name, protocol, model_id, base_url,
		       (api_key_ciphertext <> '') AS api_key_configured,
		       api_key_mask, enabled, is_default, max_tokens_limit,
		       created_by, updated_by, created_at, updated_at
		  FROM cp.platform_models
		 WHERE enabled = TRUE AND is_default = TRUE
		 ORDER BY updated_at DESC
		 LIMIT 1`,
	).Scan(
		&m.ID, &m.DisplayName, &m.Protocol, &m.ModelID, &m.BaseURL,
		&m.APIKeyConfigured, &m.APIKeyMask, &m.Enabled, &m.IsDefault, &m.MaxTokensLimit,
		&m.CreatedBy, &m.UpdatedBy, &createdAt, &updatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	m.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return &m, nil
}

func (s *Server) canEditBotModelConfig(ctx context.Context, actorUserID, agentID string) (bool, error) {
	if strings.TrimSpace(actorUserID) == "" {
		return false, nil
	}
	isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
	if err != nil {
		return false, err
	}
	if isAdmin {
		return true, nil
	}
	botInfo, err := s.loadBotOwnershipInfo(ctx, actorUserID)
	if err != nil {
		return false, err
	}
	return botInfo.managedSet[agentID], nil
}

func (s *Server) plazaGetBotModelConfig(c *gin.Context) {
	ctx := c.Request.Context()
	agentID := strings.TrimSpace(c.Param("agentId"))
	if agentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 agentId 参数"})
		return
	}
	actorUserID := resolveActorUserID(c, "")

	cfg, _, err := s.loadBotModelConfig(ctx, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	platformDefault, err := s.loadPlatformDefaultModelView(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	canEdit, err := s.canEditBotModelConfig(ctx, actorUserID, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"config":          cfg,
		"platformDefault": platformDefault,
		"canEdit":         canEdit,
	})
}

type botModelConfigPutReq struct {
	ActorUserID string      `json:"actorUserId"`
	ModelSource string      `json:"modelSource"`
	ModelRefID  string      `json:"modelRefId"`
	Params      modelParams `json:"params"`
	Locked      bool        `json:"locked"`
}

func (s *Server) plazaPutBotModelConfig(c *gin.Context) {
	ctx := c.Request.Context()
	agentID := strings.TrimSpace(c.Param("agentId"))
	if agentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 agentId 参数"})
		return
	}
	var req botModelConfigPutReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	canEdit, err := s.canEditBotModelConfig(ctx, actorUserID, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canEdit {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员或该 Bot 负责人可配置 Bot 默认模型与锁定状态"})
		return
	}

	modelSource := strings.ToLower(strings.TrimSpace(req.ModelSource))
	modelRefID := strings.TrimSpace(req.ModelRefID)
	if modelSource == "" && modelRefID != "" {
		modelSource = "platform"
	}
	switch modelSource {
	case "":
		modelRefID = ""
	case "platform":
		if modelRefID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定 platform 来源时必须提供 modelRefId"})
			return
		}
		var enabled bool
		err := s.db.Pool.QueryRow(ctx, `SELECT enabled FROM cp.platform_models WHERE id = $1`, modelRefID).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的平台模型不存在"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !enabled {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的平台模型已停用"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bot 默认模型仅允许选择平台目录模型"})
		return
	}

	if err := validateModelParams(req.Params); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	paramsJSON := marshalModelParamsJSON(req.Params)

	var updatedAt time.Time
	err = s.db.Pool.QueryRow(ctx, `
		INSERT INTO cp.bot_model_configs
			(agent_id, model_source, model_ref_id, params_json, locked, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (agent_id) DO UPDATE SET
			model_source = EXCLUDED.model_source,
			model_ref_id = EXCLUDED.model_ref_id,
			params_json  = EXCLUDED.params_json,
			locked       = EXCLUDED.locked,
			updated_by   = EXCLUDED.updated_by,
			updated_at   = NOW()
		RETURNING updated_at`,
		agentID, modelSource, modelRefID, paramsJSON, req.Locked, actorUserID,
	).Scan(&updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, actorUserID), "model.bot.update", "agent", agentID, "success", "api", map[string]any{
		"agentId": agentID, "modelSource": modelSource, "modelRefId": modelRefID, "locked": req.Locked,
	})
	c.JSON(http.StatusOK, gin.H{
		"config": botModelConfigView{
			AgentID:     agentID,
			ModelSource: modelSource,
			ModelRefID:  modelRefID,
			Params:      normalizeModelParams(req.Params),
			Locked:      req.Locked,
			UpdatedBy:   actorUserID,
			UpdatedAt:   updatedAt.UTC().Format(time.RFC3339),
		},
	})
}

// ---------- 4. Conversation-Level Prefs ----------

func (s *Server) loadConversationModelPref(ctx context.Context, userID, sessionID string) (conversationModelPrefView, bool, error) {
	pref := conversationModelPrefView{
		UserID:    userID,
		SessionID: sessionID,
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(sessionID) == "" {
		return pref, false, nil
	}
	var paramsRaw string
	var updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx, `
		SELECT agent_id, model_source, model_ref_id, params_json, updated_at
		  FROM cp.conversation_model_prefs
		 WHERE user_id = $1 AND session_id = $2`,
		userID, sessionID,
	).Scan(&pref.AgentID, &pref.ModelSource, &pref.ModelRefID, &paramsRaw, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) && s.pgTableExists(ctx, "rt.chat_conversations") {
		// Compatibility lookup: frontend may have saved under chat_conversations.id while data plane resolves by runtime_session_id (or vice versa).
		var altID string
		_ = s.db.Pool.QueryRow(ctx, `
			SELECT CASE WHEN runtime_session_id = $1 THEN id::text ELSE runtime_session_id END
			  FROM rt.chat_conversations
			 WHERE runtime_session_id = $1 OR id::text = $1
			 ORDER BY created_at DESC LIMIT 1`, sessionID).Scan(&altID)
		altID = strings.TrimSpace(altID)
		if altID != "" && altID != sessionID {
			err = s.db.Pool.QueryRow(ctx, `
				SELECT agent_id, model_source, model_ref_id, params_json, updated_at
				  FROM cp.conversation_model_prefs
				 WHERE user_id = $1 AND session_id = $2`,
				userID, altID,
			).Scan(&pref.AgentID, &pref.ModelSource, &pref.ModelRefID, &paramsRaw, &updatedAt)
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return pref, false, nil
	}
	if err != nil {
		return pref, false, err
	}
	pref.Params = parseModelParamsJSON(paramsRaw)
	pref.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return pref, true, nil
}

func (s *Server) plazaGetConversationModelPref(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 sessionId 参数"})
		return
	}
	actorUserID := resolveActorUserID(c, "")
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	agentID := strings.TrimSpace(c.Query("agentId"))

	pref, hasPref, err := s.loadConversationModelPref(ctx, actorUserID, sessionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if agentID == "" {
		agentID = pref.AgentID
	}
	botCfg, _, err := s.loadBotModelConfig(ctx, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	platformModels, err := s.queryPlatformModels(ctx, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	personalModels, err := s.queryPersonalModels(ctx, actorUserID, true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	platformDefault, err := s.loadPlatformDefaultModelView(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	var prefOut *conversationModelPrefView
	if hasPref {
		prefOut = &pref
	}

	c.JSON(http.StatusOK, gin.H{
		"pref":            prefOut,
		"botConfig":       botCfg,
		"locked":          botCfg.Locked,
		"canOverride":     !botCfg.Locked || isAdmin,
		"platformModels":  platformModels,
		"personalModels":  personalModels,
		"platformDefault": platformDefault,
	})
}

type conversationModelPrefPutReq struct {
	ActorUserID string      `json:"actorUserId"`
	AgentID     string      `json:"agentId"`
	ModelSource string      `json:"modelSource"`
	ModelRefID  string      `json:"modelRefId"`
	Params      modelParams `json:"params"`
}

func (s *Server) plazaPutConversationModelPref(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 sessionId 参数"})
		return
	}
	var req conversationModelPrefPutReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求体 JSON 格式错误"})
		return
	}
	actorUserID := resolveActorUserID(c, req.ActorUserID)
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}
	agentID := strings.TrimSpace(req.AgentID)
	if agentID == "" {
		agentID = strings.TrimSpace(c.Query("agentId"))
	}

	// Hard lock check: if bot is locked, non-admin users receive 403.
	if agentID != "" {
		botCfg, _, err := s.loadBotModelConfig(ctx, agentID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if botCfg.Locked {
			isAdmin, err := s.isEnterpriseAdmin(ctx, actorUserID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			if !isAdmin {
				c.JSON(http.StatusForbidden, gin.H{"error": "该 Bot 已锁定模型与参数，不允许修改对话级配置"})
				return
			}
		}
	}

	modelSource := strings.ToLower(strings.TrimSpace(req.ModelSource))
	modelRefID := strings.TrimSpace(req.ModelRefID)
	switch modelSource {
	case "":
		modelRefID = ""
	case "platform":
		if modelRefID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定 platform 来源时必须提供 modelRefId"})
			return
		}
		var enabled bool
		err := s.db.Pool.QueryRow(ctx, `SELECT enabled FROM cp.platform_models WHERE id = $1`, modelRefID).Scan(&enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "指定的平台模型不存在"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !enabled {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的平台模型已停用"})
			return
		}
	case "user":
		if modelRefID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定 user 来源时必须提供 modelRefId"})
			return
		}
		var ownerID string
		var enabled bool
		err := s.db.Pool.QueryRow(ctx, `SELECT user_id, enabled FROM cp.user_custom_models WHERE id = $1`, modelRefID).Scan(&ownerID, &enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "指定的个人模型不存在"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if ownerID != actorUserID {
			c.JSON(http.StatusForbidden, gin.H{"error": "无权使用他人的个人自定义模型"})
			return
		}
		if !enabled {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的个人模型已停用"})
			return
		}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "modelSource 仅允许 platform、user 或空"})
		return
	}

	if err := validateModelParams(req.Params); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	paramsJSON := marshalModelParamsJSON(req.Params)

	var updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx, `
		INSERT INTO cp.conversation_model_prefs
			(user_id, session_id, agent_id, model_source, model_ref_id, params_json, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW())
		ON CONFLICT (user_id, session_id) DO UPDATE SET
			agent_id     = EXCLUDED.agent_id,
			model_source = EXCLUDED.model_source,
			model_ref_id = EXCLUDED.model_ref_id,
			params_json  = EXCLUDED.params_json,
			updated_at   = NOW()
		RETURNING updated_at`,
		actorUserID, sessionID, agentID, modelSource, modelRefID, paramsJSON,
	).Scan(&updatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"pref": conversationModelPrefView{
			UserID:      actorUserID,
			SessionID:   sessionID,
			AgentID:     agentID,
			ModelSource: modelSource,
			ModelRefID:  modelRefID,
			Params:      normalizeModelParams(req.Params),
			UpdatedAt:   updatedAt.UTC().Format(time.RFC3339),
		},
	})
}

func (s *Server) plazaDeleteConversationModelPref(c *gin.Context) {
	ctx := c.Request.Context()
	sessionID := strings.TrimSpace(c.Param("sessionId"))
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 sessionId 参数"})
		return
	}
	actorUserID := resolveActorUserID(c, "")
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	if _, err := s.db.Pool.Exec(ctx,
		`DELETE FROM cp.conversation_model_prefs WHERE user_id = $1 AND session_id = $2`,
		actorUserID, sessionID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"reset": true, "sessionId": sessionID})
}

// ---------- 5. Data-Plane Internal Resolve ----------

type resolvedModelRecord struct {
	source         string
	refID          string
	protocol       string
	modelID        string
	baseURL        string
	ciphertext     string
	maxTokensLimit int
}

func (s *Server) fetchEnabledPlatformModel(ctx context.Context, id string) (*resolvedModelRecord, error) {
	var rec resolvedModelRecord
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, protocol, model_id, base_url, api_key_ciphertext, max_tokens_limit
		  FROM cp.platform_models
		 WHERE id = $1 AND enabled = TRUE`, id,
	).Scan(&rec.refID, &rec.protocol, &rec.modelID, &rec.baseURL, &rec.ciphertext, &rec.maxTokensLimit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.source = "platform"
	return &rec, nil
}

func (s *Server) fetchDefaultPlatformModel(ctx context.Context) (*resolvedModelRecord, error) {
	var rec resolvedModelRecord
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, protocol, model_id, base_url, api_key_ciphertext, max_tokens_limit
		  FROM cp.platform_models
		 WHERE enabled = TRUE AND is_default = TRUE
		 ORDER BY updated_at DESC
		 LIMIT 1`,
	).Scan(&rec.refID, &rec.protocol, &rec.modelID, &rec.baseURL, &rec.ciphertext, &rec.maxTokensLimit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.source = "platform"
	return &rec, nil
}

func (s *Server) fetchEnabledPersonalModel(ctx context.Context, userID, id string) (*resolvedModelRecord, error) {
	var rec resolvedModelRecord
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, protocol, model_id, base_url, api_key_ciphertext
		  FROM cp.user_custom_models
		 WHERE id = $1 AND user_id = $2 AND enabled = TRUE`,
		id, userID,
	).Scan(&rec.refID, &rec.protocol, &rec.modelID, &rec.baseURL, &rec.ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.source = "user"
	return &rec, nil
}

func (s *Server) plazaResolveModelConfig(c *gin.Context) {
	ctx := c.Request.Context()
	agentID := strings.TrimSpace(c.Query("agentId"))
	userID := strings.TrimSpace(c.Query("userId"))
	sessionID := strings.TrimSpace(c.Query("sessionId"))
	// When data-plane passes a namespace ownerId (e.g. "namespace:default:default"), resolve the actual human user_id for conversation prefs.
	if sessionID != "" && (userID == "" || strings.HasPrefix(userID, "namespace:")) {
		if sess, err := s.loadSession(ctx, sessionID); err == nil {
			if human := s.resolveSessionHumanUserID(ctx, sess); human != "" && !strings.HasPrefix(human, "namespace:") {
				userID = human
			}
		} else if s.pgTableExists(ctx, "rt.chat_conversations") {
			var creator string
			if s.db.Pool.QueryRow(ctx, `SELECT creator_ref FROM rt.chat_conversations WHERE runtime_session_id = $1 OR id::text = $1 ORDER BY created_at DESC LIMIT 1`, sessionID).Scan(&creator) == nil && strings.TrimSpace(creator) != "" {
				userID = strings.TrimSpace(creator)
			}
		}
	}

	// 1. Load bot config
	botCfg, _, err := s.loadBotModelConfig(ctx, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	effectiveParams := botCfg.Params
	var chosen *resolvedModelRecord

	// 2. If bot is NOT locked, apply conversation preference if present
	if !botCfg.Locked && userID != "" && sessionID != "" {
		pref, hasPref, err := s.loadConversationModelPref(ctx, userID, sessionID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if hasPref {
			effectiveParams = mergeModelParams(effectiveParams, pref.Params)
			if pref.ModelSource == "user" && pref.ModelRefID != "" {
				rec, err := s.fetchEnabledPersonalModel(ctx, userID, pref.ModelRefID)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				chosen = rec
			} else if pref.ModelSource == "platform" && pref.ModelRefID != "" {
				rec, err := s.fetchEnabledPlatformModel(ctx, pref.ModelRefID)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				chosen = rec
			}
		}
	}

	// 3. Fallback to bot default platform model
	if chosen == nil && botCfg.ModelSource == "platform" && botCfg.ModelRefID != "" {
		rec, err := s.fetchEnabledPlatformModel(ctx, botCfg.ModelRefID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		chosen = rec
	}

	// 4. Fallback to platform default model
	defaultPlatformRec, err := s.fetchDefaultPlatformModel(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if chosen == nil {
		chosen = defaultPlatformRec
	}

	// 5. Determine maxTokensLimit & clamp
	maxTokensLimit := fallbackGlobalMaxTokensLimit
	if chosen != nil && chosen.maxTokensLimit > 0 {
		maxTokensLimit = chosen.maxTokensLimit
	} else if defaultPlatformRec != nil && defaultPlatformRec.maxTokensLimit > 0 {
		maxTokensLimit = defaultPlatformRec.maxTokensLimit
	}
	maxTokensClamped := false
	if effectiveParams.MaxTokens != nil && *effectiveParams.MaxTokens > maxTokensLimit {
		clamped := maxTokensLimit
		effectiveParams.MaxTokens = &clamped
		maxTokensClamped = true
	}

	resp := resolvedModelConfigResponse{
		Params:           effectiveParams,
		MaxTokensLimit:   maxTokensLimit,
		MaxTokensClamped: maxTokensClamped,
		Locked:           botCfg.Locked,
	}

	if chosen == nil {
		resp.UseEnvDefault = true
		c.JSON(http.StatusOK, resp)
		return
	}

	// 6. Secondary SSRF check at resolve time before decrypting and returning credentials
	validatedBaseURL, err := validateModelBaseURL(chosen.protocol, chosen.baseURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "模型 Base URL 未通过安全校验: " + err.Error()})
		return
	}

	apiKey, err := s.decryptModelAPIKey(chosen.ciphertext)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "解密模型 API Key 失败"})
		return
	}

	resp.UseEnvDefault = false
	resp.ModelSource = chosen.source
	resp.ModelRefID = chosen.refID
	resp.Protocol = chosen.protocol
	resp.ModelID = chosen.modelID
	resp.BaseURL = validatedBaseURL
	resp.APIKey = apiKey
	c.JSON(http.StatusOK, resp)
}
