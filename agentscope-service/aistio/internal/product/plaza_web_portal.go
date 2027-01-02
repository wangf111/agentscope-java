package product

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) registerPlazaPortalPublic(p *gin.RouterGroup) {
	p.GET("/portal/listings", s.plazaPortalListListings)
	p.POST("/portal/listings", s.plazaPortalCreateListing)
	p.POST("/portal/listings/direct", s.plazaPublicPortalDirectPublish)
	p.GET("/portal/listings/:id", s.plazaPortalGetListing)
	p.PATCH("/portal/listings/:id", s.plazaPortalPatchListing)
	p.GET("/portal/listings/:id/export", s.plazaPublicPortalExportListing)
	p.GET("/portal/submissions", s.plazaPublicPortalSubmissions)
	p.POST("/portal/submissions", s.plazaPublicPortalCreateSubmission)
	p.POST("/portal/submissions/:id/review", s.plazaPortalReviewSubmission)
	p.POST("/portal/preview-export", s.plazaPublicPortalPreviewExport)
	p.POST("/portal/import", s.plazaPublicPortalImport)
	p.GET("/portal/bots/:agentId/export", s.plazaPublicPortalPreviewExport)
}

func (s *Server) plazaPortalAdmin(c *gin.Context) bool {
	roles := currentRoles(c)
	return hasRole(roles, "admin") || hasRole(roles, "reviewer")
}

func (s *Server) plazaPublicPortalSubmissions(c *gin.Context) {
	if !s.plazaPortalAdmin(c) {
		q := c.Request.URL.Query()
		q.Set("submitterId", currentUserID(c))
		c.Request.URL.RawQuery = q.Encode()
	}
	s.plazaPortalListSubmissions(c)
}

func (s *Server) plazaPublicPortalCreateSubmission(c *gin.Context) {
	body := plazaJSONBody(c)
	if plazaMapString(body["submitter_id"]) == "" {
		body["submitter_id"] = currentUserID(c)
	}
	if plazaMapString(body["submitter_name"]) == "" {
		body["submitter_name"] = currentUsername(c)
	}
	if plazaMapString(body["source_agent_id"]) == "" {
		body["source_agent_id"] = plazaMapString(body["agent_id"])
	}
	if body["package_json"] == nil {
		if agentID := plazaMapString(body["agent_id"]); agentID != "" && s.plazaRejectHiddenPrivateBot(c, agentID) {
			return
		}
		pkg, err := s.plazaBuildPortalPackage(c, plazaMapString(body["agent_id"]), body)
		if err != nil {
			plazaFail(c, 400, err.Error())
			return
		}
		body["package_json"] = pkg
		if plazaMapString(body["name"]) == "" {
			body["name"] = plazaMapString(pkg["metadata"].(map[string]any)["name"])
		}
	}
	raw, _ := json.Marshal(body)
	c.Request.Body = ioNopCloser(raw)
	s.plazaPortalCreateSubmission(c)
}

func (s *Server) plazaPublicPortalDirectPublish(c *gin.Context) {
	body := plazaJSONBody(c)
	if body["package_json"] == nil {
		if agentID := plazaMapString(body["agent_id"]); agentID != "" && s.plazaRejectHiddenPrivateBot(c, agentID) {
			return
		}
		pkg, err := s.plazaBuildPortalPackage(c, plazaMapString(body["agent_id"]), body)
		if err != nil {
			plazaFail(c, 400, err.Error())
			return
		}
		body["package_json"] = pkg
	}
	if plazaMapString(body["publisher_id"]) == "" {
		body["publisher_id"] = currentUserID(c)
		body["publisher_name"] = currentUsername(c)
		body["reviewer_id"] = currentUserID(c)
	}
	if plazaMapString(body["name"]) == "" {
		if meta, ok := body["package_json"].(map[string]any); ok {
			body["name"] = plazaMapString(plazaMap(meta["metadata"])["name"])
		}
	}
	raw, _ := json.Marshal(body)
	c.Request.Body = ioNopCloser(raw)
	s.plazaPortalCreateListing(c)
}

func (s *Server) plazaPublicPortalPreviewExport(c *gin.Context) {
	body := plazaJSONBody(c)
	agentID := firstNonEmpty(plazaMapString(body["agent_id"]), c.Param("agentId"))
	if agentID != "" && s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	pkg, err := s.plazaBuildPortalPackage(c, agentID, body)
	if err != nil {
		plazaFail(c, 400, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"package_json": pkg, "missing_credentials": []any{}})
}

func (s *Server) plazaPublicPortalExportListing(c *gin.Context) {
	s.plazaPortalGetListing(c)
}

func (s *Server) plazaPublicPortalImport(c *gin.Context) {
	body := plazaJSONBody(c)
	pkg := plazaMap(body["package_json"])
	if listingID := plazaMapString(body["listing_id"]); listingID != "" {
		c.Params = append(c.Params, gin.Param{Key: "id", Value: listingID})
		// listing lookup happens below via DB
		var raw []byte
		_ = s.db.Pool.QueryRow(c.Request.Context(), `SELECT package_json FROM cp.plaza_bot_listings WHERE listing_id=$1`, listingID).Scan(&raw)
		_ = json.Unmarshal(raw, &pkg)
	}
	meta := plazaMap(pkg["metadata"])
	name := firstNonEmpty(plazaMapString(body["name_override"]), plazaMapString(body["name"]), plazaMapString(meta["name"]), "导入 Bot")
	id, err := s.plazaCreateManagedAgent(c, name, plazaMapString(meta["description"]), plazaMapString(pkg["system_prompt"]), map[string]any{
		"plaza.visibility": "private", "plaza.owner_id": currentUserID(c),
	})
	if err != nil {
		plazaFail(c, 502, "导入失败")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"agent_id": id, "agent": gin.H{"id": id, "name": name}})
}

func (s *Server) plazaBuildPortalPackage(c *gin.Context, agentID string, body map[string]any) (map[string]any, error) {
	if strings.TrimSpace(agentID) == "" {
		return nil, errString("缺少 agent_id")
	}
	status, catalog, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+agentID, nil)
	if err != nil || status >= 300 {
		return nil, errString("Bot 不存在")
	}
	_, defOut, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+agentID+"/definition", nil)
	agent := plazaMap(catalog["agent"])
	definition := plazaMap(defOut["definition"])
	name := firstNonEmpty(plazaMapString(body["name"]), plazaMapString(agent["displayName"]), plazaMapString(definition["name"]), agentID)
	return map[string]any{
		"format":        "agentscope-bot",
		"system_prompt": plazaMapString(definition["system"]),
		"metadata": map[string]any{
			"name":        name,
			"description": firstNonEmpty(plazaMapString(body["description"]), plazaMapString(agent["description"])),
			"category":    firstNonEmpty(plazaMapString(body["category"]), "通用"),
			"version":     firstNonEmpty(plazaMapString(body["version"]), "1.0.0"),
		},
	}, nil
}

type errString string

func (e errString) Error() string { return string(e) }
