import test from "node:test";
import assert from "node:assert/strict";
import {
  buildConnectorRows,
  buildImChannelRows,
  connectorChoices,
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
