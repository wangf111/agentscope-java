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
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

// Incremental tables for Grok-like group collab process (collapsed by default).
// Does not alter existing plaza_* tables.
var plazaProcessMigrationSQL = `
CREATE TABLE IF NOT EXISTS cp.plaza_group_round_plans (
    group_id TEXT NOT NULL REFERENCES cp.plaza_groups(id) ON DELETE CASCADE,
    round_id TEXT NOT NULL,
    mode TEXT NOT NULL DEFAULT 'legacy',
    user_text TEXT NOT NULL DEFAULT '',
    assignments_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    summary_enqueued BOOLEAN NOT NULL DEFAULT FALSE,
    summary_done BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (group_id, round_id)
);
CREATE TABLE IF NOT EXISTS cp.plaza_group_round_process (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES cp.plaza_groups(id) ON DELETE CASCADE,
    round_id TEXT NOT NULL,
    bot_id TEXT NOT NULL,
    bot_name TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'executor',
    task_text TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending',
    content TEXT NOT NULL DEFAULT '',
    started_at TIMESTAMPTZ,
    ended_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (group_id, round_id, bot_id, role)
);
CREATE INDEX IF NOT EXISTS idx_plaza_group_round_process_round
    ON cp.plaza_group_round_process (group_id, round_id, created_at);

-- Incremental: queue execution token + one conclusion per round (non-destructive)
ALTER TABLE cp.plaza_dispatch_queue ADD COLUMN IF NOT EXISTS execution_token TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_plaza_one_conclusion_per_round
    ON cp.plaza_group_messages (group_id, round_id)
    WHERE sender_type = 'system' AND sender_id IN ('conclusion', 'summary');
`

type plazaRoundPlan struct {
	GroupID          string          `json:"group_id"`
	RoundID          string          `json:"round_id"`
	Mode             string          `json:"mode"`
	UserText         string          `json:"user_text"`
	Assignments      json.RawMessage `json:"assignments"`
	SummaryEnqueued  bool            `json:"summary_enqueued"`
	SummaryDone      bool            `json:"summary_done"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

type plazaRoundProcessItem struct {
	ID        string     `json:"id"`
	GroupID   string     `json:"group_id"`
	RoundID   string     `json:"round_id"`
	BotID     string     `json:"bot_id"`
	BotName   string     `json:"bot_name"`
	Role      string     `json:"role"`
	TaskText  string     `json:"task_text"`
	Status    string     `json:"status"`
	Content   string     `json:"content"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (s *Server) plazaUpsertRoundPlan(c *gin.Context) {
	groupID := c.Param("id")
	roundID := c.Param("roundId")
	var body struct {
		Mode            string          `json:"mode"`
		UserText        string          `json:"user_text"`
		Assignments     json.RawMessage `json:"assignments"`
		SummaryEnqueued *bool           `json:"summary_enqueued"`
		SummaryDone     *bool           `json:"summary_done"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if strings.TrimSpace(roundID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "round_id required"})
		return
	}
	mode := body.Mode
	if mode == "" {
		mode = "legacy"
	}
	assignments := body.Assignments
	if len(assignments) == 0 {
		assignments = json.RawMessage("[]")
	}
	enqueued := false
	done := false
	if body.SummaryEnqueued != nil {
		enqueued = *body.SummaryEnqueued
	}
	if body.SummaryDone != nil {
		done = *body.SummaryDone
	}
	ctx := c.Request.Context()
	_, err := s.db.Pool.Exec(ctx, `
		INSERT INTO cp.plaza_group_round_plans
		    (group_id, round_id, mode, user_text, assignments_json, summary_enqueued, summary_done, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, NOW(), NOW())
		ON CONFLICT (group_id, round_id) DO UPDATE SET
		    mode = EXCLUDED.mode,
		    user_text = EXCLUDED.user_text,
		    assignments_json = EXCLUDED.assignments_json,
		    summary_enqueued = cp.plaza_group_round_plans.summary_enqueued OR EXCLUDED.summary_enqueued,
		    summary_done = cp.plaza_group_round_plans.summary_done OR EXCLUDED.summary_done,
		    updated_at = NOW()
	`, groupID, roundID, mode, body.UserText, string(assignments), enqueued, done)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	plan, err := s.loadRoundPlan(ctx, groupID, roundID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"plan": plan})
}

func (s *Server) plazaGetRoundPlan(c *gin.Context) {
	groupID := c.Param("id")
	roundID := c.Param("roundId")
	plan, err := s.loadRoundPlan(c.Request.Context(), groupID, roundID)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusOK, gin.H{"plan": nil})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"plan": plan})
}

func (s *Server) loadRoundPlan(ctx context.Context, groupID, roundID string) (*plazaRoundPlan, error) {
	var p plazaRoundPlan
	var assignments []byte
	err := s.db.Pool.QueryRow(ctx, `
		SELECT group_id, round_id, mode, user_text, assignments_json, summary_enqueued, summary_done, created_at, updated_at
		FROM cp.plaza_group_round_plans WHERE group_id = $1 AND round_id = $2
	`, groupID, roundID).Scan(
		&p.GroupID, &p.RoundID, &p.Mode, &p.UserText, &assignments, &p.SummaryEnqueued, &p.SummaryDone, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	p.Assignments = assignments
	return &p, nil
}

func (s *Server) plazaUpsertRoundProcess(c *gin.Context) {
	groupID := c.Param("id")
	roundID := c.Param("roundId")
	var body struct {
		ID       string `json:"id"`
		BotID    string `json:"bot_id"`
		BotName  string `json:"bot_name"`
		Role     string `json:"role"`
		TaskText string `json:"task_text"`
		Status   string `json:"status"`
		Content  string `json:"content"`
		MarkStart bool  `json:"mark_start"`
		MarkEnd   bool  `json:"mark_end"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	botID := strings.TrimSpace(body.BotID)
	if botID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bot_id required"})
		return
	}
	role := body.Role
	if role == "" {
		role = "executor"
	}
	status := body.Status
	if status == "" {
		status = "pending"
	}
	id := body.ID
	if id == "" {
		id = plazaNewID()
	}
	ctx := c.Request.Context()

	// Upsert row; optionally stamp started_at / ended_at
	_, err := s.db.Pool.Exec(ctx, `
		INSERT INTO cp.plaza_group_round_process
		    (id, group_id, round_id, bot_id, bot_name, role, task_text, status, content, started_at, ended_at, created_at, updated_at)
		VALUES (
		    $1, $2, $3, $4, $5, $6, $7, $8, $9,
		    CASE WHEN $10 THEN NOW() ELSE NULL END,
		    CASE WHEN $11 THEN NOW() ELSE NULL END,
		    NOW(), NOW()
		)
		ON CONFLICT (group_id, round_id, bot_id, role) DO UPDATE SET
		    bot_name = COALESCE(NULLIF(EXCLUDED.bot_name, ''), cp.plaza_group_round_process.bot_name),
		    task_text = CASE WHEN EXCLUDED.task_text <> '' THEN EXCLUDED.task_text ELSE cp.plaza_group_round_process.task_text END,
		    status = CASE
		        WHEN cp.plaza_group_round_process.status IN ('done', 'failed')
		             AND EXCLUDED.status = 'running'
		        THEN cp.plaza_group_round_process.status
		        ELSE EXCLUDED.status
		    END,
		    content = CASE WHEN EXCLUDED.content <> '' THEN EXCLUDED.content ELSE cp.plaza_group_round_process.content END,
		    started_at = CASE
		        WHEN $10 AND cp.plaza_group_round_process.started_at IS NULL THEN NOW()
		        WHEN $10 THEN cp.plaza_group_round_process.started_at
		        ELSE cp.plaza_group_round_process.started_at
		    END,
		    ended_at = CASE WHEN $11 THEN NOW() ELSE cp.plaza_group_round_process.ended_at END,
		    updated_at = NOW()
	`, id, groupID, roundID, botID, body.BotName, role, body.TaskText, status, body.Content, body.MarkStart, body.MarkEnd)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	item, err := s.loadRoundProcessItem(ctx, groupID, roundID, botID, role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"item": item})
}

func (s *Server) plazaListRoundProcess(c *gin.Context) {
	groupID := c.Param("id")
	roundID := c.Param("roundId")
	ctx := c.Request.Context()
	rows, err := s.db.Pool.Query(ctx, `
		SELECT id, group_id, round_id, bot_id, bot_name, role, task_text, status, content, started_at, ended_at, created_at, updated_at
		FROM cp.plaza_group_round_process
		WHERE group_id = $1 AND round_id = $2
		ORDER BY created_at ASC, bot_id ASC
	`, groupID, roundID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []plazaRoundProcessItem{}
	for rows.Next() {
		var it plazaRoundProcessItem
		if err := rows.Scan(
			&it.ID, &it.GroupID, &it.RoundID, &it.BotID, &it.BotName, &it.Role, &it.TaskText, &it.Status, &it.Content,
			&it.StartedAt, &it.EndedAt, &it.CreatedAt, &it.UpdatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		items = append(items, it)
	}
	plan, _ := s.loadRoundPlan(ctx, groupID, roundID)
	c.JSON(http.StatusOK, gin.H{"items": items, "plan": plan})
}

func (s *Server) loadRoundProcessItem(ctx context.Context, groupID, roundID, botID, role string) (*plazaRoundProcessItem, error) {
	var it plazaRoundProcessItem
	err := s.db.Pool.QueryRow(ctx, `
		SELECT id, group_id, round_id, bot_id, bot_name, role, task_text, status, content, started_at, ended_at, created_at, updated_at
		FROM cp.plaza_group_round_process
		WHERE group_id = $1 AND round_id = $2 AND bot_id = $3 AND role = $4
	`, groupID, roundID, botID, role).Scan(
		&it.ID, &it.GroupID, &it.RoundID, &it.BotID, &it.BotName, &it.Role, &it.TaskText, &it.Status, &it.Content,
		&it.StartedAt, &it.EndedAt, &it.CreatedAt, &it.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &it, nil
}


func (s *Server) plazaClaimRoundConclusion(c *gin.Context) {
	groupID := c.Param("id")
	roundID := c.Param("roundId")
	if strings.TrimSpace(groupID) == "" || strings.TrimSpace(roundID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "group_id and round_id required"})
		return
	}
	ctx := c.Request.Context()
	tag, err := s.db.Pool.Exec(ctx, `
		UPDATE cp.plaza_group_round_plans
		SET summary_enqueued = TRUE, updated_at = NOW()
		WHERE group_id = $1 AND round_id = $2 AND summary_enqueued = FALSE AND summary_done = FALSE
	`, groupID, roundID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	claimed := tag.RowsAffected() > 0
	plan, _ := s.loadRoundPlan(ctx, groupID, roundID)
	c.JSON(http.StatusOK, gin.H{"claimed": claimed, "plan": plan})
}
