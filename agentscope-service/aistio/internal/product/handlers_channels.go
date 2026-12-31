// Copyright 2024-2026 the original author or authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spring-ai-alibaba/aistio/internal/secretcrypto"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

var channelSecretKeys = map[string]bool{
	"appKey": true, "appSecret": true, "clientId": true, "clientSecret": true, "token": true, "botToken": true,
	"webhookSecret": true, "signingSecret": true, "secret": true, "password": true,
	"accessToken": true, "refreshToken": true, "apiKey": true, "webhookToken": true,
	"encodingAesKey": true, "encryptKey": true, "verificationToken": true,
}

const secretMask = "********"

func (s *Server) registerChannels(r gin.IRouter) {
	s.registerChannelWork(r)
	r.GET("/api/channels", s.listChannels)
	r.GET("/api/channels/types", s.listChannelTypes)
	r.GET("/api/channels/:channelId", s.getChannel)
	r.POST("/api/channels", s.createChannel)
	r.PUT("/api/channels/:channelId", s.updateChannel)
	r.DELETE("/api/channels/:channelId", s.deleteChannel)
	r.POST("/api/channels/:channelId/enable", s.enableChannel)
	r.POST("/api/channels/:channelId/disable", s.disableChannel)

	r.GET("/api/agents/:id/bindings", s.listAgentBindings)
	r.PUT("/api/agents/:id/bindings", s.replaceAgentBindings)
	r.POST("/api/agents/:id/bindings", s.addAgentBinding)
	r.PUT("/api/agents/:id/bindings/:index", s.updateAgentBinding)
	r.DELETE("/api/agents/:id/bindings/:index", s.deleteAgentBinding)
	r.POST("/api/agents/:id/channels/:channelId/default", s.setChannelDefault)

	r.GET("/api/agents/:id/presences", s.listAgentPresences)
	r.POST("/api/agents/:id/presences", s.createAgentPresence)
	r.GET("/api/agents/:id/presences/:channelId", s.getAgentPresence)
	r.PUT("/api/agents/:id/presences/:channelId", s.updateAgentPresence)
	r.DELETE("/api/agents/:id/presences/:channelId", s.deleteAgentPresence)
}

type channelRow struct {
	ChannelID         string
	OwnerID           string
	Type              string
	DmScope           *string
	DefaultAgentID    *string
	Disabled          bool
	PropertiesJSON    *string
	SecretsCiphertext []byte
	BindingsJSON      *string
	RuntimeStarted    bool
	RuntimeError      *string
	CreatedAt         int64
	UpdatedAt         int64
}

const channelSelect = `SELECT channel_id, owner_id, type, dm_scope, default_agent_id, disabled,
	properties_json, secrets_ciphertext, bindings_json,
	COALESCE(runtime_started, FALSE), runtime_error,
	created_at, updated_at FROM channels`

func (s *Server) scanChannel(sc interface{ Scan(dest ...any) error }) (channelRow, error) {
	var ch channelRow
	err := sc.Scan(
		&ch.ChannelID, &ch.OwnerID, &ch.Type, &ch.DmScope, &ch.DefaultAgentID, &ch.Disabled,
		&ch.PropertiesJSON, &ch.SecretsCiphertext, &ch.BindingsJSON,
		&ch.RuntimeStarted, &ch.RuntimeError,
		&ch.CreatedAt, &ch.UpdatedAt,
	)
	return ch, err
}

func (s *Server) loadChannel(ctx context.Context, channelID string) (channelRow, error) {
	return s.scanChannel(s.db.Pool.QueryRow(ctx, channelSelect+` WHERE channel_id=$1`, channelID))
}

func (ch channelRow) infoJSON() gin.H {
	return gin.H{
		"channelId":      ch.ChannelID,
		"type":           ch.Type,
		"dmScope":        nullStrPtr(ch.DmScope),
		"defaultAgentId": nullStrPtr(ch.DefaultAgentID),
		"disabled":       ch.Disabled,
		"started":        ch.RuntimeStarted,
		"lastError":      nullStrPtr(ch.RuntimeError),
	}
}

func (ch channelRow) detailJSON(maskSecrets bool) gin.H {
	props := parseJSONRaw(deref(ch.PropertiesJSON))
	if maskSecrets {
		props = maskChannelProperties(props)
	}
	bindings := parseJSONArray(deref(ch.BindingsJSON))
	return gin.H{
		"channelId":      ch.ChannelID,
		"type":           ch.Type,
		"dmScope":        nullStrPtr(ch.DmScope),
		"defaultAgentId": nullStrPtr(ch.DefaultAgentID),
		"disabled":       ch.Disabled,
		"started":        ch.RuntimeStarted,
		"lastError":      nullStrPtr(ch.RuntimeError),
		"properties":     props,
		"bindings":       bindings,
	}
}

func (ch channelRow) fullConfigJSON() gin.H {
	out := gin.H{
		"channelId":      ch.ChannelID,
		"type":           ch.Type,
		"ownerId":        ch.OwnerID,
		"dmScope":        nullStrPtr(ch.DmScope),
		"defaultAgentId": nullStrPtr(ch.DefaultAgentID),
		"disabled":       ch.Disabled,
		"properties":     parseJSONRaw(deref(ch.PropertiesJSON)),
		"bindings":       parseJSONArray(deref(ch.BindingsJSON)),
	}
	return out
}

func parseJSONArray(s string) []any {
	if s == "" || s == "null" {
		return []any{}
	}
	var out []any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return []any{}
	}
	if out == nil {
		return []any{}
	}
	return out
}

func maskChannelProperties(v any) any {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		if v == nil {
			return gin.H{}
		}
		return v
	}
	out := make(map[string]any, len(m))
	for k, val := range m {
		if channelSecretKeys[k] {
			if str, ok := val.(string); ok && str != "" {
				out[k] = secretMask
				continue
			}
		}
		out[k] = val
	}
	return out
}

func (s *Server) listChannels(c *gin.Context) {
	owner := currentResourceOwner(c)
	restricted, allowedIDs := resourceFilter(c)
	rows, err := s.db.Pool.Query(c.Request.Context(),
		channelSelect+` WHERE owner_id=$1 AND (NOT $2::boolean OR channel_id=ANY($3::text[])) ORDER BY channel_id`, owner, restricted, allowedIDs)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	list := []gin.H{}
	for rows.Next() {
		ch, err := s.scanChannel(rows)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		info := ch.infoJSON()
		cfg, configErr := s.loadChannelWorkSettings(c.Request.Context(), ch.ChannelID)
		if configErr != nil {
			writeErr(c, 500, "cannot read channel work settings")
			return
		}
		targets := []ChannelTarget{}
		if cfg.DefaultTarget.TargetRef != "" {
			targets = append(targets, cfg.DefaultTarget)
		}
		for _, route := range cfg.Routes {
			targets = append(targets, route.ChannelTarget)
		}
		info["workEnabled"], info["workTargets"] = cfg.Enabled, targets
		list = append(list, info)
	}
	c.JSON(http.StatusOK, list)
}

func (s *Server) listChannelTypes(c *gin.Context) {
	c.JSON(http.StatusOK, supportedChannelTypes)
}

func (s *Server) getChannel(c *gin.Context) {
	ch, err := s.loadChannel(c.Request.Context(), c.Param("channelId"))
	if err != nil || ch.OwnerID != currentResourceOwner(c) {
		writeErr(c, http.StatusNotFound, "Channel not found: "+c.Param("channelId"))
		return
	}
	c.JSON(http.StatusOK, s.channelDetailJSON(ch, true))
}

type channelUpsertReq struct {
	ChannelID      string  `json:"channelId"`
	Type           string  `json:"type"`
	DmScope        *string `json:"dmScope"`
	DefaultAgentID *string `json:"defaultAgentId"`
	Disabled       *bool   `json:"disabled"`
	Properties     any     `json:"properties"`
	Bindings       any     `json:"bindings"`
}

func mergeChannelProperties(existingJSON *string, incoming any) string {
	if incoming == nil {
		return deref(existingJSON)
	}
	incomingMap, ok := incoming.(map[string]any)
	if !ok {
		return mustJSON(incoming)
	}
	existing := map[string]any{}
	if existingJSON != nil && *existingJSON != "" && *existingJSON != "null" {
		_ = json.Unmarshal([]byte(*existingJSON), &existing)
	}
	for k, v := range incomingMap {
		if channelSecretKeys[k] {
			if str, ok := v.(string); ok && str == secretMask {
				continue
			}
		}
		if v == nil {
			delete(existing, k)
		} else {
			existing[k] = v
		}
	}
	return mustJSON(existing)
}

func mergeChannelPropertiesMap(existing map[string]any, incoming map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range incoming {
		if channelSecretKeys[k] {
			if str, ok := v.(string); ok && str == secretMask {
				continue
			}
		}
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func boolProp(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if b, ok := v.(bool); ok && b {
				return true
			}
		}
	}
	return false
}

func normalizeAllowedGroupIDs(raw any) []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || seen[trimmed] {
			return
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	switch v := raw.(type) {
	case []string:
		for _, item := range v {
			for _, part := range strings.Split(item, ",") {
				add(part)
			}
		}
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				for _, part := range strings.Split(s, ",") {
					add(part)
				}
			}
		}
	case string:
		for _, part := range strings.Split(v, ",") {
			add(part)
		}
	}
	return out
}

func stringSliceProp(props map[string]any, keys ...string) []string {
	for _, k := range keys {
		if raw, ok := props[k]; ok && raw != nil {
			return normalizeAllowedGroupIDs(raw)
		}
	}
	return nil
}

func normalizeGroupBindings(raw any) map[string]string {
	out := map[string]string{}
	switch v := raw.(type) {
	case map[string]string:
		for k, val := range v {
			tk := strings.TrimSpace(k)
			tv := strings.TrimSpace(val)
			if tk != "" && tv != "" {
				out[tk] = tv
			}
		}
	case map[string]any:
		for k, val := range v {
			tk := strings.TrimSpace(k)
			tv, _ := val.(string)
			tv = strings.TrimSpace(tv)
			if tk != "" && tv != "" {
				out[tk] = tv
			}
		}
	}
	return out
}

func groupBindingsProp(props map[string]any) map[string]string {
	for _, k := range []string{"groupBindings", "group_bindings"} {
		if raw, ok := props[k]; ok && raw != nil {
			return normalizeGroupBindings(raw)
		}
	}
	return map[string]string{}
}

func normalizeAllowUnboundDmInput(props map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range props {
		out[k] = v
	}
	if raw, ok := out["allowUnboundDm"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundDm"] = b
		delete(out, "allow_unbound_dm")
	} else if raw, ok := out["allow_unbound_dm"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundDm"] = b
		delete(out, "allow_unbound_dm")
	}
	if raw, ok := out["allowGroupChat"]; ok {
		b, _ := raw.(bool)
		out["allowGroupChat"] = b
		delete(out, "allow_group_chat")
	} else if raw, ok := out["allow_group_chat"]; ok {
		b, _ := raw.(bool)
		out["allowGroupChat"] = b
		delete(out, "allow_group_chat")
	}
	if raw, ok := out["allowUnboundGroup"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundGroup"] = b
		delete(out, "allow_unbound_group")
	} else if raw, ok := out["allow_unbound_group"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundGroup"] = b
		delete(out, "allow_unbound_group")
	}
	if raw, ok := out["allowedGroupIds"]; ok {
		out["allowedGroupIds"] = normalizeAllowedGroupIDs(raw)
		delete(out, "allowed_group_ids")
	} else if raw, ok := out["allowed_group_ids"]; ok {
		out["allowedGroupIds"] = normalizeAllowedGroupIDs(raw)
		delete(out, "allowed_group_ids")
	}
	if raw, ok := out["groupBindings"]; ok {
		out["groupBindings"] = normalizeGroupBindings(raw)
		delete(out, "group_bindings")
	} else if raw, ok := out["group_bindings"]; ok {
		out["groupBindings"] = normalizeGroupBindings(raw)
		delete(out, "group_bindings")
	}
	if raw, ok := out["autoAnswerFromKnowledge"]; ok {
		b, _ := raw.(bool)
		out["autoAnswerFromKnowledge"] = b
		delete(out, "auto_answer_from_knowledge")
	} else if raw, ok := out["auto_answer_from_knowledge"]; ok {
		b, _ := raw.(bool)
		out["autoAnswerFromKnowledge"] = b
		delete(out, "auto_answer_from_knowledge")
	}
	return out
}

// normalizeDingTalkProperties fills dingtalk robotCode from appKey whenever
// robotCode is omitted/blank or the caller explicitly requests restoring default,
// and normalizes allowUnboundDm / allow_unbound_dm into a canonical boolean allowUnboundDm.
func normalizeDingTalkProperties(typ string, props map[string]any) map[string]any {
	out := normalizeAllowUnboundDmInput(props)
	if typ != "dingtalk" {
		return out
	}
	if raw, ok := out["allowUnboundDm"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundDm"] = b
	} else {
		out["allowUnboundDm"] = false
	}
	if raw, ok := out["allowGroupChat"]; ok {
		b, _ := raw.(bool)
		out["allowGroupChat"] = b
	} else {
		out["allowGroupChat"] = false
	}
	if raw, ok := out["allowUnboundGroup"]; ok {
		b, _ := raw.(bool)
		out["allowUnboundGroup"] = b
	} else {
		out["allowUnboundGroup"] = false
	}
	if raw, ok := out["allowedGroupIds"]; ok {
		out["allowedGroupIds"] = normalizeAllowedGroupIDs(raw)
	} else {
		out["allowedGroupIds"] = []string{}
	}
	if raw, ok := out["groupBindings"]; ok {
		out["groupBindings"] = normalizeGroupBindings(raw)
	} else {
		out["groupBindings"] = map[string]string{}
	}
	if raw, ok := out["autoAnswerFromKnowledge"]; ok {
		b, _ := raw.(bool)
		out["autoAnswerFromKnowledge"] = b
	} else {
		out["autoAnswerFromKnowledge"] = false
	}
	out["autoAnswerGroups"] = autoAnswerGroupsFromProps(out)
	delete(out, "auto_answer_groups")
	if name := strings.TrimSpace(stringProp(out, "autoAnswerBotName", "auto_answer_bot_name")); name != "" {
		out["autoAnswerBotName"] = name
	}
	delete(out, "auto_answer_bot_name")
	if owner := strings.TrimSpace(stringProp(out, "autoAnswerDwsOwnerId", "auto_answer_dws_owner_id")); owner != "" {
		out["autoAnswerDwsOwnerId"] = owner
	}
	delete(out, "auto_answer_dws_owner_id")
	if robot := strings.TrimSpace(stringProp(out, "autoAnswerRobotOpenId", "auto_answer_robot_open_id")); robot != "" {
		out["autoAnswerRobotOpenId"] = robot
	}
	delete(out, "auto_answer_robot_open_id")
	if mode := normalizeDataScopeMode(out, false); mode != dataScopeModeLegacy {
		out["dataScopeMode"] = mode
		delete(out, "data_scope_mode")
	}
	sameAsAppKey := boolProp(out, "robotCodeSameAsAppKey", "robot_code_same_as_app_key")
	delete(out, "robotCodeSameAsAppKey")
	delete(out, "robot_code_same_as_app_key")
	appKey, _ := out["appKey"].(string)
	appKey = strings.TrimSpace(appKey)
	if appKey != "" {
		out["appKey"] = appKey
	}
	robotCode, _ := out["robotCode"].(string)
	robotCode = strings.TrimSpace(robotCode)
	if sameAsAppKey || robotCode == "" {
		if appKey != "" {
			out["robotCode"] = appKey
		} else {
			delete(out, "robotCode")
		}
	} else {
		out["robotCode"] = robotCode
	}
	// Progress feedback & thinking summary fields
	if raw, ok := out["progress_feedback"]; ok {
		if _, exists := out["progressFeedback"]; !exists {
			out["progressFeedback"] = raw
		}
		delete(out, "progress_feedback")
	}
	mode := "card"
	if raw, ok := out["progressFeedback"]; ok && raw != nil {
		if s, ok := raw.(string); ok {
			trimmed := strings.ToLower(strings.TrimSpace(s))
			if trimmed != "" {
				mode = trimmed
			}
		} else {
			mode = strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
		}
	}
	out["progressFeedback"] = mode

	if raw, ok := out["show_thinking_summary"]; ok {
		if _, exists := out["showThinkingSummary"]; !exists {
			out["showThinkingSummary"] = raw
		}
		delete(out, "show_thinking_summary")
	}
	if raw, ok := out["showThinkingSummary"]; ok && raw != nil {
		if b, isBool := raw.(bool); isBool {
			out["showThinkingSummary"] = b
		} else {
			s := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
			out["showThinkingSummary"] = s != "false" && s != "0"
		}
	} else {
		out["showThinkingSummary"] = true
	}

	if raw, ok := out["thinking_summary_max_chars"]; ok {
		if _, exists := out["thinkingSummaryMaxChars"]; !exists {
			out["thinkingSummaryMaxChars"] = raw
		}
		delete(out, "thinking_summary_max_chars")
	}
	if raw, ok := out["thinkingSummaryMaxChars"]; ok && raw != nil {
		switch n := raw.(type) {
		case int:
			out["thinkingSummaryMaxChars"] = n
		case int64:
			out["thinkingSummaryMaxChars"] = int(n)
		case float64:
			if n == float64(int(n)) {
				out["thinkingSummaryMaxChars"] = int(n)
			} else {
				out["thinkingSummaryMaxChars"] = n
			}
		case string:
			trimmed := strings.TrimSpace(n)
			if trimmed == "" {
				out["thinkingSummaryMaxChars"] = 600
			} else if parsed, err := strconv.Atoi(trimmed); err == nil {
				out["thinkingSummaryMaxChars"] = parsed
			} else {
				out["thinkingSummaryMaxChars"] = trimmed
			}
		}
	} else {
		out["thinkingSummaryMaxChars"] = 600
	}

	if raw, ok := out["ai_card_template_id"]; ok {
		if _, exists := out["aiCardTemplateId"]; !exists {
			out["aiCardTemplateId"] = raw
		}
		delete(out, "ai_card_template_id")
	}
	if raw, ok := out["aiCardTemplateId"]; ok && raw != nil {
		tpl := strings.TrimSpace(fmt.Sprint(raw))
		if tpl == "" {
			delete(out, "aiCardTemplateId")
		} else {
			out["aiCardTemplateId"] = tpl
		}
	}

	if raw, ok := out["ai_card_content_key"]; ok {
		if _, exists := out["aiCardContentKey"]; !exists {
			out["aiCardContentKey"] = raw
		}
		delete(out, "ai_card_content_key")
	}
	contentKey := "content"
	if raw, ok := out["aiCardContentKey"]; ok && raw != nil {
		if trimmed := strings.TrimSpace(fmt.Sprint(raw)); trimmed != "" {
			contentKey = trimmed
		}
	}
	out["aiCardContentKey"] = contentKey
	return out
}

func (s *Server) isPublicNamespaceOwner(ctx context.Context, owner string) bool {
	if !strings.HasPrefix(owner, "namespace:") || s.channelWork == nil {
		return false
	}
	ns, err := s.channelWork.Namespace(ctx, owner)
	return err == nil && ns != nil && (ns.Kind == "global" || ns.Kind == "shared")
}

func (s *Server) validateUnboundChannelPolicy(ctx context.Context, owner string, props map[string]any, defaultAgentID *string) (int, string) {
	allowUnboundDm := boolProp(props, "allowUnboundDm", "allow_unbound_dm")
	allowUnboundGroup := boolProp(props, "allowUnboundGroup", "allow_unbound_group")
	if channelDataScopeMode(props) == dataScopeModeShared {
		return 0, ""
	}
	if !allowUnboundDm && !allowUnboundGroup {
		return 0, ""
	}
	if !s.isPublicNamespaceOwner(ctx, owner) {
		if allowUnboundGroup {
			return http.StatusForbidden, "allowUnboundGroup is only allowed for public/shared namespace channels"
		}
		return http.StatusForbidden, "allowUnboundDm is only allowed for public/shared namespace channels"
	}
	if defaultAgentID != nil && strings.TrimSpace(*defaultAgentID) != "" {
		agentID := strings.TrimSpace(*defaultAgentID)
		a, err := s.loadAgent(ctx, owner, agentID)
		if err != nil || a.OwnerID != owner || !strings.HasPrefix(a.OwnerID, "namespace:") {
			var existsElsewhere bool
			_ = s.db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE agent_id=$1 AND archived_at IS NULL)", agentID).Scan(&existsElsewhere)
			if existsElsewhere {
				if allowUnboundGroup {
					return http.StatusForbidden, "allowUnboundGroup channel can only bind agents in the same public namespace"
				}
				return http.StatusForbidden, "allowUnboundDm channel can only bind agents in the same public namespace"
			}
			return http.StatusNotFound, "agent not found"
		}
	}
	if allowUnboundGroup {
		for _, mappedAgentID := range groupBindingsProp(props) {
			a, err := s.loadAgent(ctx, owner, mappedAgentID)
			if err != nil || a.OwnerID != owner || !strings.HasPrefix(a.OwnerID, "namespace:") {
				var existsElsewhere bool
				_ = s.db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM agents WHERE agent_id=$1 AND archived_at IS NULL)", mappedAgentID).Scan(&existsElsewhere)
				if existsElsewhere {
					return http.StatusForbidden, "allowUnboundGroup groupBindings can only bind agents in the same public namespace"
				}
				return http.StatusNotFound, "agent not found"
			}
		}
	}
	return 0, ""
}

func (s *Server) requireEnterpriseChannelAdmin(c *gin.Context) bool {
	uid := strings.TrimSpace(currentUserID(c))
	if uid == "" {
		writeErr(c, http.StatusForbidden, "仅企业管理员可管理企业级通道")
		return false
	}
	ok, err := s.isEnterpriseAdmin(c.Request.Context(), uid)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return false
	}
	if !ok {
		writeErr(c, http.StatusForbidden, "仅企业管理员可管理企业级通道")
		return false
	}
	return true
}

// Enterprise channels are owned by the enterprise default namespace
// ("namespace:<tenant>:default"). Personal channels are owned by the individual
// account. Other shared namespaces are public spaces and keep their original
// member permissions, so they are not treated as enterprise channels.
func isEnterpriseChannelOwner(owner string) bool {
	parts := strings.Split(strings.TrimSpace(owner), ":")
	return len(parts) == 3 && parts[0] == "namespace" && parts[1] != "" && parts[2] == "default"
}

// requireChannelAdminIfEnterprise enforces enterprise-admin rights only for enterprise channels.
func (s *Server) requireChannelAdminIfEnterprise(c *gin.Context, owner string) bool {
	if !isEnterpriseChannelOwner(owner) {
		return true
	}
	return s.requireEnterpriseChannelAdmin(c)
}

// authorizeExistingChannel loads the target channel before deciding whether admin rights apply.
// Channels outside the caller's owner scope keep the original 404 response.
func (s *Server) authorizeExistingChannel(c *gin.Context, channelID string) bool {
	ch, err := s.loadChannel(c.Request.Context(), channelID)
	if err != nil || ch.OwnerID != currentResourceOwner(c) {
		writeErr(c, http.StatusNotFound, "Channel not found: "+channelID)
		return false
	}
	return s.requireChannelAdminIfEnterprise(c, ch.OwnerID)
}

func (s *Server) createChannel(c *gin.Context) {
	if !s.requireChannelAdminIfEnterprise(c, currentResourceOwner(c)) {
		return
	}
	var req channelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	channelID := strings.TrimSpace(req.ChannelID)
	if channelID == "" {
		channelID = shortID("ch_")
	}
	typ := strings.TrimSpace(req.Type)
	if typ == "" {
		writeTextErr(c, http.StatusBadRequest, "type is required")
		return
	}
	if !knownChannelType(typ) {
		writeTextErr(c, http.StatusBadRequest, "Unknown channel type: "+typ)
		return
	}
	incomingProps := normalizeDingTalkProperties(typ, propsAsMap(req.Properties))
	if typ == "dingtalk" {
		incomingProps["dataScopeMode"] = normalizeDataScopeMode(incomingProps, true)
		delete(incomingProps, "data_scope_mode")
	}
	if missing, err := validateChannelProperties(typ, incomingProps, nil, false); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "missingFields": missing})
		return
	}
	owner := currentResourceOwner(c)
	if status, msg := s.validateUnboundChannelPolicy(c.Request.Context(), owner, incomingProps, req.DefaultAgentID); status != 0 {
		writeErr(c, status, msg)
		return
	}
	if incomingProps["autoAnswerFromKnowledge"] == true {
		incomingProps["autoAnswerDwsOwnerId"] = currentUserID(c)
	}
	if status, msg := s.validateAutoAnswerChannelPolicy(c.Request.Context(), currentUserID(c), incomingProps); status != 0 {
		writeErr(c, status, msg)
		return
	}
	if req.DefaultAgentID != nil && strings.TrimSpace(*req.DefaultAgentID) != "" {
		if _, err := s.resolveAccessibleAgent(c.Request.Context(), owner, currentUserID(c), strings.TrimSpace(*req.DefaultAgentID)); err != nil {
			if errors.Is(err, errAgentAccessDenied) {
				writeErr(c, http.StatusForbidden, "agent access denied")
				return
			}
			writeErr(c, http.StatusNotFound, "agent not found")
			return
		}
	}
	disabled := false
	if req.Disabled != nil {
		disabled = *req.Disabled
	}
	dmScope := req.DmScope
	if dmScope == nil || strings.TrimSpace(*dmScope) == "" {
		def := "PER_PEER"
		dmScope = &def
	} else {
		s := strings.ToUpper(strings.TrimSpace(*dmScope))
		if s != "MAIN" && s != "PER_PEER" {
			writeTextErr(c, http.StatusBadRequest, "dmScope must be MAIN or PER_PEER")
			return
		}
		dmScope = &s
	}
	now := nowMillis()
	props, secretsCT, encErr := s.splitEncryptChannelProperties(incomingProps)
	if encErr != nil {
		if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
			writeMissingMasterKey(c)
		} else {
			writeTextErr(c, http.StatusInternalServerError, encErr.Error())
		}
		return
	}
	bindings := "[]"
	if req.Bindings != nil {
		bindings = mustJSON(req.Bindings)
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO channels (channel_id, owner_id, type, dm_scope, default_agent_id, disabled,
		 properties_json, secrets_ciphertext, bindings_json, created_at, updated_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)`,
		channelID, owner, typ, nullStrPtrVal(dmScope), nullStrPtrVal(req.DefaultAgentID),
		disabled, nullStr(props), secretsCT, bindings, now)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate") || strings.Contains(err.Error(), "unique") {
			writeTextErr(c, http.StatusConflict, "Channel already exists: "+channelID)
			return
		}
		writeTextErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.syncAgentBindingsFromChannel(c.Request.Context(), owner, channelID, bindings)
	ch, _ := s.loadChannel(c.Request.Context(), channelID)
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.create", "channel", channelID, "success", "api", map[string]any{"channelId": channelID, "type": ch.Type, "defaultAgentId": deref(ch.DefaultAgentID), "properties": maskChannelProperties(parseJSONRaw(deref(ch.PropertiesJSON)))})
	c.JSON(http.StatusOK, s.channelDetailJSON(ch, true))
}

func nullStrPtrVal(p *string) any {
	if p == nil {
		return nil
	}
	t := strings.TrimSpace(*p)
	if t == "" {
		return nil
	}
	return t
}

func (s *Server) updateChannel(c *gin.Context) {
	channelID := c.Param("channelId")
	ch, err := s.loadChannel(c.Request.Context(), channelID)
	if err != nil || ch.OwnerID != currentResourceOwner(c) {
		writeErr(c, http.StatusNotFound, "Channel not found: "+channelID)
		return
	}
	if !s.requireChannelAdminIfEnterprise(c, ch.OwnerID) {
		return
	}
	var req channelUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	typ := ch.Type
	if strings.TrimSpace(req.Type) != "" {
		typ = strings.TrimSpace(req.Type)
		if !knownChannelType(typ) {
			writeTextErr(c, http.StatusBadRequest, "Unknown channel type: "+typ)
			return
		}
	}
	existingProps := normalizeAllowUnboundDmInput(s.decryptChannelPropertiesMap(ch))
	incomingProps := normalizeAllowUnboundDmInput(propsAsMap(req.Properties))
	mergedProps := normalizeDingTalkProperties(typ, mergeChannelPropertiesMap(existingProps, incomingProps))
	if missing, err := validateChannelProperties(typ, mergedProps, existingProps, true); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "missingFields": missing})
		return
	}
	effectiveDefaultAgent := ch.DefaultAgentID
	if req.DefaultAgentID != nil {
		effectiveDefaultAgent = req.DefaultAgentID
	}
	if status, msg := s.validateUnboundChannelPolicy(c.Request.Context(), ch.OwnerID, mergedProps, effectiveDefaultAgent); status != 0 {
		writeErr(c, status, msg)
		return
	}
	if mergedProps["autoAnswerFromKnowledge"] == true {
		mergedProps["autoAnswerDwsOwnerId"] = currentUserID(c)
	}
	if status, msg := s.validateAutoAnswerChannelPolicy(c.Request.Context(), currentUserID(c), mergedProps); status != 0 {
		writeErr(c, status, msg)
		return
	}
	if req.DefaultAgentID != nil && strings.TrimSpace(*req.DefaultAgentID) != "" {
		if _, err := s.resolveAccessibleAgent(c.Request.Context(), ch.OwnerID, currentUserID(c), strings.TrimSpace(*req.DefaultAgentID)); err != nil {
			if errors.Is(err, errAgentAccessDenied) {
				writeErr(c, http.StatusForbidden, "agent access denied")
				return
			}
			writeErr(c, http.StatusNotFound, "agent not found")
			return
		}
	}
	dmScope := ch.DmScope
	if req.DmScope != nil {
		sVal := strings.ToUpper(strings.TrimSpace(*req.DmScope))
		if sVal != "" && sVal != "MAIN" && sVal != "PER_PEER" {
			writeTextErr(c, http.StatusBadRequest, "dmScope must be MAIN or PER_PEER")
			return
		}
		if sVal == "" {
			dmScope = nil
		} else {
			dmScope = &sVal
		}
	}
	defaultAgent := ch.DefaultAgentID
	if req.DefaultAgentID != nil {
		defaultAgent = req.DefaultAgentID
	}
	disabled := ch.Disabled
	if req.Disabled != nil {
		disabled = *req.Disabled
	}
	props := deref(ch.PropertiesJSON)
	secretsCT := ch.SecretsCiphertext
	if req.Properties != nil || typ != ch.Type {
		var encErr error
		props, secretsCT, encErr = s.splitEncryptChannelProperties(mergedProps)
		if encErr != nil {
			if errors.Is(encErr, secretcrypto.ErrVaultMasterKeyMissing) {
				writeMissingMasterKey(c)
			} else {
				writeErr(c, http.StatusInternalServerError, encErr.Error())
			}
			return
		}
	}
	bindings := deref(ch.BindingsJSON)
	if req.Bindings != nil {
		bindings = mustJSON(req.Bindings)
	}
	now := nowMillis()
	var updateSQL string
	if disabled {
		updateSQL = `UPDATE channels SET type=$1, dm_scope=$2, default_agent_id=$3, disabled=$4,
		 properties_json=$5, secrets_ciphertext=$6, bindings_json=$7, runtime_started=FALSE, runtime_error=NULL,
		 runtime_updated_at=$8, updated_at=$8 WHERE channel_id=$9`
	} else {
		updateSQL = `UPDATE channels SET type=$1, dm_scope=$2, default_agent_id=$3, disabled=$4,
		 properties_json=$5, secrets_ciphertext=$6, bindings_json=$7, updated_at=$8 WHERE channel_id=$9`
	}
	_, err = s.db.Pool.Exec(c.Request.Context(), updateSQL,
		typ, nullStrPtrVal(dmScope), nullStrPtrVal(defaultAgent), disabled,
		nullStr(props), secretsCT, bindings, now, channelID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Bindings != nil {
		_ = s.syncAgentBindingsFromChannel(c.Request.Context(), ch.OwnerID, channelID, bindings)
	}
	out, _ := s.loadChannel(c.Request.Context(), channelID)
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.update", "channel", channelID, "success", "api", map[string]any{"channelId": channelID, "type": out.Type, "defaultAgentId": deref(out.DefaultAgentID), "properties": maskChannelProperties(parseJSONRaw(deref(out.PropertiesJSON)))})
	c.JSON(http.StatusOK, s.channelDetailJSON(out, true))
}

func (s *Server) deleteChannel(c *gin.Context) {
	if !s.authorizeExistingChannel(c, c.Param("channelId")) {
		return
	}
	owner := currentResourceOwner(c)
	channelID := c.Param("channelId")
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM channels WHERE channel_id=$1 AND owner_id=$2`, channelID, owner)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(c, http.StatusNotFound, "Channel not found: "+channelID)
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(),
		`DELETE FROM agent_bindings WHERE owner_id=$1 AND channel_id=$2`, owner, channelID)
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.delete", "channel", channelID, "success", "api", map[string]any{"channelId": channelID})
	c.Status(http.StatusNoContent)
}

func (s *Server) enableChannel(c *gin.Context) {
	s.setChannelDisabled(c, false)
}

func (s *Server) disableChannel(c *gin.Context) {
	s.setChannelDisabled(c, true)
}

func (s *Server) setChannelDisabled(c *gin.Context, disabled bool) {
	if !s.authorizeExistingChannel(c, c.Param("channelId")) {
		return
	}
	owner := currentResourceOwner(c)
	now := nowMillis()
	var disableSQL string
	if disabled {
		disableSQL = `UPDATE channels SET disabled=$1, runtime_started=FALSE, runtime_error=NULL, runtime_updated_at=$2, updated_at=$2 WHERE channel_id=$3 AND owner_id=$4`
	} else {
		disableSQL = `UPDATE channels SET disabled=$1, updated_at=$2 WHERE channel_id=$3 AND owner_id=$4`
	}
	tag, err := s.db.Pool.Exec(c.Request.Context(), disableSQL,
		disabled, now, c.Param("channelId"), owner)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(c, http.StatusNotFound, "Channel not found: "+c.Param("channelId"))
		return
	}
	chAct := "channel.enable"
	if disabled {
		chAct = "channel.disable"
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), chAct, "channel", c.Param("channelId"), "success", "api", map[string]any{"channelId": c.Param("channelId"), "disabled": disabled})
	c.Status(http.StatusNoContent)
}

func (s *Server) setChannelDefault(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	channelID := c.Param("channelId")
	ch, err := s.loadChannel(c.Request.Context(), channelID)
	if err != nil || ch.OwnerID != owner {
		writeErr(c, http.StatusNotFound, "Channel not found: "+channelID)
		return
	}
	if !s.requireChannelAdminIfEnterprise(c, ch.OwnerID) {
		return
	}
	chProps := propsAsMap(parseJSONRaw(deref(ch.PropertiesJSON)))
	if status, msg := s.validateUnboundChannelPolicy(c.Request.Context(), ch.OwnerID, chProps, &agentID); status != 0 {
		writeErr(c, status, msg)
		return
	}
	if _, err := s.resolveAccessibleAgent(c.Request.Context(), owner, currentUserID(c), agentID); err != nil {
		if errors.Is(err, errAgentAccessDenied) {
			writeErr(c, http.StatusForbidden, "agent access denied")
			return
		}
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	now := nowMillis()
	tag, err := s.db.Pool.Exec(c.Request.Context(),
		`UPDATE channels SET default_agent_id=$1, updated_at=$2 WHERE channel_id=$3 AND owner_id=$4`,
		agentID, now, channelID, owner)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(c, http.StatusNotFound, "Channel not found: "+channelID)
		return
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.default_agent.update", "channel", channelID, "success", "api", map[string]any{"channelId": channelID, "defaultAgentId": agentID})
	c.Status(http.StatusNoContent)
}

// --- agent bindings ---

type bindingPayload struct {
	ChannelID    string   `json:"channelId"`
	Index        int      `json:"index"`
	Tier         string   `json:"tier"`
	Peer         string   `json:"peer"`
	ParentPeer   string   `json:"parentPeer"`
	Guild        string   `json:"guild"`
	Roles        []string `json:"roles"`
	Team         string   `json:"team"`
	Account      string   `json:"account"`
	Channel      string   `json:"channel"`
	SessionScope string   `json:"sessionScope"`
	AgentID      string   `json:"agentId"`
}

func bindingView(channelID string, index int, tier string, p map[string]any) gin.H {
	out := gin.H{
		"channelId": channelID,
		"index":     index,
		"tier":      tier,
	}
	copyStr := func(key string) {
		if v, ok := p[key].(string); ok && v != "" {
			out[key] = v
		}
	}
	copyStr("peer")
	copyStr("parentPeer")
	copyStr("guild")
	copyStr("team")
	copyStr("account")
	copyStr("channel")
	copyStr("sessionScope")
	if roles, ok := p["roles"].([]any); ok && len(roles) > 0 {
		out["roles"] = roles
	} else if roles, ok := p["roles"].([]string); ok && len(roles) > 0 {
		out["roles"] = roles
	}
	return out
}

func payloadFromBindingReq(agentID string, req bindingPayload) map[string]any {
	m := map[string]any{"agentId": agentID}
	set := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			m[k] = strings.TrimSpace(v)
		}
	}
	set("peer", req.Peer)
	set("parentPeer", req.ParentPeer)
	set("guild", req.Guild)
	set("team", req.Team)
	set("account", req.Account)
	set("channel", req.Channel)
	set("sessionScope", req.SessionScope)
	if len(req.Roles) > 0 {
		m["roles"] = req.Roles
	}
	return m
}

func deriveTier(p map[string]any) string {
	has := func(k string) bool {
		v, _ := p[k].(string)
		return strings.TrimSpace(v) != ""
	}
	if has("peer") {
		return "peer"
	}
	if has("parentPeer") {
		return "parentPeer"
	}
	if has("guild") {
		if roles, ok := p["roles"].([]any); ok && len(roles) > 0 {
			return "guildRoles"
		}
		if roles, ok := p["roles"].([]string); ok && len(roles) > 0 {
			return "guildRoles"
		}
		return "guild"
	}
	if has("team") {
		return "team"
	}
	if has("account") {
		return "account"
	}
	if has("channel") {
		return "channel"
	}
	return "channel"
}

func (s *Server) listAgentBindings(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	list, err := s.collectAgentBindings(c.Request.Context(), owner, agentID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, list)
}

func (s *Server) collectAgentBindings(ctx context.Context, owner, agentID string) ([]gin.H, error) {
	rows, err := s.db.Pool.Query(ctx,
		`SELECT channel_id, binding_index, tier, payload_json FROM agent_bindings
		 WHERE owner_id=$1 AND agent_id=$2 ORDER BY channel_id, binding_index`, owner, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []gin.H{}
	for rows.Next() {
		var channelID, tier string
		var index int
		var payload string
		if err := rows.Scan(&channelID, &index, &tier, &payload); err != nil {
			return nil, err
		}
		p, _ := parseJSONRaw(payload).(map[string]any)
		if p == nil {
			p = map[string]any{}
		}
		list = append(list, bindingView(channelID, index, tier, p))
	}
	if len(list) > 0 {
		return list, nil
	}
	// Fallback: scan channel bindings_json (Java-compatible source of truth).
	chRows, err := s.db.Pool.Query(ctx,
		channelSelect+` WHERE owner_id=$1`, owner)
	if err != nil {
		return nil, err
	}
	defer chRows.Close()
	for chRows.Next() {
		ch, err := s.scanChannel(chRows)
		if err != nil {
			return nil, err
		}
		for i, raw := range parseJSONArray(deref(ch.BindingsJSON)) {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			aid, _ := m["agentId"].(string)
			if aid != agentID {
				continue
			}
			list = append(list, bindingView(ch.ChannelID, i, deriveTier(m), m))
		}
	}
	return list, nil
}

func (s *Server) replaceAgentBindings(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	var reqs []bindingPayload
	if err := c.ShouldBindJSON(&reqs); err != nil {
		writeErr(c, http.StatusBadRequest, "body must be an array")
		return
	}
	ctx := c.Request.Context()
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM agent_bindings WHERE owner_id=$1 AND agent_id=$2`, owner, agentID)

	// Clear this agent from all channel binding lists, then re-add.
	chRows, err := s.db.Pool.Query(ctx, channelSelect+` WHERE owner_id=$1`, owner)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	channelBindings := map[string][]any{}
	for chRows.Next() {
		ch, err := s.scanChannel(chRows)
		if err != nil {
			chRows.Close()
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		kept := []any{}
		for _, raw := range parseJSONArray(deref(ch.BindingsJSON)) {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if aid, _ := m["agentId"].(string); aid == agentID {
				continue
			}
			kept = append(kept, raw)
		}
		channelBindings[ch.ChannelID] = kept
	}
	chRows.Close()

	now := nowMillis()
	out := []gin.H{}
	perChannelIndex := map[string]int{}
	for _, req := range reqs {
		channelID := strings.TrimSpace(req.ChannelID)
		if channelID == "" {
			continue
		}
		payload := payloadFromBindingReq(agentID, req)
		tier := req.Tier
		if tier == "" {
			tier = deriveTier(payload)
		}
		idx := perChannelIndex[channelID]
		perChannelIndex[channelID] = idx + 1
		entry := map[string]any{"agentId": agentID}
		for k, v := range payload {
			entry[k] = v
		}
		channelBindings[channelID] = append(channelBindings[channelID], entry)
		_, _ = s.db.Pool.Exec(ctx,
			`INSERT INTO agent_bindings (owner_id, agent_id, channel_id, binding_index, tier, payload_json, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			owner, agentID, channelID, idx, tier, mustJSON(payload), now)
		out = append(out, bindingView(channelID, idx, tier, payload))
	}
	for channelID, bindings := range channelBindings {
		_, _ = s.db.Pool.Exec(ctx,
			`UPDATE channels SET bindings_json=$1, updated_at=$2 WHERE channel_id=$3 AND owner_id=$4`,
			mustJSON(bindings), now, channelID, owner)
	}
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.binding.replace", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "bindingCount": len(out)})
	c.JSON(http.StatusOK, out)
}

func (s *Server) addAgentBinding(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	if _, err := s.loadAgent(c.Request.Context(), owner, agentID); err != nil {
		writeErr(c, http.StatusNotFound, "agent not found")
		return
	}
	var req bindingPayload
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.ChannelID) == "" {
		writeTextErr(c, http.StatusBadRequest, "channelId is required")
		return
	}
	ch, err := s.loadChannel(c.Request.Context(), req.ChannelID)
	if err != nil || ch.OwnerID != owner {
		// Auto-create a minimal channel stub so bindings can attach.
		now := nowMillis()
		_, err = s.db.Pool.Exec(c.Request.Context(),
			`INSERT INTO channels (channel_id, owner_id, type, disabled, bindings_json, created_at, updated_at)
			 VALUES ($1,$2,'custom',FALSE,'[]',$3,$3) ON CONFLICT (channel_id) DO NOTHING`,
			req.ChannelID, owner, now)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
		ch, err = s.loadChannel(c.Request.Context(), req.ChannelID)
		if err != nil {
			writeErr(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	bindings := parseJSONArray(deref(ch.BindingsJSON))
	payload := payloadFromBindingReq(agentID, req)
	tier := req.Tier
	if tier == "" {
		tier = deriveTier(payload)
	}
	entry := map[string]any{"agentId": agentID}
	for k, v := range payload {
		entry[k] = v
	}
	bindings = append(bindings, entry)
	index := len(bindings) - 1
	now := nowMillis()
	_, err = s.db.Pool.Exec(c.Request.Context(),
		`UPDATE channels SET bindings_json=$1, updated_at=$2 WHERE channel_id=$3`,
		mustJSON(bindings), now, req.ChannelID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(),
		`INSERT INTO agent_bindings (owner_id, agent_id, channel_id, binding_index, tier, payload_json, created_at)
		 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		owner, agentID, req.ChannelID, index, tier, mustJSON(payload), now)
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.binding.add", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "channelId": req.ChannelID, "tier": tier, "index": index})
	c.JSON(http.StatusOK, bindingView(req.ChannelID, index, tier, payload))
}

func (s *Server) updateAgentBinding(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	channelID := c.Query("channelId")
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || channelID == "" {
		writeErr(c, http.StatusBadRequest, "channelId and index required")
		return
	}
	var req bindingPayload
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid body")
		return
	}
	ch, err := s.loadChannel(c.Request.Context(), channelID)
	if err != nil || ch.OwnerID != owner {
		writeErr(c, http.StatusNotFound, "Channel has no bindings: "+channelID)
		return
	}
	bindings := parseJSONArray(deref(ch.BindingsJSON))
	if index < 0 || index >= len(bindings) {
		writeErr(c, http.StatusNotFound, "Binding index out of range: "+c.Param("index"))
		return
	}
	existing, _ := bindings[index].(map[string]any)
	if existing == nil {
		writeErr(c, http.StatusForbidden, "Binding does not belong to agent: "+agentID)
		return
	}
	if aid, _ := existing["agentId"].(string); aid != agentID {
		writeErr(c, http.StatusForbidden, "Binding does not belong to agent: "+agentID)
		return
	}
	payload := payloadFromBindingReq(agentID, req)
	tier := req.Tier
	if tier == "" {
		tier = deriveTier(payload)
	}
	entry := map[string]any{"agentId": agentID}
	for k, v := range payload {
		entry[k] = v
	}
	bindings[index] = entry
	now := nowMillis()
	_, err = s.db.Pool.Exec(c.Request.Context(),
		`UPDATE channels SET bindings_json=$1, updated_at=$2 WHERE channel_id=$3`,
		mustJSON(bindings), now, channelID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.db.Pool.Exec(c.Request.Context(),
		`UPDATE agent_bindings SET tier=$1, payload_json=$2
		 WHERE owner_id=$3 AND agent_id=$4 AND channel_id=$5 AND binding_index=$6`,
		tier, mustJSON(payload), owner, agentID, channelID, index)
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.binding.update", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "channelId": channelID, "tier": tier, "index": index})
	c.JSON(http.StatusOK, bindingView(channelID, index, tier, payload))
}

func (s *Server) deleteAgentBinding(c *gin.Context) {
	owner := currentResourceOwner(c)
	agentID := c.Param("id")
	channelID := c.Query("channelId")
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || channelID == "" {
		writeErr(c, http.StatusBadRequest, "channelId and index required")
		return
	}
	ch, err := s.loadChannel(c.Request.Context(), channelID)
	if err != nil || ch.OwnerID != owner {
		writeErr(c, http.StatusNotFound, "Channel has no bindings: "+channelID)
		return
	}
	bindings := parseJSONArray(deref(ch.BindingsJSON))
	if index < 0 || index >= len(bindings) {
		writeErr(c, http.StatusNotFound, "Binding index out of range: "+c.Param("index"))
		return
	}
	existing, _ := bindings[index].(map[string]any)
	if existing == nil {
		writeErr(c, http.StatusForbidden, "Binding does not belong to agent: "+agentID)
		return
	}
	if aid, _ := existing["agentId"].(string); aid != agentID {
		writeErr(c, http.StatusForbidden, "Binding does not belong to agent: "+agentID)
		return
	}
	bindings = append(bindings[:index], bindings[index+1:]...)
	now := nowMillis()
	_, err = s.db.Pool.Exec(c.Request.Context(),
		`UPDATE channels SET bindings_json=$1, updated_at=$2 WHERE channel_id=$3`,
		mustJSON(bindings), now, channelID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.syncAgentBindingsFromChannel(c.Request.Context(), owner, channelID, mustJSON(bindings))
	s.recordAuditFromContext(c, s.ResolveAuditActorID(c, currentUserID(c)), "channel.binding.delete", "agent", agentID, "success", "api", map[string]any{"agentId": agentID, "channelId": channelID, "index": index})
	c.Status(http.StatusNoContent)
}

func (s *Server) syncAgentBindingsFromChannel(ctx context.Context, owner, channelID, bindingsJSON string) error {
	_, _ = s.db.Pool.Exec(ctx,
		`DELETE FROM agent_bindings WHERE owner_id=$1 AND channel_id=$2`, owner, channelID)
	now := nowMillis()
	for i, raw := range parseJSONArray(bindingsJSON) {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		agentID, _ := m["agentId"].(string)
		if agentID == "" {
			continue
		}
		tier := deriveTier(m)
		_, err := s.db.Pool.Exec(ctx,
			`INSERT INTO agent_bindings (owner_id, agent_id, channel_id, binding_index, tier, payload_json, created_at)
			 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			owner, agentID, channelID, i, tier, mustJSON(m), now)
		if err != nil {
			return err
		}
	}
	return nil
}
