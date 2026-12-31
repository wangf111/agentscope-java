package product

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

func plazaMapString(v any) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if s == "<nil>" {
		return ""
	}
	return s
}

func plazaMap(v any) map[string]any {
	row, _ := v.(map[string]any)
	if row == nil {
		return map[string]any{}
	}
	return row
}

func plazaMapSchedule(row map[string]any) gin.H {
	triggers, _ := row["triggers"].([]any)
	trigger := map[string]any{}
	for _, item := range triggers {
		entry := plazaMap(item)
		if plazaMapString(entry["type"]) == "cron" {
			trigger = entry
			break
		}
	}
	if len(trigger) == 0 && plazaMapString(row["triggerType"]) == "cron" {
		trigger = plazaMap(row["triggerConfig"])
	}
	execution := plazaMap(row["execution"])
	action := plazaMap(row["actionConfig"])
	agentID := firstNonEmpty(
		plazaMapString(execution["assigneeRef"]),
		plazaMapString(row["assigneeRef"]),
		plazaMapString(row["assignee"]),
		plazaMapString(action["assigneeRef"]),
		plazaMapString(plazaMap(row["triggerConfig"])["assigneeRef"]),
		plazaMapString(row["agentId"]),
	)
	cronExpression := firstNonEmpty(
		plazaMapString(trigger["schedule"]),
		plazaMapString(plazaMap(row["triggerConfig"])["schedule"]),
		plazaMapString(row["schedule"]),
	)
	timezone := firstNonEmpty(
		plazaMapString(trigger["timezone"]),
		plazaMapString(plazaMap(row["triggerConfig"])["timezone"]),
		plazaMapString(row["timezone"]),
		"Asia/Shanghai",
	)
	enabled := row["enabled"] != false
	return gin.H{
		"id": row["id"], "name": row["name"], "agent_id": agentID,
		"enabled": enabled, "version": row["version"],
		"data": gin.H{
			"name": row["name"], "enabled": enabled,
			"cron_expression": cronExpression, "timezone": timezone, "agent_id": agentID,
		},
	}
}

func (s *Server) plazaPublicListSchedules(c *gin.Context) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations?tenant="+plazaTenant+"&namespace="+plazaNamespace+"&limit=100&offset=0", nil)
	if err != nil || status >= 300 {
		plazaFail(c, 502, "无法读取定时任务")
		return
	}
	items, _ := out["items"].([]any)
	agentID := strings.TrimSpace(c.Query("agent_id"))
	schedules := []gin.H{}
	for _, item := range items {
		row := plazaMap(item)
		mapped := plazaMapSchedule(row)
		if plazaMapString(plazaMap(mapped["data"])["cron_expression"]) == "" {
			if id := plazaMapString(row["id"]); id != "" {
				detailStatus, detail, detailErr := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(id), nil)
				if detailErr == nil && detailStatus < 300 {
					mapped = plazaMapSchedule(plazaMap(detail["automation"]))
					if plazaMapString(mapped["id"]) == "" {
						mapped = plazaMapSchedule(detail)
					}
				}
			}
		}
		if agentID != "" && plazaMapString(mapped["agent_id"]) != agentID {
			continue
		}
		schedules = append(schedules, mapped)
	}
	c.JSON(http.StatusOK, gin.H{"schedules": schedules, "items": schedules})
}

func (s *Server) plazaPublicCreateSchedule(c *gin.Context) {
	body := plazaJSONBody(c)
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/automations", gin.H{
		"tenant": plazaTenant, "namespace": plazaNamespace,
		"name": body["name"], "agentId": body["agent_id"],
		"schedule": body["cron_expression"], "timezone": firstNonEmpty(fmt.Sprint(body["timezone"]), "Asia/Shanghai"),
		"enabled": body["enabled"] != false,
	})
	if err != nil || status >= 300 {
		plazaFail(c, 502, "创建定时任务失败")
		return
	}
	c.JSON(http.StatusOK, out["automation"])
}

func (s *Server) plazaPublicPreviewSchedule(c *gin.Context) {
	body := plazaJSONBody(c)
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/automations/schedule-preview", gin.H{
		"schedule": body["cron_expression"], "timezone": firstNonEmpty(fmt.Sprint(body["timezone"]), "Asia/Shanghai"),
	})
	if err != nil || status >= 300 {
		plazaFail(c, 400, "cron 表达式无效")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaPublicGetSchedule(c *gin.Context) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(c.Param("id")), nil)
	if err != nil || status >= 300 {
		plazaFail(c, 404, "定时任务不存在")
		return
	}
	c.JSON(http.StatusOK, out["automation"])
}

func (s *Server) plazaPublicPatchSchedule(c *gin.Context) {
	status, out, err := s.plazaV1(c, http.MethodPatch, "/api/v1/automations/"+url.PathEscape(c.Param("id")), plazaJSONBody(c))
	if err != nil || status >= 300 {
		plazaFail(c, 502, "更新定时任务失败")
		return
	}
	c.JSON(http.StatusOK, out["automation"])
}

func (s *Server) plazaPublicDeleteSchedule(c *gin.Context) {
	status, _, err := s.plazaV1(c, http.MethodDelete, "/api/v1/automations/"+url.PathEscape(c.Param("id")), nil)
	if err != nil || status >= 300 {
		plazaFail(c, 502, "删除定时任务失败")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) plazaPublicTriggerSchedule(c *gin.Context) {
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/automations/"+url.PathEscape(c.Param("id"))+"/trigger", plazaJSONBody(c))
	if err != nil || status >= 300 {
		plazaFail(c, 502, "触发失败")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaPublicScheduleRuns(c *gin.Context) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(c.Param("id"))+"/runs", nil)
	if err != nil || status >= 300 {
		plazaFail(c, 502, "无法读取运行记录")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaPublicListCredentialForms(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicDesktopReleases(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}
