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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func plazaReqWithRealActor(t *testing.T, r http.Handler, internalTok, realActor, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if internalTok != "" {
		req.Header.Set("X-Builder-Internal-Token", internalTok)
	}
	if realActor != "" {
		req.Header.Set("X-Builder-Real-Actor", realActor)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestValidateTemplateNoSecrets(t *testing.T) {
	safe := map[string]any{
		"name":               "代码审查助手",
		"systemPrompt":       "请以结构化方式输出代码评审建议。",
		"communicationRules": "先给结论，再给细节。",
		"recommendedModelParams": map[string]any{
			"temperature": 0.3,
			"maxTokens":   4096,
		},
		"recommendedConnectorIds": []any{"conn_gitlab_readonly"},
	}
	if err := ValidateTemplateNoSecrets(safe, ""); err != nil {
		t.Fatalf("expected safe template to pass, got %v", err)
	}

	badCases := []struct {
		name string
		data map[string]any
	}{
		{"apiKey field", map[string]any{"name": "t", "recommendedModelParams": map[string]any{"apiKey": "abc123456"}}},
		{"api_key field", map[string]any{"name": "t", "api_key": "123456"}},
		{"secret field", map[string]any{"name": "t", "clientSecret": "mysecret"}},
		{"password field", map[string]any{"name": "t", "password": "pw123456"}},
		{"token field", map[string]any{"name": "t", "accessToken": "tok123456"}},
		{"authorization field", map[string]any{"name": "t", "authorization": "Basic abc"}},
		{"inline sk- key", map[string]any{"name": "t", "systemPrompt": "Use key sk-1234567890abcdef for calls"}},
		{"inline Bearer", map[string]any{"name": "t", "communicationRules": "Header: Bearer eyJhbGciOiJIUzI1NiJ9.payload"}},
		{"inline password assign", map[string]any{"name": "t", "systemPrompt": "password=SuperSecret99"}},
		{"private key PEM", map[string]any{"name": "t", "systemPrompt": "-----BEGIN RSA PRIVATE KEY-----\nMIIE..."}},
	}
	for _, tc := range badCases {
		if err := ValidateTemplateNoSecrets(tc.data, ""); err == nil {
			t.Fatalf("case %q: expected secret rejection error, got nil", tc.name)
		}
	}
}

func TestBotTemplatesCRUDRBACSecretRejectionAndAudit(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "tpl-admin-" + suffix
	uBotAdminA := "tpl-ba-a-" + suffix
	uBotAdminB := "tpl-ba-b-" + suffix
	uMemberA := "tpl-mem-a-" + suffix
	uViewerA := "tpl-view-a-" + suffix
	deptA := "生物信息部-" + suffix
	deptB := "平台工程部-" + suffix

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role)
		 VALUES ($1,'admin'),($2,'bot_admin'),($3,'bot_admin'),($4,'member'),($5,'viewer')
		 ON CONFLICT DO NOTHING`,
		uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_profiles (user_id, provider, external_sub, employee_no, display_name, department)
		 VALUES ($1,'test',$1,'E001','超管',$6),
		        ($2,'test',$2,'E002','部门A管理',$6),
		        ($3,'test',$3,'E003','部门B管理',$7),
		        ($4,'test',$4,'E004','成员A',$6),
		        ($5,'test',$5,'E005','只读A',$6)
		 ON CONFLICT (user_id) DO UPDATE SET department = EXCLUDED.department`,
		uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA, deptA, deptB,
	); err != nil {
		t.Fatalf("seed profiles: %v", err)
	}

	var createdIDs []string
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range createdIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.bot_templates WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE actor_user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_profiles WHERE user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
	})

	// 1. Unauthenticated -> 401
	w := plazaReqWithRealActor(t, r, tok, "", http.MethodGet, "/api/internal/plaza/bot-templates", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without actor, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Secret rejection -> 400 + denied audit
	w = plazaReqWithRealActor(t, r, tok, uAdmin, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name":         "泄露模板",
		"scopeType":    "public",
		"systemPrompt": "请用 sk-1234567890abcdef 调用接口",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for secret in template, got %d: %s", w.Code, w.Body.String())
	}

	// 3. Admin creates public template (via X-Builder-Real-Actor header)
	w = plazaReqWithRealActor(t, r, tok, uAdmin, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name":                    "全企业研发助手模板",
		"summary":                 "标准化代码与文档协作",
		"scopeType":               "public",
		"systemPrompt":            "你是资深研发协作助手。",
		"communicationRules":      "先结论后细节",
		"suggestedRoutines":       []any{"每日 09:30 汇总 PR 进展"},
		"recommendedModelId":      "qwen3-max",
		"recommendedModelParams":  map[string]any{"temperature": 0.4, "maxTokens": 4096},
		"recommendedConnectorIds": []string{"conn_docs"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create public template expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var pubTpl BotTemplateDTO
	_ = json.Unmarshal(w.Body.Bytes(), &pubTpl)
	createdIDs = append(createdIDs, pubTpl.ID)

	// 4. bot_admin A cannot create public or deptB, CAN create deptA
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "越权公共", "scopeType": "public",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("bot_admin creating public expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "越权跨部门", "scopeType": "department", "department": deptB,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("bot_admin creating deptB expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "生信部门模板", "scopeType": "department", "systemPrompt": "专注生信分析",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("bot_admin A create deptA expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var deptATpl BotTemplateDTO
	_ = json.Unmarshal(w.Body.Bytes(), &deptATpl)
	createdIDs = append(createdIDs, deptATpl.ID)
	if deptATpl.Department != deptA {
		t.Fatalf("expected deptA %q, got %q", deptA, deptATpl.Department)
	}

	// 5. member A creates personal template, denied on department, sees public + deptA + own personal
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "越权部门", "scopeType": "department", "department": deptA,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member creating dept expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "我的个人模板", "scopeType": "personal", "systemPrompt": "个人效率助手",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("member create personal expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var memTpl BotTemplateDTO
	_ = json.Unmarshal(w.Body.Bytes(), &memTpl)
	createdIDs = append(createdIDs, memTpl.ID)

	// 6. viewer A cannot create even personal template -> 403, CAN list public + deptA active
	w = plazaReqWithRealActor(t, r, tok, uViewerA, http.MethodPost, "/api/internal/plaza/bot-templates", map[string]any{
		"name": "viewer模板", "scopeType": "personal",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer create expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uViewerA, http.MethodGet, "/api/internal/plaza/bot-templates", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("viewer list expected 200, got %d", w.Code)
	}
	var listResp struct {
		Items []BotTemplateDTO `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	seenPub, seenDeptA, seenMem := false, false, false
	for _, it := range listResp.Items {
		if it.ID == pubTpl.ID {
			seenPub = true
		}
		if it.ID == deptATpl.ID {
			seenDeptA = true
		}
		if it.ID == memTpl.ID {
			seenMem = true
		}
	}
	if !seenPub || !seenDeptA || seenMem {
		t.Fatalf("viewer visibility mismatch: pub=%v deptA=%v mem=%v", seenPub, seenDeptA, seenMem)
	}

	// 7. Disable deptA template -> viewer no longer sees it; delete personal template
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPatch, "/api/internal/plaza/bot-templates/"+deptATpl.ID+"/status", map[string]any{
		"status": "disabled",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch status expected 200, got %d: %s", w.Code, w.Body.String())
	}
	w = plazaReqWithRealActor(t, r, tok, uViewerA, http.MethodGet, "/api/internal/plaza/bot-templates/"+deptATpl.ID, nil)
	if w.Code != http.StatusForbidden {
		t.Fatalf("disabled dept template should be hidden from viewer (403), got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodDelete, "/api/internal/plaza/bot-templates/"+memTpl.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member delete own personal template expected 200, got %d", w.Code)
	}

	// 8. Verify real actor recorded in cp.admin_audit_logs
	var auditCnt int
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cp.admin_audit_logs WHERE actor_user_id = $1 AND action = 'bot_template.create' AND status = 'success'`,
		uAdmin,
	).Scan(&auditCnt); err != nil || auditCnt < 1 {
		t.Fatalf("expected audit log for admin bot_template.create, got %d err=%v", auditCnt, err)
	}
}

func TestSharedKBDocsBindingsRBACAndAudit(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	ctx := context.Background()

	suffix := plazaNewID()[:8]
	uAdmin := "kb-admin-" + suffix
	uBotAdminA := "kb-ba-a-" + suffix
	uBotAdminB := "kb-ba-b-" + suffix
	uMemberA := "kb-mem-a-" + suffix
	uViewerA := "kb-view-a-" + suffix
	deptA := "测序平台-" + suffix
	deptB := "财务部-" + suffix
	agentID := "kb-agent-" + suffix

	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_roles (user_id, role)
		 VALUES ($1,'admin'),($2,'bot_admin'),($3,'bot_admin'),($4,'member'),($5,'viewer')
		 ON CONFLICT DO NOTHING`,
		uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA,
	); err != nil {
		t.Fatalf("seed roles: %v", err)
	}
	if _, err := s.db.Pool.Exec(ctx,
		`INSERT INTO cp.enterprise_user_profiles (user_id, provider, external_sub, employee_no, display_name, department)
		 VALUES ($1,'test',$1,'K001','超管',$6),
		        ($2,'test',$2,'K002','A管',$6),
		        ($3,'test',$3,'K003','B管',$7),
		        ($4,'test',$4,'K004','成员A',$6),
		        ($5,'test',$5,'K005','只读A',$6)
		 ON CONFLICT (user_id) DO UPDATE SET department = EXCLUDED.department`,
		uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA, deptA, deptB,
	); err != nil {
		t.Fatalf("seed profiles: %v", err)
	}

	var kbIDs []string
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.bot_knowledge_bindings WHERE agent_id = $1`, agentID)
		for _, id := range kbIDs {
			_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.shared_knowledge_bases WHERE id = $1`, id)
		}
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.admin_audit_logs WHERE actor_user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_roles WHERE user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
		_, _ = s.db.Pool.Exec(bg, `DELETE FROM cp.enterprise_user_profiles WHERE user_id IN ($1,$2,$3,$4,$5)`,
			uAdmin, uBotAdminA, uBotAdminB, uMemberA, uViewerA)
	})

	// 1. Admin creates public KB; bot_admin A creates deptA KB; bot_admin B creates deptB KB
	w := plazaReqWithRealActor(t, r, tok, uAdmin, http.MethodPost, "/api/internal/plaza/shared-kb", map[string]any{
		"name": "全企业制度库", "description": "企业通用规范", "scopeType": "public",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("admin create public KB expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var pubKB SharedKnowledgeBaseDTO
	_ = json.Unmarshal(w.Body.Bytes(), &pubKB)
	kbIDs = append(kbIDs, pubKB.ID)

	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/shared-kb", map[string]any{
		"name": "测序SOP库", "scopeType": "department",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("bot_admin A create deptA KB expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var deptAKB SharedKnowledgeBaseDTO
	_ = json.Unmarshal(w.Body.Bytes(), &deptAKB)
	kbIDs = append(kbIDs, deptAKB.ID)

	w = plazaReqWithRealActor(t, r, tok, uBotAdminB, http.MethodPost, "/api/internal/plaza/shared-kb", map[string]any{
		"name": "财务制度库", "scopeType": "department",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("bot_admin B create deptB KB expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var deptBKB SharedKnowledgeBaseDTO
	_ = json.Unmarshal(w.Body.Bytes(), &deptBKB)
	kbIDs = append(kbIDs, deptBKB.ID)

	// Member cannot create KB
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/shared-kb", map[string]any{
		"name": "越权库", "scopeType": "department",
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member create KB expected 403, got %d", w.Code)
	}

	// 2. Document validation: bad extension, >5MB, path traversal -> 400; valid .md -> 201
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", map[string]any{
		"originalName": "malware.exe", "storageKey": "abc_malware.exe", "sizeBytes": 100,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad ext expected 400, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", map[string]any{
		"originalName": "huge.md", "storageKey": "abc_huge.md", "sizeBytes": 6 * 1024 * 1024,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf(">5MB expected 400, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", map[string]any{
		"originalName": "../etc/passwd.md", "storageKey": "abc_passwd.md", "sizeBytes": 100,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("path traversal expected 400, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodPost, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", map[string]any{
		"originalName": "sop-v1.md", "storageKey": "kb_doc_sop_v1.md", "sizeBytes": 1024, "sha256": "deadbeef",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("valid doc expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var doc SharedKnowledgeDocumentDTO
	_ = json.Unmarshal(w.Body.Bytes(), &doc)

	// Member cannot upload doc (403) but can list docs (200)
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", map[string]any{
		"originalName": "x.md", "storageKey": "kb_doc_x.md", "sizeBytes": 10,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member upload doc expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodGet, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member list deptA docs expected 200, got %d", w.Code)
	}

	// 3. Bot bindings: member A binds deptA KB -> 201; member A binds deptB KB -> 403; viewer binds -> 403
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/bots/"+agentID+"/shared-kb", map[string]any{
		"kbId": deptAKB.ID,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("member bind deptA KB expected 201, got %d: %s", w.Code, w.Body.String())
	}
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodPost, "/api/internal/plaza/bots/"+agentID+"/shared-kb", map[string]any{
		"kbId": deptBKB.ID,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member bind deptB KB expected 403, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uViewerA, http.MethodPost, "/api/internal/plaza/bots/"+agentID+"/shared-kb", map[string]any{
		"kbId": pubKB.ID,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer bind KB expected 403, got %d", w.Code)
	}

	// List bound KBs with includeDocs=1
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodGet, "/api/internal/plaza/bots/"+agentID+"/shared-kb?includeDocs=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list bot bindings expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var bindResp struct {
		Items []BotKnowledgeBindingDTO `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bindResp)
	if len(bindResp.Items) != 1 || len(bindResp.Items[0].KB.Documents) != 1 {
		t.Fatalf("expected 1 bound KB with 1 doc, got %+v", bindResp.Items)
	}

	// Unbind + Delete doc
	w = plazaReqWithRealActor(t, r, tok, uMemberA, http.MethodDelete, "/api/internal/plaza/bots/"+agentID+"/shared-kb/"+deptAKB.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("member unbind expected 200, got %d", w.Code)
	}
	w = plazaReqWithRealActor(t, r, tok, uBotAdminA, http.MethodDelete, "/api/internal/plaza/shared-kb/"+deptAKB.ID+"/documents/"+doc.ID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("bot_admin delete doc expected 200, got %d", w.Code)
	}

	// Verify audit rows recorded for member bind/unbind
	var bindAuditCnt int
	if err := s.db.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM cp.admin_audit_logs WHERE actor_user_id = $1 AND action IN ('bot_kb.bind','bot_kb.unbind') AND status = 'success'`,
		uMemberA,
	).Scan(&bindAuditCnt); err != nil || bindAuditCnt < 2 {
		t.Fatalf("expected >=2 audit rows for member bind/unbind, got %d err=%v", bindAuditCnt, err)
	}
}


func TestTemplateAndSharedKBRBACMatrix(t *testing.T) {
	admin := templateKBActor{UserID: "u-admin", Department: "研发部", Tier: "admin"}
	baA := templateKBActor{UserID: "u-ba-a", Department: "生信部", Tier: "bot_admin"}
	memA := templateKBActor{UserID: "u-mem-a", Department: "生信部", Tier: "member"}
	viewA := templateKBActor{UserID: "u-view-a", Department: "生信部", Tier: "viewer"}

	pubTpl := BotTemplateDTO{ID: "t1", ScopeType: "public", Status: "active", CreatedBy: "u-admin"}
	pubDisabled := BotTemplateDTO{ID: "t2", ScopeType: "public", Status: "disabled", CreatedBy: "u-admin"}
	deptATpl := BotTemplateDTO{ID: "t3", ScopeType: "department", Department: "生信部", Status: "active", CreatedBy: "u-ba-a"}
	deptADisabled := BotTemplateDTO{ID: "t4", ScopeType: "department", Department: "生信部", Status: "disabled", CreatedBy: "u-ba-a"}
	deptBTpl := BotTemplateDTO{ID: "t5", ScopeType: "department", Department: "财务部", Status: "active", CreatedBy: "u-ba-b"}
	personalMemA := BotTemplateDTO{ID: "t6", ScopeType: "personal", Status: "active", CreatedBy: "u-mem-a"}

	// Read matrix for templates
	if !canReadTemplate(admin, pubDisabled) || !canReadTemplate(admin, deptBTpl) {
		t.Fatal("admin should read all templates")
	}
	if !canReadTemplate(baA, pubTpl) || canReadTemplate(baA, pubDisabled) {
		t.Fatal("bot_admin should read active public only")
	}
	if !canReadTemplate(baA, deptADisabled) || canReadTemplate(baA, deptBTpl) {
		t.Fatal("bot_admin should read own dept (incl disabled) and not other dept")
	}
	if !canReadTemplate(memA, pubTpl) || !canReadTemplate(memA, deptATpl) || canReadTemplate(memA, deptADisabled) || !canReadTemplate(memA, personalMemA) {
		t.Fatal("member template visibility mismatch")
	}
	if !canReadTemplate(viewA, pubTpl) || !canReadTemplate(viewA, deptATpl) || canReadTemplate(viewA, personalMemA) {
		t.Fatal("viewer template visibility mismatch")
	}

	// Write matrix for templates
	if ok, _ := canWriteTemplateScope(admin, "public", "", "u-admin"); !ok {
		t.Fatal("admin must write public template")
	}
	if ok, _ := canWriteTemplateScope(baA, "public", "", "u-ba-a"); ok {
		t.Fatal("bot_admin must NOT write public template")
	}
	if ok, _ := canWriteTemplateScope(baA, "department", "生信部", "u-ba-a"); !ok {
		t.Fatal("bot_admin must write own dept template")
	}
	if ok, _ := canWriteTemplateScope(baA, "department", "财务部", "u-ba-a"); ok {
		t.Fatal("bot_admin must NOT write other dept template")
	}
	if ok, _ := canWriteTemplateScope(memA, "personal", "", "u-mem-a"); !ok {
		t.Fatal("member must write own personal template")
	}
	if ok, _ := canWriteTemplateScope(memA, "department", "生信部", "u-mem-a"); ok {
		t.Fatal("member must NOT write dept template")
	}
	if ok, _ := canWriteTemplateScope(viewA, "personal", "", "u-view-a"); ok {
		t.Fatal("viewer must NOT write any template")
	}

	// Shared KB matrix
	pubKB := SharedKnowledgeBaseDTO{ID: "k1", ScopeType: "public", Status: "active"}
	deptAKB := SharedKnowledgeBaseDTO{ID: "k2", ScopeType: "department", Department: "生信部", Status: "active"}
	deptBKB := SharedKnowledgeBaseDTO{ID: "k3", ScopeType: "department", Department: "财务部", Status: "active"}

	if !canReadSharedKB(memA, pubKB) || !canReadSharedKB(memA, deptAKB) || canReadSharedKB(memA, deptBKB) {
		t.Fatal("member shared KB read visibility mismatch")
	}
	if ok, _ := canWriteSharedKBScope(admin, "public", ""); !ok {
		t.Fatal("admin must write public KB")
	}
	if ok, _ := canWriteSharedKBScope(baA, "public", ""); ok {
		t.Fatal("bot_admin must NOT write public KB")
	}
	if ok, _ := canWriteSharedKBScope(baA, "department", "生信部"); !ok {
		t.Fatal("bot_admin must write own dept KB")
	}
	if ok, _ := canWriteSharedKBScope(baA, "department", "财务部"); ok {
		t.Fatal("bot_admin must NOT write other dept KB")
	}
	if ok, _ := canWriteSharedKBScope(memA, "department", "生信部"); ok {
		t.Fatal("member must NOT write KB")
	}
	if ok, _ := canWriteSharedKBScope(viewA, "department", "生信部"); ok {
		t.Fatal("viewer must NOT write KB")
	}
}
