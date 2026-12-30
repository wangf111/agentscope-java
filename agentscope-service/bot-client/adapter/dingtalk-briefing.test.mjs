import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  createDingtalkBriefingControlClient,
  handleDingtalkBriefingRoute,
  handlePlazaChannelCreate,
} from "./dingtalk-briefing-routes.mjs";
import {
  buildDingtalkCreateProperties,
  buildDingtalkUpdateProperties,
} from "./plaza-config.mjs";

describe("dingtalk group chat properties in plaza-config", () => {
  it("buildDingtalkCreateProperties includes allowGroupChat, allowUnboundGroup, allowedGroupIds", () => {
    const def = buildDingtalkCreateProperties({
      properties: { appKey: "k1", appSecret: "s1" },
    });
    assert.equal(def.allowGroupChat, false);
    assert.equal(def.allowUnboundGroup, false);
    assert.deepEqual(def.allowedGroupIds, []);

    const full = buildDingtalkCreateProperties({
      properties: {
        appKey: "k2",
        appSecret: "s2",
        allowGroupChat: true,
        allowUnboundGroup: true,
        allowedGroupIds: "cid-1, cid-2 , cid-1",
      },
    });
    assert.equal(full.allowGroupChat, true);
    assert.equal(full.allowUnboundGroup, true);
    assert.deepEqual(full.allowedGroupIds, ["cid-1", "cid-2"]);
  });

  it("buildDingtalkCreateProperties forwards autoAnswerFromKnowledge", () => {
    const omitted = buildDingtalkCreateProperties({
      properties: { appKey: "k1", appSecret: "s1" },
    });
    assert.equal(omitted.autoAnswerFromKnowledge, false);

    const enabled = buildDingtalkCreateProperties({
      properties: {
        appKey: "k2",
        appSecret: "s2",
        autoAnswerFromKnowledge: true,
      },
    });
    assert.equal(enabled.autoAnswerFromKnowledge, true);
  });

  it("buildDingtalkUpdateProperties forwards group chat fields cleanly", () => {
    const upd = buildDingtalkUpdateProperties({
      properties: {
        allow_group_chat: true,
        allow_unbound_group: false,
        allowed_group_ids: ["cid-a", "cid-b"],
      },
    });
    assert.deepEqual(upd, {
      allowGroupChat: true,
      allowUnboundGroup: false,
      allowedGroupIds: ["cid-a", "cid-b"],
    });
  });

  it("buildDingtalkUpdateProperties forwards autoAnswerFromKnowledge", () => {
    const upd = buildDingtalkUpdateProperties({
      properties: { auto_answer_from_knowledge: true },
    });
    assert.equal(upd.autoAnswerFromKnowledge, true);
  });
});

describe("dingtalk briefing control client & routes", () => {
  it("routes 100% requests directly to PLAZA_CONTROL_BASE with internal token and real actor", async () => {
    const seen = [];
    const client = createDingtalkBriefingControlClient({
      baseUrl: "http://127.0.0.1:28080",
      internalToken: "tok-internal-123",
      fetchImpl: async (url, init) => {
        seen.push({ url, method: init.method, headers: init.headers, body: init.body });
        return new Response(JSON.stringify({ items: [], ok: true }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      },
    });

    await client.listGroupTargets("user-alice", "public");
    await client.createGroupTarget({ name: "早报群", scope: "public", targetType: "webhook" }, "user-alice");
    await client.putDeliveryTargets("auto-1", ["dtg-1"], "user-alice");

    assert.equal(seen.length, 3);
    for (const call of seen) {
      assert.ok(call.url.startsWith("http://127.0.0.1:28080/api/internal/plaza/"));
      assert.equal(call.headers["X-Builder-Internal-Token"], "tok-internal-123");
      assert.equal(call.headers["X-Builder-Real-Actor"], "user-alice");
    }
    assert.equal(seen[0].url, "http://127.0.0.1:28080/api/internal/plaza/dingtalk-group-targets?scope=public");
    assert.equal(seen[2].url, "http://127.0.0.1:28080/api/internal/plaza/automations/auto-1/delivery-targets");
  });

  it("handleDingtalkBriefingRoute dispatches all target and schedule delivery routes", async () => {
    const calls = [];
    const fakeClient = {
      listGroupTargets: async (actor, scope) => { calls.push(["list", actor, scope]); return { items: [{ id: "dtg-1", hasWebhook: true }] }; },
      createGroupTarget: async (body, actor) => { calls.push(["create", actor, body.name]); return { item: { id: "dtg-2" } }; },
      updateGroupTarget: async (id, body, actor) => { calls.push(["update", id, actor]); return { item: { id } }; },
      deleteGroupTarget: async (id, actor) => { calls.push(["delete", id, actor]); return { deleted: true }; },
      testGroupTarget: async (id, body, actor) => { calls.push(["test", id, actor]); return { ok: true, delivery: { status: "sent" } }; },
      listDeliveryTargets: async (aid, actor) => { calls.push(["listDT", aid, actor]); return { items: [] }; },
      putDeliveryTargets: async (aid, ids, actor) => { calls.push(["putDT", aid, ids, actor]); return { items: [{ targetId: "dtg-1" }] }; },
      listDeliveryLogs: async (aid, actor) => { calls.push(["logs", aid, actor]); return { items: [{ status: "sent" }] }; },
      deliverBriefing: async (aid, body, actor) => { calls.push(["deliver", aid, actor]); return { accepted: true }; },
    };

    const runRoute = async (method, pathname, body = {}) => {
      let out = null;
      const handled = await handleDingtalkBriefingRoute({
        req: {},
        res: {},
        url: new URL("http://localhost" + pathname),
        pathname: pathname.split("?")[0],
        method,
        user: { userId: "u-admin" },
        controlClient: fakeClient,
        json: (_res, status, data) => { out = { status, data }; },
        fail: (_res, status, message) => { out = { status, error: message }; },
        readJson: async () => body,
      });
      return { handled, out };
    };

    assert.equal((await runRoute("GET", "/api/dingtalk-group-targets?scope=public")).out.status, 200);
    assert.equal((await runRoute("POST", "/api/dingtalk-group-targets", { name: "测试群" })).out.status, 201);
    assert.equal((await runRoute("PUT", "/api/dingtalk-group-targets/dtg-1", { name: "新名" })).out.status, 200);
    assert.equal((await runRoute("DELETE", "/api/dingtalk-group-targets/dtg-1")).out.status, 200);
    assert.equal((await runRoute("POST", "/api/dingtalk-group-targets/dtg-1/test", {})).out.status, 200);
    assert.equal((await runRoute("GET", "/schedule/auto-1/delivery-targets")).out.status, 200);
    assert.equal((await runRoute("PUT", "/schedule/auto-1/delivery-targets", { targetIds: ["dtg-1"] })).out.status, 200);
    assert.equal((await runRoute("GET", "/schedule/auto-1/delivery-logs")).out.status, 200);
    assert.equal((await runRoute("POST", "/schedule/auto-1/deliver-briefing", { taskName: "早报" })).out.status, 200);
    assert.equal((await runRoute("GET", "/unrelated")).handled, false);
    assert.equal(calls.length, 9);
  });
});

describe("POST /bot-plaza/channels (handlePlazaChannelCreate)", () => {
  const adminUser = { userId: "u-admin", token: "tok-adm", enterprise_roles: ["admin"] };
  const memberUser = { userId: "u-mem", token: "tok-mem", enterprise_roles: ["member"] };

  it("creates dingtalk channel with forcedDisabled=true, group fields, and redacted secrets", async () => {
    let sentPayload = null;
    let out = null;
    await handlePlazaChannelCreate({
      req: {},
      res: {},
      user: adminUser,
      readJson: async () => ({
        channelId: "ding-qa-new",
        defaultAgentId: "ag-pub-1",
        properties: {
          appKey: "dingkey_123",
          appSecret: "super_secret_xyz",
          allowGroupChat: true,
          allowUnboundGroup: false,
          autoAnswerFromKnowledge: true,
          allowedGroupIds: "cid-1, cid-2",
        },
      }),
      json: (_res, status, data) => { out = { status, data }; },
      createChannel: async (_tok, payload) => {
        sentPayload = payload;
        return { channelId: payload.channelId, disabled: payload.disabled, properties: payload.properties };
      },
    });
    assert.equal(out.status, 201);
    assert.equal(sentPayload.disabled, true);
    assert.equal(sentPayload.properties.allowGroupChat, true);
    assert.equal(sentPayload.properties.allowUnboundGroup, false);
    assert.equal(sentPayload.properties.autoAnswerFromKnowledge, true);
    assert.deepEqual(sentPayload.properties.allowedGroupIds, ["cid-1", "cid-2"]);
    assert.ok(!JSON.stringify(out.data).includes("super_secret_xyz"), "response must redact appSecret");
  });

  it("rejects missing dingtalk credentials with 400", async () => {
    await assert.rejects(
      () => handlePlazaChannelCreate({
        req: {},
        res: {},
        user: adminUser,
        readJson: async () => ({ channelId: "ding-bad", properties: { appKey: "only-key" } }),
        json: () => {},
        createChannel: async () => ({}),
      }),
      (err) => err && err.status === 400,
    );
  });

  it("forwards upstream 403 when private bot requests allowUnboundGroup=true", async () => {
    await assert.rejects(
      () => handlePlazaChannelCreate({
        req: {},
        res: {},
        user: adminUser,
        readJson: async () => ({
          channelId: "ding-priv",
          defaultAgentId: "ag-priv",
          properties: { appKey: "k", appSecret: "s", allowGroupChat: true, allowUnboundGroup: true },
        }),
        json: () => {},
        createChannel: async () => {
          const e = new Error("私有 Bot 不允许开启未绑定群成员免绑接待");
          e.status = 403;
          throw e;
        },
      }),
      (err) => err && err.status === 403,
    );
  });

  it("rejects non-admin member with 403", async () => {
    await assert.rejects(
      () => handlePlazaChannelCreate({
        req: {},
        res: {},
        user: memberUser,
        readJson: async () => ({}),
        json: () => {},
        createChannel: async () => ({}),
      }),
      (err) => err && err.status === 403,
    );
  });
});
