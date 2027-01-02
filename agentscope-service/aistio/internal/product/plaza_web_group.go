package product

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (s *Server) plazaPublicCreateGroup(c *gin.Context) {
	body := plazaJSONBody(c)
	name := firstNonEmpty(fmt.Sprint(body["name"]), "工作群")
	id := "grp_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_groups(id, owner_id, name) VALUES ($1,$2,$3)`, id, currentUserID(c), name)
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_group_members(group_id, member_type, member_id, display_name) VALUES ($1,'user',$2,$3)`,
		id, currentUserID(c), currentUsername(c))
	if members, ok := body["member_bot_ids"].([]any); ok {
		for _, m := range members {
			_, _ = s.db.Pool.Exec(c.Request.Context(),
				`INSERT INTO cp.plaza_group_members(group_id, member_type, member_id, display_name) VALUES ($1,'bot',$2,$3) ON CONFLICT DO NOTHING`,
				id, fmt.Sprint(m), fmt.Sprint(m))
		}
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "name": name})
}

func (s *Server) plazaPublicGetGroup(c *gin.Context) {
	id := c.Param("id")
	var name string
	if err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT name FROM cp.plaza_groups WHERE id=$1`, id).Scan(&name); err != nil {
		plazaFail(c, 404, "群不存在")
		return
	}
	rows, _ := s.db.Pool.Query(c.Request.Context(),
		`SELECT id, sender_type, sender_id, sender_name, content, created_at FROM cp.plaza_group_messages WHERE group_id=$1 ORDER BY seq`, id)
	msgs := []gin.H{}
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var mid, st, sid, sn, content string
			var created time.Time
			if rows.Scan(&mid, &st, &sid, &sn, &content, &created) == nil {
				msgs = append(msgs, gin.H{"id": mid, "sender_type": st, "sender_id": sid, "sender_name": sn, "content": content, "created_at": created})
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "name": name, "messages": msgs, "members": s.plazaGroupBotMembers(c, id, nil)})
}

func (s *Server) plazaPublicRenameGroup(c *gin.Context) {
	if !s.plazaRequireGroupWrite(c, true) {
		return
	}
	body := plazaJSONBody(c)
	_, _ = s.db.Pool.Exec(c.Request.Context(), `UPDATE cp.plaza_groups SET name=$2, updated_at=NOW() WHERE id=$1`, c.Param("id"), fmt.Sprint(body["name"]))
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": c.Param("id"), "name": body["name"]})
}

func (s *Server) plazaPublicDeleteGroup(c *gin.Context) {
	_, _ = s.db.Pool.Exec(c.Request.Context(), `DELETE FROM cp.plaza_groups WHERE id=$1 AND owner_id=$2`, c.Param("id"), currentUserID(c))
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicAddGroupMembers(c *gin.Context) {
	if !s.plazaRequireGroupWrite(c, true) {
		return
	}
	body := plazaJSONBody(c)
	if members, ok := body["member_bot_ids"].([]any); ok {
		for _, m := range members {
			_, _ = s.db.Pool.Exec(c.Request.Context(),
				`INSERT INTO cp.plaza_group_members(group_id, member_type, member_id, display_name) VALUES ($1,'bot',$2,$3) ON CONFLICT DO NOTHING`,
				c.Param("id"), fmt.Sprint(m), fmt.Sprint(m))
		}
	}
	s.plazaPublicGetGroup(c)
}

func (s *Server) plazaPublicSendGroup(c *gin.Context) {
	if !s.plazaRequireGroupWrite(c, false) {
		return
	}
	body := plazaJSONBody(c)
	content := strings.TrimSpace(fmt.Sprint(body["content"]))
	id := "msg_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_group_messages(id, group_id, sender_type, sender_id, sender_name, content) VALUES ($1,$2,'user',$3,$4,$5)`,
		id, c.Param("id"), currentUserID(c), currentUsername(c), content)
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": id})
}

func (s *Server) plazaPublicStopGroup(c *gin.Context) {
	if !s.plazaRequireGroupWrite(c, true) {
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(), `UPDATE cp.plaza_groups SET halted=TRUE, updated_at=NOW() WHERE id=$1`, c.Param("id"))
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicSummarizeGroup(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true, "summary": ""})
}

func (s *Server) plazaPublicGroupProcess(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicGroupStream(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Writer.Write([]byte("data: {\"type\":\"ready\"}\n\n"))
	c.Writer.Flush()
}

func (s *Server) plazaPublicCreateThread(c *gin.Context) {
	threadBody := plazaJSONBody(c)
	for _, key := range []string{"bot_a", "bot_b"} {
		if id := plazaMapString(threadBody[key]); id != "" && s.plazaRejectHiddenPrivateBot(c, id) {
			return
		}
	}
	body := plazaJSONBody(c)
	id := "duo_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	msgs, _ := json.Marshal([]gin.H{{"role": "user", "content": fmt.Sprint(body["content"])}})
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.plaza_duo_chats(id, user_id, bot_a_id, bot_b_id, topic, messages_json) VALUES ($1,$2,$3,$4,$5,$6)`,
		id, currentUserID(c), fmt.Sprint(body["bot_a"]), fmt.Sprint(body["bot_b"]), fmt.Sprint(body["content"]), msgs)
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id})
}

func (s *Server) plazaPublicGetThread(c *gin.Context) {
	var a, b, topic, status string
	var messages []byte
	err := s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT bot_a_id, bot_b_id, topic, status, messages_json FROM cp.plaza_duo_chats WHERE id=$1 AND user_id=$2`,
		c.Param("id"), currentUserID(c)).Scan(&a, &b, &topic, &status, &messages)
	if err != nil {
		plazaFail(c, 404, "会话不存在")
		return
	}
	var parsed any
	_ = json.Unmarshal(messages, &parsed)
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "bot_a": a, "bot_b": b, "topic": topic, "status": status, "messages": parsed})
}

func (s *Server) plazaPublicDeleteThread(c *gin.Context) {
	_, _ = s.db.Pool.Exec(c.Request.Context(), `DELETE FROM cp.plaza_duo_chats WHERE id=$1 AND user_id=$2`, c.Param("id"), currentUserID(c))
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
