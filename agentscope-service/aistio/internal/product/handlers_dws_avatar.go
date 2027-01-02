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
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

const dwsAvatarMigrationSQL = `
CREATE SCHEMA IF NOT EXISTS cp;

CREATE TABLE IF NOT EXISTS cp.dws_avatar_accounts (
    owner_user_id           TEXT PRIMARY KEY,
    status                  TEXT NOT NULL DEFAULT 'unbound' CHECK (status IN ('unbound','authorizing','connected','paused','expired','error')),
    emergency_stopped       BOOLEAN NOT NULL DEFAULT FALSE,
    corp_id                 TEXT NOT NULL DEFAULT '',
    dingtalk_user_id        TEXT NOT NULL DEFAULT '',
    open_dingtalk_id        TEXT NOT NULL DEFAULT '',
    display_name            TEXT NOT NULL DEFAULT '',
    profile_name            TEXT NOT NULL DEFAULT '',
    credentials_enc         TEXT NOT NULL DEFAULT '',
    config_dir              TEXT NOT NULL DEFAULT '',
    keychain_dir            TEXT NOT NULL DEFAULT '',
    auto_mute_minutes       INT NOT NULL DEFAULT 15,
    max_consecutive_replies INT NOT NULL DEFAULT 3,
    fallback_handoff_text   TEXT NOT NULL DEFAULT '已为您转达本人，稍后回复您',
    history_poll_enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    allow_self_chat_test    BOOLEAN NOT NULL DEFAULT FALSE,
    last_error              TEXT NOT NULL DEFAULT '',
    last_heartbeat_at       TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cp.dws_event_routes (
    id                TEXT PRIMARY KEY,
    owner_user_id     TEXT NOT NULL,
    name              TEXT NOT NULL,
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    priority          INT NOT NULL DEFAULT 100,
    trigger_source    TEXT NOT NULL DEFAULT 'both' CHECK (trigger_source IN ('o2o_all','at_me','both')),
    contact_allowlist JSONB NOT NULL DEFAULT '[]'::jsonb,
    contact_blocklist JSONB NOT NULL DEFAULT '[]'::jsonb,
    group_allowlist   JSONB NOT NULL DEFAULT '[]'::jsonb,
    schedule_mode     TEXT NOT NULL DEFAULT 'always' CHECK (schedule_mode IN ('always','off_hours','custom')),
    schedule_config   JSONB NOT NULL DEFAULT '{}'::jsonb,
    target_agent_id   TEXT NOT NULL DEFAULT '',
    target_agent_name TEXT NOT NULL DEFAULT '',
    action_mode       TEXT NOT NULL DEFAULT 'draft_confirm' CHECK (action_mode IN ('direct_reply','draft_confirm','summary_only')),
    reply_prefix      TEXT NOT NULL DEFAULT '',
    ai_flag_policy    TEXT NOT NULL DEFAULT 'downgrade_to_draft' CHECK (ai_flag_policy IN ('downgrade_to_draft','ignore')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_dws_event_routes_owner_prio
    ON cp.dws_event_routes (owner_user_id, priority ASC, created_at ASC);

CREATE TABLE IF NOT EXISTS cp.dws_avatar_drafts (
    id                      TEXT PRIMARY KEY,
    owner_user_id           TEXT NOT NULL,
    route_id                TEXT NOT NULL DEFAULT '',
    kind                    TEXT NOT NULL DEFAULT 'draft' CHECK (kind IN ('draft','summary')),
    status                  TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','sent','dismissed','failed')),
    trigger_source          TEXT NOT NULL DEFAULT 'o2o_all',
    conversation_id         TEXT NOT NULL DEFAULT '',
    inbound_message_id      TEXT NOT NULL DEFAULT '',
    sender_open_dingtalk_id TEXT NOT NULL DEFAULT '',
    sender_user_id          TEXT NOT NULL DEFAULT '',
    sender_name             TEXT NOT NULL DEFAULT '',
    inbound_content         TEXT NOT NULL DEFAULT '',
    ai_send_flag            TEXT NOT NULL DEFAULT '',
    suggested_reply         TEXT NOT NULL DEFAULT '',
    final_reply             TEXT NOT NULL DEFAULT '',
    sent_open_task_id       TEXT NOT NULL DEFAULT '',
    sent_open_message_id    TEXT NOT NULL DEFAULT '',
    error_message           TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_dws_avatar_drafts_owner_status
    ON cp.dws_avatar_drafts (owner_user_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS cp.dws_conversation_guards (
    owner_user_id            TEXT NOT NULL,
    conversation_id          TEXT NOT NULL,
    muted_until              TIMESTAMPTZ,
    consecutive_auto_replies INT NOT NULL DEFAULT 0,
    circuit_broken           BOOLEAN NOT NULL DEFAULT FALSE,
    last_owner_manual_at     TIMESTAMPTZ,
    last_auto_reply_at       TIMESTAMPTZ,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, conversation_id)
);

CREATE TABLE IF NOT EXISTS cp.dws_sent_messages (
    owner_user_id   TEXT NOT NULL,
    open_message_id TEXT NOT NULL,
    open_task_id    TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL DEFAULT '',
    conversation_id TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, open_message_id)
);

CREATE TABLE IF NOT EXISTS cp.dws_inbound_dedup (
    owner_user_id TEXT NOT NULL,
    dedup_key     TEXT NOT NULL,
    event_id      TEXT NOT NULL DEFAULT '',
    message_id    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (owner_user_id, dedup_key)
);

CREATE TABLE IF NOT EXISTS cp.dws_avatar_audit_logs (
    id              TEXT PRIMARY KEY,
    owner_user_id   TEXT NOT NULL,
    event_type      TEXT NOT NULL,
    conversation_id TEXT NOT NULL DEFAULT '',
    message_id      TEXT NOT NULL DEFAULT '',
    route_id        TEXT NOT NULL DEFAULT '',
    target_agent_id TEXT NOT NULL DEFAULT '',
    decision        TEXT NOT NULL DEFAULT '',
    reason          TEXT NOT NULL DEFAULT '',
    detail_json     JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_dws_avatar_audit_logs_owner_time
    ON cp.dws_avatar_audit_logs (owner_user_id, created_at DESC);

ALTER TABLE cp.dws_avatar_accounts
    ADD COLUMN IF NOT EXISTS allow_self_chat_test BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE cp.dws_avatar_drafts
    ADD COLUMN IF NOT EXISTS sender_user_id TEXT NOT NULL DEFAULT '';
`

const (
	defaultDWSAutoMuteMinutes       = 15
	defaultDWSMaxConsecutiveReplies = 3
	defaultDWSFallbackHandoffText   = "已为您转达本人，稍后回复您"
)

// DWSBotReplyFunc produces a reply from the target Bot for an inbound DingTalk event.
type DWSBotReplyFunc func(ctx context.Context, ownerUserID string, route DWSEventRouteDTO, ev dwsavatar.InboundEvent) (string, error)

type DWSAccountDTO struct {
	OwnerUserID           string `json:"ownerUserId"`
	Status                string `json:"status"`
	EmergencyStopped      bool   `json:"emergencyStopped"`
	CorpID                string `json:"corpId"`
	DingTalkUserID        string `json:"dingtalkUserId"`
	OpenDingTalkID        string `json:"openDingtalkId"`
	DisplayName           string `json:"displayName"`
	ProfileName           string `json:"profileName"`
	HasCredentials        bool   `json:"hasCredentials"`
	AutoMuteMinutes       int    `json:"autoMuteMinutes"`
	MaxConsecutiveReplies int    `json:"maxConsecutiveReplies"`
	FallbackHandoffText   string `json:"fallbackHandoffText"`
	HistoryPollEnabled    bool   `json:"historyPollEnabled"`
	AllowSelfChatTest     bool   `json:"allowSelfChatTest"`
	LastError             string `json:"lastError"`
	LastHeartbeatAt       string `json:"lastHeartbeatAt,omitempty"`
	Listening             bool   `json:"listening"`
	CreatedAt             string `json:"createdAt,omitempty"`
	UpdatedAt             string `json:"updatedAt,omitempty"`
}

type DWSEventRouteDTO struct {
	ID               string                   `json:"id"`
	OwnerUserID      string                   `json:"ownerUserId"`
	Name             string                   `json:"name"`
	Enabled          bool                     `json:"enabled"`
	Priority         int                      `json:"priority"`
	TriggerSource    string                   `json:"triggerSource"`
	ContactAllowlist []string                 `json:"contactAllowlist"`
	ContactBlocklist []string                 `json:"contactBlocklist"`
	GroupAllowlist   []string                 `json:"groupAllowlist"`
	ScheduleMode     string                   `json:"scheduleMode"`
	ScheduleConfig   dwsavatar.ScheduleConfig `json:"scheduleConfig"`
	TargetAgentID    string                   `json:"targetAgentId"`
	TargetAgentName  string                   `json:"targetAgentName"`
	ActionMode       string                   `json:"actionMode"`
	ReplyPrefix      string                   `json:"replyPrefix"`
	AIFlagPolicy     string                   `json:"aiFlagPolicy"`
	CreatedAt        string                   `json:"createdAt"`
	UpdatedAt        string                   `json:"updatedAt"`
}

type DWSDraftDTO struct {
	ID                   string `json:"id"`
	OwnerUserID          string `json:"ownerUserId"`
	RouteID              string `json:"routeId"`
	Kind                 string `json:"kind"`
	Status               string `json:"status"`
	TriggerSource        string `json:"triggerSource"`
	ConversationID       string `json:"conversationId"`
	InboundMessageID     string `json:"inboundMessageId"`
	SenderOpenDingTalkID string `json:"senderOpenDingtalkId"`
	SenderName           string `json:"senderName"`
	InboundContent       string `json:"inboundContent"`
	AISendFlag           string `json:"aiSendFlag"`
	SuggestedReply       string `json:"suggestedReply"`
	FinalReply           string `json:"finalReply"`
	SentOpenTaskID       string `json:"sentOpenTaskId"`
	SentOpenMessageID    string `json:"sentOpenMessageId"`
	ErrorMessage         string `json:"errorMessage"`
	CreatedAt            string `json:"createdAt"`
	UpdatedAt            string `json:"updatedAt"`
}

type DWSAuditLogDTO struct {
	ID             string         `json:"id"`
	OwnerUserID    string         `json:"ownerUserId"`
	EventType      string         `json:"eventType"`
	ConversationID string         `json:"conversationId"`
	MessageID      string         `json:"messageId"`
	RouteID        string         `json:"routeId"`
	TargetAgentID  string         `json:"targetAgentId"`
	Decision       string         `json:"decision"`
	Reason         string         `json:"reason"`
	Detail         map[string]any `json:"detail"`
	CreatedAt      string         `json:"createdAt"`
}

type DWSProcessResult struct {
	Decision      string `json:"decision"`
	Reason        string `json:"reason"`
	RouteID       string `json:"routeId,omitempty"`
	DraftID       string `json:"draftId,omitempty"`
	OpenTaskID    string `json:"openTaskId,omitempty"`
	OpenMessageID string `json:"openMessageId,omitempty"`
}

func (s *Server) registerDWSAvatarRoutes(p *gin.RouterGroup) {
	mount := func(g *gin.RouterGroup) {
		g.GET("/dws-avatar/account", s.plazaDWSGetAccount)
		g.GET("/dws-avatar/groups", s.plazaDWSListGroups)
		g.PUT("/dws-avatar/account/settings", s.plazaDWSUpdateSettings)
		g.DELETE("/dws-avatar/account", s.plazaDWSUnbindAccount)

		g.POST("/dws-avatar/login/start", s.plazaDWSStartLogin)
		g.GET("/dws-avatar/login/status", s.plazaDWSLoginStatus)

		g.POST("/dws-avatar/emergency-stop", s.plazaDWSEmergencyStop)
		g.POST("/dws-avatar/resume", s.plazaDWSResume)

		g.GET("/dws-avatar/routes", s.plazaDWSListRoutes)
		g.POST("/dws-avatar/routes", s.plazaDWSCreateRoute)
		g.PUT("/dws-avatar/routes/:id", s.plazaDWSUpdateRoute)
		g.DELETE("/dws-avatar/routes/:id", s.plazaDWSDeleteRoute)

		g.GET("/dws-avatar/drafts", s.plazaDWSListDrafts)
		g.POST("/dws-avatar/drafts/:id/send", s.plazaDWSSendDraft)
		g.POST("/dws-avatar/drafts/:id/dismiss", s.plazaDWSDismissDraft)

		g.GET("/dws-avatar/audit-logs", s.plazaDWSListAuditLogs)
		g.POST("/dws-avatar/events/process", s.plazaDWSProcessInboundEvent)
	}
	mount(p)
	mount(p.Group("/v1"))
}

func (s *Server) getDWSManager() *dwsavatar.Manager {
	if s.dwsAvatarManager == nil {
		s.dwsAvatarManager = dwsavatar.NewManager(nil, "")
	}
	return s.dwsAvatarManager
}

// SetDWSManagerForTest injects a custom DWS manager (e.g., with mock runner) in tests.
func (s *Server) SetDWSManagerForTest(mgr *dwsavatar.Manager) {
	s.dwsAvatarManager = mgr
}

// SetDWSBotReplyFnForTest injects a deterministic Bot reply generator in tests.
func (s *Server) SetDWSBotReplyFnForTest(fn DWSBotReplyFunc) {
	s.dwsBotReplyFn = fn
}

// resolveDWSOwnerActor strictly resolves the current authenticated actor.
// Personal DWS avatar resources are strictly owner-only — admins have NO override.
func (s *Server) resolveDWSOwnerActor(c *gin.Context, bodyActor string) (string, bool) {
	actorID := strings.TrimSpace(s.resolvePlazaAuditActor(c, bodyActor))
	if actorID == "" {
		writeErr(c, http.StatusUnauthorized, "未认证或缺少本人身份标识")
		return "", false
	}
	return actorID, true
}

// ensureDWSResourceOwner checks existence and strict ownership of a route or draft.
// Returns 404 when the ID does not exist, and 403 when it belongs to another user (even for admin!).
func (s *Server) ensureDWSResourceOwner(ctx context.Context, table, id, actorUserID string) (int, error) {
	var rowOwner string
	var query string
	switch table {
	case "route":
		query = "SELECT owner_user_id FROM cp.dws_event_routes WHERE id = $1"
	case "draft":
		query = "SELECT owner_user_id FROM cp.dws_avatar_drafts WHERE id = $1"
	default:
		return http.StatusInternalServerError, errors.New("unsupported resource table")
	}
	err := s.db.Pool.QueryRow(ctx, query, id).Scan(&rowOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		if table == "route" {
			return http.StatusNotFound, errors.New("托管路由规则不存在")
		}
		return http.StatusNotFound, errors.New("草稿记录不存在")
	}
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if strings.TrimSpace(rowOwner) != strings.TrimSpace(actorUserID) {
		return http.StatusForbidden, errors.New("个人钉钉 DWS 分身严格仅本人可用，无权操作他人资源")
	}
	return http.StatusOK, nil
}

func (s *Server) ensureDWSAccountRow(ctx context.Context, ownerUserID string) (DWSAccountDTO, string, string, string, error) {
	if _, err := s.db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_avatar_accounts (owner_user_id)
		VALUES ($1)
		ON CONFLICT (owner_user_id) DO NOTHING
	`, ownerUserID); err != nil {
		return DWSAccountDTO{}, "", "", "", err
	}
	return s.loadDWSAccount(ctx, ownerUserID)
}

func (s *Server) loadDWSAccount(ctx context.Context, ownerUserID string) (DWSAccountDTO, string, string, string, error) {
	var dto DWSAccountDTO
	var credsEnc, cfgDir, kcDir string
	var hb *time.Time
	var createdAt, updatedAt time.Time
	err := s.db.Pool.QueryRow(ctx, `
		SELECT owner_user_id, status, emergency_stopped, corp_id, dingtalk_user_id, open_dingtalk_id,
		       display_name, profile_name, credentials_enc, config_dir, keychain_dir,
		       auto_mute_minutes, max_consecutive_replies, fallback_handoff_text, history_poll_enabled,
		       allow_self_chat_test, last_error, last_heartbeat_at, created_at, updated_at
		FROM cp.dws_avatar_accounts
		WHERE owner_user_id = $1
	`, ownerUserID).Scan(
		&dto.OwnerUserID, &dto.Status, &dto.EmergencyStopped, &dto.CorpID, &dto.DingTalkUserID, &dto.OpenDingTalkID,
		&dto.DisplayName, &dto.ProfileName, &credsEnc, &cfgDir, &kcDir,
		&dto.AutoMuteMinutes, &dto.MaxConsecutiveReplies, &dto.FallbackHandoffText, &dto.HistoryPollEnabled,
		&dto.AllowSelfChatTest, &dto.LastError, &hb, &createdAt, &updatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return DWSAccountDTO{
			OwnerUserID:           ownerUserID,
			Status:                "unbound",
			AutoMuteMinutes:       defaultDWSAutoMuteMinutes,
			MaxConsecutiveReplies: defaultDWSMaxConsecutiveReplies,
			FallbackHandoffText:   defaultDWSFallbackHandoffText,
			HistoryPollEnabled:    false,
		}, "", "", "", nil
	}
	if err != nil {
		return DWSAccountDTO{}, "", "", "", err
	}
	dto.HasCredentials = strings.TrimSpace(credsEnc) != ""
	dto.Listening = s.getDWSManager().IsListening(ownerUserID)
	if hb != nil {
		dto.LastHeartbeatAt = hb.UTC().Format(time.RFC3339)
	}
	dto.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	dto.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
	return dto, credsEnc, cfgDir, kcDir, nil
}

func (s *Server) appendDWSAudit(ctx context.Context, ownerUserID, eventType, conversationID, messageID, routeID, targetAgentID, decision, reason string, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	raw, _ := json.Marshal(detail)
	_, _ = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_avatar_audit_logs
			(id, owner_user_id, event_type, conversation_id, message_id, route_id, target_agent_id, decision, reason, detail_json)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb)
	`, uuid.NewString(), ownerUserID, eventType, conversationID, messageID, routeID, targetAgentID, decision, reason, string(raw))
}

func dirHasFiles(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

// maybeBackfillDWSAccountIdentity idempotently enriches open_dingtalk_id and display_name
// for already-connected accounts that lack those fields (e.g. legacy accounts authorized
// before GetSelf enrichment), with a 30s per-owner debounce to avoid repeated CLI calls.

// prepareEphemeralDWSDirs decrypts credentials_enc into an isolated ephemeral 0700/0600 temp dir.
// The caller MUST invoke cleanup immediately when finished. Never logs credential contents.
func (s *Server) prepareEphemeralDWSDirs(mgr *dwsavatar.Manager, ownerID, credsEnc string) (dwsavatar.UserDirs, func(), error) {
	dirs, cleanup, err := mgr.CreateEphemeralDirs(ownerID)
	if err != nil {
		return dwsavatar.UserDirs{}, func() {}, err
	}
	if strings.TrimSpace(credsEnc) != "" {
		plain, decErr := s.decryptBriefingSecret(credsEnc)
		if decErr != nil {
			cleanup()
			return dwsavatar.UserDirs{}, func() {}, fmt.Errorf("decrypt dws credentials: %w", decErr)
		}
		if plain != "" {
			if err := dwsavatar.RestoreCredentials(dirs, plain); err != nil {
				cleanup()
				return dwsavatar.UserDirs{}, func() {}, fmt.Errorf("restore dws credentials: %w", err)
			}
		}
	}
	return dirs, cleanup, nil
}

func (s *Server) maybeBackfillDWSAccountIdentity(ctx context.Context, ownerID string, acct DWSAccountDTO, credsEnc string) DWSAccountDTO {
	if acct.Status != "connected" {
		return acct
	}
	if strings.TrimSpace(acct.OpenDingTalkID) != "" && strings.TrimSpace(acct.DisplayName) != "" {
		return acct
	}
	mgr := s.getDWSManager()
	if !mgr.CheckBinary(ctx).Available {
		return acct
	}

	s.dwsIdentityBackfillMu.Lock()
	if s.dwsIdentityBackfillAt == nil {
		s.dwsIdentityBackfillAt = make(map[string]time.Time)
	}
	if last, ok := s.dwsIdentityBackfillAt[ownerID]; ok && time.Since(last) < 30*time.Second {
		s.dwsIdentityBackfillMu.Unlock()
		return acct
	}
	s.dwsIdentityBackfillAt[ownerID] = time.Now()
	s.dwsIdentityBackfillMu.Unlock()

	dirs, unlockDirs, err := s.lockLiveDWSDirs(ownerID, credsEnc)
	if err != nil {
		return acct
	}
	defer unlockDirs()

	qctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	self, err := mgr.Runner().GetSelf(qctx, dirs)
	if err == nil {
		_ = s.persistLiveDWSCredentials(ownerID)
	}
	if err != nil {
		s.appendDWSAudit(ctx, ownerID, "identity_backfill_failed", "", "", "", "", "failed", "get_self_error", map[string]any{
			"hasOpenDingTalkId": strings.TrimSpace(acct.OpenDingTalkID) != "",
			"hasDisplayName":    strings.TrimSpace(acct.DisplayName) != "",
			"errorCategory":     "get_self_error",
		})
		return acct
	}
	newCorp := firstNonEmptyStr(acct.CorpID, self.CorpID)
	newUser := firstNonEmptyStr(acct.DingTalkUserID, self.UserID)
	newOpenID := firstNonEmptyStr(acct.OpenDingTalkID, self.OpenDingTalkID)
	newName := firstNonEmptyStr(acct.DisplayName, self.DisplayName)
	if newCorp == acct.CorpID && newUser == acct.DingTalkUserID &&
		newOpenID == acct.OpenDingTalkID && newName == acct.DisplayName {
		s.appendDWSAudit(ctx, ownerID, "identity_backfill_failed", "", "", "", "", "incomplete", "identity_still_missing", map[string]any{
			"hasOpenDingTalkId": strings.TrimSpace(newOpenID) != "",
			"hasDisplayName":    strings.TrimSpace(newName) != "",
			"diagnostic":        truncateRunes(strings.TrimSpace(self.Diagnostic), 120, "…"),
		})
		return acct
	}
	if _, dbErr := s.db.Pool.Exec(ctx, `
		UPDATE cp.dws_avatar_accounts
		SET corp_id = CASE WHEN $2 <> '' THEN $2 ELSE corp_id END,
		    dingtalk_user_id = CASE WHEN $3 <> '' THEN $3 ELSE dingtalk_user_id END,
		    open_dingtalk_id = CASE WHEN $4 <> '' THEN $4 ELSE open_dingtalk_id END,
		    display_name = CASE WHEN $5 <> '' THEN $5 ELSE display_name END,
		    updated_at = NOW()
		WHERE owner_user_id = $1 AND status = 'connected'
	`, ownerID, newCorp, newUser, newOpenID, newName); dbErr != nil {
		s.appendDWSAudit(ctx, ownerID, "identity_backfill_failed", "", "", "", "", "failed", "db_update_failed", map[string]any{
			"hasOpenDingTalkId": strings.TrimSpace(acct.OpenDingTalkID) != "",
			"hasDisplayName":    strings.TrimSpace(acct.DisplayName) != "",
			"errorCategory":     "db_update_failed",
		})
		return acct
	}
	acct.CorpID = newCorp
	acct.DingTalkUserID = newUser
	acct.OpenDingTalkID = newOpenID
	acct.DisplayName = newName
	s.appendDWSAudit(ctx, ownerID, "identity_backfill", "", "", "", "", "updated", "identity_backfilled", map[string]any{
		"hasOpenDingTalkId": strings.TrimSpace(newOpenID) != "",
		"hasDisplayName":    strings.TrimSpace(newName) != "",
		"diagnostic":        truncateRunes(strings.TrimSpace(self.Diagnostic), 120, "…"),
	})
	return acct
}

// RestoreConnectedDWSAccounts restores listeners and backfills missing identity fields
// for existing connected accounts on server startup.
func (s *Server) RestoreConnectedDWSAccounts(ctx context.Context) {
	if s == nil || s.db == nil || s.db.Pool == nil {
		return
	}
	mgr := s.getDWSManager()
	if !mgr.CheckBinary(ctx).Available {
		return
	}
	rows, err := s.db.Pool.Query(ctx, `
		SELECT owner_user_id
		FROM cp.dws_avatar_accounts
		WHERE status = 'connected' AND emergency_stopped = FALSE
	`)
	if err != nil {
		return
	}
	var owners []string
	for rows.Next() {
		var ownerID string
		if err := rows.Scan(&ownerID); err == nil && strings.TrimSpace(ownerID) != "" {
			owners = append(owners, strings.TrimSpace(ownerID))
		}
	}
	rows.Close()

	for _, ownerID := range owners {
		acct, credsEnc, _, _, loadErr := s.loadDWSAccount(ctx, ownerID)
		if loadErr != nil || acct.Status != "connected" || acct.EmergencyStopped {
			continue
		}
		dirs, dirErr := s.ensureLiveDWSDirs(ownerID, credsEnc)
		if dirErr != nil {
			continue
		}
		acct = s.maybeBackfillDWSAccountIdentity(ctx, ownerID, acct, credsEnc)
		if !mgr.IsListening(ownerID) {
			oid := ownerID
			mgr.StartListenersWithCleanup(oid, acct.ProfileName, dirs, func() { s.releaseLiveDWSDirs(oid) }, func(ev dwsavatar.InboundEvent) {
				_, _ = s.processDWSInboundEvent(context.Background(), oid, ev, time.Now().UTC())
			}, func() {
				_, _ = s.db.Pool.Exec(context.Background(), `UPDATE cp.dws_avatar_accounts SET last_heartbeat_at = NOW() WHERE owner_user_id = $1`, oid)
			})
			s.startDWSGroupRobotIntake(oid, acct.ProfileName, dirs, acct)
		}
	}
}

func (s *Server) plazaDWSGetAccount(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	mgr := s.getDWSManager()
	binStatus := mgr.CheckBinary(c.Request.Context())
	acct, credsEnc, _, _, err := s.loadDWSAccount(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	acct = s.maybeBackfillDWSAccountIdentity(c.Request.Context(), ownerID, acct, credsEnc)
	c.JSON(http.StatusOK, gin.H{
		"dwsStatus":    binStatus,
		"account":      acct,
		"loginSession": mgr.GetLoginSession(ownerID),
	})
}

func (s *Server) plazaDWSUpdateSettings(c *gin.Context) {
	var body struct {
		ActorUserID           string  `json:"actorUserId"`
		AutoMuteMinutes       *int    `json:"autoMuteMinutes"`
		MaxConsecutiveReplies *int    `json:"maxConsecutiveReplies"`
		FallbackHandoffText   *string `json:"fallbackHandoffText"`
		HistoryPollEnabled    *bool   `json:"historyPollEnabled"`
		AllowSelfChatTest     *bool   `json:"allowSelfChatTest"`
		ProfileName           *string `json:"profileName"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "请求体格式无效")
		return
	}
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	acct, _, _, _, err := s.ensureDWSAccountRow(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	muteMin := acct.AutoMuteMinutes
	if body.AutoMuteMinutes != nil {
		if *body.AutoMuteMinutes < 1 || *body.AutoMuteMinutes > 240 {
			writeErr(c, http.StatusBadRequest, "人工接管静默分钟数须在 1–240 之间")
			return
		}
		muteMin = *body.AutoMuteMinutes
	}
	maxReplies := acct.MaxConsecutiveReplies
	if body.MaxConsecutiveReplies != nil {
		if *body.MaxConsecutiveReplies < 1 || *body.MaxConsecutiveReplies > 20 {
			writeErr(c, http.StatusBadRequest, "连续自动回复上限须在 1–20 轮之间")
			return
		}
		maxReplies = *body.MaxConsecutiveReplies
	}
	fallbackText := acct.FallbackHandoffText
	if body.FallbackHandoffText != nil {
		t := strings.TrimSpace(*body.FallbackHandoffText)
		if t == "" {
			t = defaultDWSFallbackHandoffText
		}
		fallbackText = t
	}
	histPoll := acct.HistoryPollEnabled
	if body.HistoryPollEnabled != nil {
		histPoll = *body.HistoryPollEnabled
	}
	allowSelfChat := acct.AllowSelfChatTest
	if body.AllowSelfChatTest != nil {
		allowSelfChat = *body.AllowSelfChatTest
	}
	profileName := acct.ProfileName
	if body.ProfileName != nil {
		profileName = strings.TrimSpace(*body.ProfileName)
	}

	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_accounts
		SET auto_mute_minutes = $2,
		    max_consecutive_replies = $3,
		    fallback_handoff_text = $4,
		    history_poll_enabled = $5,
		    allow_self_chat_test = $6,
		    profile_name = $7,
		    updated_at = NOW()
		WHERE owner_user_id = $1
	`, ownerID, muteMin, maxReplies, fallbackText, histPoll, allowSelfChat, profileName); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	updated, _, _, _, err := s.loadDWSAccount(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"account": updated})
}

func (s *Server) plazaDWSStartLogin(c *gin.Context) {
	var body struct {
		ActorUserID string `json:"actorUserId"`
		ProfileName string `json:"profileName"`
	}
	_ = c.ShouldBindJSON(&body)
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	mgr := s.getDWSManager()
	binSt := mgr.CheckBinary(c.Request.Context())
	if !binSt.Available {
		writeErr(c, http.StatusServiceUnavailable, binSt.Message)
		return
	}
	if _, _, _, _, err := s.ensureDWSAccountRow(c.Request.Context(), ownerID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	profile := strings.TrimSpace(body.ProfileName)
	info, err := mgr.StartDeviceLogin(c.Request.Context(), ownerID, profile, func(res dwsavatar.AuthStatusResult, dirs dwsavatar.UserDirs, loginErr error) {
		bgCtx := context.Background()
		if loginErr != nil || !res.Authenticated {
			errMsg := "设备扫码授权未完成"
			if loginErr != nil {
				errMsg = loginErr.Error()
			}
			_, _ = s.db.Pool.Exec(bgCtx, `
				UPDATE cp.dws_avatar_accounts
				SET status = 'error', last_error = $2, updated_at = NOW()
				WHERE owner_user_id = $1 AND status = 'authorizing'
			`, ownerID, errMsg)
			return
		}
		if strings.TrimSpace(res.OpenDingTalkID) == "" || strings.TrimSpace(res.DisplayName) == "" {
			if self, selfErr := mgr.Runner().GetSelf(bgCtx, dirs); selfErr == nil {
				res.CorpID = firstNonEmptyStr(res.CorpID, self.CorpID)
				res.UserID = firstNonEmptyStr(res.UserID, self.UserID)
				res.OpenDingTalkID = firstNonEmptyStr(res.OpenDingTalkID, self.OpenDingTalkID)
				res.DisplayName = firstNonEmptyStr(res.DisplayName, self.DisplayName)
			}
		}
		packed, packErr := dwsavatar.PackCredentials(dirs)
		if packErr != nil || strings.TrimSpace(packed) == "" {
			_, _ = s.db.Pool.Exec(bgCtx, `UPDATE cp.dws_avatar_accounts SET status = 'error', last_error = 'credential pack failed', updated_at = NOW() WHERE owner_user_id = $1`, ownerID)
			return
		}
		credsEnc, encErr := s.encryptBriefingSecret(packed)
		if encErr != nil || strings.TrimSpace(credsEnc) == "" {
			_, _ = s.db.Pool.Exec(bgCtx, `UPDATE cp.dws_avatar_accounts SET status = 'error', last_error = 'credential encryption failed', updated_at = NOW() WHERE owner_user_id = $1`, ownerID)
			return
		}
		_, _ = s.db.Pool.Exec(bgCtx, `
			UPDATE cp.dws_avatar_accounts
			SET status = 'connected',
			    emergency_stopped = FALSE,
			    corp_id = $2,
			    dingtalk_user_id = $3,
			    open_dingtalk_id = $4,
			    display_name = $5,
			    profile_name = CASE WHEN $6 <> '' THEN $6 ELSE profile_name END,
			    credentials_enc = $7,
			    config_dir = '',
			    keychain_dir = '',
			    last_error = '',
			    last_heartbeat_at = NOW(),
			    updated_at = NOW()
			WHERE owner_user_id = $1
		`, ownerID, res.CorpID, res.UserID, res.OpenDingTalkID, res.DisplayName, res.ProfileName, credsEnc)
		s.appendDWSAudit(bgCtx, ownerID, "auth_complete", "", "", "", "", "connected", "device_oauth_success", map[string]any{
			"hasCorpId":         strings.TrimSpace(res.CorpID) != "",
			"hasOpenDingtalkId": strings.TrimSpace(res.OpenDingTalkID) != "",
		})
		listenDirs, listenErr := s.ensureLiveDWSDirs(ownerID, credsEnc)
		if listenErr != nil {
			return
		}
		mgr.StartListenersWithCleanup(ownerID, res.ProfileName, listenDirs, func() { s.releaseLiveDWSDirs(ownerID) }, func(ev dwsavatar.InboundEvent) {
			_, _ = s.processDWSInboundEvent(context.Background(), ownerID, ev, time.Now().UTC())
		}, func() {
			_, _ = s.db.Pool.Exec(context.Background(), `UPDATE cp.dws_avatar_accounts SET last_heartbeat_at = NOW() WHERE owner_user_id = $1`, ownerID)
		})
		if acct, _, _, _, loadErr := s.loadDWSAccount(context.Background(), ownerID); loadErr == nil {
			s.startDWSGroupRobotIntake(ownerID, res.ProfileName, listenDirs, acct)
		}
	})
	if err != nil {
		if errors.Is(err, dwsavatar.ErrDWSUnavailable) {
			writeErr(c, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeErr(c, http.StatusBadGateway, err.Error())
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_accounts
		SET status = 'authorizing', profile_name = CASE WHEN $2 <> '' THEN $2 ELSE profile_name END, last_error = '', updated_at = NOW()
		WHERE owner_user_id = $1
	`, ownerID, profile)
	s.appendDWSAudit(c.Request.Context(), ownerID, "auth_start", "", "", "", "", "authorizing", "device_flow_started", map[string]any{
		"expiresIn": info.ExpiresIn,
	})
	c.JSON(http.StatusOK, gin.H{
		"login": info,
	})
}

func (s *Server) plazaDWSLoginStatus(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	mgr := s.getDWSManager()
	acct, credsEnc, _, _, err := s.loadDWSAccount(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	acct = s.maybeBackfillDWSAccountIdentity(c.Request.Context(), ownerID, acct, credsEnc)
	c.JSON(http.StatusOK, gin.H{
		"account":      acct,
		"loginSession": mgr.GetLoginSession(ownerID),
		"dwsStatus":    mgr.CheckBinary(c.Request.Context()),
	})
}

func (s *Server) plazaDWSEmergencyStop(c *gin.Context) {
	var body struct {
		ActorUserID string `json:"actorUserId"`
		Reason      string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	if _, _, _, _, err := s.ensureDWSAccountRow(c.Request.Context(), ownerID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.getDWSManager().StopOwner(ownerID)
	s.stopDWSGroupRobotIntake(ownerID)
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_accounts
		SET emergency_stopped = TRUE,
		    status = CASE WHEN status = 'connected' THEN 'paused' ELSE status END,
		    updated_at = NOW()
		WHERE owner_user_id = $1
	`, ownerID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		reason = "manual_emergency_stop"
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "emergency_stop", "", "", "", "", "stopped", reason, nil)
	acct, _, _, _, _ := s.loadDWSAccount(c.Request.Context(), ownerID)
	c.JSON(http.StatusOK, gin.H{"account": acct})
}

func (s *Server) plazaDWSResume(c *gin.Context) {
	var body struct {
		ActorUserID string `json:"actorUserId"`
	}
	_ = c.ShouldBindJSON(&body)
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	acct, credsEnc, _, _, err := s.ensureDWSAccountRow(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	nextStatus := acct.Status
	if acct.Status == "paused" && strings.TrimSpace(credsEnc) != "" {
		nextStatus = "connected"
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_accounts
		SET emergency_stopped = FALSE, status = $2, updated_at = NOW()
		WHERE owner_user_id = $1
	`, ownerID, nextStatus); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if nextStatus == "connected" && strings.TrimSpace(credsEnc) != "" {
		mgr := s.getDWSManager()
		if mgr.CheckBinary(c.Request.Context()).Available {
			if dirs, dirErr := s.ensureLiveDWSDirs(ownerID, credsEnc); dirErr == nil {
				mgr.StartListenersWithCleanup(ownerID, acct.ProfileName, dirs, func() { s.releaseLiveDWSDirs(ownerID) }, func(ev dwsavatar.InboundEvent) {
					_, _ = s.processDWSInboundEvent(context.Background(), ownerID, ev, time.Now().UTC())
				}, func() {
					_, _ = s.db.Pool.Exec(context.Background(), `UPDATE cp.dws_avatar_accounts SET last_heartbeat_at = NOW() WHERE owner_user_id = $1`, ownerID)
				})
				s.startDWSGroupRobotIntake(ownerID, acct.ProfileName, dirs, acct)
			}
		}
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "resume", "", "", "", "", "resumed", "manual_resume", nil)
	updated, updatedCreds, _, _, _ := s.loadDWSAccount(c.Request.Context(), ownerID)
	updated = s.maybeBackfillDWSAccountIdentity(c.Request.Context(), ownerID, updated, updatedCreds)
	c.JSON(http.StatusOK, gin.H{"account": updated})
}

func (s *Server) plazaDWSUnbindAccount(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	mgr := s.getDWSManager()
	mgr.StopOwner(ownerID)
	s.stopDWSGroupRobotIntake(ownerID)
	s.releaseLiveDWSDirs(ownerID)
	if dirs, err := mgr.EnsureDirs(ownerID); err == nil {
		_ = dwsavatar.RemoveUserDirs(dirs)
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_accounts
		SET status = 'unbound',
		    emergency_stopped = FALSE,
		    corp_id = '',
		    dingtalk_user_id = '',
		    open_dingtalk_id = '',
		    display_name = '',
		    credentials_enc = '',
		    config_dir = '',
		    keychain_dir = '',
		    last_error = '',
		    last_heartbeat_at = NULL,
		    updated_at = NOW()
		WHERE owner_user_id = $1
	`, ownerID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "unbind", "", "", "", "", "unbound", "user_unbind_destroy_credentials", nil)
	updated, _, _, _, _ := s.loadDWSAccount(c.Request.Context(), ownerID)
	c.JSON(http.StatusOK, gin.H{"account": updated, "unbound": true})
}

type dwsRoutePayload struct {
	ActorUserID      string                    `json:"actorUserId"`
	Name             string                    `json:"name"`
	Enabled          *bool                     `json:"enabled"`
	Priority         *int                      `json:"priority"`
	TriggerSource    string                    `json:"triggerSource"`
	ContactAllowlist []string                  `json:"contactAllowlist"`
	ContactBlocklist []string                  `json:"contactBlocklist"`
	GroupAllowlist   []string                  `json:"groupAllowlist"`
	ScheduleMode     string                    `json:"scheduleMode"`
	ScheduleConfig   *dwsavatar.ScheduleConfig `json:"scheduleConfig"`
	TargetAgentID    string                    `json:"targetAgentId"`
	TargetAgentName  string                    `json:"targetAgentName"`
	ActionMode       string                    `json:"actionMode"`
	ReplyPrefix      string                    `json:"replyPrefix"`
	AIFlagPolicy     string                    `json:"aiFlagPolicy"`
}

func normalizeStringSlice(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool)
	for _, s := range in {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func validateDWSRoutePayload(p *dwsRoutePayload) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("规则名称不能为空")
	}
	if p.TriggerSource == "" {
		p.TriggerSource = dwsavatar.TriggerBoth
	}
	switch p.TriggerSource {
	case dwsavatar.TriggerO2OAll, dwsavatar.TriggerAtMe, dwsavatar.TriggerBoth:
	default:
		return errors.New("触发来源无效（仅支持 o2o_all / at_me / both）")
	}
	if p.ScheduleMode == "" {
		p.ScheduleMode = dwsavatar.ScheduleAlways
	}
	switch p.ScheduleMode {
	case dwsavatar.ScheduleAlways, dwsavatar.ScheduleOffHours, dwsavatar.ScheduleCustom:
	default:
		return errors.New("托管时段模式无效（仅支持 always / off_hours / custom）")
	}
	if p.ActionMode == "" {
		p.ActionMode = dwsavatar.ActionDraftConfirm
	}
	switch p.ActionMode {
	case dwsavatar.ActionDirectReply, dwsavatar.ActionDraftConfirm, dwsavatar.ActionSummaryOnly:
	default:
		return errors.New("回复动作无效（仅支持 direct_reply / draft_confirm / summary_only）")
	}
	if p.AIFlagPolicy == "" {
		p.AIFlagPolicy = dwsavatar.AIFlagPolicyDowngrade
	}
	switch p.AIFlagPolicy {
	case dwsavatar.AIFlagPolicyDowngrade, dwsavatar.AIFlagPolicyIgnore:
	default:
		return errors.New("AI 标记处理策略无效（仅支持 downgrade_to_draft / ignore）")
	}
	p.TargetAgentID = strings.TrimSpace(p.TargetAgentID)
	if p.TargetAgentID == "" {
		return errors.New("请选择目标 Bot")
	}
	p.TargetAgentName = strings.TrimSpace(p.TargetAgentName)
	p.ReplyPrefix = strings.TrimSpace(p.ReplyPrefix)
	p.ContactAllowlist = normalizeStringSlice(p.ContactAllowlist)
	p.ContactBlocklist = normalizeStringSlice(p.ContactBlocklist)
	p.GroupAllowlist = normalizeStringSlice(p.GroupAllowlist)
	return nil
}

func (s *Server) listDWSRoutesForOwner(ctx context.Context, ownerUserID string) ([]DWSEventRouteDTO, error) {
	rows, err := s.db.Pool.Query(ctx, `
		SELECT id, owner_user_id, name, enabled, priority, trigger_source,
		       contact_allowlist, contact_blocklist, group_allowlist,
		       schedule_mode, schedule_config, target_agent_id, target_agent_name,
		       action_mode, reply_prefix, ai_flag_policy, created_at, updated_at
		FROM cp.dws_event_routes
		WHERE owner_user_id = $1
		ORDER BY priority ASC, created_at ASC
	`, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DWSEventRouteDTO, 0)
	for rows.Next() {
		var r DWSEventRouteDTO
		var allowB, blockB, groupB, schedB []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&r.ID, &r.OwnerUserID, &r.Name, &r.Enabled, &r.Priority, &r.TriggerSource,
			&allowB, &blockB, &groupB,
			&r.ScheduleMode, &schedB, &r.TargetAgentID, &r.TargetAgentName,
			&r.ActionMode, &r.ReplyPrefix, &r.AIFlagPolicy, &createdAt, &updatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(allowB, &r.ContactAllowlist)
		_ = json.Unmarshal(blockB, &r.ContactBlocklist)
		_ = json.Unmarshal(groupB, &r.GroupAllowlist)
		_ = json.Unmarshal(schedB, &r.ScheduleConfig)
		if r.ContactAllowlist == nil {
			r.ContactAllowlist = []string{}
		}
		if r.ContactBlocklist == nil {
			r.ContactBlocklist = []string{}
		}
		if r.GroupAllowlist == nil {
			r.GroupAllowlist = []string{}
		}
		if r.ScheduleConfig.Weekdays == nil {
			r.ScheduleConfig.Weekdays = []int{}
		}
		r.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		r.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Server) plazaDWSListRoutes(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	routes, err := s.listDWSRoutesForOwner(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"routes": routes})
}

func (s *Server) plazaDWSCreateRoute(c *gin.Context) {
	var body dwsRoutePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "请求体格式无效")
		return
	}
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	if err := validateDWSRoutePayload(&body); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	prio := 100
	if body.Priority != nil {
		prio = *body.Priority
	}
	schedCfg := dwsavatar.ScheduleConfig{Weekdays: []int{1, 2, 3, 4, 5}, StartTime: "18:00", EndTime: "09:00"}
	if body.ScheduleConfig != nil {
		schedCfg = *body.ScheduleConfig
	}
	id := uuid.NewString()
	_, err := s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.dws_event_routes
			(id, owner_user_id, name, enabled, priority, trigger_source,
			 contact_allowlist, contact_blocklist, group_allowlist,
			 schedule_mode, schedule_config, target_agent_id, target_agent_name,
			 action_mode, reply_prefix, ai_flag_policy)
		VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8::jsonb,$9::jsonb,$10,$11::jsonb,$12,$13,$14,$15,$16)
	`,
		id, ownerID, body.Name, enabled, prio, body.TriggerSource,
		string(plazaMarshalJSON(body.ContactAllowlist, "[]")),
		string(plazaMarshalJSON(body.ContactBlocklist, "[]")),
		string(plazaMarshalJSON(body.GroupAllowlist, "[]")),
		body.ScheduleMode, string(plazaMarshalJSON(schedCfg, "{}")),
		body.TargetAgentID, body.TargetAgentName,
		body.ActionMode, body.ReplyPrefix, body.AIFlagPolicy,
	)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "route_create", "", "", id, body.TargetAgentID, "created", body.Name, map[string]any{
		"actionMode":   body.ActionMode,
		"aiFlagPolicy": body.AIFlagPolicy,
	})
	routes, _ := s.listDWSRoutesForOwner(c.Request.Context(), ownerID)
	var created *DWSEventRouteDTO
	for i := range routes {
		if routes[i].ID == id {
			created = &routes[i]
			break
		}
	}
	c.JSON(http.StatusCreated, gin.H{"route": created})
}

func (s *Server) plazaDWSUpdateRoute(c *gin.Context) {
	routeID := strings.TrimSpace(c.Param("id"))
	var body dwsRoutePayload
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "请求体格式无效")
		return
	}
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	if code, err := s.ensureDWSResourceOwner(c.Request.Context(), "route", routeID, ownerID); err != nil {
		writeErr(c, code, err.Error())
		return
	}
	if err := validateDWSRoutePayload(&body); err != nil {
		writeErr(c, http.StatusBadRequest, err.Error())
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	prio := 100
	if body.Priority != nil {
		prio = *body.Priority
	}
	schedCfg := dwsavatar.ScheduleConfig{}
	if body.ScheduleConfig != nil {
		schedCfg = *body.ScheduleConfig
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_event_routes
		SET name = $3, enabled = $4, priority = $5, trigger_source = $6,
		    contact_allowlist = $7::jsonb, contact_blocklist = $8::jsonb, group_allowlist = $9::jsonb,
		    schedule_mode = $10, schedule_config = $11::jsonb,
		    target_agent_id = $12, target_agent_name = $13,
		    action_mode = $14, reply_prefix = $15, ai_flag_policy = $16,
		    updated_at = NOW()
		WHERE id = $1 AND owner_user_id = $2
	`,
		routeID, ownerID, body.Name, enabled, prio, body.TriggerSource,
		string(plazaMarshalJSON(body.ContactAllowlist, "[]")),
		string(plazaMarshalJSON(body.ContactBlocklist, "[]")),
		string(plazaMarshalJSON(body.GroupAllowlist, "[]")),
		body.ScheduleMode, string(plazaMarshalJSON(schedCfg, "{}")),
		body.TargetAgentID, body.TargetAgentName,
		body.ActionMode, body.ReplyPrefix, body.AIFlagPolicy,
	); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "route_update", "", "", routeID, body.TargetAgentID, "updated", body.Name, nil)
	routes, _ := s.listDWSRoutesForOwner(c.Request.Context(), ownerID)
	var updated *DWSEventRouteDTO
	for i := range routes {
		if routes[i].ID == routeID {
			updated = &routes[i]
			break
		}
	}
	c.JSON(http.StatusOK, gin.H{"route": updated})
}

func (s *Server) plazaDWSDeleteRoute(c *gin.Context) {
	routeID := strings.TrimSpace(c.Param("id"))
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	if code, err := s.ensureDWSResourceOwner(c.Request.Context(), "route", routeID, ownerID); err != nil {
		writeErr(c, code, err.Error())
		return
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), `DELETE FROM cp.dws_event_routes WHERE id = $1 AND owner_user_id = $2`, routeID, ownerID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "route_delete", "", "", routeID, "", "deleted", "", nil)
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": routeID})
}

func (s *Server) plazaDWSListDrafts(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	statusFilter := strings.TrimSpace(c.Query("status"))
	kindFilter := strings.TrimSpace(c.Query("kind"))
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT id, owner_user_id, route_id, kind, status, trigger_source, conversation_id,
		       inbound_message_id, sender_open_dingtalk_id, sender_name, inbound_content,
		       ai_send_flag, suggested_reply, final_reply, sent_open_task_id, sent_open_message_id,
		       error_message, created_at, updated_at
		FROM cp.dws_avatar_drafts
		WHERE owner_user_id = $1
		  AND ($2 = '' OR status = $2)
		  AND ($3 = '' OR kind = $3)
		ORDER BY created_at DESC
		LIMIT 100
	`, ownerID, statusFilter, kindFilter)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	out := make([]DWSDraftDTO, 0)
	for rows.Next() {
		var d DWSDraftDTO
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&d.ID, &d.OwnerUserID, &d.RouteID, &d.Kind, &d.Status, &d.TriggerSource, &d.ConversationID,
			&d.InboundMessageID, &d.SenderOpenDingTalkID, &d.SenderName, &d.InboundContent,
			&d.AISendFlag, &d.SuggestedReply, &d.FinalReply, &d.SentOpenTaskID, &d.SentOpenMessageID,
			&d.ErrorMessage, &createdAt, &updatedAt,
		); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		d.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		d.UpdatedAt = updatedAt.UTC().Format(time.RFC3339)
		out = append(out, d)
	}
	c.JSON(http.StatusOK, gin.H{"drafts": out})
}

func buildDWSSendMessageRequest(triggerSource, convID, senderOpenID, senderUserID, content, idemKey string) dwsavatar.SendMessageRequest {
	isGroup := triggerSource == dwsavatar.TriggerAtMe
	var atOpenIDs []string
	if isGroup && strings.TrimSpace(senderOpenID) != "" {
		atOpenIDs = []string{strings.TrimSpace(senderOpenID)}
	}
	return dwsavatar.SendMessageRequest{
		ConversationID:       convID,
		TargetOpenDingTalkID: senderOpenID,
		TargetUserID:         senderUserID,
		IsGroup:              isGroup,
		Content:              content,
		IdempotencyKey:       idemKey,
		AtOpenDingTalkIDs:    atOpenIDs,
	}
}

func evaluateDWSSelfChatGuard(acct DWSAccountDTO, ev dwsavatar.InboundEvent) (isSelfSender bool, isSelfChatAllowed bool) {
	isSelfSender = (acct.OpenDingTalkID != "" && ev.SenderOpenDingTalkID == acct.OpenDingTalkID) ||
		(acct.DingTalkUserID != "" && ev.SenderUserID == acct.DingTalkUserID)
	isSelfChatAllowed = isSelfSender && acct.AllowSelfChatTest && ev.TriggerSource == dwsavatar.TriggerO2OAll
	return isSelfSender, isSelfChatAllowed
}

func queryDWSMessageIDWithRetry(ctx context.Context, runner dwsavatar.DWSRunner, dirs dwsavatar.UserDirs, openTaskID string, delays []time.Duration) (string, string) {
	if strings.TrimSpace(openTaskID) == "" || runner == nil {
		return "", ""
	}
	if len(delays) == 0 {
		delays = []time.Duration{300 * time.Millisecond, 600 * time.Millisecond}
	}
	var openMsgID, openConvID string
	for attempt := 0; attempt <= len(delays); attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(delays[attempt-1])
			select {
			case <-ctx.Done():
				timer.Stop()
				return openMsgID, openConvID
			case <-timer.C:
			}
		}
		if qRes, qErr := runner.QuerySendStatus(ctx, dirs, openTaskID); qErr == nil {
			if qRes.OpenMessageID != "" {
				openMsgID = qRes.OpenMessageID
			}
			if qRes.OpenConversationID != "" {
				openConvID = qRes.OpenConversationID
			}
			if openMsgID != "" {
				break
			}
		}
	}
	return openMsgID, openConvID
}

func (s *Server) sendViaDWSAndRecordReceipt(ctx context.Context, ownerID string, req dwsavatar.SendMessageRequest) (dwsavatar.SendMessageResult, error) {
	mgr := s.getDWSManager()
	_, credsEnc, _, _, _ := s.loadDWSAccount(ctx, ownerID)
	dirs, unlockDirs, err := s.lockLiveDWSDirs(ownerID, credsEnc)
	if err != nil {
		return dwsavatar.SendMessageResult{}, err
	}
	defer unlockDirs()
	res, err := mgr.Runner().SendMessage(ctx, dirs, req)
	_ = s.persistLiveDWSCredentials(ownerID)
	if err != nil {
		return res, err
	}
	if res.OpenMessageID == "" && res.OpenTaskID != "" {
		qMsgID, qConvID := queryDWSMessageIDWithRetry(ctx, mgr.Runner(), dirs, res.OpenTaskID, s.dwsQueryRetryDelays)
		if qMsgID != "" {
			res.OpenMessageID = qMsgID
		}
		if qConvID != "" {
			res.OpenConversationID = qConvID
		}
	}
	if res.OpenMessageID != "" {
		convForReceipt := firstNonEmptyStr(res.OpenConversationID, req.ConversationID)
		_, _ = s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_sent_messages (owner_user_id, open_message_id, open_task_id, idempotency_key, conversation_id)
			VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (owner_user_id, open_message_id) DO NOTHING
		`, ownerID, res.OpenMessageID, res.OpenTaskID, req.IdempotencyKey, convForReceipt)
	}
	return res, nil
}

func (s *Server) plazaDWSSendDraft(c *gin.Context) {
	draftID := strings.TrimSpace(c.Param("id"))
	var body struct {
		ActorUserID string `json:"actorUserId"`
		FinalReply  string `json:"finalReply"`
	}
	_ = c.ShouldBindJSON(&body)
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	if code, err := s.ensureDWSResourceOwner(c.Request.Context(), "draft", draftID, ownerID); err != nil {
		writeErr(c, code, err.Error())
		return
	}
	var triggerSource, convID, inboundMsgID, senderOpenID, senderUserID, suggested, routeID string
	err := s.db.Pool.QueryRow(c.Request.Context(), `
		SELECT trigger_source, conversation_id, inbound_message_id, sender_open_dingtalk_id, sender_user_id, suggested_reply, route_id
		FROM cp.dws_avatar_drafts WHERE id = $1 AND owner_user_id = $2
	`, draftID, ownerID).Scan(&triggerSource, &convID, &inboundMsgID, &senderOpenID, &senderUserID, &suggested, &routeID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	replyText := strings.TrimSpace(body.FinalReply)
	if replyText == "" {
		replyText = strings.TrimSpace(suggested)
	}
	if replyText == "" {
		writeErr(c, http.StatusBadRequest, "发送内容不能为空")
		return
	}
	idemKey := "dws-draft-" + draftID
	res, sendErr := s.sendViaDWSAndRecordReceipt(c.Request.Context(), ownerID, buildDWSSendMessageRequest(triggerSource, convID, senderOpenID, senderUserID, replyText, idemKey))
	if sendErr != nil {
		_, _ = s.db.Pool.Exec(c.Request.Context(), `
			UPDATE cp.dws_avatar_drafts
			SET status = 'failed', final_reply = $3, error_message = $4, updated_at = NOW()
			WHERE id = $1 AND owner_user_id = $2
		`, draftID, ownerID, replyText, sendErr.Error())
		s.appendDWSAudit(c.Request.Context(), ownerID, "send_error", convID, inboundMsgID, routeID, "", "failed", sendErr.Error(), nil)
		if errors.Is(sendErr, dwsavatar.ErrDWSUnavailable) {
			writeErr(c, http.StatusServiceUnavailable, sendErr.Error())
			return
		}
		writeErr(c, http.StatusBadGateway, sendErr.Error())
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_drafts
		SET status = 'sent', final_reply = $3, sent_open_task_id = $4, sent_open_message_id = $5, error_message = '', updated_at = NOW()
		WHERE id = $1 AND owner_user_id = $2
	`, draftID, ownerID, replyText, res.OpenTaskID, res.OpenMessageID)
	s.appendDWSAudit(c.Request.Context(), ownerID, "draft_sent", convID, inboundMsgID, routeID, "", "sent", "user_confirmed_draft", map[string]any{
		"openTaskId":    res.OpenTaskID,
		"openMessageId": res.OpenMessageID,
	})
	c.JSON(http.StatusOK, gin.H{
		"sent":          true,
		"id":            draftID,
		"openTaskId":    res.OpenTaskID,
		"openMessageId": res.OpenMessageID,
	})
}

func (s *Server) plazaDWSDismissDraft(c *gin.Context) {
	draftID := strings.TrimSpace(c.Param("id"))
	var body struct {
		ActorUserID string `json:"actorUserId"`
	}
	_ = c.ShouldBindJSON(&body)
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	if code, err := s.ensureDWSResourceOwner(c.Request.Context(), "draft", draftID, ownerID); err != nil {
		writeErr(c, code, err.Error())
		return
	}
	_, err := s.db.Pool.Exec(c.Request.Context(), `
		UPDATE cp.dws_avatar_drafts SET status = 'dismissed', updated_at = NOW()
		WHERE id = $1 AND owner_user_id = $2
	`, draftID, ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.appendDWSAudit(c.Request.Context(), ownerID, "draft_dismissed", "", "", "", "", "dismissed", "user_dismissed", map[string]any{"draftId": draftID})
	c.JSON(http.StatusOK, gin.H{"dismissed": true, "id": draftID})
}

func (s *Server) plazaDWSListAuditLogs(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			if n > 200 {
				n = 200
			}
			limit = n
		}
	}
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT id, owner_user_id, event_type, conversation_id, message_id, route_id,
		       target_agent_id, decision, reason, detail_json, created_at
		FROM cp.dws_avatar_audit_logs
		WHERE owner_user_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, ownerID, limit)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	out := make([]DWSAuditLogDTO, 0)
	for rows.Next() {
		var item DWSAuditLogDTO
		var detailRaw []byte
		var createdAt time.Time
		if err := rows.Scan(
			&item.ID, &item.OwnerUserID, &item.EventType, &item.ConversationID, &item.MessageID,
			&item.RouteID, &item.TargetAgentID, &item.Decision, &item.Reason, &detailRaw, &createdAt,
		); err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		item.Detail = map[string]any{}
		_ = json.Unmarshal(detailRaw, &item.Detail)
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{"logs": out})
}

func (s *Server) plazaDWSProcessInboundEvent(c *gin.Context) {
	var body struct {
		ActorUserID string                 `json:"actorUserId"`
		Event       dwsavatar.InboundEvent `json:"event"`
		RawLine     string                 `json:"rawLine"`
		NowRFC3339  string                 `json:"now"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		writeErr(c, http.StatusBadRequest, "请求体格式无效")
		return
	}
	ownerID, ok := s.resolveDWSOwnerActor(c, body.ActorUserID)
	if !ok {
		return
	}
	ev := body.Event
	if strings.TrimSpace(body.RawLine) != "" {
		parsed, err := dwsavatar.ParseRawEventLine(body.RawLine, ev.TriggerSource)
		if err != nil {
			writeErr(c, http.StatusBadRequest, err.Error())
			return
		}
		ev = parsed
	}
	now := time.Now().UTC()
	if strings.TrimSpace(body.NowRFC3339) != "" {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(body.NowRFC3339)); err == nil {
			now = t
		}
	}
	res, err := s.processDWSInboundEvent(c.Request.Context(), ownerID, ev, now)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, res)
}

// processDWSInboundEvent executes the 4-layer anti-loop & guardrail pipeline for one inbound DingTalk event.
func (s *Server) processDWSInboundEvent(ctx context.Context, ownerID string, ev dwsavatar.InboundEvent, now time.Time) (DWSProcessResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	acct, _, _, _, err := s.loadDWSAccount(ctx, ownerID)
	if err != nil {
		return DWSProcessResult{}, err
	}
	if acct.EmergencyStopped {
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "emergency_stopped", nil)
		return DWSProcessResult{Decision: "dropped", Reason: "emergency_stopped"}, nil
	}
	if acct.Status != "connected" {
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "account_not_connected", nil)
		return DWSProcessResult{Decision: "dropped", Reason: "account_not_connected"}, nil
	}

	// Guardrail #2a: check self-sent receipt (openMessageId from query-send-status).
	if strings.TrimSpace(ev.MessageID) != "" {
		var exists int
		if err := s.db.Pool.QueryRow(ctx, `
			SELECT 1 FROM cp.dws_sent_messages WHERE owner_user_id = $1 AND open_message_id = $2
		`, ownerID, ev.MessageID).Scan(&exists); err == nil {
			s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "self_sent_receipt", nil)
			return DWSProcessResult{Decision: "dropped", Reason: "self_sent_receipt"}, nil
		}
	}

	// Guardrail #2b: inbound event/message idempotency dedup.
	dedupKey := strings.TrimSpace(ev.EventID)
	if dedupKey == "" {
		dedupKey = strings.TrimSpace(ev.MessageID)
	}
	if dedupKey != "" {
		tag, err := s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_inbound_dedup (owner_user_id, dedup_key, event_id, message_id)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (owner_user_id, dedup_key) DO NOTHING
		`, ownerID, dedupKey, ev.EventID, ev.MessageID)
		if err != nil {
			return DWSProcessResult{}, err
		}
		if tag.RowsAffected() == 0 {
			s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "duplicate_event", nil)
			return DWSProcessResult{Decision: "dropped", Reason: "duplicate_event"}, nil
		}
	}

	// Guardrail #3a: owner manual message -> drop & mute conversation for auto_mute_minutes, reset circuit breaker.
	// When AllowSelfChatTest is enabled (Scheme B, test-only), owner-sent 1:1 (o2o_all) messages are allowed
	// to enter routing while strictly enforcing all 4 anti-loop guardrails; group (@me) owner messages still mute.
	isSelfSender, isSelfChatAllowed := evaluateDWSSelfChatGuard(acct, ev)
	if isSelfSender && !isSelfChatAllowed {
		muteMins := acct.AutoMuteMinutes
		if muteMins <= 0 {
			muteMins = defaultDWSAutoMuteMinutes
		}
		mutedUntil := now.Add(time.Duration(muteMins) * time.Minute)
		_, _ = s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_conversation_guards
				(owner_user_id, conversation_id, muted_until, consecutive_auto_replies, circuit_broken, last_owner_manual_at, updated_at)
			VALUES ($1,$2,$3,0,FALSE,$4,NOW())
			ON CONFLICT (owner_user_id, conversation_id)
			DO UPDATE SET muted_until = EXCLUDED.muted_until,
			              consecutive_auto_replies = 0,
			              circuit_broken = FALSE,
			              last_owner_manual_at = EXCLUDED.last_owner_manual_at,
			              updated_at = NOW()
		`, ownerID, ev.ConversationID, mutedUntil, now)
		s.appendDWSAudit(ctx, ownerID, "owner_mute", ev.ConversationID, ev.MessageID, "", "", "muted", "owner_manual_message", map[string]any{
			"muteMinutes": muteMins,
			"mutedUntil":  mutedUntil.UTC().Format(time.RFC3339),
		})
		return DWSProcessResult{Decision: "muted", Reason: "owner_manual_message"}, nil
	}
	if isSelfChatAllowed && strings.TrimSpace(ev.MessageAiSendFlag) != "" {
		// Hard anti-loop guardrail for self-chat test mode: any AI-tagged message must be dropped unconditionally.
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "self_chat_ai_flag_drop", map[string]any{
			"aiSendFlag": ev.MessageAiSendFlag,
		})
		return DWSProcessResult{Decision: "dropped", Reason: "self_chat_ai_flag_drop"}, nil
	}

	// Guardrail #3b: check active owner-manual mute window on this conversation.
	var mutedUntil *time.Time
	var consecutive int
	var circuitBroken bool
	_ = s.db.Pool.QueryRow(ctx, `
		SELECT muted_until, consecutive_auto_replies, circuit_broken
		FROM cp.dws_conversation_guards
		WHERE owner_user_id = $1 AND conversation_id = $2
	`, ownerID, ev.ConversationID).Scan(&mutedUntil, &consecutive, &circuitBroken)
	if !isSelfChatAllowed && mutedUntil != nil && now.Before(*mutedUntil) {
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "owner_muted_window", map[string]any{
			"mutedUntil": mutedUntil.UTC().Format(time.RFC3339),
		})
		return DWSProcessResult{Decision: "dropped", Reason: "owner_muted_window"}, nil
	}

	// Route matching (priority ASC).
	routes, err := s.listDWSRoutesForOwner(ctx, ownerID)
	if err != nil {
		return DWSProcessResult{}, err
	}
	var matched *DWSEventRouteDTO
	for i := range routes {
		r := &routes[i]
		if !r.Enabled {
			continue
		}
		if !matchDWSRoute(r, ev, now) {
			continue
		}
		matched = r
		break
	}
	if matched == nil {
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, "", "", "dropped", "no_route_matched", nil)
		return DWSProcessResult{Decision: "dropped", Reason: "no_route_matched"}, nil
	}

	// Guardrail #1: messageAiSendFlag dual-AI loop protection.
	effectiveAction := matched.ActionMode
	aiDowngraded := false
	if strings.TrimSpace(ev.MessageAiSendFlag) != "" {
		if matched.AIFlagPolicy == dwsavatar.AIFlagPolicyIgnore {
			s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "dropped", "ai_flag_ignored", map[string]any{
				"aiSendFlag": ev.MessageAiSendFlag,
			})
			return DWSProcessResult{Decision: "dropped", Reason: "ai_flag_ignored", RouteID: matched.ID}, nil
		}
		if effectiveAction == dwsavatar.ActionDirectReply {
			effectiveAction = dwsavatar.ActionDraftConfirm
			aiDowngraded = true
		}
	}

	// Action: summary_only or draft_confirm
	if effectiveAction == dwsavatar.ActionSummaryOnly || effectiveAction == dwsavatar.ActionDraftConfirm {
		kind := "draft"
		auditType := "draft_created"
		reason := "route_draft_confirm"
		if effectiveAction == dwsavatar.ActionSummaryOnly {
			kind = "summary"
			auditType = "summary_created"
			reason = "route_summary_only"
		} else if aiDowngraded {
			reason = "ai_flag_downgraded_to_draft"
		}
		suggested, genErr := s.generateDWSBotReply(ctx, ownerID, effectiveAction, *matched, ev)
		var errCategory, errSummary string
		if genErr != nil {
			errCategory, errSummary = classifyDWSBotReplyError(genErr)
			if kind == "summary" {
				suggested = fmt.Sprintf("（%s，请查看原消息人工处理）", errSummary)
			} else {
				suggested = fmt.Sprintf("（%s，请本人补充后发送）", errSummary)
			}
		} else if matched.ReplyPrefix != "" && kind == "draft" {
			suggested = matched.ReplyPrefix + " " + suggested
		}
		draftID := uuid.NewString()
		_, err := s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_avatar_drafts
				(id, owner_user_id, route_id, kind, status, trigger_source, conversation_id,
				 inbound_message_id, sender_open_dingtalk_id, sender_user_id, sender_name, inbound_content,
				 ai_send_flag, suggested_reply)
			VALUES ($1,$2,$3,$4,'pending',$5,$6,$7,$8,$9,$10,$11,$12,$13)
		`, draftID, ownerID, matched.ID, kind, ev.TriggerSource, ev.ConversationID,
			ev.MessageID, ev.SenderOpenDingTalkID, ev.SenderUserID, ev.SenderName, ev.Content,
			ev.MessageAiSendFlag, suggested)
		if err != nil {
			return DWSProcessResult{}, err
		}
		if genErr != nil {
			s.appendDWSAudit(ctx, ownerID, "bot_reply_failed", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, kind, "bot_reply_failed", map[string]any{
				"draftId":       draftID,
				"actionMode":    effectiveAction,
				"errorCategory": errCategory,
				"errorSummary":  errSummary,
			})
			return DWSProcessResult{Decision: kind, Reason: "bot_reply_failed", RouteID: matched.ID, DraftID: draftID}, nil
		}
		s.appendDWSAudit(ctx, ownerID, auditType, ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, kind, reason, map[string]any{
			"draftId":    draftID,
			"aiSendFlag": ev.MessageAiSendFlag,
		})
		return DWSProcessResult{Decision: kind, Reason: reason, RouteID: matched.ID, DraftID: draftID}, nil
	}

	// Guardrail #4: consecutive auto-reply circuit breaker (default max 3 turns).
	maxReplies := acct.MaxConsecutiveReplies
	if maxReplies <= 0 {
		maxReplies = defaultDWSMaxConsecutiveReplies
	}
	if circuitBroken {
		s.appendDWSAudit(ctx, ownerID, "inbound_drop", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "dropped", "circuit_broken_skip", nil)
		return DWSProcessResult{Decision: "dropped", Reason: "circuit_broken_skip", RouteID: matched.ID}, nil
	}
	if consecutive >= maxReplies {
		_, _ = s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_conversation_guards (owner_user_id, conversation_id, consecutive_auto_replies, circuit_broken, last_auto_reply_at, updated_at)
			VALUES ($1,$2,$3,TRUE,$4,NOW())
			ON CONFLICT (owner_user_id, conversation_id)
			DO UPDATE SET circuit_broken = TRUE, updated_at = NOW()
		`, ownerID, ev.ConversationID, consecutive, now)
		handoffText := strings.TrimSpace(acct.FallbackHandoffText)
		if handoffText == "" {
			handoffText = defaultDWSFallbackHandoffText
		}
		idemKey := fmt.Sprintf("dws-handoff-%s-%s", ev.ConversationID, ev.MessageID)
		sendRes, _ := s.sendViaDWSAndRecordReceipt(ctx, ownerID, buildDWSSendMessageRequest(ev.TriggerSource, ev.ConversationID, ev.SenderOpenDingTalkID, ev.SenderUserID, handoffText, idemKey))
		s.appendDWSAudit(ctx, ownerID, "circuit_break", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "circuit_broken", "max_consecutive_replies_reached", map[string]any{
			"consecutive":   consecutive,
			"maxReplies":    maxReplies,
			"handoffText":   handoffText,
			"openTaskId":    sendRes.OpenTaskID,
			"openMessageId": sendRes.OpenMessageID,
		})
		return DWSProcessResult{
			Decision:      "circuit_broken",
			Reason:        "max_consecutive_replies_reached",
			RouteID:       matched.ID,
			OpenTaskID:    sendRes.OpenTaskID,
			OpenMessageID: sendRes.OpenMessageID,
		}, nil
	}

	// Execute direct_reply with --ai-tag=true and record openMessageId receipt.
	// Scheme A fallback: on Bot error/timeout, NEVER send echo/error externally;
	// write sanitized bot_reply_failed audit and create a pending draft for the owner.
	reply, genErr := s.generateDWSBotReply(ctx, ownerID, dwsavatar.ActionDirectReply, *matched, ev)
	if genErr != nil {
		errCategory, errSummary := classifyDWSBotReplyError(genErr)
		draftID := uuid.NewString()
		fallbackNote := fmt.Sprintf("（自动直回降级：%s，请本人确认并手工回复）", errSummary)
		_, err := s.db.Pool.Exec(ctx, `
			INSERT INTO cp.dws_avatar_drafts
				(id, owner_user_id, route_id, kind, status, trigger_source, conversation_id,
				 inbound_message_id, sender_open_dingtalk_id, sender_user_id, sender_name, inbound_content,
				 ai_send_flag, suggested_reply)
			VALUES ($1,$2,$3,'draft','pending',$4,$5,$6,$7,$8,$9,$10,$11,$12)
		`, draftID, ownerID, matched.ID, ev.TriggerSource, ev.ConversationID,
			ev.MessageID, ev.SenderOpenDingTalkID, ev.SenderUserID, ev.SenderName, ev.Content,
			ev.MessageAiSendFlag, fallbackNote)
		if err != nil {
			return DWSProcessResult{}, err
		}
		s.appendDWSAudit(ctx, ownerID, "bot_reply_failed", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "draft_fallback", "bot_reply_failed", map[string]any{
			"draftId":       draftID,
			"actionMode":    dwsavatar.ActionDirectReply,
			"errorCategory": errCategory,
			"errorSummary":  errSummary,
		})
		return DWSProcessResult{Decision: "draft", Reason: "bot_reply_failed", RouteID: matched.ID, DraftID: draftID}, nil
	}
	if matched.ReplyPrefix != "" {
		reply = matched.ReplyPrefix + " " + reply
	}
	idemKey := fmt.Sprintf("dws-reply-%s-%s", ev.ConversationID, ev.MessageID)
	sendRes, sendErr := s.sendViaDWSAndRecordReceipt(ctx, ownerID, buildDWSSendMessageRequest(ev.TriggerSource, ev.ConversationID, ev.SenderOpenDingTalkID, ev.SenderUserID, reply, idemKey))
	if sendErr != nil {
		s.appendDWSAudit(ctx, ownerID, "send_error", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "failed", sendErr.Error(), nil)
		return DWSProcessResult{Decision: "failed", Reason: sendErr.Error(), RouteID: matched.ID}, nil
	}
	_, _ = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.dws_conversation_guards
			(owner_user_id, conversation_id, consecutive_auto_replies, circuit_broken, last_auto_reply_at, updated_at)
		VALUES ($1,$2,1,FALSE,$3,NOW())
		ON CONFLICT (owner_user_id, conversation_id)
		DO UPDATE SET consecutive_auto_replies = cp.dws_conversation_guards.consecutive_auto_replies + 1,
		              last_auto_reply_at = EXCLUDED.last_auto_reply_at,
		              updated_at = NOW()
	`, ownerID, ev.ConversationID, now)
	s.appendDWSAudit(ctx, ownerID, "direct_reply", ev.ConversationID, ev.MessageID, matched.ID, matched.TargetAgentID, "replied", "route_direct_reply", map[string]any{
		"openTaskId":    sendRes.OpenTaskID,
		"openMessageId": sendRes.OpenMessageID,
		"replyPreview":  truncateRunes(reply, 120, "…"),
	})
	return DWSProcessResult{
		Decision:      "replied",
		Reason:        "route_direct_reply",
		RouteID:       matched.ID,
		OpenTaskID:    sendRes.OpenTaskID,
		OpenMessageID: sendRes.OpenMessageID,
	}, nil
}

func (s *Server) generateDWSBotReply(ctx context.Context, ownerID, actionMode string, route DWSEventRouteDTO, ev dwsavatar.InboundEvent) (string, error) {
	if s.dwsBotReplyFn != nil {
		text, err := s.dwsBotReplyFn(ctx, ownerID, route, ev)
		if err != nil {
			return "", err
		}
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return "", errors.New("bot_empty_reply: test reply hook returned empty text")
		}
		return trimmed, nil
	}
	return s.invokeDWSBotReplyRuntime(ctx, ownerID, actionMode, route, ev)
}

func matchDWSRoute(r *DWSEventRouteDTO, ev dwsavatar.InboundEvent, now time.Time) bool {
	if r.TriggerSource != dwsavatar.TriggerBoth && r.TriggerSource != ev.TriggerSource {
		return false
	}
	senderTokens := []string{ev.SenderOpenDingTalkID, ev.SenderUserID, ev.SenderName}
	// Blocklist takes priority.
	if len(r.ContactBlocklist) > 0 && matchesAnyToken(r.ContactBlocklist, senderTokens) {
		return false
	}
	if len(r.ContactAllowlist) > 0 && !matchesAnyToken(r.ContactAllowlist, senderTokens) {
		return false
	}
	if len(r.GroupAllowlist) > 0 && ev.TriggerSource == dwsavatar.TriggerAtMe {
		if !matchesAnyToken(r.GroupAllowlist, []string{ev.ConversationID}) {
			return false
		}
	}
	return dwsavatar.EvaluateSchedule(r.ScheduleMode, r.ScheduleConfig, now)
}

func matchesAnyToken(list []string, candidates []string) bool {
	for _, item := range list {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		for _, c := range candidates {
			if strings.EqualFold(trimmed, strings.TrimSpace(c)) {
				return true
			}
		}
	}
	return false
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
