// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

type dwsGroupRobotIntakeConfig struct {
	ChannelID       string
	ConversationID  string
	BotDisplayName  string
	BotOpenDingTalk string
	OwnerOpenID     string
	OwnerStaffID    string
	SchedulerURL    string
	InternalToken   string
}

type dwsGroupChatMessage struct {
	ConversationID string `json:"conversationId"`
	MessageID      string `json:"messageId"`
	Sender         string `json:"sender"`
	SenderID       string `json:"senderId"`
	Text           string `json:"text"`
	MessageType    string `json:"messageType"`
}

type dwsGroupRobotPayload struct {
	ChannelID            string `json:"channelId"`
	ConversationID       string `json:"conversationId"`
	MessageID            string `json:"messageId"`
	SenderNick           string `json:"senderNick"`
	SenderOpenDingTalkID string `json:"senderOpenDingTalkId"`
	SenderStaffID        string `json:"senderStaffId"`
	Text                 string `json:"text"`
	BotDisplayName       string `json:"botDisplayName"`
	BotOpenDingTalkID    string `json:"botOpenDingTalkId"`
}

type dwsGroupRobotPoller struct {
	cfg            dwsGroupRobotIntakeConfig
	cfgForMessage  func(dwsGroupChatMessage) dwsGroupRobotIntakeConfig
	list           func() ([]dwsGroupChatMessage, error)
	post           func(dwsGroupRobotPayload) error
	seen           map[string]struct{}
	seeded         bool
}

func loadDWSGroupRobotIntakeConfig() (dwsGroupRobotIntakeConfig, bool) {
	cfg := dwsGroupRobotIntakeConfig{
		ChannelID:       strings.TrimSpace(os.Getenv("AISTIO_DWS_GROUP_INTAKE_CHANNEL_ID")),
		ConversationID:  strings.TrimSpace(os.Getenv("AISTIO_DWS_GROUP_INTAKE_CONVERSATION_ID")),
		BotDisplayName:  strings.TrimSpace(os.Getenv("AISTIO_DWS_GROUP_INTAKE_BOT_NAME")),
		BotOpenDingTalk: strings.TrimSpace(os.Getenv("AISTIO_DWS_GROUP_INTAKE_ROBOT_OPEN_ID")),
		SchedulerURL:    strings.TrimSpace(os.Getenv("BUILDER_SCHEDULER_URL")),
		InternalToken:   strings.TrimSpace(os.Getenv("BUILDER_INTERNAL_TOKEN")),
	}
	if cfg.ChannelID == "" || cfg.ConversationID == "" || cfg.BotDisplayName == "" {
		return cfg, false
	}
	validated, err := validateExplicitSchedulerURL(cfg.SchedulerURL)
	if err != nil {
		log.Printf("[dws-group-intake] disabled: %v", err)
		return cfg, false
	}
	cfg.SchedulerURL = validated
	return cfg, true
}

func acceptDWSGroupRobotMessage(cfg dwsGroupRobotIntakeConfig, msg dwsGroupChatMessage) (dwsGroupRobotPayload, bool) {
	text := strings.TrimSpace(msg.Text)
	messageID := strings.TrimSpace(msg.MessageID)
	conversationID := strings.TrimSpace(msg.ConversationID)
	if conversationID == "" {
		conversationID = cfg.ConversationID
	}
	if text == "" || messageID == "" || conversationID == "" {
		return dwsGroupRobotPayload{}, false
	}
	if cfg.ConversationID != "" && conversationID != cfg.ConversationID {
		return dwsGroupRobotPayload{}, false
	}
	senderOpenID := strings.TrimSpace(msg.SenderID)
	senderNick := strings.TrimSpace(msg.Sender)
	if cfg.BotOpenDingTalk != "" && senderOpenID == cfg.BotOpenDingTalk {
		return dwsGroupRobotPayload{}, false
	}
	if cfg.BotDisplayName != "" && senderNick == cfg.BotDisplayName {
		return dwsGroupRobotPayload{}, false
	}
	if cfg.BotDisplayName != "" && strings.Contains(text, "@"+cfg.BotDisplayName) {
		return dwsGroupRobotPayload{}, false
	}
	staffID := senderOpenID
	if cfg.OwnerOpenID != "" && senderOpenID == cfg.OwnerOpenID && cfg.OwnerStaffID != "" {
		staffID = cfg.OwnerStaffID
	}
	return dwsGroupRobotPayload{
		ChannelID:            cfg.ChannelID,
		ConversationID:       conversationID,
		MessageID:            messageID,
		SenderNick:           senderNick,
		SenderOpenDingTalkID: senderOpenID,
		SenderStaffID:        staffID,
		Text:                 text,
		BotDisplayName:       cfg.BotDisplayName,
		BotOpenDingTalkID:    cfg.BotOpenDingTalk,
	}, true
}

func newDWSGroupRobotPoller(
	cfg dwsGroupRobotIntakeConfig,
	list func() ([]dwsGroupChatMessage, error),
	post func(dwsGroupRobotPayload) error,
) *dwsGroupRobotPoller {
	return &dwsGroupRobotPoller{
		cfg:  cfg,
		list: list,
		post: post,
		seen: make(map[string]struct{}),
	}
}

func (p *dwsGroupRobotPoller) pollOnce() error {
	messages, err := p.list()
	if err != nil {
		return err
	}
	messageKey := func(msg dwsGroupChatMessage) string {
		return strings.TrimSpace(msg.ConversationID) + "|" + strings.TrimSpace(msg.MessageID)
	}
	if !p.seeded {
		for _, msg := range messages {
			if id := messageKey(msg); id != "|" {
				p.seen[id] = struct{}{}
			}
		}
		p.seeded = true
		return nil
	}
	for _, msg := range messages {
		id := messageKey(msg)
		if id == "|" {
			continue
		}
		if _, ok := p.seen[id]; ok {
			continue
		}
		p.seen[id] = struct{}{}
		cfg := p.cfg
		if p.cfgForMessage != nil {
			cfg = p.cfgForMessage(msg)
		}
		payload, ok := acceptDWSGroupRobotMessage(cfg, msg)
		if !ok {
			continue
		}
		if err := p.post(payload); err != nil {
			delete(p.seen, id)
			return err
		}
	}
	return nil
}

func parseDWSGroupChatMessages(raw string) ([]dwsGroupChatMessage, error) {
	var envelope struct {
		Messages []dwsGroupChatMessage `json:"messages"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &envelope); err != nil {
		return nil, err
	}
	return envelope.Messages, nil
}

func validateExplicitSchedulerURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("BUILDER_SCHEDULER_URL must be set explicitly to an http(s) URL")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("BUILDER_SCHEDULER_URL must be a valid http(s) URL")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func postDWSGroupRobotPayload(ctx context.Context, cfg dwsGroupRobotIntakeConfig, payload dwsGroupRobotPayload) error {
	schedulerURL, err := validateExplicitSchedulerURL(cfg.SchedulerURL)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	targetURL := schedulerURL + "/api/internal/channels/dingtalk/user-group"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if cfg.InternalToken != "" {
		req.Header.Set("X-Builder-Internal-Token", cfg.InternalToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("scheduler user-group intake HTTP %d", resp.StatusCode)
	}
	return nil
}

func (s *Server) startDWSGroupRobotIntake(ownerID, profile string, dirs dwsavatar.UserDirs, acct DWSAccountDTO) {
	if s == nil {
		return
	}
	cfg := dwsGroupRobotIntakeConfig{
		SchedulerURL:  strings.TrimSpace(os.Getenv("BUILDER_SCHEDULER_URL")),
		InternalToken: strings.TrimSpace(os.Getenv("BUILDER_INTERNAL_TOKEN")),
		OwnerOpenID:   strings.TrimSpace(acct.OpenDingTalkID),
		OwnerStaffID:  strings.TrimSpace(acct.DingTalkUserID),
	}
	validated, err := validateExplicitSchedulerURL(cfg.SchedulerURL)
	if err != nil {
		log.Printf("[dws-group-intake] skipped for owner=%s: %v", ownerID, err)
		return
	}
	cfg.SchedulerURL = validated
	s.stopDWSGroupRobotIntake(ownerID)

	ctx, cancel := context.WithCancel(context.Background())
	s.dwsGroupIntakeMu.Lock()
	if s.dwsGroupIntakeCancel == nil {
		s.dwsGroupIntakeCancel = make(map[string]context.CancelFunc)
	}
	s.dwsGroupIntakeCancel[ownerID] = cancel
	s.dwsGroupIntakeMu.Unlock()

	runner := dwsavatar.NewExecDWSRunner("")
	targetByConversation := map[string]autoAnswerTarget{}
	poller := newDWSGroupRobotPoller(cfg, func() ([]dwsGroupChatMessage, error) {
		_, credsEnc, _, _, _ := s.loadDWSAccount(ctx, ownerID)
		liveDirs, unlockDirs, lockErr := s.lockLiveDWSDirs(ownerID, credsEnc)
		if lockErr != nil {
			liveDirs = dirs
			unlockDirs = func() {}
		}
		defer unlockDirs()
		targets := s.loadAutoAnswerTargets(ctx, ownerID)
		targetByConversation = map[string]autoAnswerTarget{}
		var all []dwsGroupChatMessage
		for _, target := range targets {
			targetByConversation[target.ConversationID] = target
			raw, err := runner.ListGroupMessages(ctx, liveDirs, profile, target.ConversationID, 20)
			if err != nil {
				if persistErr := s.persistLiveDWSCredentials(ownerID); persistErr != nil {
					log.Printf("dws credential persist failed owner=%s: %v", ownerID, persistErr)
				}
				return nil, err
			}
			msgs, parseErr := parseDWSGroupChatMessages(raw)
			if parseErr != nil {
				return nil, parseErr
			}
			for i := range msgs {
				if strings.TrimSpace(msgs[i].ConversationID) == "" {
					msgs[i].ConversationID = target.ConversationID
				}
			}
			all = append(all, msgs...)
		}
		if persistErr := s.persistLiveDWSCredentials(ownerID); persistErr != nil {
			log.Printf("dws credential persist failed owner=%s: %v", ownerID, persistErr)
		}
		return all, nil
	}, func(payload dwsGroupRobotPayload) error {
		return postDWSGroupRobotPayload(ctx, cfg, payload)
	})
	poller.cfgForMessage = func(msg dwsGroupChatMessage) dwsGroupRobotIntakeConfig {
		next := cfg
		if target, ok := targetByConversation[strings.TrimSpace(msg.ConversationID)]; ok {
			next.ChannelID = target.ChannelID
			next.ConversationID = target.ConversationID
			next.BotDisplayName = target.BotDisplayName
			next.BotOpenDingTalk = target.BotOpenDingTalk
		}
		return next
	}

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		var lastErrLog time.Time
		poll := func() {
			if err := poller.pollOnce(); err != nil && time.Since(lastErrLog) >= 30*time.Second {
				lastErrLog = time.Now()
				log.Printf("dws group intake poll failed owner=%s: %v", ownerID, err)
				if s.db != nil && s.db.Pool != nil {
					_, _ = s.db.Pool.Exec(context.Background(),
						`UPDATE cp.dws_avatar_accounts SET last_error=$2, updated_at=NOW() WHERE owner_user_id=$1`,
						ownerID, truncateDWSIntakeError(err))
				}
			} else if err == nil && s.db != nil && s.db.Pool != nil {
				_, _ = s.db.Pool.Exec(context.Background(),
					`UPDATE cp.dws_avatar_accounts SET last_error='', updated_at=NOW() WHERE owner_user_id=$1 AND last_error <> ''`,
					ownerID)
			}
		}
		poll()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				poll()
			}
		}
	}()
}

func truncateDWSIntakeError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if strings.Contains(msg, "重新授权") || strings.Contains(msg, "auth login") || strings.Contains(msg, "access token") {
		return "个人钉钉 DWS 登录已失效，群聊免 @ 自动回答已暂停，请重新扫码登录。"
	}
	if len([]rune(msg)) > 180 {
		return string([]rune(msg)[:180]) + "…"
	}
	return msg
}

func (s *Server) stopDWSGroupRobotIntake(ownerID string) {
	if s == nil {
		return
	}
	s.dwsGroupIntakeMu.Lock()
	cancel := s.dwsGroupIntakeCancel[ownerID]
	delete(s.dwsGroupIntakeCancel, ownerID)
	s.dwsGroupIntakeMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
