// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spring-ai-alibaba/aistio/internal/dwsavatar"
)

type dwsLiveSession struct {
	dirs        dwsavatar.UserDirs
	cleanup     func()
	mu          sync.Mutex
	fingerprint string
}

func (s *Server) adoptLiveDWSDirs(ownerID string, dirs dwsavatar.UserDirs, cleanup func()) {
	if s == nil || strings.TrimSpace(ownerID) == "" {
		return
	}
	s.dwsLiveMu.Lock()
	if s.dwsLiveSessions == nil {
		s.dwsLiveSessions = make(map[string]*dwsLiveSession)
	}
	prev := s.dwsLiveSessions[ownerID]
	s.dwsLiveSessions[ownerID] = &dwsLiveSession{
		dirs:        dirs,
		cleanup:     cleanup,
		fingerprint: dwsCredentialFingerprint(dirs),
	}
	s.dwsLiveMu.Unlock()
	if prev != nil && prev.cleanup != nil && prev.dirs.RootDir != dirs.RootDir {
		prev.cleanup()
	}
}

func (s *Server) releaseLiveDWSDirs(ownerID string) {
	if s == nil {
		return
	}
	s.dwsLiveMu.Lock()
	sess := s.dwsLiveSessions[ownerID]
	delete(s.dwsLiveSessions, ownerID)
	s.dwsLiveMu.Unlock()
	if sess != nil && sess.cleanup != nil {
		sess.cleanup()
	}
}

func (s *Server) releaseAllLiveDWSDirs() {
	if s == nil {
		return
	}
	s.dwsLiveMu.Lock()
	sessions := s.dwsLiveSessions
	s.dwsLiveSessions = nil
	s.dwsLiveMu.Unlock()
	for _, sess := range sessions {
		if sess != nil && sess.cleanup != nil {
			sess.cleanup()
		}
	}
}

func (s *Server) liveDWSSession(ownerID string) *dwsLiveSession {
	if s == nil {
		return nil
	}
	s.dwsLiveMu.Lock()
	defer s.dwsLiveMu.Unlock()
	return s.dwsLiveSessions[ownerID]
}

func (s *Server) ensureLiveDWSDirs(ownerID, credsEnc string) (dwsavatar.UserDirs, error) {
	if sess := s.liveDWSSession(ownerID); sess != nil {
		return sess.dirs, nil
	}
	mgr := s.getDWSManager()
	dirs, cleanup, err := s.prepareEphemeralDWSDirs(mgr, ownerID, credsEnc)
	if err != nil {
		return dwsavatar.UserDirs{}, err
	}
	s.adoptLiveDWSDirs(ownerID, dirs, cleanup)
	if sess := s.liveDWSSession(ownerID); sess != nil {
		return sess.dirs, nil
	}
	return dirs, nil
}

func (s *Server) lockLiveDWSDirs(ownerID, credsEnc string) (dwsavatar.UserDirs, func(), error) {
	dirs, err := s.ensureLiveDWSDirs(ownerID, credsEnc)
	if err != nil {
		return dwsavatar.UserDirs{}, func() {}, err
	}
	sess := s.liveDWSSession(ownerID)
	if sess == nil {
		return dirs, func() {}, nil
	}
	sess.mu.Lock()
	return sess.dirs, sess.mu.Unlock, nil
}

func (s *Server) persistLiveDWSCredentials(ownerID string) error {
	sess := s.liveDWSSession(ownerID)
	if sess == nil || s.db == nil || s.db.Pool == nil {
		return nil
	}
	fingerprint := dwsCredentialFingerprint(sess.dirs)
	if fingerprint == "" || fingerprint == sess.fingerprint {
		return nil
	}
	packed, err := dwsavatar.PackCredentials(sess.dirs)
	if err != nil || strings.TrimSpace(packed) == "" {
		if err == nil {
			err = fmt.Errorf("empty dws credential pack")
		}
		return err
	}
	credsEnc, err := s.encryptBriefingSecret(packed)
	if err != nil || strings.TrimSpace(credsEnc) == "" {
		if err == nil {
			err = fmt.Errorf("encrypt dws credentials failed")
		}
		return err
	}
	_, err = s.db.Pool.Exec(context.Background(),
		`UPDATE cp.dws_avatar_accounts SET credentials_enc=$2, last_error='', updated_at=NOW() WHERE owner_user_id=$1 AND status='connected'`,
		ownerID, credsEnc)
	if err != nil {
		return err
	}
	sess.fingerprint = fingerprint
	return nil
}

func dwsCredentialFingerprint(dirs dwsavatar.UserDirs) string {
	h := sha256.New()
	addFile := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			return
		}
		_, _ = h.Write([]byte(path))
		_, _ = h.Write(raw)
	}
	for _, name := range []string{"token.json", "profiles.json", "identity.json"} {
		addFile(filepath.Join(dirs.ConfigDir, name))
	}
	_ = filepath.WalkDir(dirs.KeychainDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		addFile(path)
		return nil
	})
	sum := h.Sum(nil)
	if len(sum) == 0 {
		return ""
	}
	return hex.EncodeToString(sum)
}
