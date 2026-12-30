// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"testing"
)

func TestAcceptDWSGroupRobotMessage_AllowsOwnerUnmentionedAndDropsRobotOrMention(t *testing.T) {
	cfg := dwsGroupRobotIntakeConfig{
		ChannelID:       "ch_128ddaa1ddd2",
		ConversationID:  "cid2i0f1luH2viCzkWxc8SjdA==",
		BotDisplayName:  "测试-wgf-1",
		BotOpenDingTalk: "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV",
		OwnerOpenID:     "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
		OwnerStaffID:    "275251301719965912",
	}

	got, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: "cid2i0f1luH2viCzkWxc8SjdA==",
		MessageID:      "msg-self-1",
		Sender:         "万广丰",
		SenderID:       "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
		Text:           "我能怎么样使用数据中台",
		MessageType:    "text",
	})
	if !ok {
		t.Fatal("owner unmentioned message should be accepted")
	}
	if got.SenderStaffID != "275251301719965912" || got.Text != "我能怎么样使用数据中台" {
		t.Fatalf("unexpected accepted payload: %+v", got)
	}

	if _, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: "cid2i0f1luH2viCzkWxc8SjdA==",
		MessageID:      "msg-bot-1",
		Sender:         "测试-wgf-1",
		SenderID:       "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV",
		Text:           "你好",
		MessageType:    "markdown",
	}); ok {
		t.Fatal("robot message should be ignored")
	}

	if _, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: "cid2i0f1luH2viCzkWxc8SjdA==",
		MessageID:      "msg-at-1",
		Sender:         "万广丰",
		SenderID:       "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
		Text:           "@测试-wgf-1 你好",
		MessageType:    "text",
	}); ok {
		t.Fatal("already mentioned bot message should stay on Stream")
	}
}

func TestDWSGroupRobotPoller_SeedsExistingThenForwardsNew(t *testing.T) {
	cfg := dwsGroupRobotIntakeConfig{
		ChannelID:       "ch_128ddaa1ddd2",
		ConversationID:  "cid2i0f1luH2viCzkWxc8SjdA==",
		BotDisplayName:  "测试-wgf-1",
		BotOpenDingTalk: "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV",
		OwnerOpenID:     "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
		OwnerStaffID:    "275251301719965912",
	}
	pages := [][]dwsGroupChatMessage{
		{{
			ConversationID: cfg.ConversationID,
			MessageID:      "msg-old",
			Sender:         "万广丰",
			SenderID:       cfg.OwnerOpenID,
			Text:           "旧消息",
			MessageType:    "text",
		}},
		{
			{
				ConversationID: cfg.ConversationID,
				MessageID:      "msg-old",
				Sender:         "万广丰",
				SenderID:       cfg.OwnerOpenID,
				Text:           "旧消息",
				MessageType:    "text",
			},
			{
				ConversationID: cfg.ConversationID,
				MessageID:      "msg-new",
				Sender:         "万广丰",
				SenderID:       cfg.OwnerOpenID,
				Text:           "我能怎么样使用数据中台",
				MessageType:    "text",
			},
		},
	}
	var posted []dwsGroupRobotPayload
	poller := newDWSGroupRobotPoller(cfg, func() ([]dwsGroupChatMessage, error) {
		page := pages[0]
		pages = pages[1:]
		return page, nil
	}, func(payload dwsGroupRobotPayload) error {
		posted = append(posted, payload)
		return nil
	})

	if err := poller.pollOnce(); err != nil {
		t.Fatalf("seed poll: %v", err)
	}
	if len(posted) != 0 {
		t.Fatalf("seed poll must not replay existing messages, posted=%d", len(posted))
	}
	if err := poller.pollOnce(); err != nil {
		t.Fatalf("second poll: %v", err)
	}
	if len(posted) != 1 || posted[0].MessageID != "msg-new" {
		t.Fatalf("expected only the new message, got %+v", posted)
	}
}
