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
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type LoginSessionSnapshot struct {
	Active bool            `json:"active"`
	Status string          `json:"status"` // "pending" | "completed" | "failed" | "expired"
	Info   DeviceLoginInfo `json:"info"`
	Error  string          `json:"error,omitempty"`
}

type loginSession struct {
	proc     *DeviceLoginProcess
	status   string
	errMsg   string
	canceled bool // set when this session is stopped on purpose (unbind, emergency stop, replacement, shutdown)
}

type listenerHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Manager owns per-user DWS device-login processes and event-consume subprocess loops.
type Manager struct {
	runner  DWSRunner
	baseDir string

	mu        sync.Mutex
	logins    map[string]*loginSession
	listeners map[string]*listenerHandle
}

func NewManager(runner DWSRunner, baseDir string) *Manager {
	if runner == nil {
		runner = NewExecDWSRunner("")
	}
	if strings.TrimSpace(baseDir) == "" {
		baseDir = strings.TrimSpace(os.Getenv("AISTIO_DWS_DATA_DIR"))
	}
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), "aistio-dws-avatar")
	}
	return &Manager{
		runner:    runner,
		baseDir:   baseDir,
		logins:    make(map[string]*loginSession),
		listeners: make(map[string]*listenerHandle),
	}
}

func (m *Manager) Runner() DWSRunner {
	return m.runner
}

func (m *Manager) BaseDir() string {
	return m.baseDir
}

func (m *Manager) CheckBinary(ctx context.Context) BinaryStatus {
	return m.runner.CheckBinary(ctx)
}

func (m *Manager) EnsureDirs(ownerUserID string) (UserDirs, error) {
	return EnsureUserDirs(m.baseDir, ownerUserID)
}

// CreateEphemeralDirs creates a temporary 0700/0600 directory pair that is deleted immediately after use.
func (m *Manager) CreateEphemeralDirs(ownerUserID string) (UserDirs, func(), error) {
	return CreateEphemeralUserDirs(m.baseDir, ownerUserID)
}

// StartDeviceLogin begins or replaces an active device login session for one employee.
func (m *Manager) StartDeviceLogin(ctx context.Context, ownerUserID, profile string, onComplete func(AuthStatusResult, UserDirs, error)) (DeviceLoginInfo, error) {
	dirs, cleanupDirs, err := m.CreateEphemeralDirs(ownerUserID)
	if err != nil {
		return DeviceLoginInfo{}, err
	}

	m.mu.Lock()
	var prevCancel func()
	if prev, ok := m.logins[ownerUserID]; ok {
		prev.canceled = true
		if prev.proc != nil {
			prevCancel = prev.proc.Cancel
		}
	}
	m.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}

	proc, err := m.runner.StartDeviceLogin(ctx, dirs, profile)
	if err != nil {
		cleanupDirs()
		return DeviceLoginInfo{}, err
	}

	sess := &loginSession{
		proc:   proc,
		status: "pending",
	}
	m.mu.Lock()
	var replacedCancel func()
	if prev, ok := m.logins[ownerUserID]; ok && prev != sess {
		// A concurrent start stored another session while this one was launching.
		prev.canceled = true
		if prev.proc != nil {
			replacedCancel = prev.proc.Cancel
		}
	}
	m.logins[ownerUserID] = sess
	m.mu.Unlock()
	if replacedCancel != nil {
		replacedCancel()
	}

	go func() {
		defer cleanupDirs()
		waitErr := <-proc.Done
		if m.loginStoppedOnPurpose(ownerUserID, sess) {
			return
		}
		var statusRes AuthStatusResult
		if waitErr == nil {
			statusRes, waitErr = m.runner.AuthStatus(context.Background(), dirs)
			if m.loginStoppedOnPurpose(ownerUserID, sess) {
				return
			}
		}
		m.mu.Lock()
		if sess.canceled || m.logins[ownerUserID] != sess {
			m.mu.Unlock()
			return
		}
		if cur, ok := m.logins[ownerUserID]; ok && cur == sess {
			if waitErr != nil {
				cur.status = "failed"
				cur.errMsg = waitErr.Error()
			} else if statusRes.Authenticated {
				cur.status = "completed"
			} else {
				cur.status = "failed"
				cur.errMsg = "授权未完成或已过期"
			}
		}
		m.mu.Unlock()
		if onComplete != nil {
			onComplete(statusRes, dirs, waitErr)
		}
	}()

	return proc.Info, nil
}

// loginStoppedOnPurpose reports whether sess was cancelled on purpose or is no longer
// the active login session for ownerUserID. Such a session must not write back a result.
func (m *Manager) loginStoppedOnPurpose(ownerUserID string, sess *loginSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return sess.canceled || m.logins[ownerUserID] != sess
}

// GetLoginSession returns the current device-login snapshot for ownerUserID.
func (m *Manager) GetLoginSession(ownerUserID string) *LoginSessionSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.logins[ownerUserID]
	if !ok || sess == nil || sess.proc == nil {
		return nil
	}
	st := sess.status
	if st == "pending" && !sess.proc.Info.ExpiresAt.IsZero() && time.Now().UTC().After(sess.proc.Info.ExpiresAt) {
		st = "expired"
	}
	return &LoginSessionSnapshot{
		Active: st == "pending",
		Status: st,
		Info:   sess.proc.Info,
		Error:  sess.errMsg,
	}
}

// StartListeners starts both O2O and @me raw event consume loops with exponential backoff (1s..30s).
func (m *Manager) StartListeners(ownerUserID, profile string, dirs UserDirs, onEvent func(InboundEvent), onHeartbeat func()) {
	m.StartListenersWithCleanup(ownerUserID, profile, dirs, nil, onEvent, onHeartbeat)
}

// StartListenersWithCleanup starts O2O and @me event loops and invokes cleanup (e.g. deleting ephemeral temp dirs) when stopped.
func (m *Manager) StartListenersWithCleanup(ownerUserID, profile string, dirs UserDirs, cleanup func(), onEvent func(InboundEvent), onHeartbeat func()) {
	m.StopOwnerListeners(ownerUserID)
	lctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	m.mu.Lock()
	m.listeners[ownerUserID] = &listenerHandle{cancel: cancel, done: done}
	m.mu.Unlock()

	go func() {
		defer func() {
			if cleanup != nil {
				cleanup()
			}
			close(done)
		}()
		var wg sync.WaitGroup
		for _, evKey := range []string{EventKeyO2OAll, EventKeyAtMe} {
			key := evKey
			wg.Add(1)
			go func() {
				defer wg.Done()
				backoff := time.Second
				for {
					if lctx.Err() != nil {
						return
					}
					err := m.runner.ConsumeEvents(lctx, dirs, profile, key, func() {
						backoff = time.Second
						if onHeartbeat != nil {
							onHeartbeat()
						}
					}, onEvent)
					if lctx.Err() != nil {
						return
					}
					_ = err
					timer := time.NewTimer(backoff)
					select {
					case <-lctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
					backoff *= 2
					if backoff > 30*time.Second {
						backoff = 30 * time.Second
					}
				}
			}()
		}
		wg.Wait()
	}()
}

// StopOwnerListeners gracefully stops all running event listeners for one owner.
func (m *Manager) StopOwnerListeners(ownerUserID string) {
	m.mu.Lock()
	h, ok := m.listeners[ownerUserID]
	if ok {
		delete(m.listeners, ownerUserID)
	}
	m.mu.Unlock()
	if ok && h != nil {
		h.cancel()
		select {
		case <-h.done:
		case <-time.After(3 * time.Second):
		}
	}
}

// StopOwner stops both login session and event listeners for one owner (used by emergency-stop & unbind).
func (m *Manager) StopOwner(ownerUserID string) {
	m.mu.Lock()
	if sess, ok := m.logins[ownerUserID]; ok {
		sess.canceled = true
		if sess.proc != nil && sess.proc.Cancel != nil {
			sess.proc.Cancel()
		}
		delete(m.logins, ownerUserID)
	}
	m.mu.Unlock()
	m.StopOwnerListeners(ownerUserID)
}

// IsListening reports whether an owner currently has an active event listener handle.
func (m *Manager) IsListening(ownerUserID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.listeners[ownerUserID]
	return ok
}

// Close gracefully stops every active login session and event listener across all owners.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	owners := make([]string, 0, len(m.logins)+len(m.listeners))
	seen := make(map[string]bool)
	for k := range m.logins {
		if !seen[k] {
			seen[k] = true
			owners = append(owners, k)
		}
	}
	for k := range m.listeners {
		if !seen[k] {
			seen[k] = true
			owners = append(owners, k)
		}
	}
	m.mu.Unlock()
	for _, owner := range owners {
		m.StopOwner(owner)
	}
}

type packedBundle struct {
	Config   map[string]string `json:"config"`
	Keychain map[string]string `json:"keychain"`
}

// PackCredentials serializes files from config + keychain dirs so they can be AES-GCM encrypted in PG.
func PackCredentials(dirs UserDirs) (string, error) {
	bundle := packedBundle{
		Config:   make(map[string]string),
		Keychain: make(map[string]string),
	}
	collect := func(root string, dst map[string]string) error {
		if strings.TrimSpace(root) == "" {
			return nil
		}
		if _, err := os.Stat(root); os.IsNotExist(err) {
			return nil
		}
		return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			dst[filepath.ToSlash(rel)] = base64.StdEncoding.EncodeToString(raw)
			return nil
		})
	}
	if err := collect(dirs.ConfigDir, bundle.Config); err != nil {
		return "", err
	}
	if err := collect(dirs.KeychainDir, bundle.Keychain); err != nil {
		return "", err
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// RestoreCredentials unpacks decrypted config + keychain files back into isolated 0700/0600 dirs.
func RestoreCredentials(dirs UserDirs, packed string) error {
	if strings.TrimSpace(packed) == "" {
		return nil
	}
	var bundle packedBundle
	if err := json.Unmarshal([]byte(packed), &bundle); err != nil {
		return err
	}
	writeMap := func(root string, src map[string]string) error {
		for rel, b64 := range src {
			clean := filepath.Clean(filepath.FromSlash(rel))
			if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
				continue
			}
			target := filepath.Join(root, clean)
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return err
			}
			if err := os.WriteFile(target, raw, 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	if err := writeMap(dirs.ConfigDir, bundle.Config); err != nil {
		return err
	}
	return writeMap(dirs.KeychainDir, bundle.Keychain)
}
