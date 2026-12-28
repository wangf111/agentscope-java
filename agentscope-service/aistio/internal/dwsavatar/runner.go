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

// AuthStatus executes `dws auth status --readonly -f json` in the user's isolated dirs.
func (r *ExecDWSRunner) AuthStatus(ctx context.Context, dirs UserDirs) (AuthStatusResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return AuthStatusResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "auth", "status", "--readonly", "-f", "json")
	cmd.Env = r.isolatedEnv(dirs)
	out, err := cmd.CombinedOutput()
	raw := strings.TrimSpace(string(out))
	var parsed map[string]any
	if jErr := json.Unmarshal([]byte(raw), &parsed); jErr == nil && len(parsed) > 0 {
		res := AuthStatusResult{
			CorpID:         firstString(parsed, "corpId", "corp_id"),
			UserID:         firstString(parsed, "userId", "user_id"),
			OpenDingTalkID: firstString(parsed, "openDingtalkId", "open_dingtalk_id"),
			DisplayName:    firstString(parsed, "displayName", "name", "nick"),
			ProfileName:    firstString(parsed, "profile", "profileName", "currentProfile"),
			RawOutput:      raw,
		}
		if b, ok := parsed["authenticated"].(bool); ok {
			res.Authenticated = b
		}
		return res, nil
	}
	if err != nil {
		return AuthStatusResult{Authenticated: false, RawOutput: raw}, nil
	}
	return AuthStatusResult{Authenticated: strings.Contains(strings.ToLower(raw), "authenticated"), RawOutput: raw}, nil
}

// GetSelf queries the authenticated user's DingTalk identity.
func (r *ExecDWSRunner) GetSelf(ctx context.Context, dirs UserDirs) (SelfIdentity, error) {
	st, err := r.AuthStatus(ctx, dirs)
	if err != nil {
		return SelfIdentity{}, err
	}
	return SelfIdentity{
		CorpID:         st.CorpID,
		UserID:         st.UserID,
		OpenDingTalkID: st.OpenDingTalkID,
		DisplayName:    st.DisplayName,
	}, nil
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
func (r *ExecDWSRunner) SendMessage(ctx context.Context, dirs UserDirs, req SendMessageRequest) (SendMessageResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return SendMessageResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Always force --ai-tag=true so DingTalk shows the official "通过 AI 发送" badge.
	args := []string{"chat", "message", "send", "--ai-tag=true", "-f", "json"}
	if strings.TrimSpace(req.ConversationID) != "" {
		args = append(args, "--conversation-id", strings.TrimSpace(req.ConversationID))
	} else if strings.TrimSpace(req.TargetUserID) != "" {
		args = append(args, "--user-id", strings.TrimSpace(req.TargetUserID))
	}
	if strings.TrimSpace(req.IdempotencyKey) != "" {
		args = append(args, "--idempotency-key", strings.TrimSpace(req.IdempotencyKey))
	}
	if strings.TrimSpace(req.ReplyToMessageID) != "" {
		args = append(args, "--reply-to", strings.TrimSpace(req.ReplyToMessageID))
	}
	args = append(args, "--text", req.Content)

	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	out, err := cmd.CombinedOutput()
	raw := strings.TrimSpace(string(out))
	if err != nil {
		return SendMessageResult{RawOutput: raw}, fmt.Errorf("dws send failed: %w (%s)", err, raw)
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(raw), &parsed)
	return SendMessageResult{
		OpenTaskID:         firstString(parsed, "openTaskId", "open_task_id", "taskId"),
		OpenMessageID:      firstString(parsed, "openMessageId", "open_message_id", "messageId"),
		OpenConversationID: firstString(parsed, "openConversationId", "open_conversation_id", "conversationId"),
		RawOutput:          raw,
	}, nil
}

// QuerySendStatus runs `dws chat message query-send-status --open-task-id <id> -f json`.
func (r *ExecDWSRunner) QuerySendStatus(ctx context.Context, dirs UserDirs, openTaskID string) (SendMessageResult, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return SendMessageResult{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "chat", "message", "query-send-status", "--open-task-id", strings.TrimSpace(openTaskID), "-f", "json")
	cmd.Env = r.isolatedEnv(dirs)
	out, err := cmd.CombinedOutput()
	raw := strings.TrimSpace(string(out))
	if err != nil {
		return SendMessageResult{OpenTaskID: openTaskID, RawOutput: raw}, fmt.Errorf("dws query-send-status failed: %w (%s)", err, raw)
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(raw), &parsed)
	return SendMessageResult{
		OpenTaskID:         firstNonEmpty(firstString(parsed, "openTaskId", "open_task_id"), openTaskID),
		OpenMessageID:      firstString(parsed, "openMessageId", "open_message_id", "messageId"),
		OpenConversationID: firstString(parsed, "openConversationId", "open_conversation_id", "conversationId"),
		RawOutput:          raw,
	}, nil
}
