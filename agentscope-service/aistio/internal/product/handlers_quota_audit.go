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
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TokenQuotaRule mirrors one row in cp.token_quota_rules.
type TokenQuotaRule struct {
	ID          string    `json:"id"`
	ScopeType   string    `json:"scopeType"`
	ScopeID     string    `json:"scopeId"`
	Period      string    `json:"period"`
	LimitTokens int64     `json:"limitTokens"`
	WarnPercent int       `json:"warnPercent"`
	Action      string    `json:"action"`
	Enabled     bool      `json:"enabled"`
	Note        string    `json:"note"`
	CreatedBy   string    `json:"createdBy"`
	UpdatedBy   string    `json:"updatedBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// QuotaRuleMatch describes one rule evaluated against current period usage.
type QuotaRuleMatch struct {
	RuleID       string  `json:"ruleId"`
	ScopeType    string  `json:"scopeType"`
	ScopeID      string  `json:"scopeId"`
	Period       string  `json:"period"`
	PeriodKey    string  `json:"periodKey"`
	LimitTokens  int64   `json:"limitTokens"`
	UsedTokens   int64   `json:"usedTokens"`
	UsagePercent float64 `json:"usagePercent"`
	WarnPercent  int     `json:"warnPercent"`
	Action       string  `json:"action"`
	WarnReached  bool    `json:"warnReached"`
	Exceeded     bool    `json:"exceeded"`
	Note         string  `json:"note,omitempty"`
}

// QuotaEvaluationResult is the structured output of EvaluateTokenQuota.
type QuotaEvaluationResult struct {
	Allowed      bool             `json:"allowed"`
	Blocked      bool             `json:"blocked"`
	Warning      bool             `json:"warning"`
	Message      string           `json:"message,omitempty"`
	BlockingRule *QuotaRuleMatch  `json:"blockingRule,omitempty"`
	MatchedRules []QuotaRuleMatch `json:"matchedRules"`
}

// QuotaExceededError is returned by runtime turn hooks when a block-mode quota
// rule has been exceeded. Callers (e.g. internal/httpapi) inspect it via errors.As.
type QuotaExceededError struct {
	Message string
	Result  QuotaEvaluationResult
}

func (e *QuotaExceededError) Error() string {
	if e == nil {
		return "token quota exceeded"
	}
	if strings.TrimSpace(e.Message) != "" {
		return e.Message
	}
	return "token quota exceeded"
}

func (s *Server) registerQuotaAuditRoutes(p *gin.RouterGroup) {
	p.GET("/quota/rules", s.plazaListQuotaRules)
	p.POST("/quota/rules", s.plazaCreateQuotaRule)
	p.PUT("/quota/rules/:id", s.plazaUpdateQuotaRule)
	p.DELETE("/quota/rules/:id", s.plazaDeleteQuotaRule)
	p.GET("/quota/status", s.plazaGetQuotaStatus)
	p.GET("/quota/check", s.plazaCheckQuota)
	p.GET("/audit/logs", s.plazaListAuditLogs)
}

func formatTokenCount(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		if len(s) > rem {
			b.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func quotaPeriodLabel(period string) string {
	if period == "daily" {
		return "日度"
	}
	return "月度"
}

func quotaScopeLabel(scopeType string) string {
	switch scopeType {
	case "global":
		return "全局"
	case "department":
		return "部门"
	case "user":
		return "员工"
	case "agent":
		return "Bot"
	default:
		return scopeType
	}
}

func quotaPeriodBounds(period string, now time.Time, loc *time.Location) (int64, int64, string) {
	if loc == nil {
		loc = loadShanghaiLocation()
	}
	t := now.In(loc)
	if period == "daily" {
		start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
		end := start.AddDate(0, 0, 1)
		return start.UnixMilli(), end.UnixMilli(), start.Format("2006-01-02")
	}
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 1, 0)
	return start.UnixMilli(), end.UnixMilli(), start.Format("2006-01")
}

type periodQuotaUsage struct {
	globalTotal int64
	byUser      map[string]int64
	byDept      map[string]int64
	byAgent     map[string]int64
}

func emptyPeriodQuotaUsage() *periodQuotaUsage {
	return &periodQuotaUsage{
		byUser:  map[string]int64{},
		byDept:  map[string]int64{},
		byAgent: map[string]int64{},
	}
}

// computeQuotaUsageForPeriod aggregates total_tokens from dp.builder_session_event
// using the exact same attribution rules as handlers_token_usage.go.
func (s *Server) computeQuotaUsageForPeriod(ctx context.Context, startMs, endMs int64) (*periodQuotaUsage, error) {
	out := emptyPeriodQuotaUsage()
	if s == nil || s.db == nil || s.db.Pool == nil {
		return out, nil
	}
	if !s.pgTableExists(ctx, "dp.builder_session_event") {
		return out, nil
	}

	type rawEv struct {
		sessionID string
		tokens    int64
	}
	var events []rawEv
	sessionSet := map[string]bool{}

	rows, err := s.db.Pool.Query(ctx,
		`SELECT session_id, COALESCE(payload_json, '')
		   FROM dp.builder_session_event
		  WHERE event_type = 'span.model_request_end'
		    AND created_at >= $1 AND created_at < $2`,
		startMs, endMs,
	)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var sid, payload string
		if err := rows.Scan(&sid, &payload); err != nil {
			rows.Close()
			return out, err
		}
		u := extractEventUsage(payload)
		if u.total <= 0 {
			continue
		}
		events = append(events, rawEv{sessionID: sid, tokens: u.total})
		if sid != "" {
			sessionSet[sid] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(events) == 0 {
		return out, nil
	}

	sessionIDs := make([]string, 0, len(sessionSet))
	for sid := range sessionSet {
		sessionIDs = append(sessionIDs, sid)
	}

	type cpSessionMeta struct {
		ownerID     string
		agentID     string
		externalKey string
	}
	cpSessions := map[string]cpSessionMeta{}
	if s.pgTableExists(ctx, "cp.sessions") {
		if sRows, err := s.db.Pool.Query(ctx,
			`SELECT session_id, COALESCE(owner_id, ''), COALESCE(agent_id, ''), COALESCE(external_key, '')
			   FROM cp.sessions
			  WHERE session_id = ANY($1)`, sessionIDs); err == nil {
			for sRows.Next() {
				var sid, oid, aid, ek string
				if sRows.Scan(&sid, &oid, &aid, &ek) == nil {
					cpSessions[sid] = cpSessionMeta{ownerID: oid, agentID: aid, externalKey: ek}
				}
			}
			sRows.Close()
		}
	}

	type chatConvMeta struct {
		creatorRef string
		agentID    string
	}
	chatConvs := map[string]chatConvMeta{}
	if s.pgTableExists(ctx, "rt.chat_conversations") {
		if cRows, err := s.db.Pool.Query(ctx,
			`SELECT runtime_session_id, COALESCE(creator_ref, ''), COALESCE(agent_id::text, '')
			   FROM rt.chat_conversations
			  WHERE runtime_session_id = ANY($1)`, sessionIDs); err == nil {
			for cRows.Next() {
				var sid, cr, aid string
				if cRows.Scan(&sid, &cr, &aid) == nil {
					chatConvs[sid] = chatConvMeta{creatorRef: cr, agentID: aid}
				}
			}
			cRows.Close()
		}
	}

	type taskMeta struct {
		humanRef string
		agentID  string
	}
	taskBySession := map[string]taskMeta{}
	if s.pgTableExists(ctx, "rt.agent_tasks") {
		if tRows, err := s.db.Pool.Query(ctx,
			`SELECT session_id, COALESCE(accountable_human_ref, ''), COALESCE(agent_id, '')
			   FROM rt.agent_tasks
			  WHERE session_id = ANY($1)`, sessionIDs); err == nil {
			for tRows.Next() {
				var sid, hr, aid string
				if tRows.Scan(&sid, &hr, &aid) == nil && sid != "" {
					taskBySession[sid] = taskMeta{humanRef: hr, agentID: aid}
				}
			}
			tRows.Close()
		}
		if s.pgTableExists(ctx, "rt.sessions") {
			if tsRows, err := s.db.Pool.Query(ctx,
				`SELECT s.session_id, COALESCE(t.accountable_human_ref, ''), COALESCE(NULLIF(t.agent_id, ''), s.agent_id::text, '')
				   FROM rt.sessions s
				   JOIN rt.agent_tasks t ON t.id = s.agent_task_id
				  WHERE s.session_id = ANY($1)`, sessionIDs); err == nil {
				for tsRows.Next() {
					var sid, hr, aid string
					if tsRows.Scan(&sid, &hr, &aid) == nil && sid != "" {
						if _, exists := taskBySession[sid]; !exists {
							taskBySession[sid] = taskMeta{humanRef: hr, agentID: aid}
						}
					}
				}
				tsRows.Close()
			}
		}
	}

	userDept := map[string]string{}
	staffIDToUser := map[string]string{}
	if s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
		if pRows, err := s.db.Pool.Query(ctx,
			`SELECT user_id, COALESCE(department, ''), COALESCE(dingtalk_staff_id, '')
			   FROM cp.enterprise_user_profiles`); err == nil {
			for pRows.Next() {
				var uid, dept, staffID string
				if pRows.Scan(&uid, &dept, &staffID) == nil && uid != "" {
					if d := strings.TrimSpace(dept); d != "" {
						userDept[uid] = d
					}
					if sid := strings.TrimSpace(staffID); sid != "" {
						staffIDToUser[sid] = uid
					}
				}
			}
			pRows.Close()
		}
	}

	channelSenderToUser := map[string]string{}
	if s.pgTableExists(ctx, "cp.channel_identities") {
		if ciRows, err := s.db.Pool.Query(ctx, `SELECT channel_id, sender_id, user_id FROM cp.channel_identities`); err == nil {
			for ciRows.Next() {
				var chID, senderID, uid string
				if ciRows.Scan(&chID, &senderID, &uid) == nil && chID != "" && senderID != "" && uid != "" {
					channelSenderToUser[chID+"|"+senderID] = uid
				}
			}
			ciRows.Close()
		}
	}

	type resolvedKey struct {
		userID  string
		agentID string
	}
	resolveSession := func(sid string) resolvedKey {
		cpMeta, hasCP := cpSessions[sid]
		convMeta, hasConv := chatConvs[sid]
		tMeta, hasTask := taskBySession[sid]

		agentID := ""
		if hasCP && cpMeta.agentID != "" {
			agentID = cpMeta.agentID
		} else if hasConv && convMeta.agentID != "" {
			agentID = convMeta.agentID
		} else if hasTask && tMeta.agentID != "" {
			agentID = tMeta.agentID
		}

		if hasCP && strings.HasPrefix(cpMeta.externalKey, "verified-channel:") {
			parts := strings.Split(cpMeta.externalKey, ":")
			uid := cpMeta.ownerID
			if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
				uid = strings.TrimSpace(parts[2])
			}
			return resolvedKey{userID: uid, agentID: agentID}
		}
		if hasCP && strings.HasPrefix(cpMeta.externalKey, "unbound-channel:") {
			parts := strings.Split(cpMeta.externalKey, ":")
			channelID, staffID := "", ""
			if len(parts) >= 2 {
				channelID = strings.TrimSpace(parts[1])
			}
			if len(parts) >= 3 {
				staffID = strings.TrimSpace(parts[2])
			}
			if staffID != "" {
				if mappedUID, ok := staffIDToUser[staffID]; ok && mappedUID != "" {
					return resolvedKey{userID: mappedUID, agentID: agentID}
				}
				if channelID != "" {
					if mappedUID, ok := channelSenderToUser[channelID+"|"+staffID]; ok && mappedUID != "" {
						return resolvedKey{userID: mappedUID, agentID: agentID}
					}
				}
				return resolvedKey{userID: "unbound-dingtalk:" + staffID, agentID: agentID}
			}
			return resolvedKey{userID: cpMeta.ownerID, agentID: agentID}
		}
		if hasTask {
			uid := strings.TrimSpace(tMeta.humanRef)
			if uid == "" && hasCP {
				uid = cpMeta.ownerID
			}
			return resolvedKey{userID: uid, agentID: agentID}
		}
		if hasConv {
			uid := strings.TrimSpace(convMeta.creatorRef)
			if uid == "" && hasCP {
				uid = cpMeta.ownerID
			}
			return resolvedKey{userID: uid, agentID: agentID}
		}
		if hasCP {
			return resolvedKey{userID: cpMeta.ownerID, agentID: agentID}
		}
		return resolvedKey{agentID: agentID}
	}

	resolvedCache := map[string]resolvedKey{}
	for sid := range sessionSet {
		resolvedCache[sid] = resolveSession(sid)
	}

	for _, ev := range events {
		out.globalTotal += ev.tokens
		rk := resolvedCache[ev.sessionID]
		if rk.userID != "" {
			out.byUser[rk.userID] += ev.tokens
			if dept, ok := userDept[rk.userID]; ok && dept != "" {
				out.byDept[dept] += ev.tokens
			}
		}
		if rk.agentID != "" {
			out.byAgent[rk.agentID] += ev.tokens
		}
	}
	return out, nil
}

func (s *Server) lookupUserDepartment(ctx context.Context, userID string) string {
	uid := strings.TrimSpace(userID)
	if uid == "" || strings.HasPrefix(uid, "unbound-dingtalk:") || s == nil || s.db == nil || s.db.Pool == nil {
		return ""
	}
	if !s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
		return ""
	}
	var dept string
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT COALESCE(department, '') FROM cp.enterprise_user_profiles WHERE user_id = $1`, uid,
	).Scan(&dept); err == nil {
		return strings.TrimSpace(dept)
	}
	return ""
}

// ResolveDingTalkUserForQuota resolves a DingTalk senderID to a platform user_id
// if linked via enterprise_user_profiles.dingtalk_staff_id or channel_identities.
func (s *Server) ResolveDingTalkUserForQuota(ctx context.Context, channelID, senderID string) string {
	sid := strings.TrimSpace(senderID)
	if sid == "" || s == nil || s.db == nil || s.db.Pool == nil {
		return ""
	}
	if s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
		var uid string
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT user_id FROM cp.enterprise_user_profiles WHERE dingtalk_staff_id = $1 LIMIT 1`, sid,
		).Scan(&uid); err == nil && strings.TrimSpace(uid) != "" {
			return strings.TrimSpace(uid)
		}
	}
	if strings.TrimSpace(channelID) != "" && s.pgTableExists(ctx, "cp.channel_identities") {
		var uid string
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT user_id FROM cp.channel_identities WHERE channel_id = $1 AND sender_id = $2 LIMIT 1`,
			strings.TrimSpace(channelID), sid,
		).Scan(&uid); err == nil && strings.TrimSpace(uid) != "" {
			return strings.TrimSpace(uid)
		}
	}
	return "unbound-dingtalk:" + sid
}

// LookupSessionQuotaContext resolves (userID, agentID) for a runtime session ID
// using cp.sessions, rt.chat_conversations, and rt.agent_tasks.
func (s *Server) LookupSessionQuotaContext(ctx context.Context, sessionID, fallbackUserID, fallbackAgentID string) (string, string) {
	uid := strings.TrimSpace(fallbackUserID)
	aid := strings.TrimSpace(fallbackAgentID)
	sid := strings.TrimSpace(sessionID)
	if sid == "" || s == nil || s.db == nil || s.db.Pool == nil {
		return uid, aid
	}
	if s.pgTableExists(ctx, "rt.agent_tasks") {
		var hr, taid string
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT COALESCE(accountable_human_ref, ''), COALESCE(agent_id, '')
			   FROM rt.agent_tasks WHERE session_id = $1 LIMIT 1`, sid,
		).Scan(&hr, &taid); err == nil {
			if strings.TrimSpace(hr) != "" {
				uid = strings.TrimSpace(hr)
			}
			if aid == "" && strings.TrimSpace(taid) != "" {
				aid = strings.TrimSpace(taid)
			}
		}
	}
	if s.pgTableExists(ctx, "rt.chat_conversations") {
		var cr, caid string
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT COALESCE(creator_ref, ''), COALESCE(agent_id::text, '')
			   FROM rt.chat_conversations WHERE runtime_session_id = $1 LIMIT 1`, sid,
		).Scan(&cr, &caid); err == nil {
			if uid == "" && strings.TrimSpace(cr) != "" {
				uid = strings.TrimSpace(cr)
			}
			if aid == "" && strings.TrimSpace(caid) != "" {
				aid = strings.TrimSpace(caid)
			}
		}
	}
	if s.pgTableExists(ctx, "cp.sessions") {
		var oid, said, ek string
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT COALESCE(owner_id, ''), COALESCE(agent_id, ''), COALESCE(external_key, '')
			   FROM cp.sessions WHERE session_id = $1 LIMIT 1`, sid,
		).Scan(&oid, &said, &ek); err == nil {
			if aid == "" && strings.TrimSpace(said) != "" {
				aid = strings.TrimSpace(said)
			}
			if strings.HasPrefix(ek, "verified-channel:") {
				parts := strings.Split(ek, ":")
				if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
					uid = strings.TrimSpace(parts[2])
				}
			} else if strings.HasPrefix(ek, "unbound-channel:") {
				parts := strings.Split(ek, ":")
				if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
					uid = s.ResolveDingTalkUserForQuota(ctx, parts[1], parts[2])
				}
			} else if uid == "" && strings.TrimSpace(oid) != "" {
				uid = strings.TrimSpace(oid)
			}
		}
	}
	return uid, aid
}

func (s *Server) listQuotaRulesFromDB(ctx context.Context, onlyEnabled bool) ([]TokenQuotaRule, error) {
	if s == nil || s.db == nil || s.db.Pool == nil || !s.pgTableExists(ctx, "cp.token_quota_rules") {
		return []TokenQuotaRule{}, nil
	}
	q := `SELECT id, scope_type, scope_id, period, limit_tokens, warn_percent, action, enabled, note,
	             created_by, updated_by, created_at, updated_at
	        FROM cp.token_quota_rules`
	if onlyEnabled {
		q += ` WHERE enabled = TRUE`
	}
	q += ` ORDER BY scope_type ASC, period ASC, scope_id ASC, created_at DESC`
	rows, err := s.db.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TokenQuotaRule{}
	for rows.Next() {
		var r TokenQuotaRule
		if err := rows.Scan(
			&r.ID, &r.ScopeType, &r.ScopeID, &r.Period, &r.LimitTokens,
			&r.WarnPercent, &r.Action, &r.Enabled, &r.Note,
			&r.CreatedBy, &r.UpdatedBy, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func usageForRule(rule TokenQuotaRule, usage *periodQuotaUsage) int64 {
	if usage == nil {
		return 0
	}
	switch rule.ScopeType {
	case "global":
		return usage.globalTotal
	case "department":
		return usage.byDept[rule.ScopeID]
	case "user":
		return usage.byUser[rule.ScopeID]
	case "agent":
		return usage.byAgent[rule.ScopeID]
	default:
		return 0
	}
}

func buildQuotaRuleMatch(rule TokenQuotaRule, periodKey string, used int64) QuotaRuleMatch {
	pct := 0.0
	if rule.LimitTokens > 0 {
		pct = math.Round((float64(used)*100.0/float64(rule.LimitTokens))*10) / 10
	}
	warnReached := rule.LimitTokens > 0 && used*100 >= rule.LimitTokens*int64(rule.WarnPercent)
	exceeded := rule.LimitTokens > 0 && used >= rule.LimitTokens
	return QuotaRuleMatch{
		RuleID:       rule.ID,
		ScopeType:    rule.ScopeType,
		ScopeID:      rule.ScopeID,
		Period:       rule.Period,
		PeriodKey:    periodKey,
		LimitTokens:  rule.LimitTokens,
		UsedTokens:   used,
		UsagePercent: pct,
		WarnPercent:  rule.WarnPercent,
		Action:       rule.Action,
		WarnReached:  warnReached,
		Exceeded:     exceeded,
		Note:         rule.Note,
	}
}

// EvaluateTokenQuota evaluates all enabled quota rules matching (global, user's dept, userID, agentID).
// When channelSource is non-empty (runtime invocation), it also writes deduped warn/block audit events.
func (s *Server) EvaluateTokenQuota(ctx context.Context, userID, agentID, channelSource string) (QuotaEvaluationResult, error) {
	return s.evaluateTokenQuotaInternal(ctx, userID, agentID, channelSource, true)
}

func (s *Server) evaluateTokenQuotaInternal(ctx context.Context, userID, agentID, channelSource string, writeAudit bool) (QuotaEvaluationResult, error) {
	res := QuotaEvaluationResult{
		Allowed:      true,
		MatchedRules: []QuotaRuleMatch{},
	}
	if s == nil || s.db == nil || s.db.Pool == nil {
		return res, nil
	}
	rules, err := s.listQuotaRulesFromDB(ctx, true)
	if err != nil {
		return res, err
	}
	if len(rules) == 0 {
		return res, nil
	}

	uid := strings.TrimSpace(userID)
	aid := strings.TrimSpace(agentID)
	dept := s.lookupUserDepartment(ctx, uid)

	var matching []TokenQuotaRule
	needDaily, needMonthly := false, false
	for _, r := range rules {
		hit := false
		switch r.ScopeType {
		case "global":
			hit = true
		case "department":
			hit = dept != "" && r.ScopeID == dept
		case "user":
			hit = uid != "" && r.ScopeID == uid
		case "agent":
			hit = aid != "" && r.ScopeID == aid
		}
		if hit {
			matching = append(matching, r)
			if r.Period == "daily" {
				needDaily = true
			} else {
				needMonthly = true
			}
		}
	}
	if len(matching) == 0 {
		return res, nil
	}

	loc := loadShanghaiLocation()
	now := time.Now()
	var dailyUsage, monthlyUsage *periodQuotaUsage
	var dailyKey, monthlyKey string
	if needDaily {
		startMs, endMs, pk := quotaPeriodBounds("daily", now, loc)
		dailyKey = pk
		dailyUsage, err = s.computeQuotaUsageForPeriod(ctx, startMs, endMs)
		if err != nil {
			return res, err
		}
	}
	if needMonthly {
		startMs, endMs, pk := quotaPeriodBounds("monthly", now, loc)
		monthlyKey = pk
		monthlyUsage, err = s.computeQuotaUsageForPeriod(ctx, startMs, endMs)
		if err != nil {
			return res, err
		}
	}

	var firstBlock *QuotaRuleMatch
	var firstWarn *QuotaRuleMatch
	for _, r := range matching {
		var u *periodQuotaUsage
		var pk string
		if r.Period == "daily" {
			u = dailyUsage
			pk = dailyKey
		} else {
			u = monthlyUsage
			pk = monthlyKey
		}
		used := usageForRule(r, u)
		m := buildQuotaRuleMatch(r, pk, used)
		res.MatchedRules = append(res.MatchedRules, m)
		if r.Action == "block" && m.Exceeded && firstBlock == nil {
			mc := m
			firstBlock = &mc
		} else if (m.WarnReached || m.Exceeded) && firstWarn == nil {
			mc := m
			firstWarn = &mc
		}
	}

	subjectKey := func(m QuotaRuleMatch) string {
		if m.ScopeType == "global" {
			if uid != "" {
				return "global:" + uid
			}
			return "global"
		}
		return m.ScopeType + ":" + m.ScopeID
	}

	src := strings.TrimSpace(channelSource)
	if src == "" {
		src = "api"
	}

	if firstBlock != nil {
		res.Allowed = false
		res.Blocked = true
		res.BlockingRule = firstBlock
		res.Message = fmt.Sprintf(
			"已触发%s%s配额上限（已用 %s / 上限 %s Token），当前对话已被拦截，请联系管理员调整配额",
			quotaPeriodLabel(firstBlock.Period),
			quotaScopeLabel(firstBlock.ScopeType),
			formatTokenCount(firstBlock.UsedTokens),
			formatTokenCount(firstBlock.LimitTokens),
		)
		if writeAudit {
			_ = s.RecordAdminAudit(ctx, AdminAuditEntry{
				ActorUserID: uid,
				Action:      "quota.blocked",
				TargetType:  "quota_rule",
				TargetID:    firstBlock.RuleID,
				Status:      "blocked",
				Source:      src,
				IPOrChannel: src,
				DedupKey:    fmt.Sprintf("quota:block:%s:%s:%s", firstBlock.RuleID, subjectKey(*firstBlock), firstBlock.PeriodKey),
				Summary: map[string]any{
					"ruleId":       firstBlock.RuleID,
					"scopeType":    firstBlock.ScopeType,
					"scopeId":      firstBlock.ScopeID,
					"period":       firstBlock.Period,
					"periodKey":    firstBlock.PeriodKey,
					"usedTokens":   firstBlock.UsedTokens,
					"limitTokens":  firstBlock.LimitTokens,
					"usagePercent": firstBlock.UsagePercent,
					"agentId":      aid,
					"userId":       uid,
				},
			})
		}
		return res, nil
	}

	if firstWarn != nil {
		res.Allowed = true
		res.Warning = true
		if firstWarn.Exceeded {
			res.Message = fmt.Sprintf(
				"%s%s配额已超限（已用 %s / 上限 %s Token，当前为预警放行模式）",
				quotaPeriodLabel(firstWarn.Period),
				quotaScopeLabel(firstWarn.ScopeType),
				formatTokenCount(firstWarn.UsedTokens),
				formatTokenCount(firstWarn.LimitTokens),
			)
		} else {
			res.Message = fmt.Sprintf(
				"%s%s配额已达预警阈值（已用 %s / 上限 %s Token，%.1f%%）",
				quotaPeriodLabel(firstWarn.Period),
				quotaScopeLabel(firstWarn.ScopeType),
				formatTokenCount(firstWarn.UsedTokens),
				formatTokenCount(firstWarn.LimitTokens),
				firstWarn.UsagePercent,
			)
		}
		if writeAudit {
			_ = s.RecordAdminAudit(ctx, AdminAuditEntry{
				ActorUserID: uid,
				Action:      "quota.warned",
				TargetType:  "quota_rule",
				TargetID:    firstWarn.RuleID,
				Status:      "success",
				Source:      src,
				IPOrChannel: src,
				DedupKey:    fmt.Sprintf("quota:warn:%s:%s:%s", firstWarn.RuleID, subjectKey(*firstWarn), firstWarn.PeriodKey),
				Summary: map[string]any{
					"ruleId":       firstWarn.RuleID,
					"scopeType":    firstWarn.ScopeType,
					"scopeId":      firstWarn.ScopeID,
					"period":       firstWarn.Period,
					"periodKey":    firstWarn.PeriodKey,
					"usedTokens":   firstWarn.UsedTokens,
					"limitTokens":  firstWarn.LimitTokens,
					"usagePercent": firstWarn.UsagePercent,
					"agentId":      aid,
					"userId":       uid,
				},
			})
		}
	}
	return res, nil
}

// CheckQuotaBeforeTurn is called by runtime dispatch hooks before forwarding a turn.
func (s *Server) CheckQuotaBeforeTurn(ctx context.Context, userID, agentID, channelSource string) error {
	if s == nil {
		return nil
	}
	res, err := s.EvaluateTokenQuota(ctx, userID, agentID, channelSource)
	if err != nil {
		return nil
	}
	if res.Blocked {
		return &QuotaExceededError{Message: res.Message, Result: res}
	}
	return nil
}

// --- Role helpers for quota & audit endpoints ---

func (s *Server) resolveQuotaAuditActorRole(ctx context.Context, actorUserID string) (isAdmin bool, isBotAdmin bool, roles []string, err error) {
	if strings.TrimSpace(actorUserID) == "" {
		return false, false, nil, nil
	}
	effRoles, isPlatformAdmin, err := queryEffectiveEnterpriseRoles(ctx, s.db.Pool, actorUserID)
	if err != nil {
		return false, false, nil, err
	}
	isAdmin = isPlatformAdmin
	for _, r := range effRoles {
		if r == "admin" {
			isAdmin = true
		}
		if r == "bot_admin" {
			isBotAdmin = true
		}
	}
	return isAdmin, isBotAdmin, effRoles, nil
}

func (s *Server) resolvePlazaAuditActor(c *gin.Context, bodyActor string) string {
	fallback := resolveActorUserID(c, bodyActor)
	return s.ResolveAuditActorID(c, fallback)
}

// --- Quota Rules HTTP Handlers ---

func (s *Server) plazaListQuotaRules(c *gin.Context) {
	ctx := c.Request.Context()
	actorID := s.resolvePlazaAuditActor(c, "")
	isAdmin, isBotAdmin, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin && !isBotAdmin {
		s.recordAuditFromContext(c, actorID, "quota.rule.list", "quota_rule", "", "denied", "api", map[string]any{
			"reason": "insufficient_role",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员或 Bot 管理员可查看配额规则"})
		return
	}

	rules, err := s.listQuotaRulesFromDB(ctx, false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		botInfo, err := s.loadBotOwnershipInfo(ctx, actorID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		filtered := make([]TokenQuotaRule, 0)
		for _, r := range rules {
			if r.ScopeType == "agent" && botInfo.managedSet[r.ScopeID] {
				filtered = append(filtered, r)
			}
		}
		rules = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": rules, "total": len(rules)})
}

type quotaRuleInput struct {
	ActorUserID string `json:"actorUserId"`
	ScopeType   string `json:"scopeType"`
	ScopeID     string `json:"scopeId"`
	Period      string `json:"period"`
	LimitTokens int64  `json:"limitTokens"`
	WarnPercent *int   `json:"warnPercent"`
	Action      string `json:"action"`
	Enabled     *bool  `json:"enabled"`
	Note        string `json:"note"`
}

func validateQuotaRuleFields(scopeType, scopeID, period string, limitTokens int64, warnPercent int, action string) (string, string, string, string, error) {
	st := strings.TrimSpace(scopeType)
	sid := strings.TrimSpace(scopeID)
	per := strings.TrimSpace(period)
	act := strings.TrimSpace(action)
	if act == "" {
		act = "warn"
	}
	switch st {
	case "global", "department", "user", "agent":
	default:
		return "", "", "", "", fmt.Errorf("无效的 scopeType（允许值：global, department, user, agent）")
	}
	if st == "global" {
		sid = ""
	} else if sid == "" {
		return "", "", "", "", fmt.Errorf("scopeType=%s 时必须指定 scopeId", st)
	}
	if per != "daily" && per != "monthly" {
		return "", "", "", "", fmt.Errorf("无效的 period（允许值：daily, monthly）")
	}
	if limitTokens <= 0 {
		return "", "", "", "", fmt.Errorf("limitTokens 必须大于 0")
	}
	if warnPercent < 1 || warnPercent > 100 {
		return "", "", "", "", fmt.Errorf("warnPercent 必须在 1 到 100 之间")
	}
	if act != "warn" && act != "block" {
		return "", "", "", "", fmt.Errorf("无效的 action（允许值：warn, block）")
	}
	return st, sid, per, act, nil
}

func isPgUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Server) plazaCreateQuotaRule(c *gin.Context) {
	ctx := c.Request.Context()
	var in quotaRuleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json"})
		return
	}
	actorID := s.resolvePlazaAuditActor(c, in.ActorUserID)
	isAdmin, _, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		s.recordAuditFromContext(c, actorID, "quota.rule.create", "quota_rule", "", "denied", "api", map[string]any{
			"scopeType": in.ScopeType,
			"scopeId":   in.ScopeID,
			"period":    in.Period,
			"reason":    "admin_required",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可创建配额规则"})
		return
	}

	warnPct := 80
	if in.WarnPercent != nil {
		warnPct = *in.WarnPercent
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	st, sid, per, act, vErr := validateQuotaRuleFields(in.ScopeType, in.ScopeID, in.Period, in.LimitTokens, warnPct, in.Action)
	if vErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": vErr.Error()})
		return
	}

	id := "qr_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	note := strings.TrimSpace(in.Note)
	var out TokenQuotaRule
	err = s.db.Pool.QueryRow(ctx,
		`INSERT INTO cp.token_quota_rules (
		    id, scope_type, scope_id, period, limit_tokens, warn_percent,
		    action, enabled, note, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)
		RETURNING id, scope_type, scope_id, period, limit_tokens, warn_percent,
		          action, enabled, note, created_by, updated_by, created_at, updated_at`,
		id, st, sid, per, in.LimitTokens, warnPct, act, enabled, note, actorID,
	).Scan(
		&out.ID, &out.ScopeType, &out.ScopeID, &out.Period, &out.LimitTokens,
		&out.WarnPercent, &out.Action, &out.Enabled, &out.Note,
		&out.CreatedBy, &out.UpdatedBy, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		if isPgUniqueViolation(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "该维度和周期的配额规则已存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, actorID, "quota.rule.create", "quota_rule", out.ID, "success", "api", map[string]any{
		"scopeType":   out.ScopeType,
		"scopeId":     out.ScopeID,
		"period":      out.Period,
		"limitTokens": out.LimitTokens,
		"warnPercent": out.WarnPercent,
		"action":      out.Action,
		"enabled":     out.Enabled,
	})
	c.JSON(http.StatusCreated, out)
}

func (s *Server) plazaUpdateQuotaRule(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id is required"})
		return
	}
	var in quotaRuleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json"})
		return
	}
	actorID := s.resolvePlazaAuditActor(c, in.ActorUserID)
	isAdmin, _, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		s.recordAuditFromContext(c, actorID, "quota.rule.update", "quota_rule", id, "denied", "api", map[string]any{
			"reason": "admin_required",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可修改配额规则"})
		return
	}

	var cur TokenQuotaRule
	err = s.db.Pool.QueryRow(ctx,
		`SELECT id, scope_type, scope_id, period, limit_tokens, warn_percent,
		        action, enabled, note, created_by, updated_by, created_at, updated_at
		   FROM cp.token_quota_rules WHERE id = $1`, id,
	).Scan(
		&cur.ID, &cur.ScopeType, &cur.ScopeID, &cur.Period, &cur.LimitTokens,
		&cur.WarnPercent, &cur.Action, &cur.Enabled, &cur.Note,
		&cur.CreatedBy, &cur.UpdatedBy, &cur.CreatedAt, &cur.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "配额规则不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	scopeType := cur.ScopeType
	if strings.TrimSpace(in.ScopeType) != "" {
		scopeType = in.ScopeType
	}
	scopeID := cur.ScopeID
	if in.ScopeID != "" || scopeType == "global" {
		scopeID = in.ScopeID
	}
	period := cur.Period
	if strings.TrimSpace(in.Period) != "" {
		period = in.Period
	}
	limitTokens := cur.LimitTokens
	if in.LimitTokens != 0 {
		limitTokens = in.LimitTokens
	}
	warnPct := cur.WarnPercent
	if in.WarnPercent != nil {
		warnPct = *in.WarnPercent
	}
	action := cur.Action
	if strings.TrimSpace(in.Action) != "" {
		action = in.Action
	}
	enabled := cur.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	note := cur.Note
	if in.Note != "" {
		note = strings.TrimSpace(in.Note)
	}

	st, sid, per, act, vErr := validateQuotaRuleFields(scopeType, scopeID, period, limitTokens, warnPct, action)
	if vErr != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": vErr.Error()})
		return
	}

	var out TokenQuotaRule
	err = s.db.Pool.QueryRow(ctx,
		`UPDATE cp.token_quota_rules
		    SET scope_type = $2, scope_id = $3, period = $4, limit_tokens = $5,
		        warn_percent = $6, action = $7, enabled = $8, note = $9,
		        updated_by = $10, updated_at = NOW()
		  WHERE id = $1
		RETURNING id, scope_type, scope_id, period, limit_tokens, warn_percent,
		          action, enabled, note, created_by, updated_by, created_at, updated_at`,
		id, st, sid, per, limitTokens, warnPct, act, enabled, note, actorID,
	).Scan(
		&out.ID, &out.ScopeType, &out.ScopeID, &out.Period, &out.LimitTokens,
		&out.WarnPercent, &out.Action, &out.Enabled, &out.Note,
		&out.CreatedBy, &out.UpdatedBy, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		if isPgUniqueViolation(err) {
			c.JSON(http.StatusConflict, gin.H{"error": "该维度和周期的配额规则已存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, actorID, "quota.rule.update", "quota_rule", out.ID, "success", "api", map[string]any{
		"before": map[string]any{
			"scopeType":   cur.ScopeType,
			"scopeId":     cur.ScopeID,
			"period":      cur.Period,
			"limitTokens": cur.LimitTokens,
			"warnPercent": cur.WarnPercent,
			"action":      cur.Action,
			"enabled":     cur.Enabled,
		},
		"after": map[string]any{
			"scopeType":   out.ScopeType,
			"scopeId":     out.ScopeID,
			"period":      out.Period,
			"limitTokens": out.LimitTokens,
			"warnPercent": out.WarnPercent,
			"action":      out.Action,
			"enabled":     out.Enabled,
		},
	})
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaDeleteQuotaRule(c *gin.Context) {
	ctx := c.Request.Context()
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "id is required"})
		return
	}
	actorID := s.resolvePlazaAuditActor(c, "")
	isAdmin, _, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin {
		s.recordAuditFromContext(c, actorID, "quota.rule.delete", "quota_rule", id, "denied", "api", map[string]any{
			"reason": "admin_required",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "仅超级管理员可删除配额规则"})
		return
	}

	var cur TokenQuotaRule
	err = s.db.Pool.QueryRow(ctx,
		`DELETE FROM cp.token_quota_rules WHERE id = $1
		 RETURNING id, scope_type, scope_id, period, limit_tokens, warn_percent, action`, id,
	).Scan(&cur.ID, &cur.ScopeType, &cur.ScopeID, &cur.Period, &cur.LimitTokens, &cur.WarnPercent, &cur.Action)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "配额规则不存在"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.recordAuditFromContext(c, actorID, "quota.rule.delete", "quota_rule", id, "success", "api", map[string]any{
		"scopeType":   cur.ScopeType,
		"scopeId":     cur.ScopeID,
		"period":      cur.Period,
		"limitTokens": cur.LimitTokens,
		"action":      cur.Action,
	})
	c.JSON(http.StatusOK, gin.H{"deleted": true, "id": id})
}

func (s *Server) plazaGetQuotaStatus(c *gin.Context) {
	ctx := c.Request.Context()
	actorID := s.resolvePlazaAuditActor(c, "")
	agentID := strings.TrimSpace(c.Query("agentId"))

	isAdmin, isBotAdmin, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Evaluate the actor's own applicable status (no audit side-effect on read).
	myStatus, err := s.evaluateTokenQuotaInternal(ctx, actorID, agentID, "status", false)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"actorUserId": actorID,
		"myStatus":    myStatus,
	}

	if isAdmin || isBotAdmin {
		rules, err := s.listQuotaRulesFromDB(ctx, true)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		var targetRules []TokenQuotaRule
		if isAdmin {
			targetRules = rules
		} else {
			botInfo, err := s.loadBotOwnershipInfo(ctx, actorID)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			for _, r := range rules {
				if r.ScopeType == "agent" && botInfo.managedSet[r.ScopeID] {
					targetRules = append(targetRules, r)
				}
			}
		}

		loc := loadShanghaiLocation()
		now := time.Now()
		var dailyUsage, monthlyUsage *periodQuotaUsage
		var dailyKey, monthlyKey string
		for _, r := range targetRules {
			if r.Period == "daily" && dailyUsage == nil {
				sMs, eMs, pk := quotaPeriodBounds("daily", now, loc)
				dailyKey = pk
				dailyUsage, err = s.computeQuotaUsageForPeriod(ctx, sMs, eMs)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
			if r.Period == "monthly" && monthlyUsage == nil {
				sMs, eMs, pk := quotaPeriodBounds("monthly", now, loc)
				monthlyKey = pk
				monthlyUsage, err = s.computeQuotaUsageForPeriod(ctx, sMs, eMs)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			}
		}

		statuses := make([]QuotaRuleMatch, 0, len(targetRules))
		for _, r := range targetRules {
			if r.Period == "daily" {
				statuses = append(statuses, buildQuotaRuleMatch(r, dailyKey, usageForRule(r, dailyUsage)))
			} else {
				statuses = append(statuses, buildQuotaRuleMatch(r, monthlyKey, usageForRule(r, monthlyUsage)))
			}
		}
		if isAdmin {
			resp["allRules"] = statuses
		} else {
			resp["managedBotRules"] = statuses
		}
	}

	c.JSON(http.StatusOK, resp)
}

func (s *Server) plazaCheckQuota(c *gin.Context) {
	ctx := c.Request.Context()
	actorID := s.resolvePlazaAuditActor(c, "")
	agentID := strings.TrimSpace(c.Query("agentId"))
	source := strings.TrimSpace(c.Query("source"))
	if source == "" {
		source = "web"
	}

	res, err := s.EvaluateTokenQuota(ctx, actorID, agentID, source)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// --- Audit Logs HTTP Handler ---

type adminAuditLogItem struct {
	ID              string          `json:"id"`
	CreatedAt       time.Time       `json:"createdAt"`
	ActorUserID     string          `json:"actorUserId"`
	ActorEmployeeNo string          `json:"actorEmployeeNo"`
	ActorName       string          `json:"actorName"`
	ActorRoles      string          `json:"actorRoles"`
	Action          string          `json:"action"`
	TargetType      string          `json:"targetType"`
	TargetID        string          `json:"targetId"`
	Summary         json.RawMessage `json:"summary"`
	Status          string          `json:"status"`
	Source          string          `json:"source"`
	IPOrChannel     string          `json:"ipOrChannel"`
}

func (s *Server) plazaListAuditLogs(c *gin.Context) {
	ctx := c.Request.Context()
	actorID := s.resolvePlazaAuditActor(c, "")
	isAdmin, isBotAdmin, _, err := s.resolveQuotaAuditActorRole(ctx, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !isAdmin && !isBotAdmin {
		s.recordAuditFromContext(c, actorID, "audit.logs.read", "audit_log", "", "denied", "api", map[string]any{
			"reason": "insufficient_role",
		})
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看管理审计日志"})
		return
	}

	limit := 20
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n > 0 {
			limit = n
		}
	}
	if limit > 100 {
		limit = 100
	}
	offset := 0
	if raw := strings.TrimSpace(c.Query("offset")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n >= 0 {
			offset = n
		}
	}

	conds := []string{"1=1"}
	args := []any{}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	loc := loadShanghaiLocation()
	if fromRaw := strings.TrimSpace(c.Query("from")); fromRaw != "" {
		if t, err := time.ParseInLocation("2006-01-02", fromRaw, loc); err == nil {
			conds = append(conds, "created_at >= "+addArg(t))
		} else if t, err := time.Parse(time.RFC3339, fromRaw); err == nil {
			conds = append(conds, "created_at >= "+addArg(t))
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid from date"})
			return
		}
	}
	if toRaw := strings.TrimSpace(c.Query("to")); toRaw != "" {
		if t, err := time.ParseInLocation("2006-01-02", toRaw, loc); err == nil {
			conds = append(conds, "created_at < "+addArg(t.AddDate(0, 0, 1)))
		} else if t, err := time.Parse(time.RFC3339, toRaw); err == nil {
			conds = append(conds, "created_at <= "+addArg(t))
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid to date"})
			return
		}
	}
	if actorFilter := strings.TrimSpace(c.Query("actor")); actorFilter != "" {
		p := addArg("%" + actorFilter + "%")
		conds = append(conds, fmt.Sprintf("(actor_user_id ILIKE %s OR actor_name ILIKE %s OR actor_employee_no ILIKE %s)", p, p, p))
	}
	if actionFilter := strings.TrimSpace(c.Query("action")); actionFilter != "" {
		conds = append(conds, "action = "+addArg(actionFilter))
	}
	if targetType := strings.TrimSpace(c.Query("targetType")); targetType != "" {
		conds = append(conds, "target_type = "+addArg(targetType))
	}
	if targetID := strings.TrimSpace(c.Query("targetId")); targetID != "" {
		conds = append(conds, "target_id = "+addArg(targetID))
	}
	if statusFilter := strings.TrimSpace(c.Query("status")); statusFilter != "" {
		conds = append(conds, "status = "+addArg(statusFilter))
	}

	if !isAdmin {
		botInfo, err := s.loadBotOwnershipInfo(ctx, actorID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		managedIDs := make([]string, 0, len(botInfo.managedSet))
		for aid := range botInfo.managedSet {
			managedIDs = append(managedIDs, aid)
		}
		pActor := addArg(actorID)
		if len(managedIDs) > 0 {
			pBots := addArg(managedIDs)
			conds = append(conds, fmt.Sprintf("(actor_user_id = %s OR (target_type = 'agent' AND target_id = ANY(%s)))", pActor, pBots))
		} else {
			conds = append(conds, fmt.Sprintf("actor_user_id = %s", pActor))
		}
	}

	whereClause := strings.Join(conds, " AND ")
	var total int
	if err := s.db.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM cp.admin_audit_logs WHERE "+whereClause, args...).Scan(&total); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	pLimit := addArg(limit)
	pOffset := addArg(offset)
	rows, err := s.db.Pool.Query(ctx,
		fmt.Sprintf(`SELECT id, created_at, actor_user_id, actor_employee_no, actor_name, actor_roles,
		                    action, target_type, target_id, summary_json, status, source, ip_or_channel
		               FROM cp.admin_audit_logs
		              WHERE %s
		           ORDER BY created_at DESC, id DESC
		              LIMIT %s OFFSET %s`, whereClause, pLimit, pOffset),
		args...,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()

	items := make([]adminAuditLogItem, 0)
	for rows.Next() {
		var it adminAuditLogItem
		var rawSummary []byte
		if err := rows.Scan(
			&it.ID, &it.CreatedAt, &it.ActorUserID, &it.ActorEmployeeNo, &it.ActorName, &it.ActorRoles,
			&it.Action, &it.TargetType, &it.TargetID, &rawSummary, &it.Status, &it.Source, &it.IPOrChannel,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if len(rawSummary) == 0 {
			it.Summary = json.RawMessage("{}")
		} else {
			it.Summary = json.RawMessage(rawSummary)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"total":  total,
		"limit":  limit,
		"offset": offset,
		"items":  items,
	})
}
