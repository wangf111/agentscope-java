package product

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	controlmodel "github.com/spring-ai-alibaba/aistio/internal/controlplane/model"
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
	switch row := v.(type) {
	case map[string]any:
		if row != nil {
			return row
		}
	case gin.H:
		if row != nil {
			return map[string]any(row)
		}
	}
	return map[string]any{}
}

func plazaMapInt64(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	default:
		return 0
	}
}

func plazaMapBool(v any, defaultVal bool) bool {
	if v == nil {
		return defaultVal
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		if s == "false" || s == "0" || s == "no" {
			return false
		}
		if s == "true" || s == "1" || s == "yes" {
			return true
		}
	}
	return defaultVal
}

func plazaV1WithHeaders(s *Server, c *gin.Context, method, path string, body any, extraHeaders map[string]string) (int, map[string]any, error) {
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
	for k, v := range extraHeaders {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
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

func plazaScheduleCreatorRef(row map[string]any) string {
	if cb, ok := row["createdBy"].(map[string]any); ok {
		if ref := plazaMapString(cb["ref"]); ref != "" {
			return ref
		}
	}
	return firstNonEmpty(
		plazaMapString(row["created_by_ref"]),
		plazaMapString(row["created_by"]),
		plazaMapString(row["createdBy"]),
	)
}

// plazaScheduleIsOwnedByCaller enforces strict createdBy == caller isolation (fail-closed).
func plazaScheduleIsOwnedByCaller(row map[string]any, callerID string) bool {
	caller := strings.TrimSpace(callerID)
	if caller == "" || len(row) == 0 {
		return false
	}
	creator := plazaScheduleCreatorRef(row)
	return creator != "" && creator == caller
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
	prompt := firstNonEmpty(
		plazaMapString(execution["runbook"]),
		plazaMapString(action["description"]),
		plazaMapString(row["description"]),
	)
	description := firstNonEmpty(plazaMapString(row["description"]), prompt)
	enabled := row["enabled"] != false
	creatorRef := plazaScheduleCreatorRef(row)
	return gin.H{
		"id":              row["id"],
		"name":            row["name"],
		"agent_id":        agentID,
		"enabled":         enabled,
		"version":         row["version"],
		"cron_expression": cronExpression,
		"timezone":        timezone,
		"prompt":          prompt,
		"description":     description,
		"created_by":      creatorRef,
		"data": gin.H{
			"name":            row["name"],
			"enabled":         enabled,
			"cron_expression": cronExpression,
			"timezone":        timezone,
			"agent_id":        agentID,
			"prompt":          prompt,
			"description":     description,
		},
	}
}

func plazaFormatScheduleRunOutput(raw any) string {
	if raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case string:
		return v
	case map[string]any:
		for _, k := range []string{"summary", "text", "content", "output", "message", "result"} {
			if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		if b, err := json.MarshalIndent(v, "", "  "); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
		return fmt.Sprint(v)
	}
}

func plazaMapScheduleRun(row map[string]any) gin.H {
	createdAt := firstNonEmpty(plazaMapString(row["createdAt"]), plazaMapString(row["created_at"]))
	startedAt := firstNonEmpty(plazaMapString(row["startedAt"]), plazaMapString(row["started_at"]))
	completedAt := firstNonEmpty(plazaMapString(row["completedAt"]), plazaMapString(row["completed_at"]))
	source := firstNonEmpty(plazaMapString(row["source"]), plazaMapString(row["triggerType"]), plazaMapString(row["trigger_type"]))
	errCode := firstNonEmpty(plazaMapString(row["errorCode"]), plazaMapString(row["error_code"]))
	errMsg := firstNonEmpty(plazaMapString(row["errorMessage"]), plazaMapString(row["error_message"]))
	output := plazaFormatScheduleRunOutput(row["output"])
	if output == "" && errMsg != "" {
		output = "错误：" + errMsg
	}
	return gin.H{
		"id":            row["id"],
		"automation_id": firstNonEmpty(plazaMapString(row["automationId"]), plazaMapString(row["automation_id"])),
		"status":        row["status"],
		"source":        source,
		"created_at":    createdAt,
		"createdAt":     createdAt,
		"started_at":    startedAt,
		"startedAt":     startedAt,
		"completed_at":  completedAt,
		"completedAt":   completedAt,
		"error_code":    errCode,
		"errorCode":     errCode,
		"error_message": errMsg,
		"errorMessage":  errMsg,
		"output":        output,
	}
}

func plazaBuildCronAutomationPayload(name, agentID, cronExpr, timezone, prompt, description string, enabled bool) gin.H {
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		trimmedName = "例行任务"
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "Asia/Shanghai"
	}
	runbook := firstNonEmpty(strings.TrimSpace(prompt), strings.TrimSpace(description), trimmedName, "按计划执行例行任务")
	desc := firstNonEmpty(strings.TrimSpace(description), runbook)
	return gin.H{
		"tenant":      plazaTenant,
		"namespace":   plazaNamespace,
		"name":        trimmedName,
		"description": desc,
		"enabled":     enabled,
		"execution": gin.H{
			"runbook":             runbook,
			"assigneeType":        "agent",
			"assigneeRef":         agentID,
			"outputMode":          "run_only",
			"completionPolicy":    "automatic",
			"concurrencyPolicy":   "skip",
			"queueTimeoutSeconds": 60,
			"runTimeoutSeconds":   600,
		},
		"triggers": []gin.H{
			{
				"id":       uuid.NewString(),
				"type":     "cron",
				"enabled":  true,
				"schedule": strings.TrimSpace(cronExpr),
				"timezone": tz,
			},
		},
	}
}

func plazaScheduleUpstreamError(status int, out map[string]any, fallback string) (int, string) {
	msg := firstNonEmpty(plazaMapString(out["error"]), plazaMapString(out["message"]))
	low := strings.ToLower(msg)
	if status == http.StatusConflict || strings.Contains(low, "23505") || strings.Contains(low, "duplicate key") || strings.Contains(low, "idx_automations_name") || strings.Contains(msg, "已存在") {
		return http.StatusConflict, "定时任务名称已存在，请更换名称"
	}
	if status >= 400 && status < 500 && msg != "" && !strings.Contains(low, "sqlstate") && !strings.Contains(low, "pq:") {
		return status, msg
	}
	if status >= 400 && status < 500 {
		return status, fallback
	}
	return http.StatusBadGateway, fallback
}

func (s *Server) plazaFetchOwnedAutomation(c *gin.Context, scheduleID, callerID string) (map[string]any, int, string) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(scheduleID), nil)
	if err != nil || status >= 300 {
		if status == http.StatusNotFound || status == http.StatusForbidden {
			return nil, http.StatusNotFound, "定时任务不存在"
		}
		return nil, http.StatusBadGateway, "读取定时任务失败"
	}
	row := plazaMap(out["automation"])
	if plazaMapString(row["id"]) == "" {
		row = out
	}
	if plazaMapString(row["archivedAt"]) != "" {
		return nil, http.StatusNotFound, "定时任务不存在"
	}
	if !plazaScheduleIsOwnedByCaller(row, callerID) {
		return nil, http.StatusForbidden, "无权访问或操作他人的定时任务"
	}
	return row, http.StatusOK, ""
}

func (s *Server) plazaPublicListSchedules(c *gin.Context) {
	uid := currentUserID(c)
	if strings.TrimSpace(uid) == "" {
		plazaFail(c, http.StatusUnauthorized, "未登录")
		return
	}
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations?tenant="+plazaTenant+"&namespace="+plazaNamespace+"&limit=100&offset=0", nil)
	if err != nil || status >= 300 {
		plazaFail(c, http.StatusBadGateway, "无法读取定时任务")
		return
	}
	items, _ := out["items"].([]any)
	agentID := strings.TrimSpace(c.Query("agent_id"))
	schedules := []gin.H{}
	for _, item := range items {
		row := plazaMap(item)
		if !plazaScheduleIsOwnedByCaller(row, uid) {
			continue
		}
		mapped := plazaMapSchedule(row)
		if plazaMapString(plazaMap(mapped["data"])["cron_expression"]) == "" {
			if id := plazaMapString(row["id"]); id != "" {
				detailStatus, detail, detailErr := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(id), nil)
				if detailErr == nil && detailStatus < 300 {
					detailRow := plazaMap(detail["automation"])
					if plazaMapString(detailRow["id"]) == "" {
						detailRow = detail
					}
					if !plazaScheduleIsOwnedByCaller(detailRow, uid) {
						continue
					}
					mapped = plazaMapSchedule(detailRow)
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
	agentID := firstNonEmpty(plazaMapString(body["agent_id"]), plazaMapString(body["agentId"]))
	if agentID != "" && s.db != nil && s.db.Pool != nil && s.plazaRejectHiddenPrivateBot(c, agentID) {
		return
	}
	cronExpr := firstNonEmpty(plazaMapString(body["cron_expression"]), plazaMapString(body["schedule"]))
	if agentID == "" {
		plazaFail(c, http.StatusBadRequest, "缺少 agent_id")
		return
	}
	if cronExpr == "" {
		plazaFail(c, http.StatusBadRequest, "请填写 cron 表达式")
		return
	}
	timezone := firstNonEmpty(plazaMapString(body["timezone"]), "Asia/Shanghai")
	name := firstNonEmpty(plazaMapString(body["name"]), "例行任务")
	prompt := firstNonEmpty(plazaMapString(body["prompt"]), plazaMapString(body["runbook"]))
	description := plazaMapString(body["description"])
	enabled := plazaMapBool(body["enabled"], true)

	payload := plazaBuildCronAutomationPayload(name, agentID, cronExpr, timezone, prompt, description, enabled)
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/automations", payload)
	if err != nil || status >= 300 {
		code, msg := plazaScheduleUpstreamError(status, out, "创建定时任务失败")
		plazaFail(c, code, msg)
		return
	}
	row := plazaMap(out["automation"])
	if plazaMapString(row["id"]) == "" {
		row = out
	}
	c.JSON(http.StatusOK, plazaMapSchedule(row))
}

func (s *Server) plazaPublicPreviewSchedule(c *gin.Context) {
	body := plazaJSONBody(c)
	cronExpr := firstNonEmpty(plazaMapString(body["cron_expression"]), plazaMapString(body["schedule"]))
	timezone := firstNonEmpty(plazaMapString(body["timezone"]), "Asia/Shanghai")
	if cronExpr == "" {
		plazaFail(c, http.StatusBadRequest, "cron 表达式无效")
		return
	}
	status, out, err := s.plazaV1(c, http.MethodPost, "/api/v1/automations/schedule-preview", gin.H{
		"schedule": cronExpr,
		"timezone": timezone,
	})
	if err != nil || status >= 300 {
		plazaFail(c, http.StatusBadRequest, "cron 表达式无效")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaPublicGetSchedule(c *gin.Context) {
	row, code, msg := s.plazaFetchOwnedAutomation(c, c.Param("id"), currentUserID(c))
	if code != http.StatusOK {
		plazaFail(c, code, msg)
		return
	}
	c.JSON(http.StatusOK, plazaMapSchedule(row))
}

func (s *Server) plazaUpdateOwnedSchedule(c *gin.Context, scheduleID, callerID string, body map[string]any) (gin.H, int, string) {
	current, code, msg := s.plazaFetchOwnedAutomation(c, scheduleID, callerID)
	if code != http.StatusOK {
		return nil, code, msg
	}
	expectedVersion := plazaMapInt64(current["version"])
	if expectedVersion <= 0 {
		expectedVersion = 1
	}

	nextName := firstNonEmpty(plazaMapString(body["name"]), plazaMapString(current["name"]), "例行任务")
	nextEnabled := plazaMapBool(body["enabled"], current["enabled"] != false)
	if statusStr := strings.ToLower(plazaMapString(body["status"])); body["enabled"] == nil && statusStr != "" {
		if statusStr == "paused" || statusStr == "disabled" {
			nextEnabled = false
		} else if statusStr == "active" || statusStr == "enabled" {
			nextEnabled = true
		}
	}

	execution := map[string]any{}
	for k, v := range plazaMap(current["execution"]) {
		execution[k] = v
	}
	hasPrompt := body["prompt"] != nil || body["runbook"] != nil
	nextPrompt := firstNonEmpty(plazaMapString(body["prompt"]), plazaMapString(body["runbook"]))
	nextDesc := plazaMapString(current["description"])
	if body["description"] != nil {
		nextDesc = plazaMapString(body["description"])
	}
	if hasPrompt && nextPrompt != "" {
		execution["runbook"] = nextPrompt
		if body["description"] == nil {
			nextDesc = nextPrompt
		}
	} else if body["description"] != nil && nextDesc != "" && plazaMapString(execution["runbook"]) == "" {
		execution["runbook"] = nextDesc
	}
	if len(execution) > 0 && plazaMapString(execution["runbook"]) == "" {
		execution["runbook"] = firstNonEmpty(nextDesc, nextName, "按计划执行例行任务")
	}

	nextTriggers := []map[string]any{}
	if rawTriggers, ok := current["triggers"].([]any); ok {
		for _, item := range rawTriggers {
			entry := map[string]any{}
			for k, v := range plazaMap(item) {
				entry[k] = v
			}
			nextTriggers = append(nextTriggers, entry)
		}
	}
	newCron := firstNonEmpty(plazaMapString(body["cron_expression"]), plazaMapString(body["schedule"]))
	newTZ := plazaMapString(body["timezone"])
	if newCron != "" || newTZ != "" {
		updatedCron := false
		for _, t := range nextTriggers {
			if plazaMapString(t["type"]) == "cron" {
				if newCron != "" {
					t["schedule"] = newCron
				}
				if newTZ != "" {
					t["timezone"] = newTZ
				} else if plazaMapString(t["timezone"]) == "" {
					t["timezone"] = "Asia/Shanghai"
				}
				updatedCron = true
				break
			}
		}
		if !updatedCron && newCron != "" {
			tz := firstNonEmpty(newTZ, "Asia/Shanghai")
			nextTriggers = append(nextTriggers, map[string]any{
				"id":       uuid.NewString(),
				"type":     "cron",
				"enabled":  true,
				"schedule": newCron,
				"timezone": tz,
			})
		}
	}

	patchPayload := gin.H{
		"tenant":          firstNonEmpty(plazaMapString(current["tenant"]), plazaTenant),
		"namespace":       firstNonEmpty(plazaMapString(current["namespace"]), plazaNamespace),
		"name":            nextName,
		"description":     nextDesc,
		"enabled":         nextEnabled,
		"expectedVersion": expectedVersion,
	}
	if len(execution) > 0 {
		patchPayload["execution"] = execution
	}
	if len(nextTriggers) > 0 {
		patchPayload["triggers"] = nextTriggers
	}

	status, out, err := s.plazaV1(c, http.MethodPatch, "/api/v1/automations/"+url.PathEscape(scheduleID), patchPayload)
	if err != nil || status >= 300 {
		eCode, eMsg := plazaScheduleUpstreamError(status, out, "更新定时任务失败")
		return nil, eCode, eMsg
	}
	row := plazaMap(out["automation"])
	if plazaMapString(row["id"]) == "" {
		row = out
	}
	return plazaMapSchedule(row), http.StatusOK, ""
}

func (s *Server) plazaPublicPatchSchedule(c *gin.Context) {
	mapped, code, msg := s.plazaUpdateOwnedSchedule(c, c.Param("id"), currentUserID(c), plazaJSONBody(c))
	if code != http.StatusOK {
		plazaFail(c, code, msg)
		return
	}
	c.JSON(http.StatusOK, mapped)
}

func (s *Server) plazaDeleteOwnedSchedule(c *gin.Context, scheduleID, callerID string) (int, string) {
	current, code, msg := s.plazaFetchOwnedAutomation(c, scheduleID, callerID)
	if code != http.StatusOK {
		return code, msg
	}
	expectedVersion := plazaMapInt64(current["version"])
	if expectedVersion <= 0 {
		expectedVersion = 1
	}
	delPath := fmt.Sprintf("/api/v1/automations/%s?expectedVersion=%d", url.PathEscape(scheduleID), expectedVersion)
	status, out, err := s.plazaV1(c, http.MethodDelete, delPath, nil)
	if err != nil || status >= 300 {
		return plazaScheduleUpstreamError(status, out, "删除定时任务失败")
	}
	return http.StatusOK, ""
}

func (s *Server) plazaPublicDeleteSchedule(c *gin.Context) {
	code, msg := s.plazaDeleteOwnedSchedule(c, c.Param("id"), currentUserID(c))
	if code != http.StatusOK {
		plazaFail(c, code, msg)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted_schedule_id": c.Param("id")})
}

func (s *Server) plazaTriggerOwnedSchedule(c *gin.Context, scheduleID, callerID string, body map[string]any, testQuery bool) (gin.H, int, string) {
	if _, code, msg := s.plazaFetchOwnedAutomation(c, scheduleID, callerID); code != http.StatusOK {
		return nil, code, msg
	}
	isTest := testQuery || plazaMapBool(body["test"], false)
	triggerPath := "/api/v1/automations/" + url.PathEscape(scheduleID) + "/trigger"
	if isTest {
		triggerPath += "?test=true"
	}
	idemKey := firstNonEmpty(
		strings.TrimSpace(c.GetHeader("Idempotency-Key")),
		strings.TrimSpace(c.GetHeader("X-Idempotency-Key")),
		plazaMapString(body["idempotency_key"]),
		uuid.NewString(),
	)
	status, out, err := plazaV1WithHeaders(s, c, http.MethodPost, triggerPath, gin.H{}, map[string]string{
		"Idempotency-Key": idemKey,
	})
	if err != nil || status >= 300 {
		eCode, eMsg := plazaScheduleUpstreamError(status, out, "触发失败")
		return nil, eCode, eMsg
	}
	runRow := plazaMap(out["run"])
	if plazaMapString(runRow["id"]) != "" {
		return gin.H{"ok": true, "run": plazaMapScheduleRun(runRow)}, http.StatusOK, ""
	}
	return gin.H{"ok": true, "result": out}, http.StatusOK, ""
}

func (s *Server) plazaPublicTriggerSchedule(c *gin.Context) {
	body := plazaJSONBody(c)
	out, code, msg := s.plazaTriggerOwnedSchedule(c, c.Param("id"), currentUserID(c), body, c.Query("test") == "true")
	if code != http.StatusOK {
		plazaFail(c, code, msg)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) plazaListOwnedScheduleRuns(c *gin.Context, scheduleID, callerID string) ([]gin.H, int, string) {
	if _, code, msg := s.plazaFetchOwnedAutomation(c, scheduleID, callerID); code != http.StatusOK {
		return nil, code, msg
	}
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations/"+url.PathEscape(scheduleID)+"/runs?limit=25&offset=0", nil)
	if err != nil || status >= 300 {
		eCode, eMsg := plazaScheduleUpstreamError(status, out, "无法读取运行记录")
		return nil, eCode, eMsg
	}
	rawItems, _ := out["items"].([]any)
	runs := make([]gin.H, 0, len(rawItems))
	for _, item := range rawItems {
		runs = append(runs, plazaMapScheduleRun(plazaMap(item)))
	}
	return runs, http.StatusOK, ""
}

func (s *Server) plazaPublicScheduleRuns(c *gin.Context) {
	runs, code, msg := s.plazaListOwnedScheduleRuns(c, c.Param("id"), currentUserID(c))
	if code != http.StatusOK {
		plazaFail(c, code, msg)
		return
	}
	c.JSON(http.StatusOK, gin.H{"runs": runs, "items": runs})
}

func (s *Server) plazaPublicListCredentialForms(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

func (s *Server) plazaPublicDesktopReleases(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": []any{}})
}

// --- Category E: 10 Main Bot & Private Bot Owner Schedule Tools ---

func (s *Server) plazaResolveBotIDForScheduleTool(c *gin.Context, rawBot, currentAgentID string, isMain bool) (string, int, error) {
	q := strings.TrimSpace(rawBot)
	if q == "" || q == "<nil>" || q == currentAgentID {
		return currentAgentID, http.StatusOK, nil
	}
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/agents?tenant="+plazaTenant+"&namespace="+plazaNamespace, nil)
	resolved := q
	if err == nil && status < 300 {
		if items, ok := out["items"].([]any); ok {
			for _, item := range items {
				row := plazaMap(item)
				id := plazaMapString(row["id"])
				disp := firstNonEmpty(plazaMapString(row["displayName"]), plazaMapString(row["name"]))
				if id == q || (disp != "" && disp == q) {
					resolved = id
					break
				}
			}
		}
	}
	if !isMain && resolved != currentAgentID {
		return "", http.StatusForbidden, fmt.Errorf("当前私有 Bot 会话仅允许管理本 Bot 的定时任务，不能操作其他 Bot")
	}
	return resolved, http.StatusOK, nil
}

func (s *Server) plazaListOwnedSchedulesForTool(c *gin.Context, userID, filterAgentID string) ([]gin.H, int, error) {
	status, out, err := s.plazaV1(c, http.MethodGet, "/api/v1/automations?tenant="+plazaTenant+"&namespace="+plazaNamespace+"&limit=100&offset=0", nil)
	if err != nil || status >= 300 {
		return nil, http.StatusBadGateway, fmt.Errorf("无法读取定时任务列表")
	}
	rawItems, _ := out["items"].([]any)
	result := []gin.H{}
	for _, item := range rawItems {
		row := plazaMap(item)
		if !plazaScheduleIsOwnedByCaller(row, userID) {
			continue
		}
		mapped := plazaMapSchedule(row)
		if filterAgentID != "" && plazaMapString(mapped["agent_id"]) != filterAgentID {
			continue
		}
		result = append(result, mapped)
	}
	return result, http.StatusOK, nil
}

func (s *Server) plazaResolveOwnedScheduleForTool(c *gin.Context, userID, currentAgentID string, isMain bool, nameOrID string) (gin.H, int, error) {
	q := strings.TrimSpace(nameOrID)
	if q == "" || q == "<nil>" {
		return nil, http.StatusBadRequest, fmt.Errorf("缺少定时任务名称或 ID")
	}
	list, status, err := s.plazaListOwnedSchedulesForTool(c, userID, "")
	if err != nil {
		return nil, status, err
	}
	var hit gin.H
	for _, item := range list {
		if plazaMapString(item["id"]) == q {
			hit = item
			break
		}
	}
	if hit == nil {
		matches := []gin.H{}
		for _, item := range list {
			if plazaMapString(item["name"]) == q {
				matches = append(matches, item)
			}
		}
		if len(matches) == 1 {
			hit = matches[0]
		} else if len(matches) > 1 {
			ids := make([]string, 0, len(matches))
			for _, m := range matches {
				ids = append(ids, plazaMapString(m["id"]))
			}
			return nil, http.StatusConflict, fmt.Errorf("存在多个同名定时任务「%s」，请指定 ID：%s", q, strings.Join(ids, "、"))
		}
	}
	if hit == nil {
		return nil, http.StatusNotFound, fmt.Errorf("未找到属于当前用户的定时任务：%s", q)
	}
	if !isMain && plazaMapString(hit["agent_id"]) != currentAgentID {
		return nil, http.StatusForbidden, fmt.Errorf("当前私有 Bot 会话仅允许管理本 Bot 的定时任务，不能操作其他 Bot 的定时任务")
	}
	return hit, http.StatusOK, nil
}

func (s *Server) plazaExecuteScheduleTool(c *gin.Context, userID, agentID string, isMain bool, tool string, args map[string]any) (gin.H, int, error) {
	switch tool {
	case "list_schedules":
		filterAgent := ""
		if !isMain {
			targetID, code, err := s.plazaResolveBotIDForScheduleTool(c, plazaMapString(args["bot"]), agentID, false)
			if err != nil {
				return nil, code, err
			}
			filterAgent = targetID
		} else if rawBot := plazaMapString(args["bot"]); rawBot != "" {
			targetID, code, err := s.plazaResolveBotIDForScheduleTool(c, rawBot, agentID, true)
			if err != nil {
				return nil, code, err
			}
			filterAgent = targetID
		}
		items, code, err := s.plazaListOwnedSchedulesForTool(c, userID, filterAgent)
		if err != nil {
			return nil, code, err
		}
		return gin.H{"ok": true, "total": len(items), "items": items}, http.StatusOK, nil

	case "create_schedule":
		targetID, code, err := s.plazaResolveBotIDForScheduleTool(c, plazaMapString(args["bot"]), agentID, isMain)
		if err != nil {
			return nil, code, err
		}
		name := plazaMapString(args["name"])
		cronExpr := firstNonEmpty(plazaMapString(args["cron_expression"]), plazaMapString(args["schedule"]))
		prompt := firstNonEmpty(plazaMapString(args["prompt"]), plazaMapString(args["runbook"]))
		if name == "" || cronExpr == "" || prompt == "" {
			return nil, http.StatusBadRequest, fmt.Errorf("name、cron_expression、prompt 均不能为空")
		}
		timezone := firstNonEmpty(plazaMapString(args["timezone"]), "Asia/Shanghai")
		enabled := plazaMapBool(args["enabled"], true)
		payload := plazaBuildCronAutomationPayload(name, targetID, cronExpr, timezone, prompt, prompt, enabled)
		status, out, postErr := s.plazaV1(c, http.MethodPost, "/api/v1/automations", payload)
		if postErr != nil || status >= 300 {
			eCode, eMsg := plazaScheduleUpstreamError(status, out, "创建定时任务失败")
			return nil, eCode, errors.New(eMsg)
		}
		row := plazaMap(out["automation"])
		if plazaMapString(row["id"]) == "" {
			row = out
		}
		return gin.H{"ok": true, "agent_id": targetID, "schedule": plazaMapSchedule(row)}, http.StatusOK, nil

	case "update_schedule":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		patchBody := map[string]any{}
		if v := plazaMapString(args["name"]); v != "" {
			patchBody["name"] = v
		}
		if v := firstNonEmpty(plazaMapString(args["cron_expression"]), plazaMapString(args["schedule_cron"])); v != "" {
			patchBody["cron_expression"] = v
		}
		if v := firstNonEmpty(plazaMapString(args["prompt"]), plazaMapString(args["runbook"])); v != "" {
			patchBody["prompt"] = v
		}
		if v := plazaMapString(args["timezone"]); v != "" {
			patchBody["timezone"] = v
		}
		updated, uCode, uMsg := s.plazaUpdateOwnedSchedule(c, sid, userID, patchBody)
		if uCode != http.StatusOK {
			return nil, uCode, errors.New(uMsg)
		}
		return gin.H{"ok": true, "schedule_id": sid, "schedule": updated}, http.StatusOK, nil

	case "set_schedule_enabled":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		enabled := plazaMapBool(args["enabled"], true)
		updated, uCode, uMsg := s.plazaUpdateOwnedSchedule(c, sid, userID, map[string]any{"enabled": enabled})
		if uCode != http.StatusOK {
			return nil, uCode, errors.New(uMsg)
		}
		return gin.H{"ok": true, "schedule_id": sid, "enabled": enabled, "schedule": updated}, http.StatusOK, nil

	case "trigger_schedule":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		res, tCode, tMsg := s.plazaTriggerOwnedSchedule(c, sid, userID, map[string]any{"test": plazaMapBool(args["test"], false)}, false)
		if tCode != http.StatusOK {
			return nil, tCode, errors.New(tMsg)
		}
		return gin.H{"ok": true, "schedule_id": sid, "run": res["run"]}, http.StatusOK, nil

	case "list_schedule_runs":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		runs, rCode, rMsg := s.plazaListOwnedScheduleRuns(c, sid, userID)
		if rCode != http.StatusOK {
			return nil, rCode, errors.New(rMsg)
		}
		return gin.H{"ok": true, "schedule_id": sid, "total": len(runs), "runs": runs}, http.StatusOK, nil

	case "delete_schedule":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		dCode, dMsg := s.plazaDeleteOwnedSchedule(c, sid, userID)
		if dCode != http.StatusOK {
			return nil, dCode, errors.New(dMsg)
		}
		return gin.H{"ok": true, "deleted_schedule_id": sid}, http.StatusOK, nil

	case "set_schedule_delivery_targets":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		actor, aStatus, aErr := s.resolveTemplateKBActor(c.Request.Context(), c, userID)
		if aErr != nil {
			return nil, aStatus, aErr
		}
		rawTargets := plazaMapString(args["targets"])
		cleanIDs := []string{}
		if rawTargets != "" {
			if s.db == nil || s.db.Pool == nil {
				return nil, http.StatusServiceUnavailable, fmt.Errorf("数据库不可用")
			}
			rows, qErr := s.db.Pool.Query(c.Request.Context(), `
				SELECT id, name, scope, department, owner_user_id, target_type,
				       webhook_url_enc, webhook_secret_enc, channel_id, open_conversation_id,
				       status, created_at, updated_at
				FROM cp.dingtalk_group_targets
				ORDER BY updated_at DESC, created_at DESC
			`)
			if qErr != nil {
				return nil, http.StatusInternalServerError, fmt.Errorf("查询钉钉推群目标失败")
			}
			allTargets := []dingtalkGroupTargetRow{}
			for rows.Next() {
				var r dingtalkGroupTargetRow
				if rows.Scan(&r.ID, &r.Name, &r.Scope, &r.Department, &r.OwnerUserID, &r.TargetType,
					&r.WebhookURLEnc, &r.WebhookSecretEnc, &r.ChannelID, &r.OpenConversationID,
					&r.Status, &r.CreatedAt, &r.UpdatedAt) == nil && canReadDingTalkTarget(actor, r) {
					allTargets = append(allTargets, r)
				}
			}
			rows.Close()
			seen := map[string]bool{}
			for _, part := range strings.Split(rawTargets, ",") {
				q := strings.TrimSpace(part)
				if q == "" {
					continue
				}
				var matched *dingtalkGroupTargetRow
				for i := range allTargets {
					if allTargets[i].ID == q || strings.TrimSpace(allTargets[i].Name) == q {
						matched = &allTargets[i]
						break
					}
				}
				if matched == nil {
					return nil, http.StatusNotFound, fmt.Errorf("未找到或无权引用钉钉推群目标：%s", q)
				}
				if !seen[matched.ID] {
					seen[matched.ID] = true
					cleanIDs = append(cleanIDs, matched.ID)
				}
			}
		}
		tx, txErr := s.db.Pool.Begin(c.Request.Context())
		if txErr != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("无法开启事务")
		}
		defer tx.Rollback(c.Request.Context())
		if _, err := tx.Exec(c.Request.Context(), "DELETE FROM cp.automation_delivery_targets WHERE automation_id = $1", sid); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("更新推群绑定失败")
		}
		for _, tid := range cleanIDs {
			if _, err := tx.Exec(c.Request.Context(), `
				INSERT INTO cp.automation_delivery_targets (automation_id, target_id, enabled, created_by, created_at)
				VALUES ($1, $2, TRUE, $3, NOW())
			`, sid, tid, actor.UserID); err != nil {
				return nil, http.StatusInternalServerError, fmt.Errorf("写入推群绑定失败")
			}
		}
		if err := tx.Commit(c.Request.Context()); err != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("提交推群绑定失败")
		}
		return gin.H{"ok": true, "schedule_id": sid, "target_ids": cleanIDs}, http.StatusOK, nil

	case "deliver_schedule_briefing":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		taskName := firstNonEmpty(plazaMapString(hit["name"]), "定时简报任务")
		bodyText := firstNonEmpty(plazaMapString(args["body"]), plazaMapString(hit["prompt"]), "手动推送定时任务简报。")
		logs, dErr := s.DeliverAutomationBriefing(c.Request.Context(), sid, "", taskName, "manual", bodyText, time.Now())
		if dErr != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("简报推群失败")
		}
		return gin.H{"ok": true, "schedule_id": sid, "deliveries": logs}, http.StatusOK, nil

	case "list_schedule_delivery_logs":
		hit, code, err := s.plazaResolveOwnedScheduleForTool(c, userID, agentID, isMain, plazaMapString(args["schedule"]))
		if err != nil {
			return nil, code, err
		}
		sid := plazaMapString(hit["id"])
		if s.db == nil || s.db.Pool == nil {
			return gin.H{"ok": true, "schedule_id": sid, "logs": []any{}}, http.StatusOK, nil
		}
		rows, qErr := s.db.Pool.Query(c.Request.Context(), `
			SELECT l.id, l.automation_id, l.run_id, l.target_id, COALESCE(t.name, ''),
			       l.status, l.http_status, l.error_message, l.message_preview, l.created_at
			FROM cp.automation_delivery_logs l
			LEFT JOIN cp.dingtalk_group_targets t ON t.id = l.target_id
			WHERE l.automation_id = $1
			ORDER BY l.created_at DESC
			LIMIT 20
		`, sid)
		if qErr != nil {
			return nil, http.StatusInternalServerError, fmt.Errorf("查询投递日志失败")
		}
		defer rows.Close()
		logs := []AutomationDeliveryLogDTO{}
		for rows.Next() {
			var item AutomationDeliveryLogDTO
			if rows.Scan(&item.ID, &item.AutomationID, &item.RunID, &item.TargetID, &item.TargetName,
				&item.Status, &item.HTTPStatus, &item.ErrorMessage, &item.MessagePreview, &item.CreatedAt) == nil {
				logs = append(logs, item)
			}
		}
		return gin.H{"ok": true, "schedule_id": sid, "total": len(logs), "logs": logs}, http.StatusOK, nil
	}
	return nil, http.StatusNotImplemented, fmt.Errorf("暂不支持管理工具：%s", tool)
}

// --- Web 1:1 Session Writeback on Automation Run Finished (reusing rt.session_events) ---

func extractAutomationTargetAgentID(rule *controlmodel.Automation) string {
	if rule == nil {
		return ""
	}
	if rule.Execution != nil && strings.TrimSpace(rule.Execution.AssigneeRef) != "" {
		return strings.TrimSpace(rule.Execution.AssigneeRef)
	}
	if len(rule.ActionConfig) > 0 {
		var action struct {
			AssigneeRef string `json:"assigneeRef"`
		}
		if json.Unmarshal(rule.ActionConfig, &action) == nil && strings.TrimSpace(action.AssigneeRef) != "" {
			return strings.TrimSpace(action.AssigneeRef)
		}
	}
	return ""
}

func formatAutomationRunWebMessage(taskName, status, body string, executedAt time.Time) string {
	statusLabel := status
	switch status {
	case string(controlmodel.AutomationRunCompleted):
		statusLabel = "已完成"
	case string(controlmodel.AutomationRunFailed):
		statusLabel = "执行失败"
	case string(controlmodel.AutomationRunCancelled):
		statusLabel = "已取消"
	case string(controlmodel.AutomationRunSkipped):
		statusLabel = "已跳过"
	}
	cst := time.FixedZone("UTC+8", 8*3600)
	ts := executedAt.In(cst).Format("2006-01-02 15:04:05")
	trimmedBody := strings.TrimSpace(body)
	if trimmedBody == "" {
		trimmedBody = "任务已执行完成。"
	}
	return fmt.Sprintf("【定时任务回传 · %s】\n状态：%s · 执行时间：%s (UTC+8)\n\n%s", taskName, statusLabel, ts, trimmedBody)
}

// WriteAutomationRunToWebSession appends the finished scheduled run result into the creator's
// active 1:1 web chat session with that Bot in rt.session_events (strictly keyed by createdBy + agent_id).
func (s *Server) WriteAutomationRunToWebSession(ctx context.Context, run *controlmodel.AutomationRun, taskName, body string, executedAt time.Time) (bool, error) {
	if s == nil || s.db == nil || s.db.Pool == nil || run == nil || run.Snapshot == nil {
		return false, nil
	}
	if run.Snapshot.CreatedBy.Type != controlmodel.ActorHuman {
		return false, nil
	}
	creatorID := strings.TrimSpace(run.Snapshot.CreatedBy.Ref)
	agentID := extractAutomationTargetAgentID(run.Snapshot)
	if creatorID == "" || agentID == "" {
		return false, nil
	}
	if !s.pgTableExists(ctx, "rt.chat_conversations") || !s.pgTableExists(ctx, "rt.session_events") {
		return false, nil
	}
	tenant := firstNonEmpty(strings.TrimSpace(run.Tenant), plazaTenant)
	ns := firstNonEmpty(strings.TrimSpace(run.Namespace), plazaNamespace)

	agentUUID, parseErr := uuid.Parse(agentID)
	if parseErr != nil {
		return false, nil
	}
	var chatID, sessionFK uuid.UUID
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, session_fk
		FROM rt.chat_conversations
		WHERE tenant = $1 AND namespace = $2
		  AND creator_ref = $3 AND agent_id = $4
		  AND status = 'active'
		ORDER BY updated_at DESC, created_at DESC
		LIMIT 1
	`, tenant, ns, creatorID, agentUUID).Scan(&chatID, &sessionFK)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	content := formatAutomationRunWebMessage(taskName, string(run.Status), body, executedAt)
	metaRaw, _ := json.Marshal(map[string]any{
		"source":          "automation_run",
		"automationId":    run.AutomationID.String(),
		"automationRunId": run.ID.String(),
		"status":          string(run.Status),
	})

	for attempt := 0; attempt < 3; attempt++ {
		tx, txErr := s.db.Pool.Begin(ctx)
		if txErr != nil {
			return false, txErr
		}
		// Serialize writebacks and recheck that this conversation remains active and owned by the creator.
		var lockedChat uuid.UUID
		if lockErr := tx.QueryRow(ctx, "SELECT id FROM rt.chat_conversations WHERE id=$1 AND session_fk=$2 AND tenant=$3 AND namespace=$4 AND creator_ref=$5 AND agent_id=$6 AND status='active' FOR UPDATE",
			chatID, sessionFK, tenant, ns, creatorID, agentUUID).Scan(&lockedChat); lockErr != nil {
			_ = tx.Rollback(ctx)
			if errors.Is(lockErr, pgx.ErrNoRows) {
				return false, nil
			}
			return false, lockErr
		}
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM rt.session_events
				WHERE session_fk = $1 AND framework_meta->>'automationRunId' = $2
			)
		`, sessionFK, run.ID.String()).Scan(&exists); err != nil {
			_ = tx.Rollback(ctx)
			return false, err
		}
		if exists {
			_ = tx.Rollback(ctx)
			return false, nil
		}

		var nextSeq int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(seq), 0) + 1
			FROM rt.session_events
			WHERE session_fk = $1
		`, sessionFK).Scan(&nextSeq); err != nil {
			_ = tx.Rollback(ctx)
			return false, err
		}

		var insertedID int64
		insertErr := tx.QueryRow(ctx, `
			INSERT INTO rt.session_events (
				session_fk, seq, event_type, role, content, framework_meta, occurred_at
			) VALUES ($1, $2, 'agent.message', 'assistant', $3, $4::jsonb, $5)
			ON CONFLICT (session_fk, seq) DO NOTHING
			RETURNING id
		`, sessionFK, nextSeq, content, string(metaRaw), executedAt.UTC()).Scan(&insertedID)
		if insertErr != nil {
			_ = tx.Rollback(ctx)
			if errors.Is(insertErr, pgx.ErrNoRows) {
				continue
			}
			return false, insertErr
		}
		if _, err := tx.Exec(ctx, "SELECT pg_notify('aistio_session_events', $1)", sessionFK.String()); err != nil {
			_ = tx.Rollback(ctx)
			return false, fmt.Errorf("postgres events notify: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, fmt.Errorf("session event seq conflict after retries")
}

// WriteAutomationRunToWebSessionAsync writes the finished run result into the creator's 1:1 web
// session in an isolated goroutine so DB issues never block automation reconciliation.
func (s *Server) WriteAutomationRunToWebSessionAsync(run *controlmodel.AutomationRun, taskName, body string, executedAt time.Time) {
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("automation web session writeback panicked", "recover", rec)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := s.WriteAutomationRunToWebSession(ctx, run, taskName, body, executedAt); err != nil {
			slog.Warn("automation web session writeback error", "error", err)
		}
	}()
}
