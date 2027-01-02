package product

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	plazaTenant    = "default"
	plazaNamespace = "default"
)

// RequireBuilderControlURL returns the explicitly configured control-plane URL.
// Missing, blank, or non-http(s) values are rejected. There is no default address.
func RequireBuilderControlURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv("BUILDER_CONTROL_URL"))
	if raw == "" {
		return "", fmt.Errorf("BUILDER_CONTROL_URL must be set explicitly to an http(s) URL")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("BUILDER_CONTROL_URL must be a valid http(s) URL")
	}
	return strings.TrimRight(raw, "/"), nil
}

func (s *Server) plazaControlURL() (string, error) {
	return RequireBuilderControlURL()
}

func (s *Server) plazaV1(c *gin.Context, method, path string, body any) (int, map[string]any, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	controlURL, err := s.plazaControlURL()
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), method, controlURL+path, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+plazaBearer(c))
	req.Header.Set("x-agentscope-tenant", plazaTenant)
	req.Header.Set("x-agentscope-namespace", plazaNamespace)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return resp.StatusCode, out, nil
}

func (s *Server) plazaKVGet(ctx context.Context, ns, key string) map[string]any {
	var raw []byte
	err := s.db.Pool.QueryRow(ctx, `SELECT value_json FROM cp.plaza_kv WHERE ns=$1 AND key=$2`, ns, key).Scan(&raw)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *Server) plazaKVPut(ctx context.Context, ns, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.Pool.Exec(ctx, `
		INSERT INTO cp.plaza_kv(ns, key, value_json, updated_at) VALUES ($1,$2,$3,NOW())
		ON CONFLICT (ns, key) DO UPDATE SET value_json=EXCLUDED.value_json, updated_at=NOW()`, ns, key, raw)
	return err
}

func (s *Server) plazaPublicAuthConfig(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"allowLocalRegister": true,
		"ssoEnabled":         plazaSSOConfigured(),
	})
}

func (s *Server) plazaPublicRegister(c *gin.Context) {
	var req struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Username) == "" || strings.TrimSpace(req.Password) == "" {
		plazaFail(c, 400, "用户名和密码不能为空")
		return
	}
	adminUser := envOr("JAVA_ADMIN_USERNAME", "admin")
	adminPass := envOr("JAVA_ADMIN_PASSWORD", "admin")
	adminToken, err := s.plazaLoginToken(c.Request.Context(), adminUser, adminPass)
	if err != nil {
		plazaFail(c, 500, "注册失败")
		return
	}
	createBody, _ := json.Marshal(gin.H{"username": req.Username, "password": req.Password, "roles": []string{"user"}})
	controlURL, err := s.plazaControlURL()
	if err != nil {
		plazaFail(c, 500, "注册失败")
		return
	}
	httpReq, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, controlURL+"/api/admin/users", bytes.NewReader(createBody))
	httpReq.Header.Set("Authorization", "Bearer "+adminToken)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		plazaFail(c, 500, "注册失败")
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		plazaFail(c, resp.StatusCode, "注册失败")
		return
	}
	token, userID, username, roles, err := s.plazaLoginFull(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		plazaFail(c, 400, "注册失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id": userID, "username": username, "display_name": firstNonEmpty(req.DisplayName, username),
		"roles": roles, "token": token,
	})
}

func (s *Server) plazaLoginToken(ctx context.Context, username, password string) (string, error) {
	token, _, _, _, err := s.plazaLoginFull(ctx, username, password)
	return token, err
}

func (s *Server) plazaLoginFull(ctx context.Context, username, password string) (string, string, string, []string, error) {
	body, _ := json.Marshal(gin.H{"username": username, "password": password})
	controlURL, err := s.plazaControlURL()
	if err != nil {
		return "", "", "", nil, err
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, controlURL+"/api/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", "", nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Token    string   `json:"token"`
		UserID   string   `json:"userId"`
		Username string   `json:"username"`
		Roles    []string `json:"roles"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode >= 300 || out.Token == "" {
		return "", "", "", nil, fmt.Errorf("login failed")
	}
	return out.Token, out.UserID, out.Username, out.Roles, nil
}

func (s *Server) PlazaBotHiddenFromUser(ctx context.Context, agentID, userID string) bool {
	return plazaBotHiddenFrom(s.plazaLoadBotVisibility(ctx), agentID, userID)
}

func labelFlagTrue(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.EqualFold(strings.TrimSpace(t), "true")
	default:
		return false
	}
}

// plazaFindOwnedPersonalPrimary 查找当前用户已有的个人主 Bot，避免重复创建「我的工作助手」。
func (s *Server) plazaFindOwnedPersonalPrimary(ctx context.Context, uid string) string {
	uid = strings.TrimSpace(uid)
	if uid == "" || s.db == nil || s.db.Pool == nil || !s.pgTableExists(ctx, "rt.agents") || !s.pgColumnExists(ctx, "rt", "agents", "labels") {
		return ""
	}
	rows, err := s.db.Pool.Query(ctx, `SELECT id::text, COALESCE(labels, '{}'::jsonb) FROM rt.agents WHERE status <> 'archived'`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	ownership := s.plazaLoadBotVisibility(ctx)
	for rows.Next() {
		var id string
		var raw []byte
		if rows.Scan(&id, &raw) != nil {
			continue
		}
		var labels map[string]any
		_ = json.Unmarshal(raw, &labels)
		if !labelFlagTrue(labels["plaza.personal_primary"]) {
			continue
		}
		if plazaBotHiddenFrom(ownership, id, uid) {
			continue
		}
		return strings.TrimSpace(id)
	}
	return ""
}

func (s *Server) plazaPublicMe(c *gin.Context) {
	user := s.plazaEnsurePrimary(c)
	c.JSON(http.StatusOK, user)
}

func (s *Server) plazaEnsurePrimary(c *gin.Context) gin.H {
	uid := currentUserID(c)
	username := currentUsername(c)
	roles := currentRoles(c)
	primary := s.plazaKVGet(c.Request.Context(), "user_primary_bot", uid)
	primaryID, _ := primary["primary_bot_id"].(string)
	if primaryID != "" && plazaBotHiddenFrom(s.plazaLoadBotVisibility(c.Request.Context()), primaryID, uid) {
		primaryID = ""
	}
	if primaryID == "" {
		if reused := s.plazaFindOwnedPersonalPrimary(c.Request.Context(), uid); reused != "" {
			primaryID = reused
			_ = s.plazaKVPut(c.Request.Context(), "user_primary_bot", uid, gin.H{"primary_bot_id": primaryID, "owner_id": uid})
		}
	}
	if primaryID == "" {
		created, err := s.plazaCreateManagedAgent(c, "我的工作助手", "个人专属主 Bot，仅本人可见，支持自由改名与配置", "你是用户的个人专属工作助手，负责理解目标、协调其他助手，并先给出清晰结论。", map[string]any{
			"plaza.visibility": "private", "plaza.owner_id": uid, "plaza.personal_primary": "true",
		})
		if err == nil {
			primaryID = created
			_ = s.plazaKVPut(c.Request.Context(), "user_primary_bot", uid, gin.H{"primary_bot_id": primaryID, "owner_id": uid})
			_ = s.plazaKVPut(c.Request.Context(), "private_bot_meta", primaryID, gin.H{"visibility": "private", "owner_id": uid, "is_personal_primary": true})
		}
	}
	return gin.H{
		"id": uid, "username": username, "display_name": username, "roles": roles,
		"primary_bot_id": primaryID, "token": plazaBearer(c),
		"is_platform_admin": hasRole(roles, "admin"),
	}
}

func (s *Server) plazaCreateManagedAgent(c *gin.Context, name, description, system string, labels map[string]any) (string, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		key = "bot"
	}
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/agents", gin.H{
		"tenant": plazaTenant, "namespace": plazaNamespace,
		"agentKey":    fmt.Sprintf("bot-%s", strings.ReplaceAll(uuid.NewString(), "-", "")[:8]),
		"displayName": name, "description": description, "ownerType": "user",
		"labels": labels, "binding": gin.H{"kind": "managed", "priority": 100},
		"definition": gin.H{"name": name, "description": description, "system": system, "maxIters": 20},
	})
	if err != nil {
		return "", err
	}
	if status >= 300 {
		return "", fmt.Errorf("create agent failed")
	}
	agent, _ := out["agent"].(map[string]any)
	id, _ := agent["id"].(string)
	if id == "" {
		return "", fmt.Errorf("missing agent id")
	}
	return id, nil
}

func (s *Server) plazaEnsureChat(c *gin.Context, agentID, title string) (sessionID, chatID, runtimeID string, err error) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/chats?tenant="+plazaTenant+"&namespace="+plazaNamespace, nil)
	if err != nil {
		return "", "", "", err
	}
	if status < 300 {
		if items, ok := out["items"].([]any); ok {
			for _, item := range items {
				row, _ := item.(map[string]any)
				if fmt.Sprint(row["agentId"]) == agentID && fmt.Sprint(row["status"]) == "active" {
					return fmt.Sprint(row["sessionId"]), fmt.Sprint(row["id"]), fmt.Sprint(firstNonEmpty(fmt.Sprint(row["runtimeSession"]), fmt.Sprint(row["runtimeSessionId"]))), nil
				}
			}
		}
	}
	status, out, err = s.plazaV1(c, http.MethodPost, "/api/v1/chats", gin.H{
		"tenant": plazaTenant, "namespace": plazaNamespace, "agentId": agentID, "title": title,
	})
	if err != nil || status >= 300 {
		return "", "", "", fmt.Errorf("create chat failed")
	}
	chat, _ := out["chat"].(map[string]any)
	return fmt.Sprint(chat["sessionId"]), fmt.Sprint(chat["id"]), fmt.Sprint(firstNonEmpty(fmt.Sprint(chat["runtimeSession"]), fmt.Sprint(chat["runtimeSessionId"]))), nil
}

type plazaBotVisibility struct {
	private bool
	owner   string
}

// plazaLoadBotVisibility 复用 rt.agents.labels 与 cp.plaza_kv private_bot_meta，
// 与委派可见列表同一套私有判定：plaza.visibility=private 或 private_bot_meta.visibility=private。
// 不把 user_primary_bots 单独当成私有，避免把被设为主 Bot 的公共 Bot 从其他人列表里拿掉。
func (s *Server) plazaLoadBotVisibility(ctx context.Context) map[string]plazaBotVisibility {
	out := map[string]plazaBotVisibility{}
	if s.pgTableExists(ctx, "rt.agents") {
		labelsExpr := "COALESCE(labels, '{}'::jsonb)"
		if !s.pgColumnExists(ctx, "rt", "agents", "labels") {
			labelsExpr = "'{}'::jsonb"
		}
		rows, err := s.db.Pool.Query(ctx, `SELECT id::text, `+labelsExpr+` FROM rt.agents`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id string
				var raw []byte
				if rows.Scan(&id, &raw) != nil {
					continue
				}
				var labels map[string]any
				_ = json.Unmarshal(raw, &labels)
				vis, _ := labels["plaza.visibility"].(string)
				owner, _ := labels["plaza.owner_id"].(string)
				out[strings.TrimSpace(id)] = plazaBotVisibility{
					private: strings.EqualFold(strings.TrimSpace(vis), "private"),
					owner:   strings.TrimSpace(owner),
				}
			}
		}
	}
	if s.pgTableExists(ctx, "cp.plaza_kv") {
		rows, err := s.db.Pool.Query(ctx, `SELECT key, value_json FROM cp.plaza_kv WHERE ns = 'private_bot_meta'`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var key string
				var raw []byte
				if rows.Scan(&key, &raw) != nil {
					continue
				}
				var meta map[string]any
				if json.Unmarshal(raw, &meta) != nil {
					continue
				}
				vis, _ := meta["visibility"].(string)
				key = strings.TrimSpace(key)
				cur := out[key]
				if strings.EqualFold(strings.TrimSpace(vis), "private") {
					cur.private = true
				}
				if cur.owner == "" {
					if owner, _ := meta["owner_id"].(string); strings.TrimSpace(owner) != "" {
						cur.owner = strings.TrimSpace(owner)
					}
				}
				out[key] = cur
			}
		}
	}
	return out
}

func plazaBotHiddenFrom(vis map[string]plazaBotVisibility, agentID, userID string) bool {
	userID = strings.TrimSpace(userID)
	info, ok := vis[strings.TrimSpace(agentID)]
	if !ok || userID == "" {
		return true
	}
	return info.owner == "" || info.owner != userID
}

func (s *Server) managedAgentOwnershipGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api/agents/") {
			c.Next()
			return
		}
		rest := strings.TrimPrefix(path, "/api/agents/")
		agentID, _, _ := strings.Cut(rest, "/")
		agentID = strings.TrimSpace(agentID)
		if agentID == "" {
			c.Next()
			return
		}
		vis := s.plazaLoadBotVisibility(c.Request.Context())
		if _, ok := vis[agentID]; !ok {
			c.Next()
			return
		}
		if plazaBotHiddenFrom(vis, agentID, currentUserID(c)) {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "agent not found"})
			return
		}
		c.Next()
	}
}

func (s *Server) plazaBotOwnershipGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		agentID := strings.TrimSpace(c.Param("agentId"))
		if agentID == "" {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		if !strings.Contains(path, "/bots/") && !strings.Contains(path, "/chats/") {
			c.Next()
			return
		}
		if s.plazaRejectHiddenPrivateBot(c, agentID) {
			c.Abort()
			return
		}
		c.Next()
	}
}

func (s *Server) plazaRejectHiddenPrivateBot(c *gin.Context, agentID string) bool {
	if plazaBotHiddenFrom(s.plazaLoadBotVisibility(c.Request.Context()), agentID, currentUserID(c)) {
		plazaFail(c, http.StatusNotFound, "Bot 不存在")
		return true
	}
	return false
}

func (s *Server) plazaPublicHome(c *gin.Context) {
	user := s.plazaEnsurePrimary(c)
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents?tenant="+plazaTenant+"&namespace="+plazaNamespace, nil)
	if err != nil || status >= 300 {
		plazaFail(c, 502, "无法读取 Bot 列表")
		return
	}
	bots := []gin.H{}
	uid := currentUserID(c)
	visibility := s.plazaLoadBotVisibility(c.Request.Context())
	if items, ok := out["items"].([]any); ok {
		for _, item := range items {
			row, _ := item.(map[string]any)
			if fmt.Sprint(row["status"]) == "archived" {
				continue
			}
			id := fmt.Sprint(row["id"])
			if plazaBotHiddenFrom(visibility, id, uid) {
				continue
			}
			name := firstNonEmpty(fmt.Sprint(row["displayName"]), fmt.Sprint(row["name"]), id)
			sessionID, chatID, runtimeID, _ := s.plazaEnsureChat(c, id, name)
			bots = append(bots, gin.H{
				"agent_id": id, "name": name, "description": fmt.Sprint(row["description"]),
				"session_id": sessionID, "chat_id": chatID, "runtime_session_id": runtimeID,
				"preview": "", "visibility": "private", "avatar_url": s.plazaBotAvatar(c, id),
			})
		}
	}
	s.plazaBatchBotPreviews(c.Request.Context(), uid, bots)
	groups := s.plazaListUserGroups(c, uid, bots)
	folders := s.plazaLoadFolders(c, uid)
	c.JSON(http.StatusOK, gin.H{
		"user": user, "primary_bot_id": user["primary_bot_id"], "bots": bots,
		"groups": groups, "folders": folders, "threads": s.plazaLoadThreads(c, uid),
		"inbox": s.plazaLoadInbox(c, uid), "sidebar": s.plazaLoadSidebar(c, uid),
	})
}

func (s *Server) plazaPublicGetBot(c *gin.Context) {
	agentID := c.Param("agentId")
	if s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	status, catalog, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID), nil)
	if err != nil || status >= 300 {
		plazaFail(c, 404, "Bot 不存在")
		return
	}
	_, defOut, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID)+"/definition", nil)
	agent, _ := catalog["agent"].(map[string]any)
	definition, _ := defOut["definition"].(map[string]any)
	name := firstNonEmpty(fmt.Sprint(agent["displayName"]), fmt.Sprint(definition["name"]), agentID)
	sessionID, chatID, runtimeID, _ := s.plazaEnsureChat(c, agentID, name)
	pref := s.plazaUserPref(c, currentUserID(c), agentID)
	c.JSON(http.StatusOK, gin.H{
		"agent_id": agentID, "owner_id": currentUserID(c), "name": name,
		"system_prompt": fmt.Sprint(definition["system"]), "session_id": sessionID,
		"chat_id": chatID, "runtime_session_id": runtimeID,
		"profile":    gin.H{"summary": fmt.Sprint(agent["description"]), "rules": pref["rules"], "avatar_url": s.plazaBotAvatar(c, agentID)},
		"preference": "", "memory": gin.H{}, "handoffs": []any{}, "artifacts": s.plazaListRuntimeArtifacts(c, agentID), "skills": []any{},
	})
}

func (s *Server) plazaUserPref(c *gin.Context, userID, agentID string) map[string]any {
	var rules string
	var prefs []byte
	_ = s.db.Pool.QueryRow(c.Request.Context(),
		`SELECT rules, preferences_json FROM cp.plaza_user_bot_prefs WHERE user_id=$1 AND agent_id=$2`,
		userID, agentID).Scan(&rules, &prefs)
	out := map[string]any{"rules": rules}
	return out
}

func (s *Server) plazaPublicCreateBot(c *gin.Context) {
	body := plazaJSONBody(c)
	name := strings.TrimSpace(fmt.Sprint(body["name"]))
	if name == "" {
		plazaFail(c, 400, "Bot 名称不能为空")
		return
	}
	system, _, bad, conflict, empty := plazaSystemInput(body)
	if plazaRejectSystem(c, bad, conflict, empty) {
		return
	}
	description, _, descOK := plazaField(body, "description")
	if !descOK {
		plazaFail(c, 400, "description 必须是字符串")
		return
	}
	rules, hasRules, rulesOK := plazaField(body, "rules")
	if !rulesOK {
		plazaFail(c, 400, "rules 必须是字符串")
		return
	}
	id, err := s.plazaCreateManagedAgent(c, name, description, system, map[string]any{
		"plaza.visibility": "private", "plaza.owner_id": currentUserID(c),
	})
	if err != nil {
		plazaFail(c, 502, "创建 Bot 失败")
		return
	}
	_ = s.plazaKVPut(c.Request.Context(), "private_bot_meta", id, gin.H{"visibility": "private", "owner_id": currentUserID(c)})
	if avatar := strings.TrimSpace(fmt.Sprint(body["avatar_url"])); avatar != "" && avatar != "<nil>" {
		s.plazaSaveBotAvatar(c, id, avatar)
	}
	if hasRules {
		if err := s.plazaSaveUserBotRules(c, id, rules); err != nil {
			plazaFail(c, 500, "保存沟通规则失败")
			return
		}
	}
	sessionID, _, _, _ := s.plazaEnsureChat(c, id, name)
	c.JSON(http.StatusOK, gin.H{"id": id, "agent_id": id, "name": name, "session_id": sessionID, "avatar_url": s.plazaBotAvatar(c, id)})
}

func (s *Server) plazaPublicPatchBot(c *gin.Context) {
	agentID := c.Param("agentId")
	if s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	body := plazaJSONBody(c)
	system, hasSystem, bad, conflict, empty := plazaSystemInput(body)
	if plazaRejectSystem(c, bad, conflict, empty) {
		return
	}
	description, hasDescription, descOK := plazaField(body, "description")
	if !descOK {
		plazaFail(c, 400, "description 必须是字符串")
		return
	}
	rules, hasRules, rulesOK := plazaField(body, "rules")
	if !rulesOK {
		plazaFail(c, 400, "rules 必须是字符串")
		return
	}
	name, hasName, nameOK := plazaField(body, "name")
	if !nameOK {
		plazaFail(c, 400, "name 必须是字符串")
		return
	}
	avatar, hasAvatar, avatarOK := plazaField(body, "avatar_url")
	if !avatarOK {
		plazaFail(c, 400, "avatar_url 必须是字符串")
		return
	}
	if plazaBotLevelPatch(body) {
		owner := s.lookupPlazaBotOwner(c, agentID)
		if owner == "" || owner != currentUserID(c) {
			plazaFail(c, 403, "只有 Bot 主人可以修改")
			return
		}
	}
	if hasName {
		name = strings.TrimSpace(name)
		if name == "" {
			plazaFail(c, 400, "Bot 名称不能为空")
			return
		}
		status, catalog, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID), nil)
		if err != nil || status >= 300 {
			plazaFail(c, 502, "读取 Bot 失败")
			return
		}
		agent, _ := catalog["agent"].(map[string]any)
		status, _, err = s.plazaV1(c, http.MethodPatch, "/api/v1/agents/"+url.PathEscape(agentID), gin.H{
			"displayName": name, "version": agent["version"],
		})
		if err != nil || status >= 300 {
			plazaFail(c, 502, "修改 Bot 名称失败")
			return
		}
	}
	if hasSystem || hasDescription {
		var sysPtr *string
		var descPtr *string
		if hasSystem {
			sysPtr = &system
		}
		if hasDescription {
			descPtr = &description
		}
		if code, msg := s.plazaPatchDefinition(c, agentID, sysPtr, descPtr); code != 0 {
			plazaFail(c, code, msg)
			return
		}
	}
	if hasAvatar {
		if err := s.plazaKVPut(c.Request.Context(), "bot_avatar", agentID, gin.H{"avatar_url": strings.TrimSpace(avatar)}); err != nil {
			plazaFail(c, 500, "保存头像失败")
			return
		}
	}
	if hasRules {
		if err := s.plazaSaveUserBotRules(c, agentID, rules); err != nil {
			plazaFail(c, 500, "保存沟通规则失败")
			return
		}
	}
	s.plazaPublicGetBot(c)
}

func (s *Server) plazaBotAvatar(c *gin.Context, agentID string) string {
	raw := s.plazaKVGet(c.Request.Context(), "bot_avatar", agentID)["avatar_url"]
	if raw == nil {
		return ""
	}
	value := strings.TrimSpace(fmt.Sprint(raw))
	if value == "<nil>" {
		return ""
	}
	return value
}

func (s *Server) plazaSaveBotAvatar(c *gin.Context, agentID, avatarURL string) {
	_ = s.plazaKVPut(c.Request.Context(), "bot_avatar", agentID, gin.H{"avatar_url": avatarURL})
}

func (s *Server) plazaPublicDeleteBot(c *gin.Context) {
	agentID := c.Param("agentId")
	if s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	primary := s.plazaKVGet(c.Request.Context(), "user_primary_bot", currentUserID(c))
	if fmt.Sprint(primary["primary_bot_id"]) == agentID {
		plazaFail(c, 400, "主 Bot 不能删除")
		return
	}
	_, catalog, _ := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID), nil)
	agent, _ := catalog["agent"].(map[string]any)
	status, _, err := s.plazaV1(c, http.MethodPatch, "/api/v1/agents/"+url.PathEscape(agentID), gin.H{
		"status": "archived", "version": agent["version"],
	})
	if err != nil || status >= 300 {
		plazaFail(c, 502, "删除失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicPreference(c *gin.Context) {
	if s.plazaRejectHiddenPrivateBot(c, c.Param("agentId")) {
		return
	}
	body := plazaJSONBody(c)
	_, err := s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, preferences_json, updated_at)
		VALUES ($1,$2,$3,NOW())
		ON CONFLICT (user_id, agent_id) DO UPDATE SET preferences_json=EXCLUDED.preferences_json, updated_at=NOW()`,
		currentUserID(c), c.Param("agentId"), mustJSON([]any{fmt.Sprint(body["content"])}))
	if err != nil {
		plazaFail(c, 500, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicSetPrimary(c *gin.Context) {
	body := plazaJSONBody(c)
	id := strings.TrimSpace(fmt.Sprint(body["agent_id"]))
	if id != "" && s.plazaRejectHiddenPrivateBot(c, id) {
		return
	}
	_ = s.plazaKVPut(c.Request.Context(), "user_primary_bot", currentUserID(c), gin.H{"primary_bot_id": id, "owner_id": currentUserID(c)})
	c.JSON(http.StatusOK, gin.H{"ok": true, "primary_bot_id": id})
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" && v != "<nil>" {
			return v
		}
	}
	return ""
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getenv(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

type botPreviewCandidate struct {
	text string
	at   time.Time
}

func isInternalWakePreview(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	return strings.HasPrefix(s, "[系统回传") ||
		strings.HasPrefix(s, "[DELEGATION_WAKE]") ||
		strings.HasPrefix(s, "[后台协作完成]")
}

func normalizeSessionPreviewText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "[[BOT_PERSONA_SETUP]]") {
		const marker = "[用户消息]\n"
		if idx := strings.LastIndex(s, marker); idx >= 0 {
			s = strings.TrimSpace(s[idx+len(marker):])
		}
	}
	if isInternalWakePreview(s) {
		return ""
	}
	return firstLineSummary(s, 60)
}

func formatDelegationPreview(status, taskText, outputSummary string) string {
	body := firstLineSummary(taskText, 48)
	if body == "" {
		body = firstLineSummary(outputSummary, 48)
	}
	if body == "" {
		body = "后台协作任务"
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued", "running", "waking":
		return "委派任务进行中：" + body
	case "completed":
		return "已完成委派：" + body
	case "failed":
		return "委派任务失败：" + body
	case "cancelled":
		return "委派任务已取消：" + body
	default:
		return "协作记录：" + body
	}
}

func pickLatestBotPreview(regular botPreviewCandidate, deleg botPreviewCandidate) string {
	if regular.text == "" {
		return deleg.text
	}
	if deleg.text == "" {
		return regular.text
	}
	if deleg.at.After(regular.at) {
		return deleg.text
	}
	return regular.text
}

// plazaBatchBotPreviews batch-populates the latest visible preview for all Bots on /api/plaza/home,
// covering both regular 1:1 sessions (rt.session_events) and authorized delegation steps
// (cp.bot_delegations + cp.bot_delegation_steps scoped strictly to userID).
func (s *Server) plazaBatchBotPreviews(ctx context.Context, userID string, bots []gin.H) {
	if s.db == nil || s.db.Pool == nil || len(bots) == 0 {
		return
	}
	sessionIDs := make([]string, 0, len(bots))
	botIDs := make([]string, 0, len(bots))
	for _, b := range bots {
		if sid := strings.TrimSpace(fmt.Sprint(b["session_id"])); sid != "" && sid != "<nil>" {
			sessionIDs = append(sessionIDs, sid)
		}
		if aid := strings.TrimSpace(fmt.Sprint(b["agent_id"])); aid != "" && aid != "<nil>" {
			botIDs = append(botIDs, aid)
		}
	}

	regularBySession := map[string]botPreviewCandidate{}
	if len(sessionIDs) > 0 && s.pgTableExists(ctx, "rt.session_events") {
		rows, err := s.db.Pool.Query(ctx, `
SELECT DISTINCT ON (session_fk) session_fk::text, COALESCE(content, ''), occurred_at
FROM rt.session_events
WHERE session_fk::text = ANY($1)
  AND event_type IN ('user.message', 'agent.message')
  AND COALESCE(TRIM(content), '') <> ''
  AND LEFT(LTRIM(content), 5) <> '[系统回传'
  AND LEFT(LTRIM(content), 17) <> '[DELEGATION_WAKE]'
  AND LEFT(LTRIM(content), 8) <> '[后台协作完成]'
ORDER BY session_fk, seq DESC`, sessionIDs)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var sid, content string
				var at time.Time
				if rows.Scan(&sid, &content, &at) == nil {
					if norm := normalizeSessionPreviewText(content); norm != "" {
						regularBySession[sid] = botPreviewCandidate{text: norm, at: at}
					}
				}
			}
		}
	}

	delegByBot := map[string]botPreviewCandidate{}
	if strings.TrimSpace(userID) != "" && len(botIDs) > 0 &&
		s.pgTableExists(ctx, "cp.bot_delegations") && s.pgTableExists(ctx, "cp.bot_delegation_steps") {
		rows, err := s.db.Pool.Query(ctx, `
SELECT DISTINCT ON (st.target_bot_id)
       st.target_bot_id, st.status, COALESCE(st.task_text, ''), COALESCE(st.output_summary, ''),
       COALESCE(st.updated_at, d.updated_at, d.created_at) AS ts
FROM cp.bot_delegation_steps st
JOIN cp.bot_delegations d ON d.id = st.delegation_id
WHERE d.user_id = $1 AND st.target_bot_id = ANY($2)
ORDER BY st.target_bot_id, COALESCE(st.updated_at, d.updated_at, d.created_at) DESC, st.seq DESC`, userID, botIDs)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var bid, stStatus, taskText, outSummary string
				var ts time.Time
				if rows.Scan(&bid, &stStatus, &taskText, &outSummary, &ts) == nil {
					delegByBot[bid] = botPreviewCandidate{
						text: formatDelegationPreview(stStatus, taskText, outSummary),
						at:   ts,
					}
				}
			}
		}
	}

	for _, b := range bots {
		sid := strings.TrimSpace(fmt.Sprint(b["session_id"]))
		aid := strings.TrimSpace(fmt.Sprint(b["agent_id"]))
		preview := pickLatestBotPreview(regularBySession[sid], delegByBot[aid])
		if preview != "" {
			b["preview"] = preview
		}
	}
}
