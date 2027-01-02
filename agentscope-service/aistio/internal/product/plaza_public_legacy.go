package product

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// 用户态旧路由复用门户权限检查；内部路由仍使用 registerPlazaPortal。
func (s *Server) registerPlazaPortalLegacyUser(p *gin.RouterGroup) {
	p.GET("/bot-submissions", s.plazaPublicPortalSubmissions)
	p.POST("/bot-submissions", s.plazaPublicCreateSubmission)
	p.POST("/bot-submissions/:id/review", s.plazaPublicPortalReviewSubmission)
	p.GET("/bot-listings", s.plazaPortalListListings)
	p.POST("/bot-listings", s.plazaPublicPortalAdminCreateListing)
	p.GET("/bot-listings/:id", s.plazaPortalGetListing)
	p.POST("/bot-listings/:id/counter", s.plazaPortalIncrementListingCounter)
	p.PATCH("/bot-listings/:id", s.plazaPublicPortalPatchListing)
	p.PATCH("/listings/:id", s.plazaPublicPortalPatchListing)
}

func plazaUserWriteBody(c *gin.Context) (map[string]any, bool) {
	if strings.TrimSpace(currentUserID(c)) == "" {
		plazaFail(c, http.StatusUnauthorized, "未登录")
		return nil, false
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		plazaFail(c, http.StatusBadRequest, "invalid json")
		return nil, false
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || body == nil {
		plazaFail(c, http.StatusBadRequest, "invalid json")
		return nil, false
	}
	// Go 解码结构体时字段名不区分大小写，统一身份相关字段。
	known := []string{"agent_id", "source_agent_id", "publisher_id", "publisher_name", "submitter_id", "submitter_name", "reviewer_id", "package_json"}
	for k, v := range body {
		for _, name := range known {
			if k != name && strings.EqualFold(k, name) {
				if _, exists := body[name]; exists {
					plazaFail(c, http.StatusBadRequest, "duplicate field: "+name)
					return nil, false
				}
				delete(body, k)
				body[name] = v
			}
		}
	}
	return body, true
}

func (s *Server) plazaCheckUserSources(c *gin.Context, body map[string]any) bool {
	checked := ""
	for _, field := range []string{"agent_id", "source_agent_id"} {
		v, ok := body[field]
		if !ok || v == nil {
			continue
		}
		id, ok := v.(string)
		if !ok {
			plazaFail(c, http.StatusBadRequest, field+" must be a string")
			return false
		}
		id = strings.TrimSpace(id)
		if id != "" && id != checked {
			if s.plazaRejectHiddenPrivateBot(c, id) {
				return false
			}
			checked = id
		}
	}
	return true
}

func (s *Server) plazaPublicCreateSubmission(c *gin.Context) {
	body, ok := plazaUserWriteBody(c)
	if !ok || !s.plazaCheckUserSources(c, body) {
		return
	}
	plazaRewriteBody(c, body)
	s.plazaPublicPortalCreateSubmission(c)
}

func (s *Server) plazaUserMemoryGuard(mode string, next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid := strings.TrimSpace(currentUserID(c))
		if uid == "" {
			plazaFail(c, http.StatusUnauthorized, "未登录")
			return
		}
		agentID := strings.TrimSpace(c.Param("agentId"))
		switch mode {
		case "memory":
			if strings.TrimSpace(c.Param("userId")) != uid {
				plazaFail(c, http.StatusForbidden, "只能访问本人的记忆")
				return
			}
			if s.plazaRejectHiddenPrivateBot(c, agentID) {
				return
			}
		case "read":
			if !s.plazaPortalAdmin(c) && s.plazaRejectHiddenPrivateBot(c, agentID) {
				return
			}
		case "proposal", "review", "rollback":
			if mode == "review" {
				id := firstNonEmpty(strings.TrimSpace(c.Param("proposalId")), strings.TrimSpace(c.Param("id")))
				var proposalAgent string
				err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT agent_id FROM cp.plaza_bot_evolution_proposals WHERE proposal_id=$1`, id).Scan(&proposalAgent)
				if err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						plazaFail(c, http.StatusNotFound, "提案不存在")
					} else {
						plazaFail(c, http.StatusInternalServerError, "读取提案失败")
					}
					return
				}
				if agentID != "" && agentID != proposalAgent {
					plazaFail(c, http.StatusNotFound, "提案不存在")
					return
				}
				agentID = proposalAgent
			}
			if mode == "proposal" {
				if s.plazaRejectHiddenPrivateBot(c, agentID) {
					return
				}
			} else if !s.plazaPortalAdmin(c) && s.plazaRejectHiddenPrivateBot(c, agentID) {
				return
			}
			body, ok := plazaUserWriteBody(c)
			if !ok {
				return
			}
			if mode == "proposal" {
				body["submitter_id"] = uid
				body["submitter_name"] = currentUsername(c)
			} else {
				body["reviewer_id"] = uid
			}
			plazaRewriteBody(c, body)
		}
		next(c)
	}
}

func (s *Server) registerPlazaUserMemory(p *gin.RouterGroup) {
	g := s.plazaUserMemoryGuard
	p.GET("/memory/:userId/:agentId", g("memory", s.plazaGetMemory))
	p.PUT("/memory/:userId/:agentId/toggle", g("memory", s.plazaToggleMemory))
	p.PUT("/memory/:userId/:agentId/items", g("memory", s.plazaPutMemoryItem))
	p.DELETE("/memory/:userId/:agentId/items", g("memory", s.plazaDeleteMemoryItem))
	p.GET("/memory/:userId/:agentId/versions", g("memory", s.plazaListMemoryVersions))
	p.POST("/memory/:userId/:agentId/rollback", g("memory", s.plazaRollbackMemoryItem))
	p.GET("/evolution/:agentId/proposals", g("read", s.plazaListEvolutionProposals))
	p.POST("/evolution/:agentId/proposals", g("proposal", s.plazaCreateEvolutionProposal))
	p.POST("/evolution/proposals/:id/review", g("review", s.plazaReviewEvolutionProposal))
	p.GET("/evolution/:agentId/versions", g("read", s.plazaListEvolutionVersions))
	p.POST("/evolution/:agentId/rollback", g("rollback", s.plazaRollbackEvolutionVersion))
}

func (s *Server) plazaRequireGroupWrite(c *gin.Context, ownerOnly bool) bool {
	uid := strings.TrimSpace(currentUserID(c))
	if uid == "" {
		plazaFail(c, http.StatusUnauthorized, "未登录")
		return false
	}
	var owner string
	var member bool
	err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT owner_id, EXISTS(
   SELECT 1 FROM cp.plaza_group_members WHERE group_id=cp.plaza_groups.id AND member_type='user' AND member_id=$2)
   FROM cp.plaza_groups WHERE id=$1`, c.Param("id"), uid).Scan(&owner, &member)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			plazaFail(c, http.StatusNotFound, "群不存在")
		} else {
			plazaFail(c, http.StatusInternalServerError, "读取群失败")
		}
		return false
	}
	if owner == uid || (!ownerOnly && member) {
		return true
	}
	plazaFail(c, http.StatusForbidden, "无权修改该群")
	return false
}
