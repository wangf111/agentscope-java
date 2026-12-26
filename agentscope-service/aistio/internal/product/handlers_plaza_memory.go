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
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const plazaMemoryMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.plaza_bot_evolution_proposals (
    proposal_id      TEXT PRIMARY KEY,
    agent_id         TEXT NOT NULL,
    kind             TEXT NOT NULL,
    title            TEXT NOT NULL,
    rationale        TEXT NOT NULL DEFAULT '',
    current_content  TEXT NOT NULL DEFAULT '',
    proposed_content TEXT NOT NULL,
    target_path      TEXT NOT NULL DEFAULT '',
    submitter_id     TEXT NOT NULL,
    submitter_name   TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'pending',
    reviewer_id      TEXT NOT NULL DEFAULT '',
    review_reason    TEXT NOT NULL DEFAULT '',
    applied_version  INTEGER NOT NULL DEFAULT 0,
    previous_version INTEGER NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_evolution_agent_status
    ON cp.plaza_bot_evolution_proposals (agent_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_plaza_bot_evolution_status
    ON cp.plaza_bot_evolution_proposals (status, updated_at DESC);
`

func (s *Server) registerPlazaMemory(p *gin.RouterGroup) {
	// User x Bot private memory backed by native cp.memory_stores / cp.memories / cp.memory_versions
	p.GET("/memory/:userId/:agentId", s.plazaGetMemory)
	p.PUT("/memory/:userId/:agentId/toggle", s.plazaToggleMemory)
	p.PUT("/memory/:userId/:agentId/items", s.plazaPutMemoryItem)
	p.DELETE("/memory/:userId/:agentId/items", s.plazaDeleteMemoryItem)
	p.GET("/memory/:userId/:agentId/versions", s.plazaListMemoryVersions)
	p.POST("/memory/:userId/:agentId/rollback", s.plazaRollbackMemoryItem)

	// Public Bot controllable evolution proposals & native cp.agent_versions rollback
	p.GET("/evolution/:agentId/proposals", s.plazaListEvolutionProposals)
	p.POST("/evolution/:agentId/proposals", s.plazaCreateEvolutionProposal)
	p.POST("/evolution/proposals/:id/review", s.plazaReviewEvolutionProposal)
	p.GET("/evolution/:agentId/versions", s.plazaListEvolutionVersions)
	p.POST("/evolution/:agentId/rollback", s.plazaRollbackEvolutionVersion)
}

var sensitiveSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._-]{20,}\b`),
	regexp.MustCompile(`(?i)(api[_-]?key|app[_-]?secret|client[_-]?secret|access[_-]?token|password|passwd|secret[_-]?key)\s*[:=]\s*["']?[A-Za-z0-9._/+=-]{8,}["']?`),
}

func containsSensitiveSecret(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	for _, re := range sensitiveSecretPatterns {
		if re.MatchString(trimmed) {
			return true
		}
	}
	return false
}

func normalizeMemoryItemPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	p = strings.TrimPrefix(p, "/")
	if p == "" || len(p) > 160 || strings.Contains(p, "\x00") || strings.Contains(p, "..") {
		return "", errors.New("invalid memory path")
	}
	return p, nil
}

func privateMemoryStoreName(agentID string) string {
	return "botmem:" + strings.TrimSpace(agentID)
}

func publicKnowledgeStoreName(agentID string) string {
	return "botpub:" + strings.TrimSpace(agentID)
}

const publicKnowledgeOwnerID = "public"

type plazaMemoryItem struct {
	MemoryID    string `json:"memory_id"`
	StoreID     string `json:"store_id"`
	Path        string `json:"path"`
	Content     string `json:"content"`
	HeadVersion int    `json:"head_version"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

type plazaMemoryVersion struct {
	Version   int    `json:"version"`
	Content   string `json:"content"`
	CreatedAt int64  `json:"created_at"`
}

// parseMemoryEnabledFromPrefs reads memory_enabled from cp.plaza_user_bot_prefs.preferences_json
// while preserving backward compatibility with legacy JSON array format.
func parseMemoryEnabledFromPrefs(raw []byte) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] == '[' {
		return true
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return true
	}
	if v, ok := obj["memory_enabled"]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return true
}

func mergeMemoryEnabledIntoPrefs(raw []byte, enabled bool) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return plazaMarshalJSON(map[string]any{"items": []any{}, "memory_enabled": enabled}, `{"items":[],"memory_enabled":true}`)
	}
	if trimmed[0] == '[' {
		var items []any
		if err := json.Unmarshal(raw, &items); err != nil {
			items = []any{}
		}
		return plazaMarshalJSON(map[string]any{"items": items, "memory_enabled": enabled}, `{"items":[],"memory_enabled":true}`)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		obj = map[string]any{"items": []any{}}
	}
	if _, ok := obj["items"]; !ok {
		obj["items"] = []any{}
	}
	obj["memory_enabled"] = enabled
	return plazaMarshalJSON(obj, `{"items":[],"memory_enabled":true}`)
}

func (s *Server) getUserBotMemoryEnabled(ctx context.Context, userID, agentID string) (bool, error) {
	var prefsRaw []byte
	err := s.db.Pool.QueryRow(ctx,
		`SELECT preferences_json FROM cp.plaza_user_bot_prefs WHERE user_id = $1 AND agent_id = $2`,
		userID, agentID).Scan(&prefsRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	return parseMemoryEnabledFromPrefs(prefsRaw), nil
}

func (s *Server) findMemoryStore(ctx context.Context, ownerID, name string) (string, error) {
	var storeID string
	err := s.db.Pool.QueryRow(ctx,
		`SELECT store_id FROM memory_stores
		 WHERE owner_id = $1 AND name = $2 AND archived_at IS NULL
		 ORDER BY row_id ASC LIMIT 1`,
		ownerID, name).Scan(&storeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return storeID, err
}

func (s *Server) ensureMemoryStore(ctx context.Context, ownerID, name, description string) (string, error) {
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "store:"+ownerID+"/"+name); err != nil {
		return "", err
	}
	var storeID string
	err = tx.QueryRow(ctx,
		`SELECT store_id FROM memory_stores
		 WHERE owner_id = $1 AND name = $2 AND archived_at IS NULL
		 ORDER BY row_id ASC LIMIT 1`,
		ownerID, name).Scan(&storeID)
	if err == nil && storeID != "" {
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return storeID, nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	storeID = shortID("ms_")
	now := nowMillis()
	if _, err := tx.Exec(ctx,
		`INSERT INTO memory_stores (store_id, owner_id, name, description, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $5)`,
		storeID, ownerID, name, nullStr(description), now); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return storeID, nil
}

func (s *Server) listStoreMemoryItems(ctx context.Context, storeID string) ([]plazaMemoryItem, error) {
	if storeID == "" {
		return []plazaMemoryItem{}, nil
	}
	rows, err := s.db.Pool.Query(ctx,
		`SELECT memory_id, store_id, path, content, head_version, created_at, updated_at
		 FROM memories WHERE store_id = $1 ORDER BY updated_at DESC, path ASC`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []plazaMemoryItem{}
	for rows.Next() {
		var item plazaMemoryItem
		if err := rows.Scan(&item.MemoryID, &item.StoreID, &item.Path, &item.Content, &item.HeadVersion, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *Server) upsertStoreMemoryItem(ctx context.Context, storeID, memPath, content string) (plazaMemoryItem, int, error) {
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		return plazaMemoryItem{}, 0, err
	}
	defer tx.Rollback(ctx)
	item, prevVer, err := upsertStoreMemoryItemInTx(ctx, tx, storeID, memPath, content)
	if err != nil {
		return plazaMemoryItem{}, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return plazaMemoryItem{}, 0, err
	}
	return item, prevVer, nil
}

func upsertStoreMemoryItemInTx(ctx context.Context, tx pgx.Tx, storeID, memPath, content string) (plazaMemoryItem, int, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, storeID+"/"+memPath); err != nil {
		return plazaMemoryItem{}, 0, err
	}
	var mid string
	var hv int
	var created int64
	err := tx.QueryRow(ctx,
		`SELECT memory_id, head_version, created_at FROM memories WHERE store_id = $1 AND path = $2`,
		storeID, memPath).Scan(&mid, &hv, &created)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return plazaMemoryItem{}, 0, err
	}
	now := nowMillis()
	prevVer := hv
	newVer := hv + 1
	if hv == 0 {
		mid = shortID("mem_")
		created = now
		_, err = tx.Exec(ctx,
			`INSERT INTO memories (memory_id, store_id, path, content, head_version, created_at, updated_at)
			 VALUES ($1, $2, $3, $4, 1, $5, $5)`,
			mid, storeID, memPath, content, now)
	} else {
		_, err = tx.Exec(ctx,
			`UPDATE memories SET content = $1, head_version = $2, updated_at = $3 WHERE memory_id = $4`,
			content, newVer, now, mid)
	}
	if err != nil {
		return plazaMemoryItem{}, 0, err
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO memory_versions (memory_id, version, content, created_at) VALUES ($1, $2, $3, $4)`,
		mid, newVer, content, now); err != nil {
		return plazaMemoryItem{}, 0, err
	}
	return plazaMemoryItem{
		MemoryID:    mid,
		StoreID:     storeID,
		Path:        memPath,
		Content:     content,
		HeadVersion: newVer,
		CreatedAt:   created,
		UpdatedAt:   now,
	}, prevVer, nil
}

// --- Private Memory Handlers ---

func (s *Server) plazaGetMemory(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	if userID == "" || agentID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId and agentId are required"})
		return
	}
	ctx := c.Request.Context()
	enabled, err := s.getUserBotMemoryEnabled(ctx, userID, agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	items, err := s.listStoreMemoryItems(ctx, storeID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	pubStoreID, err := s.findMemoryStore(ctx, publicKnowledgeOwnerID, publicKnowledgeStoreName(agentID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	publicItems, err := s.listStoreMemoryItems(ctx, pubStoreID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"user_id":         userID,
		"agent_id":        agentID,
		"enabled":         enabled,
		"store_id":        storeID,
		"public_store_id": pubStoreID,
		"items":           items,
		"public_items":    publicItems,
	})
}

func (s *Server) plazaToggleMemory(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Enabled == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enabled boolean is required"})
		return
	}
	ctx := c.Request.Context()
	var rules string
	var subscribed bool
	var prefsRaw, sessRaw []byte
	err := s.db.Pool.QueryRow(ctx,
		`SELECT rules, subscribed, preferences_json, scoped_sessions_json
		 FROM cp.plaza_user_bot_prefs WHERE user_id = $1 AND agent_id = $2`,
		userID, agentID).Scan(&rules, &subscribed, &prefsRaw, &sessRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		prefsRaw = []byte("[]")
		sessRaw = []byte("{}")
	} else if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	mergedPrefs := mergeMemoryEnabledIntoPrefs(prefsRaw, *body.Enabled)
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO cp.plaza_user_bot_prefs (user_id, agent_id, rules, subscribed, preferences_json, scoped_sessions_json, updated_at)
		 VALUES ($1, $2, $3, $4, $5::jsonb, $6::jsonb, NOW())
		 ON CONFLICT (user_id, agent_id) DO UPDATE SET
		   preferences_json = EXCLUDED.preferences_json,
		   updated_at = NOW()`,
		userID, agentID, rules, subscribed, string(mergedPrefs), string(sessRaw))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"user_id":  userID,
		"agent_id": agentID,
		"enabled":  *body.Enabled,
	})
}

func (s *Server) plazaPutMemoryItem(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	memPath, err := normalizeMemoryItemPath(body.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	content := strings.TrimSpace(body.Content)
	if content == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content is required"})
		return
	}
	if containsSensitiveSecret(content) || containsSensitiveSecret(memPath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "疑似包含明文密钥或敏感凭据，已拦截写入"})
		return
	}
	ctx := c.Request.Context()
	storeID, err := s.ensureMemoryStore(ctx, userID, privateMemoryStoreName(agentID), "User private memory for bot "+agentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	item, _, err := s.upsertStoreMemoryItem(ctx, storeID, memPath, content)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, item)
}

func (s *Server) plazaDeleteMemoryItem(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	memPath, err := normalizeMemoryItemPath(c.Query("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if storeID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	var mid string
	err = s.db.Pool.QueryRow(ctx,
		`SELECT memory_id FROM memories WHERE store_id = $1 AND path = $2`,
		storeID, memPath).Scan(&mid)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM memory_versions WHERE memory_id = $1`, mid)
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM memories WHERE memory_id = $1`, mid)
	c.JSON(http.StatusOK, gin.H{"deleted": true, "path": memPath})
}

func (s *Server) plazaListMemoryVersions(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	memPath, err := normalizeMemoryItemPath(c.Query("path"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if storeID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	var mid string
	err = s.db.Pool.QueryRow(ctx,
		`SELECT memory_id FROM memories WHERE store_id = $1 AND path = $2`,
		storeID, memPath).Scan(&mid)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	rows, err := s.db.Pool.Query(ctx,
		`SELECT version, content, created_at FROM memory_versions
		 WHERE memory_id = $1 ORDER BY version DESC`, mid)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	versions := []plazaMemoryVersion{}
	for rows.Next() {
		var v plazaMemoryVersion
		if err := rows.Scan(&v.Version, &v.Content, &v.CreatedAt); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		versions = append(versions, v)
	}
	c.JSON(http.StatusOK, gin.H{
		"store_id":  storeID,
		"memory_id": mid,
		"path":      memPath,
		"versions":  versions,
	})
}

func (s *Server) plazaRollbackMemoryItem(c *gin.Context) {
	userID := strings.TrimSpace(c.Param("userId"))
	agentID := strings.TrimSpace(c.Param("agentId"))
	var body struct {
		Path    string `json:"path"`
		Version int    `json:"version"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Version <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "valid path and version are required"})
		return
	}
	memPath, err := normalizeMemoryItemPath(body.Path)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx := c.Request.Context()
	storeID, err := s.findMemoryStore(ctx, userID, privateMemoryStoreName(agentID))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if storeID == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "memory not found"})
		return
	}
	var mid, targetContent string
	err = s.db.Pool.QueryRow(ctx,
		`SELECT m.memory_id, v.content
		 FROM memories m
		 JOIN memory_versions v ON v.memory_id = m.memory_id
		 WHERE m.store_id = $1 AND m.path = $2 AND v.version = $3`,
		storeID, memPath, body.Version).Scan(&mid, &targetContent)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "target memory version not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	item, prevVer, err := s.upsertStoreMemoryItem(ctx, storeID, memPath, targetContent)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"item":                item,
		"rolled_back_to":      body.Version,
		"previous_version":    prevVer,
		"new_head_version":    item.HeadVersion,
	})
}

// --- Public Bot Evolution Proposals & Version Rollback ---

type plazaEvolutionProposal struct {
	ProposalID      string    `json:"proposal_id"`
	AgentID         string    `json:"agent_id"`
	Kind            string    `json:"kind"`
	Title           string    `json:"title"`
	Rationale       string    `json:"rationale"`
	CurrentContent  string    `json:"current_content"`
	ProposedContent string    `json:"proposed_content"`
	TargetPath      string    `json:"target_path"`
	SubmitterID     string    `json:"submitter_id"`
	SubmitterName   string    `json:"submitter_name"`
	Status          string    `json:"status"`
	ReviewerID      string    `json:"reviewer_id"`
	ReviewReason    string    `json:"review_reason"`
	AppliedVersion  int       `json:"applied_version"`
	PreviousVersion int       `json:"previous_version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (s *Server) findAgentByID(ctx context.Context, agentID string) (agentRow, error) {
	row := s.db.Pool.QueryRow(ctx,
		agentSelect+` WHERE agent_id = $1 AND archived_at IS NULL ORDER BY updated_at DESC LIMIT 1`,
		agentID)
	return s.scanAgent(row)
}

func (s *Server) applyAgentSysPromptVersionTx(ctx context.Context, tx pgx.Tx, a agentRow, newSysPrompt string) (int, error) {
	newVer := a.HeadVersion + 1
	now := nowMillis()
	if _, err := tx.Exec(ctx,
		`UPDATE agents SET sys_prompt = $1, head_version = $2, updated_at = $3
		 WHERE owner_id = $4 AND agent_id = $5`,
		nullStr(newSysPrompt), newVer, now, a.OwnerID, a.AgentID); err != nil {
		return 0, err
	}
	var toolsAny, mcpAny, skillsAny, multiAny any
	if a.ToolsJSON != nil && *a.ToolsJSON != "" {
		_ = json.Unmarshal([]byte(*a.ToolsJSON), &toolsAny)
	}
	if a.McpServersJSON != nil && *a.McpServersJSON != "" {
		_ = json.Unmarshal([]byte(*a.McpServersJSON), &mcpAny)
	}
	if a.SkillsJSON != nil && *a.SkillsJSON != "" {
		_ = json.Unmarshal([]byte(*a.SkillsJSON), &skillsAny)
	}
	if a.MultiagentJSON != nil && *a.MultiagentJSON != "" {
		_ = json.Unmarshal([]byte(*a.MultiagentJSON), &multiAny)
	}
	defVault := parseStringSlice(deref(a.DefaultVaultIDsJSON))
	defMem := parseStringSlice(deref(a.DefaultMemoryStoreIDsJSON))
	snap := gin.H{
		"id":                    a.AgentID,
		"name":                  a.Name,
		"description":           deref(a.Description),
		"system":                newSysPrompt,
		"model":                 deref(a.Model),
		"maxIters":              a.MaxIters,
		"tools":                 toolsAny,
		"mcpServers":            mcpAny,
		"skills":                skillsAny,
		"multiagent":            multiAny,
		"scope":                 "user",
		"ownerId":               a.OwnerID,
		"workspacePath":         deref(a.WorkspacePath),
		"workspaceId":           nullStr(deref(a.WorkspaceID)),
		"defaultEnvironmentId":  nullStr(deref(a.DefaultEnvironmentID)),
		"defaultVaultIds":       defVault,
		"defaultMemoryStoreIds": defMem,
		"version":               newVer,
		"createdAt":             a.CreatedAt,
		"updatedAt":             now,
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO agent_versions (owner_id, agent_id, version, snapshot_json, created_at)
		 VALUES ($1, $2, $3, $4, $5)`,
		a.OwnerID, a.AgentID, newVer, mustJSON(snap), now); err != nil {
		return 0, err
	}
	return newVer, nil
}

func (s *Server) plazaListEvolutionProposals(c *gin.Context) {
	agentID := strings.TrimSpace(c.Param("agentId"))
	status := strings.TrimSpace(c.Query("status"))
	ctx := c.Request.Context()
	query := `SELECT proposal_id, agent_id, kind, title, rationale, current_content, proposed_content,
		target_path, submitter_id, submitter_name, status, reviewer_id, review_reason,
		applied_version, previous_version, created_at, updated_at
		FROM cp.plaza_bot_evolution_proposals WHERE agent_id = $1`
	args := []any{agentID}
	if status != "" {
		query += ` AND status = $2`
		args = append(args, status)
	}
	query += ` ORDER BY updated_at DESC, created_at DESC LIMIT 100`
	rows, err := s.db.Pool.Query(ctx, query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []plazaEvolutionProposal{}
	for rows.Next() {
		var p plazaEvolutionProposal
		if err := rows.Scan(
			&p.ProposalID, &p.AgentID, &p.Kind, &p.Title, &p.Rationale,
			&p.CurrentContent, &p.ProposedContent, &p.TargetPath,
			&p.SubmitterID, &p.SubmitterName, &p.Status, &p.ReviewerID, &p.ReviewReason,
			&p.AppliedVersion, &p.PreviousVersion, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items = append(items, p)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) plazaCreateEvolutionProposal(c *gin.Context) {
	agentID := strings.TrimSpace(c.Param("agentId"))
	var body struct {
		Kind            string `json:"kind"`
		Title           string `json:"title"`
		Rationale       string `json:"rationale"`
		ProposedContent string `json:"proposed_content"`
		TargetPath      string `json:"target_path"`
		SubmitterID     string `json:"submitter_id"`
		SubmitterName   string `json:"submitter_name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	kind := strings.TrimSpace(body.Kind)
	if kind != "system_prompt" && kind != "public_knowledge" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind must be system_prompt or public_knowledge"})
		return
	}
	title := strings.TrimSpace(body.Title)
	proposed := strings.TrimSpace(body.ProposedContent)
	submitterID := strings.TrimSpace(body.SubmitterID)
	if title == "" || proposed == "" || submitterID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "title, proposed_content and submitter_id are required"})
		return
	}
	if containsSensitiveSecret(proposed) || containsSensitiveSecret(title) || containsSensitiveSecret(body.Rationale) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "提案内容疑似包含明文密钥或敏感凭据，已拦截提交"})
		return
	}
	ctx := c.Request.Context()
	agent, err := s.findAgentByID(ctx, agentID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	proposalID := shortID("evo_")
	currentContent := ""
	targetPath := strings.TrimSpace(body.TargetPath)
	if kind == "system_prompt" {
		currentContent = deref(agent.SysPrompt)
		targetPath = "system_prompt"
	} else {
		if targetPath == "" {
			targetPath = "knowledge/" + proposalID + ".md"
		}
		targetPath, err = normalizeMemoryItemPath(targetPath)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		pubStoreID, _ := s.findMemoryStore(ctx, publicKnowledgeOwnerID, publicKnowledgeStoreName(agentID))
		if pubStoreID != "" {
			_ = s.db.Pool.QueryRow(ctx,
				`SELECT content FROM memories WHERE store_id = $1 AND path = $2`,
				pubStoreID, targetPath).Scan(&currentContent)
		}
	}

	var p plazaEvolutionProposal
	err = s.db.Pool.QueryRow(ctx,
		`INSERT INTO cp.plaza_bot_evolution_proposals
		 (proposal_id, agent_id, kind, title, rationale, current_content, proposed_content,
		  target_path, submitter_id, submitter_name, status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'pending')
		 RETURNING proposal_id, agent_id, kind, title, rationale, current_content, proposed_content,
		           target_path, submitter_id, submitter_name, status, reviewer_id, review_reason,
		           applied_version, previous_version, created_at, updated_at`,
		proposalID, agentID, kind, title, strings.TrimSpace(body.Rationale), currentContent, proposed,
		targetPath, submitterID, strings.TrimSpace(body.SubmitterName),
	).Scan(
		&p.ProposalID, &p.AgentID, &p.Kind, &p.Title, &p.Rationale,
		&p.CurrentContent, &p.ProposedContent, &p.TargetPath,
		&p.SubmitterID, &p.SubmitterName, &p.Status, &p.ReviewerID, &p.ReviewReason,
		&p.AppliedVersion, &p.PreviousVersion, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, p)
}

func (s *Server) plazaReviewEvolutionProposal(c *gin.Context) {
	proposalID := strings.TrimSpace(c.Param("id"))
	var body struct {
		Decision   string `json:"decision"`
		ReviewerID string `json:"reviewer_id"`
		Reason     string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	if decision != "approve" && decision != "reject" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "decision must be approve or reject"})
		return
	}
	reviewerID := strings.TrimSpace(body.ReviewerID)
	if reviewerID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reviewer_id is required"})
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if decision == "reject" && reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "驳回时必须填写审批原因"})
		return
	}

	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	var p plazaEvolutionProposal
	err = tx.QueryRow(ctx,
		`SELECT proposal_id, agent_id, kind, title, rationale, current_content, proposed_content,
		        target_path, submitter_id, submitter_name, status, reviewer_id, review_reason,
		        applied_version, previous_version, created_at, updated_at
		 FROM cp.plaza_bot_evolution_proposals
		 WHERE proposal_id = $1 FOR UPDATE`, proposalID).Scan(
		&p.ProposalID, &p.AgentID, &p.Kind, &p.Title, &p.Rationale,
		&p.CurrentContent, &p.ProposedContent, &p.TargetPath,
		&p.SubmitterID, &p.SubmitterName, &p.Status, &p.ReviewerID, &p.ReviewReason,
		&p.AppliedVersion, &p.PreviousVersion, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "proposal not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if p.Status != "pending" {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("proposal already reviewed with status %s", p.Status)})
		return
	}

	newStatus := "rejected"
	appliedVersion := 0
	previousVersion := 0

	if decision == "approve" {
		newStatus = "approved"
		if p.Kind == "system_prompt" {
			row := tx.QueryRow(ctx,
				agentSelect+` WHERE agent_id = $1 AND archived_at IS NULL ORDER BY updated_at DESC LIMIT 1 FOR UPDATE`,
				p.AgentID)
			agent, err := s.scanAgent(row)
			if err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
				return
			}
			previousVersion = agent.HeadVersion
			newVer, err := s.applyAgentSysPromptVersionTx(ctx, tx, agent, p.ProposedContent)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			appliedVersion = newVer
		} else if p.Kind == "public_knowledge" {
			// Ensure public knowledge store inside same transaction via advisory lock
			storeName := publicKnowledgeStoreName(p.AgentID)
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "store:"+publicKnowledgeOwnerID+"/"+storeName); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			var pubStoreID string
			err := tx.QueryRow(ctx,
				`SELECT store_id FROM memory_stores
				 WHERE owner_id = $1 AND name = $2 AND archived_at IS NULL
				 ORDER BY row_id ASC LIMIT 1`,
				publicKnowledgeOwnerID, storeName).Scan(&pubStoreID)
			if errors.Is(err, pgx.ErrNoRows) {
				pubStoreID = shortID("ms_")
				now := nowMillis()
				if _, err := tx.Exec(ctx,
					`INSERT INTO memory_stores (store_id, owner_id, name, description, created_at, updated_at)
					 VALUES ($1, $2, $3, $4, $5, $5)`,
					pubStoreID, publicKnowledgeOwnerID, storeName, "Approved public knowledge for bot "+p.AgentID, now); err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
			} else if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			memItem, prevVer, err := upsertStoreMemoryItemInTx(ctx, tx, pubStoreID, p.TargetPath, p.ProposedContent)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			previousVersion = prevVer
			appliedVersion = memItem.HeadVersion
		}
	}

	err = tx.QueryRow(ctx,
		`UPDATE cp.plaza_bot_evolution_proposals
		 SET status = $1, reviewer_id = $2, review_reason = $3,
		     applied_version = $4, previous_version = $5, updated_at = NOW()
		 WHERE proposal_id = $6
		 RETURNING status, reviewer_id, review_reason, applied_version, previous_version, updated_at`,
		newStatus, reviewerID, reason, appliedVersion, previousVersion, proposalID,
	).Scan(&p.Status, &p.ReviewerID, &p.ReviewReason, &p.AppliedVersion, &p.PreviousVersion, &p.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, p)
}

func (s *Server) plazaListEvolutionVersions(c *gin.Context) {
	agentID := strings.TrimSpace(c.Param("agentId"))
	ctx := c.Request.Context()
	agent, err := s.findAgentByID(ctx, agentID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	rows, err := s.db.Pool.Query(ctx,
		`SELECT version, snapshot_json, created_at FROM agent_versions
		 WHERE owner_id = $1 AND agent_id = $2 ORDER BY version DESC LIMIT 50`,
		agent.OwnerID, agent.AgentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	versions := []gin.H{}
	for rows.Next() {
		var ver int
		var snapRaw string
		var created int64
		if err := rows.Scan(&ver, &snapRaw, &created); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		var snap map[string]any
		_ = json.Unmarshal([]byte(snapRaw), &snap)
		sysPrompt, _ := snap["system"].(string)
		name, _ := snap["name"].(string)
		desc, _ := snap["description"].(string)
		versions = append(versions, gin.H{
			"version":       ver,
			"name":          name,
			"description":   desc,
			"system_prompt": sysPrompt,
			"created_at":    created,
			"is_head":       ver == agent.HeadVersion,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"agent_id":      agent.AgentID,
		"owner_id":      agent.OwnerID,
		"head_version":  agent.HeadVersion,
		"system_prompt": deref(agent.SysPrompt),
		"versions":      versions,
	})
}

func (s *Server) plazaRollbackEvolutionVersion(c *gin.Context) {
	agentID := strings.TrimSpace(c.Param("agentId"))
	var body struct {
		TargetVersion int    `json:"target_version"`
		ReviewerID    string `json:"reviewer_id"`
		Reason        string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.TargetVersion <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "target_version > 0 is required"})
		return
	}
	if strings.TrimSpace(body.ReviewerID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "reviewer_id is required"})
		return
	}
	ctx := c.Request.Context()
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer tx.Rollback(ctx)

	row := tx.QueryRow(ctx,
		agentSelect+` WHERE agent_id = $1 AND archived_at IS NULL ORDER BY updated_at DESC LIMIT 1 FOR UPDATE`,
		agentID)
	agent, err := s.scanAgent(row)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found"})
		return
	}
	var snapRaw string
	err = tx.QueryRow(ctx,
		`SELECT snapshot_json FROM agent_versions
		 WHERE owner_id = $1 AND agent_id = $2 AND version = $3`,
		agent.OwnerID, agent.AgentID, body.TargetVersion).Scan(&snapRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"error": "target agent version not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(snapRaw), &snap); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "corrupt version snapshot"})
		return
	}
	restoredPrompt, _ := snap["system"].(string)
	prevVer := agent.HeadVersion
	newVer, err := s.applyAgentSysPromptVersionTx(ctx, tx, agent, restoredPrompt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	_, _ = tx.Exec(ctx,
		`UPDATE cp.plaza_bot_evolution_proposals
		 SET status = 'rolled_back',
		     review_reason = CASE WHEN $1 <> '' THEN $1 ELSE review_reason END,
		     updated_at = NOW()
		 WHERE agent_id = $2 AND kind = 'system_prompt' AND status = 'approved' AND applied_version = $3`,
		strings.TrimSpace(body.Reason), agentID, prevVer)

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"agent_id":         agent.AgentID,
		"rolled_back_to":   body.TargetVersion,
		"previous_version": prevVer,
		"head_version":     newVer,
		"system_prompt":    restoredPrompt,
	})
}
