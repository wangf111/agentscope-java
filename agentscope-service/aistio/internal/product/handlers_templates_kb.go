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
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const templatesKBMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.bot_templates (
    id                        TEXT PRIMARY KEY,
    name                      TEXT NOT NULL,
    summary                   TEXT NOT NULL DEFAULT '',
    scope_type                TEXT NOT NULL CHECK (scope_type IN ('public','department','personal')),
    department                TEXT NOT NULL DEFAULT '',
    system_prompt             TEXT NOT NULL DEFAULT '',
    communication_rules       TEXT NOT NULL DEFAULT '',
    suggested_routines_json   JSONB NOT NULL DEFAULT '[]'::jsonb,
    recommended_model_id      TEXT NOT NULL DEFAULT '',
    recommended_model_params  JSONB NOT NULL DEFAULT '{}'::jsonb,
    recommended_connector_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_agent_id           TEXT NOT NULL DEFAULT '',
    status                    TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
    created_by                TEXT NOT NULL DEFAULT '',
    updated_by                TEXT NOT NULL DEFAULT '',
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_bot_templates_scope
    ON cp.bot_templates (scope_type, department, status);
CREATE INDEX IF NOT EXISTS idx_bot_templates_creator
    ON cp.bot_templates (created_by);

CREATE TABLE IF NOT EXISTS cp.shared_knowledge_bases (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    scope_type  TEXT NOT NULL CHECK (scope_type IN ('public','department')),
    department  TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
    created_by  TEXT NOT NULL DEFAULT '',
    updated_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_shared_kb_scope
    ON cp.shared_knowledge_bases (scope_type, department, status);

CREATE TABLE IF NOT EXISTS cp.shared_knowledge_documents (
    id            TEXT PRIMARY KEY,
    kb_id         TEXT NOT NULL REFERENCES cp.shared_knowledge_bases(id) ON DELETE CASCADE,
    original_name TEXT NOT NULL,
    storage_key   TEXT NOT NULL,
    size_bytes    BIGINT NOT NULL DEFAULT 0,
    sha256        TEXT NOT NULL DEFAULT '',
    uploaded_by   TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_shared_kb_docs_kb
    ON cp.shared_knowledge_documents (kb_id, created_at DESC);

CREATE TABLE IF NOT EXISTS cp.bot_knowledge_bindings (
    agent_id   TEXT NOT NULL,
    kb_id      TEXT NOT NULL REFERENCES cp.shared_knowledge_bases(id) ON DELETE CASCADE,
    bound_by   TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (agent_id, kb_id)
);
CREATE INDEX IF NOT EXISTS idx_bot_kb_bindings_kb
    ON cp.bot_knowledge_bindings (kb_id);
`

const (
	maxSharedKBDocBytes       = 5 * 1024 * 1024 // 5 MB
	sharedKBDocContentKVNS    = "shared_kb_doc_content"
	maxSharedKBPGContentRunes = 262144 // 256K runes cap stored in cp.plaza_kv
)

func normalizeSharedKBContentText(raw string) string {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return ""
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	runes := []rune(trimmed)
	if len(runes) > maxSharedKBPGContentRunes {
		return string(runes[:maxSharedKBPGContentRunes])
	}
	return trimmed
}

func (s *Server) upsertSharedKBDocumentContent(ctx context.Context, storageKey, contentText string) {
	if s == nil || s.db == nil || s.db.Pool == nil {
		return
	}
	key := strings.TrimSpace(storageKey)
	normalized := normalizeSharedKBContentText(contentText)
	if key == "" || normalized == "" {
		return
	}
	payload, err := json.Marshal(map[string]string{"content": normalized})
	if err != nil {
		return
	}
	_, _ = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.plaza_kv (ns, key, value_json, updated_at)
		 VALUES ($1, $2, $3::jsonb, NOW())
		 ON CONFLICT (ns, key) DO UPDATE SET value_json = EXCLUDED.value_json, updated_at = NOW()`,
		sharedKBDocContentKVNS, key, string(payload),
	)
}

func (s *Server) deleteSharedKBDocumentContents(ctx context.Context, storageKeys []string) {
	if s == nil || s.db == nil || s.db.Pool == nil || len(storageKeys) == 0 {
		return
	}
	_, _ = s.db.Pool.Exec(ctx,
		`DELETE FROM cp.plaza_kv WHERE ns = $1 AND key = ANY($2)`,
		sharedKBDocContentKVNS, storageKeys,
	)
}

var allowedSharedKBExtensions = map[string]bool{
	".md":   true,
	".txt":  true,
	".json": true,
	".csv":  true,
	".yaml": true,
	".yml":  true,
}

var (
	tplSecretAssignPattern = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?key|secret[_-]?key|password|passwd|client[_-]?secret|app[_-]?secret|authorization)\s*[:=]\s*['"]?[A-Za-z0-9._\-+/=]{6,}`)
	tplPrivateKeyPattern   = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	tplGitHubTokenPattern  = regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`)
	tplSlackTokenPattern   = regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9\-]{10,}`)
	safeStorageKeyPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-]{1,180}$`)
)

type templateKBActor struct {
	UserID     string
	Department string
	Tier       string // admin | bot_admin | member | viewer
	Roles      []string
}

type BotTemplateDTO struct {
	ID                      string         `json:"id"`
	Name                    string         `json:"name"`
	Summary                 string         `json:"summary"`
	ScopeType               string         `json:"scopeType"`
	Department              string         `json:"department"`
	SystemPrompt            string         `json:"systemPrompt"`
	CommunicationRules      string         `json:"communicationRules"`
	SuggestedRoutines       []any          `json:"suggestedRoutines"`
	RecommendedModelID      string         `json:"recommendedModelId"`
	RecommendedModelParams  map[string]any `json:"recommendedModelParams"`
	RecommendedConnectorIDs []string       `json:"recommendedConnectorIds"`
	SourceAgentID           string         `json:"sourceAgentId"`
	Status                  string         `json:"status"`
	CreatedBy               string         `json:"createdBy"`
	UpdatedBy               string         `json:"updatedBy"`
	CreatedAt               string         `json:"createdAt"`
	UpdatedAt               string         `json:"updatedAt"`
}

type SharedKnowledgeBaseDTO struct {
	ID            string                      `json:"id"`
	Name          string                      `json:"name"`
	Description   string                      `json:"description"`
	ScopeType     string                      `json:"scopeType"`
	Department    string                      `json:"department"`
	Status        string                      `json:"status"`
	DocumentCount int                         `json:"documentCount"`
	Documents     []SharedKnowledgeDocumentDTO `json:"documents,omitempty"`
	CreatedBy     string                      `json:"createdBy"`
	UpdatedBy     string                      `json:"updatedBy"`
	CreatedAt     string                      `json:"createdAt"`
	UpdatedAt     string                      `json:"updatedAt"`
}

type SharedKnowledgeDocumentDTO struct {
	ID           string `json:"id"`
	KBID         string `json:"kbId"`
	OriginalName string `json:"originalName"`
	StorageKey   string `json:"storageKey"`
	SizeBytes    int64  `json:"sizeBytes"`
	SHA256       string `json:"sha256"`
	UploadedBy   string `json:"uploadedBy"`
	CreatedAt    string `json:"createdAt"`
}

type BotKnowledgeBindingDTO struct {
	AgentID   string                 `json:"agentId"`
	KBID      string                 `json:"kbId"`
	BoundBy   string                 `json:"boundBy"`
	CreatedAt string                 `json:"createdAt"`
	KB        SharedKnowledgeBaseDTO `json:"kb"`
}

func (s *Server) registerTemplatesKBRoutes(p *gin.RouterGroup) {
	// Bot Templates
	p.GET("/bot-templates", s.plazaListBotTemplates)
	p.GET("/bot-templates/:id", s.plazaGetBotTemplate)
	p.POST("/bot-templates", s.plazaCreateBotTemplate)
	p.PUT("/bot-templates/:id", s.plazaUpdateBotTemplate)
	p.PATCH("/bot-templates/:id/status", s.plazaPatchBotTemplateStatus)
	p.DELETE("/bot-templates/:id", s.plazaDeleteBotTemplate)

	// Shared Knowledge Bases
	p.GET("/shared-kb", s.plazaListSharedKBs)
	p.GET("/shared-kb/:id", s.plazaGetSharedKB)
	p.POST("/shared-kb", s.plazaCreateSharedKB)
	p.PUT("/shared-kb/:id", s.plazaUpdateSharedKB)
	p.DELETE("/shared-kb/:id", s.plazaDeleteSharedKB)

	// Shared KB Documents metadata
	p.GET("/shared-kb/:id/documents", s.plazaListSharedKBDocuments)
	p.GET("/shared-kb/:id/documents/:docId", s.plazaGetSharedKBDocument)
	p.POST("/shared-kb/:id/documents", s.plazaCreateSharedKBDocument)
	p.DELETE("/shared-kb/:id/documents/:docId", s.plazaDeleteSharedKBDocument)

	// Bot <-> Shared KB bindings
	p.GET("/bots/:agentId/shared-kb", s.plazaListBotSharedKBs)
	p.POST("/bots/:agentId/shared-kb", s.plazaBindBotSharedKB)
	p.DELETE("/bots/:agentId/shared-kb/:kbId", s.plazaUnbindBotSharedKB)
}

// ValidateTemplateNoSecrets recursively checks arbitrary JSON payloads for secret/credential keys or values.
func ValidateTemplateNoSecrets(v any, path string) error {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		if containsSecretValue(x) {
			return fmt.Errorf("字段 %s 包含疑似密钥或个人凭证，模板禁止保存敏感凭证", path)
		}
		return nil
	case map[string]any:
		for k, val := range x {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if isSensitiveAuditKey(k, val) {
				return fmt.Errorf("字段 %s 为敏感凭证键名，模板禁止保存任何密钥或个人凭证", childPath)
			}
			if err := ValidateTemplateNoSecrets(val, childPath); err != nil {
				return err
			}
		}
		return nil
	case []any:
		for i, item := range x {
			childPath := fmt.Sprintf("%s[%d]", path, i)
			if err := ValidateTemplateNoSecrets(item, childPath); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

func containsSecretValue(s string) bool {
	if strings.TrimSpace(s) == "" {
		return false
	}
	if auditBearerPattern.MatchString(s) ||
		auditSKKeyPattern.MatchString(s) ||
		tplSecretAssignPattern.MatchString(s) ||
		tplPrivateKeyPattern.MatchString(s) ||
		tplGitHubTokenPattern.MatchString(s) ||
		tplSlackTokenPattern.MatchString(s) {
		return true
	}
	return false
}

func (s *Server) resolveTemplateKBActor(ctx context.Context, c *gin.Context, bodyActor string) (templateKBActor, int, error) {
	actorID := strings.TrimSpace(s.resolvePlazaAuditActor(c, bodyActor))
	if actorID == "" {
		return templateKBActor{}, http.StatusUnauthorized, errors.New("未认证或缺少操作人身份")
	}

	var dept string
	if s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
		_ = s.db.Pool.QueryRow(ctx,
			`SELECT COALESCE(department, '') FROM cp.enterprise_user_profiles WHERE user_id = $1`,
			actorID,
		).Scan(&dept)
		dept = strings.TrimSpace(dept)
	}

	// Query raw roles directly so an explicit "viewer"-only user is honored accurately.
	_, isPlatformAdmin, _, _, err := queryPlatformUserInfo(ctx, s.db.Pool, actorID)
	if err != nil {
		return templateKBActor{}, http.StatusInternalServerError, err
	}
	rawRoles := map[string]bool{}
	if s.pgTableExists(ctx, "cp.enterprise_user_roles") {
		rows, err := s.db.Pool.Query(ctx, `SELECT role FROM cp.enterprise_user_roles WHERE user_id = $1`, actorID)
		if err != nil {
			return templateKBActor{}, http.StatusInternalServerError, err
		}
		for rows.Next() {
			var r string
			if err := rows.Scan(&r); err == nil {
				r = strings.TrimSpace(r)
				if r != "" {
					rawRoles[r] = true
				}
			}
		}
		rows.Close()
	}

	tier := "member"
	rolesList := []string{}
	if isPlatformAdmin || rawRoles["admin"] {
		tier = "admin"
	} else if rawRoles["bot_admin"] {
		tier = "bot_admin"
	} else if rawRoles["viewer"] && !rawRoles["member"] && !rawRoles["reviewer"] {
		tier = "viewer"
	}
	for r := range rawRoles {
		rolesList = append(rolesList, r)
	}
	if len(rolesList) == 0 {
		rolesList = []string{tier}
	}

	return templateKBActor{
		UserID:     actorID,
		Department: dept,
		Tier:       tier,
		Roles:      rolesList,
	}, http.StatusOK, nil
}

// --- Template RBAC helpers ---

func canReadTemplate(actor templateKBActor, t BotTemplateDTO) bool {
	if actor.Tier == "admin" {
		return true
	}
	switch t.ScopeType {
	case "public":
		return t.Status == "active"
	case "department":
		if actor.Department == "" || t.Department != actor.Department {
			return false
		}
		if actor.Tier == "bot_admin" {
			return true
		}
		return t.Status == "active"
	case "personal":
		return t.CreatedBy == actor.UserID
	default:
		return false
	}
}

func canWriteTemplateScope(actor templateKBActor, scopeType, department, ownerUserID string) (bool, string) {
	if actor.Tier == "viewer" {
		return false, "只读成员（viewer）无权创建或修改模板"
	}
	switch scopeType {
	case "public":
		if actor.Tier != "admin" {
			return false, "仅超级管理员（admin）可管理全企业公共模板"
		}
		return true, ""
	case "department":
		if actor.Tier == "admin" {
			return true, ""
		}
		if actor.Tier == "bot_admin" {
			if actor.Department == "" {
				return false, "当前账号未配置所属部门，无法管理部门级模板"
			}
			if department != "" && department != actor.Department {
				return false, "Bot 管理员仅可管理本部门模板"
			}
			return true, ""
		}
		return false, "仅超级管理员或本部门 Bot 管理员可管理部门级模板"
	case "personal":
		if ownerUserID != "" && ownerUserID != actor.UserID && actor.Tier != "admin" {
			return false, "仅可管理本人创建的个人模板"
		}
		return true, ""
	default:
		return false, "无效的模板作用域"
	}
}

// --- Shared KB RBAC helpers ---

func canReadSharedKB(actor templateKBActor, kb SharedKnowledgeBaseDTO) bool {
	if actor.Tier == "admin" {
		return true
	}
	if kb.Status != "active" && actor.Tier != "bot_admin" {
		return false
	}
	switch kb.ScopeType {
	case "public":
		return kb.Status == "active"
	case "department":
		if actor.Department == "" || kb.Department != actor.Department {
			return false
		}
		if actor.Tier == "bot_admin" {
			return true
		}
		return kb.Status == "active"
	default:
		return false
	}
}

func canWriteSharedKBScope(actor templateKBActor, scopeType, department string) (bool, string) {
	if actor.Tier == "viewer" || actor.Tier == "member" {
		return false, "仅管理员可管理共享资料库及文档"
	}
	switch scopeType {
	case "public":
		if actor.Tier != "admin" {
			return false, "仅超级管理员（admin）可管理全企业公共资料库"
		}
		return true, ""
	case "department":
		if actor.Tier == "admin" {
			return true, ""
		}
		if actor.Tier == "bot_admin" {
			if actor.Department == "" {
				return false, "当前账号未配置所属部门，无法管理部门资料库"
			}
			if department != "" && department != actor.Department {
				return false, "Bot 管理员仅可管理本部门共享资料库"
			}
			return true, ""
		}
		return false, "没有权限管理该部门共享资料库"
	default:
		return false, "无效的资料库作用域"
	}
}

func scanBotTemplate(row pgx.Row) (BotTemplateDTO, error) {
	var t BotTemplateDTO
	var routinesRaw, paramsRaw, connRaw []byte
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&t.ID, &t.Name, &t.Summary, &t.ScopeType, &t.Department,
		&t.SystemPrompt, &t.CommunicationRules,
		&routinesRaw, &t.RecommendedModelID, &paramsRaw, &connRaw,
		&t.SourceAgentID, &t.Status, &t.CreatedBy, &t.UpdatedBy,
		&createdAt, &updatedAt,
	)
	if err != nil {
		return t, err
	}
	t.SuggestedRoutines = []any{}
	if len(routinesRaw) > 0 {
		_ = json.Unmarshal(routinesRaw, &t.SuggestedRoutines)
		if t.SuggestedRoutines == nil {
			t.SuggestedRoutines = []any{}
		}
	}
	t.RecommendedModelParams = map[string]any{}
	if len(paramsRaw) > 0 {
		_ = json.Unmarshal(paramsRaw, &t.RecommendedModelParams)
		if t.RecommendedModelParams == nil {
			t.RecommendedModelParams = map[string]any{}
		}
	}
	t.RecommendedConnectorIDs = []string{}
	if len(connRaw) > 0 {
		_ = json.Unmarshal(connRaw, &t.RecommendedConnectorIDs)
		if t.RecommendedConnectorIDs == nil {
			t.RecommendedConnectorIDs = []string{}
		}
	}
	t.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	t.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return t, nil
}

func (s *Server) queryBotTemplateByID(ctx context.Context, id string) (BotTemplateDTO, error) {
	return scanBotTemplate(s.db.Pool.QueryRow(ctx,
		`SELECT id, name, summary, scope_type, department,
		        system_prompt, communication_rules,
		        suggested_routines_json, recommended_model_id,
		        recommended_model_params, recommended_connector_ids,
		        source_agent_id, status, created_by, updated_by,
		        created_at, updated_at
		   FROM cp.bot_templates
		  WHERE id = $1`, id))
}

func (s *Server) plazaListBotTemplates(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	scopeFilter := strings.TrimSpace(c.Query("scope"))
	rows, err := s.db.Pool.Query(ctx,
		`SELECT id, name, summary, scope_type, department,
		        system_prompt, communication_rules,
		        suggested_routines_json, recommended_model_id,
		        recommended_model_params, recommended_connector_ids,
		        source_agent_id, status, created_by, updated_by,
		        created_at, updated_at
		   FROM cp.bot_templates
		  ORDER BY updated_at DESC, created_at DESC`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []BotTemplateDTO{}
	for rows.Next() {
		t, err := scanBotTemplate(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !canReadTemplate(actor, t) {
			continue
		}
		if scopeFilter != "" && scopeFilter != "all" && t.ScopeType != scopeFilter {
			continue
		}
		items = append(items, t)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "actorTier": actor.Tier, "actorDepartment": actor.Department})
}

func (s *Server) plazaGetBotTemplate(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	tpl, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "模板不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canReadTemplate(actor, tpl) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看该模板"})
		return
	}
	c.JSON(http.StatusOK, tpl)
}

func decodeRawJSONBody(c *gin.Context) (map[string]any, []byte, error) {
	raw, err := c.GetRawData()
	if err != nil {
		return nil, nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, []byte("{}"), nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}
	return m, raw, nil
}

type upsertBotTemplateReq struct {
	ActorUserID             string         `json:"actorUserId"`
	Name                    string         `json:"name"`
	Summary                 string         `json:"summary"`
	ScopeType               string         `json:"scopeType"`
	Department              string         `json:"department"`
	SystemPrompt            string         `json:"systemPrompt"`
	CommunicationRules      string         `json:"communicationRules"`
	SuggestedRoutines       []any          `json:"suggestedRoutines"`
	RecommendedModelID      string         `json:"recommendedModelId"`
	RecommendedModelParams  map[string]any `json:"recommendedModelParams"`
	RecommendedConnectorIDs []string       `json:"recommendedConnectorIds"`
	SourceAgentID           string         `json:"sourceAgentId"`
	Status                  string         `json:"status"`
}

func (s *Server) plazaCreateBotTemplate(c *gin.Context) {
	ctx := c.Request.Context()
	rawMap, rawBytes, err := decodeRawJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求 JSON 格式错误"})
		return
	}
	var req upsertBotTemplateReq
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}

	if err := ValidateTemplateNoSecrets(rawMap, ""); err != nil {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.create", "bot_template", "", "denied", "api", map[string]any{
			"reason": "secret_detected",
			"detail": err.Error(),
		})
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "模板名称不能为空"})
		return
	}
	scopeType := strings.TrimSpace(req.ScopeType)
	if scopeType == "" {
		scopeType = "personal"
	}
	dept := strings.TrimSpace(req.Department)
	if scopeType == "department" && dept == "" {
		dept = actor.Department
	}
	if scopeType != "department" {
		dept = ""
	}
	if ok, reason := canWriteTemplateScope(actor, scopeType, dept, actor.UserID); !ok {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.create", "bot_template", "", "denied", "api", map[string]any{
			"scopeType": scopeType, "department": dept, "reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	if scopeType == "department" && dept == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "部门级模板必须指定部门"})
		return
	}

	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的模板状态"})
		return
	}

	id := "tpl_" + plazaNewID()[:16]
	routinesJSON := plazaMarshalJSON(req.SuggestedRoutines, "[]")
	paramsJSON := plazaMarshalJSON(req.RecommendedModelParams, "{}")
	connJSON := plazaMarshalJSON(req.RecommendedConnectorIDs, "[]")

	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.bot_templates (
		    id, name, summary, scope_type, department,
		    system_prompt, communication_rules,
		    suggested_routines_json, recommended_model_id,
		    recommended_model_params, recommended_connector_ids,
		    source_agent_id, status, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10::jsonb,$11::jsonb,$12,$13,$14,$14)`,
		id, name, strings.TrimSpace(req.Summary), scopeType, dept,
		req.SystemPrompt, req.CommunicationRules,
		string(routinesJSON), strings.TrimSpace(req.RecommendedModelID),
		string(paramsJSON), string(connJSON),
		strings.TrimSpace(req.SourceAgentID), status, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	created, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_template.create", "bot_template", id, "success", "api", map[string]any{
		"name": name, "scopeType": scopeType, "department": dept, "sourceAgentId": req.SourceAgentID,
	})
	c.JSON(http.StatusCreated, created)
}

func (s *Server) plazaUpdateBotTemplate(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	rawMap, rawBytes, err := decodeRawJSONBody(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求 JSON 格式错误"})
		return
	}
	var req upsertBotTemplateReq
	if err := json.Unmarshal(rawBytes, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	if err := ValidateTemplateNoSecrets(rawMap, ""); err != nil {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.update", "bot_template", id, "denied", "api", map[string]any{
			"reason": "secret_detected", "detail": err.Error(),
		})
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "模板不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteTemplateScope(actor, existing.ScopeType, existing.Department, existing.CreatedBy); !ok {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.update", "bot_template", id, "denied", "api", map[string]any{
			"reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	scopeType := strings.TrimSpace(req.ScopeType)
	if scopeType == "" {
		scopeType = existing.ScopeType
	}
	dept := strings.TrimSpace(req.Department)
	if scopeType == "department" && dept == "" {
		dept = existing.Department
		if dept == "" {
			dept = actor.Department
		}
	}
	if scopeType != "department" {
		dept = ""
	}
	if ok, reason := canWriteTemplateScope(actor, scopeType, dept, existing.CreatedBy); !ok {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.update", "bot_template", id, "denied", "api", map[string]any{
			"scopeType": scopeType, "department": dept, "reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = existing.Status
	}
	if status != "active" && status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的模板状态"})
		return
	}

	routines := existing.SuggestedRoutines
	if req.SuggestedRoutines != nil {
		routines = req.SuggestedRoutines
	}
	params := existing.RecommendedModelParams
	if req.RecommendedModelParams != nil {
		params = req.RecommendedModelParams
	}
	conns := existing.RecommendedConnectorIDs
	if req.RecommendedConnectorIDs != nil {
		conns = req.RecommendedConnectorIDs
	}

	_, err = s.db.Pool.Exec(ctx,
		`UPDATE cp.bot_templates
		    SET name = $2, summary = $3, scope_type = $4, department = $5,
		        system_prompt = $6, communication_rules = $7,
		        suggested_routines_json = $8::jsonb, recommended_model_id = $9,
		        recommended_model_params = $10::jsonb, recommended_connector_ids = $11::jsonb,
		        status = $12, updated_by = $13, updated_at = NOW()
		  WHERE id = $1`,
		id, name, strings.TrimSpace(req.Summary), scopeType, dept,
		req.SystemPrompt, req.CommunicationRules,
		string(plazaMarshalJSON(routines, "[]")), strings.TrimSpace(req.RecommendedModelID),
		string(plazaMarshalJSON(params, "{}")), string(plazaMarshalJSON(conns, "[]")),
		status, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_template.update", "bot_template", id, "success", "api", map[string]any{
		"name": name, "scopeType": scopeType, "department": dept, "status": status,
	})
	c.JSON(http.StatusOK, updated)
}

func (s *Server) plazaPatchBotTemplateStatus(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	var req struct {
		ActorUserID string `json:"actorUserId"`
		Status      string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	status := strings.TrimSpace(req.Status)
	if status != "active" && status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status 必须为 active 或 disabled"})
		return
	}
	existing, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "模板不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteTemplateScope(actor, existing.ScopeType, existing.Department, existing.CreatedBy); !ok {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.status", "bot_template", id, "denied", "api", map[string]any{
			"status": status, "reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	_, err = s.db.Pool.Exec(ctx,
		`UPDATE cp.bot_templates SET status = $2, updated_by = $3, updated_at = NOW() WHERE id = $1`,
		id, status, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_template.status", "bot_template", id, "success", "api", map[string]any{
		"name": existing.Name, "status": status,
	})
	c.JSON(http.StatusOK, updated)
}

func (s *Server) plazaDeleteBotTemplate(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.queryBotTemplateByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "模板不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteTemplateScope(actor, existing.ScopeType, existing.Department, existing.CreatedBy); !ok {
		s.recordAuditFromContext(c, actor.UserID, "bot_template.delete", "bot_template", id, "denied", "api", map[string]any{
			"reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.bot_templates WHERE id = $1`, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_template.delete", "bot_template", id, "success", "api", map[string]any{
		"name": existing.Name, "scopeType": existing.ScopeType,
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id})
}

// ---------- Shared Knowledge Bases ----------

func (s *Server) querySharedKBByID(ctx context.Context, id string) (SharedKnowledgeBaseDTO, error) {
	var kb SharedKnowledgeBaseDTO
	var createdAt, updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx,
		`SELECT k.id, k.name, k.description, k.scope_type, k.department, k.status,
		        (SELECT COUNT(*) FROM cp.shared_knowledge_documents d WHERE d.kb_id = k.id) AS doc_count,
		        k.created_by, k.updated_by, k.created_at, k.updated_at
		   FROM cp.shared_knowledge_bases k
		  WHERE k.id = $1`, id,
	).Scan(
		&kb.ID, &kb.Name, &kb.Description, &kb.ScopeType, &kb.Department, &kb.Status,
		&kb.DocumentCount, &kb.CreatedBy, &kb.UpdatedBy, &createdAt, &updatedAt,
	)
	if err != nil {
		return kb, err
	}
	kb.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	kb.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return kb, nil
}

func (s *Server) querySharedKBDocuments(ctx context.Context, kbID string) ([]SharedKnowledgeDocumentDTO, error) {
	rows, err := s.db.Pool.Query(ctx,
		`SELECT id, kb_id, original_name, storage_key, size_bytes, sha256, uploaded_by, created_at
		   FROM cp.shared_knowledge_documents
		  WHERE kb_id = $1
		  ORDER BY created_at DESC`, kbID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	docs := []SharedKnowledgeDocumentDTO{}
	for rows.Next() {
		var d SharedKnowledgeDocumentDTO
		var createdAt time.Time
		if err := rows.Scan(&d.ID, &d.KBID, &d.OriginalName, &d.StorageKey, &d.SizeBytes, &d.SHA256, &d.UploadedBy, &createdAt); err != nil {
			return nil, err
		}
		d.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		docs = append(docs, d)
	}
	return docs, nil
}

func (s *Server) plazaListSharedKBs(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	scopeFilter := strings.TrimSpace(c.Query("scope"))
	rows, err := s.db.Pool.Query(ctx,
		`SELECT k.id, k.name, k.description, k.scope_type, k.department, k.status,
		        (SELECT COUNT(*) FROM cp.shared_knowledge_documents d WHERE d.kb_id = k.id) AS doc_count,
		        k.created_by, k.updated_by, k.created_at, k.updated_at
		   FROM cp.shared_knowledge_bases k
		  ORDER BY k.updated_at DESC, k.created_at DESC`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []SharedKnowledgeBaseDTO{}
	for rows.Next() {
		var kb SharedKnowledgeBaseDTO
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&kb.ID, &kb.Name, &kb.Description, &kb.ScopeType, &kb.Department, &kb.Status,
			&kb.DocumentCount, &kb.CreatedBy, &kb.UpdatedBy, &createdAt, &updatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		kb.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		kb.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		if !canReadSharedKB(actor, kb) {
			continue
		}
		if scopeFilter != "" && scopeFilter != "all" && kb.ScopeType != scopeFilter {
			continue
		}
		items = append(items, kb)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "actorTier": actor.Tier, "actorDepartment": actor.Department})
}

func (s *Server) plazaGetSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	kb, err := s.querySharedKBByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canReadSharedKB(actor, kb) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该共享资料库"})
		return
	}
	docs, err := s.querySharedKBDocuments(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	kb.Documents = docs
	c.JSON(http.StatusOK, kb)
}

func (s *Server) plazaCreateSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	var req struct {
		ActorUserID string `json:"actorUserId"`
		Name        string `json:"name"`
		Description string `json:"description"`
		ScopeType   string `json:"scopeType"`
		Department  string `json:"department"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "资料库名称不能为空"})
		return
	}
	scopeType := strings.TrimSpace(req.ScopeType)
	if scopeType == "" {
		scopeType = "department"
	}
	dept := strings.TrimSpace(req.Department)
	if scopeType == "department" && dept == "" {
		dept = actor.Department
	}
	if scopeType != "department" {
		dept = ""
	}
	if ok, reason := canWriteSharedKBScope(actor, scopeType, dept); !ok {
		s.recordAuditFromContext(c, actor.UserID, "shared_kb.create", "shared_kb", "", "denied", "api", map[string]any{
			"scopeType": scopeType, "department": dept, "reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	if scopeType == "department" && dept == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "部门共享资料库必须指定部门"})
		return
	}
	id := "kb_" + plazaNewID()[:16]
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.shared_knowledge_bases (id, name, description, scope_type, department, status, created_by, updated_by)
		 VALUES ($1,$2,$3,$4,$5,'active',$6,$6)`,
		id, name, strings.TrimSpace(req.Description), scopeType, dept, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	kb, err := s.querySharedKBByID(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "shared_kb.create", "shared_kb", id, "success", "api", map[string]any{
		"name": name, "scopeType": scopeType, "department": dept,
	})
	c.JSON(http.StatusCreated, kb)
}

func (s *Server) plazaUpdateSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	var req struct {
		ActorUserID string `json:"actorUserId"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Status      string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.querySharedKBByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteSharedKBScope(actor, existing.ScopeType, existing.Department); !ok {
		s.recordAuditFromContext(c, actor.UserID, "shared_kb.update", "shared_kb", id, "denied", "api", map[string]any{
			"reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = existing.Name
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = existing.Status
	}
	if status != "active" && status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资料库状态"})
		return
	}
	_, err = s.db.Pool.Exec(ctx,
		`UPDATE cp.shared_knowledge_bases
		    SET name = $2, description = $3, status = $4, updated_by = $5, updated_at = NOW()
		  WHERE id = $1`,
		id, name, strings.TrimSpace(req.Description), status, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	updated, err := s.querySharedKBByID(ctx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "shared_kb.update", "shared_kb", id, "success", "api", map[string]any{
		"name": name, "status": status,
	})
	c.JSON(http.StatusOK, updated)
}

func (s *Server) plazaDeleteSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.querySharedKBByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteSharedKBScope(actor, existing.ScopeType, existing.Department); !ok {
		s.recordAuditFromContext(c, actor.UserID, "shared_kb.delete", "shared_kb", id, "denied", "api", map[string]any{
			"reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	docs, _ := s.querySharedKBDocuments(ctx, id)
	storageKeys := make([]string, 0, len(docs))
	for _, d := range docs {
		storageKeys = append(storageKeys, d.StorageKey)
	}
	if _, err := s.db.Pool.Exec(ctx, `DELETE FROM cp.shared_knowledge_bases WHERE id = $1`, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.deleteSharedKBDocumentContents(ctx, storageKeys)
	s.recordAuditFromContext(c, actor.UserID, "shared_kb.delete", "shared_kb", id, "success", "api", map[string]any{
		"name": existing.Name, "scopeType": existing.ScopeType, "deletedDocs": len(storageKeys),
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id, "storageKeys": storageKeys})
}

// ---------- Shared KB Documents ----------

func (s *Server) plazaListSharedKBDocuments(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	kbID := strings.TrimSpace(c.Param("id"))
	kb, err := s.querySharedKBByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canReadSharedKB(actor, kb) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看该资料库文档"})
		return
	}
	docs, err := s.querySharedKBDocuments(ctx, kbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": docs, "total": len(docs)})
}

func (s *Server) plazaGetSharedKBDocument(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	kbID := strings.TrimSpace(c.Param("id"))
	docID := strings.TrimSpace(c.Param("docId"))
	kb, err := s.querySharedKBByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canReadSharedKB(actor, kb) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看该资料库文档"})
		return
	}
	var d SharedKnowledgeDocumentDTO
	var createdAt time.Time
	err = s.db.Pool.QueryRow(ctx,
		`SELECT id, kb_id, original_name, storage_key, size_bytes, sha256, uploaded_by, created_at
		   FROM cp.shared_knowledge_documents
		  WHERE id = $1 AND kb_id = $2`, docID, kbID,
	).Scan(&d.ID, &d.KBID, &d.OriginalName, &d.StorageKey, &d.SizeBytes, &d.SHA256, &d.UploadedBy, &createdAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "文档不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	d.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	c.JSON(http.StatusOK, d)
}

func (s *Server) plazaCreateSharedKBDocument(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := strings.TrimSpace(c.Param("id"))
	var req struct {
		ActorUserID  string `json:"actorUserId"`
		OriginalName string `json:"originalName"`
		StorageKey   string `json:"storageKey"`
		SizeBytes    int64  `json:"sizeBytes"`
		SHA256       string `json:"sha256"`
		ContentText  string `json:"contentText"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	kb, err := s.querySharedKBByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteSharedKBScope(actor, kb.ScopeType, kb.Department); !ok {
		s.recordAuditFromContext(c, actor.UserID, "shared_kb.doc.create", "shared_kb_doc", kbID, "denied", "api", map[string]any{
			"reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	origName := filepath.Base(strings.TrimSpace(req.OriginalName))
	if origName == "" || origName == "." || origName == "/" || strings.Contains(req.OriginalName, "..") || strings.ContainsAny(req.OriginalName, "/\\") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法文件名（禁止路径穿越）"})
		return
	}
	ext := strings.ToLower(filepath.Ext(origName))
	if !allowedSharedKBExtensions[ext] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的文件后缀，仅支持 .md/.txt/.json/.csv/.yaml/.yml"})
		return
	}
	if req.SizeBytes < 0 || req.SizeBytes > maxSharedKBDocBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "单文件体积超过 5 MB 上限"})
		return
	}
	storageKey := strings.TrimSpace(req.StorageKey)
	if !safeStorageKeyPattern.MatchString(storageKey) || strings.Contains(storageKey, "..") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "非法 storageKey"})
		return
	}

	docID := "doc_" + plazaNewID()[:16]
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.shared_knowledge_documents (id, kb_id, original_name, storage_key, size_bytes, sha256, uploaded_by)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		docID, kbID, origName, storageKey, req.SizeBytes, strings.TrimSpace(req.SHA256), actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	_, _ = s.db.Pool.Exec(ctx, `UPDATE cp.shared_knowledge_bases SET updated_at = NOW(), updated_by = $2 WHERE id = $1`, kbID, actor.UserID)
	s.upsertSharedKBDocumentContent(ctx, storageKey, req.ContentText)

	var d SharedKnowledgeDocumentDTO
	var createdAt time.Time
	_ = s.db.Pool.QueryRow(ctx,
		`SELECT id, kb_id, original_name, storage_key, size_bytes, sha256, uploaded_by, created_at
		   FROM cp.shared_knowledge_documents WHERE id = $1`, docID,
	).Scan(&d.ID, &d.KBID, &d.OriginalName, &d.StorageKey, &d.SizeBytes, &d.SHA256, &d.UploadedBy, &createdAt)
	d.CreatedAt = createdAt.UTC().Format(time.RFC3339)

	s.recordAuditFromContext(c, actor.UserID, "shared_kb.doc.create", "shared_kb_doc", docID, "success", "api", map[string]any{
		"kbId": kbID, "originalName": origName, "sizeBytes": req.SizeBytes,
	})
	c.JSON(http.StatusCreated, d)
}

func (s *Server) plazaDeleteSharedKBDocument(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := strings.TrimSpace(c.Param("id"))
	docID := strings.TrimSpace(c.Param("docId"))
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	kb, err := s.querySharedKBByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if ok, reason := canWriteSharedKBScope(actor, kb.ScopeType, kb.Department); !ok {
		s.recordAuditFromContext(c, actor.UserID, "shared_kb.doc.delete", "shared_kb_doc", docID, "denied", "api", map[string]any{
			"kbId": kbID, "reason": reason,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": reason})
		return
	}
	var storageKey, origName string
	err = s.db.Pool.QueryRow(ctx,
		`DELETE FROM cp.shared_knowledge_documents WHERE id = $1 AND kb_id = $2 RETURNING storage_key, original_name`,
		docID, kbID,
	).Scan(&storageKey, &origName)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "文档不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.deleteSharedKBDocumentContents(ctx, []string{storageKey})
	s.recordAuditFromContext(c, actor.UserID, "shared_kb.doc.delete", "shared_kb_doc", docID, "success", "api", map[string]any{
		"kbId": kbID, "originalName": origName,
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": docID, "kbId": kbID, "storageKey": storageKey})
}

// ---------- Bot <-> Shared KB Bindings ----------

func (s *Server) plazaListBotSharedKBs(c *gin.Context) {
	ctx := c.Request.Context()
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	agentID := strings.TrimSpace(c.Param("agentId"))
	includeDocs := strings.TrimSpace(c.Query("includeDocs")) == "1" || strings.TrimSpace(c.Query("includeDocs")) == "true"

	rows, err := s.db.Pool.Query(ctx,
		`SELECT b.agent_id, b.kb_id, b.bound_by, b.created_at,
		        k.name, k.description, k.scope_type, k.department, k.status,
		        (SELECT COUNT(*) FROM cp.shared_knowledge_documents d WHERE d.kb_id = k.id) AS doc_count,
		        k.created_by, k.updated_by, k.created_at, k.updated_at
		   FROM cp.bot_knowledge_bindings b
		   JOIN cp.shared_knowledge_bases k ON k.id = b.kb_id
		  WHERE b.agent_id = $1
		  ORDER BY b.created_at DESC`, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []BotKnowledgeBindingDTO{}
	for rows.Next() {
		var b BotKnowledgeBindingDTO
		var boundAt, kbCreated, kbUpdated time.Time
		if err := rows.Scan(
			&b.AgentID, &b.KBID, &b.BoundBy, &boundAt,
			&b.KB.Name, &b.KB.Description, &b.KB.ScopeType, &b.KB.Department, &b.KB.Status,
			&b.KB.DocumentCount, &b.KB.CreatedBy, &b.KB.UpdatedBy, &kbCreated, &kbUpdated,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		b.KB.ID = b.KBID
		b.CreatedAt = boundAt.UTC().Format(time.RFC3339)
		b.KB.CreatedAt = kbCreated.UTC().Format(time.RFC3339)
		b.KB.UpdatedAt = kbUpdated.UTC().Format(time.RFC3339)
		if !canReadSharedKB(actor, b.KB) {
			continue
		}
		if includeDocs {
			docs, err := s.querySharedKBDocuments(ctx, b.KBID)
			if err == nil {
				b.KB.Documents = docs
			}
		}
		items = append(items, b)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (s *Server) plazaBindBotSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	agentID := strings.TrimSpace(c.Param("agentId"))
	var req struct {
		ActorUserID string `json:"actorUserId"`
		KBID        string `json:"kbId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数解析失败"})
		return
	}
	actor, code, err := s.resolveTemplateKBActor(ctx, c, req.ActorUserID)
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	if actor.Tier == "viewer" {
		s.recordAuditFromContext(c, actor.UserID, "bot_kb.bind", "bot_kb_binding", agentID, "denied", "api", map[string]any{
			"kbId": req.KBID, "reason": "viewer_read_only",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "只读成员（viewer）无权为 Bot 挂载共享资料库"})
		return
	}
	kbID := strings.TrimSpace(req.KBID)
	if kbID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kbId 不能为空"})
		return
	}
	kb, err := s.querySharedKBByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "共享资料库不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !canReadSharedKB(actor, kb) || kb.Status != "active" {
		s.recordAuditFromContext(c, actor.UserID, "bot_kb.bind", "bot_kb_binding", agentID, "denied", "api", map[string]any{
			"kbId": kbID, "reason": "kb_not_visible_or_inactive",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "无权挂载该共享资料库或资料库已停用"})
		return
	}
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.bot_knowledge_bindings (agent_id, kb_id, bound_by)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (agent_id, kb_id) DO NOTHING`,
		agentID, kbID, actor.UserID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_kb.bind", "bot_kb_binding", agentID, "success", "api", map[string]any{
		"agentId": agentID, "kbId": kbID, "kbName": kb.Name,
	})
	c.JSON(http.StatusCreated, gin.H{"agentId": agentID, "kbId": kbID, "boundBy": actor.UserID, "kb": kb})
}

func (s *Server) plazaUnbindBotSharedKB(c *gin.Context) {
	ctx := c.Request.Context()
	agentID := strings.TrimSpace(c.Param("agentId"))
	kbID := strings.TrimSpace(c.Param("kbId"))
	actor, code, err := s.resolveTemplateKBActor(ctx, c, "")
	if err != nil {
		c.JSON(code, gin.H{"error": err.Error()})
		return
	}
	if actor.Tier == "viewer" {
		s.recordAuditFromContext(c, actor.UserID, "bot_kb.unbind", "bot_kb_binding", agentID, "denied", "api", map[string]any{
			"kbId": kbID, "reason": "viewer_read_only",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "只读成员（viewer）无权解绑共享资料库"})
		return
	}
	_, err = s.db.Pool.Exec(ctx,
		`DELETE FROM cp.bot_knowledge_bindings WHERE agent_id = $1 AND kb_id = $2`,
		agentID, kbID,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "bot_kb.unbind", "bot_kb_binding", agentID, "success", "api", map[string]any{
		"agentId": agentID, "kbId": kbID,
	})
	c.JSON(http.StatusOK, gin.H{"unbound": true, "agentId": agentID, "kbId": kbID})
}
