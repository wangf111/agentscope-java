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
	"strings"
	"testing"
)

func TestParsePreferenceItemsFromRaw(t *testing.T) {
	arr := parsePreferenceItemsFromRaw([]byte(`["先给结论","不要废话"]`))
	if len(arr) != 2 || arr[0] != "先给结论" || arr[1] != "不要废话" {
		t.Fatalf("unexpected array prefs: %+v", arr)
	}
	obj := parsePreferenceItemsFromRaw([]byte(`{"items":["使用表格"," 简体中文 "],"memory_enabled":true}`))
	if len(obj) != 2 || obj[0] != "使用表格" || obj[1] != "简体中文" {
		t.Fatalf("unexpected object prefs: %+v", obj)
	}
}

func TestRankAndTrimColdMemoryHits(t *testing.T) {
	candidates := []internalColdMemoryHitDTO{
		{Source: "project_fact", ID: "1", Title: "项目背景", Content: "负责华大基因测序质控平台改造，目标 Q2 上线"},
		{Source: "bot_private", ID: "2", Title: "notes.md", Content: "日常巡检脚本放在 /opt/scripts/check.sh"},
		{Source: "shared_kb", ID: "3", Title: "基因测序SOP / sop.md", Content: strings.Repeat("测序质控标准流程", 120)},
	}

	hits, total, truncated := rankAndTrimColdMemoryHits(candidates, "基因测序 质控", 8, 900)
	if total != 2 {
		t.Fatalf("expected 2 matched candidates, got %d", total)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 returned hits, got %d", len(hits))
	}
	if !truncated {
		t.Fatalf("expected long shared_kb item to be truncated")
	}
	if hits[0].Source != "shared_kb" {
		t.Fatalf("expected title+content match shared_kb ranked first, got %s", hits[0].Source)
	}

	// Budget limit enforcement
	hitsSmall, totalSmall, truncSmall := rankAndTrimColdMemoryHits(candidates, "", 1, 200)
	if totalSmall != 3 || len(hitsSmall) != 1 || !truncSmall {
		t.Fatalf("expected limit=1 truncation: got len=%d total=%d trunc=%v", len(hitsSmall), totalSmall, truncSmall)
	}
}
