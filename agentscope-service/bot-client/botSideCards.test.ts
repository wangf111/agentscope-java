import test from "node:test";
import assert from "node:assert/strict";
import {
  buildConnectorRows,
  buildImChannelRows,
  connectorCardHint,
  connectorCardView,
  connectorChoices,
  effectiveConnectorCount,
  dwsAvatarStatus,
  groupDisplayName,
  manageView,
} from "./src/botSideCards.ts";

test("connector count includes effective global/personal connectors and legacy configs", () => {
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [
      { connectorId: "g1", displayName: "企业检索", scope: "org", enabled: true },
      { connectorId: "p1", displayName: "我的笔记", scope: "personal", enabled: true, lastTestStatus: "error", lastTestMessage: "timeout" },
    ],
    bindings: [{ bindingId: "b1", serverName: "legacy-bot", enabled: false }],
    mcpServers: [{ name: "manual-mcp", url: "https://example.test/mcp" }],
  });
  assert.equal(rows.length, 4);
  assert.deepEqual(rows.map((r) => r.sourceLabel), ["全局", "个人", "Bot 专属", "Bot 专属"]);
  assert.deepEqual(rows.map((r) => r.legacy), [false, false, true, true]);
  assert.equal(rows[1].status, "异常");
  assert.equal(rows[2].status, "停用");
  assert.equal(rows[3].status, "启用");
});

test("zero connectors produces an empty list", () => {
  assert.deepEqual(buildConnectorRows({ effectiveGlobalConnectors: [], bindings: [], mcpServers: [] }), []);
});

test("allowlist can keep exactly one connector and disables save when none are selected", () => {
  const one = manageView({ canManage: true, open: true, choiceCount: 3, draftMode: "allowlist", selectedCount: 1 });
  assert.equal(one.showSave, true);
  assert.equal(one.saveDisabled, false);
  assert.equal(one.emptySelectionHint, false);

  const none = manageView({ canManage: true, open: true, choiceCount: 3, draftMode: "allowlist", selectedCount: 0 });
  assert.equal(none.showSave, true);
  assert.equal(none.saveDisabled, true);
  assert.equal(none.emptySelectionHint, true);
});

test("manage stays hidden without permission, and shows only a note when there are no choices", () => {
  assert.equal(manageView({ canManage: false, open: false, choiceCount: 2, draftMode: "inherit_all", selectedCount: 0 }).showManageButton, false);
  const closed = manageView({ canManage: true, open: false, choiceCount: 2, draftMode: "inherit_all", selectedCount: 0 });
  assert.equal(closed.showManageButton, true);
  assert.equal(closed.showSave, false);
  const empty = manageView({ canManage: true, open: true, choiceCount: 0, draftMode: "inherit_all", selectedCount: 0 });
  assert.equal(empty.noChoices, true);
  assert.equal(empty.showSave, false);
  assert.equal(empty.showSwitchBack, false);
  assert.equal(connectorChoices([]).length, 0);
});

test("IM rows list default robot, group routes for this bot, and personal DWS avatar", () => {
  const rows = buildImChannelRows({
    agentId: "bot-a",
    channels: [
      {
        channel_id: "ding-main",
        default_agent_id: "bot-a",
        disabled: false,
        properties: { groupBindings: { cidABCDEF123456: "bot-a", cidOTHER: "bot-b" } },
      },
      {
        channel_id: "ding-off",
        default_agent_id: "bot-b",
        disabled: true,
        properties: { groupBindings: { cidZZZZZZ999999: "bot-a" } },
      },
    ],
    groupTargets: [{ name: "研发群", openConversationId: "cidABCDEF123456" }],
    dwsAccount: { status: "paused", emergencyStopped: false, displayName: "我的分身" },
    dwsRoutes: [
      { id: "r1", name: "下班托管", enabled: true, targetAgentId: "bot-a" },
      { id: "r2", name: "别人的", enabled: true, targetAgentId: "bot-b" },
    ],
  });
  assert.equal(rows.length, 4);
  assert.deepEqual(rows.map((r) => r.typeLabel), ["钉钉机器人", "群路由", "群路由", "个人钉钉分身"]);
  assert.equal(rows[0].name, "ding-main");
  assert.equal(rows[0].status, "运行中");
  assert.equal(rows[1].name, "研发群");
  assert.equal(rows[2].name, "群 ···999999");
  assert.equal(rows[2].title, "cidZZZZZZ999999");
  assert.equal(rows[2].status, "已停用");
  assert.equal(rows[3].status, "已暂停");
  assert.equal(rows[3].readonly, true);
});

test("paused or emergency-stopped personal avatar is never shown as running", () => {
  assert.equal(dwsAvatarStatus({ status: "paused" }, { enabled: true }), "已暂停");
  assert.equal(dwsAvatarStatus({ status: "connected", emergencyStopped: true }, { enabled: true }), "已暂停");
  assert.equal(dwsAvatarStatus({ status: "connected" }, { enabled: false }), "已停用");
  assert.equal(dwsAvatarStatus({ status: "connected" }, { enabled: true }), "运行中");
  assert.equal(groupDisplayName("cidSHORT", []).name, "群 ···dSHORT");
});

test("IM count is zero when nothing is bound to this bot", () => {
  const rows = buildImChannelRows({
    agentId: "bot-a",
    channels: [{ channel_id: "ding", default_agent_id: "bot-b", disabled: false, properties: { groupBindings: { g1: "bot-c" } } }],
    dwsAccount: { status: "connected" },
    dwsRoutes: [{ id: "r", name: "x", enabled: true, targetAgentId: "bot-b" }],
  });
  assert.equal(rows.length, 0);
});

test("disabled legacy binding is listed as 停用 but not counted in the title", () => {
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [
      { connectorId: "g1", displayName: "QA企业知识库", scope: "org", enabled: true },
      { connectorId: "g2", displayName: "QA企业搜索", scope: "org", enabled: true },
      { connectorId: "g3", displayName: "QA企业文档检索", scope: "org", enabled: true },
    ],
    bindings: [{ bindingId: "b1", serverName: "qa-legacy-binding", enabled: false }],
    mcpServers: [{ name: "qa-legacy-manual", url: "https://example.test/mcp" }],
  });
  assert.equal(rows.length, 5);
  assert.equal(rows[3].status, "停用");
  assert.equal(rows[3].effective, false);
  assert.equal(effectiveConnectorCount(rows), 4);
  assert.equal(connectorCardView(rows).titleCount, 4);
  assert.equal(connectorCardView(rows).showZeroState, false);
});

test("disabled legacy manual MCP is not counted; manual MCP without URL is still loaded and counted", () => {
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [{ connectorId: "g1", displayName: "企业检索", scope: "org", enabled: true }],
    bindings: [],
    mcpServers: [
      { name: "off-manual", url: "https://example.test/mcp", enabled: false },
      { name: "no-url-manual", url: "" },
    ],
  });
  assert.equal(rows[1].status, "停用");
  assert.equal(rows[1].effective, false);
  assert.equal(rows[2].status, "异常");
  assert.equal(rows[2].effective, true);
  assert.equal(effectiveConnectorCount(rows), 2);
});

test("abnormal states follow runtime: test error still counts, disabled connector never counts", () => {
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [
      { connectorId: "g1", displayName: "测试失败", scope: "org", enabled: true, lastTestStatus: "error", lastTestMessage: "timeout" },
      { connectorId: "p1", displayName: "个人失败", scope: "personal", enabled: true, lastTestStatus: "failed" },
      { connectorId: "g2", displayName: "未测试", scope: "org", enabled: true, lastTestStatus: "" },
      { connectorId: "g3", displayName: "已停用", scope: "org", enabled: false },
    ],
    bindings: [{ bindingId: "b1", serverName: "legacy-on", enabled: true }],
    mcpServers: [],
  });
  assert.deepEqual(rows.map((r) => r.status), ["异常", "异常", "启用", "停用", "启用"]);
  assert.deepEqual(rows.map((r) => r.effective), [true, true, true, false, true]);
  assert.equal(effectiveConnectorCount(rows), 4);
});

test("allowlist result from policy is counted as returned; title and list share the same count", () => {
  // policy 接口在 allowlist 模式下只返回白名单内且启用的连接器
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [{ connectorId: "g2", displayName: "QA企业搜索", scope: "org", enabled: true }],
    bindings: [{ bindingId: "b1", serverName: "legacy-off", enabled: false }],
    mcpServers: [],
  });
  const view = connectorCardView(rows);
  assert.equal(view.titleCount, 1);
  assert.equal(view.showList, true);
  assert.equal(view.showZeroState, false);
});

test("all disabled shows the zero state while disabled legacy rows stay visible", () => {
  const rows = buildConnectorRows({
    effectiveGlobalConnectors: [],
    bindings: [{ bindingId: "b1", serverName: "qa-legacy-binding", enabled: false }],
    mcpServers: [{ name: "off-manual", url: "https://example.test/mcp", enabled: false }],
  });
  const view = connectorCardView(rows);
  assert.equal(view.titleCount, 0);
  assert.equal(view.showZeroState, true);
  assert.equal(view.showList, true);

  const empty = connectorCardView(buildConnectorRows({ effectiveGlobalConnectors: [], bindings: [], mcpServers: [] }));
  assert.deepEqual(empty, { titleCount: 0, showZeroState: true, showList: false });
});

test("connector hint for public Bot uses only enterprise public connectors", () => {
  assert.equal(
    connectorCardHint({ policy: { isPublicBot: true }, agentId: "public-bot", primaryBotId: "main-bot" }),
    "只使用企业公共连接器。",
  );
  // The policy remains authoritative even if the Bot is marked as a primary Bot.
  assert.equal(
    connectorCardHint({
      policy: { isPublicBot: true },
      agentId: "public-bot",
      primaryBotId: "public-bot",
      detail: { agent_id: "public-bot", profile: { is_personal_primary: true } },
    }),
    "只使用企业公共连接器。",
  );
});

test("connector hint for private Bot mentions enterprise and creator personal connectors", () => {
  assert.equal(
    connectorCardHint({
      policy: { isPublicBot: false },
      agentId: "private-bot",
      primaryBotId: "main-bot",
      detail: { agent_id: "private-bot", profile: { is_personal_primary: false } },
    }),
    "可使用企业连接器和创建人本人的个人连接器。",
  );
  // Ignore stale details from the previously opened personal main Bot.
  assert.equal(
    connectorCardHint({
      policy: { isPublicBot: false },
      agentId: "private-bot",
      primaryBotId: "main-bot",
      detail: { agent_id: "main-bot", profile: { is_personal_primary: true } },
    }),
    "可使用企业连接器和创建人本人的个人连接器。",
  );
});

test("connector hint for personal main Bot mentions the user's personal connectors", () => {
  assert.equal(
    connectorCardHint({ policy: { isPublicBot: false }, agentId: "main-bot", primaryBotId: "main-bot" }),
    "可使用企业连接器和你的个人连接器。",
  );
  for (const flag of [true, "true"]) {
    assert.equal(
      connectorCardHint({
        policy: { isPublicBot: false },
        agentId: "main-bot",
        detail: { agent_id: "main-bot", profile: { is_personal_primary: flag } },
      }),
      "可使用企业连接器和你的个人连接器。",
    );
  }
});

test("connector hint is empty when policy is unavailable", () => {
  assert.equal(connectorCardHint({ policy: null, agentId: "private-bot" }), "");
});
