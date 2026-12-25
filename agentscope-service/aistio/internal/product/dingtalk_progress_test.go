// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import "testing"

func TestNormalizeAndValidateDingTalkProgressProperties(t *testing.T) {
	// 1. Defaults when omitted
	p := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":    "ak-1",
		"appSecret": "as-1",
	})
	if p["progressFeedback"] != "receipt" {
		t.Fatalf("expected default progressFeedback=receipt, got %v", p["progressFeedback"])
	}
	if p["showThinkingSummary"] != true {
		t.Fatalf("expected default showThinkingSummary=true, got %v", p["showThinkingSummary"])
	}
	if p["thinkingSummaryMaxChars"] != 600 {
		t.Fatalf("expected default thinkingSummaryMaxChars=600, got %v", p["thinkingSummaryMaxChars"])
	}
	if p["aiCardContentKey"] != "content" {
		t.Fatalf("expected default aiCardContentKey=content, got %v", p["aiCardContentKey"])
	}
	if _, err := validateChannelProperties("dingtalk", p, nil, false); err != nil {
		t.Fatalf("unexpected validation error for defaults: %v", err)
	}

	// 2. Explicit card mode + custom values
	pCard := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":                  "ak-2",
		"appSecret":               "as-2",
		"progressFeedback":        "CARD",
		"showThinkingSummary":     false,
		"thinkingSummaryMaxChars": float64(800),
		"aiCardTemplateId":        "tpl-99.schema",
		"aiCardContentKey":        "markdown",
	})
	if pCard["progressFeedback"] != "card" {
		t.Fatalf("expected progressFeedback=card, got %v", pCard["progressFeedback"])
	}
	if pCard["showThinkingSummary"] != false {
		t.Fatalf("expected showThinkingSummary=false, got %v", pCard["showThinkingSummary"])
	}
	if pCard["thinkingSummaryMaxChars"] != 800 {
		t.Fatalf("expected thinkingSummaryMaxChars=800, got %v", pCard["thinkingSummaryMaxChars"])
	}
	if pCard["aiCardTemplateId"] != "tpl-99.schema" || pCard["aiCardContentKey"] != "markdown" {
		t.Fatalf("unexpected card fields: %v", pCard)
	}
	if _, err := validateChannelProperties("dingtalk", pCard, nil, false); err != nil {
		t.Fatalf("unexpected validation error for card mode: %v", err)
	}

	// 3. Invalid progressFeedback rejected
	pBadMode := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":           "ak-3",
		"appSecret":        "as-3",
		"progressFeedback": "invalid_mode",
	})
	if _, err := validateChannelProperties("dingtalk", pBadMode, nil, false); err == nil {
		t.Fatalf("expected error for invalid progressFeedback")
	}

	// 4. Invalid thinkingSummaryMaxChars (<= 0) rejected
	pBadMax := normalizeDingTalkProperties("dingtalk", map[string]any{
		"appKey":                  "ak-4",
		"appSecret":               "as-4",
		"thinkingSummaryMaxChars": 0,
	})
	if _, err := validateChannelProperties("dingtalk", pBadMax, nil, false); err == nil {
		t.Fatalf("expected error for thinkingSummaryMaxChars=0")
	}
}
