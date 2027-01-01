package product

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

func plazaField(body map[string]any, key string) (string, bool, bool) {
	v, ok := body[key]
	if !ok || v == nil {
		return "", false, true
	}
	text, ok := v.(string)
	if !ok {
		return "", true, false
	}
	return text, true, true
}

func plazaSystemInput(body map[string]any) (value string, present bool, bad bool, conflict bool, empty bool) {
	sys, hasSys, sysOK := plazaField(body, "system")
	alias, hasAlias, aliasOK := plazaField(body, "system_prompt")
	if !sysOK || !aliasOK {
		return "", hasSys || hasAlias, true, false, false
	}
	if !hasSys && !hasAlias {
		return "", false, false, false, false
	}
	if hasSys && hasAlias && strings.TrimSpace(sys) != strings.TrimSpace(alias) {
		return "", true, false, true, false
	}
	if hasSys {
		value = sys
	} else {
		value = alias
	}
	if strings.TrimSpace(value) == "" {
		return value, true, false, false, true
	}
	return value, true, false, false, false
}

func plazaRejectSystem(c *gin.Context, bad, conflict, empty bool) bool {
	if bad {
		plazaFail(c, 400, "system 必须是字符串")
		return true
	}
	if conflict {
		plazaFail(c, 400, "system 与 system_prompt 不一致")
		return true
	}
	if empty {
		plazaFail(c, 400, "人设不能为空")
		return true
	}
	return false
}

func plazaBotLevelPatch(body map[string]any) bool {
	for _, key := range []string{"name", "avatar_url", "description", "system", "system_prompt"} {
		if _, ok := body[key]; ok {
			return true
		}
	}
	return false
}

func (s *Server) plazaSaveUserBotRules(c *gin.Context, agentID, rules string) error {
	_, err := s.db.Pool.Exec(c.Request.Context(), `
		INSERT INTO cp.plaza_user_bot_prefs(user_id, agent_id, rules, updated_at)
		VALUES ($1,$2,$3,NOW())
		ON CONFLICT (user_id, agent_id) DO UPDATE SET rules=EXCLUDED.rules, updated_at=NOW()`,
		currentUserID(c), agentID, rules)
	return err
}

func (s *Server) plazaPatchDefinition(c *gin.Context, agentID string, system *string, description *string) (int, string) {
	status, catalog, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID), nil)
	if err != nil || status >= 300 {
		return 502, "读取 Bot 失败"
	}
	agent, _ := catalog["agent"].(map[string]any)
	status, defOut, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents/"+url.PathEscape(agentID)+"/definition", nil)
	if err != nil || status >= 300 {
		return 502, "读取 Bot 定义失败"
	}
	definition, _ := defOut["definition"].(map[string]any)
	if definition == nil {
		return 502, "读取 Bot 定义失败"
	}
	if display := strings.TrimSpace(fmt.Sprint(agent["displayName"])); display != "" && display != "<nil>" {
		definition["name"] = display
	}
	if system != nil {
		definition["system"] = *system
	}
	if description != nil {
		definition["description"] = *description
	}
	status, _, err = s.plazaV1(c, http.MethodPatch, "/api/v1/agents/"+url.PathEscape(agentID)+"/definition", definition)
	if err != nil || status >= 300 {
		if status == http.StatusConflict {
			return 409, "保存 Bot 定义冲突"
		}
		return 502, "保存 Bot 定义失败"
	}
	return 0, ""
}
