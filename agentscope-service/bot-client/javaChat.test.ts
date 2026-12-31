import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { createStreamTranslator, eventsToMessages, isRunning } from "./src/javaChat.ts";
import { mergeSessionEventPages, sessionEventsPath } from "./src/sessionEvents.ts";

describe("javaChat confirmation mapping", () => {
  const pending = [
    { id: 1, seq: 1, eventType: "user.message", content: "发起oa申请", occurredAt: "t1" },
    { id: 2, seq: 2, eventType: "session.status_running" },
    {
      id: 3,
      seq: 3,
      eventType: "session.requires_action",
      toolName: "ask_user_question",
      toolInput: { title: "您想发起哪类 OA 申请？", options: [{ label: "合同 OA 开票申请", value: "contract_invoice" }] },
      frameworkMeta: { kind: "tool_confirmation", toolUseId: "call-oa-1" },
    },
    { id: 4, seq: 4, eventType: "session.status_requires_action" },
  ];

  it("keeps a requires_action turn waiting and exposes the confirmation card", () => {
    assert.equal(isRunning(pending), true);
    const messages = eventsToMessages(pending);
    const card = messages[1].content.find((block: any) => block.type === "tool_confirmation");
    assert.equal(card.toolUseId, "call-oa-1");
    assert.equal(card.toolName, "ask_user_question");
    assert.equal(card.status, "pending");
    assert.equal(card.toolInput.title, "您想发起哪类 OA 申请？");
  });

  it("translates requires_action into a live confirmation event", () => {
    const translator = createStreamTranslator();
    const out = pending.flatMap((event) => translator.translate(event));
    const req = out.find((event) => event.type === "tool_confirmation_required");
    assert.equal(req.toolUseId, "call-oa-1");
    assert.equal(req.toolName, "ask_user_question");
  });

  it("closes a confirmation even if idle flushed the card before the user answered", () => {
    const messages = eventsToMessages([
      ...pending,
      { id: 5, seq: 5, eventType: "session.orphaned_after_lease_expiry" },
      { id: 6, seq: 6, eventType: "session.status_idle" },
      {
        id: 7,
        seq: 7,
        eventType: "user.tool_confirmation",
        toolName: "ask_user_question",
        frameworkMeta: {
          toolUseId: "call-oa-1",
          allow: false,
          denyMessage: "用户选择：1 合同 OA 开票申请（value=contract_invoice）",
        },
      },
    ]);
    const card = messages
      .flatMap((msg: any) => msg.content || [])
      .find((block: any) => block.type === "tool_confirmation");
    assert.equal(card.status, "rejected");
    assert.equal(card.denyMessage, "用户选择：1 合同 OA 开票申请（value=contract_invoice）");
  });
});

describe("session event paging", () => {
  it("asks for the newest page first", () => {
    assert.equal(sessionEventsPath("sess-1"), "/api/v1/sessions/sess-1/events?limit=500");
    assert.equal(sessionEventsPath("sess-1", 105), "/api/v1/sessions/sess-1/events?limit=500&before=105");
  });

  it("prepends older pages without duplicating seq", () => {
    const merged = mergeSessionEventPages(
      [{ seq: 105, eventType: "user.message" }],
      [{ seq: 1, eventType: "user.message" }, { seq: 105, eventType: "user.message" }],
    );
    assert.deepEqual(merged.map((event) => event.seq), [1, 105]);
  });
});
