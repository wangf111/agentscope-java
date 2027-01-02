package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Server) plazaLoadFolders(c *gin.Context, userID string) []any {
	data := s.plazaKVGet(c.Request.Context(), "user_folders", userID)
	if items, ok := data["items"].([]any); ok {
		return items
	}
	return []any{}
}

func (s *Server) plazaSaveFolders(c *gin.Context, userID string, items []any) {
	_ = s.plazaKVPut(c.Request.Context(), "user_folders", userID, gin.H{"items": items})
}

func (s *Server) plazaLoadInbox(c *gin.Context, userID string) []any {
	data := s.plazaKVGet(c.Request.Context(), "user_inbox", userID)
	if items, ok := data["items"].([]any); ok {
		return items
	}
	return []any{}
}

func (s *Server) plazaLoadSidebar(c *gin.Context, userID string) any {
	data := s.plazaKVGet(c.Request.Context(), "user_sidebar", userID)
	if items, ok := data["value"].([]any); ok {
		return items
	}
	if items, ok := data["items"].([]any); ok {
		return items
	}
	return []any{}
}

func (s *Server) plazaLoadThreads(c *gin.Context, userID string) []any {
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, bot_a_id, bot_b_id, topic, status, messages_json, created_at FROM cp.plaza_duo_chats WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return []any{}
	}
	defer rows.Close()
	out := []any{}
	for rows.Next() {
		var id, a, b, topic, status string
		var messages []byte
		var created any
		if rows.Scan(&id, &a, &b, &topic, &status, &messages, &created) == nil {
			out = append(out, gin.H{"id": id, "bot_a": a, "bot_b": b, "topic": topic, "status": status})
		}
	}
	return out
}

func (s *Server) plazaListUserGroups(c *gin.Context, userID string, bots []gin.H) []gin.H {
	rows, err := s.db.Pool.Query(c.Request.Context(), `
		SELECT g.id, g.name, g.avatar_url, g.coordinator_bot_id
		  FROM cp.plaza_groups g
		  JOIN cp.plaza_group_members m ON m.group_id=g.id
		 WHERE m.member_type='user' AND m.member_id=$1
		 ORDER BY g.updated_at DESC`, userID)
	if err != nil {
		return []gin.H{}
	}
	defer rows.Close()
	out := []gin.H{}
	for rows.Next() {
		var id, name, avatar, coord string
		if rows.Scan(&id, &name, &avatar, &coord) != nil {
			continue
		}
		out = append(out, gin.H{"id": id, "name": name, "avatar_url": avatar, "coordinator_bot_id": coord, "members": s.plazaGroupBotMembers(c, id, bots)})
	}
	return out
}

func (s *Server) plazaGroupBotMembers(c *gin.Context, groupID string, bots []gin.H) []gin.H {
	rows, err := s.db.Pool.Query(c.Request.Context(),
		`SELECT member_id, display_name FROM cp.plaza_group_members WHERE group_id=$1 AND member_type='bot'`, groupID)
	if err != nil {
		return []gin.H{}
	}
	defer rows.Close()
	out := []gin.H{}
	for rows.Next() {
		var id, name string
		if rows.Scan(&id, &name) == nil {
			out = append(out, gin.H{"member_type": "bot", "member_id": id, "display_name": name})
		}
	}
	return out
}

func (s *Server) plazaPublicInbox(c *gin.Context) {
	uid := currentUserID(c)
	items := s.plazaLoadInbox(c, uid)
	kind, ref, action := c.Param("kind"), c.Param("refId"), c.Param("action")
	next := []any{}
	found := false
	for _, item := range items {
		row, _ := item.(map[string]any)
		if fmt.Sprint(row["kind"]) == kind && fmt.Sprint(row["ref_id"]) == ref {
			found = true
			if action == "read" {
				row["unread"] = 0
			} else {
				row["unread"] = 1
			}
		}
		next = append(next, row)
	}
	if !found {
		next = append(next, gin.H{"kind": kind, "ref_id": ref, "unread": 0})
	}
	_ = s.plazaKVPut(c.Request.Context(), "user_inbox", uid, gin.H{"items": next})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicTouchInbox(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicSidebar(c *gin.Context) {
	_ = s.plazaKVPut(c.Request.Context(), "user_sidebar", currentUserID(c), gin.H{"value": plazaJSONBody(c)})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicCreateFolder(c *gin.Context) {
	body := plazaJSONBody(c)
	name := firstNonEmpty(fmt.Sprint(body["name"]), "新建分组")
	items := s.plazaLoadFolders(c, currentUserID(c))
	folder := gin.H{"id": strings.ReplaceAll(uuid.NewString(), "-", ""), "name": name, "user_id": currentUserID(c), "items": []any{}, "sort_order": len(items)}
	items = append(items, folder)
	s.plazaSaveFolders(c, currentUserID(c), items)
	c.JSON(http.StatusOK, folder)
}

func (s *Server) plazaPublicRenameFolder(c *gin.Context) {
	body := plazaJSONBody(c)
	items := s.plazaLoadFolders(c, currentUserID(c))
	for i, item := range items {
		row, _ := item.(map[string]any)
		if fmt.Sprint(row["id"]) == c.Param("id") {
			row["name"] = fmt.Sprint(body["name"])
			items[i] = row
		}
	}
	s.plazaSaveFolders(c, currentUserID(c), items)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicDeleteFolder(c *gin.Context) {
	items := s.plazaLoadFolders(c, currentUserID(c))
	next := []any{}
	for _, item := range items {
		row, _ := item.(map[string]any)
		if fmt.Sprint(row["id"]) != c.Param("id") {
			next = append(next, row)
		}
	}
	s.plazaSaveFolders(c, currentUserID(c), next)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicReorderFolder(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicAddFolderItem(c *gin.Context) {
	body := plazaJSONBody(c)
	items := s.plazaLoadFolders(c, currentUserID(c))
	for i, item := range items {
		row, _ := item.(map[string]any)
		if fmt.Sprint(row["id"]) == c.Param("id") {
			list, _ := row["items"].([]any)
			list = append(list, gin.H{"item_type": body["item_type"], "item_id": body["item_id"]})
			row["items"] = list
			items[i] = row
		}
	}
	s.plazaSaveFolders(c, currentUserID(c), items)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicMoveFolderItem(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicTemplates(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicListings(c *gin.Context) {
	s.plazaPortalListListings(c)
}

func (s *Server) plazaPublicCreateListing(c *gin.Context) {
	s.plazaPublicPortalAdminCreateListing(c)
}

func (s *Server) plazaPublicSubscribe(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicUnsubscribe(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicRate(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicReview(c *gin.Context) {
	if !s.plazaPortalAdmin(c) {
		plazaFail(c, http.StatusForbidden, "仅管理员或审核员可审核模板")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicReviews(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicListEnterpriseUsers(c *gin.Context) {
	uid := strings.TrimSpace(currentUserID(c))
	admin := hasRole(currentRoles(c), "admin")
	if !admin && uid != "" {
		var err error
		admin, err = s.isEnterpriseAdmin(c.Request.Context(), uid)
		if err != nil {
			plazaFail(c, http.StatusInternalServerError, "读取管理员权限失败")
			return
		}
	}
	if uid == "" || !admin {
		plazaFail(c, http.StatusForbidden, "仅管理员可管理企业角色")
		return
	}
	s.enterpriseListUsers(c)
}

func (s *Server) plazaPublicPutEnterpriseRoles(c *gin.Context) {
	uid := strings.TrimSpace(currentUserID(c))
	admin := hasRole(currentRoles(c), "admin")
	if !admin && uid != "" {
		var err error
		admin, err = s.isEnterpriseAdmin(c.Request.Context(), uid)
		if err != nil {
			plazaFail(c, http.StatusInternalServerError, "读取管理员权限失败")
			return
		}
	}
	if uid == "" || !admin {
		plazaFail(c, http.StatusForbidden, "仅管理员可管理企业角色")
		return
	}
	body := plazaJSONBody(c)
	if body != nil {
		for key := range body {
			if strings.EqualFold(key, "granted_by") {
				delete(body, key)
			}
		}
		body["granted_by"] = uid
		plazaRewriteBody(c, body)
	}
	s.enterprisePutUserRoles(c)
}

func (s *Server) plazaPublicHandoffs(c *gin.Context) {
	s.plazaListHandoffs(c)
}

func (s *Server) plazaPublicBotDelegations(c *gin.Context) {
	userID := strings.TrimSpace(currentUserID(c))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		c.JSON(http.StatusOK, gin.H{"items": []any{}})
		return
	}
	items, err := s.listDelegations(
		c.Request.Context(),
		"user_id=$1 AND (coordinator_bot_id=$2 OR EXISTS (SELECT 1 FROM cp.bot_delegation_steps s WHERE s.delegation_id = cp.bot_delegations.id AND s.target_bot_id=$2))",
		userID,
		agentID,
	)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if includeDelegationEvents(c) && len(items) > 0 {
		s.attachDelegationToolEvents(c.Request.Context(), items)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func includeDelegationEvents(c *gin.Context) bool {
	for _, key := range []string{"include_events", "include_tool_events"} {
		v := strings.ToLower(strings.TrimSpace(c.Query(key)))
		if v == "1" || v == "true" {
			return true
		}
	}
	return false
}

const (
	maxDelegationsWithEvents = 10
	maxToolEventsPerStep     = 200
)

// attachDelegationToolEvents batch-loads read-only tool_use/tool_result events from
// rt.session_events for the already-authorized delegation rows (strictly scoped by user_id).
func (s *Server) attachDelegationToolEvents(ctx context.Context, items []delegationRow) {
	if s.db == nil || s.db.Pool == nil || len(items) == 0 {
		return
	}
	if !s.pgTableExists(ctx, "rt.sessions") || !s.pgTableExists(ctx, "rt.session_events") {
		return
	}
	limit := len(items)
	if limit > maxDelegationsWithEvents {
		limit = maxDelegationsWithEvents
	}
	seen := map[string]struct{}{}
	scopeIDs := make([]string, 0, limit*2)
	for i := 0; i < limit; i++ {
		for _, st := range items[i].Steps {
			sid := strings.TrimSpace(st.ScopeSessionID)
			if sid == "" {
				continue
			}
			if _, ok := seen[sid]; !ok {
				seen[sid] = struct{}{}
				scopeIDs = append(scopeIDs, sid)
			}
		}
	}
	if len(scopeIDs) == 0 {
		return
	}
	rows, err := s.db.Pool.Query(ctx, `
SELECT s.session_id, e.id, e.seq, e.event_type, COALESCE(e.tool_name, ''),
       e.tool_input, COALESCE(e.tool_output, ''), e.duration_ms, e.framework_meta, e.occurred_at
FROM rt.sessions s
JOIN rt.session_events e ON e.session_fk = s.id
WHERE s.session_id = ANY($1)
  AND e.event_type IN ('agent.tool_use', 'agent.tool_result')
ORDER BY s.session_id, e.seq ASC`, scopeIDs)
	if err != nil {
		return
	}
	defer rows.Close()

	byScope := map[string][]delegationToolEvent{}
	for rows.Next() {
		var scopeSID string
		var evID int64
		var ev delegationToolEvent
		var toolInput, fwMeta []byte
		var dur *int
		var occurredAt time.Time
		if err := rows.Scan(&scopeSID, &evID, &ev.Seq, &ev.EventType, &ev.ToolName,
			&toolInput, &ev.ToolOutput, &dur, &fwMeta, &occurredAt); err != nil {
			continue
		}
		if len(byScope[scopeSID]) >= maxToolEventsPerStep {
			continue
		}
		ev.ID = strconv.FormatInt(evID, 10)
		if len(toolInput) > 0 {
			ev.ToolInput = json.RawMessage(toolInput)
		}
		if len(fwMeta) > 0 {
			ev.FrameworkMeta = json.RawMessage(fwMeta)
		}
		ev.DurationMs = dur
		ev.OccurredAt = occurredAt
		byScope[scopeSID] = append(byScope[scopeSID], ev)
	}

	for i := 0; i < limit; i++ {
		for j := range items[i].Steps {
			sid := strings.TrimSpace(items[i].Steps[j].ScopeSessionID)
			if evs := byScope[sid]; len(evs) > 0 {
				items[i].Steps[j].ToolEvents = evs
			}
		}
	}
}

func (s *Server) plazaPublicCancelDelegation(c *gin.Context) {
	uid := strings.TrimSpace(currentUserID(c))
	if uid == "" {
		plazaFail(c, http.StatusUnauthorized, "未登录")
		return
	}
	plazaRewriteBody(c, map[string]any{"user_id": uid})

	s.plazaCancelDelegationByID(c)
}

func (s *Server) plazaPublicResumeDelegation(c *gin.Context) {
	caller := strings.TrimSpace(currentUserID(c))
	if caller == "" {
		writeErr(c, http.StatusUnauthorized, "未登录，无法续跑派活")
		return
	}
	d, resumed, err := s.resumeDelegation(c.Request.Context(), c.Param("id"), caller)
	if errors.Is(err, errForbidden) {
		writeErr(c, http.StatusForbidden, "无权续跑该派活")
		return
	}
	if errors.Is(err, errNotResumable) {
		writeErr(c, http.StatusConflict, "当前状态不支持续跑")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(c, http.StatusNotFound, "delegation not found")
		return
	}
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"delegation": d, "resumedStepIds": resumed})
}
