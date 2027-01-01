package dwsavatar

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeDWSBinary(t *testing.T, script string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-dws")
	if err := os.WriteFile(bin, []byte("#!/usr/bin/env bash\nset -euo pipefail\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake dws: %v", err)
	}
	return bin
}

func TestExecDWSRunner_SendMessage_V1074FlagsAndNestedParsing(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "args.log")
	bin := writeFakeDWSBinary(t, `
printf '%s\n' "$*" >> "`+argsLog+`"
if [[ "$1" == "chat" && "$2" == "message" && "$3" == "send" ]]; then
  for a in "$@"; do
    if [[ "$a" == "--reply-to" || "$a" == "--text" || "$a" == "--user-id" ]]; then
      echo "unknown flag: $a" >&2
      exit 3
    fi
  done
  echo '{"ok":true,"data":{"result":{"openTaskId":"task-nested-1","openConversationId":"cid-nested-1"}}}'
  exit 0
fi
if [[ "$1" == "chat" && "$2" == "message" && "$3" == "query-send-status" ]]; then
  echo '{"ok":true,"data":{"open_task_id":"task-nested-1","result":{"openMessageId":"omid-nested-99","openConversationId":"cid-nested-1"}}}'
  exit 0
fi
exit 1
`)

	runner := NewExecDWSRunner(bin)
	dirs, err := EnsureUserDirs(t.TempDir(), "u-send-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Case 1: 1:1 chat with TargetOpenDingTalkID -> --open-dingtalk-id, --content, --ai-tag=true, NO --reply-to / --conversation-id
	res1, err := runner.SendMessage(ctx, dirs, SendMessageRequest{
		ConversationID:       "cid-o2o-ignored",
		TargetOpenDingTalkID: "D000111222",
		TargetUserID:         "staff-1",
		IsGroup:              false,
		Content:              "hello o2o",
		IdempotencyKey:       "idem-1",
		ReplyToMessageID:     "msg-old-1",
	})
	if err != nil {
		t.Fatalf("o2o open-dingtalk-id send failed: %v", err)
	}
	if res1.OpenTaskID != "task-nested-1" || res1.OpenConversationID != "cid-nested-1" {
		t.Fatalf("unexpected nested send result: %+v", res1)
	}

	// Case 2: 1:1 chat with only TargetUserID -> --user
	if _, err := runner.SendMessage(ctx, dirs, SendMessageRequest{
		ConversationID: "cid-o2o-2",
		TargetUserID:   "staff-007",
		IsGroup:        false,
		Content:        "hello user",
	}); err != nil {
		t.Fatalf("o2o user send failed: %v", err)
	}

	// Case 3: Group chat (IsGroup=true) -> --conversation-id even when TargetOpenDingTalkID is present
	if _, err := runner.SendMessage(ctx, dirs, SendMessageRequest{
		ConversationID:       "cid-group-888",
		TargetOpenDingTalkID: "D000111222",
		IsGroup:              true,
		Content:              "hello group",
	}); err != nil {
		t.Fatalf("group send failed: %v", err)
	}

	// Case 4: QuerySendStatus nested extraction
	qRes, err := runner.QuerySendStatus(ctx, dirs, "task-nested-1")
	if err != nil {
		t.Fatalf("query-send-status failed: %v", err)
	}
	if qRes.OpenMessageID != "omid-nested-99" || qRes.OpenConversationID != "cid-nested-1" {
		t.Fatalf("unexpected query-send-status result: %+v", qRes)
	}

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 invocations, got %d: %q", len(lines), string(rawArgs))
	}
	if !strings.Contains(lines[0], "--open-dingtalk-id D000111222") || !strings.Contains(lines[0], "--content hello o2o") || !strings.Contains(lines[0], "--ai-tag=true") || strings.Contains(lines[0], "--conversation-id") || strings.Contains(lines[0], "--reply-to") {
		t.Fatalf("unexpected case 1 args: %s", lines[0])
	}
	if !strings.Contains(lines[1], "--user staff-007") || !strings.Contains(lines[1], "--content hello user") || strings.Contains(lines[1], "--conversation-id") {
		t.Fatalf("unexpected case 2 args: %s", lines[1])
	}
	if !strings.Contains(lines[2], "--conversation-id cid-group-888") || !strings.Contains(lines[2], "--content hello group") || strings.Contains(lines[2], "--open-dingtalk-id") {
		t.Fatalf("unexpected case 3 args: %s", lines[2])
	}
}

func TestExecDWSRunner_AuthStatusAndGetSelf_EnrichmentAndFallback(t *testing.T) {
	// Subtest 1: AuthStatus maps user_name -> DisplayName and GetSelf enriches missing openDingTalkId
	binOk := writeFakeDWSBinary(t, `
if [[ "$1" == "auth" && "$2" == "status" ]]; then
  echo '{"authenticated":true,"corp_id":"ding-c1","user_id":"u-100","user_name":"测试同学"}'
  exit 0
fi
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-self" ]]; then
  echo '{"ok":true,"result":[{"orgEmployeeModel":{"openDingTalkId":"D99887766","orgUserName":"测试同学正式名","userId":"u-100","corpId":"ding-c1"}}]}'
  exit 0
fi
exit 1
`)
	dirs, err := EnsureUserDirs(t.TempDir(), "u-self-ok")
	if err != nil {
		t.Fatal(err)
	}
	runnerOk := NewExecDWSRunner(binOk)
	st, err := runnerOk.AuthStatus(context.Background(), dirs)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Authenticated || st.CorpID != "ding-c1" || st.UserID != "u-100" || st.DisplayName != "测试同学" || st.OpenDingTalkID != "" {
		t.Fatalf("unexpected AuthStatus: %+v", st)
	}
	self, err := runnerOk.GetSelf(context.Background(), dirs)
	if err != nil {
		t.Fatal(err)
	}
	if self.OpenDingTalkID != "D99887766" || self.DisplayName != "测试同学" || self.UserID != "u-100" || self.CorpID != "ding-c1" {
		t.Fatalf("unexpected enriched GetSelf: %+v", self)
	}

	// Subtest 2: get-self fails -> graceful degradation to AuthStatus result
	binFail := writeFakeDWSBinary(t, `
if [[ "$1" == "auth" && "$2" == "status" ]]; then
  echo '{"authenticated":true,"corp_id":"ding-c2","user_id":"u-200","user_name":"降级用户"}'
  exit 0
fi
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-self" ]]; then
  echo 'permission denied' >&2
  exit 1
fi
exit 1
`)
	runnerFail := NewExecDWSRunner(binFail)
	selfDeg, err := runnerFail.GetSelf(context.Background(), dirs)
	if err != nil {
		t.Fatalf("expected graceful degradation without error, got: %v", err)
	}
	if selfDeg.CorpID != "ding-c2" || selfDeg.UserID != "u-200" || selfDeg.DisplayName != "降级用户" || selfDeg.OpenDingTalkID != "" {
		t.Fatalf("unexpected degraded GetSelf: %+v", selfDeg)
	}
}

func TestExecDWSRunner_GetSelf_StderrNoiseAndResultShapes(t *testing.T) {
	// Subtest 1: Both AuthStatus and get-self emit stderr noise, and get-self stdout has prefix text + JSON array result.
	argsLog := filepath.Join(t.TempDir(), "self-args.log")
	binNoise := writeFakeDWSBinary(t, `
printf '%s\n' "$*" >> "`+argsLog+`"
if [[ "$1" == "auth" && "$2" == "status" ]]; then
  echo '[warn] token refresh notice on stderr' >&2
  echo '{"authenticated":true,"corp_id":"ding-c-noise","user_id":"u-noise-1","user_name":"仅返回姓名"}'
  exit 0
fi
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-self" ]]; then
  echo '[info] dws contact lookup notice on stderr' >&2
  echo 'NOTICE: loading profile'
  echo '{"ok":true,"result":[{"orgEmployeeModel":{"openDingTalkId":"D55667788","orgUserName":"完整显示名","userId":"u-noise-1","corpId":"ding-c-noise"}}]}'
  echo 'done.'
  exit 0
fi
exit 1
`)
	dirs, err := EnsureUserDirs(t.TempDir(), "u-noise-test")
	if err != nil {
		t.Fatal(err)
	}
	runnerNoise := NewExecDWSRunner(binNoise)
	self, err := runnerNoise.GetSelf(context.Background(), dirs)
	if err != nil {
		t.Fatalf("GetSelf with stderr noise failed: %v", err)
	}
	if self.OpenDingTalkID != "D55667788" || self.DisplayName != "仅返回姓名" || self.UserID != "u-noise-1" || self.CorpID != "ding-c-noise" {
		t.Fatalf("unexpected GetSelf with stderr noise: %+v", self)
	}
	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawArgs), "contact user get-self -f json") {
		t.Fatalf("expected get-self to be invoked when open_dingtalk_id missing, got: %s", string(rawArgs))
	}

	// Subtest 2: result as a single object (direct and nested under data.result)
	binObj := writeFakeDWSBinary(t, `
if [[ "$1" == "auth" && "$2" == "status" ]]; then
  echo '[warn] stderr line' >&2
  echo '{"authenticated":true,"corp_id":"ding-c-obj","user_id":"u-obj-1"}'
  exit 0
fi
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-self" ]]; then
  echo '[debug] stderr line 1' >&2
  echo '{"ok":true,"data":{"result":{"orgEmployeeModel":{"open_dingtalk_id":"D11223344","displayName":"对象形态姓名","staffId":"u-obj-1","corpId":"ding-c-obj"}}}}'
  exit 0
fi
exit 1
`)
	runnerObj := NewExecDWSRunner(binObj)
	selfObj, err := runnerObj.GetSelf(context.Background(), dirs)
	if err != nil {
		t.Fatalf("GetSelf object shape failed: %v", err)
	}
	if selfObj.OpenDingTalkID != "D11223344" || selfObj.DisplayName != "对象形态姓名" || selfObj.UserID != "u-obj-1" {
		t.Fatalf("unexpected object-shape GetSelf: %+v", selfObj)
	}

	// Subtest 3: Direct unit checks on parseContactGetSelfJSON for array & object shapes
	arrParsed := parseContactGetSelfJSON(`prefix {"result":[{"openDingTalkId":"D-ARR-1","orgUserName":"数组名","userId":"u-arr"}]} suffix`)
	if arrParsed.OpenDingTalkID != "D-ARR-1" || arrParsed.DisplayName != "数组名" || arrParsed.UserID != "u-arr" {
		t.Fatalf("array parse failed: %+v", arrParsed)
	}
	objParsed := parseContactGetSelfJSON(`{"result":{"openDingtalkId":"D-OBJ-2","name":"单对象名","user_id":"u-obj"}}`)
	if objParsed.OpenDingTalkID != "D-OBJ-2" || objParsed.DisplayName != "单对象名" || objParsed.UserID != "u-obj" {
		t.Fatalf("object parse failed: %+v", objParsed)
	}
}

func TestExecDWSRunner_ResolveUserIDByOpenDingTalkID(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "resolve-args.log")
	bin := writeFakeDWSBinary(t, `
printf '%s
' "$*" >> "`+argsLog+`"
if [[ "$1" == "contact" && "$2" == "user" && "$3" == "get-by-open-dingtalk-id" ]]; then
  for ((i=1; i<=$#; i++)); do
    if [[ "${!i}" == "--id" ]]; then
      next=$((i+1))
      id="${!next}"
      if [[ "$id" == "fake-open-hit" ]]; then
        echo '{"ok":true,"data":{"result":{"userId":"fake-staff-resolved"}}}'
        exit 0
      fi
      if [[ "$id" == "fake-open-miss" ]]; then
        echo '{"ok":true,"data":{}}'
        exit 0
      fi
      echo "not found" >&2
      exit 1
    fi
  done
fi
exit 1
`)
	runner := NewExecDWSRunner(bin)
	var resolver OpenDingTalkIDResolver = runner
	dirs, err := EnsureUserDirs(t.TempDir(), "u-resolve-test")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := resolver.ResolveUserIDByOpenDingTalkID(context.Background(), dirs, "corp:u1", "fake-open-hit")
	if err != nil || uid != "fake-staff-resolved" {
		t.Fatalf("expected fake-staff-resolved, got uid=%q err=%v", uid, err)
	}
	emptyUID, err := resolver.ResolveUserIDByOpenDingTalkID(context.Background(), dirs, "", "fake-open-miss")
	if err != nil || emptyUID != "" {
		t.Fatalf("expected empty uid on miss, got uid=%q err=%v", emptyUID, err)
	}
	if _, err := resolver.ResolveUserIDByOpenDingTalkID(context.Background(), dirs, "", "fake-open-err"); err == nil {
		t.Fatal("expected error when CLI exits non-zero")
	}
}

func TestExecDWSRunner_SendMessage_GroupAtOpenDingTalkIDs(t *testing.T) {
	argsLog := filepath.Join(t.TempDir(), "at-args.log")
	bin := writeFakeDWSBinary(t, `
printf '%s\n' "$*" >> "`+argsLog+`"
echo '{"ok":true,"data":{"result":{"openTaskId":"task-at-1","openConversationId":"cid-at-1"}}}'
`)
	runner := NewExecDWSRunner(bin)
	dirs, err := EnsureUserDirs(t.TempDir(), "u-at-test")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// Group chat with AtOpenDingTalkIDs -> includes --at-open-dingtalk-ids, <@id> placeholder, and --ai-tag=true
	if _, err := runner.SendMessage(ctx, dirs, SendMessageRequest{
		ConversationID:    "fake-cid-grp",
		IsGroup:           true,
		Content:           "群回复正文",
		AtOpenDingTalkIDs: []string{"fake-open-1"},
	}); err != nil {
		t.Fatalf("group at send failed: %v", err)
	}

	// 1:1 chat ignores AtOpenDingTalkIDs and stays unchanged
	if _, err := runner.SendMessage(ctx, dirs, SendMessageRequest{
		TargetOpenDingTalkID: "fake-open-1",
		IsGroup:              false,
		Content:              "单聊正文",
		AtOpenDingTalkIDs:    []string{"fake-open-1"},
	}); err != nil {
		t.Fatalf("o2o send failed: %v", err)
	}

	rawArgs, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 invocations, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "--ai-tag=true") ||
		!strings.Contains(lines[0], "--conversation-id fake-cid-grp") ||
		!strings.Contains(lines[0], "--at-open-dingtalk-ids fake-open-1") ||
		!strings.Contains(lines[0], "--content <@fake-open-1> 群回复正文") {
		t.Fatalf("unexpected group at args: %s", lines[0])
	}
	if !strings.Contains(lines[1], "--ai-tag=true") ||
		!strings.Contains(lines[1], "--open-dingtalk-id fake-open-1") ||
		strings.Contains(lines[1], "--at-open-dingtalk-ids") ||
		strings.Contains(lines[1], "<@fake-open-1>") {
		t.Fatalf("1:1 chat must stay unchanged: %s", lines[1])
	}
}
