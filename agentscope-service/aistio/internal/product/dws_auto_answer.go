// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

type autoAnswerGroup struct {
	ConversationID string `json:"conversationId"`
	Name           string `json:"name,omitempty"`
}

type autoAnswerTarget struct {
	ChannelID       string
	ConversationID  string
	BotDisplayName  string
	BotOpenDingTalk string
}

func normalizeAutoAnswerGroups(raw any) []autoAnswerGroup {
	out := []autoAnswerGroup{}
	seen := map[string]bool{}
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, autoAnswerGroup{ConversationID: id, Name: strings.TrimSpace(name)})
	}
	switch v := raw.(type) {
	case []autoAnswerGroup:
		for _, item := range v {
			add(item.ConversationID, item.Name)
		}
	case []any:
		for _, item := range v {
			switch row := item.(type) {
			case string:
				add(row, "")
			case map[string]any:
				id, _ := row["conversationId"].(string)
				if id == "" {
					id, _ = row["conversation_id"].(string)
				}
				name, _ := row["name"].(string)
				add(id, name)
			}
		}
	case []string:
		for _, id := range v {
			add(id, "")
		}
	}
	return out
}

func autoAnswerGroupsFromProps(props map[string]any) []autoAnswerGroup {
	if props == nil {
		return nil
	}
	if raw, ok := props["autoAnswerGroups"]; ok {
		return normalizeAutoAnswerGroups(raw)
	}
	return normalizeAutoAnswerGroups(props["auto_answer_groups"])
}

func (s *Server) plazaDWSListGroups(c *gin.Context) {
	ownerID, ok := s.resolveDWSOwnerActor(c, "")
	if !ok {
		return
	}
	acct, credsEnc, _, _, err := s.loadDWSAccount(c.Request.Context(), ownerID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if acct.Status != "connected" || acct.EmergencyStopped {
		writeErr(c, http.StatusConflict, "请先完成个人钉钉 DWS 分身授权，才能读取可监听的群。")
		return
	}
	dirs, unlock, err := s.lockLiveDWSDirs(ownerID, credsEnc)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, "无法读取个人钉钉凭证")
		return
	}
	defer unlock()
	groups, err := dwsavatar.NewExecDWSRunner("").ListMyGroups(c.Request.Context(), dirs, acct.ProfileName)
	_ = s.persistLiveDWSCredentials(ownerID)
	if err != nil {
		writeErr(c, http.StatusBadGateway, "读取钉钉群列表失败，请确认 DWS 授权仍然有效。")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": groups})
}

func (s *Server) validateAutoAnswerChannelPolicy(ctx context.Context, actorUserID string, props map[string]any) (int, string) {
	if !boolProp(props, "autoAnswerFromKnowledge", "auto_answer_from_knowledge") {
		return 0, ""
	}
	groups := autoAnswerGroupsFromProps(props)
	if len(groups) == 0 {
		return http.StatusBadRequest, "开启免 @ 自动回答前，请先选择要监听的群。"
	}
	if strings.TrimSpace(stringProp(props, "autoAnswerBotName", "auto_answer_bot_name")) == "" {
		return http.StatusBadRequest, "开启免 @ 自动回答前，请填写机器人在群里的显示名。"
	}
	ownerID := strings.TrimSpace(stringProp(props, "autoAnswerDwsOwnerId", "auto_answer_dws_owner_id"))
	if ownerID == "" {
		ownerID = strings.TrimSpace(actorUserID)
	}
	if ownerID == "" {
		return http.StatusBadRequest, "开启免 @ 自动回答前，请先完成个人钉钉 DWS 分身授权。"
	}
	acct, _, _, _, err := s.loadDWSAccount(ctx, ownerID)
	if err != nil || acct.Status != "connected" || acct.EmergencyStopped {
		return http.StatusConflict, "开启免 @ 自动回答前，请先完成个人钉钉 DWS 分身授权。"
	}
	return 0, ""
}

func (s *Server) loadAutoAnswerTargets(ctx context.Context, dwsOwnerID string) []autoAnswerTarget {
	if s == nil || s.db == nil || s.db.Pool == nil {
		return nil
	}
	rows, err := s.db.Pool.Query(ctx, channelSelect+` WHERE type='dingtalk' AND disabled=FALSE`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var targets []autoAnswerTarget
	for rows.Next() {
		ch, err := s.scanChannel(rows)
		if err != nil {
			continue
		}
		props := s.decryptChannelPropertiesMap(ch)
		if !boolProp(props, "autoAnswerFromKnowledge", "auto_answer_from_knowledge") {
			continue
		}
		ownerID := strings.TrimSpace(stringProp(props, "autoAnswerDwsOwnerId", "auto_answer_dws_owner_id"))
		groups := autoAnswerGroupsFromProps(props)
		botName := strings.TrimSpace(stringProp(props, "autoAnswerBotName", "auto_answer_bot_name"))
		robotOpenID := strings.TrimSpace(stringProp(props, "autoAnswerRobotOpenId", "auto_answer_robot_open_id"))
		if len(groups) == 0 {
			if cfg, ok := loadDWSGroupRobotIntakeConfig(); ok && (ownerID == "" || ownerID == dwsOwnerID) {
				groups = []autoAnswerGroup{{ConversationID: cfg.ConversationID}}
				if botName == "" {
					botName = cfg.BotDisplayName
				}
				if robotOpenID == "" {
					robotOpenID = cfg.BotOpenDingTalk
				}
				if ch.ChannelID != cfg.ChannelID {
					continue
				}
			}
		}
		if ownerID != "" && ownerID != dwsOwnerID {
			continue
		}
		if botName == "" || len(groups) == 0 {
			continue
		}
		for _, group := range groups {
			targets = append(targets, autoAnswerTarget{
				ChannelID:       ch.ChannelID,
				ConversationID:  group.ConversationID,
				BotDisplayName:  botName,
				BotOpenDingTalk: robotOpenID,
			})
		}
	}
	return targets
}

func stringProp(props map[string]any, keys ...string) string {
	raw := firstProp(props, keys...)
	if raw == nil {
		return ""
	}
	if s, ok := raw.(string); ok {
		return s
	}
	b, _ := json.Marshal(raw)
	return strings.Trim(string(b), `"`)
}
