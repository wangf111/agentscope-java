import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  buildCronAutomationBody,
  buildPlaceholderDingtalkProperties,
  buildDingtalkCreateProperties,
  buildDingtalkUpdateProperties,
  forcedDisabled,
  channelsForAgent,
  forwardedDefaultAgentId,
  filterSchedulesByAgent,
  mapAutomationRun,
  mapChannel,
  mapSchedule,
  mergeMcpServers,
  mergeToolsWithMcp,
  redactSecretsDeep,
  buildConnectorBindingPayload,
  sanitizeConnectorBindingResponse,
  SECRET_MASK,
} from "./plaza-config.mjs";

describe("mapSchedule + filter", () => {
  it("maps cron trigger and assigneeRef", () => {
    const mapped = mapSchedule({
      id: "a1",
      name: "daily",
      enabled: true,
      execution: { assigneeRef: "bot-a" },
      triggers: [{ type: "cron", schedule: "0 9 * * 1-5", timezone: "Asia/Shanghai" }],
    });
    assert.equal(mapped.agent_id, "bot-a");
    assert.equal(mapped.data.cron_expression, "0 9 * * 1-5");
    assert.equal(mapped.data.timezone, "Asia/Shanghai");
  });

  it("maps list summary assignee field", () => {
    const mapped = mapSchedule({
      id: "a2",
      name: "summary",
      enabled: true,
      assignee: "bot-b",
      triggers: null,
    });
    assert.equal(mapped.agent_id, "bot-b");
  });

  it("filters by assigneeRef", () => {
    const items = [
      mapSchedule({ id: "1", name: "x", execution: { assigneeRef: "bot-a" }, triggers: [] }),
      mapSchedule({ id: "2", name: "y", execution: { assigneeRef: "bot-b" }, triggers: [] }),
    ];
    assert.deepEqual(
      filterSchedulesByAgent(items, "bot-a").map((i) => i.id),
      ["1"],
    );
  });
});

describe("MCP merge helpers", () => {
  it("validates and replaces mcp servers", () => {
    const servers = mergeMcpServers([], [
      { name: "demo-mcp", url: "https://example.com/sse", headers: { Authorization: "Bearer PLACEHOLDER_TOKEN" } },
    ]);
    assert.equal(servers.length, 1);
    assert.equal(servers[0].name, "demo-mcp");
  });

  it("rejects bad names and urls", () => {
    assert.throws(() => mergeMcpServers([], [{ name: "bad name", url: "https://x" }]));
    assert.throws(() => mergeMcpServers([], [{ name: "ok", url: "ftp://x" }]));
  });

  it("preserves non-mcp tools and syncs mcp_toolset", () => {
    const tools = mergeToolsWithMcp(
      [
        { type: "builtin", name: "search" },
        { type: "mcp_toolset", mcpServerName: "old", defaultConfig: { enabled: true } },
      ],
      [{ name: "demo-mcp", url: "https://example.com" }],
    );
    assert.equal(tools.some((t) => t.type === "builtin"), true);
    assert.equal(tools.filter((t) => t.type === "mcp_toolset").length, 1);
    assert.equal(tools.find((t) => t.type === "mcp_toolset").mcpServerName, "demo-mcp");
  });
});

describe("channels + redact", () => {
  it("builds placeholder dingtalk properties", () => {
    const props = buildPlaceholderDingtalkProperties();
    assert.equal(props.appKey, "PLACEHOLDER_APP_KEY");
    assert.equal(props.appSecret, "PLACEHOLDER_APP_SECRET");
  });

  it("filters channels by default agent", () => {
    const items = channelsForAgent(
      [
        mapChannel({ channelId: "c1", type: "dingtalk", disabled: true, defaultAgentId: "bot-a", properties: {} }),
        mapChannel({ channelId: "c2", type: "dingtalk", disabled: true, defaultAgentId: "bot-b", properties: {} }),
      ],
      "bot-a",
    );
    assert.equal(items.length, 1);
    assert.equal(items[0].channel_id, "c1");
    assert.equal(items[0].disabled, true);
  });

  it("redacts secret-looking fields", () => {
    const redacted = redactSecretsDeep({
      appSecret: "real-secret",
      Authorization: "Bearer real-token",
      nested: { api_key: "abc", keep: "ok" },
    });
    assert.equal(redacted.appSecret, "********");
    assert.equal(redacted.Authorization, "********");
    assert.equal(redacted.nested.api_key, "********");
    assert.equal(redacted.nested.keep, "ok");
  });

  it("maps automation run", () => {
    const run = mapAutomationRun({
      id: "r1",
      status: "completed",
      source: "manual",
      createdAt: "2026-01-01T00:00:00Z",
      output: { text: "ok" },
    });
    assert.equal(run.status, "completed");
    assert.match(run.output, /ok/);
  });

  it("buildCronAutomationBody sets assigneeRef and cron", () => {
    const body = buildCronAutomationBody({
      tenant: "default",
      namespace: "default",
      name: "t",
      agentId: "bot-a",
      cronExpression: "0 9 * * *",
      timezone: "Asia/Shanghai",
      enabled: false,
    });
    assert.equal(body.enabled, false);
    assert.equal(body.execution.assigneeRef, "bot-a");
    assert.equal(body.triggers[0].schedule, "0 9 * * *");
  });
});

describe("channel unbind forwarding", () => {
  it("forwards empty string when unbind sends null", () => {
    assert.equal(forwardedDefaultAgentId(null, "bot-a"), "");
  });

  it("forwards empty string when unbind sends empty string", () => {
    assert.equal(forwardedDefaultAgentId("", "bot-a"), "");
  });

  it("keeps current binding when default_agent_id is omitted", () => {
    assert.equal(forwardedDefaultAgentId(undefined, "bot-a"), "bot-a");
  });

  it("forwards an explicit new default agent", () => {
    assert.equal(forwardedDefaultAgentId("bot-b", "bot-a"), "bot-b");
  });
});

describe("dingtalk credential save stays disabled", () => {
  it("keeps submitted credentials and does not replace the secret with a placeholder", () => {
    const submitted = {
      properties: {
        appKey: ["local", "fake", "key"].join("-"),
        appSecret: ["local", "fake", "secret"].join("-"),
        robotCode: ["local", "fake", "robot"].join("-"),
      },
    };
    const props = buildDingtalkCreateProperties(submitted);
    assert.equal(props.appKey === submitted.properties.appKey, true);
    assert.equal(props.appSecret === submitted.properties.appSecret, true);
    assert.equal(props.robotCode === submitted.properties.robotCode, true);
    assert.equal(props.appSecret === "PLACEHOLDER_APP_SECRET", false);
    assert.equal(forcedDisabled(), true);
  });

  it("rejects a create that has no credentials instead of writing placeholders", () => {
    assert.throws(() => buildDingtalkCreateProperties({}), /请填写/);
  });

  it("omits blank fields and the mask so an update keeps stored credentials", () => {
    const next = buildDingtalkUpdateProperties({
      properties: { appKey: "", appSecret: "********", robotCode: "" },
      disabled: false,
    });
    assert.equal(next, undefined);
    assert.equal(forcedDisabled(), true);
  });

  it("forwards only the credential fields that were changed", () => {
    const changed = ["local", "fake", "robot", "next"].join("-");
    const next = buildDingtalkUpdateProperties({
      properties: { appSecret: "********", robotCode: changed },
    });
    assert.equal(next.robotCode === changed, true);
    assert.equal(Object.prototype.hasOwnProperty.call(next, "appSecret"), false);
    assert.equal(Object.prototype.hasOwnProperty.call(next, "appKey"), false);
  });

  it("defaults robotCode to appKey on create when robotCode is omitted or blank", () => {
    const appKey = ["local", "fake", "appkey"].join("-");
    const appSecret = ["local", "fake", "secret"].join("-");
    const omitted = buildDingtalkCreateProperties({ properties: { appKey, appSecret } });
    assert.equal(omitted.robotCode, appKey);
    const blank = buildDingtalkCreateProperties({ properties: { appKey, appSecret, robotCode: "   " } });
    assert.equal(blank.robotCode, appKey);
  });

  it("restores robotCode to appKey on update when robot_code_same_as_app_key is true", () => {
    const currentAppKey = ["local", "fake", "existing", "ak"].join("-");
    const nextFromCurrent = buildDingtalkUpdateProperties(
      { robot_code_same_as_app_key: true, properties: {} },
      { appKey: currentAppKey },
    );
    assert.equal(nextFromCurrent.robotCode, currentAppKey);
    assert.equal(nextFromCurrent.robotCodeSameAsAppKey, true);

    const newAppKey = ["local", "fake", "new", "ak"].join("-");
    const nextFromNew = buildDingtalkUpdateProperties(
      { robot_code_same_as_app_key: true, properties: { appKey: newAppKey } },
      { appKey: currentAppKey },
    );
    assert.equal(nextFromNew.robotCode, newAppKey);
  });
});

it("buildDingtalkCreateProperties supports allowUnboundDm default false and explicit true", () => {
  const def = buildDingtalkCreateProperties({
    properties: { appKey: "k-def", appSecret: "s-def" },
  });
  assert.equal(def.allowUnboundDm, false);

  const camel = buildDingtalkCreateProperties({
    properties: { appKey: "k-on", appSecret: "s-on", allowUnboundDm: true },
  });
  assert.equal(camel.allowUnboundDm, true);

  const snake = buildDingtalkCreateProperties({
    allow_unbound_dm: true,
    properties: { appKey: "k-sn", appSecret: "s-sn" },
  });
  assert.equal(snake.allowUnboundDm, true);
});

it("buildDingtalkUpdateProperties toggles allowUnboundDm alone while keeping forcedDisabled true", () => {
  const on = buildDingtalkUpdateProperties({
    properties: { allowUnboundDm: true },
    disabled: false,
  });
  assert.deepEqual(on, { allowUnboundDm: true });
  assert.equal(forcedDisabled(), true);

  const off = buildDingtalkUpdateProperties({
    allow_unbound_dm: false,
  });
  assert.deepEqual(off, { allowUnboundDm: false });
});

it("redactSecretsDeep preserves boolean allowUnboundDm while masking secrets", () => {
  const out = redactSecretsDeep({
    channel_id: "dingtalk-pub-1",
    properties: {
      appKey: "raw-ak",
      appSecret: "raw-as",
      robotCode: "raw-rc",
      allowUnboundDm: true,
    },
  });
  assert.equal(out.properties.allowUnboundDm, true);
  assert.equal(out.properties.appSecret, "********");
  assert.equal(out.properties.appKey, "********");
  assert.equal(out.properties.robotCode, "********");
});

it("mergeMcpServers preserves existing header value when incoming value is mask", () => {
  const current = [{ name: "m1", url: "https://a.example.com/mcp", headers: { Authorization: "Bearer real-token" } }];
  const next = [{ name: "m1", url: "https://a.example.com/mcp", headers: { Authorization: SECRET_MASK, "X-New": "1" } }];
  const merged = mergeMcpServers(current, next);
  assert.equal(merged[0].headers.Authorization, "Bearer real-token");
  assert.equal(merged[0].headers["X-New"], "1");
});

it("buildConnectorBindingPayload strips blank/mask secrets and sanitizeConnectorBindingResponse masks secrets", () => {
  const payload = buildConnectorBindingPayload({
    templateId: "github-mcp",
    serverName: "gh-1",
    enabled: false,
    params: { baseUrl: "https://x.test" },
    secrets: { token: SECRET_MASK, emptyKey: "" },
  });
  assert.deepEqual(payload.secrets, {});
  assert.equal(payload.enabled, false);

  const sanitized = sanitizeConnectorBindingResponse({
    bindingId: "bcb_1",
    enabled: true,
    params: { baseUrl: "https://x.test" },
    secrets: { token: "raw-should-never-leak", optional: "" },
  });
  assert.equal(sanitized.secrets.token, SECRET_MASK);
  assert.equal(sanitized.secrets.optional, "");
});

it("buildDingtalkCreateProperties defaults and forwards progressFeedback fields", () => {
  const def = buildDingtalkCreateProperties({
    properties: { appKey: "ak-1", appSecret: "as-1" },
  });
  assert.equal(def.progressFeedback, "card");
  assert.equal(def.showThinkingSummary, true);
  assert.equal(def.thinkingSummaryMaxChars, 600);
  assert.equal(def.aiCardContentKey, "content");

  const card = buildDingtalkCreateProperties({
    properties: {
      appKey: "ak-2",
      appSecret: "as-2",
      progressFeedback: "card",
      showThinkingSummary: false,
      thinkingSummaryMaxChars: 800,
      aiCardTemplateId: "tpl-1.schema",
      aiCardContentKey: "md",
    },
  });
  assert.equal(card.progressFeedback, "card");
  assert.equal(card.showThinkingSummary, false);
  assert.equal(card.thinkingSummaryMaxChars, 800);
  assert.equal(card.aiCardTemplateId, "tpl-1.schema");
  assert.equal(card.aiCardContentKey, "md");
});

it("buildDingtalkUpdateProperties forwards progress config without requiring credentials", () => {
  const patch = buildDingtalkUpdateProperties({
    properties: {
      progressFeedback: "card",
      showThinkingSummary: true,
      thinkingSummaryMaxChars: 450,
      aiCardTemplateId: "tpl-2.schema",
      aiCardContentKey: "content",
    },
  });
  assert.deepEqual(patch, {
    progressFeedback: "card",
    showThinkingSummary: true,
    thinkingSummaryMaxChars: 450,
    aiCardTemplateId: "tpl-2.schema",
    aiCardContentKey: "content",
  });
});

it("buildDingtalkUpdateProperties keeps channel name and description for readback", () => {
  const stored = { appKey: "k", description: "旧说明", name: "旧名称" };
  const patch = buildDingtalkUpdateProperties({
    name: "新名称",
    properties: { ...stored, description: "新说明" },
  }, stored);
  assert.equal(patch.name, "新名称");
  assert.equal(patch.description, "新说明");
  const after = { ...stored, ...patch };
  assert.equal(after.name, "新名称");
  assert.equal(after.description, "新说明");
  const onlyDesc = buildDingtalkUpdateProperties({ description: "仅说明" }, stored);
  assert.equal(onlyDesc.description, "仅说明");
  assert.equal(onlyDesc.name, undefined);
});
