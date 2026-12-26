// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func seedTestAgentForMemory(t *testing.T, s *Server, ownerID, agentID, name, sysPrompt string) {
	t.Helper()
	ctx := context.Background()
	now := nowMillis()
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM agent_versions WHERE owner_id = $1 AND agent_id = $2`, ownerID, agentID)
	_, _ = s.db.Pool.Exec(ctx, `DELETE FROM cp.plaza_bot_evolution_proposals WHERE agent_id = $1`, agentID)
	_, err := s.db.Pool.Exec(ctx,
		`INSERT INTO agents (owner_id, agent_id, name, description, sys_prompt, model, max_iters,
		  tools_json, mcp_servers_json, skills_json, multiagent_json, head_version, created_at, updated_at)
		 VALUES ($1, $2, $3, '测试公共 Bot', $4, 'deepseek-v4-flash', 20, '[]', '[]', '[]', '{}', 1, $5, $5)
		 ON CONFLICT (owner_id, agent_id) DO UPDATE SET sys_prompt = EXCLUDED.sys_prompt, head_version = 1`,
		ownerID, agentID, name, sysPrompt, now)
	if err != nil {
		t.Fatalf("seed agent failed: %v", err)
	}
	snap := map[string]any{
		"id":          agentID,
		"name":        name,
		"description": "测试公共 Bot",
		"system":      sysPrompt,
		"model":       "deepseek-v4-flash",
		"version":     1,
		"createdAt":   now,
		"updatedAt":   now,
	}
	_, err = s.db.Pool.Exec(ctx,
		`INSERT INTO agent_versions (owner_id, agent_id, version, snapshot_json, created_at)
		 VALUES ($1, $2, 1, $3, $4)
		 ON CONFLICT (owner_id, agent_id, version) DO UPDATE SET snapshot_json = EXCLUDED.snapshot_json`,
		ownerID, agentID, mustJSON(snap), now)
	if err != nil {
		t.Fatalf("seed agent_versions failed: %v", err)
	}
}

func TestPlazaMemoryStrictUserIsolationAndToggle(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken

	// Employee A writes a private memory for bot-1
	w := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/memory/emp-a/bot-1/items", map[string]any{
		"path":    "style.md",
		"content": "汇报时优先给三点核心结论。",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("emp-a put memory failed: %d %s", w.Code, w.Body.String())
	}

	// Employee B reads bot-1 memory -> must NOT see emp-a's memory
	wB := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/memory/emp-b/bot-1", nil)
	if wB.Code != http.StatusOK {
		t.Fatalf("emp-b get memory failed: %d %s", wB.Code, wB.Body.String())
	}
	var respB struct {
		Enabled bool              `json:"enabled"`
		Items   []plazaMemoryItem `json:"items"`
	}
	_ = json.Unmarshal(wB.Body.Bytes(), &respB)
	if !respB.Enabled || len(respB.Items) != 0 {
		t.Fatalf("expected emp-b isolated empty items & enabled=true, got %+v", respB)
	}

	// Toggle emp-a memory off, verify preferences_json preserves compatibility and enabled becomes false
	wTog := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/memory/emp-a/bot-1/toggle", map[string]any{
		"enabled": false,
	})
	if wTog.Code != http.StatusOK {
		t.Fatalf("toggle failed: %d %s", wTog.Code, wTog.Body.String())
	}
	wA := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/memory/emp-a/bot-1", nil)
	var respA struct {
		Enabled bool              `json:"enabled"`
		Items   []plazaMemoryItem `json:"items"`
	}
	_ = json.Unmarshal(wA.Body.Bytes(), &respA)
	if respA.Enabled || len(respA.Items) != 1 {
		t.Fatalf("expected emp-a enabled=false & 1 item, got %+v", respA)
	}
}

func TestPlazaMemoryVersionHistoryRollbackAndDelete(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken

	// Write v1 and v2
	w1 := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/memory/emp-a/bot-2/items", map[string]any{
		"path":    "prefs.md",
		"content": "偏好版本一：中文简洁回复",
	})
	if w1.Code != http.StatusOK {
		t.Fatalf("v1 write failed: %d %s", w1.Code, w1.Body.String())
	}
	w2 := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/memory/emp-a/bot-2/items", map[string]any{
		"path":    "prefs.md",
		"content": "偏好版本二：英文详细回复",
	})
	if w2.Code != http.StatusOK {
		t.Fatalf("v2 write failed: %d %s", w2.Code, w2.Body.String())
	}

	// List versions -> v2, v1
	wVer := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/memory/emp-a/bot-2/versions?path=prefs.md", nil)
	if wVer.Code != http.StatusOK {
		t.Fatalf("list versions failed: %d %s", wVer.Code, wVer.Body.String())
	}
	var verResp struct {
		Versions []plazaMemoryVersion `json:"versions"`
	}
	_ = json.Unmarshal(wVer.Body.Bytes(), &verResp)
	if len(verResp.Versions) != 2 || verResp.Versions[0].Version != 2 || verResp.Versions[1].Version != 1 {
		t.Fatalf("unexpected versions: %+v", verResp.Versions)
	}

	// Rollback to v1 -> creates v3 with v1 content
	wRb := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/memory/emp-a/bot-2/rollback", map[string]any{
		"path":    "prefs.md",
		"version": 1,
	})
	if wRb.Code != http.StatusOK {
		t.Fatalf("rollback failed: %d %s", wRb.Code, wRb.Body.String())
	}
	var rbResp struct {
		Item           plazaMemoryItem `json:"item"`
		NewHeadVersion int             `json:"new_head_version"`
	}
	_ = json.Unmarshal(wRb.Body.Bytes(), &rbResp)
	if rbResp.NewHeadVersion != 3 || rbResp.Item.Content != "偏好版本一：中文简洁回复" {
		t.Fatalf("unexpected rollback result: %+v", rbResp)
	}

	// Delete single item
	wDel := plazaReq(t, r, tok, http.MethodDelete, "/api/internal/plaza/memory/emp-a/bot-2/items?path=prefs.md", nil)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete failed: %d %s", wDel.Code, wDel.Body.String())
	}
	wAfter := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/memory/emp-a/bot-2", nil)
	var afterResp struct {
		Items []plazaMemoryItem `json:"items"`
	}
	_ = json.Unmarshal(wAfter.Body.Bytes(), &afterResp)
	if len(afterResp.Items) != 0 {
		t.Fatalf("expected 0 items after delete, got %d", len(afterResp.Items))
	}
}

func TestPlazaMemoryAndEvolutionRejectSecrets(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	seedTestAgentForMemory(t, s, "admin", "bot-sec", "安全测试Bot", "原始提示词")

	wMem := plazaReq(t, r, tok, http.MethodPut, "/api/internal/plaza/memory/emp-a/bot-sec/items", map[string]any{
		"path":    "bad.md",
		"content": "请记住我的密钥 sk-1234567890abcdefghijklmn",
	})
	if wMem.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for secret in memory, got %d: %s", wMem.Code, wMem.Body.String())
	}

	wEvo := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/bot-sec/proposals", map[string]any{
		"kind":             "system_prompt",
		"title":            "带密钥提案",
		"proposed_content": "使用 api_key=supersecretvalue12345 调用接口",
		"submitter_id":     "emp-a",
	})
	if wEvo.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for secret in proposal, got %d: %s", wEvo.Code, wEvo.Body.String())
	}
}

func TestPlazaEvolutionSystemPromptApproveAndRollback(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	seedTestAgentForMemory(t, s, "admin", "bot-evo", "研发助手", "v1 原始系统提示词")

	// Submit proposal -> MUST NOT auto-apply
	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/bot-evo/proposals", map[string]any{
		"kind":             "system_prompt",
		"title":            "补充代码评审清单",
		"rationale":        "团队希望每次评审都检查边界条件与并发锁",
		"proposed_content": "v2 进化后系统提示词：每次评审检查边界条件与并发锁。",
		"submitter_id":     "emp-a",
		"submitter_name":   "张研发",
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create proposal failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var prop plazaEvolutionProposal
	_ = json.Unmarshal(wCreate.Body.Bytes(), &prop)
	if prop.Status != "pending" || prop.CurrentContent != "v1 原始系统提示词" {
		t.Fatalf("unexpected proposal: %+v", prop)
	}

	// Verify agent is still v1 before approval
	wVerBefore := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/evolution/bot-evo/versions", nil)
	var verBefore struct {
		HeadVersion  int    `json:"head_version"`
		SystemPrompt string `json:"system_prompt"`
	}
	_ = json.Unmarshal(wVerBefore.Body.Bytes(), &verBefore)
	if verBefore.HeadVersion != 1 || verBefore.SystemPrompt != "v1 原始系统提示词" {
		t.Fatalf("proposal should not auto-apply, got %+v", verBefore)
	}

	// Admin approves -> creates v2 in agent_versions
	wApprove := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/proposals/"+prop.ProposalID+"/review", map[string]any{
		"decision":    "approve",
		"reviewer_id": "admin",
		"reason":      "符合团队评审规范",
	})
	if wApprove.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", wApprove.Code, wApprove.Body.String())
	}
	var approved plazaEvolutionProposal
	_ = json.Unmarshal(wApprove.Body.Bytes(), &approved)
	if approved.Status != "approved" || approved.AppliedVersion != 2 || approved.PreviousVersion != 1 {
		t.Fatalf("unexpected approved proposal: %+v", approved)
	}

	// Duplicate review must return 409 Conflict
	wDup := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/proposals/"+prop.ProposalID+"/review", map[string]any{
		"decision":    "reject",
		"reviewer_id": "admin",
		"reason":      "重复操作",
	})
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate review, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// Rollback to v1 -> creates v3 with v1 prompt while preserving v1 and v2
	wRb := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/bot-evo/rollback", map[string]any{
		"target_version": 1,
		"reviewer_id":    "admin",
		"reason":         "灰度观察后回退至 v1",
	})
	if wRb.Code != http.StatusOK {
		t.Fatalf("agent rollback failed: %d %s", wRb.Code, wRb.Body.String())
	}
	var rb struct {
		HeadVersion  int    `json:"head_version"`
		SystemPrompt string `json:"system_prompt"`
	}
	_ = json.Unmarshal(wRb.Body.Bytes(), &rb)
	if rb.HeadVersion != 3 || rb.SystemPrompt != "v1 原始系统提示词" {
		t.Fatalf("unexpected rollback result: %+v", rb)
	}

	wVerAfter := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/evolution/bot-evo/versions", nil)
	var verAfter struct {
		Versions []map[string]any `json:"versions"`
	}
	_ = json.Unmarshal(wVerAfter.Body.Bytes(), &verAfter)
	if len(verAfter.Versions) != 3 {
		t.Fatalf("expected 3 preserved agent_versions, got %d", len(verAfter.Versions))
	}
}

func TestPlazaEvolutionPublicKnowledgeAndRejectValidation(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	seedTestAgentForMemory(t, s, "admin", "bot-pub", "知识库Bot", "公共知识助手")

	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/bot-pub/proposals", map[string]any{
		"kind":             "public_knowledge",
		"title":            "补充发布窗口规范",
		"rationale":        "避免周五大版本发布",
		"target_path":      "release-window.md",
		"proposed_content": "生产环境发布窗口为每周二、周四 10:00-16:00。",
		"submitter_id":     "emp-a",
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create public knowledge proposal failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var p1 plazaEvolutionProposal
	_ = json.Unmarshal(wCreate.Body.Bytes(), &p1)

	// Reject without reason must return 400
	wBadRej := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/proposals/"+p1.ProposalID+"/review", map[string]any{
		"decision":    "reject",
		"reviewer_id": "admin",
		"reason":      "",
	})
	if wBadRej.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when reject reason missing, got %d", wBadRej.Code)
	}

	// Approve -> writes into public knowledge memory_store visible to emp-b
	wApp := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/evolution/proposals/"+p1.ProposalID+"/review", map[string]any{
		"decision":    "approve",
		"reviewer_id": "admin",
		"reason":      "纳入公共知识",
	})
	if wApp.Code != http.StatusOK {
		t.Fatalf("approve public knowledge failed: %d %s", wApp.Code, wApp.Body.String())
	}

	wGet := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/memory/emp-b/bot-pub", nil)
	var memResp struct {
		PublicItems []plazaMemoryItem `json:"public_items"`
	}
	_ = json.Unmarshal(wGet.Body.Bytes(), &memResp)
	if len(memResp.PublicItems) != 1 || memResp.PublicItems[0].Path != "release-window.md" {
		t.Fatalf("expected approved public knowledge visible to emp-b, got %+v", memResp.PublicItems)
	}
}

func TestPlazaMemoryAndEvolutionInternalAuthRequired(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)

	w1 := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/memory/emp-a/bot-1", nil)
	if w1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token on memory, got %d", w1.Code)
	}
	w2 := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/evolution/bot-1/proposals", nil)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token on evolution, got %d", w2.Code)
	}
}
