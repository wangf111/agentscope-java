package product

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

func (s *Server) registerPlazaPortalPublic(p *gin.RouterGroup) {
	p.GET("/portal/listings", s.plazaPortalListListings)
	p.POST("/portal/listings", s.plazaPublicPortalAdminCreateListing)
	p.POST("/portal/listings/direct", s.plazaPublicPortalDirectPublish)
	p.GET("/portal/listings/:id", s.plazaPortalGetListing)
	p.PATCH("/portal/listings/:id", s.plazaPublicPortalPatchListing)
	p.GET("/portal/listings/:id/export", s.plazaPublicPortalExportListing)
	p.GET("/portal/submissions", s.plazaPublicPortalSubmissions)
	p.POST("/portal/submissions", s.plazaPublicCreateSubmission)
	p.POST("/portal/submissions/:id/review", s.plazaPublicPortalReviewSubmission)
	p.POST("/portal/preview-export", s.plazaPublicPortalPreviewExport)
	p.POST("/portal/import", s.plazaPublicPortalImport)
	p.GET("/portal/bots/:agentId/export", s.plazaPublicPortalPreviewExport)
}

func (s *Server) plazaPortalAdmin(c *gin.Context) bool {
	roles := currentRoles(c)
	return hasRole(roles, "admin") || hasRole(roles, "reviewer")
}

// plazaPortalSourceAgent 取请求里的源 Bot ID（agent_id 或 source_agent_id）。
func plazaPortalSourceAgent(c *gin.Context, body map[string]any) string {
	return firstNonEmpty(plazaMapString(body["agent_id"]), plazaMapString(body["source_agent_id"]), c.Param("agentId"))
}

// plazaPortalPackageFromBody 只要带了源 Bot，就一律按源 Bot 重新打包（忽略客户端自带 package_json，
// 防止借上传包绕过归属校验或夹带私有数据），并强制校验源 Bot 归属当前用户。
func (s *Server) plazaPortalPackageFromBody(c *gin.Context, body map[string]any) (map[string]any, bool) {
	source := plazaPortalSourceAgent(c, body)
	if source != "" {
		if s.plazaRejectHiddenPrivateBot(c, source) {
			return nil, false
		}
		pkg, err := s.plazaBuildPortalPackage(c, source, body)
		if err != nil {
			plazaFail(c, 400, err.Error())
			return nil, false
		}
		return pkg, true
	}
	if pkg, ok := body["package_json"].(map[string]any); ok {
		return pkg, true
	}
	plazaFail(c, 400, "请选择要保存为模板的本人 Bot")
	return nil, false
}

func plazaRewriteBody(c *gin.Context, body map[string]any) {
	raw, _ := json.Marshal(body)
	c.Request.Body = ioNopCloser(raw)
	c.Request.ContentLength = int64(len(raw))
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
	body["submitter_id"] = currentUserID(c)
	body["submitter_name"] = currentUsername(c)
	body["source_agent_id"] = plazaPortalSourceAgent(c, body)
	pkg, ok := s.plazaPortalPackageFromBody(c, body)
	if !ok {
		return
	}
	body["package_json"] = pkg
	if plazaMapString(body["name"]) == "" {
		body["name"] = plazaMapString(plazaMap(pkg["metadata"])["name"])
	}
	plazaRewriteBody(c, body)
	s.plazaPortalCreateSubmission(c)
}

// plazaPublicPortalDirectPublish 普通登录员工可把自己的私有 Bot 直接保存为已发布模板。
func (s *Server) plazaPublicPortalDirectPublish(c *gin.Context) {
	body := plazaJSONBody(c)
	pkg, ok := s.plazaPortalPackageFromBody(c, body)
	if !ok {
		return
	}
	body["package_json"] = pkg
	body["publisher_id"] = currentUserID(c)
	body["publisher_name"] = currentUsername(c)
	body["reviewer_id"] = ""
	body["public_agent_id"] = ""
	if plazaMapString(body["name"]) == "" {
		body["name"] = plazaMapString(plazaMap(pkg["metadata"])["name"])
	}
	plazaRewriteBody(c, body)
	s.plazaPortalCreateListing(c)
}

func (s *Server) plazaPublicPortalAdminCreateListing(c *gin.Context) {
	if !s.plazaPortalAdmin(c) {
		plazaFail(c, http.StatusForbidden, "仅管理员或审核员可直接创建模板")
		return
	}
	body, ok := plazaUserWriteBody(c)
	if !ok || !s.plazaCheckUserSources(c, body) {
		return
	}
	if source := plazaPortalSourceAgent(c, body); source != "" {
		pkg, err := s.plazaBuildPortalPackage(c, source, body)
		if err != nil {
			plazaFail(c, http.StatusBadRequest, err.Error())
			return
		}
		body["package_json"] = pkg
		if plazaMapString(body["name"]) == "" {
			body["name"] = plazaMapString(plazaMap(pkg["metadata"])["name"])
		}
	}
	body["publisher_id"] = currentUserID(c)
	body["publisher_name"] = currentUsername(c)
	body["reviewer_id"] = ""
	plazaRewriteBody(c, body)
	s.plazaPortalCreateListing(c)
}

func (s *Server) plazaPublicPortalReviewSubmission(c *gin.Context) {
	if !s.plazaPortalAdmin(c) {
		plazaFail(c, http.StatusForbidden, "仅管理员或审核员可审核模板")
		return
	}
	s.plazaPortalReviewSubmission(c)
}

// plazaPublicPortalPatchListing 模板下架/编辑仅作者本人或管理员可操作。
func (s *Server) plazaPublicPortalPatchListing(c *gin.Context) {
	var publisher string
	err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT publisher_id FROM cp.plaza_bot_listings WHERE listing_id=$1`, strings.TrimSpace(c.Param("id"))).Scan(&publisher)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			plazaFail(c, http.StatusNotFound, "模板不存在")
			return
		}
		plazaFail(c, http.StatusInternalServerError, "读取模板失败")
		return
	}
	uid := strings.TrimSpace(currentUserID(c))
	if !s.plazaPortalAdmin(c) && (uid == "" || strings.TrimSpace(publisher) != uid) {
		plazaFail(c, http.StatusForbidden, "只有模板作者或管理员可以修改或下架该模板")
		return
	}
	s.plazaPortalPatchListing(c)
}

func (s *Server) plazaPublicPortalPreviewExport(c *gin.Context) {
	body := plazaJSONBody(c)
	agentID := plazaPortalSourceAgent(c, body)
	if agentID == "" {
		plazaFail(c, 400, "缺少 agent_id")
		return
	}
	if s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	pkg, err := s.plazaBuildPortalPackage(c, agentID, body)
	if err != nil {
		plazaFail(c, 400, err.Error())
		return
	}
	if err := validatePortalPackageMap(pkg); err != nil {
		plazaFail(c, 400, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"package_json": pkg, "missing_credentials": []any{}})
}

func (s *Server) plazaPublicPortalExportListing(c *gin.Context) {
	s.plazaPortalGetListing(c)
}

func plazaPortalPackagePrompt(pkg map[string]any) string {
	cfg := plazaMap(pkg["config"])
	return firstNonEmpty(plazaMapString(cfg["system_prompt"]), plazaMapString(pkg["system_prompt"]))
}

func plazaPortalMapList(v any) []map[string]any {
	out := []map[string]any{}
	items, _ := v.([]any)
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// plazaPublicPortalImport 从模板一键复制为当前用户自己的全新私有 Bot。
func (s *Server) plazaPublicPortalImport(c *gin.Context) {
	body := plazaJSONBody(c)
	pkg := plazaMap(body["package_json"])
	listingID := plazaMapString(body["listing_id"])
	if listingID != "" {
		var raw []byte
		var status string
		err := s.db.Pool.QueryRow(c.Request.Context(), `SELECT package_json, status FROM cp.plaza_bot_listings WHERE listing_id=$1`, listingID).Scan(&raw, &status)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				plazaFail(c, http.StatusNotFound, "模板不存在")
				return
			}
			plazaFail(c, http.StatusInternalServerError, "读取模板失败")
			return
		}
		if status != "published" {
			plazaFail(c, http.StatusNotFound, "模板已下架")
			return
		}
		pkg = map[string]any{}
		_ = json.Unmarshal(raw, &pkg)
	}
	if len(pkg) == 0 {
		plazaFail(c, http.StatusBadRequest, "请提供 listing_id 或模板包内容")
		return
	}
	if listingID == "" {
		raw, err := json.Marshal(pkg)
		if err != nil {
			plazaFail(c, http.StatusBadRequest, "模板包格式无效")
			return
		}
		if err := validatePortalPackageJSON(raw); err != nil {
			plazaFail(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	uid := strings.TrimSpace(currentUserID(c))
	if uid == "" {
		plazaFail(c, http.StatusUnauthorized, "未登录")
		return
	}
	meta := plazaMap(pkg["metadata"])
	cfg := plazaMap(pkg["config"])
	name := firstNonEmpty(plazaMapString(body["name_override"]), plazaMapString(body["name"]), plazaMapString(meta["name"]), "导入 Bot")
	system := plazaPortalPackagePrompt(pkg)
	if system == "" {
		system = "你是" + name + "，请根据用户的要求提供帮助。"
	}
	id, err := s.plazaCreateManagedAgent(c, name, plazaMapString(meta["description"]), system, map[string]any{
		"plaza.visibility": "private", "plaza.owner_id": uid,
	})
	if err != nil {
		plazaFail(c, 502, "导入失败")
		return
	}
	_ = s.plazaKVPut(c.Request.Context(), "private_bot_meta", id, gin.H{"visibility": "private", "owner_id": uid})

	if rules := plazaMapString(cfg["communication_rules"]); rules != "" {
		if err := s.plazaSaveUserBotRules(c, id, rules); err != nil {
			plazaFail(c, 500, "保存沟通规则失败")
			return
		}
	}
	links := []referenceLinkDTO{}
	for _, m := range plazaPortalMapList(cfg["reference_links"]) {
		linkURL := plazaMapString(m["url"])
		if !isSafeReferenceURL(linkURL) {
			continue
		}
		title := plazaMapString(m["title"])
		if title == "" {
			title = linkURL
		}
		links = append(links, referenceLinkDTO{ID: "reflink_" + plazaNewID()[:12], Title: title, URL: linkURL})
	}
	if len(links) > 0 {
		if err := s.saveReferences(c.Request.Context(), uid, id, referencesDTO{Links: links}); err != nil {
			plazaFail(c, 500, "保存参考链接失败")
			return
		}
	}
	if avatar := firstNonEmpty(plazaMapString(cfg["avatar"]), plazaMapString(meta["avatar_url"])); avatar != "" {
		s.plazaSaveBotAvatar(c, id, avatar)
	}
	sessionID, _, _, _ := s.plazaEnsureChat(c, id, name)
	if listingID != "" {
		_, _ = s.db.Pool.Exec(c.Request.Context(), `UPDATE cp.plaza_bot_listings SET install_count = install_count + 1 WHERE listing_id=$1`, listingID)
	}
	connectors := plazaPortalMapList(cfg["required_connectors"])
	c.JSON(http.StatusCreated, gin.H{
		"agent_id": id, "agent": gin.H{"id": id, "name": name, "displayName": name},
		"session_id": sessionID, "required_connectors": connectors, "missing_credentials": []any{},
	})
}

func (s *Server) plazaPortalConnectorHints(c *gin.Context, agentID string) []map[string]any {
	out := []map[string]any{}
	ctx := c.Request.Context()
	if !s.pgTableExists(ctx, "cp.bot_connector_bindings") {
		return out
	}
	rows, err := s.db.Pool.Query(ctx, `SELECT template_id, server_name FROM cp.bot_connector_bindings WHERE agent_id=$1 AND owner_id=$2 AND enabled ORDER BY server_name`, agentID, currentUserID(c))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tpl, name string
		if rows.Scan(&tpl, &name) != nil {
			continue
		}
		out = append(out, map[string]any{"template_id": strings.TrimSpace(tpl), "name": firstNonEmpty(strings.TrimSpace(name), strings.TrimSpace(tpl))})
	}
	return out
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
	uid := currentUserID(c)
	system := plazaMapString(definition["system"])
	rules := plazaMapString(s.plazaUserPref(c, uid, agentID)["rules"])
	refs := s.loadReferences(c.Request.Context(), uid, agentID)
	links := []map[string]any{}
	for _, link := range refs.Links {
		if !isSafeReferenceURL(link.URL) {
			continue
		}
		links = append(links, map[string]any{"title": link.Title, "url": link.URL})
	}
	avatar := s.plazaBotAvatar(c, agentID)
	connectors := s.plazaPortalConnectorHints(c, agentID)
	return map[string]any{
		"schema_version": "agentscope-bot/v1",
		"format":         "agentscope-bot",
		"system_prompt":  system,
		"metadata": map[string]any{
			"name":        name,
			"description": firstNonEmpty(plazaMapString(body["description"]), plazaMapString(agent["description"])),
			"category":    firstNonEmpty(plazaMapString(body["category"]), "通用"),
			"version":     firstNonEmpty(plazaMapString(body["version"]), "1.0.0"),
			"avatar_url":  avatar,
		},
		"config": map[string]any{
			"system_prompt":       system,
			"communication_rules": rules,
			"reference_links":     links,
			"avatar":              avatar,
			"required_connectors": connectors,
			"skills":              []any{},
			"mcp_servers":         []any{},
			"connectors":          connectors,
		},
		"sanitization": map[string]any{
			"stripped_secrets_count": 0,
			"excluded_private_data":  []string{"memory", "chat_history", "sessions", "workspace_files", "reference_documents", "credentials"},
		},
	}, nil
}

type errString string

func (e errString) Error() string { return string(e) }
