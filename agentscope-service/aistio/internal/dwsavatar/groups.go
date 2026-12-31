// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.
package dwsavatar

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type MyGroup struct {
	ConversationID string `json:"conversationId"`
	Name           string `json:"name"`
	MemberCount    int    `json:"memberCount,omitempty"`
	Type           string `json:"type,omitempty"`
}

// ListMyGroups returns the groups joined by the authorized DWS user.
func (r *ExecDWSRunner) ListMyGroups(ctx context.Context, dirs UserDirs, profile string) ([]MyGroup, error) {
	bin, err := r.resolveBinary()
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	args := []string{"chat", "+my-groups", "--page-all", "--limit", "200", "-f", "json"}
	if p := strings.TrimSpace(profile); p != "" {
		args = append(args, "--profile", p)
	}
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Env = r.isolatedEnv(dirs)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("dws my-groups failed: %w (%s)", err, strings.TrimSpace(stderrBuf.String()))
	}
	return parseMyGroups(stdoutBuf.String())
}

func parseMyGroups(raw string) ([]MyGroup, error) {
	var envelope struct {
		Groups []MyGroup `json:"groups"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &envelope); err != nil {
		return nil, err
	}
	out := make([]MyGroup, 0, len(envelope.Groups))
	seen := map[string]bool{}
	for _, group := range envelope.Groups {
		id := strings.TrimSpace(group.ConversationID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		group.ConversationID = id
		group.Name = strings.TrimSpace(group.Name)
		out = append(out, group)
	}
	return out, nil
}
