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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	EventKeyO2OAll = "user_im_message_receive_o2o_all"
	EventKeyAtMe   = "user_im_message_receive_at"

	TriggerO2OAll = "o2o_all"
	TriggerAtMe   = "at_me"
	TriggerBoth   = "both"

	ActionDirectReply  = "direct_reply"
	ActionDraftConfirm = "draft_confirm"
	ActionSummaryOnly  = "summary_only"

	AIFlagPolicyDowngrade = "downgrade_to_draft"
	AIFlagPolicyIgnore    = "ignore"

	ScheduleAlways   = "always"
	ScheduleOffHours = "off_hours"
	ScheduleCustom   = "custom"
)

// BinaryStatus describes whether the dws CLI binary is installed and executable.
type BinaryStatus struct {
	Available  bool   `json:"available"`
	BinaryPath string `json:"binaryPath,omitempty"`
	Version    string `json:"version,omitempty"`
	Message    string `json:"message"`
}

// UserDirs holds the strictly isolated DWS_CONFIG_DIR and DWS_KEYCHAIN_DIR pair for one employee.
type UserDirs struct {
	RootDir     string
	ConfigDir   string
	KeychainDir string
}

// SafeOwnerHash returns a filesystem-safe deterministic hash for an owner user ID.
func SafeOwnerHash(ownerUserID string) string {
	sum := sha256.Sum256([]byte("dws-avatar:" + strings.TrimSpace(ownerUserID)))
	return hex.EncodeToString(sum[:16])
}

// EnsureUserDirs creates the isolated 0700 config and keychain directories for one user.
func EnsureUserDirs(baseDir, ownerUserID string) (UserDirs, error) {
	owner := strings.TrimSpace(ownerUserID)
	if owner == "" {
		return UserDirs{}, fmt.Errorf("owner user id is required")
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		base = filepath.Join(os.TempDir(), "aistio-dws-avatar")
	}
	root := filepath.Join(base, SafeOwnerHash(owner))
	cfgDir := filepath.Join(root, "config")
	kcDir := filepath.Join(root, "keychain")
	for _, dir := range []string{root, cfgDir, kcDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return UserDirs{}, fmt.Errorf("mkdir %s: %w", dir, err)
		}
		_ = os.Chmod(dir, 0o700)
	}
	return UserDirs{
		RootDir:     root,
		ConfigDir:   cfgDir,
		KeychainDir: kcDir,
	}, nil
}

// CreateEphemeralUserDirs creates a strictly isolated temporary 0700 directory pair
// (with 0600 restored credential files) for a single DWS CLI invocation or listener lifecycle.
// The caller must invoke the returned cleanup function immediately after use.
func CreateEphemeralUserDirs(baseDir, ownerUserID string) (UserDirs, func(), error) {
	owner := strings.TrimSpace(ownerUserID)
	if owner == "" {
		return UserDirs{}, func() {}, fmt.Errorf("owner user id is required")
	}
	base := strings.TrimSpace(baseDir)
	if base == "" {
		base = filepath.Join(os.TempDir(), "aistio-dws-avatar")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return UserDirs{}, func() {}, fmt.Errorf("mkdir base %s: %w", base, err)
	}
	_ = os.Chmod(base, 0o700)
	root, err := os.MkdirTemp(base, "ephemeral-"+SafeOwnerHash(owner)+"-")
	if err != nil {
		return UserDirs{}, func() {}, fmt.Errorf("mkdtemp: %w", err)
	}
	_ = os.Chmod(root, 0o700)
	cfgDir := filepath.Join(root, "config")
	kcDir := filepath.Join(root, "keychain")
	for _, dir := range []string{cfgDir, kcDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			_ = os.RemoveAll(root)
			return UserDirs{}, func() {}, fmt.Errorf("mkdir %s: %w", dir, err)
		}
		_ = os.Chmod(dir, 0o700)
	}
	dirs := UserDirs{
		RootDir:     root,
		ConfigDir:   cfgDir,
		KeychainDir: kcDir,
	}
	cleanup := func() {
		_ = os.RemoveAll(root)
	}
	return dirs, cleanup, nil
}

// RemoveUserDirs deletes the physical isolated directories for one user on unbind.
func RemoveUserDirs(dirs UserDirs) error {
	if strings.TrimSpace(dirs.RootDir) == "" {
		return nil
	}
	return os.RemoveAll(dirs.RootDir)
}

// DeviceLoginInfo holds parsed OAuth device-flow fields from dws stderr.
type DeviceLoginInfo struct {
	UserCode                string    `json:"userCode"`
	VerificationURI         string    `json:"verificationUri"`
	VerificationURIComplete string    `json:"verificationUriComplete"`
	ExpiresIn               int       `json:"expiresIn"`
	StartedAt               time.Time `json:"startedAt"`
	ExpiresAt               time.Time `json:"expiresAt"`
}

// DeviceLoginProcess represents a running dws auth login --device child process.
type DeviceLoginProcess struct {
	Info   DeviceLoginInfo
	Done   <-chan error
	Cancel func()
}

// AuthStatusResult represents the result of dws auth status --readonly.
type AuthStatusResult struct {
	Authenticated  bool   `json:"authenticated"`
	CorpID         string `json:"corpId,omitempty"`
	UserID         string `json:"userId,omitempty"`
	OpenDingTalkID string `json:"openDingtalkId,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	ProfileName    string `json:"profileName,omitempty"`
	RawOutput      string `json:"-"`
}

// SelfIdentity holds the authenticated DingTalk user's identity.
type SelfIdentity struct {
	CorpID         string `json:"corpId,omitempty"`
	UserID         string `json:"userId,omitempty"`
	OpenDingTalkID string `json:"openDingtalkId,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	Diagnostic     string `json:"-"` // Sanitized non-sensitive diagnostic status when partial/fallback.
}

// InboundEvent represents a normalized raw event from dws event consume (without --flatten).
type InboundEvent struct {
	EventID              string    `json:"eventId"`
	MessageID            string    `json:"messageId"`
	EventType            string    `json:"eventType"`
	TriggerSource        string    `json:"triggerSource"`
	ConversationID       string    `json:"conversationId"`
	SenderOpenDingTalkID string    `json:"senderOpenDingtalkId"`
	SenderUserID         string    `json:"senderUserId"`
	SenderName           string    `json:"senderName"`
	Content              string    `json:"content"`
	MessageAiSendFlag    string    `json:"messageAiSendFlag"`
	ReceivedAt           time.Time `json:"receivedAt"`
	RawJSON              string    `json:"-"`
}

// SendMessageRequest defines parameters for dws chat message send (always with --ai-tag=true).
type SendMessageRequest struct {
	ConversationID       string
	TargetOpenDingTalkID string
	TargetUserID         string
	IsGroup              bool
	Content              string
	IdempotencyKey       string
	ReplyToMessageID     string
	AtOpenDingTalkIDs    []string
}

// SendMessageResult captures openTaskId and openMessageId from send + query-send-status.
type SendMessageResult struct {
	OpenTaskID         string `json:"openTaskId,omitempty"`
	OpenMessageID      string `json:"openMessageId,omitempty"`
	OpenConversationID string `json:"openConversationId,omitempty"`
	RawOutput          string `json:"-"`
}

// ScheduleConfig defines visual custom schedule rules evaluated in Asia/Shanghai.
// Weekdays uses ISO weekday numbers: 1=Monday ... 7=Sunday.
type ScheduleConfig struct {
	Weekdays  []int  `json:"weekdays"`
	StartTime string `json:"startTime"` // "HH:mm"
	EndTime   string `json:"endTime"`   // "HH:mm"
}

// DWSRunner abstracts the dws CLI subprocess so production and tests share one clean contract.
type DWSRunner interface {
	CheckBinary(ctx context.Context) BinaryStatus
	StartDeviceLogin(ctx context.Context, dirs UserDirs, profile string) (*DeviceLoginProcess, error)
	AuthStatus(ctx context.Context, dirs UserDirs) (AuthStatusResult, error)
	GetSelf(ctx context.Context, dirs UserDirs) (SelfIdentity, error)
	ConsumeEvents(ctx context.Context, dirs UserDirs, profile string, eventKey string, onReady func(), onEvent func(InboundEvent)) error
	SendMessage(ctx context.Context, dirs UserDirs, req SendMessageRequest) (SendMessageResult, error)
	QuerySendStatus(ctx context.Context, dirs UserDirs, openTaskID string) (SendMessageResult, error)
}

// OpenDingTalkIDResolver is an optional read-only extension implemented by ExecDWSRunner
// to resolve a group member's openDingTalkId to an enterprise userId (staffId) for real @ mentions.
type OpenDingTalkIDResolver interface {
	ResolveUserIDByOpenDingTalkID(ctx context.Context, dirs UserDirs, profile, openDingTalkID string) (string, error)
}
