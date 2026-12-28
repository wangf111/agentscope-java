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
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

const (
	defaultDWSBotReplyTimeout      = 120 * time.Second
	defaultDWSBotReplyPollInterval = 500 * time.Millisecond
)

// dwsSessionEventDTO mirrors Java's SessionEventDto returned by
// GET /api/sessions/{id}/events on the data plane.
type dwsSessionEventDTO struct {
	ID        string         `json:"id"`
	SessionID string         `json:"sessionId"`
	Seq       int64          `json:"seq"`
	Type      string         `json:"type"`
	Payload   map[string]any `json:"payload"`
}

func (s *Server) resolveDWSBotReplyTimeout() time.Duration {
	if s != nil && s.dwsBotReplyTimeout > 0 {
		return s.dwsBotReplyTimeout
	}
	if raw := strings.TrimSpace(os.Getenv("AISTIO_DWS_BOT_REPLY_TIMEOUT_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return defaultDWSBotReplyTimeout
}

func (s *Server) resolveDWSBotReplyPollInterval() time.Duration {
	if s != nil && s.dwsBotReplyPollInterval > 0 {
		return s.dwsBotReplyPollInterval
	}
	return defaultDWSBotReplyPollInterval
}

func (s *Server) dwsBotReplyClient() *http.Client {
	if s != nil && s.dwsBotReplyHTTPClient != nil {
		return s.dwsBotReplyHTTPClient
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// lockDWSSessionKey serializes concurrent turns sharing the same DWS externalKey
// so multi-turn context stays ordered and avoids 409 session-busy races.
func (s *Server) lockDWSSessionKey(externalKey string) func() {
	s.dwsSessionLocksMu.Lock()
	if s.dwsSessionLocks == nil {
		s.dwsSessionLocks = make(map[string]*sync.Mutex)
	}
	mu, ok := s.dwsSessionLocks[externalKey]
	if !ok {
		mu = &sync.Mutex{}
		s.dwsSessionLocks[externalKey] = mu
	}
	s.dwsSessionLocksMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

func (s *Server) lookupDWSAgentOwner(ctx context.Context, agentID string) (string, error) {
	aid := strings.TrimSpace(agentID)
	if aid == "" {
		return "", errors.New("agent_not_found: targetAgentId is empty")
	}
	var ownerID string
	err := s.db.Pool.QueryRow(ctx, `
		SELECT owner_id FROM cp.agents WHERE agent_id = $1 AND archived_at IS NULL
	`, aid).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("agent_not_found: %s", aid)
	}
	if err != nil {
		return "", err
	}
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return "", fmt.Errorf("agent_not_found: empty owner_id for %s", aid)
	}
	return ownerID, nil
}

func buildDWSBotPrompt(actionMode string, route DWSEventRouteDTO, ev dwsavatar.InboundEvent) string {
	senderLabel := firstNonEmptyStr(ev.SenderName, "联系人")
	scene := "单聊"
	if ev.TriggerSource == dwsavatar.TriggerAtMe {
		scene = "群聊 @我"
	}
	content := strings.TrimSpace(ev.Content)
	base := fmt.Sprintf("以下是来自钉钉（%s）的来信，发送人：%s。\n来信内容：\n%s\n\n", scene, senderLabel, content)

	switch actionMode {
	case dwsavatar.ActionSummaryOnly:
		return base + "请为本人生成简短的消息摘要，提炼对方核心诉求与待办事项；不要使用直接回复对方的口吻，也不要附加多余前后缀。"
	case dwsavatar.ActionDraftConfirm:
		return base + "请以当前助手身份为本人拟定一条供人工确认后发给对方的建议回复正文；直接输出建议回复内容本身，不要附加多余解释或前后缀。"
	default:
		return base + "请以当前助手身份直接输出发给对方的自然回复正文，简洁准确，不要附加多余解释、元说明或前后缀。"
	}
}

func (s *Server) fetchDWSSessionEvents(ctx context.Context, sessionID, ownerID string, afterSeq *int64) ([]dwsSessionEventDTO, error) {
	if strings.TrimSpace(s.cfg.DataURL) == "" {
		return nil, errors.New("BUILDER_DATA_URL not configured")
	}
	url := strings.TrimRight(s.cfg.DataURL, "/") + "/api/sessions/" + sessionID + "/events"
	if afterSeq != nil {
		url += "?after=" + strconv.FormatInt(*afterSeq, 10)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Builder-Internal-Token", s.cfg.InternalToken)
	if strings.TrimSpace(ownerID) != "" {
		req.Header.Set("X-Builder-Internal-User", strings.TrimSpace(ownerID))
	}
	resp, err := s.dwsBotReplyClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("fetch session events %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var events []dwsSessionEventDTO
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&events); err != nil {
		return nil, fmt.Errorf("decode session events: %w", err)
	}
	return events, nil
}

// extractDWSAgentMessageText extracts clean user-visible text from an agent.message payload.
func extractDWSAgentMessageText(payload map[string]any) string {
	if len(payload) == 0 {
		return ""
	}
	if v, ok := payload["text"]; ok && v != nil {
		if str, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(str); trimmed != "" {
				return trimmed
			}
		}
	}
	if v, ok := payload["content"]; ok && v != nil {
		switch c := v.(type) {
		case string:
			if trimmed := strings.TrimSpace(c); trimmed != "" {
				return trimmed
			}
		case []any:
			var parts []string
			for _, item := range c {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if t, _ := m["type"].(string); t != "" && t != "text" {
					continue
				}
				if txt, _ := m["text"].(string); strings.TrimSpace(txt) != "" {
					parts = append(parts, strings.TrimSpace(txt))
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, "\n")
			}
		}
	}
	return ""
}

func extractDWSSessionErrorDetail(payload map[string]any) string {
	if len(payload) == 0 {
		return "unknown session error"
	}
	for _, k := range []string{"message", "error", "reason", "code"} {
		if v, ok := payload[k]; ok && v != nil {
			if str := strings.TrimSpace(fmt.Sprint(v)); str != "" {
				return truncateRunes(str, 160, "…")
			}
		}
	}
	return "unknown session error"
}

// awaitDWSBotReplyFromDataPlane polls GET /api/sessions/{sid}/events?after=<lastSeq>
// until a terminal session event is observed or timeout expires.
// Strictly aligns with ManagedSessionChannelBridge.java:
//   - ignores all events with seq <= baselineSeq (no old-turn leakage)
//   - consumes ONLY type=="agent.message" for user-visible text (ignoring agent.thinking,
//     agent.tool_use, agent.tool_result, user.message, span.*, etc.)
//   - when multiple agent.message events appear in the same turn (e.g. pre-tool commentary
//     followed by post-tool final answer), the latest non-empty agent.message wins.
func (s *Server) awaitDWSBotReplyFromDataPlane(
	ctx context.Context,
	sessionID, agentOwner string,
	baselineSeq int64,
	timeout, pollInterval time.Duration,
) (string, error) {
	if timeout <= 0 {
		timeout = defaultDWSBotReplyTimeout
	}
	if pollInterval <= 0 {
		pollInterval = defaultDWSBotReplyPollInterval
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	lastSeq := baselineSeq
	var finalReply string

	for {
		events, err := s.fetchDWSSessionEvents(tctx, sessionID, agentOwner, &lastSeq)
		if err != nil {
			if errors.Is(tctx.Err(), context.DeadlineExceeded) {
				return "", errors.New("bot_reply_timeout: timed out waiting for bot reply")
			}
			if tctx.Err() != nil {
				return "", tctx.Err()
			}
			// Transient poll error: back off until next poll interval.
		} else {
			for _, ev := range events {
				if ev.Seq <= baselineSeq {
					continue
				}
				if ev.Seq > lastSeq {
					lastSeq = ev.Seq
				}
				switch ev.Type {
				case "agent.message":
					if text := extractDWSAgentMessageText(ev.Payload); text != "" {
						finalReply = text
					}
				case "session.status_idle":
					if strings.TrimSpace(finalReply) == "" {
						return "", errors.New("bot_empty_reply: session finished idle without agent.message text")
					}
					return strings.TrimSpace(finalReply), nil
				case "session.error":
					return "", fmt.Errorf("bot_session_error: %s", extractDWSSessionErrorDetail(ev.Payload))
				case "session.requires_action", "session.status_requires_action":
					return "", errors.New("bot_requires_action: session waiting for tool confirmation")
				case "session.status_terminated", "session.interrupted":
					return "", fmt.Errorf("bot_session_terminated: %s", ev.Type)
				}
			}
		}

		select {
		case <-tctx.Done():
			if errors.Is(tctx.Err(), context.DeadlineExceeded) {
				return "", errors.New("bot_reply_timeout: timed out waiting for bot reply")
			}
			return "", tctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

// loadDWSBaselineSeq reads the session's persisted events before this turn is posted
// and returns the maximum seq. Any read/decode failure is returned as an explicit
// baseline_seq_unavailable error instead of silently defaulting to 0.
func (s *Server) loadDWSBaselineSeq(ctx context.Context, sessionID, agentOwner string) (int64, error) {
	existing, err := s.fetchDWSSessionEvents(ctx, sessionID, agentOwner, nil)
	if err != nil {
		return 0, fmt.Errorf("baseline_seq_unavailable: %w", err)
	}
	var baselineSeq int64
	for _, item := range existing {
		if item.Seq > baselineSeq {
			baselineSeq = item.Seq
		}
	}
	return baselineSeq, nil
}

// invokeDWSBotReplyRuntime executes the target Bot's real managed-session turn via
// control-plane FindOrCreateSession + PostSessionWakeEvent + data-plane event polling.
func (s *Server) invokeDWSBotReplyRuntime(
	ctx context.Context,
	ownerUserID, actionMode string,
	route DWSEventRouteDTO,
	ev dwsavatar.InboundEvent,
) (string, error) {
	if strings.TrimSpace(s.cfg.DataURL) == "" {
		return "", errors.New("BUILDER_DATA_URL not configured")
	}
	agentOwner, err := s.lookupDWSAgentOwner(ctx, route.TargetAgentID)
	if err != nil {
		return "", err
	}

	convID := strings.TrimSpace(ev.ConversationID)
	if convID == "" {
		convID = "default"
	}
	externalKey := fmt.Sprintf("dws|%s|%s|%s", strings.TrimSpace(ownerUserID), convID, strings.TrimSpace(route.TargetAgentID))

	unlock := s.lockDWSSessionKey(externalKey)
	defer unlock()

	sess, err := s.FindOrCreateSession(ctx, agentOwner, route.TargetAgentID, "", externalKey)
	if err != nil {
		return "", fmt.Errorf("find_or_create_session: %w", err)
	}

	// Capture baseline max seq before waking the session so we never consume prior turns.
	// A failed baseline read must abort: treating it as 0 could leak an older turn's
	// agent.message as this turn's reply.
	baselineSeq, bErr := s.loadDWSBaselineSeq(ctx, sess.SessionID, agentOwner)
	if bErr != nil {
		return "", bErr
	}

	prompt := buildDWSBotPrompt(actionMode, route, ev)
	if err := s.PostSessionWakeEvent(ctx, sess.SessionID, agentOwner, prompt); err != nil {
		return "", fmt.Errorf("post_session_wake: %w", err)
	}

	return s.awaitDWSBotReplyFromDataPlane(
		ctx,
		sess.SessionID,
		agentOwner,
		baselineSeq,
		s.resolveDWSBotReplyTimeout(),
		s.resolveDWSBotReplyPollInterval(),
	)
}

// classifyDWSBotReplyError maps runtime errors into safe, non-sensitive categories and
// concise Chinese summaries suitable for audit logs and fallback drafts.
func classifyDWSBotReplyError(err error) (category string, summary string) {
	if err == nil {
		return "unknown", "目标 Bot 对话调用失败"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(msg, "bot_reply_timeout"):
		return "timeout", "目标 Bot 生成回复超时"
	case strings.Contains(msg, "bot_requires_action"):
		return "requires_action", "目标 Bot 等待工具人工确认"
	case strings.Contains(msg, "bot_session_error"):
		return "session_error", "目标 Bot 执行会话发生异常"
	case strings.Contains(msg, "bot_session_terminated"):
		return "session_terminated", "目标 Bot 会话已终止"
	case strings.Contains(msg, "bot_empty_reply"):
		return "empty_reply", "目标 Bot 未返回有效文本回复"
	case strings.Contains(msg, "quota"):
		return "quota_exceeded", "目标 Bot 调用配额不足"
	case strings.Contains(msg, "agent_not_found"):
		return "agent_not_found", "未找到目标 Bot 或缺少归属人"
	case strings.Contains(msg, "baseline_seq_unavailable"):
		return "baseline_unavailable", "读取目标 Bot 会话事件基线失败"
	case strings.Contains(msg, "builder_data_url not configured"):
		return "data_plane_unconfigured", "未配置数据面服务地址"
	default:
		return "runtime_error", "目标 Bot 对话调用失败"
	}
}
