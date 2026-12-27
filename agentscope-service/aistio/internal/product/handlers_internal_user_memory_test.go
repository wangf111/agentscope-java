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
	"os"
	"path/filepath"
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

func TestReadSharedKBDocumentContentSharedKnowledgePriority(t *testing.T) {
	baseDir := t.TempDir()
	t.Setenv("BOT_DATA_DIR", baseDir)
	srv := &Server{cfg: Config{WorkspaceRoot: t.TempDir()}}

	canonicalDir := filepath.Join(baseDir, "shared-knowledge")
	legacyDir := filepath.Join(baseDir, "shared-kb")
	if err := os.MkdirAll(canonicalDir, 0o755); err != nil {
		t.Fatalf("mkdir shared-knowledge: %v", err)
	}
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatalf("mkdir shared-kb: %v", err)
	}

	// 1. Canonical shared-knowledge/ file is read and matched by cold memory search
	key1 := "kb_sop_001.md"
	want1 := "华大基因测序质控SOP：上线前必须通过隔离环境实机复验。"
	if err := os.WriteFile(filepath.Join(canonicalDir, key1), []byte(want1), 0o644); err != nil {
		t.Fatalf("write canonical file: %v", err)
	}
	got1 := srv.readSharedKBDocumentContent(context.Background(), key1)
	if got1 != want1 {
		t.Fatalf("expected canonical shared-knowledge content %q, got %q", want1, got1)
	}
	hits, total, _ := rankAndTrimColdMemoryHits([]internalColdMemoryHitDTO{
		{Source: "shared_kb", ID: "doc-1", Title: "质控知识库 / sop.md", Content: got1},
	}, "隔离环境 实机复验", 5, 1000)
	if total != 1 || len(hits) != 1 || !strings.Contains(hits[0].Content, "实机复验") {
		t.Fatalf("expected cold memory search hit on shared-knowledge content, got total=%d hits=%+v", total, hits)
	}

	// 2. When both shared-knowledge/ and legacy shared-kb/ exist, shared-knowledge/ wins
	key2 := "kb_priority.md"
	if err := os.WriteFile(filepath.Join(canonicalDir, key2), []byte("canonical-content"), 0o644); err != nil {
		t.Fatalf("write canonical priority file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, key2), []byte("legacy-content"), 0o644); err != nil {
		t.Fatalf("write legacy priority file: %v", err)
	}
	if got2 := srv.readSharedKBDocumentContent(context.Background(), key2); got2 != "canonical-content" {
		t.Fatalf("expected shared-knowledge/ priority, got %q", got2)
	}

	// 3. Legacy shared-kb/ still works as fallback when canonical file is absent
	key3 := "kb_legacy_only.md"
	if err := os.WriteFile(filepath.Join(legacyDir, key3), []byte("legacy-fallback-only"), 0o644); err != nil {
		t.Fatalf("write legacy fallback file: %v", err)
	}
	if got3 := srv.readSharedKBDocumentContent(context.Background(), key3); got3 != "legacy-fallback-only" {
		t.Fatalf("expected legacy shared-kb/ fallback, got %q", got3)
	}
}

func TestReadSharedKBDocumentContentPGPriorityAndNoBotDataDir(t *testing.T) {
	// Simulate containerized control plane: no BOT_DATA_DIR, no local shared-knowledge files.
	t.Setenv("BOT_DATA_DIR", "")
	pgDocs := map[string]string{
		"kb_pg_only.md": "跨容器共享知识正文：关键暗号 DELTA-PG-ONLY-2026，描述字段为空也能命中。",
		"kb_both.md":    "pg-primary-content",
	}
	diskDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(diskDir, "shared-knowledge"), 0o755)
	_ = os.WriteFile(filepath.Join(diskDir, "shared-knowledge", "kb_both.md"), []byte("disk-stale-content"), 0o644)

	srv := &Server{
		cfg: Config{WorkspaceRoot: diskDir},
		sharedKBContentLookup: func(_ context.Context, storageKey string) (string, bool) {
			v, ok := pgDocs[storageKey]
			return v, ok
		},
	}

	// 1. PG-only doc succeeds without BOT_DATA_DIR or local file, and matches cold-memory search
	got := srv.readSharedKBDocumentContent(context.Background(), "kb_pg_only.md")
	if !strings.Contains(got, "DELTA-PG-ONLY-2026") {
		t.Fatalf("expected PG content without BOT_DATA_DIR, got %q", got)
	}
	hits, total, _ := rankAndTrimColdMemoryHits([]internalColdMemoryHitDTO{
		{Source: "shared_kb", ID: "doc-pg", Title: "跨容器知识库 / guide.md", Content: got},
	}, "DELTA-PG-ONLY-2026", 5, 1000)
	if total != 1 || len(hits) != 1 || !strings.Contains(hits[0].Content, "DELTA-PG-ONLY-2026") {
		t.Fatalf("expected cold memory search hit from PG content, got total=%d hits=%+v", total, hits)
	}

	// 2. PG takes priority over local disk when both exist
	if gotBoth := srv.readSharedKBDocumentContent(context.Background(), "kb_both.md"); gotBoth != "pg-primary-content" {
		t.Fatalf("expected PG content to win over disk, got %q", gotBoth)
	}
}

func TestNormalizeSharedKBContentText(t *testing.T) {
	if got := normalizeSharedKBContentText("bad\x00binary"); got != "" {
		t.Fatalf("expected NUL-containing binary text to be skipped, got %q", got)
	}
	oversized := strings.Repeat("测", maxSharedKBPGContentRunes+100)
	if got := len([]rune(normalizeSharedKBContentText(oversized))); got != maxSharedKBPGContentRunes {
		t.Fatalf("expected truncation to %d runes, got %d", maxSharedKBPGContentRunes, got)
	}
}
