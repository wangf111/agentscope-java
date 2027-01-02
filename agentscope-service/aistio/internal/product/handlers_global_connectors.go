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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const globalConnectorsMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.global_connectors (
    connector_id       TEXT PRIMARY KEY,
    scope              TEXT NOT NULL,
    owner_id           TEXT NOT NULL,
    template_id        TEXT NOT NULL,
    server_name        TEXT NOT NULL,
    display_name       TEXT NOT NULL DEFAULT '',
    enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    params_json        TEXT NOT NULL DEFAULT '{}',
    secrets_ciphertext BYTEA,
    last_test_status   TEXT NOT NULL DEFAULT '',
    last_test_message  TEXT NOT NULL DEFAULT '',
    last_test_at       BIGINT NOT NULL DEFAULT 0,
    created_by         TEXT NOT NULL DEFAULT '',
    created_at         BIGINT NOT NULL,
    updated_at         BIGINT NOT NULL,
    UNIQUE (scope, owner_id, server_name)
);

CREATE INDEX IF NOT EXISTS idx_global_connectors_scope_owner
    ON cp.global_connectors (scope, owner_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS cp.bot_connector_policies (
    owner_id                    TEXT NOT NULL,
    agent_id                    TEXT NOT NULL,
    mode                        TEXT NOT NULL DEFAULT 'inherit_all',
    allowed_connector_ids_json  TEXT NOT NULL DEFAULT '[]',
    updated_by                  TEXT NOT NULL DEFAULT '',
    updated_at                  BIGINT NOT NULL,
    PRIMARY KEY (owner_id, agent_id)
);
`

const (
	globalConnectorScopeOrg      = "org"
	globalConnectorScopePersonal = "personal"

	botConnectorPolicyInheritAll = "inherit_all"
	botConnectorPolicyAllowlist  = "allowlist"
)

type globalConnectorRow struct {
	ConnectorID       string
	Scope             string
	OwnerID           string
	TemplateID        string
	ServerName        string
	DisplayName       string
	Enabled           bool
	Params            map[string]string
	SecretsCiphertext []byte
	LastTestStatus    string
	LastTestMessage   string
	LastTestAt        int64
	CreatedBy         string
	CreatedAt         int64
	UpdatedAt         int64
	Template          connectorTemplateRow
}

type globalConnectorCreateReq struct {
	Scope       string            `json:"scope"`
	TemplateID  string            `json:"templateId"`
	ServerName  string            `json:"serverName"`
	DisplayName string            `json:"displayName"`
	Enabled     *bool             `json:"enabled"`
	Params      map[string]string `json:"params"`
	Secrets     map[string]string `json:"secrets"`
	Values      map[string]string `json:"values"`
}

type globalConnectorPatchReq struct {
	ServerName  *string           `json:"serverName"`
	DisplayName *string           `json:"displayName"`
	Enabled     *bool             `json:"enabled"`
	Params      map[string]string `json:"params"`
	Secrets     map[string]string `json:"secrets"`
	Values      map[string]string `json:"values"`
}

type botConnectorPolicyRow struct {
	OwnerID             string
	AgentID             string
	Mode                string
	AllowedConnectorIDs []string
	UpdatedBy           string
	UpdatedAt           int64
}

type botConnectorPolicyPutReq struct {
	Mode                string   `json:"mode"`
	AllowedConnectorIDs []string `json:"allowedConnectorIds"`
}

func (s *Server) registerGlobalConnectors(r gin.IRouter) {
	r.GET("/api/global-connectors", s.listGlobalConnectors)
	r.POST("/api/global-connectors", s.createGlobalConnector)
	r.PATCH("/api/global-connectors/:id", s.updateGlobalConnector)
	r.DELETE("/api/global-connectors/:id", s.deleteGlobalConnector)
	r.POST("/api/global-connectors/:id/test", s.testGlobalConnector)

	r.GET("/api/agents/:id/connector-policy", s.getBotConnectorPolicy)
	r.PUT("/api/agents/:id/connector-policy", s.updateBotConnectorPolicy)
}

func (s *Server) resolveGlobalConnectorActorID(c *gin.Context) string {
	return strings.TrimSpace(s.ResolveAuditActorID(c, currentUserID(c)))
}

func (s *Server) canManageOrgGlobalConnectors(c *gin.Context) bool {
	return hasRole(currentRoles(c), "admin")
}

func normalizeGlobalConnectorScope(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case globalConnectorScopeOrg:
		return globalConnectorScopeOrg, nil
	case globalConnectorScopePersonal:
		return globalConnectorScopePersonal, nil
	default:
		return "", fmt.Errorf("scope must be org or personal")
	}
}

func normalizeBotConnectorPolicyMode(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", botConnectorPolicyInheritAll:
		return botConnectorPolicyInheritAll, nil
	case botConnectorPolicyAllowlist:
		return botConnectorPolicyAllowlist, nil
	default:
		return "", fmt.Errorf("mode must be inherit_all or allowlist")
	}
}

func scanGlobalConnectorRow(scan func(dest ...any) error) (globalConnectorRow, error) {
	var row globalConnectorRow
	var paramsJSON string
	var headersJSON, queryJSON, schemaJSON, allowedScopesJSON, authConfigJSON string
	err := scan(
		&row.ConnectorID, &row.Scope, &row.OwnerID, &row.TemplateID, &row.ServerName, &row.DisplayName,
		&row.Enabled, &paramsJSON, &row.SecretsCiphertext,
		&row.LastTestStatus, &row.LastTestMessage, &row.LastTestAt,
		&row.CreatedBy, &row.CreatedAt, &row.UpdatedAt,
		&row.Template.TemplateID, &row.Template.Name, &row.Template.Description, &row.Template.Icon, &row.Template.Category,
		&row.Template.Transport, &row.Template.URLTemplate, &headersJSON, &queryJSON, &schemaJSON,
		&allowedScopesJSON, &authConfigJSON,
		&row.Template.Builtin, &row.Template.Published, &row.Template.CreatedBy, &row.Template.CreatedAt, &row.Template.UpdatedAt,
	)
	if err != nil {
		return row, err
	}
	row.Params = map[string]string{}
	_ = json.Unmarshal([]byte(paramsJSON), &row.Params)
	row.Template.HeadersTemplate = map[string]string{}
	row.Template.QueryParamsTemplate = map[string]string{}
	_ = json.Unmarshal([]byte(headersJSON), &row.Template.HeadersTemplate)
	_ = json.Unmarshal([]byte(queryJSON), &row.Template.QueryParamsTemplate)
	_ = json.Unmarshal([]byte(schemaJSON), &row.Template.ParamsSchema)
	_ = json.Unmarshal([]byte(allowedScopesJSON), &row.Template.AllowedScopes)
	_ = json.Unmarshal([]byte(authConfigJSON), &row.Template.AuthConfig)
	if row.Template.ParamsSchema == nil {
		row.Template.ParamsSchema = []ConnectorParamSchema{}
	}
	if row.Template.AllowedScopes == nil {
		row.Template.AllowedScopes = []string{}
	}
	return row, nil
}

const globalConnectorSelectPrefix = `
SELECT g.connector_id, g.scope, g.owner_id, g.template_id, g.server_name, g.display_name,
       g.enabled, g.params_json, g.secrets_ciphertext,
       g.last_test_status, g.last_test_message, g.last_test_at,
       g.created_by, g.created_at, g.updated_at,
       t.template_id, t.name, t.description, t.icon, t.category, t.transport, t.url_template,
       t.headers_template_json, t.query_params_template_json, t.params_schema_json,
       t.allowed_scopes_json, t.auth_config_json,
       t.builtin, t.published, t.created_by, t.created_at, t.updated_at
FROM cp.global_connectors g
JOIN cp.connector_templates t ON t.template_id = g.template_id
`

func (s *Server) loadGlobalConnector(ctx context.Context, connectorID string) (globalConnectorRow, error) {
	row, err := scanGlobalConnectorRow(s.db.Pool.QueryRow(
		ctx,
		globalConnectorSelectPrefix+` WHERE g.connector_id=$1`,
		connectorID,
	).Scan)
	if err != nil {
		return row, err
	}
	if err := s.decryptConnectorTemplate(&row.Template); err != nil {
		return globalConnectorRow{}, err
	}
	return row, nil
}

func (s *Server) loadVisibleGlobalConnectors(ctx context.Context, actorID, scopeFilter string, onlyEnabled bool) ([]globalConnectorRow, error) {
	var where []string
	var args []any
	switch strings.ToLower(strings.TrimSpace(scopeFilter)) {
	case globalConnectorScopeOrg:
		where = append(where, "g.scope = 'org'")
	case globalConnectorScopePersonal:
		args = append(args, actorID)
		where = append(where, fmt.Sprintf("(g.scope = 'personal' AND g.owner_id = $%d)", len(args)))
	default:
		args = append(args, actorID)
		where = append(where, fmt.Sprintf("(g.scope = 'org' OR (g.scope = 'personal' AND g.owner_id = $%d))", len(args)))
	}
	if onlyEnabled {
		where = append(where, "g.enabled = TRUE")
	}
	q := globalConnectorSelectPrefix + " WHERE " + strings.Join(where, " AND ") + " ORDER BY g.scope ASC, g.updated_at DESC, g.server_name ASC"
	rows, err := s.db.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]globalConnectorRow, 0)
	for rows.Next() {
		item, err := scanGlobalConnectorRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		if err := s.decryptConnectorTemplate(&item.Template); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Server) globalConnectorToJSON(row globalConnectorRow) gin.H {
	secretKeys := make([]string, 0)
	if len(row.SecretsCiphertext) > 0 {
		if secrets, err := s.decryptConnectorSecrets(row.SecretsCiphertext); err == nil {
			for k, v := range secrets {
				if strings.TrimSpace(v) != "" {
					secretKeys = append(secretKeys, k)
				}
			}
			sort.Strings(secretKeys)
		}
	}
	maskedParams := make(map[string]string, len(row.Params)+len(secretKeys))
	for k, v := range row.Params {
		maskedParams[k] = v
	}
	for _, k := range secretKeys {
		maskedParams[k] = connectorSecretMask
	}
	displayName := strings.TrimSpace(row.DisplayName)
	if displayName == "" {
		displayName = row.Template.Name
		if displayName == "" {
			displayName = row.ServerName
		}
	}
	return gin.H{
		"connectorId":          row.ConnectorID,
		"scope":                row.Scope,
		"ownerId":              row.OwnerID,
		"templateId":           row.TemplateID,
		"templateName":         row.Template.Name,
		"serverName":           row.ServerName,
		"displayName":          displayName,
		"enabled":              row.Enabled,
		"params":               maskedParams,
		"secretKeysConfigured": secretKeys,
		"lastTestStatus":       row.LastTestStatus,
		"lastTestMessage":      row.LastTestMessage,
		"lastTestAt":           row.LastTestAt,
		"createdBy":            row.CreatedBy,
		"createdAt":            row.CreatedAt,
		"updatedAt":            row.UpdatedAt,
		"template":             row.Template.toJSON(),
	}
}

func (s *Server) listGlobalConnectors(c *gin.Context) {
	actorID := s.resolveGlobalConnectorActorID(c)
	if actorID == "" {
		writeErr(c, http.StatusUnauthorized, "authentication required")
		return
	}
	scopeFilter := strings.ToLower(strings.TrimSpace(c.DefaultQuery("scope", "all")))
	if scopeFilter != "" && scopeFilter != "all" && scopeFilter != globalConnectorScopeOrg && scopeFilter != globalConnectorScopePersonal {
		writeErr(c, http.StatusBadRequest, "scope must be all, org, or personal")
		return
	}
	rows, err := s.loadVisibleGlobalConnectors(c.Request.Context(), actorID, scopeFilter, false)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, s.globalConnectorToJSON(row))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":        items,
		"canManageOrg": s.canManageOrgGlobalConnectors(c),
	})
}

func (s *Server) createGlobalConnector(c *gin.Context) {
	actorID := s.resolveGlobalConnectorActorID(c)
	if actorID == "" {
		writeErr(c, http.StatusUnauthorized, "authentication required")
		return
	}
	var req globalConnectorCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	scope, err := normalizeGlobalConnectorScope(req.Scope)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	var ownerID string
	if scope == globalConnectorScopeOrg {
		if !s.canManageOrgGlobalConnectors(c) {
			writeErr(c, http.StatusForbidden, "仅管理员可创建企业公共全局连接器")
			return
		}
		ownerID = globalConnectorScopeOrg
	} else {
		// Strictly bind personal connector to the verified real actor.
		ownerID = actorID
	}

	templateID := strings.TrimSpace(req.TemplateID)
	if templateID == "" {
		writeErr(c, http.StatusBadRequest, "templateId is required")
		return
	}
	tpl, err := s.loadConnectorTemplate(c.Request.Context(), templateID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "connector template not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !tpl.Published && !s.canManageOrgGlobalConnectors(c) {
		writeErr(c, http.StatusForbidden, "connector template is not published")
		return
	}
	if err := validateTemplateAllowedScope(tpl, scope); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}

	serverName := strings.TrimSpace(req.ServerName)
	if serverName == "" {
		serverName = defaultServerNameFromTemplate(tpl.TemplateID)
	}
	if err := validateConnectorServerName(serverName); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" {
		displayName = tpl.Name
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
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
	now := nowMillis()
	connectorID := shortID("gc_")
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.global_connectors (
		    connector_id, scope, owner_id, template_id, server_name, display_name,
		    enabled, params_json, secrets_ciphertext,
		    last_test_status, last_test_message, last_test_at,
		    created_by, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'','',0,$10,$11,$12)`,
		connectorID, scope, ownerID, tpl.TemplateID, serverName, displayName,
		enabled, string(paramsJSON), ciphertext,
		actorID, now, now,
	); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(c, http.StatusConflict, "同范围内已存在相同 serverName 的全局连接器")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	created, err := s.loadGlobalConnector(c.Request.Context(), connectorID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, actorID, "connector.global.create", "global_connector", created.ConnectorID, "success", "api", map[string]any{
		"connectorId": created.ConnectorID,
		"scope":       created.Scope,
		"templateId":  created.TemplateID,
		"serverName":  created.ServerName,
		"enabled":     created.Enabled,
	})
	c.JSON(http.StatusCreated, s.globalConnectorToJSON(created))
}

func (s *Server) authorizeGlobalConnectorMutation(c *gin.Context, existing globalConnectorRow) (string, bool) {
	actorID := s.resolveGlobalConnectorActorID(c)
	if actorID == "" {
		writeErr(c, http.StatusUnauthorized, "authentication required")
		return "", false
	}
	if existing.Scope == globalConnectorScopePersonal {
		// Strict personal isolation: even admin cannot access/modify/delete/test another user's personal connector.
		if existing.OwnerID != actorID {
			writeErr(c, http.StatusForbidden, "仅本人可操作个人全局连接器")
			return "", false
		}
		return actorID, true
	}
	if !s.canManageOrgGlobalConnectors(c) {
		writeErr(c, http.StatusForbidden, "仅管理员可管理企业公共全局连接器")
		return "", false
	}
	return actorID, true
}

func (s *Server) updateGlobalConnector(c *gin.Context) {
	connectorID := strings.TrimSpace(c.Param("id"))
	existing, err := s.loadGlobalConnector(c.Request.Context(), connectorID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "global connector not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	actorID, ok := s.authorizeGlobalConnectorMutation(c, existing)
	if !ok {
		return
	}
	var req globalConnectorPatchReq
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
	displayName := existing.DisplayName
	if req.DisplayName != nil {
		displayName = strings.TrimSpace(*req.DisplayName)
		if displayName == "" {
			displayName = existing.Template.Name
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
		`UPDATE cp.global_connectors
		 SET server_name=$1, display_name=$2, enabled=$3, params_json=$4, secrets_ciphertext=$5, updated_at=$6
		 WHERE connector_id=$7`,
		serverName, displayName, enabled, string(paramsJSON), ciphertext, now, connectorID,
	); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(c, http.StatusConflict, "同范围内已存在相同 serverName 的全局连接器")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateConnectorExchangeState(connectorID, existing.OwnerID)
	updated, err := s.loadGlobalConnector(c.Request.Context(), connectorID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, actorID, "connector.global.update", "global_connector", updated.ConnectorID, "success", "api", map[string]any{
		"connectorId": updated.ConnectorID,
		"scope":       updated.Scope,
		"serverName":  updated.ServerName,
		"enabled":     updated.Enabled,
	})
	c.JSON(http.StatusOK, s.globalConnectorToJSON(updated))
}

func (s *Server) deleteGlobalConnector(c *gin.Context) {
	connectorID := strings.TrimSpace(c.Param("id"))
	existing, err := s.loadGlobalConnector(c.Request.Context(), connectorID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "global connector not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	actorID, ok := s.authorizeGlobalConnectorMutation(c, existing)
	if !ok {
		return
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM cp.global_connectors WHERE connector_id=$1`,
		connectorID,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateConnectorExchangeState(connectorID, existing.OwnerID)
	s.recordAuditFromContext(c, actorID, "connector.global.delete", "global_connector", connectorID, "success", "api", map[string]any{
		"connectorId": connectorID,
		"scope":       existing.Scope,
		"serverName":  existing.ServerName,
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "connectorId": connectorID})
}

// validateConnectorProbeURL validates the rendered MCP endpoint URL against SSRF rules.
func validateConnectorProbeURL(rawURL string, allowLoopbackOverride *bool, lookup ipLookupFunc) (string, error) {
	cleaned := strings.TrimSpace(rawURL)
	if cleaned == "" {
		return "", fmt.Errorf("连接器端点 URL 不能为空")
	}
	u, err := url.Parse(cleaned)
	if err != nil {
		return "", fmt.Errorf("连接器端点 URL 格式不合法")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("连接器端点仅允许 http 或 https 协议")
	}
	if u.User != nil {
		return "", fmt.Errorf("连接器端点不允许包含用户名或密码信息")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("连接器端点必须包含有效主机名")
	}
	allowLoopback := isLoopbackAllowedForHost(host)
	if allowLoopbackOverride != nil {
		allowLoopback = *allowLoopbackOverride
	}
	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		if !allowLoopback {
			return "", fmt.Errorf("禁止访问本地回环地址（localhost）")
		}
		return cleaned, nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
			return "", err
		}
		return cleaned, nil
	}
	if lookup == nil {
		lookup = net.LookupIP
	}
	ips, err := lookup(host)
	if err != nil || len(ips) == 0 {
		return "", fmt.Errorf("无法解析目标主机 IP 地址")
	}
	for _, ip := range ips {
		if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
			return "", err
		}
	}
	return cleaned, nil
}

func (s *Server) buildConnectorProbeClient(allowLoopbackOverride *bool) *http.Client {
	if s.connectorProbeClient != nil {
		return s.connectorProbeClient
	}
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid target address")
			}
			allowLoopback := isLoopbackAllowedForHost(host)
			if allowLoopbackOverride != nil {
				allowLoopback = *allowLoopbackOverride
			}
			if ip := net.ParseIP(host); ip != nil {
				if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
					return nil, err
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("无法解析目标主机 IP 地址")
			}
			for _, ip := range ips {
				if err := validateResolvedModelIP(ip, allowLoopback); err != nil {
					return nil, err
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
	}
	return &http.Client{
		Timeout:   6 * time.Second,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("重定向次数过多")
			}
			_, err := validateConnectorProbeURL(req.URL.String(), allowLoopbackOverride, nil)
			return err
		},
	}
}

func (s *Server) probeMCPConnector(ctx context.Context, spec runtimeConnectorServer) (int, error) {
	return s.probeMCPConnectorWithAuth(ctx, spec, nil)
}

func (s *Server) probeMCPConnectorWithAuth(
	ctx context.Context,
	spec runtimeConnectorServer,
	fetchBearer func(ctx context.Context, forceRefresh bool) (string, error),
) (int, error) {
	if _, err := validateConnectorProbeURL(spec.URL, s.connectorProbeAllowLoopback, nil); err != nil {
		return 0, err
	}
	targetURL, err := url.Parse(spec.URL)
	if err != nil {
		return 0, fmt.Errorf("连接器端点 URL 格式不合法")
	}
	if len(spec.QueryParams) > 0 {
		q := targetURL.Query()
		for k, v := range spec.QueryParams {
			q.Set(k, v)
		}
		targetURL.RawQuery = q.Encode()
	}

	probeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := s.buildConnectorProbeClient(s.connectorProbeAllowLoopback)

	protocol := "2025-03-26"
	sessionID := ""

	doRPC := func(method string, id int, params any) (json.RawMessage, error) {
		payload := map[string]any{
			"jsonrpc": "2.0",
			"method":  method,
			"params":  params,
		}
		if id > 0 {
			payload["id"] = id
		}
		body, _ := json.Marshal(payload)

		maxAttempts := 1
		if fetchBearer != nil {
			maxAttempts = 2
		}
		for attempt := 0; attempt < maxAttempts; attempt++ {
			req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, targetURL.String(), bytes.NewReader(body))
			if err != nil {
				return nil, fmt.Errorf("构造探测请求失败")
			}
			for k, v := range spec.Headers {
				req.Header.Set(k, v)
			}
			if fetchBearer != nil {
				tok, tokErr := fetchBearer(probeCtx, attempt > 0)
				if tokErr != nil {
					return nil, tokErr
				}
				req.Header.Set("Authorization", "Bearer "+tok)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if method != "initialize" {
				req.Header.Set("MCP-Protocol-Version", protocol)
			}
			if sessionID != "" {
				req.Header.Set("Mcp-Session-Id", sessionID)
			}
			resp, err := client.Do(req)
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					return nil, fmt.Errorf("连接超时（10 秒）")
				}
				return nil, fmt.Errorf("MCP 端点连接失败")
			}
			if resp.StatusCode == http.StatusUnauthorized && fetchBearer != nil && attempt == 0 {
				resp.Body.Close()
				continue
			}
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return nil, fmt.Errorf("鉴权失败（HTTP %d），请检查连接器凭证", resp.StatusCode)
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return nil, fmt.Errorf("MCP 端点返回异常状态（HTTP %d）", resp.StatusCode)
			}
			if method == "initialize" {
				sessionID = strings.TrimSpace(resp.Header.Get("Mcp-Session-Id"))
			}
			if id == 0 {
				return nil, nil
			}
			raw, err := readMCPProbeResponse(resp, id)
			if err != nil {
				return nil, fmt.Errorf("MCP 响应解析失败")
			}
			return raw, nil
		}
		return nil, fmt.Errorf("MCP 端点连接失败")
	}

	rawInit, err := doRPC("initialize", 1, map[string]any{
		"protocolVersion": protocol,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]string{
			"name":    "agentscope-global-connector-check",
			"version": "1.0",
		},
	})
	if err != nil {
		return 0, err
	}
	var initResp struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := json.Unmarshal(rawInit, &initResp); err == nil && strings.TrimSpace(initResp.ProtocolVersion) != "" {
		protocol = strings.TrimSpace(initResp.ProtocolVersion)
	}

	_, _ = doRPC("notifications/initialized", 0, map[string]any{})

	rawTools, err := doRPC("tools/list", 2, map[string]any{})
	if err != nil {
		// Initialize succeeded even if server does not implement tools/list.
		return 0, nil
	}
	var toolsResp struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rawTools, &toolsResp); err != nil {
		return 0, nil
	}
	return len(toolsResp.Tools), nil
}

func (s *Server) testGlobalConnector(c *gin.Context) {
	connectorID := strings.TrimSpace(c.Param("id"))
	existing, err := s.loadGlobalConnector(c.Request.Context(), connectorID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeErr(c, http.StatusNotFound, "global connector not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	actorID, ok := s.authorizeGlobalConnectorMutation(c, existing)
	if !ok {
		return
	}
	secrets, err := s.decryptConnectorSecrets(existing.SecretsCiphertext)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, "failed to decrypt connector secrets")
		return
	}
	spec, err := renderConnectorSpec(existing.Template, existing.ServerName, existing.Params, secrets)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}

	now := nowMillis()
	var toolCount int
	var probeErr error
	authMode, modeErr := resolveConnectorAuthMode(existing.Template, existing.Params)
	if modeErr != nil {
		probeErr = modeErr
	} else if authMode == connectorAuthModeOAuth2TokenExchange {
		exchangeCfg, cfgErr := resolveTokenExchangeConfig(existing.Template, existing.Params, secrets, true)
		if cfgErr != nil {
			probeErr = cfgErr
		} else if _, urlErr := validateConnectorProbeURL(exchangeCfg.TokenURL, s.connectorProbeAllowLoopback, nil); urlErr != nil {
			probeErr = fmt.Errorf("换票端点校验失败: %w", urlErr)
		} else {
			tokenClient := s.buildConnectorTokenExchangeHTTPClient()
			toolCount, probeErr = s.probeMCPConnectorWithAuth(c.Request.Context(), spec, func(pctx context.Context, forceRefresh bool) (string, error) {
				if forceRefresh {
					s.tokenCache().Invalidate(existing.ConnectorID, existing.OwnerID)
				}
				return s.tokenCache().GetOrExchange(pctx, existing.ConnectorID, existing.OwnerID, exchangeCfg, tokenClient, forceRefresh)
			})
		}
	} else {
		toolCount, probeErr = s.probeMCPConnector(c.Request.Context(), spec)
	}
	status := "ok"
	message := fmt.Sprintf("连通正常 · %d 个工具", toolCount)
	if probeErr != nil {
		status = "error"
		message = probeErr.Error()
	}

	_, _ = s.db.Pool.Exec(c.Request.Context(),
		`UPDATE cp.global_connectors
		 SET last_test_status=$1, last_test_message=$2, last_test_at=$3
		 WHERE connector_id=$4`,
		status, message, now, connectorID,
	)
	s.recordAuditFromContext(c, actorID, "connector.global.test", "global_connector", connectorID, status, "api", map[string]any{
		"connectorId": connectorID,
		"scope":       existing.Scope,
		"serverName":  existing.ServerName,
		"status":      status,
		"toolCount":   toolCount,
	})
	c.JSON(http.StatusOK, gin.H{
		"ok":        probeErr == nil,
		"status":    status,
		"message":   message,
		"toolCount": toolCount,
		"testedAt":  now,
	})
}

func (s *Server) loadBotConnectorPolicy(ctx context.Context, ownerID, agentID string) (botConnectorPolicyRow, error) {
	policy := botConnectorPolicyRow{
		OwnerID:             ownerID,
		AgentID:             agentID,
		Mode:                botConnectorPolicyInheritAll,
		AllowedConnectorIDs: []string{},
	}
	var allowedJSON string
	err := s.db.Pool.QueryRow(ctx,
		`SELECT mode, allowed_connector_ids_json, updated_by, updated_at
		 FROM cp.bot_connector_policies
		 WHERE owner_id=$1 AND agent_id=$2`,
		ownerID, agentID,
	).Scan(&policy.Mode, &allowedJSON, &policy.UpdatedBy, &policy.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return policy, nil
		}
		return policy, err
	}
	policy.AllowedConnectorIDs = parseStringSlice(allowedJSON)
	if policy.Mode != botConnectorPolicyAllowlist {
		policy.Mode = botConnectorPolicyInheritAll
	}
	return policy, nil
}

func (s *Server) loadCandidateGlobalConnectorsForBot(ctx context.Context, ownerID, agentID, callerUserID string) ([]globalConnectorRow, bool, error) {
	return s.loadCandidateGlobalConnectorsForBotScope(ctx, ownerID, agentID, callerUserID, dataScopeModeLegacy)
}

func (s *Server) loadCandidateGlobalConnectorsForBotScope(ctx context.Context, ownerID, agentID, callerUserID, dataScopeMode string) ([]globalConnectorRow, bool, error) {
	mode := strings.TrimSpace(dataScopeMode)
	if mode == "" {
		mode = dataScopeModeLegacy
	}
	if mode == dataScopeModeShared {
		rows, err := s.loadVisibleGlobalConnectors(ctx, "", globalConnectorScopeOrg, true)
		return rows, true, err
	}
	if mode == dataScopeModeCaller {
		personalOwner := personalOwnerForScope(mode, ownerID, callerUserID)
		if personalOwner != "" {
			rows, err := s.loadVisibleGlobalConnectors(ctx, personalOwner, "all", true)
			return rows, false, err
		}
		rows, err := s.loadVisibleGlobalConnectors(ctx, "", globalConnectorScopeOrg, true)
		return rows, false, err
	}
	personalOwner, isPublic := s.resolveBotPersonalConnectorOwner(ctx, ownerID, agentID, callerUserID)
	if personalOwner != "" {
		rows, err := s.loadVisibleGlobalConnectors(ctx, personalOwner, "all", true)
		return rows, isPublic, err
	}
	rows, err := s.loadVisibleGlobalConnectors(ctx, "", globalConnectorScopeOrg, true)
	return rows, isPublic, err
}

func filterGlobalConnectorsByPolicy(candidates []globalConnectorRow, policy botConnectorPolicyRow) []globalConnectorRow {
	if policy.Mode != botConnectorPolicyAllowlist {
		return candidates
	}
	allowed := make(map[string]bool, len(policy.AllowedConnectorIDs))
	for _, id := range policy.AllowedConnectorIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			allowed[id] = true
		}
	}
	out := make([]globalConnectorRow, 0, len(candidates))
	for _, row := range candidates {
		if allowed[row.ConnectorID] {
			out = append(out, row)
		}
	}
	return out
}

func (s *Server) buildBotConnectorPolicyView(ctx context.Context, c *gin.Context, ownerID, agentID string) (gin.H, error) {
	policy, err := s.loadBotConnectorPolicy(ctx, ownerID, agentID)
	if err != nil {
		return nil, err
	}
	canManage, err := s.canManageBotConnectors(ctx, c, ownerID, agentID)
	if err != nil {
		return nil, err
	}
	callerUserID := s.resolveGlobalConnectorActorID(c)
	candidates, isPublic, err := s.loadCandidateGlobalConnectorsForBot(ctx, ownerID, agentID, callerUserID)
	if err != nil {
		return nil, err
	}
	effective := filterGlobalConnectorsByPolicy(candidates, policy)

	availableJSON := make([]gin.H, 0, len(candidates))
	for _, row := range candidates {
		availableJSON = append(availableJSON, s.globalConnectorToJSON(row))
	}
	effectiveJSON := make([]gin.H, 0, len(effective))
	for _, row := range effective {
		effectiveJSON = append(effectiveJSON, s.globalConnectorToJSON(row))
	}

	return gin.H{
		"ownerId":                   ownerID,
		"agentId":                   agentID,
		"isPublicBot":               isPublic,
		"mode":                      policy.Mode,
		"allowedConnectorIds":       policy.AllowedConnectorIDs,
		"canManage":                 canManage,
		"effectiveGlobalConnectors": effectiveJSON,
		"availableGlobalConnectors": availableJSON,
		"updatedBy":                 policy.UpdatedBy,
		"updatedAt":                 policy.UpdatedAt,
	}, nil
}

func (s *Server) getBotConnectorPolicy(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	view, err := s.buildBotConnectorPolicyView(c.Request.Context(), c, owner, agentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) updateBotConnectorPolicy(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	if !s.requireCanManageBotConnectors(c, owner, agentID) {
		return
	}
	var req botConnectorPolicyPutReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	mode, err := normalizeBotConnectorPolicyMode(req.Mode)
	if err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	dedup := make([]string, 0, len(req.AllowedConnectorIDs))
	seen := make(map[string]bool, len(req.AllowedConnectorIDs))
	for _, id := range req.AllowedConnectorIDs {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			dedup = append(dedup, id)
		}
	}
	allowedJSON, _ := json.Marshal(dedup)
	actorID := s.resolveGlobalConnectorActorID(c)
	now := nowMillis()
	if _, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.bot_connector_policies (owner_id, agent_id, mode, allowed_connector_ids_json, updated_by, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (owner_id, agent_id) DO UPDATE SET
		   mode = EXCLUDED.mode,
		   allowed_connector_ids_json = EXCLUDED.allowed_connector_ids_json,
		   updated_by = EXCLUDED.updated_by,
		   updated_at = EXCLUDED.updated_at`,
		owner, agentID, mode, string(allowedJSON), actorID, now,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, actorID, "connector.policy.update", "agent", agentID, "success", "api", map[string]any{
		"ownerId":      owner,
		"agentId":      agentID,
		"mode":         mode,
		"allowedCount": len(dedup),
	})
	view, err := s.buildBotConnectorPolicyView(c.Request.Context(), c, owner, agentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, view)
}

type mergedRuntimeConnectorEntry struct {
	priority   int // 3 = bot_binding, 2 = personal_global, 1 = org_global
	sourceKind string
	sourceID   string
	templateID string
	updatedAt  int64
	tplUpdated int64
	secretHash [32]byte
	spec       runtimeConnectorServer
}

// resolveRuntimeConnectors merges global connectors (filtered by bot policy) and historical
// bot_connector_bindings with strict deterministic precedence for duplicate server_name:
//
//	bot historical binding (3) > personal global connector (2) > org global connector (1).
func (s *Server) resolveRuntimeConnectors(ctx context.Context, ownerID, agentID, callerUserID string) ([]runtimeConnectorServer, string, bool, error) {
	return s.resolveRuntimeConnectorsForScope(ctx, ownerID, agentID, callerUserID, dataScopeModeLegacy)
}

func (s *Server) resolveRuntimeConnectorsForScope(ctx context.Context, ownerID, agentID, callerUserID, dataScopeMode string) ([]runtimeConnectorServer, string, bool, error) {
	policy, err := s.loadBotConnectorPolicy(ctx, ownerID, agentID)
	if err != nil {
		return nil, "", false, err
	}
	candidates, _, err := s.loadCandidateGlobalConnectorsForBotScope(ctx, ownerID, agentID, callerUserID, dataScopeMode)
	if err != nil {
		return nil, "", false, err
	}
	effectiveGlobals := filterGlobalConnectorsByPolicy(candidates, policy)

	bindings, err := s.loadBotConnectorBindings(ctx, ownerID, agentID, true)
	if err != nil {
		return nil, "", false, err
	}

	merged := make(map[string]mergedRuntimeConnectorEntry)

	putIfHigher := func(entry mergedRuntimeConnectorEntry) {
		cur, exists := merged[entry.spec.Name]
		if !exists || entry.priority > cur.priority {
			merged[entry.spec.Name] = entry
		}
	}

	// 1. Global connectors (org = priority 1, personal = priority 2)
	for _, g := range effectiveGlobals {
		secrets, err := s.decryptConnectorSecrets(g.SecretsCiphertext)
		if err != nil {
			continue
		}
		spec, err := renderConnectorSpec(g.Template, g.ServerName, g.Params, secrets)
		if err != nil {
			continue
		}
		if mode, mErr := resolveConnectorAuthMode(g.Template, g.Params); mErr == nil && mode == connectorAuthModeOAuth2TokenExchange {
			exchangeCfg, cfgErr := resolveTokenExchangeConfig(g.Template, g.Params, secrets, false)
			if cfgErr != nil {
				continue
			}
			internalBase := s.internalBaseURL()
			if internalBase == "" {
				continue
			}
			handle := s.proxyRegistry().Register(connectorProxyEntry{
				connectorID: g.ConnectorID,
				ownerUserID: g.OwnerID,
				serverName:  g.ServerName,
				upstreamURL: spec.URL,
				queryParams: spec.QueryParams,
				template:    g.Template,
				params:      g.Params,
				secrets:     secrets,
				configHash:  exchangeCfg.hash(),
			})
			spec.URL = internalBase + "/api/internal/connector-proxy/" + handle
			spec.QueryParams = nil
			spec.Headers = map[string]string{
				"X-Builder-Internal-Token": s.cfg.InternalToken,
			}
		}
		prio := 1
		kind := "global_org"
		if g.Scope == globalConnectorScopePersonal {
			prio = 2
			kind = "global_personal"
		}
		putIfHigher(mergedRuntimeConnectorEntry{
			priority:   prio,
			sourceKind: kind,
			sourceID:   g.ConnectorID,
			templateID: g.TemplateID,
			updatedAt:  g.UpdatedAt,
			tplUpdated: g.Template.UpdatedAt,
			secretHash: sha256.Sum256(g.SecretsCiphertext),
			spec:       spec,
		})
	}

	// 2. Historical bot bindings (priority 3 - highest precedence)
	for _, b := range bindings {
		secrets, err := s.decryptConnectorSecrets(b.SecretsCiphertext)
		if err != nil {
			continue
		}
		spec, err := renderConnectorSpec(b.Template, b.ServerName, b.Params, secrets)
		if err != nil {
			continue
		}
		putIfHigher(mergedRuntimeConnectorEntry{
			priority:   3,
			sourceKind: "bot_binding",
			sourceID:   b.BindingID,
			templateID: b.TemplateID,
			updatedAt:  b.UpdatedAt,
			tplUpdated: b.Template.UpdatedAt,
			secretHash: sha256.Sum256(b.SecretsCiphertext),
			spec:       spec,
		})
	}

	names := make([]string, 0, len(merged))
	for name := range merged {
		names = append(names, name)
	}
	sort.Strings(names)

	servers := make([]runtimeConnectorServer, 0, len(names))
	h := sha256.New()
	if len(names) == 0 {
		h.Write([]byte("empty"))
	} else {
		for _, name := range names {
			e := merged[name]
			servers = append(servers, e.spec)
			specJSON, _ := json.Marshal(e.spec)
			fmt.Fprintf(h, "%s|%s|%s|%d|%d|%x|%s\n",
				e.sourceKind, e.sourceID, e.templateID, e.updatedAt, e.tplUpdated, e.secretHash, string(specJSON),
			)
		}
	}
	personalInjected := false
	for _, name := range names {
		if merged[name].sourceKind == "global_personal" {
			personalInjected = true
			break
		}
	}
	return servers, hex.EncodeToString(h.Sum(nil)), personalInjected, nil
}
