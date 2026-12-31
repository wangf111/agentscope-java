# Bot 人设写入 sys_prompt Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 新建 Bot 不预填人设；主人在 Bot Client 确认后把人设写入 Agent `sys_prompt`，钉钉群共用同一份。

**Architecture:** 适配层负责首轮引导和权限；确认后只改 definition.`system` 并升版本。数据面继续从快照读取 `system`。新增 `save_bot_persona` 工具，不改上游 ReActAgent。

**Tech Stack:** bot-client adapter (Node test), dataplane Java tools, existing control-plane definition PATCH.

**Spec:** `docs/superpowers/specs/2026-12-30-bot-persona-sys-prompt-design.md`

## Global Constraints

- 人设是 Bot 级，Bot Client 和钉钉群共用。
- 只有主人以及 `admin` / `bot_admin` 可改人设。
- 钉钉群不采集、不修改人设。
- 权威存储是 Managed Agent `sys_prompt`。
- Fork 二开：新增文件为主，原文件最小接入。
- 不自动给历史空人设 Bot 填默认提示词。

---

### Task 1: Persona 纯函数与测试

**Files:**
- Create: `agentscope-service/bot-client/adapter/bot-persona.mjs`
- Create: `agentscope-service/bot-client/adapter/bot-persona.test.mjs`
- Modify: `agentscope-service/bot-client/package.json`

**Interfaces:**
- Produces: `isPersonaEmpty`, `canEditBotPersona`, `buildPersonaTurnPrefix`, `buildDefinitionPatch`, `PERSONA_DENY_MESSAGE`

- [ ] Write failing tests for empty persona, permission, onboarding prefix, definition patch payload
- [ ] Run `node --test adapter/bot-persona.test.mjs` and confirm fail
- [ ] Implement `bot-persona.mjs`
- [ ] Re-run tests and confirm pass

### Task 2: 保存人设与对话接入

**Files:**
- Modify: `agentscope-service/bot-client/adapter/server.mjs`
- Modify: `agentscope-service/bot-client/adapter/main-bot-tools.mjs`
- Modify: `agentscope-service/bot-client/adapter/owner-bot-train.mjs`
- Modify: `agentscope-service/aistio/internal/product/owner_bot_train.go`
- Modify: `agentscope-service/aistio/internal/product/handlers_tool_approval.go`

**Interfaces:**
- Consumes: Task 1 helpers
- Produces: `/chat` 注入内部引导；`save_bot_persona` 写入 definition

- [ ] Chat 路径在主人打开空人设 Bot 时注入引导
- [ ] `save_bot_persona` 校验权限后 PATCH definition，冲突重试一次
- [ ] 钉钉/无法解析会话返回「人设只能由主人在 Bot Client 里修改」

### Task 3: 数据面工具注册

**Files:**
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/web/contextopt/MainBotOrgTools.java`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/web/contextopt/MainBotToolMetadata.java`
- Modify: `agentscope-service/service-dataplane/src/main/java/io/agentscope/builder/web/contextopt/MainBotToolRoutingMiddleware.java`

- [ ] 注册 `save_bot_persona`
- [ ] 路由关键词加入「人设」
- [ ] 跑 adapter 测试与相关 Go 测试
