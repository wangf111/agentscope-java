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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
	"github.com/spring-ai-alibaba/aistio/internal/store"
)

const dingtalkBriefingMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.dingtalk_group_targets (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    scope                TEXT NOT NULL CHECK (scope IN ('public','department','personal')),
    department           TEXT NOT NULL DEFAULT '',
    owner_user_id        TEXT NOT NULL DEFAULT '',
    target_type          TEXT NOT NULL CHECK (target_type IN ('webhook','app_robot')),
    webhook_url_enc      TEXT NOT NULL DEFAULT '',
    webhook_secret_enc   TEXT NOT NULL DEFAULT '',
    channel_id           TEXT NOT NULL DEFAULT '',
    open_conversation_id TEXT NOT NULL DEFAULT '',
    status               TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_dingtalk_group_targets_scope
    ON cp.dingtalk_group_targets (scope, department, status);
CREATE INDEX IF NOT EXISTS idx_dingtalk_group_targets_owner
    ON cp.dingtalk_group_targets (owner_user_id);

CREATE TABLE IF NOT EXISTS cp.automation_delivery_targets (
    automation_id TEXT NOT NULL,
    target_id     TEXT NOT NULL REFERENCES cp.dingtalk_group_targets(id) ON DELETE CASCADE,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (automation_id, target_id)
);
CREATE INDEX IF NOT EXISTS idx_automation_delivery_targets_target
    ON cp.automation_delivery_targets (target_id);

CREATE TABLE IF NOT EXISTS cp.automation_delivery_logs (
    id              TEXT PRIMARY KEY,
    automation_id   TEXT NOT NULL,
    run_id          TEXT NOT NULL DEFAULT '',
    target_id       TEXT NOT NULL,
    status          TEXT NOT NULL CHECK (status IN ('sent','failed')),
    http_status     INT NOT NULL DEFAULT 0,
    error_message   TEXT NOT NULL DEFAULT '',
    message_preview TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_automation_delivery_logs_auto
    ON cp.automation_delivery_logs (automation_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_automation_delivery_logs_target
    ON cp.automation_delivery_logs (target_id, created_at DESC);
`

const (
	dingtalkBriefingMaxRunes     = 4000
	dingtalkBriefingTimeout      = 10 * time.Second
	dingtalkBriefingTruncSuffix  = "\n\n…（内容过长，已安全截断）"
	dingtalkBriefingPreviewRunes = 240
)

type DingTalkGroupTargetDTO struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Scope              string `json:"scope"`
	Department         string `json:"department"`
	OwnerUserID        string `json:"ownerUserId"`
	TargetType         string `json:"targetType"`
	HasWebhook         bool   `json:"hasWebhook"`
	HasSecret          bool   `json:"hasSecret"`
	ChannelID          string `json:"channelId,omitempty"`
	OpenConversationID string `json:"openConversationId,omitempty"`
	Status             string `json:"status"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}

type dingtalkGroupTargetRow struct {
	ID                 string
	Name               string
	Scope              string
	Department         string
	OwnerUserID        string
	TargetType         string
	WebhookURLEnc      string
	WebhookSecretEnc   string
	ChannelID          string
	OpenConversationID string
	Status             string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

func (r dingtalkGroupTargetRow) toDTO() DingTalkGroupTargetDTO {
	return DingTalkGroupTargetDTO{
		ID:                 r.ID,
		Name:               r.Name,
		Scope:              r.Scope,
		Department:         r.Department,
		OwnerUserID:        r.OwnerUserID,
		TargetType:         r.TargetType,
		HasWebhook:         strings.TrimSpace(r.WebhookURLEnc) != "",
		HasSecret:          strings.TrimSpace(r.WebhookSecretEnc) != "",
		ChannelID:          r.ChannelID,
		OpenConversationID: r.OpenConversationID,
		Status:             r.Status,
		CreatedAt:          r.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:          r.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

type AutomationDeliveryTargetDTO struct {
	AutomationID string                 `json:"automationId"`
	TargetID     string                 `json:"targetId"`
	Enabled      bool                   `json:"enabled"`
	CreatedBy    string                 `json:"createdBy"`
	CreatedAt    string                 `json:"createdAt"`
	Target       DingTalkGroupTargetDTO `json:"target"`
}

type AutomationDeliveryLogDTO struct {
	ID             string `json:"id"`
	AutomationID   string `json:"automationId"`
	RunID          string `json:"runId"`
	TargetID       string `json:"targetId"`
	TargetName     string `json:"targetName,omitempty"`
	Status         string `json:"status"`
	HTTPStatus     int    `json:"httpStatus"`
	ErrorMessage   string `json:"errorMessage"`
	MessagePreview string `json:"messagePreview"`
	CreatedAt      string `json:"createdAt"`
}

func (s *Server) registerDingTalkBriefingRoutes(p *gin.RouterGroup) {
	mount := func(g *gin.RouterGroup) {
		g.GET("/dingtalk-group-targets", s.plazaListDingTalkGroupTargets)
		g.POST("/dingtalk-group-targets", s.plazaCreateDingTalkGroupTarget)
		g.PUT("/dingtalk-group-targets/:id", s.plazaUpdateDingTalkGroupTarget)
		g.DELETE("/dingtalk-group-targets/:id", s.plazaDeleteDingTalkGroupTarget)
		g.POST("/dingtalk-group-targets/:id/test", s.plazaTestDingTalkGroupTarget)

		g.GET("/automations/:id/delivery-targets", s.plazaListAutomationDeliveryTargets)
		g.PUT("/automations/:id/delivery-targets", s.plazaPutAutomationDeliveryTargets)
		g.GET("/automations/:id/delivery-logs", s.plazaListAutomationDeliveryLogs)
		g.POST("/automations/:id/deliver-briefing", s.plazaDeliverAutomationBriefing)
	}
	mount(p)
	mount(p.Group("/v1"))
}

func (s *Server) effectiveBriefingVaultKey() []byte {
	if len(s.vaultKey) > 0 {
		return s.vaultKey
	}
	return vaultKey(s.cfg.VaultMasterKey, s.cfg.JWTSecret)
}

func (s *Server) encryptBriefingSecret(plain string) (string, error) {
	trimmed := strings.TrimSpace(plain)
	if trimmed == "" {
		return "", nil
	}
	ct, err := s.encryptSecret(trimmed)
	if err != nil {
		return "", err
	}
	return encodeB64(ct), nil
}

func (s *Server) decryptBriefingSecret(enc string) (string, error) {
	trimmed := strings.TrimSpace(enc)
	if trimmed == "" {
		return "", nil
	}
	raw, err := decodeB64(trimmed)
	if err != nil {
		return "", err
	}
	return s.decryptSecret(raw)
}

// ValidateDingTalkWebhookURL strictly restricts custom group robot webhooks
// to https://oapi.dingtalk.com/robot/send to eliminate SSRF vectors.
func ValidateDingTalkWebhookURL(rawURL string) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("webhookUrl 不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, errors.New("webhookUrl 格式无效")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("webhookUrl 仅允许 https 协议（SSRF 防护）")
	}
	if u.User != nil {
		return nil, errors.New("webhookUrl 不允许包含用户信息")
	}
	if !strings.EqualFold(u.Hostname(), "oapi.dingtalk.com") {
		return nil, errors.New("webhookUrl 仅允许指向 https://oapi.dingtalk.com/robot/send（SSRF 防护）")
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, errors.New("webhookUrl 不允许使用非标准端口")
	}
	if u.Path != "/robot/send" {
		return nil, errors.New("webhookUrl 路径必须为 /robot/send")
	}
	if strings.TrimSpace(u.Query().Get("access_token")) == "" {
		return nil, errors.New("webhookUrl 必须包含有效的 access_token 参数")
	}
	return u, nil
}

// SignDingTalkWebhookURL appends DingTalk's official HMAC-SHA256 timestamp and sign query params.
func SignDingTalkWebhookURL(rawURL, secret string, now time.Time) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	trimmedSecret := strings.TrimSpace(secret)
	if trimmedSecret == "" {
		return u.String(), nil
	}
	ts := fmt.Sprintf("%d", now.UnixMilli())
	stringToSign := ts + "\n" + trimmedSecret
	mac := hmac.New(sha256.New, []byte(trimmedSecret))
	mac.Write([]byte(stringToSign))
	sign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	q := u.Query()
	q.Set("timestamp", ts)
	q.Set("sign", sign)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func truncateRunes(s string, maxRunes int, suffix string) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	suffixRunes := utf8.RuneCountInString(suffix)
	keep := maxRunes - suffixRunes
	if keep < 0 {
		keep = maxRunes
		suffix = ""
	}
	runes := []rune(s)
	return string(runes[:keep]) + suffix
}

// FormatBriefingMarkdown formats an automation briefing into DingTalk Markdown
// with Asia/Shanghai timestamp and safe 4000-rune truncation.
func FormatBriefingMarkdown(taskName string, executedAt time.Time, status, body string) (string, string) {
	name := strings.TrimSpace(taskName)
	if name == "" {
		name = "定时简报任务"
	}
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	if executedAt.IsZero() {
		executedAt = time.Now()
	}
	timeStr := executedAt.In(loc).Format("2006-01-02 15:04:05 (UTC+8)")
	statusLabel := status
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "success", "sent":
		statusLabel = "✅ 执行成功"
	case "failed", "error":
		statusLabel = "❌ 执行失败"
	case "cancelled":
		statusLabel = "⏹ 已取消"
	case "test":
		statusLabel = "🧪 测试推群"
	default:
		if strings.TrimSpace(statusLabel) == "" {
			statusLabel = "📋 已完成"
		}
	}
	cleanBody := strings.TrimSpace(body)
	if cleanBody == "" {
		cleanBody = "（本次执行无额外正文输出）"
	}
	title := fmt.Sprintf("定时简报：%s", name)
	header := fmt.Sprintf("### %s\n\n- **执行时间**：%s\n- **执行状态**：%s\n\n---\n\n", name, timeStr, statusLabel)
	full := header + cleanBody
	if utf8.RuneCountInString(full) > dingtalkBriefingMaxRunes {
		full = truncateRunes(full, dingtalkBriefingMaxRunes, dingtalkBriefingTruncSuffix)
	}
	return title, full
}

// --- RBAC helpers for DingTalk Group Targets ---

func canReadDingTalkTarget(actor templateKBActor, t dingtalkGroupTargetRow) bool {
	if actor.Tier == "admin" {
		return true
	}
	switch t.Scope {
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
		return t.OwnerUserID == actor.UserID
	default:
		return false
	}
}

func canWriteDingTalkTargetScope(actor templateKBActor, scope, department, ownerUserID string) (bool, string) {
	if actor.Tier == "viewer" {
		return false, "只读成员（viewer）无权管理钉钉推群目标"
	}
	switch scope {
	case "public":
		if actor.Tier != "admin" {
			return false, "仅超级管理员（admin）可管理全企业公共推群目标"
		}
		return true, ""
	case "department":
		if actor.Tier == "admin" {
			return true, ""
		}
		if actor.Tier == "bot_admin" {
			if actor.Department == "" {
				return false, "当前账号未配置所属部门，无法管理部门级推群目标"
			}
			if department != "" && department != actor.Department {
				return false, "Bot 管理员仅可管理本部门推群目标"
			}
			return true, ""
		}
		return false, "仅超级管理员或本部门 Bot 管理员可管理部门级推群目标"
	case "personal":
		if ownerUserID != "" && ownerUserID != actor.UserID && actor.Tier != "admin" {
			return false, "仅可管理本人创建的个人推群目标"
		}
		return true, ""
	default:
		return false, "无效的作用域（仅支持 public / department / personal）"
	}
}

func (s *Server) loadDingTalkGroupTarget(ctx context.Context, id string) (dingtalkGroupTargetRow, error) {
	var r dingtalkGroupTargetRow
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, name, scope, department, owner_user_id, target_type,
		       webhook_url_enc, webhook_secret_enc, channel_id, open_conversation_id,
		       status, created_at, updated_at
		FROM cp.dingtalk_group_targets
		WHERE id = $1
	`, id).Scan(
		&r.ID, &r.Name, &r.Scope, &r.Department, &r.OwnerUserID, &r.TargetType,
		&r.WebhookURLEnc, &r.WebhookSecretEnc, &r.ChannelID, &r.OpenConversationID,
		&r.Status, &r.CreatedAt, &r.UpdatedAt,
	)
	return r, err
}

func refuseBriefingRedirect(_ *http.Request, _ []*http.Request) error {
	return errors.New("禁止 Webhook HTTP 重定向（SSRF 防护）")
}

func (s *Server) briefingClient() *http.Client {
	if s.briefingHTTPClient != nil {
		c := *s.briefingHTTPClient
		if c.CheckRedirect == nil {
			c.CheckRedirect = refuseBriefingRedirect
		}
		return &c
	}
	return &http.Client{
		Timeout:       dingtalkBriefingTimeout,
		CheckRedirect: refuseBriefingRedirect,
	}
}

// requireAccessibleAutomation enforces that automationID exists (not archived)
// and that actor is either admin or the automation's creator.
func (s *Server) requireAccessibleAutomation(ctx context.Context, actor templateKBActor, automationID string, write bool) (int, error) {
	id, err := uuid.Parse(strings.TrimSpace(automationID))
	if err != nil {
		return http.StatusNotFound, errors.New("定时任务不存在")
	}
	var createdByRef string
	var found bool
	if s.channelWork != nil && s.channelWork.Store != nil {
		rule, loadErr := s.channelWork.Store.Collaboration().GetAutomation(ctx, id)
		if loadErr != nil {
			if errors.Is(loadErr, store.ErrNotFound) {
				return http.StatusNotFound, errors.New("定时任务不存在")
			}
			return http.StatusInternalServerError, errors.New("读取定时任务失败")
		}
		if rule.ArchivedAt != nil {
			return http.StatusNotFound, errors.New("定时任务不存在")
		}
		createdByRef = strings.TrimSpace(rule.CreatedBy.Ref)
		found = true
	}
	if !found {
		var archivedAt *time.Time
		qErr := s.db.Pool.QueryRow(ctx, `
			SELECT COALESCE(created_by_ref, ''), archived_at
			FROM public.automations WHERE id = $1
		`, id).Scan(&createdByRef, &archivedAt)
		if qErr != nil {
			if errors.Is(qErr, pgx.ErrNoRows) {
				return http.StatusNotFound, errors.New("定时任务不存在")
			}
			return http.StatusInternalServerError, errors.New("读取定时任务失败")
		}
		if archivedAt != nil {
			return http.StatusNotFound, errors.New("定时任务不存在")
		}
		createdByRef = strings.TrimSpace(createdByRef)
	}
	if write && actor.Tier == "viewer" {
		return http.StatusForbidden, errors.New("只读成员（viewer）无权配置或触发定时简报推群")
	}
	if actor.Tier == "admin" {
		return http.StatusOK, nil
	}
	if createdByRef != "" && createdByRef == actor.UserID {
		return http.StatusOK, nil
	}
	return http.StatusForbidden, errors.New("无权访问或修改他人的定时任务推群配置")
}

func (s *Server) deliverWebhookTarget(ctx context.Context, target dingtalkGroupTargetRow, title, markdown string) (int, error) {
	rawURL, err := s.decryptBriefingSecret(target.WebhookURLEnc)
	if err != nil {
		return 0, fmt.Errorf("解密 Webhook URL 失败: %w", err)
	}
	if _, err := ValidateDingTalkWebhookURL(rawURL); err != nil {
		return 0, err
	}
	secret, err := s.decryptBriefingSecret(target.WebhookSecretEnc)
	if err != nil {
		return 0, fmt.Errorf("解密加签密钥失败: %w", err)
	}
	deliveryURL := rawURL
	if strings.TrimSpace(s.briefingWebhookURLOverride) != "" {
		// Keep query params from rawURL while redirecting scheme/host/path to local httptest server in unit tests.
		orig, _ := url.Parse(rawURL)
		ovr, parseErr := url.Parse(s.briefingWebhookURLOverride)
		if parseErr != nil {
			return 0, parseErr
		}
		if orig != nil && orig.RawQuery != "" && ovr.RawQuery == "" {
			ovr.RawQuery = orig.RawQuery
		}
		deliveryURL = ovr.String()
	}
	signedURL, err := SignDingTalkWebhookURL(deliveryURL, secret, time.Now())
	if err != nil {
		return 0, fmt.Errorf("构造加签 URL 失败: %w", err)
	}
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  markdown,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, dingtalkBriefingTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, signedURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.briefingClient().Do(req)
	if err != nil {
		return 0, fmt.Errorf("推送请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("钉钉 Webhook 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var dtResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if len(respBody) > 0 && json.Unmarshal(respBody, &dtResp) == nil && dtResp.ErrCode != 0 {
		return resp.StatusCode, fmt.Errorf("钉钉返回错误 errcode=%d errmsg=%s", dtResp.ErrCode, dtResp.ErrMsg)
	}
	return resp.StatusCode, nil
}

func (s *Server) deliverAppRobotTarget(ctx context.Context, target dingtalkGroupTargetRow, title, markdown string) (int, error) {
	if strings.TrimSpace(target.ChannelID) == "" || strings.TrimSpace(target.OpenConversationID) == "" {
		return 0, errors.New("应用机器人目标缺少 channelId 或 openConversationId")
	}
	ch, err := s.loadChannel(ctx, target.ChannelID)
	if err != nil {
		return 0, fmt.Errorf("关联钉钉渠道不存在: %w", err)
	}
	props := propsAsMap(parseJSONRaw(deref(ch.PropertiesJSON)))
	appKey, _ := props["appKey"].(string)
	appSecret, _ := props["appSecret"].(string)
	robotCode, _ := props["robotCode"].(string)
	if strings.TrimSpace(robotCode) == "" {
		robotCode = appKey
	}
	if strings.TrimSpace(appKey) == "" || strings.TrimSpace(appSecret) == "" {
		return 0, errors.New("关联钉钉渠道缺少有效 appKey 或 appSecret")
	}

	apiBase := "https://api.dingtalk.com"
	if strings.TrimSpace(s.briefingOpenAPIBaseOverride) != "" {
		apiBase = strings.TrimRight(strings.TrimSpace(s.briefingOpenAPIBaseOverride), "/")
	}

	reqCtx, cancel := context.WithTimeout(ctx, dingtalkBriefingTimeout)
	defer cancel()

	// Step 1: Obtain AccessToken
	tokenBody, _ := json.Marshal(map[string]string{
		"appKey":    strings.TrimSpace(appKey),
		"appSecret": strings.TrimSpace(appSecret),
	})
	tokReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, apiBase+"/v1.0/oauth2/accessToken", bytes.NewReader(tokenBody))
	if err != nil {
		return 0, err
	}
	tokReq.Header.Set("Content-Type", "application/json")
	tokResp, err := s.briefingClient().Do(tokReq)
	if err != nil {
		return 0, fmt.Errorf("获取钉钉 AccessToken 失败: %w", err)
	}
	tokRaw, _ := io.ReadAll(io.LimitReader(tokResp.Body, 4096))
	tokResp.Body.Close()
	if tokResp.StatusCode < 200 || tokResp.StatusCode >= 300 {
		return tokResp.StatusCode, fmt.Errorf("获取 AccessToken 返回 HTTP %d", tokResp.StatusCode)
	}
	var tokOut struct {
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(tokRaw, &tokOut); err != nil || strings.TrimSpace(tokOut.AccessToken) == "" {
		return tokResp.StatusCode, errors.New("钉钉 AccessToken 响应无效")
	}

	// Step 2: Send group markdown message
	msgParamBytes, _ := json.Marshal(map[string]string{
		"title": title,
		"text":  markdown,
	})
	sendBody, _ := json.Marshal(map[string]string{
		"msgParam":           string(msgParamBytes),
		"msgKey":             "sampleMarkdown",
		"openConversationId": strings.TrimSpace(target.OpenConversationID),
		"robotCode":          strings.TrimSpace(robotCode),
	})
	sendReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, apiBase+"/v1.0/robot/groupMessages/send", bytes.NewReader(sendBody))
	if err != nil {
		return 0, err
	}
	sendReq.Header.Set("Content-Type", "application/json")
	sendReq.Header.Set("x-acs-dingtalk-access-token", tokOut.AccessToken)
	sendResp, err := s.briefingClient().Do(sendReq)
	if err != nil {
		return 0, fmt.Errorf("应用机器人推群请求失败: %w", err)
	}
	defer sendResp.Body.Close()
	sendRaw, _ := io.ReadAll(io.LimitReader(sendResp.Body, 4096))
	if sendResp.StatusCode < 200 || sendResp.StatusCode >= 300 {
		return sendResp.StatusCode, fmt.Errorf("钉钉应用机器人推群返回 HTTP %d: %s", sendResp.StatusCode, strings.TrimSpace(string(sendRaw)))
	}
	return sendResp.StatusCode, nil
}

func (s *Server) recordDeliveryLog(ctx context.Context, automationID, runID, targetID, status string, httpStatus int, errMsg, preview string) AutomationDeliveryLogDTO {
	id := "dlv_" + plazaNewID()
	now := time.Now().UTC()
	safePreview := truncateRunes(preview, dingtalkBriefingPreviewRunes, "…")
	safeErr := truncateRunes(errMsg, 500, "…")
	_, _ = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.automation_delivery_logs
			(id, automation_id, run_id, target_id, status, http_status, error_message, message_preview, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, id, automationID, runID, targetID, status, httpStatus, safeErr, safePreview, now)
	return AutomationDeliveryLogDTO{
		ID:             id,
		AutomationID:   automationID,
		RunID:          runID,
		TargetID:       targetID,
		Status:         status,
		HTTPStatus:     httpStatus,
		ErrorMessage:   safeErr,
		MessagePreview: safePreview,
		CreatedAt:      now.Format(time.RFC3339),
	}
}

func (s *Server) deliverSingleTarget(ctx context.Context, automationID, runID string, target dingtalkGroupTargetRow, title, markdown string) AutomationDeliveryLogDTO {
	var httpStatus int
	var err error
	switch target.TargetType {
	case "webhook":
		httpStatus, err = s.deliverWebhookTarget(ctx, target, title, markdown)
	case "app_robot":
		httpStatus, err = s.deliverAppRobotTarget(ctx, target, title, markdown)
	default:
		err = fmt.Errorf("不支持的推送目标类型: %s", target.TargetType)
	}
	status := "sent"
	errMsg := ""
	if err != nil {
		status = "failed"
		errMsg = err.Error()
	}
	logEntry := s.recordDeliveryLog(ctx, automationID, runID, target.ID, status, httpStatus, errMsg, markdown)
	logEntry.TargetName = target.Name
	return logEntry
}

// DeliverAutomationBriefing delivers a formatted briefing to all enabled active targets bound to automationID.
func (s *Server) DeliverAutomationBriefing(ctx context.Context, automationID, runID, taskName, status, body string, executedAt time.Time) ([]AutomationDeliveryLogDTO, error) {
	if s.db == nil || s.db.Pool == nil || strings.TrimSpace(automationID) == "" {
		return nil, nil
	}
	rows, err := s.db.Pool.Query(ctx, `
		SELECT t.id, t.name, t.scope, t.department, t.owner_user_id, t.target_type,
		       t.webhook_url_enc, t.webhook_secret_enc, t.channel_id, t.open_conversation_id,
		       t.status, t.created_at, t.updated_at
		FROM cp.automation_delivery_targets b
		JOIN cp.dingtalk_group_targets t ON t.id = b.target_id
		WHERE b.automation_id = $1 AND b.enabled = TRUE AND t.status = 'active'
		ORDER BY b.created_at ASC
	`, strings.TrimSpace(automationID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []dingtalkGroupTargetRow{}
	for rows.Next() {
		var r dingtalkGroupTargetRow
		if scanErr := rows.Scan(
			&r.ID, &r.Name, &r.Scope, &r.Department, &r.OwnerUserID, &r.TargetType,
			&r.WebhookURLEnc, &r.WebhookSecretEnc, &r.ChannelID, &r.OpenConversationID,
			&r.Status, &r.CreatedAt, &r.UpdatedAt,
		); scanErr == nil {
			targets = append(targets, r)
		}
	}
	if len(targets) == 0 {
		return []AutomationDeliveryLogDTO{}, nil
	}

	title, markdown := FormatBriefingMarkdown(taskName, executedAt, status, body)
	logs := make([]AutomationDeliveryLogDTO, 0, len(targets))
	for _, t := range targets {
		logs = append(logs, s.deliverSingleTarget(ctx, automationID, runID, t, title, markdown))
	}
	return logs, nil
}

// DeliverAutomationBriefingAsync runs briefing delivery in an isolated background goroutine
// so slow or failing DingTalk endpoints never block or fail the main automation execution.
func (s *Server) DeliverAutomationBriefingAsync(automationID, runID, taskName, status, body string, executedAt time.Time) {
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("dingtalk briefing async delivery panicked", "automationId", automationID, "recover", rec)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := s.DeliverAutomationBriefing(ctx, automationID, runID, taskName, status, body, executedAt); err != nil {
			slog.Warn("dingtalk briefing async delivery error", "automationId", automationID, "runId", runID, "error", err)
		}
	}()
}

// OnAutomationRunFinished hooks into automation.Service.OnRunFinished to asynchronously
// push completed/failed automation briefings to bound DingTalk group targets.
func (s *Server) OnAutomationRunFinished(_ context.Context, run *controlmodel.AutomationRun) {
	if s == nil || run == nil {
		return
	}
	taskName := "定时简报任务"
	if run.Snapshot != nil && strings.TrimSpace(run.Snapshot.Name) != "" {
		taskName = run.Snapshot.Name
	}
	body := extractBriefingBodyFromRun(run)
	executedAt := time.Now()
	if run.CompletedAt != nil && !run.CompletedAt.IsZero() {
		executedAt = *run.CompletedAt
	} else if !run.UpdatedAt.IsZero() {
		executedAt = run.UpdatedAt
	}
	s.DeliverAutomationBriefingAsync(run.AutomationID.String(), run.ID.String(), taskName, string(run.Status), body, executedAt)
	s.WriteAutomationRunToWebSessionAsync(run, taskName, body, executedAt)
}

func extractBriefingBodyFromRun(run *controlmodel.AutomationRun) string {
	if run == nil {
		return ""
	}
	if len(run.Output) > 0 && string(run.Output) != "null" {
		var obj map[string]any
		if json.Unmarshal(run.Output, &obj) == nil {
			for _, k := range []string{"summary", "text", "content", "output", "message", "result"} {
				if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
		var str string
		if json.Unmarshal(run.Output, &str) == nil && strings.TrimSpace(str) != "" {
			return strings.TrimSpace(str)
		}
		return strings.TrimSpace(string(run.Output))
	}
	if strings.TrimSpace(run.ErrorMessage) != "" {
		return "错误信息：" + strings.TrimSpace(run.ErrorMessage)
	}
	return "任务已执行完成。"
}

// --- REST Handlers ---

func (s *Server) plazaListDingTalkGroupTargets(c *gin.Context) {
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, "")
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	scopeFilter := strings.TrimSpace(c.Query("scope"))
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT id, name, scope, department, owner_user_id, target_type,
		       webhook_url_enc, webhook_secret_enc, channel_id, open_conversation_id,
		       status, created_at, updated_at
		FROM cp.dingtalk_group_targets
		ORDER BY updated_at DESC, created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询钉钉推群目标失败"})
		return
	}
	defer rows.Close()
	items := []DingTalkGroupTargetDTO{}
	for rows.Next() {
		var r dingtalkGroupTargetRow
		if scanErr := rows.Scan(
			&r.ID, &r.Name, &r.Scope, &r.Department, &r.OwnerUserID, &r.TargetType,
			&r.WebhookURLEnc, &r.WebhookSecretEnc, &r.ChannelID, &r.OpenConversationID,
			&r.Status, &r.CreatedAt, &r.UpdatedAt,
		); scanErr != nil {
			continue
		}
		if scopeFilter != "" && r.Scope != scopeFilter {
			continue
		}
		if !canReadDingTalkTarget(actor, r) {
			continue
		}
		items = append(items, r.toDTO())
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaCreateDingTalkGroupTarget(c *gin.Context) {
	var body struct {
		Name               string `json:"name"`
		Scope              string `json:"scope"`
		Department         string `json:"department"`
		TargetType         string `json:"targetType"`
		WebhookURL         string `json:"webhookUrl"`
		WebhookSecret      string `json:"webhookSecret"`
		ChannelID          string `json:"channelId"`
		OpenConversationID string `json:"openConversationId"`
		Status             string `json:"status"`
		ActorUserID        string `json:"actorUserId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式无效"})
		return
	}
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, body.ActorUserID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "推群目标名称不能为空"})
		return
	}
	scope := strings.TrimSpace(body.Scope)
	if scope == "" {
		scope = "personal"
	}
	dept := strings.TrimSpace(body.Department)
	if scope == "department" && dept == "" {
		dept = actor.Department
	}
	if scope != "department" {
		dept = ""
	}
	if ok, msg := canWriteDingTalkTargetScope(actor, scope, dept, actor.UserID); !ok {
		s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.create", "dingtalk_group_target", "", "denied", "api", map[string]any{
			"name": name, "scope": scope, "department": dept, "reason": msg,
		})
		c.JSON(http.StatusForbidden, gin.H{"error": msg})
		return
	}
	if scope == "department" && dept == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "部门级推群目标必须指定所属部门"})
		return
	}
	targetType := strings.TrimSpace(body.TargetType)
	if targetType == "" {
		targetType = "webhook"
	}
	if targetType != "webhook" && targetType != "app_robot" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "targetType 仅支持 webhook 或 app_robot"})
		return
	}
	st := strings.TrimSpace(body.Status)
	if st == "" {
		st = "active"
	}
	if st != "active" && st != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status 仅支持 active 或 disabled"})
		return
	}

	var urlEnc, secEnc string
	channelID := strings.TrimSpace(body.ChannelID)
	openConvID := strings.TrimSpace(body.OpenConversationID)
	if targetType == "webhook" {
		if _, err := ValidateDingTalkWebhookURL(body.WebhookURL); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		urlEnc, err = s.encryptBriefingSecret(body.WebhookURL)
		if err != nil {
			if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "加密 Webhook URL 失败"})
			}
			return
		}
		if strings.TrimSpace(body.WebhookSecret) != "" {
			secEnc, err = s.encryptBriefingSecret(body.WebhookSecret)
			if err != nil {
				if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
					writeMissingMasterKey(c)
				} else {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "加密加签密钥失败"})
				}
				return
			}
		}
		channelID = ""
		openConvID = ""
	} else {
		if channelID == "" || openConvID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "应用机器人推群目标必须填写 channelId 和 openConversationId"})
			return
		}
	}

	id := "dtg_" + plazaNewID()
	now := time.Now().UTC()
	_, err = s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.dingtalk_group_targets
			(id, name, scope, department, owner_user_id, target_type,
			 webhook_url_enc, webhook_secret_enc, channel_id, open_conversation_id,
			 status, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12)
	`, id, name, scope, dept, actor.UserID, targetType, urlEnc, secEnc, channelID, openConvID, st, now)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存钉钉推群目标失败"})
		return
	}
	row, _ := s.loadDingTalkGroupTarget(c.Request.Context(), id)
	s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.create", "dingtalk_group_target", id, "success", "api", map[string]any{
		"name": name, "scope": scope, "department": dept, "targetType": targetType, "hasWebhook": urlEnc != "", "hasSecret": secEnc != "",
	})
	c.JSON(http.StatusCreated, gin.H{"item": row.toDTO()})
}

func (s *Server) plazaUpdateDingTalkGroupTarget(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var body struct {
		Name               *string `json:"name"`
		Scope              *string `json:"scope"`
		Department         *string `json:"department"`
		TargetType         *string `json:"targetType"`
		WebhookURL         *string `json:"webhookUrl"`
		WebhookSecret      *string `json:"webhookSecret"`
		ClearSecret        bool    `json:"clearSecret"`
		ChannelID          *string `json:"channelId"`
		OpenConversationID *string `json:"openConversationId"`
		Status             *string `json:"status"`
		ActorUserID        string  `json:"actorUserId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式无效"})
		return
	}
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, body.ActorUserID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.loadDingTalkGroupTarget(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "推群目标不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取推群目标失败"})
		return
	}
	if ok, msg := canWriteDingTalkTargetScope(actor, existing.Scope, existing.Department, existing.OwnerUserID); !ok {
		s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.update", "dingtalk_group_target", id, "denied", "api", map[string]any{"reason": msg})
		c.JSON(http.StatusForbidden, gin.H{"error": msg})
		return
	}

	next := existing
	if body.Name != nil {
		if trimmed := strings.TrimSpace(*body.Name); trimmed != "" {
			next.Name = trimmed
		}
	}
	if body.Scope != nil && strings.TrimSpace(*body.Scope) != "" {
		next.Scope = strings.TrimSpace(*body.Scope)
	}
	if body.Department != nil {
		next.Department = strings.TrimSpace(*body.Department)
	}
	if next.Scope != "department" {
		next.Department = ""
	} else if next.Department == "" {
		next.Department = actor.Department
	}
	if ok, msg := canWriteDingTalkTargetScope(actor, next.Scope, next.Department, existing.OwnerUserID); !ok {
		s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.update", "dingtalk_group_target", id, "denied", "api", map[string]any{"reason": msg})
		c.JSON(http.StatusForbidden, gin.H{"error": msg})
		return
	}
	if body.TargetType != nil && strings.TrimSpace(*body.TargetType) != "" {
		tt := strings.TrimSpace(*body.TargetType)
		if tt != "webhook" && tt != "app_robot" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "targetType 仅支持 webhook 或 app_robot"})
			return
		}
		next.TargetType = tt
	}
	if body.Status != nil && strings.TrimSpace(*body.Status) != "" {
		st := strings.TrimSpace(*body.Status)
		if st != "active" && st != "disabled" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "status 仅支持 active 或 disabled"})
			return
		}
		next.Status = st
	}
	if next.TargetType == "webhook" {
		if body.WebhookURL != nil && strings.TrimSpace(*body.WebhookURL) != "" && strings.TrimSpace(*body.WebhookURL) != secretMask {
			if _, err := ValidateDingTalkWebhookURL(*body.WebhookURL); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			enc, err := s.encryptBriefingSecret(*body.WebhookURL)
			if err != nil {
				if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
					writeMissingMasterKey(c)
				} else {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "加密 Webhook URL 失败"})
				}
				return
			}
			next.WebhookURLEnc = enc
		}
		if strings.TrimSpace(next.WebhookURLEnc) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Webhook 类型目标必须配置有效的 webhookUrl"})
			return
		}
		if body.ClearSecret {
			next.WebhookSecretEnc = ""
		} else if body.WebhookSecret != nil && strings.TrimSpace(*body.WebhookSecret) != "" && strings.TrimSpace(*body.WebhookSecret) != secretMask {
			enc, err := s.encryptBriefingSecret(*body.WebhookSecret)
			if err != nil {
				if errors.Is(err, secretcrypto.ErrVaultMasterKeyMissing) {
					writeMissingMasterKey(c)
				} else {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "加密加签密钥失败"})
				}
				return
			}
			next.WebhookSecretEnc = enc
		}
		next.ChannelID = ""
		next.OpenConversationID = ""
	} else {
		if body.ChannelID != nil {
			next.ChannelID = strings.TrimSpace(*body.ChannelID)
		}
		if body.OpenConversationID != nil {
			next.OpenConversationID = strings.TrimSpace(*body.OpenConversationID)
		}
		if next.ChannelID == "" || next.OpenConversationID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "应用机器人目标必须填写 channelId 和 openConversationId"})
			return
		}
		next.WebhookURLEnc = ""
		next.WebhookSecretEnc = ""
	}

	now := time.Now().UTC()
	_, err = s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dingtalk_group_targets
		SET name=$2, scope=$3, department=$4, target_type=$5,
		    webhook_url_enc=$6, webhook_secret_enc=$7, channel_id=$8, open_conversation_id=$9,
		    status=$10, updated_at=$11
		WHERE id=$1
	`, id, next.Name, next.Scope, next.Department, next.TargetType,
		next.WebhookURLEnc, next.WebhookSecretEnc, next.ChannelID, next.OpenConversationID,
		next.Status, now)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新推群目标失败"})
		return
	}
	updated, _ := s.loadDingTalkGroupTarget(c.Request.Context(), id)
	s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.update", "dingtalk_group_target", id, "success", "api", map[string]any{
		"name": updated.Name, "scope": updated.Scope, "status": updated.Status, "targetType": updated.TargetType,
	})
	c.JSON(http.StatusOK, gin.H{"item": updated.toDTO()})
}

func (s *Server) plazaDeleteDingTalkGroupTarget(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, "")
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	existing, err := s.loadDingTalkGroupTarget(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "推群目标不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取推群目标失败"})
		return
	}
	if ok, msg := canWriteDingTalkTargetScope(actor, existing.Scope, existing.Department, existing.OwnerUserID); !ok {
		s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.delete", "dingtalk_group_target", id, "denied", "api", map[string]any{"reason": msg})
		c.JSON(http.StatusForbidden, gin.H{"error": msg})
		return
	}
	_, err = s.db.Pool.Exec(c.Request.Context(), `DELETE FROM cp.dingtalk_group_targets WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "删除推群目标失败"})
		return
	}
	s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.delete", "dingtalk_group_target", id, "success", "api", map[string]any{
		"name": existing.Name, "scope": existing.Scope,
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id})
}

func (s *Server) plazaTestDingTalkGroupTarget(c *gin.Context) {
	id := strings.TrimSpace(c.Param("id"))
	var body struct {
		Message     string `json:"message"`
		ActorUserID string `json:"actorUserId"`
	}
	_ = c.ShouldBindJSON(&body)
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, body.ActorUserID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if actor.Tier == "viewer" {
		c.JSON(http.StatusForbidden, gin.H{"error": "只读成员（viewer）无权测试推群"})
		return
	}
	target, err := s.loadDingTalkGroupTarget(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "推群目标不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取推群目标失败"})
		return
	}
	if !canReadDingTalkTarget(actor, target) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权使用该推群目标"})
		return
	}
	testBody := strings.TrimSpace(body.Message)
	if testBody == "" {
		testBody = fmt.Sprintf("这是一条来自「智能体 Harness」的测试简报消息，用于验证目标 **%s** 的钉钉群推送连通性与加签配置。", target.Name)
	}
	title, md := FormatBriefingMarkdown("测试推群验证", time.Now(), "test", testBody)
	logEntry := s.deliverSingleTarget(c.Request.Context(), "_test_", "test_"+plazaNewID(), target, title, md)
	auditResult := "success"
	if logEntry.Status != "sent" {
		auditResult = "failed"
	}
	s.recordAuditFromContext(c, actor.UserID, "dingtalk_target.test", "dingtalk_group_target", id, auditResult, "api", map[string]any{
		"targetName": target.Name, "status": logEntry.Status, "httpStatus": logEntry.HTTPStatus,
	})
	c.JSON(http.StatusOK, gin.H{"ok": logEntry.Status == "sent", "delivery": logEntry})
}

func (s *Server) plazaListAutomationDeliveryTargets(c *gin.Context) {
	automationID := strings.TrimSpace(c.Param("id"))
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, "")
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if aStatus, aErr := s.requireAccessibleAutomation(c.Request.Context(), actor, automationID, false); aErr != nil {
		c.JSON(aStatus, gin.H{"error": aErr.Error()})
		return
	}
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT b.automation_id, b.target_id, b.enabled, b.created_by, b.created_at,
		       t.id, t.name, t.scope, t.department, t.owner_user_id, t.target_type,
		       t.webhook_url_enc, t.webhook_secret_enc, t.channel_id, t.open_conversation_id,
		       t.status, t.created_at, t.updated_at
		FROM cp.automation_delivery_targets b
		JOIN cp.dingtalk_group_targets t ON t.id = b.target_id
		WHERE b.automation_id = $1
		ORDER BY b.created_at ASC
	`, automationID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询定时任务推群目标失败"})
		return
	}
	defer rows.Close()
	items := []AutomationDeliveryTargetDTO{}
	for rows.Next() {
		var dto AutomationDeliveryTargetDTO
		var createdAt time.Time
		var r dingtalkGroupTargetRow
		if scanErr := rows.Scan(
			&dto.AutomationID, &dto.TargetID, &dto.Enabled, &dto.CreatedBy, &createdAt,
			&r.ID, &r.Name, &r.Scope, &r.Department, &r.OwnerUserID, &r.TargetType,
			&r.WebhookURLEnc, &r.WebhookSecretEnc, &r.ChannelID, &r.OpenConversationID,
			&r.Status, &r.CreatedAt, &r.UpdatedAt,
		); scanErr != nil {
			continue
		}
		if !canReadDingTalkTarget(actor, r) {
			continue
		}
		dto.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		dto.Target = r.toDTO()
		items = append(items, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaPutAutomationDeliveryTargets(c *gin.Context) {
	automationID := strings.TrimSpace(c.Param("id"))
	var body struct {
		TargetIDs   []string `json:"targetIds"`
		ActorUserID string   `json:"actorUserId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式无效"})
		return
	}
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, body.ActorUserID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if aStatus, aErr := s.requireAccessibleAutomation(c.Request.Context(), actor, automationID, true); aErr != nil {
		s.recordAuditFromContext(c, actor.UserID, "automation_delivery.bind", "automation", automationID, "denied", "api", map[string]any{"reason": aErr.Error()})
		c.JSON(aStatus, gin.H{"error": aErr.Error()})
		return
	}

	// Validate every requested targetId exists and is readable by actor
	cleanIDs := []string{}
	seen := map[string]bool{}
	for _, rawID := range body.TargetIDs {
		tid := strings.TrimSpace(rawID)
		if tid == "" || seen[tid] {
			continue
		}
		t, loadErr := s.loadDingTalkGroupTarget(c.Request.Context(), tid)
		if loadErr != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "推群目标不存在: " + tid})
			return
		}
		if !canReadDingTalkTarget(actor, t) {
			c.JSON(http.StatusForbidden, gin.H{"error": "无权引用该推群目标: " + t.Name})
			return
		}
		seen[tid] = true
		cleanIDs = append(cleanIDs, tid)
	}

	tx, err := s.db.Pool.Begin(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "无法开启事务"})
		return
	}
	defer tx.Rollback(c.Request.Context())

	if _, err := tx.Exec(c.Request.Context(), `DELETE FROM cp.automation_delivery_targets WHERE automation_id = $1`, automationID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "更新推群绑定失败"})
		return
	}
	for _, tid := range cleanIDs {
		if _, err := tx.Exec(c.Request.Context(), `
			INSERT INTO cp.automation_delivery_targets (automation_id, target_id, enabled, created_by, created_at)
			VALUES ($1, $2, TRUE, $3, NOW())
		`, automationID, tid, actor.UserID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "写入推群绑定失败"})
			return
		}
	}
	if err := tx.Commit(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交推群绑定失败"})
		return
	}

	s.recordAuditFromContext(c, actor.UserID, "automation_delivery.bind", "automation", automationID, "success", "api", map[string]any{
		"targetIds": cleanIDs,
	})
	s.plazaListAutomationDeliveryTargets(c)
}

func (s *Server) plazaListAutomationDeliveryLogs(c *gin.Context) {
	automationID := strings.TrimSpace(c.Param("id"))
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, "")
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if aStatus, aErr := s.requireAccessibleAutomation(c.Request.Context(), actor, automationID, false); aErr != nil {
		c.JSON(aStatus, gin.H{"error": aErr.Error()})
		return
	}
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT l.id, l.automation_id, l.run_id, l.target_id, COALESCE(t.name, ''),
		       l.status, l.http_status, l.error_message, l.message_preview, l.created_at
		FROM cp.automation_delivery_logs l
		LEFT JOIN cp.dingtalk_group_targets t ON t.id = l.target_id
		WHERE l.automation_id = $1
		ORDER BY l.created_at DESC
		LIMIT 50
	`, automationID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询推群日志失败"})
		return
	}
	defer rows.Close()
	items := []AutomationDeliveryLogDTO{}
	for rows.Next() {
		var dto AutomationDeliveryLogDTO
		var createdAt time.Time
		if scanErr := rows.Scan(
			&dto.ID, &dto.AutomationID, &dto.RunID, &dto.TargetID, &dto.TargetName,
			&dto.Status, &dto.HTTPStatus, &dto.ErrorMessage, &dto.MessagePreview, &createdAt,
		); scanErr != nil {
			continue
		}
		dto.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		items = append(items, dto)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaDeliverAutomationBriefing(c *gin.Context) {
	automationID := strings.TrimSpace(c.Param("id"))
	var body struct {
		RunID       string `json:"runId"`
		TaskName    string `json:"taskName"`
		Status      string `json:"status"`
		Body        string `json:"body"`
		Async       bool   `json:"async"`
		ActorUserID string `json:"actorUserId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式无效"})
		return
	}
	actor, status, err := s.resolveTemplateKBActor(c.Request.Context(), c, body.ActorUserID)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	if aStatus, aErr := s.requireAccessibleAutomation(c.Request.Context(), actor, automationID, true); aErr != nil {
		s.recordAuditFromContext(c, actor.UserID, "automation_delivery.trigger", "automation", automationID, "denied", "api", map[string]any{"reason": aErr.Error()})
		c.JSON(aStatus, gin.H{"error": aErr.Error()})
		return
	}
	taskName := strings.TrimSpace(body.TaskName)
	if taskName == "" {
		taskName = "定时简报任务"
	}
	st := strings.TrimSpace(body.Status)
	if st == "" {
		st = "completed"
	}
	s.recordAuditFromContext(c, actor.UserID, "automation_delivery.trigger", "automation", automationID, "success", "api", map[string]any{
		"runId": body.RunID, "async": body.Async, "status": st,
	})
	if body.Async {
		s.DeliverAutomationBriefingAsync(automationID, body.RunID, taskName, st, body.Body, time.Now())
		c.JSON(http.StatusAccepted, gin.H{"accepted": true, "async": true})
		return
	}
	logs, err := s.DeliverAutomationBriefing(c.Request.Context(), automationID, body.RunID, taskName, st, body.Body, time.Now())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "简报推群失败"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"accepted": true, "deliveries": logs})
}
