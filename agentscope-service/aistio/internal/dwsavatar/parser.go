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

package dwsavatar

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reUserCodeZH = regexp.MustCompile(`(?i)(?:授权码|user[_\s-]*code)\s*[:：]\s*([A-Za-z0-9][A-Za-z0-9_-]{3,31})`)
	reExpiresZH  = regexp.MustCompile(`(?i)(?:将在|expires?\s+in)\s*(\d+)\s*(?:秒|s|sec|seconds?)`)
	reHTTPURL    = regexp.MustCompile(`https?://[^\s"'<>）)]+`)
	beijingZone  = time.FixedZone("Asia/Shanghai", 8*3600)
)

// BeijingLocation returns the fixed UTC+8 Asia/Shanghai location without relying on host tzdata.
func BeijingLocation() *time.Location {
	return beijingZone
}

// ParseDeviceLoginStderr parses user_code, verification_uri_complete, verification_uri, and expires_in
// from dws auth login --device stderr output (supports both Chinese and English formats).
func ParseDeviceLoginStderr(text string, now time.Time) DeviceLoginInfo {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	info := DeviceLoginInfo{
		ExpiresIn: 900,
		StartedAt: now,
	}
	if m := reUserCodeZH.FindStringSubmatch(text); len(m) >= 2 {
		info.UserCode = strings.TrimSpace(m[1])
	}
	if m := reExpiresZH.FindStringSubmatch(text); len(m) >= 2 {
		if sec, err := strconv.Atoi(m[1]); err == nil && sec > 0 {
			info.ExpiresIn = sec
		}
	}

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		lower := strings.ToLower(line)

		isCompleteLabel := strings.Contains(line, "已填入授权码") ||
			strings.Contains(lower, "verification_uri_complete") ||
			strings.Contains(lower, "complete url")
		isManualLabel := strings.Contains(line, "手动输入授权码") ||
			(strings.Contains(lower, "verification") && !isCompleteLabel)

		extractURL := func() string {
			if u := reHTTPURL.FindString(line); u != "" {
				return strings.TrimRight(u, ".,;。；")
			}
			if i+1 < len(lines) {
				if u := reHTTPURL.FindString(strings.TrimSpace(lines[i+1])); u != "" {
					return strings.TrimRight(u, ".,;。；")
				}
			}
			return ""
		}

		if isCompleteLabel && info.VerificationURIComplete == "" {
			if u := extractURL(); u != "" {
				info.VerificationURIComplete = u
			}
		} else if isManualLabel && info.VerificationURI == "" {
			if u := extractURL(); u != "" {
				info.VerificationURI = u
			}
		}
	}

	// Fallback: scan all URLs in order if labels didn't match.
	allURLs := reHTTPURL.FindAllString(text, -1)
	for _, rawU := range allURLs {
		u := strings.TrimRight(rawU, ".,;。；")
		if info.VerificationURIComplete == "" && (strings.Contains(u, "user_code=") || strings.Contains(u, "code=")) {
			info.VerificationURIComplete = u
			continue
		}
		if info.VerificationURI == "" {
			info.VerificationURI = u
		}
	}
	if info.VerificationURIComplete == "" && info.VerificationURI != "" {
		info.VerificationURIComplete = info.VerificationURI
	}
	if info.VerificationURI == "" && info.VerificationURIComplete != "" {
		info.VerificationURI = info.VerificationURIComplete
	}
	info.ExpiresAt = now.Add(time.Duration(info.ExpiresIn) * time.Second)
	return info
}

// ParseRawEventLine parses one NDJSON line emitted by dws event consume (WITHOUT --flatten).
// It preserves nested payload.body.messageAiSendFlag so the platform can prevent dual-AI loops.
func ParseRawEventLine(line string, defaultTriggerSource string) (InboundEvent, error) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return InboundEvent{}, fmt.Errorf("empty event line")
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return InboundEvent{}, fmt.Errorf("invalid event json: %w", err)
	}

	ev := InboundEvent{
		TriggerSource: defaultTriggerSource,
		ReceivedAt:    time.Now().UTC(),
		RawJSON:       trimmed,
	}

	ev.EventType = firstString(root, "event_type", "eventType", "type", "topic")
	ev.EventID = firstString(root, "event_id", "eventId", "id")

	// Unwrap transport envelope "data" (stringified JSON or object) if present.
	dataObj := root
	if rawData, ok := root["data"]; ok && rawData != nil {
		switch v := rawData.(type) {
		case string:
			var nested map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(v)), &nested); err == nil && len(nested) > 0 {
				dataObj = nested
			}
		case map[string]any:
			dataObj = v
		}
	}

	payloadObj := asMap(dataObj["payload"])
	bodyObj := asMap(dataObj["body"])
	if len(payloadObj) > 0 {
		if pb := asMap(payloadObj["body"]); len(pb) > 0 {
			bodyObj = pb
		}
	}

	if ev.EventType == "" {
		ev.EventType = firstString(dataObj, "event_type", "eventType", "type")
	}
	if ev.EventID == "" {
		ev.EventID = firstString(dataObj, "event_id", "eventId", "id")
	}

	ev.MessageID = firstNonEmpty(
		firstString(dataObj, "message_id", "messageId", "openMessageId", "msgId"),
		firstString(payloadObj, "message_id", "messageId", "openMessageId", "msgId"),
		firstString(bodyObj, "message_id", "messageId", "openMessageId", "msgId"),
	)
	ev.ConversationID = firstNonEmpty(
		firstString(dataObj, "conversation_id", "conversationId", "openConversationId"),
		firstString(payloadObj, "conversation_id", "conversationId", "openConversationId"),
		firstString(bodyObj, "conversation_id", "conversationId", "openConversationId"),
	)

	senderObj := asMap(dataObj["sender"])
	if len(senderObj) == 0 {
		senderObj = asMap(payloadObj["sender"])
	}
	ev.SenderOpenDingTalkID = firstNonEmpty(
		firstString(dataObj, "sender_open_dingtalk_id", "senderOpenDingtalkId", "senderOpenDingTalkId", "openDingtalkId"),
		firstString(payloadObj, "sender_open_dingtalk_id", "senderOpenDingtalkId", "senderId"),
		firstString(senderObj, "openDingtalkId", "open_dingtalk_id", "id"),
	)
	ev.SenderUserID = firstNonEmpty(
		firstString(dataObj, "sender_user_id", "senderUserId", "senderStaffId", "staffId"),
		firstString(payloadObj, "sender_user_id", "senderUserId", "senderStaffId"),
		firstString(senderObj, "userId", "user_id", "staffId"),
	)
	ev.SenderName = firstNonEmpty(
		firstString(dataObj, "sender_name", "senderName", "senderNick", "nick"),
		firstString(payloadObj, "sender_name", "senderName", "senderNick"),
		firstString(senderObj, "name", "nick", "displayName"),
	)

	ev.Content = extractEventContent(dataObj, payloadObj, bodyObj)

	// Guardrail #1: preserve messageAiSendFlag from raw envelope (absent in --flatten).
	ev.MessageAiSendFlag = firstNonEmpty(
		firstString(bodyObj, "messageAiSendFlag", "message_ai_send_flag", "aiSendFlag"),
		firstString(payloadObj, "messageAiSendFlag", "message_ai_send_flag", "aiSendFlag"),
		firstString(dataObj, "messageAiSendFlag", "message_ai_send_flag", "aiSendFlag"),
		firstString(root, "messageAiSendFlag", "message_ai_send_flag", "aiSendFlag"),
	)

	// Normalize trigger source from event_type when available.
	lowerType := strings.ToLower(ev.EventType)
	switch {
	case strings.Contains(lowerType, "receive_at") || lowerType == TriggerAtMe:
		ev.TriggerSource = TriggerAtMe
	case strings.Contains(lowerType, "o2o") || lowerType == TriggerO2OAll:
		ev.TriggerSource = TriggerO2OAll
	}
	if ev.TriggerSource == "" {
		ev.TriggerSource = TriggerO2OAll
	}

	if ev.EventID == "" && ev.MessageID == "" && ev.ConversationID == "" && ev.Content == "" {
		return InboundEvent{}, fmt.Errorf("unrecognized event payload")
	}
	return ev, nil
}

func extractEventContent(maps ...map[string]any) string {
	for _, m := range maps {
		if len(m) == 0 {
			continue
		}
		if s := firstString(m, "text", "content", "message", "markdown"); s != "" {
			// If content is a JSON string like {"text":"hello"}, unwrap it.
			if strings.HasPrefix(s, "{") {
				var inner map[string]any
				if err := json.Unmarshal([]byte(s), &inner); err == nil {
					if nested := firstString(inner, "text", "content", "markdown"); nested != "" {
						return nested
					}
				}
			}
			return s
		}
		if cMap := asMap(m["content"]); len(cMap) > 0 {
			if s := firstString(cMap, "text", "content", "markdown"); s != "" {
				return s
			}
		}
		if tMap := asMap(m["text"]); len(tMap) > 0 {
			if s := firstString(tMap, "content", "text"); s != "" {
				return s
			}
		}
	}
	return ""
}

// EvaluateSchedule evaluates whether now (converted to Asia/Shanghai) falls inside
// the configured visual hosting schedule.
func EvaluateSchedule(mode string, cfg ScheduleConfig, now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	local := now.In(beijingZone)
	isoDay := isoWeekday(local.Weekday())
	minutes := local.Hour()*60 + local.Minute()

	switch strings.TrimSpace(strings.ToLower(mode)) {
	case "", ScheduleAlways:
		return true
	case ScheduleOffHours:
		// Saturday (6) & Sunday (7): all day.
		if isoDay == 6 || isoDay == 7 {
			return true
		}
		// Weekdays (Mon-Fri): outside 09:00-18:00 Beijing time.
		return minutes < 9*60 || minutes >= 18*60
	case ScheduleCustom:
		startMin, okStart := parseHHMM(cfg.StartTime)
		endMin, okEnd := parseHHMM(cfg.EndTime)
		if !okStart || !okEnd {
			return true
		}
		daySet := make(map[int]bool, len(cfg.Weekdays))
		for _, d := range cfg.Weekdays {
			if d >= 1 && d <= 7 {
				daySet[d] = true
			}
		}
		if len(daySet) == 0 {
			// Default to all days if none specified.
			for d := 1; d <= 7; d++ {
				daySet[d] = true
			}
		}
		if startMin == endMin {
			// Same start and end means full 24h on selected days.
			return daySet[isoDay]
		}
		if startMin < endMin {
			return daySet[isoDay] && minutes >= startMin && minutes < endMin
		}
		// Overnight span (e.g., 22:00 -> 08:00):
		// Matches [start, 24:00) on selected day OR [00:00, end) on the day after a selected day.
		if daySet[isoDay] && minutes >= startMin {
			return true
		}
		prevDay := isoDay - 1
		if prevDay == 0 {
			prevDay = 7
		}
		return daySet[prevDay] && minutes < endMin
	default:
		return true
	}
}

func isoWeekday(w time.Weekday) int {
	if w == time.Sunday {
		return 7
	}
	return int(w)
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func firstString(m map[string]any, keys ...string) string {
	if len(m) == 0 {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
