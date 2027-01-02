package product

import (
	"bytes"
	"context"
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
		return s.plazaToolUpdateBotRules(c, userID, agentID, isMain, args)
	case "add_bot_preference":
		return s.plazaToolAddBotPreference(c, userID, agentID, isMain, args)
	case "add_bot_reference_link":
		return s.plazaToolAddBotReferenceLink(c, userID, agentID, isMain, args)
	case "list_global_connectors":
		return s.plazaToolListGlobalConnectors(c, userID, args)
	case "get_bot_connector_policy":
		return s.plazaToolGetBotConnectorPolicy(c, userID, agentID, isMain, args)
	case "set_bot_connector_allowlist":
		return s.plazaToolSetBotConnectorAllowlist(c, userID, agentID, isMain, args)
	case "reset_bot_connector_policy":
		return s.plazaToolResetBotConnectorPolicy(c, userID, agentID, isMain, args)
	case "list_bot_connectors":
		return s.plazaToolListBotConnectors(c, userID, agentID, isMain, args)
	case "add_bot_connector_binding":
		return s.plazaToolAddBotConnectorBinding(c, userID, agentID, isMain, args)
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
	if s.plazaRejectHiddenPrivateBot(c, c.Param("agentId")) {
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": s.plazaListRuntimeArtifacts(c, c.Param("agentId"))})
}

func (s *Server) plazaPublicArtifactContent(c *gin.Context) {
	agentID := c.Param("agentId")
	if s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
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

// ---- 一句话建 Bot：目标 Bot 解析、归属校验与配置工具（复用现有存储与连接器逻辑） ----

func plazaToolArgString(args map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := args[key]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func plazaToolArgList(args map[string]any, keys ...string) []string {
	var out []string
	add := func(raw string) {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '，' || r == '、' || r == ';' || r == '；'
		}) {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	for _, key := range keys {
		v, ok := args[key]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case []any:
			for _, item := range t {
				add(fmt.Sprint(item))
			}
		case []string:
			for _, item := range t {
				add(item)
			}
		default:
			add(fmt.Sprint(t))
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

type plazaToolBotRow struct {
	ID     string
	Name   string
	Labels map[string]any
}

func (s *Server) plazaListToolBots(ctx context.Context) ([]plazaToolBotRow, error) {
	rows, err := s.db.Pool.Query(ctx, `SELECT id::text, COALESCE(display_name, ''), COALESCE(labels, '{}'::jsonb) FROM rt.agents WHERE archived_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plazaToolBotRow
	for rows.Next() {
		var row plazaToolBotRow
		var labelsRaw []byte
		if err := rows.Scan(&row.ID, &row.Name, &labelsRaw); err != nil {
			return nil, err
		}
		row.Labels = map[string]any{}
		_ = json.Unmarshal(labelsRaw, &row.Labels)
		out = append(out, row)
	}
	return out, rows.Err()
}

// plazaBotOwnedBy 严格判断 Bot 是否归当前用户所有：私有 Bot 看 plaza.owner_id / private_bot_meta，
// 广场 Bot 看发布者；没有任何归属记录的公共/系统 Bot 一律视为不属于当前用户。
func (s *Server) plazaBotOwnedBy(c *gin.Context, bot plazaToolBotRow, userID string) bool {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return false
	}
	return strings.TrimSpace(s.lookupPlazaBotOwner(c, bot.ID)) == userID
}

// plazaResolveOwnedTargetBot 把工具参数里的 Bot 名称或 ID 解析为 agent id，并严格校验归属。
func (s *Server) plazaResolveOwnedTargetBot(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (plazaToolBotRow, int, error) {
	q := plazaToolArgString(args, "bot", "bot_id", "agent_id")
	bots, err := s.plazaListToolBots(c.Request.Context())
	if err != nil {
		return plazaToolBotRow{}, 500, fmt.Errorf("读取 Bot 列表失败")
	}
	var target *plazaToolBotRow
	if q == "" || q == currentAgentID {
		for i := range bots {
			if bots[i].ID == currentAgentID {
				target = &bots[i]
				break
			}
		}
		if target == nil {
			return plazaToolBotRow{}, 404, fmt.Errorf("当前 Bot 不存在")
		}
	} else {
		for i := range bots {
			if bots[i].ID == q {
				target = &bots[i]
				break
			}
		}
		if target == nil {
			var named []int
			for i := range bots {
				if strings.TrimSpace(bots[i].Name) == q {
					named = append(named, i)
				}
			}
			if len(named) == 0 {
				lower := strings.ToLower(q)
				for i := range bots {
					if strings.Contains(strings.ToLower(bots[i].Name), lower) {
						named = append(named, i)
					}
				}
			}
			var owned []int
			for _, i := range named {
				if s.plazaBotOwnedBy(c, bots[i], userID) {
					owned = append(owned, i)
				}
			}
			switch {
			case len(named) == 0:
				return plazaToolBotRow{}, 404, fmt.Errorf("未找到 Bot：%s", q)
			case len(owned) == 1:
				target = &bots[owned[0]]
			case len(owned) > 1:
				return plazaToolBotRow{}, 409, fmt.Errorf("存在多个同名 Bot「%s」，请使用 create_bot 返回的 Bot id", q)
			default:
				return plazaToolBotRow{}, 403, fmt.Errorf("只能配置本人拥有的 Bot：%s", q)
			}
		}
	}
	if !s.plazaBotOwnedBy(c, *target, userID) {
		return plazaToolBotRow{}, 403, fmt.Errorf("只能配置本人拥有的 Bot")
	}
	if !isMain && target.ID != currentAgentID {
		return plazaToolBotRow{}, 403, fmt.Errorf("当前 Bot 会话只能配置本 Bot，配置其他 Bot 请在主 Bot 会话中进行")
	}
	return *target, 200, nil
}

// plazaConnectorResourceOwner 返回连接器策略/绑定使用的资源 owner（与运行时 session.agentOwnerId 一致）。
func (s *Server) plazaConnectorResourceOwner(ctx context.Context, agentID string) string {
	var owner string
	if err := s.db.Pool.QueryRow(ctx, `SELECT COALESCE(owner_ref, '') FROM rt.agents WHERE id::text = $1 LIMIT 1`, agentID).Scan(&owner); err == nil && strings.TrimSpace(owner) != "" {
		return strings.TrimSpace(owner)
	}
	if err := s.db.Pool.QueryRow(ctx, `SELECT owner_id FROM cp.agents WHERE agent_id = $1 LIMIT 1`, agentID).Scan(&owner); err == nil {
		return strings.TrimSpace(owner)
	}
	return ""
}

func (s *Server) plazaToolUpdateBotRules(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	rules := ""
	if v, ok := args["rules"]; ok && v != nil {
		rules = strings.TrimSpace(fmt.Sprint(v))
		if rules == "<nil>" {
			rules = ""
		}
	}
	_, err = s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, rules, updated_at)
		VALUES ($1,$2,$3,NOW())
		ON CONFLICT (user_id, agent_id) DO UPDATE SET rules=EXCLUDED.rules, updated_at=NOW()`,
		userID, target.ID, rules)
	if err != nil {
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "rules": rules}, 200, nil
}

func (s *Server) plazaToolAddBotPreference(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	content := plazaToolArgString(args, "content", "preference")
	if content == "" {
		return nil, 400, fmt.Errorf("偏好内容不能为空")
	}
	ctx := c.Request.Context()
	var raw []byte
	_ = s.db.Pool.QueryRow(ctx, `SELECT COALESCE(preferences_json, '[]'::jsonb) FROM cp.plaza_user_bot_prefs WHERE user_id=$1 AND agent_id=$2`, userID, target.ID).Scan(&raw)
	existing := parsePreferenceItemsFromRaw(raw)
	merged := append([]string{}, existing...)
	dup := false
	for _, item := range existing {
		if item == content {
			dup = true
			break
		}
	}
	if !dup {
		merged = append(merged, content)
	}
	var next []byte
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "{") {
		obj := map[string]any{}
		_ = json.Unmarshal(raw, &obj)
		obj["items"] = merged
		next, _ = json.Marshal(obj)
	} else {
		next, _ = json.Marshal(merged)
	}
	_, err = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, preferences_json, updated_at)
		VALUES ($1,$2,$3,NOW())
		ON CONFLICT (user_id, agent_id) DO UPDATE SET preferences_json=EXCLUDED.preferences_json, updated_at=NOW()`,
		userID, target.ID, string(next))
	if err != nil {
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "preferences": merged}, 200, nil
}

func (s *Server) plazaToolAddBotReferenceLink(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	linkURL := plazaToolArgString(args, "url", "link")
	if !isSafeReferenceURL(linkURL) {
		return nil, 400, fmt.Errorf("请输入以 http:// 或 https:// 开头的链接")
	}
	title := plazaToolArgString(args, "title")
	if title == "" {
		title = linkURL
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	ctx := c.Request.Context()
	refs := s.loadReferences(ctx, userID, target.ID)
	for _, link := range refs.Links {
		if link.URL == linkURL {
			return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "link": link, "duplicate": true}, 200, nil
		}
	}
	item := referenceLinkDTO{ID: "reflink_" + plazaNewID()[:12], Title: title, URL: linkURL}
	refs.Links = append(refs.Links, item)
	if err := s.saveReferences(ctx, userID, target.ID, refs); err != nil {
		return nil, 500, fmt.Errorf("保存失败")
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "link": item}, 200, nil
}

func (s *Server) plazaToolListGlobalConnectors(c *gin.Context, userID string, args map[string]any) (gin.H, int, error) {
	scope := strings.ToLower(plazaToolArgString(args, "scope"))
	if scope == "" {
		scope = "all"
	}
	if scope != "all" && scope != globalConnectorScopeOrg && scope != globalConnectorScopePersonal {
		return nil, 400, fmt.Errorf("scope must be all, org, or personal")
	}
	rows, err := s.loadVisibleGlobalConnectors(c.Request.Context(), userID, scope, false)
	if err != nil {
		return nil, 500, err
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{
			"id":          row.ConnectorID,
			"name":        firstNonEmpty(row.DisplayName, row.ServerName, row.Template.Name),
			"scope":       row.Scope,
			"enabled":     row.Enabled,
			"template_id": row.TemplateID,
		})
	}
	return gin.H{"ok": true, "scope": scope, "total": len(items), "items": items}, 200, nil
}

func plazaConnectorLabel(row globalConnectorRow) string {
	return firstNonEmpty(row.DisplayName, row.ServerName, row.Template.Name)
}

func (s *Server) plazaMatchVisibleConnector(c *gin.Context, userID, want string) (globalConnectorRow, bool, error) {
	rows, err := s.loadVisibleGlobalConnectors(c.Request.Context(), userID, "all", false)
	if err != nil {
		return globalConnectorRow{}, false, err
	}
	want = strings.TrimSpace(want)
	for _, row := range rows {
		if row.ConnectorID == want {
			return row, true, nil
		}
	}
	for _, row := range rows {
		if strings.TrimSpace(plazaConnectorLabel(row)) == want || strings.TrimSpace(row.Template.Name) == want {
			return row, true, nil
		}
	}
	lower := strings.ToLower(want)
	var fuzzy []globalConnectorRow
	for _, row := range rows {
		if lower != "" && (strings.Contains(strings.ToLower(plazaConnectorLabel(row)), lower) || strings.Contains(strings.ToLower(row.Template.Name), lower)) {
			fuzzy = append(fuzzy, row)
		}
	}
	if len(fuzzy) == 1 {
		return fuzzy[0], true, nil
	}
	return globalConnectorRow{}, false, nil
}

func (s *Server) plazaToolGetBotConnectorPolicy(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	owner := s.plazaConnectorResourceOwner(c.Request.Context(), target.ID)
	policy, err := s.loadBotConnectorPolicy(c.Request.Context(), owner, target.ID)
	if err != nil {
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "policy": gin.H{"mode": policy.Mode, "allowedConnectorIds": policy.AllowedConnectorIDs}}, 200, nil
}

func (s *Server) plazaSaveBotConnectorPolicy(c *gin.Context, userID, agentID, mode string, allowed []string) error {
	owner := s.plazaConnectorResourceOwner(c.Request.Context(), agentID)
	if allowed == nil {
		allowed = []string{}
	}
	allowedJSON, _ := json.Marshal(allowed)
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO cp.bot_connector_policies (owner_id, agent_id, mode, allowed_connector_ids_json, updated_by, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (owner_id, agent_id) DO UPDATE SET
		   mode = EXCLUDED.mode,
		   allowed_connector_ids_json = EXCLUDED.allowed_connector_ids_json,
		   updated_by = EXCLUDED.updated_by,
		   updated_at = EXCLUDED.updated_at`,
		owner, agentID, mode, string(allowedJSON), userID, nowMillis())
	return err
}

func (s *Server) plazaToolSetBotConnectorAllowlist(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	wanted := plazaToolArgList(args, "connectors", "connector_ids", "connector")
	if len(wanted) == 0 {
		return nil, 400, fmt.Errorf("请至少指定 1 个允许的连接器")
	}
	allowed := []string{}
	names := []string{}
	seen := map[string]bool{}
	for _, w := range wanted {
		hit, ok, err := s.plazaMatchVisibleConnector(c, userID, w)
		if err != nil {
			return nil, 500, err
		}
		if !ok {
			return nil, 404, fmt.Errorf("未找到连接器：%s", w)
		}
		if !seen[hit.ConnectorID] {
			seen[hit.ConnectorID] = true
			allowed = append(allowed, hit.ConnectorID)
			names = append(names, plazaConnectorLabel(hit))
		}
	}
	if err := s.plazaSaveBotConnectorPolicy(c, userID, target.ID, botConnectorPolicyAllowlist, allowed); err != nil {
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "mode": botConnectorPolicyAllowlist, "allowed_ids": allowed, "connectors": names}, 200, nil
}

func (s *Server) plazaToolResetBotConnectorPolicy(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	if err := s.plazaSaveBotConnectorPolicy(c, userID, target.ID, botConnectorPolicyInheritAll, []string{}); err != nil {
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "mode": botConnectorPolicyInheritAll, "allowed_ids": []string{}}, 200, nil
}

func (s *Server) plazaToolListBotConnectors(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	ctx := c.Request.Context()
	owner := s.plazaConnectorResourceOwner(ctx, target.ID)
	policy, err := s.loadBotConnectorPolicy(ctx, owner, target.ID)
	if err != nil {
		return nil, 500, err
	}
	bindings, err := s.loadBotConnectorBindings(ctx, owner, target.ID, false)
	if err != nil {
		return nil, 500, err
	}
	bindingItems := make([]gin.H, 0, len(bindings))
	for _, b := range bindings {
		bindingItems = append(bindingItems, gin.H{"binding_id": b.BindingID, "template_id": b.TemplateID, "server_name": b.ServerName, "enabled": b.Enabled})
	}
	candidates, _, err := s.loadCandidateGlobalConnectorsForBot(ctx, owner, target.ID, userID)
	if err != nil {
		return nil, 500, err
	}
	effective := filterGlobalConnectorsByPolicy(candidates, policy)
	effectiveItems := make([]gin.H, 0, len(effective))
	for _, row := range effective {
		effectiveItems = append(effectiveItems, gin.H{"id": row.ConnectorID, "name": plazaConnectorLabel(row), "scope": row.Scope})
	}
	return gin.H{
		"ok": true, "agent_id": target.ID, "name": target.Name,
		"policy":               gin.H{"mode": policy.Mode, "allowedConnectorIds": policy.AllowedConnectorIDs},
		"bindings":             bindingItems,
		"effective_connectors": effectiveItems,
	}, 200, nil
}

func (s *Server) plazaToolAddBotConnectorBinding(c *gin.Context, userID, currentAgentID string, isMain bool, args map[string]any) (gin.H, int, error) {
	target, status, err := s.plazaResolveOwnedTargetBot(c, userID, currentAgentID, isMain, args)
	if err != nil {
		return nil, status, err
	}
	want := plazaToolArgString(args, "template", "template_id", "connector")
	if want == "" {
		return nil, 400, fmt.Errorf("templateId is required")
	}
	ctx := c.Request.Context()
	tpl, err := s.loadConnectorTemplate(ctx, want)
	if err != nil {
		rows, lerr := s.db.Pool.Query(ctx, `SELECT template_id FROM cp.connector_templates WHERE name = $1 AND published = TRUE`, want)
		var ids []string
		if lerr == nil {
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			rows.Close()
		}
		if len(ids) == 0 {
			if hit, ok, merr := s.plazaMatchVisibleConnector(c, userID, want); merr == nil && ok {
				ids = append(ids, hit.TemplateID)
			}
		}
		if len(ids) != 1 {
			return nil, 404, fmt.Errorf("未找到连接器模板：%s", want)
		}
		tpl, err = s.loadConnectorTemplate(ctx, ids[0])
		if err != nil {
			return nil, 404, fmt.Errorf("未找到连接器模板：%s", want)
		}
	}
	if !tpl.Published && !hasRole(currentRoles(c), "admin") {
		return nil, 404, fmt.Errorf("未找到连接器模板：%s", want)
	}
	owner := s.plazaConnectorResourceOwner(ctx, target.ID)
	serverName := plazaToolArgString(args, "server_name")
	if serverName == "" {
		serverName, err = s.pickUniqueServerName(ctx, owner, target.ID, defaultServerNameFromTemplate(tpl.TemplateID))
		if err != nil {
			return nil, 500, err
		}
	}
	if err := validateConnectorServerName(serverName); err != nil {
		return nil, 400, err
	}
	params, secrets := splitConnectorInputs(tpl.ParamsSchema, nil, nil, nil, nil, nil)
	if _, err := renderConnectorSpec(tpl, serverName, params, secrets); err != nil {
		return nil, 400, err
	}
	ciphertext, err := s.encryptConnectorSecrets(secrets)
	if err != nil {
		return nil, 500, fmt.Errorf("failed to encrypt connector secrets")
	}
	paramsJSON, _ := json.Marshal(params)
	bindingID := shortID("bcb_")
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.bot_connector_bindings (
			binding_id, owner_id, agent_id, template_id, server_name, enabled,
			params_json, secrets_ciphertext, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		bindingID, owner, target.ID, tpl.TemplateID, serverName, true,
		string(paramsJSON), ciphertext, nowMillis(), nowMillis())
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, 409, fmt.Errorf("connector serverName already exists on this bot")
		}
		return nil, 500, err
	}
	return gin.H{"ok": true, "agent_id": target.ID, "name": target.Name, "binding": gin.H{"binding_id": bindingID, "template_id": tpl.TemplateID, "server_name": serverName, "enabled": true}}, 200, nil
}
