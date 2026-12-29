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
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const maxTokenUsageCustomSpanDays = 366

type tokenUsageOverview struct {
	TotalTokens     int64 `json:"totalTokens"`
	InputTokens     int64 `json:"inputTokens"`
	OutputTokens    int64 `json:"outputTokens"`
	CachedTokens    int64 `json:"cachedTokens"`
	ReasoningTokens int64 `json:"reasoningTokens"`
	CallCount       int64 `json:"callCount"`
	ActiveUsers     int   `json:"activeUsers"`
	ActiveBots      int   `json:"activeBots"`
}

type tokenUsageDailyPoint struct {
	Date         string `json:"date"`
	TotalTokens  int64  `json:"totalTokens"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	CallCount    int64  `json:"callCount"`
}

type tokenUsageChannelItem struct {
	Channel     string `json:"channel"`
	Label       string `json:"label"`
	TotalTokens int64  `json:"totalTokens"`
	CallCount   int64  `json:"callCount"`
}

type tokenUsageDepartmentItem struct {
	Department   string `json:"department"`
	TotalTokens  int64  `json:"totalTokens"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	CallCount    int64  `json:"callCount"`
	UserCount    int    `json:"userCount"`
}

type tokenUsageUserItem struct {
	UserID            string `json:"userId"`
	DisplayName       string `json:"displayName"`
	EmployeeNo        string `json:"employeeNo"`
	Department        string `json:"department"`
	TotalTokens       int64  `json:"totalTokens"`
	InputTokens       int64  `json:"inputTokens"`
	OutputTokens      int64  `json:"outputTokens"`
	CallCount         int64  `json:"callCount"`
	IsUnboundDingTalk bool   `json:"isUnboundDingTalk"`
}

type tokenUsageBotItem struct {
	AgentID      string `json:"agentId"`
	BotName      string `json:"botName"`
	TotalTokens  int64  `json:"totalTokens"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	CallCount    int64  `json:"callCount"`
}

type tokenUsageManagedBotItem struct {
	AgentID      string                 `json:"agentId"`
	BotName      string                 `json:"botName"`
	TotalTokens  int64                  `json:"totalTokens"`
	InputTokens  int64                  `json:"inputTokens"`
	OutputTokens int64                  `json:"outputTokens"`
	CallCount    int64                  `json:"callCount"`
	DailyTrend   []tokenUsageDailyPoint `json:"dailyTrend"`
}

type tokenUsageSummaryResponse struct {
	Range         string                     `json:"range"`
	From          string                     `json:"from"`
	To            string                     `json:"to"`
	Timezone      string                     `json:"timezone"`
	Scope         string                     `json:"scope"`
	Overview      tokenUsageOverview         `json:"overview"`
	DailyTrend    []tokenUsageDailyPoint     `json:"dailyTrend"`
	ByChannel     []tokenUsageChannelItem    `json:"byChannel"`
	ByDepartment  []tokenUsageDepartmentItem `json:"byDepartment"`
	ByUser        []tokenUsageUserItem       `json:"byUser"`
	ByBot         []tokenUsageBotItem        `json:"byBot"`
	PersonalByBot []tokenUsageBotItem        `json:"personalByBot"`
	ManagedBots   []tokenUsageManagedBotItem `json:"managedBots"`
}

func (s *Server) registerTokenUsage(p *gin.RouterGroup) {
	p.GET("/usage/summary", s.plazaGetTokenUsageSummary)
}

func loadShanghaiLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}

func parseTokenUsageDateRange(rangeParam, fromParam, toParam string, now time.Time, loc *time.Location) (string, time.Time, time.Time, []string, error) {
	rng := strings.TrimSpace(rangeParam)
	if rng == "" {
		rng = "7d"
	}
	nowLocal := now.In(loc)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)

	var fromDate, toDate time.Time
	switch rng {
	case "7d":
		toDate = today
		fromDate = today.AddDate(0, 0, -6)
	case "30d":
		toDate = today
		fromDate = today.AddDate(0, 0, -29)
	case "custom":
		fStr := strings.TrimSpace(fromParam)
		tStr := strings.TrimSpace(toParam)
		if fStr == "" || tStr == "" {
			return "", time.Time{}, time.Time{}, nil, fmt.Errorf("自定义范围必须同时提供 from 和 to（格式 YYYY-MM-DD）")
		}
		var err error
		fromDate, err = time.ParseInLocation("2006-01-02", fStr, loc)
		if err != nil || fromDate.Format("2006-01-02") != fStr {
			return "", time.Time{}, time.Time{}, nil, fmt.Errorf("开始日期 from 格式非法，应为 YYYY-MM-DD")
		}
		toDate, err = time.ParseInLocation("2006-01-02", tStr, loc)
		if err != nil || toDate.Format("2006-01-02") != tStr {
			return "", time.Time{}, time.Time{}, nil, fmt.Errorf("结束日期 to 格式非法，应为 YYYY-MM-DD")
		}
		if fromDate.After(toDate) {
			return "", time.Time{}, time.Time{}, nil, fmt.Errorf("开始日期不能晚于结束日期")
		}
		spanDays := int(toDate.Sub(fromDate)/(24*time.Hour)) + 1
		if spanDays > maxTokenUsageCustomSpanDays {
			return "", time.Time{}, time.Time{}, nil, fmt.Errorf("自定义查询时间跨度不能超过 %d 天", maxTokenUsageCustomSpanDays)
		}
	default:
		return "", time.Time{}, time.Time{}, nil, fmt.Errorf("不支持的 range 参数，仅支持 7d、30d 或 custom")
	}

	var dates []string
	for cur := fromDate; !cur.After(toDate); cur = cur.AddDate(0, 0, 1) {
		dates = append(dates, cur.Format("2006-01-02"))
	}
	return rng, fromDate, toDate, dates, nil
}

func normalizeTokenUsageScope(raw string) (string, error) {
	sc := strings.TrimSpace(strings.ToLower(raw))
	if sc == "" || sc == "member" || sc == "reviewer" {
		return "member", nil
	}
	if sc == "admin" || sc == "bot_admin" {
		return sc, nil
	}
	return "", fmt.Errorf("不支持的 scope 参数")
}

func (s *Server) pgColumnExists(ctx context.Context, schema, table, column string) bool {
	var exists bool
	if err := s.db.Pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		 WHERE table_schema=$1 AND table_name=$2 AND column_name=$3)`, schema, table, column).Scan(&exists); err != nil {
		return false
	}
	return exists
}

func (s *Server) pgTableExists(ctx context.Context, qualifiedName string) bool {
	var exists bool
	if err := s.db.Pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, qualifiedName).Scan(&exists); err != nil {
		return false
	}
	return exists
}

type parsedUsagePayload struct {
	input     int64
	output    int64
	total     int64
	cached    int64
	reasoning int64
}

func usageJSONInt64(m map[string]any, keys ...string) int64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		case int:
			return int64(n)
		case json.Number:
			if parsed, err := n.Int64(); err == nil {
				return parsed
			}
			if f, err := n.Float64(); err == nil {
				return int64(f)
			}
		case string:
			if parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64); err == nil {
				return parsed
			}
		}
	}
	return 0
}

func extractEventUsage(payloadJSON string) parsedUsagePayload {
	if strings.TrimSpace(payloadJSON) == "" {
		return parsedUsagePayload{}
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(payloadJSON), &root); err != nil {
		return parsedUsagePayload{}
	}
	usageRaw, ok := root["usage"]
	if !ok {
		return parsedUsagePayload{}
	}
	usageMap, ok := usageRaw.(map[string]any)
	if !ok {
		return parsedUsagePayload{}
	}
	in := usageJSONInt64(usageMap, "inputTokens", "input_tokens", "promptTokens", "prompt_tokens")
	out := usageJSONInt64(usageMap, "outputTokens", "output_tokens", "completionTokens", "completion_tokens")
	tot := usageJSONInt64(usageMap, "totalTokens", "total_tokens")
	cached := usageJSONInt64(usageMap, "cachedTokens", "cached_tokens", "cacheReadTokens")
	reasoning := usageJSONInt64(usageMap, "reasoningTokens", "reasoning_tokens")
	if tot <= 0 && (in > 0 || out > 0) {
		tot = in + out
	}
	return parsedUsagePayload{
		input:     in,
		output:    out,
		total:     tot,
		cached:    cached,
		reasoning: reasoning,
	}
}

func channelLabel(ch string) string {
	switch ch {
	case "web":
		return "Web / 客户端"
	case "dingtalk":
		return "钉钉"
	case "scheduled":
		return "定时任务"
	default:
		return "其他渠道"
	}
}

type botOwnershipInfo struct {
	names      map[string]string
	managedSet map[string]bool
}

func (s *Server) loadBotOwnershipInfo(ctx context.Context, actorUserID string) (botOwnershipInfo, error) {
	info := botOwnershipInfo{
		names:      map[string]string{},
		managedSet: map[string]bool{},
	}

	creatorByAgent := map[string]string{}
	if s.pgTableExists(ctx, "cp.agent_creator_meta") {
		rows, err := s.db.Pool.Query(ctx, `SELECT agent_id, created_by FROM cp.agent_creator_meta`)
		if err != nil {
			return info, err
		}
		for rows.Next() {
			var aid, cb string
			if err := rows.Scan(&aid, &cb); err == nil && aid != "" && cb != "" {
				creatorByAgent[aid] = cb
			}
		}
		rows.Close()
	}

	legacyOwnerByAgent := map[string]string{}
	if s.pgTableExists(ctx, "cp.plaza_kv") {
		var raw []byte
		err := s.db.Pool.QueryRow(ctx, `SELECT value_json FROM cp.plaza_kv WHERE ns = 'legacy' AND key = 'profiles'`).Scan(&raw)
		if err == nil && len(raw) > 0 {
			var profiles map[string]struct {
				OwnerID string `json:"owner_id"`
				Name    string `json:"name"`
			}
			if json.Unmarshal(raw, &profiles) == nil {
				for aid, prof := range profiles {
					if prof.OwnerID != "" {
						legacyOwnerByAgent[aid] = prof.OwnerID
					}
					if prof.Name != "" {
						info.names[aid] = prof.Name
					}
				}
			}
		}
	}

	privateOwnerByAgent := map[string]string{}
	if s.pgTableExists(ctx, "cp.agents") {
		rows, err := s.db.Pool.Query(ctx, `SELECT agent_id, owner_id, name FROM cp.agents`)
		if err != nil {
			return info, err
		}
		for rows.Next() {
			var aid, oid, name string
			if err := rows.Scan(&aid, &oid, &name); err == nil && aid != "" {
				if name != "" {
					info.names[aid] = name
				}
				if oid != "" && oid != "public" && oid != "system" {
					privateOwnerByAgent[aid] = oid
				}
			}
		}
		rows.Close()
	}

	allAgentIDs := map[string]bool{}
	for aid := range creatorByAgent {
		allAgentIDs[aid] = true
	}
	for aid := range legacyOwnerByAgent {
		allAgentIDs[aid] = true
	}
	for aid := range privateOwnerByAgent {
		allAgentIDs[aid] = true
	}

	for aid := range allAgentIDs {
		owner := ""
		if cb, ok := creatorByAgent[aid]; ok && cb != "" {
			owner = cb
		} else if lo, ok := legacyOwnerByAgent[aid]; ok && lo != "" {
			owner = lo
		} else if po, ok := privateOwnerByAgent[aid]; ok && po != "" {
			owner = po
		}
		if owner != "" && owner == actorUserID {
			info.managedSet[aid] = true
		}
	}
	return info, nil
}

func makeZeroDailyTrend(dates []string) []tokenUsageDailyPoint {
	out := make([]tokenUsageDailyPoint, len(dates))
	for i, d := range dates {
		out[i] = tokenUsageDailyPoint{Date: d}
	}
	return out
}

func (s *Server) plazaGetTokenUsageSummary(c *gin.Context) {
	ctx := c.Request.Context()
	loc := loadShanghaiLocation()

	actorUserID := strings.TrimSpace(c.Query("actorUserId"))
	if actorUserID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 actorUserId 参数"})
		return
	}

	scope, err := normalizeTokenUsageScope(c.Query("scope"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rng, fromDate, toDate, dates, err := parseTokenUsageDateRange(
		c.Query("range"),
		c.Query("from"),
		c.Query("to"),
		time.Now(),
		loc,
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	filterUserID := strings.TrimSpace(c.Query("filterUserId"))
	filterAgentID := strings.TrimSpace(c.Query("filterAgentId"))

	if filterUserID != "" && scope != "admin" && filterUserID != actorUserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看其他员工的 Token 消耗数据"})
		return
	}

	botInfo, err := s.loadBotOwnershipInfo(ctx, actorUserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if scope == "bot_admin" && filterAgentID != "" && !botInfo.managedSet[filterAgentID] {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看非本人负责 Bot 的 Token 消耗统计"})
		return
	}

	emptyResp := tokenUsageSummaryResponse{
		Range:         rng,
		From:          fromDate.Format("2006-01-02"),
		To:            toDate.Format("2006-01-02"),
		Timezone:      "Asia/Shanghai",
		Scope:         scope,
		Overview:      tokenUsageOverview{},
		DailyTrend:    makeZeroDailyTrend(dates),
		ByChannel:     []tokenUsageChannelItem{},
		ByDepartment:  []tokenUsageDepartmentItem{},
		ByUser:        []tokenUsageUserItem{},
		ByBot:         []tokenUsageBotItem{},
		PersonalByBot: []tokenUsageBotItem{},
		ManagedBots:   []tokenUsageManagedBotItem{},
	}

	// Schema robustness: if dp.builder_session_event does not exist yet, return 200 zeroed summary.
	if !s.pgTableExists(ctx, "dp.builder_session_event") {
		c.JSON(http.StatusOK, emptyResp)
		return
	}

	startMs := fromDate.UnixMilli()
	endMs := toDate.AddDate(0, 0, 1).UnixMilli()

	type rawEvent struct {
		sessionID string
		createdAt int64
		usage     parsedUsagePayload
	}
	var events []rawEvent
	sessionSet := map[string]bool{}

	rows, err := s.db.Pool.Query(ctx,
		`SELECT session_id, created_at, COALESCE(payload_json, '')
		   FROM dp.builder_session_event
		  WHERE event_type = 'span.model_request_end'
		    AND created_at >= $1 AND created_at < $2`,
		startMs, endMs,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for rows.Next() {
		var sid, payload string
		var createdAt int64
		if err := rows.Scan(&sid, &createdAt, &payload); err != nil {
			rows.Close()
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		events = append(events, rawEvent{
			sessionID: sid,
			createdAt: createdAt,
			usage:     extractEventUsage(payload),
		})
		if sid != "" {
			sessionSet[sid] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if len(events) == 0 {
		c.JSON(http.StatusOK, emptyResp)
		return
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
		sRows, err := s.db.Pool.Query(ctx,
			`SELECT session_id, COALESCE(owner_id, ''), COALESCE(agent_id, ''), COALESCE(external_key, '')
			   FROM cp.sessions
			  WHERE session_id = ANY($1)`, sessionIDs)
		if err == nil {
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
		agentName  string
	}
	chatConvs := map[string]chatConvMeta{}
	if s.pgTableExists(ctx, "rt.chat_conversations") {
		cRows, err := s.db.Pool.Query(ctx,
			`SELECT runtime_session_id, COALESCE(creator_ref, ''), COALESCE(agent_id::text, ''), COALESCE(agent_name, '')
			   FROM rt.chat_conversations
			  WHERE runtime_session_id = ANY($1)`, sessionIDs)
		if err == nil {
			for cRows.Next() {
				var sid, cr, aid, an string
				if cRows.Scan(&sid, &cr, &aid, &an) == nil {
					chatConvs[sid] = chatConvMeta{creatorRef: cr, agentID: aid, agentName: an}
					if aid != "" && an != "" && botInfo.names[aid] == "" {
						botInfo.names[aid] = an
					}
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
		tRows, err := s.db.Pool.Query(ctx,
			`SELECT session_id, COALESCE(accountable_human_ref, ''), COALESCE(agent_id, '')
			   FROM rt.agent_tasks
			  WHERE session_id = ANY($1)`, sessionIDs)
		if err == nil {
			for tRows.Next() {
				var sid, hr, aid string
				if tRows.Scan(&sid, &hr, &aid) == nil && sid != "" {
					taskBySession[sid] = taskMeta{humanRef: hr, agentID: aid}
				}
			}
			tRows.Close()
		}
		if s.pgTableExists(ctx, "rt.sessions") {
			tsRows, err := s.db.Pool.Query(ctx,
				`SELECT s.session_id, COALESCE(t.accountable_human_ref, ''), COALESCE(NULLIF(t.agent_id, ''), s.agent_id::text, '')
				   FROM rt.sessions s
				   JOIN rt.agent_tasks t ON t.id = s.agent_task_id
				  WHERE s.session_id = ANY($1)`, sessionIDs)
			if err == nil {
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

	type userProfile struct {
		displayName string
		employeeNo  string
		department  string
	}
	profiles := map[string]userProfile{}
	staffIDToUser := map[string]string{}
	if s.pgTableExists(ctx, "cp.enterprise_user_profiles") {
		pRows, err := s.db.Pool.Query(ctx,
			`SELECT user_id, COALESCE(employee_no, ''), COALESCE(display_name, ''), COALESCE(department, ''), COALESCE(dingtalk_staff_id, '')
			   FROM cp.enterprise_user_profiles`)
		if err == nil {
			for pRows.Next() {
				var uid, emp, dn, dept, staffID string
				if pRows.Scan(&uid, &emp, &dn, &dept, &staffID) == nil && uid != "" {
					profiles[uid] = userProfile{displayName: dn, employeeNo: emp, department: dept}
					if staffID != "" {
						staffIDToUser[staffID] = uid
					}
				}
			}
			pRows.Close()
		}
	}

	channelSenderToUser := map[string]string{}
	if s.pgTableExists(ctx, "cp.channel_identities") {
		ciRows, err := s.db.Pool.Query(ctx, `SELECT channel_id, sender_id, user_id FROM cp.channel_identities`)
		if err == nil {
			for ciRows.Next() {
				var chID, senderID, uid string
				if ciRows.Scan(&chID, &senderID, &uid) == nil && chID != "" && senderID != "" && uid != "" {
					channelSenderToUser[chID+"|"+senderID] = uid
				}
			}
			ciRows.Close()
		}
	}

	usernames := map[string]string{}
	if s.pgTableExists(ctx, "cp.users") {
		uRows, err := s.db.Pool.Query(ctx, `SELECT user_id, COALESCE(username, '') FROM cp.users`)
		if err == nil {
			for uRows.Next() {
				var uid, uname string
				if uRows.Scan(&uid, &uname) == nil && uid != "" {
					usernames[uid] = uname
				}
			}
			uRows.Close()
		}
	}

	type resolvedSession struct {
		channel           string
		userID            string
		agentID           string
		isUnboundDingTalk bool
		unboundStaffID    string
	}
	resolveSession := func(sid string) resolvedSession {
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
			return resolvedSession{channel: "dingtalk", userID: uid, agentID: agentID}
		}
		if hasCP && strings.HasPrefix(cpMeta.externalKey, "unbound-channel:") {
			parts := strings.Split(cpMeta.externalKey, ":")
			channelID := ""
			staffID := ""
			if len(parts) >= 2 {
				channelID = strings.TrimSpace(parts[1])
			}
			if len(parts) >= 3 {
				staffID = strings.TrimSpace(parts[2])
			}
			if staffID != "" {
				if mappedUID, ok := staffIDToUser[staffID]; ok && mappedUID != "" {
					return resolvedSession{channel: "dingtalk", userID: mappedUID, agentID: agentID}
				}
				if channelID != "" {
					if mappedUID, ok := channelSenderToUser[channelID+"|"+staffID]; ok && mappedUID != "" {
						return resolvedSession{channel: "dingtalk", userID: mappedUID, agentID: agentID}
					}
				}
				return resolvedSession{
					channel:           "dingtalk",
					userID:            "unbound-dingtalk:" + staffID,
					agentID:           agentID,
					isUnboundDingTalk: true,
					unboundStaffID:    staffID,
				}
			}
			return resolvedSession{channel: "dingtalk", userID: cpMeta.ownerID, agentID: agentID}
		}

		if hasTask {
			uid := strings.TrimSpace(tMeta.humanRef)
			if uid == "" && hasCP {
				uid = cpMeta.ownerID
			}
			return resolvedSession{channel: "scheduled", userID: uid, agentID: agentID}
		}
		if hasConv {
			uid := strings.TrimSpace(convMeta.creatorRef)
			if uid == "" && hasCP {
				uid = cpMeta.ownerID
			}
			return resolvedSession{channel: "web", userID: uid, agentID: agentID}
		}
		if hasCP {
			return resolvedSession{channel: "web", userID: cpMeta.ownerID, agentID: agentID}
		}
		return resolvedSession{channel: "other", agentID: agentID}
	}

	resolvedCache := map[string]resolvedSession{}
	for sid := range sessionSet {
		resolvedCache[sid] = resolveSession(sid)
	}

	botDisplayName := func(agentID string) string {
		if agentID == "" {
			return "未关联 Bot"
		}
		if name := strings.TrimSpace(botInfo.names[agentID]); name != "" {
			return name
		}
		return agentID
	}

	userDisplay := func(uid string, isUnbound bool, staffID string) (displayName, empNo, dept string) {
		if isUnbound {
			return fmt.Sprintf("未绑定钉钉用户（%s）", staffID), "", "未分配部门"
		}
		prof := profiles[uid]
		dn := strings.TrimSpace(prof.displayName)
		if dn == "" {
			dn = strings.TrimSpace(usernames[uid])
		}
		if dn == "" {
			if uid == "" {
				dn = "未知用户"
			} else {
				dn = uid
			}
		}
		dp := strings.TrimSpace(prof.department)
		if dp == "" {
			dp = "未分配部门"
		}
		return dn, strings.TrimSpace(prof.employeeNo), dp
	}

	dateIndex := map[string]int{}
	for i, d := range dates {
		dateIndex[d] = i
	}

	resp := emptyResp
	channelMap := map[string]*tokenUsageChannelItem{}
	addChannel := func(ch string, tok int64) {
		item, ok := channelMap[ch]
		if !ok {
			item = &tokenUsageChannelItem{Channel: ch, Label: channelLabel(ch)}
			channelMap[ch] = item
		}
		item.TotalTokens += tok
		item.CallCount++
	}

	if scope == "admin" {
		activeUsers := map[string]bool{}
		activeBots := map[string]bool{}
		deptMap := map[string]*tokenUsageDepartmentItem{}
		deptUsers := map[string]map[string]bool{}
		userMap := map[string]*tokenUsageUserItem{}
		botMap := map[string]*tokenUsageBotItem{}

		for _, ev := range events {
			rs := resolvedCache[ev.sessionID]
			if filterUserID != "" && rs.userID != filterUserID {
				continue
			}
			if filterAgentID != "" && rs.agentID != filterAgentID {
				continue
			}
			dayStr := time.UnixMilli(ev.createdAt).In(loc).Format("2006-01-02")
			idx, ok := dateIndex[dayStr]
			if !ok {
				continue
			}

			resp.Overview.TotalTokens += ev.usage.total
			resp.Overview.InputTokens += ev.usage.input
			resp.Overview.OutputTokens += ev.usage.output
			resp.Overview.CachedTokens += ev.usage.cached
			resp.Overview.ReasoningTokens += ev.usage.reasoning
			resp.Overview.CallCount++

			resp.DailyTrend[idx].TotalTokens += ev.usage.total
			resp.DailyTrend[idx].InputTokens += ev.usage.input
			resp.DailyTrend[idx].OutputTokens += ev.usage.output
			resp.DailyTrend[idx].CallCount++

			addChannel(rs.channel, ev.usage.total)

			userKey := rs.userID
			if userKey == "" {
				userKey = "unknown"
			}
			activeUsers[userKey] = true
			dn, empNo, dept := userDisplay(rs.userID, rs.isUnboundDingTalk, rs.unboundStaffID)

			uItem, ok := userMap[userKey]
			if !ok {
				uItem = &tokenUsageUserItem{
					UserID:            userKey,
					DisplayName:       dn,
					EmployeeNo:        empNo,
					Department:        dept,
					IsUnboundDingTalk: rs.isUnboundDingTalk,
				}
				userMap[userKey] = uItem
			}
			uItem.TotalTokens += ev.usage.total
			uItem.InputTokens += ev.usage.input
			uItem.OutputTokens += ev.usage.output
			uItem.CallCount++

			dItem, ok := deptMap[dept]
			if !ok {
				dItem = &tokenUsageDepartmentItem{Department: dept}
				deptMap[dept] = dItem
				deptUsers[dept] = map[string]bool{}
			}
			dItem.TotalTokens += ev.usage.total
			dItem.InputTokens += ev.usage.input
			dItem.OutputTokens += ev.usage.output
			dItem.CallCount++
			deptUsers[dept][userKey] = true

			botKey := rs.agentID
			if botKey != "" {
				activeBots[botKey] = true
			}
			bItem, ok := botMap[botKey]
			if !ok {
				bItem = &tokenUsageBotItem{
					AgentID: botKey,
					BotName: botDisplayName(botKey),
				}
				botMap[botKey] = bItem
			}
			bItem.TotalTokens += ev.usage.total
			bItem.InputTokens += ev.usage.input
			bItem.OutputTokens += ev.usage.output
			bItem.CallCount++
		}

		resp.Overview.ActiveUsers = len(activeUsers)
		resp.Overview.ActiveBots = len(activeBots)

		for dept, item := range deptMap {
			item.UserCount = len(deptUsers[dept])
			resp.ByDepartment = append(resp.ByDepartment, *item)
		}
		sort.Slice(resp.ByDepartment, func(i, j int) bool {
			if resp.ByDepartment[i].TotalTokens != resp.ByDepartment[j].TotalTokens {
				return resp.ByDepartment[i].TotalTokens > resp.ByDepartment[j].TotalTokens
			}
			return resp.ByDepartment[i].Department < resp.ByDepartment[j].Department
		})

		for _, item := range userMap {
			resp.ByUser = append(resp.ByUser, *item)
		}
		sort.Slice(resp.ByUser, func(i, j int) bool {
			if resp.ByUser[i].TotalTokens != resp.ByUser[j].TotalTokens {
				return resp.ByUser[i].TotalTokens > resp.ByUser[j].TotalTokens
			}
			return resp.ByUser[i].UserID < resp.ByUser[j].UserID
		})

		for _, item := range botMap {
			resp.ByBot = append(resp.ByBot, *item)
		}
		sort.Slice(resp.ByBot, func(i, j int) bool {
			if resp.ByBot[i].TotalTokens != resp.ByBot[j].TotalTokens {
				return resp.ByBot[i].TotalTokens > resp.ByBot[j].TotalTokens
			}
			return resp.ByBot[i].AgentID < resp.ByBot[j].AgentID
		})
	} else {
		personalBots := map[string]*tokenUsageBotItem{}
		managedMap := map[string]*tokenUsageManagedBotItem{}
		activePersonalBots := map[string]bool{}

		for _, ev := range events {
			rs := resolvedCache[ev.sessionID]
			dayStr := time.UnixMilli(ev.createdAt).In(loc).Format("2006-01-02")
			idx, ok := dateIndex[dayStr]
			if !ok {
				continue
			}

			if !rs.isUnboundDingTalk && rs.userID == actorUserID {
				if filterAgentID == "" || rs.agentID == filterAgentID {
					resp.Overview.TotalTokens += ev.usage.total
					resp.Overview.InputTokens += ev.usage.input
					resp.Overview.OutputTokens += ev.usage.output
					resp.Overview.CachedTokens += ev.usage.cached
					resp.Overview.ReasoningTokens += ev.usage.reasoning
					resp.Overview.CallCount++

					resp.DailyTrend[idx].TotalTokens += ev.usage.total
					resp.DailyTrend[idx].InputTokens += ev.usage.input
					resp.DailyTrend[idx].OutputTokens += ev.usage.output
					resp.DailyTrend[idx].CallCount++

					addChannel(rs.channel, ev.usage.total)

					if rs.agentID != "" {
						activePersonalBots[rs.agentID] = true
					}
					bItem, exists := personalBots[rs.agentID]
					if !exists {
						bItem = &tokenUsageBotItem{
							AgentID: rs.agentID,
							BotName: botDisplayName(rs.agentID),
						}
						personalBots[rs.agentID] = bItem
					}
					bItem.TotalTokens += ev.usage.total
					bItem.InputTokens += ev.usage.input
					bItem.OutputTokens += ev.usage.output
					bItem.CallCount++
				}
			}

			if scope == "bot_admin" && rs.agentID != "" && botInfo.managedSet[rs.agentID] {
				if filterAgentID == "" || rs.agentID == filterAgentID {
					mItem, exists := managedMap[rs.agentID]
					if !exists {
						mItem = &tokenUsageManagedBotItem{
							AgentID:    rs.agentID,
							BotName:    botDisplayName(rs.agentID),
							DailyTrend: makeZeroDailyTrend(dates),
						}
						managedMap[rs.agentID] = mItem
					}
					mItem.TotalTokens += ev.usage.total
					mItem.InputTokens += ev.usage.input
					mItem.OutputTokens += ev.usage.output
					mItem.CallCount++
					mItem.DailyTrend[idx].TotalTokens += ev.usage.total
					mItem.DailyTrend[idx].InputTokens += ev.usage.input
					mItem.DailyTrend[idx].OutputTokens += ev.usage.output
					mItem.DailyTrend[idx].CallCount++
				}
			}
		}

		if resp.Overview.CallCount > 0 {
			resp.Overview.ActiveUsers = 1
		}
		resp.Overview.ActiveBots = len(activePersonalBots)

		for _, item := range personalBots {
			resp.PersonalByBot = append(resp.PersonalByBot, *item)
		}
		sort.Slice(resp.PersonalByBot, func(i, j int) bool {
			if resp.PersonalByBot[i].TotalTokens != resp.PersonalByBot[j].TotalTokens {
				return resp.PersonalByBot[i].TotalTokens > resp.PersonalByBot[j].TotalTokens
			}
			return resp.PersonalByBot[i].AgentID < resp.PersonalByBot[j].AgentID
		})

		if scope == "bot_admin" {
			for _, item := range managedMap {
				resp.ManagedBots = append(resp.ManagedBots, *item)
			}
			sort.Slice(resp.ManagedBots, func(i, j int) bool {
				if resp.ManagedBots[i].TotalTokens != resp.ManagedBots[j].TotalTokens {
					return resp.ManagedBots[i].TotalTokens > resp.ManagedBots[j].TotalTokens
				}
				return resp.ManagedBots[i].AgentID < resp.ManagedBots[j].AgentID
			})
		}
	}

	channelOrder := map[string]int{"web": 1, "dingtalk": 2, "scheduled": 3, "other": 4}
	for _, item := range channelMap {
		resp.ByChannel = append(resp.ByChannel, *item)
	}
	sort.Slice(resp.ByChannel, func(i, j int) bool {
		if resp.ByChannel[i].TotalTokens != resp.ByChannel[j].TotalTokens {
			return resp.ByChannel[i].TotalTokens > resp.ByChannel[j].TotalTokens
		}
		return channelOrder[resp.ByChannel[i].Channel] < channelOrder[resp.ByChannel[j].Channel]
	})

	c.JSON(http.StatusOK, resp)
}
