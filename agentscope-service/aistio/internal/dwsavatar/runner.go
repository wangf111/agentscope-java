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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ErrDWSUnavailable indicates that the dws CLI binary is not installed or not executable.
var ErrDWSUnavailable = errors.New("dws CLI 未安装或不可执行")

// ExecDWSRunner executes the real dws CLI subprocess with strict per-user directory isolation.
type ExecDWSRunner struct {
	BinaryOverride string
}

func NewExecDWSRunner(binaryOverride string) *ExecDWSRunner {
	return &ExecDWSRunner{BinaryOverride: strings.TrimSpace(binaryOverride)}
}

func (r *ExecDWSRunner) resolveBinary() (string, error) {
	if r != nil && strings.TrimSpace(r.BinaryOverride) != "" {
		if _, err := os.Stat(r.BinaryOverride); err != nil {
			return "", fmt.Errorf("%w: %s", ErrDWSUnavailable, r.BinaryOverride)
		}
		return r.BinaryOverride, nil
	}
	if envBin := strings.TrimSpace(os.Getenv("AISTIO_DWS_BIN")); envBin != "" {
		if _, err := os.Stat(envBin); err != nil {
			return "", fmt.Errorf("%w: %s", ErrDWSUnavailable, envBin)
		}
		return envBin, nil
	}
	p, err := exec.LookPath("dws")
	if err != nil {
		return "", ErrDWSUnavailable
	}
	return p, nil
}

func (r *ExecDWSRunner) isolatedEnv(dirs UserDirs) []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "DWS_CONFIG_DIR=") || strings.HasPrefix(kv, "DWS_KEYCHAIN_DIR=") {
			continue
		}
		env = append(env, kv)
	}
	if dirs.ConfigDir != "" {
		env = append(env, "DWS_CONFIG_DIR="+dirs.ConfigDir)
	}
	if dirs.KeychainDir != "" {
		env = append(env, "DWS_KEYCHAIN_DIR="+dirs.KeychainDir)
	}
	return env
}

// CheckBinary checks whether dws CLI is available without crashing when absent.
func (r *ExecDWSRunner) CheckBinary(ctx context.Context) BinaryStatus {
	bin, err := r.resolveBinary()
	if err != nil {
		return BinaryStatus{
			Available: false,
			Message:   "未检测到 dws CLI（可通过环境变量 AISTIO_DWS_BIN 指定路径）。当前处于优雅降级模式，可预先配置托管规则与护栏，待运维安装 dws v1.0.74+ 后即可扫码启用。",
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "--version").CombinedOutput()
	if err != nil {
		return BinaryStatus{
			Available:  false,
			BinaryPath: bin,
			Message:    fmt.Sprintf("dws CLI 无法执行（%s），当前处于优雅降级模式。", strings.TrimSpace(string(out))),
		}
	}
	ver := strings.TrimSpace(string(out))
	return BinaryStatus{
		Available:  true,
		BinaryPath: bin,
		Version:    ver,
		Message:    fmt.Sprintf("dws CLI 已就绪（%s）", ver),
	}
}

// StartDeviceLogin spawns `dws auth login --device --no-browser` and streams stderr to extract
// userCode + verificationUriComplete for local QR rendering.
func (r *ExecDWSRunner) StartDeviceLogin(ctx context.Context, dirs UserDirs, profile string) (*DeviceLoginProcess, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return nil, err
	}
	args := []string{"auth", "login", "--device", "--no-browser"}
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile", p)
	}

	// Detach the login process from the HTTP request that started it.
	// The request context is cancelled when login/start returns, and tying
	// procCtx to it sends SIGTERM to `dws auth login --device` immediately.
	// Explicit Cancel still stops the process: replacement, emergency stop,
	// unbind, and service shutdown all call DeviceLoginProcess.Cancel.
	procCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.Command(bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	var stdoutBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}

	gracefulStop := func() {
		cancel()
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
	}

	infoCh := make(chan DeviceLoginInfo, 1)
	doneCh := make(chan error, 1)

	go func() {
		var collected strings.Builder
		scanner := bufio.NewScanner(stderrPipe)
		sentInfo := false
		for scanner.Scan() {
			collected.WriteString(scanner.Text())
			collected.WriteByte('\n')
			parsed := ParseDeviceLoginStderr(collected.String(), time.Now().UTC())
			if !sentInfo && parsed.UserCode != "" && (parsed.VerificationURIComplete != "" || parsed.VerificationURI != "") {
				sentInfo = true
				infoCh <- parsed
			}
		}
		if !sentInfo {
			parsed := ParseDeviceLoginStderr(collected.String(), time.Now().UTC())
			infoCh <- parsed
		}
		waitErr := cmd.Wait()
		doneCh <- waitErr
		close(doneCh)
	}()

	go func() {
		<-procCtx.Done()
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
	}()

	select {
	case info := <-infoCh:
		if info.UserCode == "" && info.VerificationURIComplete == "" {
			gracefulStop()
			return nil, fmt.Errorf("未能从 dws 设备流输出解析出授权码或链接")
		}
		return &DeviceLoginProcess{
			Info:   info,
			Done:   doneCh,
			Cancel: gracefulStop,
		}, nil
	case <-time.After(15 * time.Second):
		gracefulStop()
		return nil, fmt.Errorf("等待 dws 设备流授权码超时（15s）")
	}
}

func extractNestedMaps(root map[string]any) []map[string]any {
	if len(root) == 0 {
		return nil
	}
	out := []map[string]any{root}
	dataMap := asMap(root["data"])
	if len(dataMap) > 0 {
		out = append(out, dataMap)
	}
	resMap := asMap(root["result"])
	if len(resMap) > 0 {
		out = append(out, resMap)
	}
	if len(dataMap) > 0 {
		if dr := asMap(dataMap["result"]); len(dr) > 0 {
			out = append(out, dr)
		}
	}
	if len(resMap) > 0 {
		if rd := asMap(resMap["data"]); len(rd) > 0 {
			out = append(out, rd)
		}
	}
	return out
}

func firstNestedString(root map[string]any, keys ...string) string {
	for _, m := range extractNestedMaps(root) {
		if v := firstString(m, keys...); v != "" {
			return v
		}
	}
	return ""
}

func extractSendMessageResult(raw string, fallbackTaskID string) SendMessageResult {
	var parsed map[string]any
	_ = json.Unmarshal([]byte(raw), &parsed)
	return SendMessageResult{
		OpenTaskID:         firstNonEmpty(firstNestedString(parsed, "openTaskId", "open_task_id", "taskId", "task_id"), fallbackTaskID),
		OpenMessageID:      firstNestedString(parsed, "openMessageId", "open_message_id", "messageId", "message_id"),
		OpenConversationID: firstNestedString(parsed, "openConversationId", "open_conversation_id", "conversationId", "conversation_id"),
		RawOutput:          raw,
	}
}

// extractJSONObjectFromOutput tolerates leading/trailing non-JSON text in CLI stdout
// and extracts the first valid top-level JSON object that decodes into a non-empty map.
func extractJSONObjectFromOutput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		return trimmed
	}
	for start := 0; start < len(trimmed); start++ {
		if trimmed[start] != '{' {
			continue
		}
		depth := 0
		inString := false
		escaped := false
		for i := start; i < len(trimmed); i++ {
			ch := trimmed[i]
			if inString {
				if escaped {
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
					continue
				}
				if ch == '"' {
					inString = false
				}
				continue
			}
			switch ch {
			case '"':
				inString = true
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					cand := trimmed[start : i+1]
					if json.Valid([]byte(cand)) {
						var probe map[string]any
						if err := json.Unmarshal([]byte(cand), &probe); err == nil && len(probe) > 0 {
							return cand
						}
					}
					break
				}
			}
			if depth == 0 {
				break
			}
		}
	}
	return ""
}

func parseContactGetSelfJSON(raw string) SelfIdentity {
	jsonText := extractJSONObjectFromOutput(raw)
	if jsonText == "" {
		return SelfIdentity{}
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(jsonText), &root); err != nil || len(root) == 0 {
		return SelfIdentity{}
	}
	maps := extractNestedMaps(root)
	// Inspect both result[0] (array shape) and result (object shape), including orgEmployeeModel.
	var extra []map[string]any
	appendEmployeeCandidates := func(m map[string]any) {
		if len(m) == 0 {
			return
		}
		if emp := asMap(m["orgEmployeeModel"]); len(emp) > 0 {
			extra = append(extra, emp)
		}
		extra = append(extra, m)
	}
	for _, container := range maps {
		if arr, ok := container["result"].([]any); ok && len(arr) > 0 {
			appendEmployeeCandidates(asMap(arr[0]))
		}
		if obj := asMap(container["result"]); len(obj) > 0 {
			appendEmployeeCandidates(obj)
		}
		if emp := asMap(container["orgEmployeeModel"]); len(emp) > 0 {
			extra = append(extra, emp)
		}
	}
	candidates := append(extra, maps...)
	pick := func(keys ...string) string {
		for _, m := range candidates {
			if v := firstString(m, keys...); v != "" {
				return v
			}
		}
		return ""
	}
	return SelfIdentity{
		CorpID:         pick("corpId", "corp_id"),
		UserID:         pick("userId", "user_id", "staffId", "staff_id"),
		OpenDingTalkID: pick("openDingTalkId", "openDingtalkId", "open_dingtalk_id"),
		DisplayName:    pick("orgUserName", "displayName", "user_name", "userName", "name", "nick"),
	}
}

// AuthStatus executes `dws auth status --readonly -f json` in the user's isolated dirs.
// Uses separate stdout/stderr buffers so stderr notices never corrupt JSON parsing.
func (r *ExecDWSRunner) AuthStatus(ctx context.Context, dirs UserDirs) (AuthStatusResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return AuthStatusResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "auth", "status", "--readonly", "-f", "json")
	cmd.Env = r.isolatedEnv(dirs)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err = cmd.Run()
	raw := strings.TrimSpace(stdoutBuf.String())
	if jsonText := extractJSONObjectFromOutput(raw); jsonText != "" {
		var parsed map[string]any
		if jErr := json.Unmarshal([]byte(jsonText), &parsed); jErr == nil && len(parsed) > 0 {
			res := AuthStatusResult{
				CorpID:         firstNestedString(parsed, "corpId", "corp_id"),
				UserID:         firstNestedString(parsed, "userId", "user_id"),
				OpenDingTalkID: firstNestedString(parsed, "openDingTalkId", "openDingtalkId", "open_dingtalk_id"),
				DisplayName:    firstNestedString(parsed, "displayName", "user_name", "userName", "name", "nick"),
				ProfileName:    firstNestedString(parsed, "profile", "profileName", "currentProfile"),
				RawOutput:      raw,
			}
			for _, m := range extractNestedMaps(parsed) {
				if b, ok := m["authenticated"].(bool); ok {
					res.Authenticated = b
					break
				}
			}
			return res, nil
		}
	}
	if err != nil {
		return AuthStatusResult{Authenticated: false, RawOutput: raw}, nil
	}
	return AuthStatusResult{Authenticated: strings.Contains(strings.ToLower(raw), "authenticated"), RawOutput: raw}, nil
}

// GetSelf queries the authenticated user's DingTalk identity.
// It calls AuthStatus first; if openDingTalkId or displayName is missing (or AuthStatus failed),
// it enriches from read-only `dws contact user get-self -f json` using separate stdout/stderr buffers.
func (r *ExecDWSRunner) GetSelf(ctx context.Context, dirs UserDirs) (SelfIdentity, error) {
	bin, bErr := r.resolveBinary()
	if bErr != nil {
		return SelfIdentity{}, bErr
	}
	var self SelfIdentity
	st, stErr := r.AuthStatus(ctx, dirs)
	if stErr == nil {
		self = SelfIdentity{
			CorpID:         st.CorpID,
			UserID:         st.UserID,
			OpenDingTalkID: st.OpenDingTalkID,
			DisplayName:    st.DisplayName,
		}
	}
	if self.OpenDingTalkID != "" && self.DisplayName != "" {
		return self, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "contact", "user", "get-self", "-f", "json")
	cmd.Env = r.isolatedEnv(dirs)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	cErr := cmd.Run()
	if cErr != nil {
		self.Diagnostic = fmt.Sprintf("get_self_cmd_failed:%s", cErr.Error())
		if stErr != nil {
			return self, cErr
		}
		return self, nil
	}
	enriched := parseContactGetSelfJSON(strings.TrimSpace(stdoutBuf.String()))
	if enriched.OpenDingTalkID == "" && enriched.DisplayName == "" && enriched.UserID == "" {
		self.Diagnostic = "get_self_parse_empty"
	}
	self.CorpID = firstNonEmpty(self.CorpID, enriched.CorpID)
	self.UserID = firstNonEmpty(self.UserID, enriched.UserID)
	self.OpenDingTalkID = firstNonEmpty(self.OpenDingTalkID, enriched.OpenDingTalkID)
	self.DisplayName = firstNonEmpty(self.DisplayName, enriched.DisplayName)
	return self, nil
}

// ConsumeEvents runs `dws event consume <eventKey> -f ndjson` WITHOUT --flatten,
// keeps stdin open, waits for [event] ready, and terminates gracefully via SIGTERM on cancel.
func (r *ExecDWSRunner) ConsumeEvents(ctx context.Context, dirs UserDirs, profile string, eventKey string, onReady func(), onEvent func(InboundEvent)) error {
	bin, err := r.resolveBinary()
	if err != nil {
		return err
	}
	// Strictly NO --flatten so payload.body.messageAiSendFlag is preserved.
	args := []string{"event", "consume", eventKey, "-f", "ndjson"}
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile", p)
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = r.isolatedEnv(dirs)

	// Keep stdin open to prevent dws subprocess contract EOF exit.
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return err
	}

	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		return err
	}

	defaultTrigger := TriggerO2OAll
	if strings.Contains(eventKey, "receive_at") {
		defaultTrigger = TriggerAtMe
	}

	var stopOnce sync.Once
	gracefulStop := func() {
		stopOnce.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(syscall.SIGTERM)
			}
			_ = stdinPipe.Close()
		})
	}

	doneWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			gracefulStop()
		case <-doneWatch:
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderrPipe)
		readyCalled := false
		for sc.Scan() {
			line := sc.Text()
			if !readyCalled && strings.Contains(strings.ToLower(line), "[event] ready") {
				readyCalled = true
				if onReady != nil {
					onReady()
				}
			}
		}
	}()

	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stdoutPipe)
		buf := make([]byte, 0, 64*1024)
		sc.Buffer(buf, 2*1024*1024)
		for sc.Scan() {
			ev, parseErr := ParseRawEventLine(sc.Text(), defaultTrigger)
			if parseErr == nil && onEvent != nil {
				onEvent(ev)
			}
		}
	}()

	wg.Wait()
	close(doneWatch)
	_ = stdinPipe.Close()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return waitErr
}

// SendMessage runs `dws chat message send` with --ai-tag=true strictly enforced.
// Compatible with dws v1.0.74: uses --open-dingtalk-id / --user for 1:1 chats, --conversation-id
// for group chats, --content for message body, and omits unsupported --reply-to.
func (r *ExecDWSRunner) SendMessage(ctx context.Context, dirs UserDirs, req SendMessageRequest) (SendMessageResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return SendMessageResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Always force --ai-tag=true so DingTalk shows the official "通过 AI 发送" badge.
	args := []string{"chat", "message", "send", "--ai-tag=true", "-f", "json"}
	targetOpenID := strings.TrimSpace(req.TargetOpenDingTalkID)
	targetUserID := strings.TrimSpace(req.TargetUserID)
	convID := strings.TrimSpace(req.ConversationID)
	switch {
	case !req.IsGroup && targetOpenID != "":
		args = append(args, "--open-dingtalk-id", targetOpenID)
	case !req.IsGroup && targetUserID != "":
		args = append(args, "--user", targetUserID)
	case convID != "":
		args = append(args, "--conversation-id", convID)
	case targetOpenID != "":
		args = append(args, "--open-dingtalk-id", targetOpenID)
	case targetUserID != "":
		args = append(args, "--user", targetUserID)
	}
	if k := strings.TrimSpace(req.IdempotencyKey); k != "" {
		args = append(args, "--idempotency-key", k)
	}
	content := req.Content
	if req.IsGroup && len(req.AtOpenDingTalkIDs) > 0 {
		atIDs := make([]string, 0, len(req.AtOpenDingTalkIDs))
		seen := make(map[string]struct{}, len(req.AtOpenDingTalkIDs))
		for _, raw := range req.AtOpenDingTalkIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			atIDs = append(atIDs, id)
		}
		if len(atIDs) > 0 {
			args = append(args, "--at-open-dingtalk-ids", strings.Join(atIDs, ","))
			var prefix strings.Builder
			for _, id := range atIDs {
				placeholder := "<@" + id + ">"
				if !strings.Contains(content, placeholder) {
					prefix.WriteString(placeholder)
					prefix.WriteByte(' ')
				}
			}
			if prefix.Len() > 0 {
				content = prefix.String() + content
			}
		}
	}
	args = append(args, "--content", content)

	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	out, err := cmd.CombinedOutput()
	raw := strings.TrimSpace(string(out))
	if err != nil {
		return SendMessageResult{RawOutput: raw}, fmt.Errorf("dws send failed: %w (%s)", err, raw)
	}
	return extractSendMessageResult(raw, ""), nil
}

// ListGroupMessages reads recent messages from one group conversation.
func (r *ExecDWSRunner) ListGroupMessages(ctx context.Context, dirs UserDirs, profile, conversationID string, limit int) (string, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return "", err
	}
	if limit <= 0 {
		limit = 20
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"chat", "+chat-messages", "--group", strings.TrimSpace(conversationID), "--limit", fmt.Sprintf("%d", limit), "--no-reactions", "-f", "json"}
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile", p)
	}
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("dws chat messages failed: %w (%s)", err, strings.TrimSpace(stderrBuf.String()))
	}
	return strings.TrimSpace(stdoutBuf.String()), nil
}

// QuerySendStatus runs `dws chat message query-send-status --open-task-id <id> -f json`.
func (r *ExecDWSRunner) QuerySendStatus(ctx context.Context, dirs UserDirs, openTaskID string) (SendMessageResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return SendMessageResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	trimmedTaskID := strings.TrimSpace(openTaskID)
	cmd := exec.CommandContext(cctx, bin, "chat", "message", "query-send-status", "--open-task-id", trimmedTaskID, "-f", "json")
	cmd.Env = r.isolatedEnv(dirs)
	out, err := cmd.CombinedOutput()
	raw := strings.TrimSpace(string(out))
	if err != nil {
		return SendMessageResult{OpenTaskID: trimmedTaskID, RawOutput: raw}, fmt.Errorf("dws query-send-status failed: %w (%s)", err, raw)
	}
	return extractSendMessageResult(raw, trimmedTaskID), nil
}

// ResolveUserIDByOpenDingTalkID runs `dws contact user get-by-open-dingtalk-id --id <openId> -f json`.
func (r *ExecDWSRunner) ResolveUserIDByOpenDingTalkID(ctx context.Context, dirs UserDirs, profile, openDingTalkID string) (string, error) {
	openID := strings.TrimSpace(openDingTalkID)
	if openID == "" {
		return "", nil
	}
	bin, err := r.resolveBinary()
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	args := []string{"contact", "user", "get-by-open-dingtalk-id", "--id", openID, "-f", "json"}
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile", p)
	}
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("dws resolve user id failed: %w", err)
	}
	return extractResolvedUserID(strings.TrimSpace(stdoutBuf.String())), nil
}

func extractResolvedUserID(raw string) string {
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	candidates := []map[string]any{obj}
	for _, key := range []string{"data", "result", "user"} {
		if sub, ok := obj[key].(map[string]any); ok {
			candidates = append(candidates, sub)
			for _, nestedKey := range []string{"result", "user", "data"} {
				if deep, ok := sub[nestedKey].(map[string]any); ok {
					candidates = append(candidates, deep)
				}
			}
		}
	}
	for _, m := range candidates {
		for _, k := range []string{"userId", "user_id", "userid", "staffId", "staff_id"} {
			if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}
