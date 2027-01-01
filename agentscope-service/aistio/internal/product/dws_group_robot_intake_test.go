// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"context"
	"errors"
	"testing"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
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

type stubOpenIDResolver struct {
	results map[string]string
	errFor  map[string]error
	calls   int
}

func (s *stubOpenIDResolver) ResolveUserIDByOpenDingTalkID(_ context.Context, _ dwsavatar.UserDirs, _, openID string) (string, error) {
	s.calls++
	if err := s.errFor[openID]; err != nil {
		return "", err
	}
	return s.results[openID], nil
}

func TestDWSGroupRobotIntake_MentionUserID_OwnerLookupHitAndFailure(t *testing.T) {
	cfg := dwsGroupRobotIntakeConfig{
		ChannelID:       "ch_fake_1",
		ConversationID:  "fake-cid-1",
		BotDisplayName:  "测试机器人",
		BotOpenDingTalk: "fake-bot-open",
		OwnerOpenID:     "fake-owner-open",
		OwnerStaffID:    "fake-owner-staff",
	}
	cache := newDWSMentionUserCache()
	resolver := &stubOpenIDResolver{
		results: map[string]string{"fake-member-a-open": "fake-member-a-staff"},
		errFor:  map[string]error{"fake-member-b-open": errors.New("cli failed")},
	}

	// 1. Owner uses existing OwnerStaffID mapping without calling resolver
	ownerMention := cache.resolve(context.Background(), resolver, dwsavatar.UserDirs{}, "", cfg, "fake-owner-open")
	ownerPayload, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: cfg.ConversationID,
		MessageID:      "fake-msg-owner",
		Sender:         "所有者",
		SenderID:       "fake-owner-open",
		MentionUserID:  ownerMention,
		Text:           "所有者提问",
	})
	if !ok || ownerPayload.MentionUserID != "fake-owner-staff" || ownerPayload.SenderStaffID != "fake-owner-staff" {
		t.Fatalf("unexpected owner payload: %+v", ownerPayload)
	}
	if resolver.calls != 0 {
		t.Fatalf("owner should not trigger resolver, calls=%d", resolver.calls)
	}

	// 2. Other member lookup succeeds and is cached; SenderStaffID keeps existing semantics
	memberAMention1 := cache.resolve(context.Background(), resolver, dwsavatar.UserDirs{}, "", cfg, "fake-member-a-open")
	memberAMention2 := cache.resolve(context.Background(), resolver, dwsavatar.UserDirs{}, "", cfg, "fake-member-a-open")
	if memberAMention1 != "fake-member-a-staff" || memberAMention2 != "fake-member-a-staff" || resolver.calls != 1 {
		t.Fatalf("expected cached member-a staff id with 1 call, got %q/%q calls=%d", memberAMention1, memberAMention2, resolver.calls)
	}
	memberAPayload, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: cfg.ConversationID,
		MessageID:      "fake-msg-a",
		Sender:         "成员A",
		SenderID:       "fake-member-a-open",
		MentionUserID:  memberAMention1,
		Text:           "成员A提问",
	})
	if !ok || memberAPayload.MentionUserID != "fake-member-a-staff" || memberAPayload.SenderStaffID != "fake-member-a-open" {
		t.Fatalf("unexpected member A payload: %+v", memberAPayload)
	}

	// 3. Other member lookup failure leaves MentionUserID empty and NEVER falls back to openDingTalkId
	memberBMention := cache.resolve(context.Background(), resolver, dwsavatar.UserDirs{}, "", cfg, "fake-member-b-open")
	memberBPayload, ok := acceptDWSGroupRobotMessage(cfg, dwsGroupChatMessage{
		ConversationID: cfg.ConversationID,
		MessageID:      "fake-msg-b",
		Sender:         "成员B",
		SenderID:       "fake-member-b-open",
		MentionUserID:  memberBMention,
		Text:           "成员B提问",
	})
	if !ok || memberBPayload.MentionUserID != "" || memberBPayload.SenderStaffID != "fake-member-b-open" {
		t.Fatalf("expected empty MentionUserID on lookup failure, got %+v", memberBPayload)
	}
}
