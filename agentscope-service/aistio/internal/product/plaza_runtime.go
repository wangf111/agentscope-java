package product

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

func (s *Server) plazaResolveSessionUser(c *gin.Context, sessionID string) (string, string, error) {
	sess, err := s.loadSession(c.Request.Context(), sessionID)
	if err != nil {
		return "", "", err
	}
	uid := s.resolveSessionHumanUserID(c.Request.Context(), sess)
	if uid == "" || strings.HasPrefix(uid, "namespace:") {
		if sess.OwnerID != "" && !strings.HasPrefix(sess.OwnerID, "namespace:") {
			uid = sess.OwnerID
		}
	}
	if uid == "" || strings.HasPrefix(uid, "namespace:") {
		return "", "", fmt.Errorf("无法确定会话所属用户")
	}
	return uid, sess.AgentID, nil
}

func (s *Server) plazaMintUserToken(c *gin.Context, userID string) (string, error) {
	var username, rolesCSV string
	var version int64
	err := s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT username, roles_csv, auth_version FROM users WHERE user_id=$1`, userID).Scan(&username, &rolesCSV, &version)
	if err != nil {
		return "", err
	}
	return issueAccountToken(s.cfg.JWTSecret, userID, username, splitRoles(rolesCSV), version)
}

func (s *Server) plazaInternalCreateBot(c *gin.Context) {
	var body struct {
		SessionID    string `json:"sessionId"`
		Name         string `json:"name"`
		Description  string `json:"description"`
		SystemPrompt string `json:"systemPrompt"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.Name) == "" || strings.TrimSpace(body.SessionID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": "缺少 sessionId 或名称"})
		return
	}
	uid, _, err := s.plazaResolveSessionUser(c, body.SessionID)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": err.Error()})
		return
	}
	token, err := s.plazaMintUserToken(c, uid)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": "无法签发用户凭证"})
		return
	}
	c.Request.Header.Set("Authorization", "Bearer "+token)
	c.Set(ctxUserID, uid)
	id, err := s.plazaCreateManagedAgent(c, body.Name, body.Description, body.SystemPrompt, map[string]any{
		"plaza.visibility": "private", "plaza.owner_id": uid,
	})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"ok": false, "error": "创建 Bot 失败"})
		return
	}
	_ = s.plazaKVPut(c.Request.Context(), "private_bot_meta", id, gin.H{"visibility": "private", "owner_id": uid})
	c.JSON(http.StatusOK, gin.H{"ok": true, "bot": gin.H{"id": id, "name": body.Name, "description": body.Description}})
}

func (s *Server) plazaInternalEvaluateToolApproval(c *gin.Context) {
	var req evaluateToolApprovalReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.SessionID) != "" {
		if uid, agentID, err := s.plazaResolveSessionUser(c, req.SessionID); err == nil {
			req.UserID = uid
			c.Request.Header.Set("X-Builder-Internal-User", uid)
			primary := s.plazaKVGet(c.Request.Context(), "user_primary_bot", uid)
			req.IsMainBot = fmt.Sprint(primary["primary_bot_id"]) == agentID
			owner := s.plazaKVGet(c.Request.Context(), "private_bot_meta", agentID)
			req.IsBotOwner = fmt.Sprint(owner["owner_id"]) == uid || req.IsMainBot
		}
	}
	raw, _ := json.Marshal(req)
	c.Request.Body = http.NoBody
	c.Request.ContentLength = int64(len(raw))
	c.Request.Body = ioNopCloser(raw)
	s.internalEvaluateToolApproval(c)
}

func (s *Server) plazaInternalMainBotToolExecute(c *gin.Context) {
	var body struct {
		SessionID string         `json:"sessionId"`
		ToolName  string         `json:"toolName"`
		Args      map[string]any `json:"args"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.SessionID == "" || body.ToolName == "" {
		c.JSON(http.StatusBadRequest, gin.H{"ok": false, "error": "缺少 sessionId 或 toolName"})
		return
	}
	uid, agentID, err := s.plazaResolveSessionUser(c, body.SessionID)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": err.Error()})
		return
	}
	primary := s.plazaKVGet(c.Request.Context(), "user_primary_bot", uid)
	isMain := fmt.Sprint(primary["primary_bot_id"]) == agentID
	owner := s.plazaKVGet(c.Request.Context(), "private_bot_meta", agentID)
	isOwner := fmt.Sprint(owner["owner_id"]) == uid || isMain
	if body.ToolName == "save_bot_persona" {
		if !s.canManageBotPersona(c.Request.Context(), uid, isMain, isOwner) {
			c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": "人设只能由主人在 Bot Client 里修改。"})
			return
		}
	} else if !ownerMayTrainCurrentBot(isMain, isOwner, body.ToolName) {
		c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": ownerTrainDenyReason(isOwner, body.ToolName)})
		return
	}
	token, err := s.plazaMintUserToken(c, uid)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"ok": false, "error": "当前用户会话凭证已过期"})
		return
	}
	c.Request.Header.Set("Authorization", "Bearer "+token)
	c.Set(ctxUserID, uid)
	result, status, execErr := s.plazaExecuteMainBotToolWithScope(c, uid, agentID, isMain, body.ToolName, body.Args)
	if execErr != nil {
		c.JSON(status, gin.H{"ok": false, "error": execErr.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (s *Server) plazaExecuteMainBotTool(c *gin.Context, userID, agentID, tool string, args map[string]any) (gin.H, int, error) {
	return s.plazaExecuteMainBotToolWithScope(c, userID, agentID, true, tool, args)
}

func (s *Server) plazaExecuteMainBotToolWithScope(c *gin.Context, userID, agentID string, isMain bool, tool string, args map[string]any) (gin.H, int, error) {
	if args == nil {
		args = map[string]any{}
	}
	target := firstNonEmpty(fmt.Sprint(args["bot"]), agentID)
	switch tool {
	case "get_bot_detail":
		c.Params = gin.Params{{Key: "agentId", Value: target}}
		status, catalog, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+target, nil)
		if err != nil || status >= 300 {
			return nil, 404, fmt.Errorf("Bot 不存在")
		}
		_, defOut, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+target+"/definition", nil)
		agent, _ := catalog["agent"].(map[string]any)
		definition, _ := defOut["definition"].(map[string]any)
		return gin.H{"ok": true, "agent_id": target, "name": agent["displayName"], "system_prompt": definition["system"]}, 200, nil
	case "rename_bot":
		_, catalog, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+target, nil)
		agent, _ := catalog["agent"].(map[string]any)
		_, _, _ = s.plazaV1(c, http.MethodPatch, "/api/v1/agents/"+target, gin.H{"displayName": args["new_name"], "version": agent["version"]})
		return gin.H{"ok": true, "agent_id": target, "name": args["new_name"]}, 200, nil
	case "delete_bot":
		c.Params = gin.Params{{Key: "agentId", Value: target}}
		s.plazaPublicDeleteBot(c)
		return gin.H{"ok": true, "deleted_agent_id": target}, 200, nil
	case "set_primary_bot":
		_ = s.plazaKVPut(c.Request.Context(), "user_primary_bot", userID, gin.H{"primary_bot_id": target, "owner_id": userID})
		return gin.H{"ok": true, "primary_bot_id": target}, 200, nil
	case "save_bot_persona":
		system := strings.TrimSpace(fmt.Sprint(args["system"]))
		if system == "" {
			return nil, 400, fmt.Errorf("人设不能为空")
		}
		_, defOut, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+agentID+"/definition", nil)
		definition, _ := defOut["definition"].(map[string]any)
		definition["system"] = system
		if desc := strings.TrimSpace(fmt.Sprint(args["description"])); desc != "" && desc != "<nil>" {
			definition["description"] = desc
		}
		status, _, err := s.plazaV1(c, http.MethodPatch, "/api/v1/agents/"+agentID+"/definition", definition)
		if err != nil || status >= 300 {
			return nil, 502, fmt.Errorf("保存人设失败")
		}
		return gin.H{"ok": true}, 200, nil
	case "update_bot_rules":
		_, err := s.db.Pool.Exec(c.Request.Context(), `
			INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, rules, updated_at)
			VALUES ($1,$2,$3,NOW())
			ON CONFLICT (user_id, agent_id) DO UPDATE SET rules=EXCLUDED.rules, updated_at=NOW()`,
			userID, target, fmt.Sprint(args["rules"]))
		if err != nil {
			return nil, 500, err
		}
		return gin.H{"ok": true}, 200, nil
	default:
		if isScheduleTool(tool) {
			return s.plazaExecuteScheduleTool(c, userID, agentID, isMain, tool, args)
		}
		return nil, http.StatusNotImplemented, fmt.Errorf("暂不支持管理工具：%s", tool)
	}
}

func (s *Server) plazaRuntimeSession(c *gin.Context, agentID string) (runtimeID, ownerID string, err error) {
	_, _, runtimeID, err = s.plazaEnsureChat(c, agentID, agentID)
	if err != nil {
		return "", "", err
	}
	runtimeID = strings.TrimSpace(runtimeID)
	if runtimeID == "" || runtimeID == "<nil>" {
		return "", "", fmt.Errorf("runtime session missing")
	}
	sess, loadErr := s.loadSession(c.Request.Context(), runtimeID)
	if loadErr != nil {
		return runtimeID, "namespace:default:default", nil
	}
	return runtimeID, sess.OwnerID, nil
}

func (s *Server) plazaPublicToolConfirmation(c *gin.Context) {
	agentID := c.Param("agentId")
	var body struct {
		ToolUseID   string `json:"tool_use_id"`
		ToolUseID2  string `json:"toolUseId"`
		Allow       *bool  `json:"allow"`
		DenyMessage string `json:"denyMessage"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		plazaFail(c, 400, "确认内容无效")
		return
	}
	toolUseID := strings.TrimSpace(body.ToolUseID)
	if toolUseID == "" {
		toolUseID = strings.TrimSpace(body.ToolUseID2)
	}
	if toolUseID == "" || body.Allow == nil {
		plazaFail(c, 400, "缺少 tool_use_id 或 allow")
		return
	}
	runtimeID, ownerID, err := s.plazaRuntimeSession(c, agentID)
	if err != nil {
		plazaFail(c, 404, "会话不存在")
		return
	}
	if strings.TrimSpace(s.cfg.DataURL) == "" {
		plazaFail(c, 503, "运行面不可用")
		return
	}
	payload := map[string]any{
		"events": []map[string]any{{
			"type": "user.tool_confirmation",
			"payload": map[string]any{
				"tool_use_id": toolUseID,
				"allow":       *body.Allow,
				"denyMessage": body.DenyMessage,
			},
		}},
	}
	raw, _ := json.Marshal(payload)
	endpoint := strings.TrimRight(s.cfg.DataURL, "/") + "/api/sessions/" + url.PathEscape(runtimeID) + "/events"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		plazaFail(c, 500, "提交确认失败")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	req.Header.Set("X-Builder-Internal-User", ownerID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		plazaFail(c, 502, "提交确认失败")
		return
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 300 {
		plazaFail(c, resp.StatusCode, strings.TrimSpace(string(respBody)))
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "tool_use_id": toolUseID, "allow": *body.Allow})
}

func (s *Server) plazaListRuntimeArtifacts(c *gin.Context, agentID string) []any {
	runtimeID, _, err := s.plazaRuntimeSession(c, agentID)
	if err != nil || strings.TrimSpace(s.cfg.DataURL) == "" {
		return []any{}
	}
	endpoint := strings.TrimRight(s.cfg.DataURL, "/") + "/api/internal/sessions/" + url.PathEscape(runtimeID) + "/workspace-files"
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		return []any{}
	}
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return []any{}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return []any{}
	}
	var out struct {
		Items []any `json:"items"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil || out.Items == nil {
		return []any{}
	}
	return out.Items
}

func (s *Server) plazaPublicArtifacts(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": s.plazaListRuntimeArtifacts(c, c.Param("agentId"))})
}

func (s *Server) plazaPublicArtifactContent(c *gin.Context) {
	agentID := c.Param("agentId")
	rel := strings.TrimSpace(c.Query("path"))
	if rel == "" {
		plazaFail(c, 400, "缺少文件路径")
		return
	}
	runtimeID, _, err := s.plazaRuntimeSession(c, agentID)
	if err != nil || strings.TrimSpace(s.cfg.DataURL) == "" {
		plazaFail(c, 404, "产物不存在")
		return
	}
	endpoint := strings.TrimRight(s.cfg.DataURL, "/") + "/api/internal/sessions/" + url.PathEscape(runtimeID) +
		"/workspace-files/content?path=" + url.QueryEscape(rel)
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		plazaFail(c, 500, "读取产物失败")
		return
	}
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		plazaFail(c, 502, "读取产物失败")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		plazaFail(c, 404, "产物不存在")
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Header("Content-Type", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		c.Header("Content-Disposition", cd)
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, resp.Body)
}
