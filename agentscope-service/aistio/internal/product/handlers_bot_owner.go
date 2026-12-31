package product

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func pickPlazaBotOwner(labelOwner, kvOwner, publisher, createdBy string) string {
	for _, candidate := range []string{labelOwner, kvOwner, publisher, createdBy} {
		if owner := strings.TrimSpace(candidate); owner != "" {
			return owner
		}
	}
	return ""
}

func (s *Server) lookupPlazaBotOwner(c *gin.Context, agentID string) string {
	ctx := c.Request.Context()
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || s == nil || s.db == nil || s.db.Pool == nil {
		return ""
	}

	labelOwner := ""
	if s.pgTableExists(ctx, "rt.agents") && s.pgColumnExists(ctx, "rt", "agents", "labels") {
		var labelsRaw []byte
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT COALESCE(labels, '{}'::jsonb) FROM rt.agents WHERE id::text = $1 LIMIT 1`,
			agentID,
		).Scan(&labelsRaw); err == nil && len(labelsRaw) > 0 {
			var labels map[string]any
			if json.Unmarshal(labelsRaw, &labels) == nil {
				if v, ok := labels["plaza.owner_id"].(string); ok {
					labelOwner = strings.TrimSpace(v)
				}
			}
		}
	}

	kvOwner := ""
	if s.pgTableExists(ctx, "cp.plaza_kv") {
		var raw []byte
		if err := s.db.Pool.QueryRow(ctx,
			`SELECT value_json FROM cp.plaza_kv WHERE ns = 'private_bot_meta' AND key = $1`,
			agentID,
		).Scan(&raw); err == nil && len(raw) > 0 {
			var meta struct {
				OwnerID string `json:"owner_id"`
			}
			if json.Unmarshal(raw, &meta) == nil {
				kvOwner = strings.TrimSpace(meta.OwnerID)
			}
		}
	}

	publisher := ""
	if s.pgTableExists(ctx, "cp.plaza_bot_listings") {
		_ = s.db.Pool.QueryRow(ctx,
			`SELECT publisher_id FROM cp.plaza_bot_listings
			 WHERE public_agent_id = $1 AND publisher_id <> ''
			 ORDER BY updated_at DESC LIMIT 1`,
			agentID,
		).Scan(&publisher)
		publisher = strings.TrimSpace(publisher)
	}

	createdBy := ""
	if s.pgTableExists(ctx, "cp.agent_creator_meta") {
		_ = s.db.Pool.QueryRow(ctx,
			`SELECT created_by FROM cp.agent_creator_meta WHERE agent_id = $1 AND created_by <> '' LIMIT 1`,
			agentID,
		).Scan(&createdBy)
		createdBy = strings.TrimSpace(createdBy)
	}

	return pickPlazaBotOwner(labelOwner, kvOwner, publisher, createdBy)
}

func (s *Server) plazaGetBotOwner(c *gin.Context) {
	agentID := strings.TrimSpace(c.Param("agentId"))
	if agentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agentId is required"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"agent_id": agentID, "owner_id": s.lookupPlazaBotOwner(c, agentID)})
}
