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
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const connectorSecretMask = "********"

const connectorMarketplaceMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.connector_templates (
    template_id                TEXT PRIMARY KEY,
    name                       TEXT NOT NULL,
    description                TEXT NOT NULL DEFAULT '',
    icon                       TEXT NOT NULL DEFAULT '',
    category                   TEXT NOT NULL DEFAULT 'general',
    transport                  TEXT NOT NULL,
    url_template               TEXT NOT NULL,
    headers_template_json      TEXT NOT NULL DEFAULT '{}',
    query_params_template_json TEXT NOT NULL DEFAULT '{}',
    params_schema_json         TEXT NOT NULL DEFAULT '[]',
    allowed_scopes_json        TEXT NOT NULL DEFAULT '[]',
    auth_config_json           TEXT NOT NULL DEFAULT '{}',
    builtin                    BOOLEAN NOT NULL DEFAULT false,
    published                  BOOLEAN NOT NULL DEFAULT true,
    created_by                 TEXT NOT NULL DEFAULT '',
    created_at                 BIGINT NOT NULL,
    updated_at                 BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS cp.bot_connector_bindings (
    binding_id         TEXT PRIMARY KEY,
    owner_id           TEXT NOT NULL,
    agent_id           TEXT NOT NULL,
    template_id        TEXT NOT NULL,
    server_name        TEXT NOT NULL,
    enabled            BOOLEAN NOT NULL DEFAULT true,
    params_json        TEXT NOT NULL DEFAULT '{}',
    secrets_ciphertext BYTEA,
    created_at         BIGINT NOT NULL,
    updated_at         BIGINT NOT NULL,
    UNIQUE (owner_id, agent_id, server_name)
);

CREATE INDEX IF NOT EXISTS idx_bot_connector_bindings_owner_agent
    ON cp.bot_connector_bindings (owner_id, agent_id);

CREATE TABLE IF NOT EXISTS cp.agent_creator_meta (
    owner_id   TEXT NOT NULL,
    agent_id   TEXT NOT NULL,
    created_by TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (owner_id, agent_id)
);

ALTER TABLE cp.connector_templates ADD COLUMN IF NOT EXISTS allowed_scopes_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE cp.connector_templates ADD COLUMN IF NOT EXISTS auth_config_json TEXT NOT NULL DEFAULT '{}';
`

var (
	connectorTemplateIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	connectorParamKeyPattern   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	connectorPlaceholderRe     = regexp.MustCompile(`{{s*([A-Za-z][A-Za-z0-9_-]{0,63})s*}}`)
)

type ConnectorParamSchema struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	Type         string `json:"type"`
	Required     bool   `json:"required"`
	Secret       bool   `json:"secret"`
	Placeholder  string `json:"placeholder"`
	DefaultValue string `json:"defaultValue"`
}

type connectorTemplateRow struct {
	TemplateID          string
	Name                string
	Description         string
	Icon                string
	Category            string
	Transport           string
	URLTemplate         string
	HeadersTemplate     map[string]string
	QueryParamsTemplate map[string]string
	ParamsSchema        []ConnectorParamSchema
	AllowedScopes       []string
	AuthConfig          ConnectorAuthConfig
	Builtin             bool
	Published           bool
	CreatedBy           string
	CreatedAt           int64
	UpdatedAt           int64
}

var (
	connectorAuthSchemeRe   = regexp.MustCompile(`(?i)^\s*(bearer|basic|token)\s+(.+)$`)
	connectorMaskedSchemeRe = regexp.MustCompile(`(?i)^\s*(bearer|basic|token)\s+\*{4,}\s*$`)
)

func isSensitiveConnectorHeaderKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"authorization",
		"proxy-authorization",
		"x-api-key",
		"api-key",
		"apikey",
		"api_key",
		"token",
		"secret",
		"password",
		"passwd",
		"cookie",
		"credential",
		"x-auth",
		"x-access",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func isPlaceholderOnlyConnectorValue(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	stripped := strings.TrimSpace(connectorPlaceholderRe.ReplaceAllString(trimmed, ""))
	return stripped == ""
}

func isMaskedConnectorHeaderValue(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "****" {
		return true
	}
	return connectorMaskedSchemeRe.MatchString(trimmed)
}

func maskConnectorHeaderValue(key, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return raw
	}
	if m := connectorAuthSchemeRe.FindStringSubmatch(trimmed); len(m) == 3 {
		scheme := m[1]
		rest := strings.TrimSpace(m[2])
		if isPlaceholderOnlyConnectorValue(rest) {
			return raw
		}
		if isSensitiveConnectorHeaderKey(key) || hardcodedSecretTokenRe.MatchString(connectorPlaceholderRe.ReplaceAllString(rest, "")) {
			return scheme + " ****"
		}
		return raw
	}
	if isSensitiveConnectorHeaderKey(key) {
		if isPlaceholderOnlyConnectorValue(trimmed) {
			return raw
		}
		return "****"
	}
	stripped := connectorPlaceholderRe.ReplaceAllString(trimmed, "")
	if hardcodedSecretTokenRe.MatchString(stripped) {
		return "****"
	}
	return raw
}

func maskConnectorHeadersTemplate(headers map[string]string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		out[k] = maskConnectorHeaderValue(k, v)
	}
	return out
}

func preserveMaskedConnectorHeaders(incoming, existing map[string]string) map[string]string {
	if incoming == nil {
		return existing
	}
	if len(existing) == 0 {
		return incoming
	}
	out := make(map[string]string, len(incoming))
	for k, v := range incoming {
		if isMaskedConnectorHeaderValue(v) {
			if orig, ok := existing[k]; ok {
				out[k] = orig
				continue
			}
		}
		out[k] = v
	}
	return out
}

func (t connectorTemplateRow) toJSON() gin.H {
	headers := maskConnectorHeadersTemplate(t.HeadersTemplate)
	query := maskConnectorHeadersTemplate(t.QueryParamsTemplate)
	schema := t.ParamsSchema
	if schema == nil {
		schema = []ConnectorParamSchema{}
	}
	allowedScopes := t.AllowedScopes
	if allowedScopes == nil {
		allowedScopes = []string{}
	}
	return gin.H{
		"templateId":          t.TemplateID,
		"name":                t.Name,
		"description":         t.Description,
		"icon":                t.Icon,
		"category":            t.Category,
		"transport":           t.Transport,
		"urlTemplate":         t.URLTemplate,
		"headersTemplate":     headers,
		"queryParamsTemplate": query,
		"paramsSchema":        schema,
		"allowedScopes":       allowedScopes,
		"authConfig":          t.AuthConfig.toJSON(),
		"builtin":             t.Builtin,
		"published":           t.Published,
		"createdBy":           t.CreatedBy,
		"createdAt":           t.CreatedAt,
		"updatedAt":           t.UpdatedAt,
	}
}

type connectorTemplateReq struct {
	TemplateID          string                 `json:"templateId"`
	Name                string                 `json:"name"`
	Description         string                 `json:"description"`
	Icon                string                 `json:"icon"`
	Category            string                 `json:"category"`
	Transport           string                 `json:"transport"`
	URLTemplate         string                 `json:"urlTemplate"`
	HeadersTemplate     map[string]string      `json:"headersTemplate"`
	QueryParamsTemplate map[string]string      `json:"queryParamsTemplate"`
	ParamsSchema        []ConnectorParamSchema `json:"paramsSchema"`
	AllowedScopes       []string               `json:"allowedScopes,omitempty"`
	AuthConfig          *ConnectorAuthConfig   `json:"authConfig,omitempty"`
	Published           *bool                  `json:"published"`
}

type botConnectorBindingRow struct {
	BindingID         string
	OwnerID           string
	AgentID           string
	TemplateID        string
	ServerName        string
	Enabled           bool
	Params            map[string]string
	SecretsCiphertext []byte
	CreatedAt         int64
	UpdatedAt         int64
	Template          connectorTemplateRow
}

type botConnectorCreateReq struct {
	TemplateID string            `json:"templateId"`
	ServerName string            `json:"serverName"`
	Enabled    *bool             `json:"enabled"`
	Params     map[string]string `json:"params"`
	Secrets    map[string]string `json:"secrets"`
	Values     map[string]string `json:"values"`
}

type botConnectorPatchReq struct {
	ServerName *string           `json:"serverName"`
	Enabled    *bool             `json:"enabled"`
	Params     map[string]string `json:"params"`
	Secrets    map[string]string `json:"secrets"`
	Values     map[string]string `json:"values"`
}

type runtimeConnectorServer struct {
	Name        string            `json:"name"`
	Transport   string            `json:"transport"`
	URL         string            `json:"url"`
	Headers     map[string]string `json:"headers,omitempty"`
	QueryParams map[string]string `json:"queryParams,omitempty"`
	Required    bool              `json:"required"`
}

func builtinConnectorTemplates(now int64) []connectorTemplateRow {
	return []connectorTemplateRow{
		{
			TemplateID:          "bgi-kb-mcp",
			Name:                "华大知识库",
			Description:         "华大知识库（PolarRAG Streamable HTTP MCP），支持 RFC 8693 个人 PAT 动态换票鉴权（权限按员工严格隔离）及静态 Bearer 兼容模式，默认开放全部 15 个知识库工具。",
			Icon:                "book",
			Category:            "知识库",
			Transport:           "streamable-http",
			URLTemplate:         "{{mcp_url}}",
			HeadersTemplate:     map[string]string{},
			QueryParamsTemplate: map[string]string{},
			AllowedScopes:       []string{globalConnectorScopePersonal},
			AuthConfig: ConnectorAuthConfig{
				SupportedModes: []string{connectorAuthModeOAuth2TokenExchange, connectorAuthModeStaticBearer},
				DefaultMode:    connectorAuthModeOAuth2TokenExchange,
				TokenExchangeDefaults: &ConnectorTokenExchangeDefaults{
					TokenURL:         "http://112.74.220.4:8080/token",
					Resource:         "http://10.224.26.148:8080/mcp",
					Scope:            "mcp",
					GrantType:        defaultRFC8693GrantType,
					SubjectTokenType: defaultRFC8693SubjectTokenType,
					ClientAuthMethod: clientAuthMethodBasic,
					ClientIDEnv:      "BGI_KB_PAS_CLIENT_ID",
					ClientSecretEnv:  "BGI_KB_PAS_CLIENT_SECRET",
				},
				StaticBearerDefaults: &ConnectorStaticBearerDefaults{
					MCPURL: "https://bgipm.genomics.cn/gateway-test/pm-mcp/mcp/pm",
				},
			},
			ParamsSchema: []ConnectorParamSchema{
				{
					Key:          "auth_mode",
					Label:        "鉴权模式",
					Type:         "text",
					Required:     false,
					Secret:       false,
					DefaultValue: connectorAuthModeOAuth2TokenExchange,
				},
				{
					Key:          "mcp_url",
					Label:        "MCP 端点 URL",
					Type:         "url",
					Required:     true,
					Secret:       false,
					Placeholder:  "http://112.74.220.4:8080/mcp",
					DefaultValue: "http://112.74.220.4:8080/mcp",
				},
				{
					Key:          "token_url",
					Label:        "换票端点（token_url）",
					Type:         "url",
					Required:     false,
					Secret:       false,
					Placeholder:  "http://112.74.220.4:8080/token",
					DefaultValue: "http://112.74.220.4:8080/token",
				},
				{
					Key:          "resource",
					Label:        "目标资源（resource）",
					Type:         "text",
					Required:     false,
					Secret:       false,
					Placeholder:  "http://10.224.26.148:8080/mcp",
					DefaultValue: "http://10.224.26.148:8080/mcp",
				},
				{
					Key:          "scope",
					Label:        "权限范围（scope）",
					Type:         "text",
					Required:     false,
					Secret:       false,
					Placeholder:  "mcp",
					DefaultValue: "mcp",
				},
				{
					Key:          "client_auth_method",
					Label:        "Client 认证方式",
					Type:         "text",
					Required:     false,
					Secret:       false,
					Placeholder:  "client_secret_basic",
					DefaultValue: clientAuthMethodBasic,
				},
				{
					Key:         "client_id",
					Label:       "Client ID（可选）",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "留空则使用服务端默认应用凭证",
				},
				{
					Key:         "client_secret",
					Label:       "Client Secret（可选）",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "留空则使用服务端默认应用凭证",
				},
				{
					Key:         "subject_token",
					Label:       "个人 PAT（subject_token）",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "请输入个人 pm_pat_...",
				},
				{
					Key:         "bearer_token",
					Label:       "静态 Bearer Token",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "静态 Bearer 模式下填写",
				},
			},
			Builtin:   true,
			Published: true,
			CreatedBy: "system",
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			TemplateID:          "github-mcp",
			Name:                "GitHub MCP",
			Description:         "连接 GitHub 官方 MCP 服务，支持仓库、Issue 与 PR 检索与协作",
			Icon:                "github",
			Category:            "研发协作",
			Transport:           "streamable-http",
			URLTemplate:         "https://api.githubcopilot.com/mcp/",
			HeadersTemplate:     map[string]string{"Authorization": "Bearer {{token}}"},
			QueryParamsTemplate: map[string]string{},
			ParamsSchema: []ConnectorParamSchema{
				{
					Key:         "token",
					Label:       "GitHub Token",
					Type:        "password",
					Required:    true,
					Secret:      true,
					Placeholder: "ghp_...",
				},
			},
			Builtin:   true,
			Published: true,
			CreatedBy: "system",
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			TemplateID:          "fetch-mcp",
			Name:                "网页抓取 Fetch",
			Description:         "通过 SSE MCP 服务抓取和解析网页内容",
			Icon:                "globe",
			Category:            "信息检索",
			Transport:           "sse",
			URLTemplate:         "{{baseUrl}}",
			HeadersTemplate:     map[string]string{"Authorization": "Bearer {{apiKey}}"},
			QueryParamsTemplate: map[string]string{},
			ParamsSchema: []ConnectorParamSchema{
				{
					Key:         "baseUrl",
					Label:       "服务地址",
					Type:        "url",
					Required:    true,
					Secret:      false,
					Placeholder: "https://mcp.example.com/sse",
				},
				{
					Key:         "apiKey",
					Label:       "API Key（可选）",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "可选鉴权密钥",
				},
			},
			Builtin:   true,
			Published: true,
			CreatedBy: "system",
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			TemplateID:          "search-mcp",
			Name:                "搜索服务 Search",
			Description:         "接入远程 Streamable HTTP 搜索 MCP 服务",
			Icon:                "search",
			Category:            "信息检索",
			Transport:           "streamable-http",
			URLTemplate:         "{{baseUrl}}",
			HeadersTemplate:     map[string]string{"Authorization": "Bearer {{apiKey}}"},
			QueryParamsTemplate: map[string]string{},
			ParamsSchema: []ConnectorParamSchema{
				{
					Key:         "baseUrl",
					Label:       "服务地址",
					Type:        "url",
					Required:    true,
					Secret:      false,
					Placeholder: "https://search-mcp.example.com/mcp",
				},
				{
					Key:         "apiKey",
					Label:       "API Key",
					Type:        "password",
					Required:    true,
					Secret:      true,
					Placeholder: "请输入 API Key",
				},
			},
			Builtin:   true,
			Published: true,
			CreatedBy: "system",
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			TemplateID:          "custom-mcp",
			Name:                "通用自定义 MCP",
			Description:         "接入任意符合 MCP Streamable HTTP 协议的远程服务",
			Icon:                "plug",
			Category:            "自定义扩展",
			Transport:           "streamable-http",
			URLTemplate:         "{{baseUrl}}",
			HeadersTemplate:     map[string]string{"Authorization": "Bearer {{token}}"},
			QueryParamsTemplate: map[string]string{},
			ParamsSchema: []ConnectorParamSchema{
				{
					Key:         "baseUrl",
					Label:       "MCP 端点 URL",
					Type:        "url",
					Required:    true,
					Secret:      false,
					Placeholder: "https://your-mcp.example.com/mcp",
				},
				{
					Key:         "token",
					Label:       "Bearer Token（可选）",
					Type:        "password",
					Required:    false,
					Secret:      true,
					Placeholder: "可选鉴权 Token",
				},
			},
			Builtin:   true,
			Published: true,
			CreatedBy: "system",
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}

func seedBuiltinConnectorTemplates(ctx context.Context, db *DB) error {
	now := nowMillis()
	for _, tpl := range builtinConnectorTemplates(now) {
		headersJSON, _ := json.Marshal(tpl.HeadersTemplate)
		queryJSON, _ := json.Marshal(tpl.QueryParamsTemplate)
		schemaJSON, _ := json.Marshal(tpl.ParamsSchema)
		allowedScopes := tpl.AllowedScopes
		if allowedScopes == nil {
			allowedScopes = []string{}
		}
		allowedScopesJSON, _ := json.Marshal(allowedScopes)
		authConfigJSON := "{}"
		if !tpl.AuthConfig.isEmpty() {
			if raw, err := json.Marshal(tpl.AuthConfig); err == nil {
				authConfigJSON = string(raw)
			}
		}
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO cp.connector_templates (
				template_id, name, description, icon, category, transport, url_template,
				headers_template_json, query_params_template_json, params_schema_json,
				allowed_scopes_json, auth_config_json,
				builtin, published, created_by, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
			ON CONFLICT (template_id) DO NOTHING`,
			tpl.TemplateID, tpl.Name, tpl.Description, tpl.Icon, tpl.Category, tpl.Transport, tpl.URLTemplate,
			string(headersJSON), string(queryJSON), string(schemaJSON),
			string(allowedScopesJSON), authConfigJSON,
			tpl.Builtin, tpl.Published, tpl.CreatedBy, tpl.CreatedAt, tpl.UpdatedAt,
		); err != nil {
			return fmt.Errorf("seed builtin connector template %s: %w", tpl.TemplateID, err)
		}
		// Idempotently backfill new metadata columns on existing builtin templates without overwriting user custom templates.
		if _, err := db.Pool.Exec(ctx,
			`UPDATE cp.connector_templates
			 SET allowed_scopes_json = CASE WHEN allowed_scopes_json = '[]' THEN $2 ELSE allowed_scopes_json END,
			     auth_config_json = CASE WHEN auth_config_json = '{}' THEN $3 ELSE auth_config_json END
			 WHERE template_id = $1 AND builtin = true`,
			tpl.TemplateID, string(allowedScopesJSON), authConfigJSON,
		); err != nil {
			return fmt.Errorf("backfill builtin connector template %s: %w", tpl.TemplateID, err)
		}
	}
	return nil
}

func (s *Server) registerConnectors(r gin.IRouter) {
	r.GET("/api/connectors/templates", s.listConnectorTemplates)
	r.POST("/api/connectors/templates", s.createConnectorTemplate)
	r.PUT("/api/connectors/templates/:templateId", s.updateConnectorTemplate)
	r.DELETE("/api/connectors/templates/:templateId", s.deleteConnectorTemplate)

	r.GET("/api/agents/:id/connectors", s.listBotConnectors)
	r.POST("/api/agents/:id/connectors", s.createBotConnector)
	r.PATCH("/api/agents/:id/connectors/:bindingId", s.updateBotConnector)
	r.DELETE("/api/agents/:id/connectors/:bindingId", s.deleteBotConnector)

	r.GET("/api/internal/agents/:ownerId/:agentId/connectors/runtime", s.internalAgentConnectorsRuntime)
	r.GET("/api/internal/connectors/runtime", s.internalAgentConnectorsRuntime)
	r.Any("/api/internal/connector-proxy/:handle", s.internalConnectorProxy)
	s.registerGlobalConnectors(r)
}

func normalizeConnectorTransport(transport string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(transport))
	switch t {
	case "sse", "streamable-http", "http":
		return t, nil
	case "streamablehttp":
		return "streamable-http", nil
	default:
		return "", fmt.Errorf("transport must be one of sse, streamable-http, http")
	}
}

func validateConnectorURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Errorf("rendered connector URL is empty")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return fmt.Errorf("connector URL must be an http(s) URL without userinfo or fragment")
	}
	return nil
}

func validateConnectorTemplateReq(req *connectorTemplateReq, requireID bool) error {
	if requireID {
		req.TemplateID = strings.ToLower(strings.TrimSpace(req.TemplateID))
		if req.TemplateID == "" {
			req.TemplateID = shortID("conn_")
		}
		if !connectorTemplateIDPattern.MatchString(req.TemplateID) {
			return fmt.Errorf("templateId must match ^[a-z0-9][a-z0-9_-]{0,63}$")
		}
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return fmt.Errorf("name is required")
	}
	req.Description = strings.TrimSpace(req.Description)
	req.Icon = strings.TrimSpace(req.Icon)
	req.Category = strings.TrimSpace(req.Category)
	if req.Category == "" {
		req.Category = "general"
	}
	transport, err := normalizeConnectorTransport(req.Transport)
	if err != nil {
		return err
	}
	req.Transport = transport
	req.URLTemplate = strings.TrimSpace(req.URLTemplate)
	if req.URLTemplate == "" {
		return fmt.Errorf("urlTemplate is required")
	}
	if !connectorPlaceholderRe.MatchString(req.URLTemplate) {
		if err := validateConnectorURL(req.URLTemplate); err != nil {
			return err
		}
	}
	if req.HeadersTemplate == nil {
		req.HeadersTemplate = map[string]string{}
	}
	if req.QueryParamsTemplate == nil {
		req.QueryParamsTemplate = map[string]string{}
	}
	seenKeys := map[string]bool{}
	for i := range req.ParamsSchema {
		p := &req.ParamsSchema[i]
		p.Key = strings.TrimSpace(p.Key)
		if !connectorParamKeyPattern.MatchString(p.Key) {
			return fmt.Errorf("invalid param key %q", p.Key)
		}
		if seenKeys[p.Key] {
			return fmt.Errorf("duplicate param key %q", p.Key)
		}
		seenKeys[p.Key] = true
		p.Label = strings.TrimSpace(p.Label)
		if p.Label == "" {
			p.Label = p.Key
		}
		p.Type = strings.ToLower(strings.TrimSpace(p.Type))
		if p.Type == "" {
			if p.Secret {
				p.Type = "password"
			} else {
				p.Type = "text"
			}
		}
		if p.Type == "password" {
			p.Secret = true
		}
		if p.Secret {
			p.DefaultValue = ""
		}
	}
	return nil
}

func renderConnectorTemplateString(tpl string, values map[string]string) (string, bool) {
	matches := connectorPlaceholderRe.FindAllStringSubmatch(tpl, -1)
	if len(matches) == 0 {
		return tpl, true
	}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		if strings.TrimSpace(values[m[1]]) == "" {
			return "", false
		}
	}
	rendered := connectorPlaceholderRe.ReplaceAllStringFunc(tpl, func(token string) string {
		sub := connectorPlaceholderRe.FindStringSubmatch(token)
		if len(sub) < 2 {
			return ""
		}
		return strings.TrimSpace(values[sub[1]])
	})
	return rendered, true
}

func renderConnectorSpec(tpl connectorTemplateRow, serverName string, params, secrets map[string]string) (runtimeConnectorServer, error) {
	values := map[string]string{}
	for _, p := range tpl.ParamsSchema {
		if !p.Secret && strings.TrimSpace(p.DefaultValue) != "" {
			values[p.Key] = strings.TrimSpace(p.DefaultValue)
		}
	}
	for k, v := range params {
		if strings.TrimSpace(v) != "" {
			values[k] = strings.TrimSpace(v)
		}
	}
	for k, v := range secrets {
		if strings.TrimSpace(v) != "" {
			values[k] = strings.TrimSpace(v)
		}
	}
	for _, p := range tpl.ParamsSchema {
		if p.Required && strings.TrimSpace(values[p.Key]) == "" {
			return runtimeConnectorServer{}, fmt.Errorf("missing required parameter: %s", p.Key)
		}
	}

	renderedURL, ok := renderConnectorTemplateString(tpl.URLTemplate, values)
	if !ok {
		return runtimeConnectorServer{}, fmt.Errorf("missing parameter for urlTemplate")
	}
	if err := validateConnectorURL(renderedURL); err != nil {
		return runtimeConnectorServer{}, err
	}

	headers := map[string]string{}
	for k, vTpl := range tpl.HeadersTemplate {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if rendered, ok := renderConnectorTemplateString(vTpl, values); ok && strings.TrimSpace(rendered) != "" {
			headers[k] = rendered
		}
	}
	queryParams := map[string]string{}
	for k, vTpl := range tpl.QueryParamsTemplate {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if rendered, ok := renderConnectorTemplateString(vTpl, values); ok && strings.TrimSpace(rendered) != "" {
			queryParams[k] = rendered
		}
	}

	authMode, err := resolveConnectorAuthMode(tpl, values)
	if err != nil {
		return runtimeConnectorServer{}, err
	}
	switch authMode {
	case connectorAuthModeOAuth2TokenExchange:
		if _, err := resolveTokenExchangeConfig(tpl, values, secrets, false); err != nil {
			return runtimeConnectorServer{}, err
		}
		delete(headers, "Authorization")
	case connectorAuthModeStaticBearer:
		bearer := strings.TrimSpace(secrets["bearer_token"])
		if bearer == "" {
			bearer = strings.TrimSpace(secrets["token"])
		}
		if bearer == "" {
			return runtimeConnectorServer{}, fmt.Errorf("静态 Bearer 模式下缺少 bearer_token")
		}
		headers["Authorization"] = "Bearer " + bearer
	}

	spec := runtimeConnectorServer{
		Name:      serverName,
		Transport: tpl.Transport,
		URL:       renderedURL,
		Required:  false,
	}
	if len(headers) > 0 {
		spec.Headers = headers
	}
	if len(queryParams) > 0 {
		spec.QueryParams = queryParams
	}
	return spec, nil
}

func validateConnectorServerName(name string) error {
	if !mcpConnectionName.MatchString(name) || strings.Contains(name, "__") {
		return fmt.Errorf("serverName must match ^[A-Za-z0-9_-]{1,64}$ without double underscores")
	}
	return nil
}

func defaultServerNameFromTemplate(templateID string) string {
	cleaned := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, templateID)
	for strings.Contains(cleaned, "__") {
		cleaned = strings.ReplaceAll(cleaned, "__", "_")
	}
	cleaned = strings.Trim(cleaned, "_-")
	if cleaned == "" {
		cleaned = "connector"
	}
	if len(cleaned) > 48 {
		cleaned = cleaned[:48]
	}
	return cleaned
}

func splitConnectorInputs(
	schema []ConnectorParamSchema,
	existingParams map[string]string,
	existingSecrets map[string]string,
	inParams map[string]string,
	inSecrets map[string]string,
	inValues map[string]string,
) (map[string]string, map[string]string) {
	secretKeys := map[string]bool{}
	for _, p := range schema {
		if p.Secret {
			secretKeys[p.Key] = true
		}
	}
	nextParams := map[string]string{}
	for k, v := range existingParams {
		if !secretKeys[k] {
			nextParams[k] = v
		}
	}
	nextSecrets := map[string]string{}
	for k, v := range existingSecrets {
		if strings.TrimSpace(v) != "" {
			nextSecrets[k] = v
		}
	}
	apply := func(k, v string, forceSecret bool) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		trimmed := strings.TrimSpace(v)
		if forceSecret || secretKeys[k] {
			// Empty or mask preserves existing secret value.
			if trimmed == "" || trimmed == connectorSecretMask {
				return
			}
			nextSecrets[k] = trimmed
			delete(nextParams, k)
			return
		}
		if trimmed == "" {
			delete(nextParams, k)
		} else {
			nextParams[k] = trimmed
		}
	}
	for k, v := range inValues {
		apply(k, v, false)
	}
	for k, v := range inParams {
		apply(k, v, false)
	}
	for k, v := range inSecrets {
		apply(k, v, true)
	}
	return nextParams, nextSecrets
}

func (s *Server) encryptConnectorSecrets(secrets map[string]string) ([]byte, error) {
	if len(secrets) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(secrets)
	if err != nil {
		return nil, err
	}
	return s.encryptSecret(string(raw))
}

func (s *Server) decryptConnectorSecrets(ciphertext []byte) (map[string]string, error) {
	if len(ciphertext) == 0 {
		return map[string]string{}, nil
	}
	plain, err := s.decryptSecret(ciphertext)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := json.Unmarshal([]byte(plain), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) bindingToJSON(b botConnectorBindingRow) gin.H {
	secrets, err := s.decryptConnectorSecrets(b.SecretsCiphertext)
	if err != nil {
		secrets = map[string]string{}
	}
	maskedSecrets := map[string]string{}
	configuredKeys := []string{}
	seen := map[string]bool{}
	for _, p := range b.Template.ParamsSchema {
		if !p.Secret {
			continue
		}
		seen[p.Key] = true
		if strings.TrimSpace(secrets[p.Key]) != "" {
			maskedSecrets[p.Key] = connectorSecretMask
			configuredKeys = append(configuredKeys, p.Key)
		} else {
			maskedSecrets[p.Key] = ""
		}
	}
	for k, v := range secrets {
		if !seen[k] && strings.TrimSpace(v) != "" {
			maskedSecrets[k] = connectorSecretMask
			configuredKeys = append(configuredKeys, k)
		}
	}
	sort.Strings(configuredKeys)
	params := b.Params
	if params == nil {
		params = map[string]string{}
	}
	return gin.H{
		"bindingId":            b.BindingID,
		"ownerId":              b.OwnerID,
		"agentId":              b.AgentID,
		"templateId":           b.TemplateID,
		"serverName":           b.ServerName,
		"enabled":              b.Enabled,
		"params":               params,
		"secrets":              maskedSecrets,
		"secretKeysConfigured": configuredKeys,
		"createdAt":            b.CreatedAt,
		"updatedAt":            b.UpdatedAt,
		"template":             b.Template.toJSON(),
	}
}

func scanConnectorTemplate(scanner interface{ Scan(...any) error }) (connectorTemplateRow, error) {
	var t connectorTemplateRow
	var headersJSON, queryJSON, schemaJSON, allowedScopesJSON, authConfigJSON string
	err := scanner.Scan(
		&t.TemplateID, &t.Name, &t.Description, &t.Icon, &t.Category,
		&t.Transport, &t.URLTemplate, &headersJSON, &queryJSON, &schemaJSON,
		&allowedScopesJSON, &authConfigJSON,
		&t.Builtin, &t.Published, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt,
	)
	if err != nil {
		return t, err
	}
	_ = json.Unmarshal([]byte(headersJSON), &t.HeadersTemplate)
	_ = json.Unmarshal([]byte(queryJSON), &t.QueryParamsTemplate)
	_ = json.Unmarshal([]byte(schemaJSON), &t.ParamsSchema)
	_ = json.Unmarshal([]byte(allowedScopesJSON), &t.AllowedScopes)
	_ = json.Unmarshal([]byte(authConfigJSON), &t.AuthConfig)
	if t.HeadersTemplate == nil {
		t.HeadersTemplate = map[string]string{}
	}
	if t.QueryParamsTemplate == nil {
		t.QueryParamsTemplate = map[string]string{}
	}
	if t.ParamsSchema == nil {
		t.ParamsSchema = []ConnectorParamSchema{}
	}
	if t.AllowedScopes == nil {
		t.AllowedScopes = []string{}
	}
	return t, nil
}

func (s *Server) loadConnectorTemplate(ctx context.Context, templateID string) (connectorTemplateRow, error) {
	row := s.db.Pool.QueryRow(ctx,
		`SELECT template_id, name, description, icon, category, transport, url_template,
		        headers_template_json, query_params_template_json, params_schema_json,
		        allowed_scopes_json, auth_config_json,
		        builtin, published, created_by, created_at, updated_at
		 FROM cp.connector_templates WHERE template_id=$1`,
		templateID,
	)
	t, err := scanConnectorTemplate(row)
	if err != nil {
		return t, err
	}
	if err := s.decryptConnectorTemplate(&t); err != nil {
		return connectorTemplateRow{}, err
	}
	return t, nil
}

func (s *Server) listConnectorTemplates(c *gin.Context) {
	includeUnpublished := strings.EqualFold(c.Query("includeUnpublished"), "true") && hasRole(currentRoles(c), "admin")
	query := `SELECT template_id, name, description, icon, category, transport, url_template,
	                 headers_template_json, query_params_template_json, params_schema_json,
	                 allowed_scopes_json, auth_config_json,
	                 builtin, published, created_by, created_at, updated_at
	          FROM cp.connector_templates`
	if !includeUnpublished {
		query += ` WHERE published = true`
	}
	query += ` ORDER BY builtin DESC, created_at ASC, template_id ASC`
	rows, err := s.db.Pool.Query(c.Request.Context(), query)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	list := []gin.H{}
	for rows.Next() {
		t, err := scanConnectorTemplate(rows)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.decryptConnectorTemplate(&t); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		list = append(list, t.toJSON())
	}
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (s *Server) createConnectorTemplate(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	var req connectorTemplateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := validateConnectorTemplateReq(&req, true); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	published := true
	if req.Published != nil {
		published = *req.Published
	}
	now := nowMillis()
	headersJSON, encErr := s.marshalConnectorTemplateSecrets(req.HeadersTemplate, false)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	queryJSON, encErr := s.marshalConnectorTemplateSecrets(req.QueryParamsTemplate, true)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	schemaJSON, _ := json.Marshal(req.ParamsSchema)
	allowedScopes := req.AllowedScopes
	if allowedScopes == nil {
		allowedScopes = []string{}
	}
	allowedScopesJSON, _ := json.Marshal(allowedScopes)
	authConfigJSON := "{}"
	if req.AuthConfig != nil && !req.AuthConfig.isEmpty() {
		if raw, mErr := json.Marshal(req.AuthConfig); mErr == nil {
			authConfigJSON = string(raw)
		}
	}
	createdBy := currentUserID(c)
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.connector_templates (
			template_id, name, description, icon, category, transport, url_template,
			headers_template_json, query_params_template_json, params_schema_json,
			allowed_scopes_json, auth_config_json,
			builtin, published, created_by, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,false,$13,$14,$15,$16)`,
		req.TemplateID, req.Name, req.Description, req.Icon, req.Category, req.Transport, req.URLTemplate,
		string(headersJSON), string(queryJSON), string(schemaJSON),
		string(allowedScopesJSON), authConfigJSON,
		published, createdBy, now, now,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(c, http.StatusConflict, "connector template already exists")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	tpl, err := s.loadConnectorTemplate(c.Request.Context(), req.TemplateID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, createdBy), "connector.template.create", "connector_template", tpl.TemplateID, "success", "api", map[string]any{"templateId": tpl.TemplateID, "name": tpl.Name, "transport": tpl.Transport, "published": tpl.Published})
	c.JSON(http.StatusCreated, tpl.toJSON())
}

func (s *Server) updateConnectorTemplate(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	templateID := strings.TrimSpace(c.Param("templateId"))
	existing, err := s.loadConnectorTemplate(c.Request.Context(), templateID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector template not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	var req connectorTemplateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = existing.Name
	}
	if strings.TrimSpace(req.Transport) == "" {
		req.Transport = existing.Transport
	}
	if strings.TrimSpace(req.URLTemplate) == "" {
		req.URLTemplate = existing.URLTemplate
	}
	if req.HeadersTemplate == nil {
		req.HeadersTemplate = existing.HeadersTemplate
	} else {
		req.HeadersTemplate = preserveMaskedConnectorHeaders(req.HeadersTemplate, existing.HeadersTemplate)
	}
	if req.QueryParamsTemplate == nil {
		req.QueryParamsTemplate = existing.QueryParamsTemplate
	} else {
		req.QueryParamsTemplate = preserveMaskedConnectorHeaders(req.QueryParamsTemplate, existing.QueryParamsTemplate)
	}
	if req.ParamsSchema == nil {
		req.ParamsSchema = existing.ParamsSchema
	}
	if strings.TrimSpace(req.Category) == "" {
		req.Category = existing.Category
	}
	if strings.TrimSpace(req.Icon) == "" {
		req.Icon = existing.Icon
	}
	if req.Description == "" {
		req.Description = existing.Description
	}
	if err := validateConnectorTemplateReq(&req, false); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	published := existing.Published
	if req.Published != nil {
		published = *req.Published
	}
	now := nowMillis()
	headersJSON, encErr := s.marshalConnectorTemplateSecrets(req.HeadersTemplate, false)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	queryJSON, encErr := s.marshalConnectorTemplateSecrets(req.QueryParamsTemplate, true)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	schemaJSON, _ := json.Marshal(req.ParamsSchema)
	allowedScopes := existing.AllowedScopes
	if req.AllowedScopes != nil {
		allowedScopes = req.AllowedScopes
	}
	if allowedScopes == nil {
		allowedScopes = []string{}
	}
	allowedScopesJSON, _ := json.Marshal(allowedScopes)
	authCfg := existing.AuthConfig
	if req.AuthConfig != nil {
		authCfg = *req.AuthConfig
	}
	authConfigJSON := "{}"
	if !authCfg.isEmpty() {
		if raw, mErr := json.Marshal(authCfg); mErr == nil {
			authConfigJSON = string(raw)
		}
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.connector_templates
		 SET name=$1, description=$2, icon=$3, category=$4, transport=$5, url_template=$6,
		     headers_template_json=$7, query_params_template_json=$8, params_schema_json=$9,
		     allowed_scopes_json=$10, auth_config_json=$11,
		     published=$12, updated_at=$13
		 WHERE template_id=$14`,
		req.Name, req.Description, req.Icon, req.Category, req.Transport, req.URLTemplate,
		string(headersJSON), string(queryJSON), string(schemaJSON),
		string(allowedScopesJSON), authConfigJSON,
		published, now, templateID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.loadConnectorTemplate(c.Request.Context(), templateID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.template.update", "connector_template", updated.TemplateID, "success", "api", map[string]any{"templateId": updated.TemplateID, "name": updated.Name, "transport": updated.Transport, "published": updated.Published})
	c.JSON(http.StatusOK, updated.toJSON())
}

func (s *Server) deleteConnectorTemplate(c *gin.Context) {
	if !s.requireAdmin(c) {
		return
	}
	templateID := strings.TrimSpace(c.Param("templateId"))
	existing, err := s.loadConnectorTemplate(c.Request.Context(), templateID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector template not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if existing.Builtin {
		writeErr(c, http.StatusBadRequest, "builtin connector templates cannot be deleted; unpublish instead")
		return
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM cp.connector_templates WHERE template_id=$1`, templateID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.template.delete", "connector_template", templateID, "success", "api", map[string]any{"templateId": templateID, "name": existing.Name})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "templateId": templateID})
}

func (s *Server) loadBotConnectorBindings(ctx context.Context, ownerID, agentID string, onlyEnabled bool) ([]botConnectorBindingRow, error) {
	query := `SELECT b.binding_id, b.owner_id, b.agent_id, b.template_id, b.server_name, b.enabled,
	                 b.params_json, b.secrets_ciphertext, b.created_at, b.updated_at,
	                 t.template_id, t.name, t.description, t.icon, t.category, t.transport, t.url_template,
	                 t.headers_template_json, t.query_params_template_json, t.params_schema_json,
	                 t.allowed_scopes_json, t.auth_config_json,
	                 t.builtin, t.published, t.created_by, t.created_at, t.updated_at
	          FROM cp.bot_connector_bindings b
	          JOIN cp.connector_templates t ON t.template_id = b.template_id
	          WHERE b.owner_id=$1 AND b.agent_id=$2`
	if onlyEnabled {
		query += ` AND b.enabled = true`
	}
	query += ` ORDER BY b.created_at ASC, b.binding_id ASC`
	rows, err := s.db.Pool.Query(ctx, query, ownerID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []botConnectorBindingRow{}
	for rows.Next() {
		var b botConnectorBindingRow
		var paramsJSON string
		var headersJSON, queryJSON, schemaJSON, allowedScopesJSON, authConfigJSON string
		if err := rows.Scan(
			&b.BindingID, &b.OwnerID, &b.AgentID, &b.TemplateID, &b.ServerName, &b.Enabled,
			&paramsJSON, &b.SecretsCiphertext, &b.CreatedAt, &b.UpdatedAt,
			&b.Template.TemplateID, &b.Template.Name, &b.Template.Description, &b.Template.Icon, &b.Template.Category,
			&b.Template.Transport, &b.Template.URLTemplate, &headersJSON, &queryJSON, &schemaJSON,
			&allowedScopesJSON, &authConfigJSON,
			&b.Template.Builtin, &b.Template.Published, &b.Template.CreatedBy, &b.Template.CreatedAt, &b.Template.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(paramsJSON), &b.Params)
		if b.Params == nil {
			b.Params = map[string]string{}
		}
		_ = json.Unmarshal([]byte(headersJSON), &b.Template.HeadersTemplate)
		_ = json.Unmarshal([]byte(queryJSON), &b.Template.QueryParamsTemplate)
		_ = json.Unmarshal([]byte(schemaJSON), &b.Template.ParamsSchema)
		_ = json.Unmarshal([]byte(allowedScopesJSON), &b.Template.AllowedScopes)
		_ = json.Unmarshal([]byte(authConfigJSON), &b.Template.AuthConfig)
		if b.Template.HeadersTemplate == nil {
			b.Template.HeadersTemplate = map[string]string{}
		}
		if b.Template.QueryParamsTemplate == nil {
			b.Template.QueryParamsTemplate = map[string]string{}
		}
		if b.Template.ParamsSchema == nil {
			b.Template.ParamsSchema = []ConnectorParamSchema{}
		}
		if err := s.decryptConnectorTemplate(&b.Template); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

func (s *Server) loadBotConnectorBinding(ctx context.Context, ownerID, agentID, bindingID string) (botConnectorBindingRow, error) {
	row := s.db.Pool.QueryRow(ctx,
		`SELECT b.binding_id, b.owner_id, b.agent_id, b.template_id, b.server_name, b.enabled,
		        b.params_json, b.secrets_ciphertext, b.created_at, b.updated_at,
		        t.template_id, t.name, t.description, t.icon, t.category, t.transport, t.url_template,
		        t.headers_template_json, t.query_params_template_json, t.params_schema_json,
		        t.allowed_scopes_json, t.auth_config_json,
		        t.builtin, t.published, t.created_by, t.created_at, t.updated_at
		 FROM cp.bot_connector_bindings b
		 JOIN cp.connector_templates t ON t.template_id = b.template_id
		 WHERE b.owner_id=$1 AND b.agent_id=$2 AND b.binding_id=$3`,
		ownerID, agentID, bindingID,
	)
	var b botConnectorBindingRow
	var paramsJSON, headersJSON, queryJSON, schemaJSON, allowedScopesJSON, authConfigJSON string
	err := row.Scan(
		&b.BindingID, &b.OwnerID, &b.AgentID, &b.TemplateID, &b.ServerName, &b.Enabled,
		&paramsJSON, &b.SecretsCiphertext, &b.CreatedAt, &b.UpdatedAt,
		&b.Template.TemplateID, &b.Template.Name, &b.Template.Description, &b.Template.Icon, &b.Template.Category,
		&b.Template.Transport, &b.Template.URLTemplate, &headersJSON, &queryJSON, &schemaJSON,
		&allowedScopesJSON, &authConfigJSON,
		&b.Template.Builtin, &b.Template.Published, &b.Template.CreatedBy, &b.Template.CreatedAt, &b.Template.UpdatedAt,
	)
	if err != nil {
		return b, err
	}
	_ = json.Unmarshal([]byte(paramsJSON), &b.Params)
	if b.Params == nil {
		b.Params = map[string]string{}
	}
	_ = json.Unmarshal([]byte(headersJSON), &b.Template.HeadersTemplate)
	_ = json.Unmarshal([]byte(queryJSON), &b.Template.QueryParamsTemplate)
	_ = json.Unmarshal([]byte(schemaJSON), &b.Template.ParamsSchema)
	_ = json.Unmarshal([]byte(allowedScopesJSON), &b.Template.AllowedScopes)
	_ = json.Unmarshal([]byte(authConfigJSON), &b.Template.AuthConfig)
	if b.Template.HeadersTemplate == nil {
		b.Template.HeadersTemplate = map[string]string{}
	}
	if b.Template.QueryParamsTemplate == nil {
		b.Template.QueryParamsTemplate = map[string]string{}
	}
	if b.Template.ParamsSchema == nil {
		b.Template.ParamsSchema = []ConnectorParamSchema{}
	}
	if err := s.decryptConnectorTemplate(&b.Template); err != nil {
		return botConnectorBindingRow{}, err
	}
	return b, nil
}

const headerCallerUser = "X-Aistio-Caller-User"
const headerDataScopeMode = "X-Aistio-Data-Scope-Mode"

func isPublicBotOwner(owner string) bool {
	owner = strings.TrimSpace(owner)
	return strings.HasPrefix(owner, "namespace:") || owner == "global" || owner == "shared"
}

func isValidHumanCaller(caller string) bool {
	caller = strings.TrimSpace(caller)
	if caller == "" {
		return false
	}
	if strings.HasPrefix(caller, "namespace:") || strings.HasPrefix(caller, "unbound-dingtalk:") || caller == "global" || caller == "shared" {
		return false
	}
	return true
}

// resolveBotPersonalConnectorOwner is the single source of truth for whether a Bot
// may inherit personal global connectors for a given callerUserID.
// Fail-closed: only returns a non-empty personalOwner when eligibility is verified.
func (s *Server) resolveBotPersonalConnectorOwner(ctx context.Context, ownerID, agentID, callerUserID string) (personalOwner string, isPublicBot bool) {
	ownerID = strings.TrimSpace(ownerID)
	agentID = strings.TrimSpace(agentID)
	caller := strings.TrimSpace(callerUserID)

	if !isPublicBotOwner(ownerID) {
		// Direct user-owned Bot: preserve legacy behavior when caller is empty or matches ownerID.
		if caller == "" || caller == ownerID {
			return ownerID, false
		}
		return "", false
	}

	if s == nil || s.db == nil || s.db.Pool == nil || agentID == "" {
		return "", true
	}
	if !s.pgTableExists(ctx, "rt.agents") || !s.pgColumnExists(ctx, "rt", "agents", "labels") {
		return "", true
	}

	// Always read live labels from rt.agents (no cache) so visibility changes take effect immediately.
	var labelsRaw []byte
	err := s.db.Pool.QueryRow(ctx,
		`SELECT COALESCE(labels, '{}'::jsonb) FROM rt.agents WHERE id::text = $1 LIMIT 1`,
		agentID,
	).Scan(&labelsRaw)
	if err != nil || len(labelsRaw) == 0 {
		return "", true
	}
	var labels map[string]any
	if err := json.Unmarshal(labelsRaw, &labels); err != nil {
		return "", true
	}
	vis, _ := labels["plaza.visibility"].(string)
	if !strings.EqualFold(strings.TrimSpace(vis), "private") {
		return "", true
	}
	labelOwner, _ := labels["plaza.owner_id"].(string)
	labelOwner = strings.TrimSpace(labelOwner)
	if !isValidHumanCaller(labelOwner) {
		return "", true
	}

	// Cross-check with cp.agent_creator_meta.created_by; mismatch or missing -> fail-closed.
	var metaCreator string
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT created_by FROM cp.agent_creator_meta WHERE owner_id=$1 AND agent_id=$2 LIMIT 1`,
		ownerID, agentID,
	).Scan(&metaCreator); err != nil {
		return "", true
	}
	metaCreator = strings.TrimSpace(metaCreator)
	if metaCreator == "" || metaCreator != labelOwner {
		return "", true
	}

	// Private Bot with verified creator: only inject personal connectors for the creator themselves.
	if isValidHumanCaller(caller) && caller == labelOwner {
		return labelOwner, false
	}
	return "", false
}

func (s *Server) recordAgentCreator(ctx context.Context, ownerID, agentID, createdBy string, createdAt int64) {
	if s == nil || s.db == nil || s.db.Pool == nil {
		return
	}
	ownerID = strings.TrimSpace(ownerID)
	agentID = strings.TrimSpace(agentID)
	createdBy = strings.TrimSpace(createdBy)
	if ownerID == "" || agentID == "" || createdBy == "" {
		return
	}
	_, _ = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.agent_creator_meta (owner_id, agent_id, created_by, created_at)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (owner_id, agent_id) DO NOTHING`,
		ownerID, agentID, createdBy, createdAt,
	)
}

func (s *Server) canManageBotConnectors(ctx context.Context, c *gin.Context, owner, agentID string) (bool, error) {
	if hasRole(currentRoles(c), "admin") {
		return true, nil
	}
	userID := strings.TrimSpace(currentUserID(c))
	if userID == "" {
		return false, nil
	}
	if !isPublicBotOwner(owner) {
		return owner == userID, nil
	}
	var createdBy string
	err := s.db.Pool.QueryRow(ctx,
		`SELECT created_by FROM cp.agent_creator_meta WHERE owner_id=$1 AND agent_id=$2`,
		owner, agentID,
	).Scan(&createdBy)
	if err != nil {
		if err == pgx.ErrNoRows {
			// Legacy public bots without creator metadata can only be modified by admins.
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(createdBy) != "" && strings.TrimSpace(createdBy) == userID, nil
}

func (s *Server) requireCanManageBotConnectors(c *gin.Context, owner, agentID string) bool {
	ok, err := s.canManageBotConnectors(c.Request.Context(), c, owner, agentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return false
	}
	if !ok {
		writeErr(c, http.StatusForbidden, "仅管理员或该 Bot 创建者可修改公共空间 Bot 的连接器配置")
		return false
	}
	return true
}

func (s *Server) listBotConnectors(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	bindings, err := s.loadBotConnectorBindings(c.Request.Context(), owner, agentID, false)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(bindings))
	for _, b := range bindings {
		items = append(items, s.bindingToJSON(b))
	}
	canManage, err := s.canManageBotConnectors(c.Request.Context(), c, owner, agentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "canManage": canManage})
}

func (s *Server) pickUniqueServerName(ctx context.Context, ownerID, agentID, base string) (string, error) {
	candidate := base
	for i := 0; i < 20; i++ {
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i+1)
		}
		var exists bool
		err := s.db.Pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM cp.bot_connector_bindings WHERE owner_id=$1 AND agent_id=$2 AND server_name=$3)`,
			ownerID, agentID, candidate,
		).Scan(&exists)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}
	return shortID("conn_"), nil
}

func (s *Server) createBotConnector(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	if !s.requireCanManageBotConnectors(c, owner, agentID) {
		return
	}
	var req botConnectorCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	req.TemplateID = strings.TrimSpace(req.TemplateID)
	if req.TemplateID == "" {
		writeErr(c, http.StatusBadRequest, "templateId is required")
		return
	}
	tpl, err := s.loadConnectorTemplate(c.Request.Context(), req.TemplateID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector template not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !tpl.Published && !hasRole(currentRoles(c), "admin") {
		writeErr(c, http.StatusNotFound, "connector template not found")
		return
	}

	serverName := strings.TrimSpace(req.ServerName)
	if serverName == "" {
		serverName, err = s.pickUniqueServerName(c.Request.Context(), owner, agentID, defaultServerNameFromTemplate(tpl.TemplateID))
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := validateConnectorServerName(serverName); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}

	params, secrets := splitConnectorInputs(tpl.ParamsSchema, nil, nil, req.Params, req.Secrets, req.Values)
	if _, err := renderConnectorSpec(tpl, serverName, params, secrets); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	ciphertext, err := s.encryptConnectorSecrets(secrets)
	if err != nil {
		if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, "failed to encrypt connector secrets")
		}
		return
	}
	paramsJSON, _ := json.Marshal(params)
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	bindingID := shortID("bcb_")
	now := nowMillis()
	_, err = s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.bot_connector_bindings (
			binding_id, owner_id, agent_id, template_id, server_name, enabled,
			params_json, secrets_ciphertext, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		bindingID, owner, agentID, tpl.TemplateID, serverName, enabled,
		string(paramsJSON), ciphertext, now, now,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(c, http.StatusConflict, "connector serverName already exists on this bot")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	created, err := s.loadBotConnectorBinding(c.Request.Context(), owner, agentID, bindingID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.bot.create", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "bindingId": created.BindingID, "templateId": created.TemplateID, "serverName": created.ServerName, "enabled": created.Enabled})
	c.JSON(http.StatusCreated, s.bindingToJSON(created))
}

func (s *Server) updateBotConnector(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	bindingID := c.Param("bindingId")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	if !s.requireCanManageBotConnectors(c, owner, agentID) {
		return
	}
	existing, err := s.loadBotConnectorBinding(c.Request.Context(), owner, agentID, bindingID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector binding not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	var req botConnectorPatchReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	existingSecrets, err := s.decryptConnectorSecrets(existing.SecretsCiphertext)
	if err != nil {
		if !s.getKeyRing().HasPrimaryKey() {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, "failed to decrypt existing connector secrets")
		}
		return
	}
	serverName := existing.ServerName
	if req.ServerName != nil && strings.TrimSpace(*req.ServerName) != "" {
		serverName = strings.TrimSpace(*req.ServerName)
		if err := validateConnectorServerName(serverName); err != nil {
			writeErr(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	params, secrets := splitConnectorInputs(
		existing.Template.ParamsSchema,
		existing.Params,
		existingSecrets,
		req.Params,
		req.Secrets,
		req.Values,
	)
	if _, err := renderConnectorSpec(existing.Template, serverName, params, secrets); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	ciphertext, err := s.encryptConnectorSecrets(secrets)
	if err != nil {
		if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeErr(c, http.StatusInternalServerError, "failed to encrypt connector secrets")
		}
		return
	}
	paramsJSON, _ := json.Marshal(params)
	now := nowMillis()
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.bot_connector_bindings
		 SET server_name=$1, enabled=$2, params_json=$3, secrets_ciphertext=$4, updated_at=$5
		 WHERE owner_id=$6 AND agent_id=$7 AND binding_id=$8`,
		serverName, enabled, string(paramsJSON), ciphertext, now, owner, agentID, bindingID,
	); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(c, http.StatusConflict, "connector serverName already exists on this bot")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.loadBotConnectorBinding(c.Request.Context(), owner, agentID, bindingID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.bot.update", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "bindingId": updated.BindingID, "templateId": updated.TemplateID, "serverName": updated.ServerName, "enabled": updated.Enabled})
	c.JSON(http.StatusOK, s.bindingToJSON(updated))
}

func (s *Server) deleteBotConnector(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	bindingID := c.Param("bindingId")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	if !s.requireCanManageBotConnectors(c, owner, agentID) {
		return
	}
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM cp.bot_connector_bindings WHERE owner_id=$1 AND agent_id=$2 AND binding_id=$3`,
		owner, agentID, bindingID,
	)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(c, http.StatusNotFound, "connector binding not found")
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "connector.bot.delete", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "bindingId": bindingID})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "bindingId": bindingID})
}

func computeRuntimeConnectorsRevision(bindings []botConnectorBindingRow) string {
	h := sha256.New()
	if len(bindings) == 0 {
		h.Write([]byte("empty"))
		return hex.EncodeToString(h.Sum(nil))
	}
	for _, b := range bindings {
		paramsJSON, _ := json.Marshal(b.Params)
		headersJSON, _ := json.Marshal(b.Template.HeadersTemplate)
		queryJSON, _ := json.Marshal(b.Template.QueryParamsTemplate)
		secretHash := sha256.Sum256(b.SecretsCiphertext)
		fmt.Fprintf(h, "%s|%s|%s|%d|%d|%s|%s|%s|%s|%s|%x\n",
			b.BindingID, b.TemplateID, b.ServerName, b.UpdatedAt, b.Template.UpdatedAt,
			b.Template.Transport, b.Template.URLTemplate,
			string(headersJSON), string(queryJSON), string(paramsJSON), secretHash,
		)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Server) internalAgentConnectorsRuntime(c *gin.Context) {
	// Explicit internal token verification (defense-in-depth alongside internalMiddleware).
	providedTok := strings.TrimSpace(c.GetHeader("X-Builder-Internal-Token"))
	if s.cfg.InternalToken == "" || subtle.ConstantTimeCompare([]byte(providedTok), []byte(s.cfg.InternalToken)) != 1 {
		writeErr(c, http.StatusUnauthorized, "invalid internal token")
		return
	}
	agentID := strings.TrimSpace(c.Param("agentId"))
	if agentID == "" {
		agentID = strings.TrimSpace(c.Query("agentId"))
	}
	ownerID := strings.TrimSpace(c.Param("ownerId"))
	if ownerID == "" {
		ownerID = strings.TrimSpace(c.Query("ownerId"))
	}
	if ownerID == "" {
		ownerID = strings.TrimSpace(c.GetHeader("X-Owner-Id"))
	}
	if ownerID == "" {
		ownerID = strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	}
	if agentID == "" || ownerID == "" {
		writeErr(c, http.StatusBadRequest, "agent id and ownerId are required")
		return
	}
	callerUserID := strings.TrimSpace(c.GetHeader(headerCallerUser))
	if !isValidHumanCaller(callerUserID) {
		callerUserID = ""
	}
	dataScopeMode := strings.TrimSpace(c.GetHeader(headerDataScopeMode))
	if dataScopeMode == "" {
		dataScopeMode = dataScopeModeLegacy
	}
	servers, revision, personalInjected, err := s.resolveRuntimeConnectorsForScope(c.Request.Context(), ownerID, agentID, callerUserID, dataScopeMode)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ownerId":          ownerID,
		"agentId":          agentID,
		"revision":         revision,
		"personalInjected": personalInjected,
		"servers":          servers,
	})
}
