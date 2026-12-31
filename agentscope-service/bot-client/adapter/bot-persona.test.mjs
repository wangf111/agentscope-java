import test from "node:test";
import assert from "node:assert/strict";
import {
  PERSONA_DENY_MESSAGE,
  buildDefinitionPatch,
  buildPersonaTurnPrefix,
  canEditBotPersona,
  isPersonaEmpty,
  saveBotPersona,
  visiblePersonaUserText,
} from "./bot-persona.mjs";

test("empty persona treats blank and whitespace as unset", () => {
  assert.equal(isPersonaEmpty(""), true);
  assert.equal(isPersonaEmpty("   "), true);
  assert.equal(isPersonaEmpty(null), true);
  assert.equal(isPersonaEmpty("你是答疑助手"), false);
});

test("owner and admin can edit persona, visitors cannot", () => {
  const owner = { id: "u-owner", enterprise_roles: ["member"] };
  const admin = { id: "u-admin", enterprise_roles: ["admin"] };
  const botAdmin = { id: "u-bot-admin", enterprise_roles: ["bot_admin"] };
  const visitor = { id: "u-visitor", enterprise_roles: ["member"] };
  assert.equal(canEditBotPersona({ user: owner, ownerId: "u-owner" }), true);
  assert.equal(canEditBotPersona({ user: admin, ownerId: "u-owner" }), true);
  assert.equal(canEditBotPersona({ user: botAdmin, ownerId: "u-owner" }), true);
  assert.equal(canEditBotPersona({ user: visitor, ownerId: "u-owner" }), false);
});

test("owner opening empty persona bot gets hidden onboarding prefix", () => {
  const prefix = buildPersonaTurnPrefix({
    canEdit: true,
    personaEmpty: true,
    botName: "答疑bot",
    channel: "bot-client",
  });
  assert.match(prefix, /\[\[BOT_PERSONA_SETUP\]\]/);
  assert.match(prefix, /负责什么/);
  assert.match(prefix, /save_bot_persona/);
  assert.doesNotMatch(prefix, /\[\[\/BOT_PERSONA_SETUP\]\][\s\S]*用户消息/);
});

test("visitor or dingTalk does not collect persona", () => {
  assert.equal(
    buildPersonaTurnPrefix({
      canEdit: false,
      personaEmpty: true,
      botName: "答疑bot",
      channel: "bot-client",
    }),
    "",
  );
  const ding = buildPersonaTurnPrefix({
    canEdit: true,
    personaEmpty: true,
    botName: "答疑bot",
    channel: "dingtalk",
  });
  assert.match(ding, /只能由主人在 Bot Client/);
  assert.doesNotMatch(ding, /负责什么/);
});

test("owner with existing persona gets edit guidance only", () => {
  const prefix = buildPersonaTurnPrefix({
    canEdit: true,
    personaEmpty: false,
    botName: "答疑bot",
    channel: "bot-client",
  });
  assert.match(prefix, /save_bot_persona/);
  assert.doesNotMatch(prefix, /第一次/);
});

test("definition patch keeps existing fields and replaces system", () => {
  const patch = buildDefinitionPatch(
    {
      name: "答疑bot",
      description: "",
      system: "",
      model: "deepseek",
      maxIters: 20,
      tools: [],
      mcpServers: [],
      skills: [],
      workspacePath: "/tmp/ws",
      workspaceId: "ws-1",
      defaultEnvironmentId: "env-1",
      defaultVaultIds: [],
      defaultMemoryStoreIds: [],
      version: 3,
    },
    {
      system: "你是「答疑bot」。\n职责：回答问题。",
      description: "回答企业内部问题",
    },
  );
  assert.equal(patch.version, 3);
  assert.equal(patch.name, "答疑bot");
  assert.equal(patch.system, "你是「答疑bot」。\n职责：回答问题。");
  assert.equal(patch.description, "回答企业内部问题");
  assert.equal(patch.model, "deepseek");
  assert.equal(patch.defaultEnvironmentId, "env-1");
});

test("visible user text hides persona setup prefix", () => {
  const raw = "[[BOT_PERSONA_SETUP]]\n内部引导\n\n[用户消息]\n你好";
  assert.equal(visiblePersonaUserText(raw), "你好");
  assert.equal(visiblePersonaUserText("普通提问"), "普通提问");
});

test("deny message tells user to edit persona in Bot Client", () => {
  assert.match(PERSONA_DENY_MESSAGE, /主人/);
  assert.match(PERSONA_DENY_MESSAGE, /Bot Client/);
});

test("saveBotPersona retries once after version conflict", async () => {
  let reads = 0;
  const patches = [];
  const result = await saveBotPersona({
    agentId: "bot-1",
    system: "你是「答疑bot」。\n职责：回答问题。",
    description: "回答问题",
    userToken: "user-token",
    adminToken: "",
    getDefinition: async () => {
      reads += 1;
      return { definition: { name: "答疑bot", description: "", system: "", version: reads } };
    },
    patchDefinition: async (_token, _id, patch) => {
      patches.push(patch.version);
      if (patches.length === 1) {
        const err = new Error("version conflict");
        err.status = 409;
        throw err;
      }
      return { definition: { ...patch, version: patch.version + 1 } };
    },
  });
  assert.equal(result.ok, true);
  assert.deepEqual(patches, [1, 2]);
  assert.equal(result.version, 3);
});
