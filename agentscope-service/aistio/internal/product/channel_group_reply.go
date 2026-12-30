// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type groupReplyDecision int

const (
	groupReplyAnswer groupReplyDecision = iota
	groupReplySilent
	groupReplyAutoAnswer
)

func groupMessageMentioned(in ChannelInbound) bool {
	if in.Mentioned == nil {
		return true
	}
	return *in.Mentioned
}

func decideGroupReply(props map[string]any, in ChannelInbound) groupReplyDecision {
	if in.PeerKind != "GROUP" {
		return groupReplyAnswer
	}
	if groupMessageMentioned(in) {
		return groupReplyAnswer
	}
	if boolProp(props, "autoAnswerFromKnowledge", "auto_answer_from_knowledge") {
		return groupReplyAutoAnswer
	}
	return groupReplySilent
}

func channelGroupExternalKey(ch channelRow, in ChannelInbound) string {
	msg := strings.TrimSpace(in.MessageID)
	if msg == "" {
		msg = uuid.NewString()
	}
	return "channel:" + ch.ChannelID + ":group:" + strings.TrimSpace(in.PeerID) + ":msg:" + msg
}

func writeGroupChatIntake(c *gin.Context, ch channelRow, props map[string]any, in ChannelInbound, ownerID, agentID string, speaker any) {
	switch decideGroupReply(props, in) {
	case groupReplySilent:
		c.JSON(200, gin.H{"accepted": true, "chat": false})
	case groupReplyAutoAnswer:
		c.JSON(200, gin.H{
			"chat":        true,
			"autoAnswer":  true,
			"ownerId":     ownerID,
			"agentId":     agentID,
			"externalKey": channelGroupExternalKey(ch, in),
			"speaker":     speaker,
		})
	default:
		c.JSON(200, gin.H{
			"chat":        true,
			"ownerId":     ownerID,
			"agentId":     agentID,
			"externalKey": channelGroupExternalKey(ch, in),
			"speaker":     speaker,
		})
	}
}
