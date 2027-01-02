package product

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestPlazaChatUX_PreviewHelpersAndPriority(t *testing.T) {
	if got := normalizeSessionPreviewText("[系统回传·后台协作完成]\nchainId=1"); got != "" {
		t.Fatalf("internal wake must not become preview, got %q", got)
	}
	if got := normalizeSessionPreviewText("[DELEGATION_WAKE] done"); got != "" {
		t.Fatalf("delegation wake must not become preview, got %q", got)
	}
	if got := normalizeSessionPreviewText("[[BOT_PERSONA_SETUP]]\nrole\n[用户消息]\n请帮我写单测"); got != "请帮我写单测" {
		t.Fatalf("persona prefix should be stripped, got %q", got)
	}
	if got := formatDelegationPreview("running", "运行 32 个单元测试", ""); got != "委派任务进行中：运行 32 个单元测试" {
		t.Fatalf("unexpected running delegation preview: %q", got)
	}
	if got := formatDelegationPreview("completed", "实现中文统计工具", "32/32 PASSED"); got != "已完成委派：实现中文统计工具" {
		t.Fatalf("unexpected completed delegation preview: %q", got)
	}
	if got := formatDelegationPreview("failed", "", "exit code 1"); got != "委派任务失败：exit code 1" {
		t.Fatalf("unexpected failed delegation preview: %q", got)
	}

	t1 := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	if got := pickLatestBotPreview(botPreviewCandidate{}, botPreviewCandidate{}); got != "" {
		t.Fatalf("empty new bot must keep empty preview, got %q", got)
	}
	if got := pickLatestBotPreview(botPreviewCandidate{}, botPreviewCandidate{text: "已完成委派：跑测", at: t1}); got != "已完成委派：跑测" {
		t.Fatalf("delegated child bot should use delegation preview, got %q", got)
	}
	if got := pickLatestBotPreview(botPreviewCandidate{text: "你好", at: t1}, botPreviewCandidate{text: "委派任务进行中：跑测", at: t2}); got != "委派任务进行中：跑测" {
		t.Fatalf("newer delegation should win, got %q", got)
	}
	if got := pickLatestBotPreview(botPreviewCandidate{text: "最新普通对话", at: t2}, botPreviewCandidate{text: "已完成委派：旧任务", at: t1}); got != "最新普通对话" {
		t.Fatalf("newer regular chat should win, got %q", got)
	}
}

func TestPlazaChatUX_IncludeDelegationEventsParamAndOmitEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		query string
		want  bool
	}{
		{"", false},
		{"include_events=0", false},
		{"include_events=false", false},
		{"include_events=1", true},
		{"include_events=true", true},
		{"include_tool_events=1", true},
		{"include_tool_events=true", true},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/plaza/bots/bot-1/delegations?"+tc.query, nil)
		if got := includeDelegationEvents(c); got != tc.want {
			t.Fatalf("query=%q got=%v want=%v", tc.query, got, tc.want)
		}
	}

	// Backward compatibility: when ToolEvents is nil, JSON omits "toolEvents"
	row := stepRow{ID: "s1", DelegationID: "d1", TargetBotID: "b1", Status: "completed"}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatalf("marshal stepRow: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal stepRow: %v", err)
	}
	if _, exists := m["toolEvents"]; exists {
		t.Fatalf("expected toolEvents to be omitted when empty, got %s", string(raw))
	}
}

func TestPlazaChatUX_BatchPreviewsAndDelegationToolEvents_PG(t *testing.T) {
	s := delegationTestServer(t)
	ctx := context.Background()

	// Seed a delegation for user-a targeting bot-child-ux
	_, err := s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegations
		(id, chain_id, user_id, coordinator_bot_id, origin_session_id, title, status, round_no, max_rounds)
		VALUES ('dlg-ux-1', 'dlg-ux-1', 'user-a', 'bot-coord-ux', 'sess-coord-ux', '测试任务', 'completed', 1, 6)`)
	if err != nil {
		t.Fatalf("insert delegation: %v", err)
	}
	_, err = s.db.Pool.Exec(ctx, `INSERT INTO cp.bot_delegation_steps
		(id, delegation_id, seq, target_bot_id, target_bot_name, role, status, scope_session_id, task_text, output_summary, duration_ms)
		VALUES ('step-ux-1', 'dlg-ux-1', 1, 'bot-child-ux', '测试运维', 'reviewer', 'completed', 'sess-child-ux-1', '运行单测', '32/32 PASSED', 3200)`)
	if err != nil {
		t.Fatalf("insert step: %v", err)
	}

	bots := []gin.H{
		{"agent_id": "bot-child-ux", "session_id": "", "preview": ""},
		{"agent_id": "bot-empty-ux", "session_id": "", "preview": ""},
	}
	s.plazaBatchBotPreviews(ctx, "user-a", bots)
	if bots[0]["preview"] != "已完成委派：运行单测" {
		t.Fatalf("expected child bot preview populated, got %v", bots[0]["preview"])
	}
	if bots[1]["preview"] != "" {
		t.Fatalf("expected truly empty bot preview to remain empty, got %v", bots[1]["preview"])
	}

	// Permission check: user-b must NOT receive user-a's delegation preview
	botsOther := []gin.H{
		{"agent_id": "bot-child-ux", "session_id": "", "preview": ""},
	}
	s.plazaBatchBotPreviews(ctx, "user-b", botsOther)
	if botsOther[0]["preview"] != "" {
		t.Fatalf("other user must not see user-a delegation preview, got %v", botsOther[0]["preview"])
	}
}
