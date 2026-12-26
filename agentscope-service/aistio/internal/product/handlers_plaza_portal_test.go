// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"encoding/json"
	"net/http"
	"testing"
)

func sampleSanitizedPortalPackage(name string) map[string]any {
	return map[string]any{
		"schema_version": "agentscope-bot/v1",
		"exported_at":    "2026-12-26T01:30:00Z",
		"metadata": map[string]any{
			"name":           name,
			"description":    "脱敏测试 Bot 描述",
			"category":       "研发效率",
			"version":        "1.0.0",
			"author_display": "测试工程师",
		},
		"config": map[string]any{
			"system_prompt": "你是一个严谨的研发效率助手。",
			"skills":        []string{"code-review", "release-notes"},
			"mcp_servers": []map[string]any{
				{
					"name":                 "docs-mcp",
					"url":                  "https://mcp.internal.example/docs",
					"transport":            "streamable_http",
					"stripped_secret_keys": []string{"Authorization"},
				},
			},
			"connectors": []map[string]any{
				{
					"template_id":                "dingtalk-bot",
					"name":                       "钉钉机器人",
					"required_credential_fields": []string{"appKey", "appSecret"},
				},
			},
		},
		"sanitization": map[string]any{
			"stripped_secrets_count": 3,
			"excluded_private_data":  []string{"credentials", "api_keys", "tokens", "memory", "chat_history", "sessions"},
		},
	}
}

func TestPlazaPortalInternalAuthRequired(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)

	w := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/bot-listings", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d: %s", w.Code, w.Body.String())
	}
	w2 := plazaReq(t, r, "", http.MethodGet, "/api/internal/plaza/bot-submissions", nil)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without internal token, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestPlazaPortalSubmissionAndApproveTemplateOnly(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	submitter := "u-member-" + plazaNewID()[:6]
	reviewer := "u-admin-" + plazaNewID()[:6]
	botName := "研发助手-" + plazaNewID()[:6]

	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"source_agent_id": "ag-" + plazaNewID()[:6],
		"submitter_id":    submitter,
		"submitter_name":  "张研发",
		"name":            botName,
		"description":     "帮团队做代码评审与变更总结",
		"category":        "研发效率",
		"version":         "1.2.0",
		"package_json":    sampleSanitizedPortalPackage(botName),
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create submission failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var sub plazaBotSubmission
	if err := json.Unmarshal(wCreate.Body.Bytes(), &sub); err != nil {
		t.Fatal(err)
	}
	if sub.Status != "pending" || sub.SubmissionID == "" {
		t.Fatalf("unexpected submission: %+v", sub)
	}

	// Query filtered by submitterId
	wList := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-submissions?status=pending&submitterId="+submitter, nil)
	if wList.Code != http.StatusOK {
		t.Fatalf("list submissions failed: %d %s", wList.Code, wList.Body.String())
	}
	var listResp struct {
		Items []plazaBotSubmission `json:"items"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].SubmissionID != sub.SubmissionID {
		t.Fatalf("expected 1 submission for submitter, got %+v", listResp.Items)
	}

	// Approve WITHOUT public_agent_id (template-only default)
	wApprove := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions/"+sub.SubmissionID+"/review", map[string]any{
		"decision":    "approve",
		"reviewer_id": reviewer,
	})
	if wApprove.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", wApprove.Code, wApprove.Body.String())
	}
	var reviewResp struct {
		Submission plazaBotSubmission `json:"submission"`
		Listing    *plazaBotListing   `json:"listing"`
	}
	if err := json.Unmarshal(wApprove.Body.Bytes(), &reviewResp); err != nil {
		t.Fatal(err)
	}
	if reviewResp.Submission.Status != "approved" || reviewResp.Listing == nil {
		t.Fatalf("expected approved submission + listing, got %+v", reviewResp)
	}
	if reviewResp.Listing.PublicAgentID != "" {
		t.Fatalf("expected empty public_agent_id for template-only approval, got %q", reviewResp.Listing.PublicAgentID)
	}
	if reviewResp.Submission.PublishedListingID != reviewResp.Listing.ListingID {
		t.Fatalf("published_listing_id mismatch: %q vs %q", reviewResp.Submission.PublishedListingID, reviewResp.Listing.ListingID)
	}

	// Duplicate review must return 409 Conflict
	wDup := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions/"+sub.SubmissionID+"/review", map[string]any{
		"decision":    "approve",
		"reviewer_id": reviewer,
	})
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate review, got %d: %s", wDup.Code, wDup.Body.String())
	}
}

func TestPlazaPortalApproveWithPublicAgentID(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	botName := "公共直聊Bot-" + plazaNewID()[:6]
	publicAgentID := "pub-ag-" + plazaNewID()[:8]

	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"submitter_id":   "u-member-" + plazaNewID()[:6],
		"submitter_name": "李产品",
		"name":           botName,
		"category":       "数据分析",
		"package_json":   sampleSanitizedPortalPackage(botName),
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create submission failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var sub plazaBotSubmission
	_ = json.Unmarshal(wCreate.Body.Bytes(), &sub)

	wApprove := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions/"+sub.SubmissionID+"/review", map[string]any{
		"decision":        "approve",
		"reviewer_id":     "u-admin",
		"public_agent_id": publicAgentID,
	})
	if wApprove.Code != http.StatusOK {
		t.Fatalf("approve with public_agent_id failed: %d %s", wApprove.Code, wApprove.Body.String())
	}
	var reviewResp struct {
		Listing *plazaBotListing `json:"listing"`
	}
	_ = json.Unmarshal(wApprove.Body.Bytes(), &reviewResp)
	if reviewResp.Listing == nil || reviewResp.Listing.PublicAgentID != publicAgentID {
		t.Fatalf("expected public_agent_id=%s, got %+v", publicAgentID, reviewResp.Listing)
	}
}

func TestPlazaPortalRejectRequiresReasonAndTracksAudit(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	botName := "待驳回Bot-" + plazaNewID()[:6]

	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"submitter_id": "u-member-" + plazaNewID()[:6],
		"name":         botName,
		"package_json": sampleSanitizedPortalPackage(botName),
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create submission failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var sub plazaBotSubmission
	_ = json.Unmarshal(wCreate.Body.Bytes(), &sub)

	// Reject without reason -> 400
	wBad := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions/"+sub.SubmissionID+"/review", map[string]any{
		"decision":    "reject",
		"reviewer_id": "u-admin",
		"reason":      "   ",
	})
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when rejecting without reason, got %d: %s", wBad.Code, wBad.Body.String())
	}

	// Reject with reason -> 200
	wOk := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions/"+sub.SubmissionID+"/review", map[string]any{
		"decision":    "reject",
		"reviewer_id": "u-admin-1",
		"reason":      "系统提示词过于宽泛，请补充输入输出约束",
	})
	if wOk.Code != http.StatusOK {
		t.Fatalf("reject failed: %d %s", wOk.Code, wOk.Body.String())
	}
	var resp struct {
		Submission plazaBotSubmission `json:"submission"`
		Listing    *plazaBotListing   `json:"listing"`
	}
	_ = json.Unmarshal(wOk.Body.Bytes(), &resp)
	if resp.Submission.Status != "rejected" || resp.Submission.ReviewReason != "系统提示词过于宽泛，请补充输入输出约束" || resp.Submission.ReviewerID != "u-admin-1" || resp.Listing != nil {
		t.Fatalf("unexpected reject response: %+v", resp)
	}
}

func TestPlazaPortalRejectsPlaintextSecretsAndPrivateData(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken

	// Case 1: plaintext api_key inside config
	badSecretPkg := sampleSanitizedPortalPackage("泄漏测试Bot")
	badSecretPkg["config"].(map[string]any)["api_key"] = "sk-live-do-not-allow"
	w1 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"submitter_id": "u-1",
		"name":         "泄漏测试Bot",
		"package_json": badSecretPkg,
	})
	if w1.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for plaintext api_key, got %d: %s", w1.Code, w1.Body.String())
	}

	// Case 2: unstripped headers inside mcp_servers
	badHeaderPkg := sampleSanitizedPortalPackage("Header泄漏Bot")
	badHeaderPkg["config"].(map[string]any)["mcp_servers"] = []map[string]any{
		{
			"name":    "bad-mcp",
			"url":     "https://mcp.internal.example",
			"headers": map[string]any{"Authorization": "Bearer secret-val"},
		},
	}
	w2 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-listings", map[string]any{
		"publisher_id": "u-admin",
		"name":         "Header泄漏Bot",
		"package_json": badHeaderPkg,
	})
	if w2.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unstripped MCP headers, got %d: %s", w2.Code, w2.Body.String())
	}

	// Case 3: forbidden private data (chat_history)
	badMemPkg := sampleSanitizedPortalPackage("聊天记录泄漏Bot")
	badMemPkg["chat_history"] = []string{"private conversation"}
	w3 := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-submissions", map[string]any{
		"submitter_id": "u-1",
		"name":         "聊天记录泄漏Bot",
		"package_json": badMemPkg,
	})
	if w3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for forbidden chat_history, got %d: %s", w3.Code, w3.Body.String())
	}
}

func TestPlazaPortalDirectListingCountersSearchAndArchive(t *testing.T) {
	s := resourceTestServer(t)
	r := plazaTestRouter(s)
	tok := s.cfg.InternalToken
	tag := plazaNewID()[:6]
	botName := "生信文献助手-" + tag

	wCreate := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-listings", map[string]any{
		"publisher_id":   "u-admin",
		"publisher_name": "平台管理员",
		"reviewer_id":    "u-admin",
		"name":           botName,
		"description":    "自动检索与综述生信论文",
		"category":       "科研分析",
		"version":        "2.0.0",
		"package_json":   sampleSanitizedPortalPackage(botName),
	})
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("direct create listing failed: %d %s", wCreate.Code, wCreate.Body.String())
	}
	var created plazaBotListing
	_ = json.Unmarshal(wCreate.Body.Bytes(), &created)

	// Counter increments
	wDl := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-listings/"+created.ListingID+"/counter", map[string]any{"kind": "download"})
	if wDl.Code != http.StatusOK {
		t.Fatalf("download counter failed: %d %s", wDl.Code, wDl.Body.String())
	}
	wInst := plazaReq(t, r, tok, http.MethodPost, "/api/internal/plaza/bot-listings/"+created.ListingID+"/counter", map[string]any{"kind": "install"})
	if wInst.Code != http.StatusOK {
		t.Fatalf("install counter failed: %d %s", wInst.Code, wInst.Body.String())
	}

	// Get listing & check counters
	wGet := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-listings/"+created.ListingID, nil)
	if wGet.Code != http.StatusOK {
		t.Fatalf("get listing failed: %d %s", wGet.Code, wGet.Body.String())
	}
	var fetched plazaBotListing
	_ = json.Unmarshal(wGet.Body.Bytes(), &fetched)
	if fetched.DownloadCount != 1 || fetched.InstallCount != 1 {
		t.Fatalf("expected download=1 install=1, got %+v", fetched)
	}

	// Search by q and category
	wSearch := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-listings?q="+tag+"&category=科研分析", nil)
	var searchResp struct {
		Items []plazaBotListing `json:"items"`
	}
	_ = json.Unmarshal(wSearch.Body.Bytes(), &searchResp)
	if len(searchResp.Items) != 1 || searchResp.Items[0].ListingID != created.ListingID {
		t.Fatalf("expected 1 search match, got %+v", searchResp.Items)
	}

	// Archive via PATCH
	wPatch := plazaReq(t, r, tok, http.MethodPatch, "/api/internal/plaza/bot-listings/"+created.ListingID, map[string]any{
		"status": "archived",
	})
	if wPatch.Code != http.StatusOK {
		t.Fatalf("archive listing failed: %d %s", wPatch.Code, wPatch.Body.String())
	}

	// Default list excludes archived
	wAfter := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-listings?q="+tag, nil)
	var afterResp struct {
		Items []plazaBotListing `json:"items"`
	}
	_ = json.Unmarshal(wAfter.Body.Bytes(), &afterResp)
	if len(afterResp.Items) != 0 {
		t.Fatalf("expected archived listing to be excluded by default, got %+v", afterResp.Items)
	}

	// includeArchived=true includes it
	wInc := plazaReq(t, r, tok, http.MethodGet, "/api/internal/plaza/bot-listings?q="+tag+"&includeArchived=true", nil)
	var incResp struct {
		Items []plazaBotListing `json:"items"`
	}
	_ = json.Unmarshal(wInc.Body.Bytes(), &incResp)
	if len(incResp.Items) != 1 || incResp.Items[0].Status != "archived" {
		t.Fatalf("expected 1 archived listing with includeArchived=true, got %+v", incResp.Items)
	}
}
