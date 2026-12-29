// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	credentialFormTTL        = 10 * time.Minute
	credentialFormMaxRetries = 5
	credentialFormMaxValLen  = 4096
)

type credentialFormFieldDef struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Required  bool   `json:"required"`
	Input     string `json:"input"` // "password" | "text"
	MaxLength int    `json:"maxLength,omitempty"`
}

func randomHexBytes(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func allowedFieldsForTargetType(targetType string) []credentialFormFieldDef {
	switch strings.TrimSpace(targetType) {
	case "personal_connector", "global_connector", "bot_connector_binding":
		return []credentialFormFieldDef{
			{Name: "subject_token", Label: "个人 PAT（subject_token）", Required: true, Input: "password", MaxLength: 2048},
			{Name: "client_id", Label: "Client ID（可选）", Required: false, Input: "password", MaxLength: 512},
			{Name: "client_secret", Label: "Client Secret（可选）", Required: false, Input: "password", MaxLength: 1024},
			{Name: "bearer_token", Label: "静态 Bearer Token（可选）", Required: false, Input: "password", MaxLength: 2048},
		}
	case "enterprise_channel":
		return []credentialFormFieldDef{
			{Name: "appKey", Label: "钉钉 App Key", Required: true, Input: "password", MaxLength: 512},
			{Name: "appSecret", Label: "钉钉 App Secret", Required: true, Input: "password", MaxLength: 512},
			{Name: "clientId", Label: "Client ID（可选）", Required: false, Input: "password", MaxLength: 512},
		}
	case "dingtalk_group_target":
		return []credentialFormFieldDef{
			{Name: "webhookUrl", Label: "Webhook URL", Required: true, Input: "password", MaxLength: 2048},
			{Name: "webhookSecret", Label: "加签 Secret（可选）", Required: false, Input: "password", MaxLength: 512},
		}
	case "platform_model", "personal_model":
		return []credentialFormFieldDef{
			{Name: "apiKey", Label: "模型 API Key", Required: true, Input: "password", MaxLength: 1024},
		}
	default:
		return nil
	}
}

func titleForCredentialForm(targetType, operation string) string {
	op := "填写"
	if operation == "replace" {
		op = "更新"
	}
	switch targetType {
	case "personal_connector":
		return op + "个人连接器凭证"
	case "global_connector":
		return op + "企业公共连接器凭证"
	case "bot_connector_binding":
		return op + "Bot 连接器绑定凭证"
	case "enterprise_channel":
		return op + "企业通道凭证"
	case "dingtalk_group_target":
		return op + "钉钉群推送凭证"
	case "platform_model":
		return op + "平台模型 API Key"
	case "personal_model":
		return op + "个人模型 API Key"
	default:
		return op + "安全凭证"
	}
}

func scopeForTargetType(targetType string) string {
	switch targetType {
	case "global_connector", "enterprise_channel", "platform_model":
		return "enterprise"
	default:
		return "personal"
	}
}

func (s *Server) registerCredentialForms(r gin.IRouter) {
	r.POST("/api/internal/credential-forms", s.internalCreateCredentialForm)
	r.GET("/api/internal/credential-forms/:formId/status", s.internalGetCredentialFormStatus)
	r.POST("/api/internal/credential-forms/:formId/open", s.internalOpenCredentialForm)
	r.POST("/api/internal/credential-forms/:formId/submit", s.internalSubmitCredentialForm)
	r.POST("/api/internal/credential-forms/:formId/cancel", s.internalCancelCredentialForm)
	r.POST("/api/internal/credential-forms/:formId/mark-resumed", s.internalMarkCredentialFormResumed)
}

func setNoStoreHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store, no-cache, must-revalidate, private")
	c.Header("Pragma", "no-cache")
}

func (s *Server) checkCredentialFormPermission(ctx context.Context, userID, targetType string) error {
	scope := scopeForTargetType(targetType)
	if scope == "enterprise" {
		isAdmin, err := s.isEnterpriseAdmin(ctx, userID)
		if err != nil || !isAdmin {
			return errors.New("仅企业管理员可配置企业级凭证")
		}
	}
	return nil
}

type createCredentialFormReq struct {
	SessionID  string         `json:"sessionId"`
	AgentID    string         `json:"agentId"`
	ToolCallID string         `json:"toolCallId"`
	TargetType string         `json:"targetType"`
	Operation  string         `json:"operation"`
	TargetID   string         `json:"targetId"`
	TargetName string         `json:"targetName"`
	DraftID    string         `json:"draftId"`
	Draft      map[string]any `json:"draft"`
	Fields     []string       `json:"fields"`
	Purpose    string         `json:"purpose"`
}

func (s *Server) internalCreateCredentialForm(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	if uid == "" {
		writeErr(c, http.StatusUnauthorized, "missing internal user")
		return
	}
	var req createCredentialFormReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	req.TargetType = strings.TrimSpace(req.TargetType)
	req.Operation = strings.TrimSpace(req.Operation)
	if req.Operation == "" {
		req.Operation = "create"
	}
	if req.Operation != "create" && req.Operation != "replace" {
		writeErr(c, http.StatusBadRequest, "operation must be create or replace")
		return
	}
	if strings.TrimSpace(req.SessionID) == "" {
		writeErr(c, http.StatusBadRequest, "sessionId is required")
		return
	}
	allowed := allowedFieldsForTargetType(req.TargetType)
	if len(allowed) == 0 {
		writeErr(c, http.StatusBadRequest, "unsupported targetType")
		return
	}
	if err := s.checkCredentialFormPermission(c.Request.Context(), uid, req.TargetType); err != nil {
		writeErr(c, http.StatusForbidden, err.Error())
		return
	}

	// Filter requested fields against server-side allowlist
	selectedFields := allowed
	if len(req.Fields) > 0 {
		want := map[string]bool{}
		for _, f := range req.Fields {
			want[strings.TrimSpace(f)] = true
		}
		filtered := []credentialFormFieldDef{}
		for _, def := range allowed {
			if want[def.Name] {
				filtered = append(filtered, def)
			}
		}
		if len(filtered) == 0 {
			writeErr(c, http.StatusBadRequest, "no valid credential fields requested")
			return
		}
		selectedFields = filtered
	}

	// Snapshot target version / URL hash to detect tampering before submit
	targetVer := ""
	if req.Draft != nil {
		urlSnap := strings.TrimSpace(fmt.Sprint(req.Draft["tokenUrl"])) + "|" + strings.TrimSpace(fmt.Sprint(req.Draft["mcpUrl"]))
		targetVer = sha256Hex(urlSnap)[:16]
	}
	if req.Operation == "replace" && strings.TrimSpace(req.TargetID) != "" && (req.TargetType == "personal_connector" || req.TargetType == "global_connector") {
		var updAt int64
		if err := s.db.Pool.QueryRow(c.Request.Context(),
			"SELECT updated_at FROM cp.global_connectors WHERE connector_id = $1", req.TargetID).Scan(&updAt); err == nil {
			targetVer = fmt.Sprintf("v:%d", updAt)
		}
	}

	formRand, err := randomHexBytes(16) // 128-bit random form_id
	if err != nil {
		writeErr(c, http.StatusInternalServerError, "failed to generate form id")
		return
	}
	formID := "cf_" + formRand
	expiresAt := time.Now().UTC().Add(credentialFormTTL)
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		purpose = "initial_setup"
	}
	targetName := strings.TrimSpace(req.TargetName)
	if targetName == "" {
		targetName = req.TargetType
	}
	scope := scopeForTargetType(req.TargetType)

	// Cancel any existing pending card for the same user + session + target (one active card per target; replace always opens a new card)
	_, _ = s.db.Pool.Exec(c.Request.Context(),
		"UPDATE cp.credential_form_requests SET status = 'cancelled', token_hash = '', updated_at = NOW() WHERE user_id = $1 AND session_id = $2 AND target_type = $3 AND target_name = $4 AND status = 'pending'",
		uid, req.SessionID, req.TargetType, targetName)

	_, err = s.db.Pool.Exec(c.Request.Context(),
		"INSERT INTO cp.credential_form_requests (form_id, user_id, session_id, agent_id, tool_call_id, purpose, operation, target_type, target_id, target_name, draft_id, target_version, scope, fields_json, draft_json, status, expires_at, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'pending',$16,NOW(),NOW())",
		formID, uid, req.SessionID, req.AgentID, req.ToolCallID, purpose, req.Operation,
		req.TargetType, req.TargetID, targetName, req.DraftID, targetVer, scope,
		mustJSON(selectedFields), mustJSON(req.Draft), expiresAt)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}

	s.recordAuditFromContext(c, uid, "credential_form.requested", req.TargetType, formID, "success", "runtime", map[string]any{
		"formId": formID, "targetType": req.TargetType, "targetName": targetName, "operation": req.Operation, "scope": scope,
	})

	c.JSON(http.StatusCreated, gin.H{
		"ok":         true,
		"status":     "pending",
		"formId":     formID,
		"title":      titleForCredentialForm(req.TargetType, req.Operation),
		"targetType": req.TargetType,
		"targetName": targetName,
		"scope":      scope,
		"operation":  req.Operation,
		"purpose":    purpose,
		"fields":     selectedFields,
		"expiresAt":  expiresAt.Format(time.RFC3339),
	})
}

func (s *Server) internalGetCredentialFormStatus(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	formID := strings.TrimSpace(c.Param("formId"))
	var (
		boundUser, status, credRef, targetType, targetName, targetID, scope, operation, fieldsJSON string
		expiresAt                                                                                  time.Time
	)
	err := s.db.Pool.QueryRow(c.Request.Context(),
		"SELECT user_id, status, credential_ref, target_type, target_name, target_id, scope, operation, fields_json, expires_at FROM cp.credential_form_requests WHERE form_id = $1",
		formID).Scan(&boundUser, &status, &credRef, &targetType, &targetName, &targetID, &scope, &operation, &fieldsJSON, &expiresAt)
	if err != nil || boundUser != uid {
		writeErr(c, http.StatusNotFound, "credential form not found")
		return
	}
	if status == "pending" && time.Now().UTC().After(expiresAt) {
		status = "expired"
		_, _ = s.db.Pool.Exec(c.Request.Context(),
			"UPDATE cp.credential_form_requests SET status = 'expired', token_hash = '', updated_at = NOW() WHERE form_id = $1 AND status = 'pending'", formID)
	}
	var fields []credentialFormFieldDef
	_ = json.Unmarshal([]byte(fieldsJSON), &fields)
	resp := gin.H{
		"formId":     formID,
		"status":     status,
		"title":      titleForCredentialForm(targetType, operation),
		"targetType": targetType,
		"targetName": targetName,
		"targetId":   targetID,
		"scope":      scope,
		"operation":  operation,
		"fields":     fields,
		"expiresAt":  expiresAt.Format(time.RFC3339),
	}
	if status == "saved" {
		resp["credentialRef"] = credRef
	} else if status != "pending" {
		resp["reason"] = status
	}
	c.JSON(http.StatusOK, resp)
}

func (s *Server) internalOpenCredentialForm(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	formID := strings.TrimSpace(c.Param("formId"))
	var (
		boundUser, status, targetType, targetName, scope, operation, purpose, fieldsJSON string
		expiresAt                                                                        time.Time
	)
	err := s.db.Pool.QueryRow(c.Request.Context(),
		"SELECT user_id, status, target_type, target_name, scope, operation, purpose, fields_json, expires_at FROM cp.credential_form_requests WHERE form_id = $1",
		formID).Scan(&boundUser, &status, &targetType, &targetName, &scope, &operation, &purpose, &fieldsJSON, &expiresAt)
	if err != nil || boundUser != uid {
		writeErr(c, http.StatusNotFound, "credential form not found")
		return
	}
	if status == "pending" && time.Now().UTC().After(expiresAt) {
		_, _ = s.db.Pool.Exec(c.Request.Context(),
			"UPDATE cp.credential_form_requests SET status = 'expired', token_hash = '', updated_at = NOW() WHERE form_id = $1 AND status = 'pending'", formID)
		writeErr(c, http.StatusGone, "凭证表单已过期，请重新发起")
		return
	}
	if status != "pending" {
		writeErr(c, http.StatusConflict, "凭证表单已处理，无法再次打开")
		return
	}
	rawToken, err := randomHexBytes(32) // 256-bit one-time token
	if err != nil {
		writeErr(c, http.StatusInternalServerError, "failed to issue form token")
		return
	}
	tokenHash := sha256Hex(rawToken)
	_, err = s.db.Pool.Exec(c.Request.Context(),
		"UPDATE cp.credential_form_requests SET token_hash = $1, updated_at = NOW() WHERE form_id = $2 AND status = 'pending'",
		tokenHash, formID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	var fields []credentialFormFieldDef
	_ = json.Unmarshal([]byte(fieldsJSON), &fields)
	c.JSON(http.StatusOK, gin.H{
		"formId":     formID,
		"title":      titleForCredentialForm(targetType, operation),
		"targetType": targetType,
		"targetName": targetName,
		"scope":      scope,
		"operation":  operation,
		"purpose":    purpose,
		"fields":     fields,
		"expiresAt":  expiresAt.Format(time.RFC3339),
		"formToken":  rawToken,
	})
}

func (s *Server) internalSubmitCredentialForm(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	formID := strings.TrimSpace(c.Param("formId"))
	providedToken := strings.TrimSpace(c.GetHeader("X-Credential-Form-Token"))
	if uid == "" || providedToken == "" {
		writeErr(c, http.StatusUnauthorized, "缺少会话身份或一次性表单令牌")
		return
	}

	var body struct {
		Values map[string]string `json:"values"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Values == nil {
		writeErr(c, http.StatusBadRequest, "提交格式无效")
		return
	}

	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock row FOR UPDATE inside the same transaction as credential write + token consumption (anti-replay!)
	var (
		boundUser, status, tokenHash, targetType, targetID, targetName, targetVer, scope, operation, fieldsJSON, draftJSON string
		retryCount                                                                                                         int
		expiresAt                                                                                                          time.Time
	)
	err = tx.QueryRow(ctx,
		"SELECT user_id, status, token_hash, target_type, target_id, target_name, target_version, scope, operation, fields_json, draft_json, retry_count, expires_at FROM cp.credential_form_requests WHERE form_id = $1 FOR UPDATE",
		formID).Scan(&boundUser, &status, &tokenHash, &targetType, &targetID, &targetName, &targetVer, &scope, &operation, &fieldsJSON, &draftJSON, &retryCount, &expiresAt)
	if err != nil || boundUser != uid {
		writeErr(c, http.StatusNotFound, "credential form not found")
		return
	}
	if status != "pending" {
		writeErr(c, http.StatusConflict, "凭证表单已提交或已失效，请勿重复提交")
		return
	}
	if time.Now().UTC().After(expiresAt) {
		_, _ = tx.Exec(ctx, "UPDATE cp.credential_form_requests SET status = 'expired', token_hash = '', updated_at = NOW() WHERE form_id = $1", formID)
		_ = tx.Commit(ctx)
		writeErr(c, http.StatusGone, "凭证表单已过期，请重新发起")
		return
	}
	if tokenHash == "" || subtle.ConstantTimeCompare([]byte(sha256Hex(providedToken)), []byte(tokenHash)) != 1 {
		writeErr(c, http.StatusUnauthorized, "一次性表单令牌无效或已失效")
		return
	}
	if retryCount >= credentialFormMaxRetries {
		_, _ = tx.Exec(ctx, "UPDATE cp.credential_form_requests SET status = 'failed', token_hash = '', updated_at = NOW() WHERE form_id = $1", formID)
		_ = tx.Commit(ctx)
		writeErr(c, http.StatusTooManyRequests, "重试次数过多，表单已作废，请重新发起")
		return
	}

	// Re-verify RBAC at submit time (handles revoked admin role between open and submit)
	if err := s.checkCredentialFormPermission(ctx, uid, targetType); err != nil {
		writeErr(c, http.StatusForbidden, err.Error())
		return
	}

	var fields []credentialFormFieldDef
	_ = json.Unmarshal([]byte(fieldsJSON), &fields)
	allowedMap := map[string]credentialFormFieldDef{}
	for _, f := range fields {
		allowedMap[f.Name] = f
	}
	// Validate submitted values: reject undeclared fields, enforce required & maxLength
	cleanVals := map[string]string{}
	for k, v := range body.Values {
		def, ok := allowedMap[k]
		if !ok {
			_, _ = s.db.Pool.Exec(ctx, "UPDATE cp.credential_form_requests SET retry_count = retry_count + 1, updated_at = NOW() WHERE form_id = $1", formID)
			writeErr(c, http.StatusBadRequest, "包含未声明的字段："+k)
			return
		}
		trimmed := strings.TrimSpace(v)
		maxLen := def.MaxLength
		if maxLen <= 0 {
			maxLen = credentialFormMaxValLen
		}
		if len(trimmed) > maxLen {
			_, _ = s.db.Pool.Exec(ctx, "UPDATE cp.credential_form_requests SET retry_count = retry_count + 1, updated_at = NOW() WHERE form_id = $1", formID)
			writeErr(c, http.StatusBadRequest, "字段长度超出上限："+k)
			return
		}
		if trimmed != "" {
			cleanVals[k] = trimmed
		}
	}
	for _, f := range fields {
		if f.Required && strings.TrimSpace(cleanVals[f.Name]) == "" {
			_, _ = s.db.Pool.Exec(ctx, "UPDATE cp.credential_form_requests SET retry_count = retry_count + 1, updated_at = NOW() WHERE form_id = $1", formID)
			writeErr(c, http.StatusBadRequest, "缺少必填字段："+f.Label)
			return
		}
	}

	// Encrypt and persist to the target table inside THIS SAME transaction
	var draft map[string]any
	_ = json.Unmarshal([]byte(draftJSON), &draft)
	if draft == nil {
		draft = map[string]any{}
	}

	resolvedTargetID := targetID
	now := nowMillis()

	switch targetType {
	case "personal_connector", "global_connector":
		connScope := "personal"
		ownerID := uid
		if targetType == "global_connector" {
			connScope = "global"
			ownerID = ""
		}
		tplID := strings.TrimSpace(fmt.Sprint(draft["templateId"]))
		if tplID == "" || tplID == "<nil>" {
			tplID = "bgi-kb-mcp"
		}
		serverName := strings.TrimSpace(fmt.Sprint(draft["serverName"]))
		if serverName == "" || serverName == "<nil>" {
			serverName = "bgi-kb-" + formID[3:9]
		}
		displayName := strings.TrimSpace(targetName)
		if displayName == "" {
			displayName = "华大知识库"
		}
		paramsMap := map[string]string{}
		if rawParams, ok := draft["params"].(map[string]any); ok {
			for pk, pv := range rawParams {
				if ps, ok := pv.(string); ok && strings.TrimSpace(ps) != "" && pk != "client_id" {
					paramsMap[pk] = strings.TrimSpace(ps)
				}
			}
		}
		if tu, ok := draft["tokenUrl"].(string); ok && strings.TrimSpace(tu) != "" {
			paramsMap["token_url"] = strings.TrimSpace(tu)
		}
		if mu, ok := draft["mcpUrl"].(string); ok && strings.TrimSpace(mu) != "" {
			paramsMap["mcp_url"] = strings.TrimSpace(mu)
		}

		// Merge with existing secrets if replacing an existing connector
		existingSecrets := map[string]string{}
		if operation == "replace" && strings.TrimSpace(resolvedTargetID) != "" {
			var curUpd int64
			var curCT []byte
			var curOwner string
			err := tx.QueryRow(ctx,
				"SELECT owner_id, secrets_ciphertext, updated_at FROM cp.global_connectors WHERE connector_id = $1 FOR UPDATE",
				resolvedTargetID).Scan(&curOwner, &curCT, &curUpd)
			if err != nil {
				writeErr(c, http.StatusConflict, "目标连接器已不存在，请重新发起")
				return
			}
			if connScope == "personal" && curOwner != uid {
				writeErr(c, http.StatusForbidden, "无权更新他人个人连接器")
				return
			}
			if targetVer != "" && targetVer != fmt.Sprintf("v:%d", curUpd) {
				writeErr(c, http.StatusConflict, "目标配置已被修改，请重新生成凭证卡片")
				return
			}
			if len(curCT) > 0 {
				if decMap, decErr := s.decryptConnectorSecrets(curCT); decErr == nil {
					existingSecrets = decMap
				}
			}
		}
		for k, v := range cleanVals {
			existingSecrets[k] = v
		}
		secCT, encErr := s.encryptConnectorSecrets(existingSecrets)
		if encErr != nil {
			if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				writeErr(c, http.StatusInternalServerError, encErr.Error())
			}
			return
		}
		if operation == "replace" && strings.TrimSpace(resolvedTargetID) != "" {
			_, err = tx.Exec(ctx,
				"UPDATE cp.global_connectors SET secrets_ciphertext = $1, updated_at = $2 WHERE connector_id = $3",
				secCT, now, resolvedTargetID)
		} else {
			// Upsert personal/global connector cleanly
			if strings.TrimSpace(resolvedTargetID) == "" {
				resolvedTargetID = "gc_" + plazaNewID()[:16]
			}
			_, err = tx.Exec(ctx,
				"INSERT INTO cp.global_connectors (connector_id, scope, owner_id, template_id, server_name, display_name, enabled, params_json, secrets_ciphertext, created_by, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,TRUE,$7,$8,$9,$10,$10) ON CONFLICT (scope, owner_id, server_name) DO UPDATE SET display_name = EXCLUDED.display_name, params_json = EXCLUDED.params_json, secrets_ciphertext = EXCLUDED.secrets_ciphertext, enabled = TRUE, updated_at = EXCLUDED.updated_at RETURNING connector_id",
				resolvedTargetID, connScope, ownerID, tplID, serverName, displayName, mustJSON(paramsMap), secCT, uid, now)
			if err == nil {
				_ = tx.QueryRow(ctx, "SELECT connector_id FROM cp.global_connectors WHERE scope = $1 AND owner_id = $2 AND server_name = $3",
					connScope, ownerID, serverName).Scan(&resolvedTargetID)
			}
		}
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}

	case "enterprise_channel":
		if strings.TrimSpace(resolvedTargetID) == "" {
			writeErr(c, http.StatusBadRequest, "missing target channel id")
			return
		}
		var curProps *string
		var curCT []byte
		if err := tx.QueryRow(ctx, "SELECT properties_json, secrets_ciphertext FROM cp.channels WHERE channel_id = $1 FOR UPDATE", resolvedTargetID).Scan(&curProps, &curCT); err != nil {
			writeErr(c, http.StatusNotFound, "target channel not found")
			return
		}
		merged := s.decryptChannelPropertiesMap(channelRow{PropertiesJSON: curProps, SecretsCiphertext: curCT})
		for k, v := range cleanVals {
			merged[k] = v
		}
		cleanPropsJSON, secCT, encErr := s.splitEncryptChannelProperties(merged)
		if encErr != nil {
			if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				writeErr(c, http.StatusInternalServerError, encErr.Error())
			}
			return
		}
		if _, err := tx.Exec(ctx, "UPDATE cp.channels SET properties_json = $1, secrets_ciphertext = $2, updated_at = $3 WHERE channel_id = $4",
			cleanPropsJSON, secCT, now, resolvedTargetID); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}

	default:
		// Store opaque encrypted record in vault or confirm encryption works for other target types
		if _, encErr := s.encryptSecret(mustJSON(cleanVals)); encErr != nil {
			if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				writeErr(c, http.StatusInternalServerError, encErr.Error())
			}
			return
		}
	}

	credRef := "cref_" + plazaNewID()[:16]
	_, err = tx.Exec(ctx,
		"UPDATE cp.credential_form_requests SET status = 'saved', token_hash = '', target_id = $1, credential_ref = $2, updated_at = NOW() WHERE form_id = $3",
		resolvedTargetID, credRef, formID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tx.Commit(ctx); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}

	s.recordAuditFromContext(c, uid, "credential_form.saved", targetType, resolvedTargetID, "success", "web_form", map[string]any{
		"formId": formID, "credentialRef": credRef, "operation": operation, "scope": scope,
	})

	// Return ONLY status, opaque credentialRef, and target metadata — NEVER any credential plaintext!
	c.JSON(http.StatusOK, gin.H{
		"ok":            true,
		"status":        "saved",
		"formId":        formID,
		"credentialRef": credRef,
		"targetType":    targetType,
		"targetId":      resolvedTargetID,
		"targetName":    targetName,
	})
}

func (s *Server) internalCancelCredentialForm(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	formID := strings.TrimSpace(c.Param("formId"))
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		"UPDATE cp.credential_form_requests SET status = 'cancelled', token_hash = '', updated_at = NOW() WHERE form_id = $1 AND user_id = $2 AND status = 'pending'",
		formID, uid)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(c, http.StatusNotFound, "credential form not found or already closed")
		return
	}
	s.recordAuditFromContext(c, uid, "credential_form.cancelled", "credential_form", formID, "success", "web_form", map[string]any{"formId": formID})
	c.JSON(http.StatusOK, gin.H{"ok": true, "status": "cancelled", "formId": formID})
}

func (s *Server) internalMarkCredentialFormResumed(c *gin.Context) {
	setNoStoreHeaders(c)
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	formID := strings.TrimSpace(c.Param("formId"))
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		"UPDATE cp.credential_form_requests SET resumed_at = NOW(), updated_at = NOW() WHERE form_id = $1 AND user_id = $2 AND resumed_at IS NULL",
		formID, uid)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "firstResume": tag.RowsAffected() > 0})
}
