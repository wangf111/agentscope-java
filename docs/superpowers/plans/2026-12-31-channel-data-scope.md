# 钉钉通道数据范围 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 每个钉钉通道可配置「公共」或「按对话人」数据范围，运行时按该模式取连接器和资料。

**Architecture:** 通道 `properties.dataScopeMode` 是唯一开关。控制面在通道接入和连接器 runtime 两处读取该字段。数据面继续传 `X-Aistio-Caller-User`，并新增通道模式头。已有通道缺省该字段时保持旧行为。

**Tech Stack:** aistio Go 控制面、dataplane Java、bot-client React。

**Spec:** `docs/superpowers/specs/2026-12-31-channel-data-scope-design.md`

## Global Constraints

- 开关放在每个钉钉通道上，不放在 Bot 上。
- 「按对话人」未绑定必须先绑定，不降级成公共数据。
- 群聊按当前发言人识别。
- Bot Client 主人对话不受通道模式影响。
- 已有通道无该字段时保持现在的行为。
- 新建通道默认 `caller`。
- 公共模式不得用主人个人 PAT 给所有人代查。
- Fork 二开：新增文件为主，原文件最小接入。
- 不提交，除非用户明确要求。
- 不部署测试或生产环境。

## File Structure

- Create: `agentscope-service/aistio/internal/product/channel_data_scope.go` — 解析/默认 `dataScopeMode`，判断接入是否放行
- Create: `agentscope-service/aistio/internal/product/channel_data_scope_test.go` — 纯函数测试
- Modify: `agentscope-service/aistio/internal/product/handlers_channels.go` — 规范化属性、新建默认 `caller`
- Modify: `agentscope-service/aistio/internal/product/channel_work_api.go` — 按模式决定未绑定是否可聊
- Modify: `agentscope-service/aistio/internal/product/handlers_connectors.go` — runtime 读取模式头
- Modify: `agentscope-service/aistio/internal/product/handlers_global_connectors.go` — 按模式选择个人连接器主人
- Modify: `agentscope-service/aistio/internal/product/handlers_internal.go` — session resolve 返回 `dataScopeMode`
- Modify: `agentscope-service/service-dataplane/.../SessionResolveResult.java` — 接收 `dataScopeMode`
- Modify: `agentscope-service/service-dataplane/.../ControlPlaneClient.java` — 转发模式头
- Modify: `agentscope-service/service-dataplane/.../RuntimeConnectorSupport.java` 与 `HarnessAgentBuildService.java` — 把模式传给 runtime
- Modify: `agentscope-service/bot-client/src/ChannelEditorModal.tsx`、`ChannelCenterView.tsx` — 配置界面

---

### Task 1: 解析 dataScopeMode

**Files:**
- Create: `agentscope-service/aistio/internal/product/channel_data_scope.go`
- Create: `agentscope-service/aistio/internal/product/channel_data_scope_test.go`
- Modify: `agentscope-service/aistio/internal/product/handlers_channels.go`

**Interfaces:**
- Produces: `normalizeDataScopeMode(props map[string]any, isCreate bool) string` 返回 `shared`、`caller` 或 `legacy`
- Produces: `channelDataScopeMode(props map[string]any) string`

- [ ] **Step 1: Write the failing test**

```go
func TestNormalizeDataScopeMode(t *testing.T) {
	if got := normalizeDataScopeMode(map[string]any{}, true); got != "caller" {
		t.Fatalf("create default = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{}, false); got != "legacy" {
		t.Fatalf("existing missing = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{"data_scope_mode": "shared"}, false); got != "shared" {
		t.Fatalf("snake shared = %q", got)
	}
	if got := normalizeDataScopeMode(map[string]any{"dataScopeMode": "nope"}, false); got != "legacy" {
		t.Fatalf("invalid = %q", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/product -run TestNormalizeDataScopeMode -count=1`
Expected: FAIL with `normalizeDataScopeMode` undefined

- [ ] **Step 3: Write minimal implementation**

在 `channel_data_scope.go` 实现：

```go
func normalizeDataScopeMode(props map[string]any, isCreate bool) string {
	raw := strings.TrimSpace(fmt.Sprint(firstProp(props, "dataScopeMode", "data_scope_mode")))
	switch strings.ToLower(raw) {
	case "shared", "caller":
		return strings.ToLower(raw)
	}
	if isCreate {
		return "caller"
	}
	return "legacy"
}
```

`normalizeDingTalkProperties` 写入 `dataScopeMode`。`createChannel` 对新建通道调用 `isCreate=true`。

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/product -run TestNormalizeDataScopeMode -count=1`
Expected: PASS

---

### Task 2: 通道接入按模式放行

**Files:**
- Modify: `agentscope-service/aistio/internal/product/channel_data_scope.go`
- Modify: `agentscope-service/aistio/internal/product/channel_work_api.go`
- Modify: `agentscope-service/aistio/internal/product/handlers_channels.go`
- Test: `agentscope-service/aistio/internal/product/channel_data_scope_test.go`

**Interfaces:**
- Consumes: `channelDataScopeMode`
- Produces: `allowUnboundChat(mode string, props map[string]any, isGroup bool) bool`
- Produces: `callerModeRequiresBind(mode, callerUID string) bool`

- [ ] **Step 1: Write the failing test**

```go
func TestAllowUnboundChatByMode(t *testing.T) {
	if !allowUnboundChat("shared", map[string]any{}, false) {
		t.Fatal("shared DM should allow unbound")
	}
	if allowUnboundChat("caller", map[string]any{"allowUnboundDm": true}, false) {
		t.Fatal("caller DM must require bind")
	}
	if allowUnboundChat("legacy", map[string]any{}, false) {
		t.Fatal("legacy without flag stays closed")
	}
	if !callerModeRequiresBind("caller", "") {
		t.Fatal("caller unbound requires bind")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/product -run TestAllowUnboundChatByMode -count=1`
Expected: FAIL

- [ ] **Step 3: Write minimal implementation**

`channel_work_api.go` 未绑定分支：

- `shared`：允许进入聊天，不再要求公共空间
- `caller`：回复「请先在控制台 Channel 页面生成绑定码，并私聊机器人完成账号绑定。」
- `legacy`：保持现有 `allowUnboundDm` / `allowUnboundGroup` 与公共空间限制

`validateUnboundChannelPolicy`：`dataScopeMode=shared` 时允许个人通道开启未绑定聊天。

- [ ] **Step 4: Run tests**

Run: `go test ./internal/product -run "TestAllowUnboundChatByMode|TestNormalizeDataScopeMode" -count=1`
Expected: PASS

---

### Task 3: 运行时按模式注入连接器

**Files:**
- Modify: `agentscope-service/aistio/internal/product/handlers_global_connectors.go`
- Modify: `agentscope-service/aistio/internal/product/handlers_connectors.go`
- Modify: `agentscope-service/aistio/internal/product/private_bot_caller_connectors_test.go`
- Test: `agentscope-service/aistio/internal/product/channel_data_scope_test.go`

**Interfaces:**
- Consumes: `channelDataScopeMode`
- Produces: `resolveRuntimeConnectorsForScope(ctx, ownerID, agentID, callerUserID, dataScopeMode string)`
- Header: `X-Aistio-Data-Scope-Mode`

- [ ] **Step 1: Write the failing test**

```go
func TestPersonalOwnerForScope(t *testing.T) {
	if got := personalOwnerForScope("shared", "owner", "caller-a"); got != "" {
		t.Fatalf("shared must not inject personal, got %q", got)
	}
	if got := personalOwnerForScope("caller", "owner", "caller-a"); got != "caller-a" {
		t.Fatalf("caller mode uses speaker, got %q", got)
	}
	if got := personalOwnerForScope("caller", "owner", ""); got != "" {
		t.Fatalf("caller unbound injects nobody, got %q", got)
	}
	if got := personalOwnerForScope("legacy", "owner", "owner"); got != "owner" {
		t.Fatalf("legacy owner keeps personal, got %q", got)
	}
	if got := personalOwnerForScope("legacy", "owner", "caller-a"); got != "" {
		t.Fatalf("legacy other caller gets none, got %q", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/product -run TestPersonalOwnerForScope -count=1`
Expected: FAIL

- [ ] **Step 3: Write minimal implementation**

```go
func personalOwnerForScope(mode, botOwner, caller string) string {
	switch mode {
	case "shared":
		return ""
	case "caller":
		if isValidHumanCaller(caller) {
			return caller
		}
		return ""
	default:
		if caller == "" || caller == botOwner {
			return botOwner
		}
		return ""
	}
}
```

`loadCandidateGlobalConnectorsForBot` 增加 `dataScopeMode` 参数。runtime handler 读取 `X-Aistio-Data-Scope-Mode`。无该头时走 `legacy`，保证 Bot Client 不受影响。

公共模式仍注入该 Bot 的 `bot_binding` 和 org 连接器。个人 PAT 连接器不注入。

- [ ] **Step 4: Run tests**

Run: `go test ./internal/product -run "TestPersonalOwnerForScope|TestPrivateBotCaller" -count=1`
Expected: PASS

---

### Task 4: 数据面转发通道模式

**Files:**
- Modify: `agentscope-service/aistio/internal/product/handlers_internal.go`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/control/SessionResolveResult.java`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/control/ControlPlaneClient.java`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/web/catalog/RuntimeConnectorSupport.java`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/web/catalog/HarnessAgentBuildService.java`
- Test: `agentscope-service/service-dataplane/src/test/java/io/agentscope/builder/web/catalog/PrivateBotCallerCacheTest.java`

**Interfaces:**
- Session resolve 增加 `dataScopeMode`
- Header: `X-Aistio-Data-Scope-Mode`
- Bot Client / 非通道会话不传该头

- [ ] **Step 1: Write the failing test**

在 `PrivateBotCallerCacheTest` 增加：resolve 结果带 `dataScopeMode=caller` 时，`fetchAgentConnectorsRuntime` 收到该模式。

- [ ] **Step 2: Run test to verify it fails**

Run: `mvn -pl service-dataplane -Dtest=PrivateBotCallerCacheTest test`
Expected: FAIL

- [ ] **Step 3: Write minimal implementation**

`resolveSessionCallerUserID` 旁新增 `resolveSessionDataScopeMode(sess)`：从 `verified-channel:` / `unbound-channel:` / `channel:` external key 取出 channelId，读通道 properties。

`SessionResolveResult` 增加 `dataScopeMode`。`fetchAgentConnectorsRuntime` 增加 mode 参数并设置头。非通道会话 mode 为空。

- [ ] **Step 4: Run test to verify it passes**

Run: `mvn -pl service-dataplane -Dtest=PrivateBotCallerCacheTest test`
Expected: PASS

---

### Task 5: 通道编辑界面

**Files:**
- Modify: `agentscope-service/bot-client/src/ChannelEditorModal.tsx`
- Modify: `agentscope-service/bot-client/src/ChannelCenterView.tsx`
- Test: `agentscope-service/bot-client/channelWizard.test.ts` 如需补默认值

**Interfaces:**
- `ChannelFormState.dataScopeMode: "shared" | "caller" | ""`
- 新建默认 `caller`
- 编辑已有且无字段时显示「保持当前规则」，保存时不写该字段，除非用户改选

- [ ] **Step 1: Add the two radios in 更多设置**

文案：

- 公共：所有人共用这个 Bot 的公开资料
- 按对话人：按当前发言人的权限查数

- [ ] **Step 2: Save and reload**

`saveChannel` 写入 `properties.dataScopeMode`。`startEditChannel` 回填。新建 `emptyChannelForm` 默认 `caller`。

- [ ] **Step 3: Verify in browser**

打开 `http://localhost:52774/`，进入通道中心，新建/编辑通道，确认两个选项可见、可保存。

---

### Task 6: 回归

- [ ] Run: `go test ./internal/product -count=1`
- [ ] Run: `mvn -pl service-dataplane -Dtest=PrivateBotCallerCacheTest test`
- [ ] 本地如需验证 runtime，先征得用户同意再重建 control/data 容器
