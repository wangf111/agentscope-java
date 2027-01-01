package product

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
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
	s.plazaPortalCreateListing(c)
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
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicReviews(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicListEnterpriseUsers(c *gin.Context) {
	s.enterpriseListUsers(c)
}

func (s *Server) plazaPublicPutEnterpriseRoles(c *gin.Context) {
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
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaPublicCancelDelegation(c *gin.Context) {
	s.plazaCancelDelegationByID(c)
}
