import test from "node:test";
import assert from "node:assert/strict";
import { anchorCredentialForms, dedupeCredentialForms } from "./src/credentialFormPlacement.ts";

test("同一凭证表单只锚定到最后一条提到它的历史消息", () => {
  const messages = [
    { content: "已打开安全凭证卡片 cf_same" },
    { content: [{ type: "text", text: "再次提到 cf_same" }] },
    { content: "后续回复 cf_same" },
  ];
  const forms = [
    { formId: "cf_same", status: "pending", autoContinuation: { ok: false, message: "OAuth2 换票端点连接失败" } },
    { formId: "cf_same", status: "saved", autoContinuation: { ok: true, message: "连通正常" } },
  ];
  const placed = anchorCredentialForms(messages, forms);
  assert.equal(placed.unanchored.length, 0);
  assert.equal([...placed.anchored.keys()].join(","), "2");
  const cards = placed.anchored.get(2) || [];
  assert.equal(cards.length, 1);
  assert.equal(cards[0].status, "saved");
  assert.equal((cards[0].autoContinuation as { message?: string }).message, "连通正常");
});

test("没有消息提到的表单只在底部出现一次", () => {
  const placed = anchorCredentialForms([{ content: "你好" }], [
    { formId: "cf_a", status: "pending" },
    { formId: "cf_a", status: "saved" },
  ]);
  assert.equal(placed.anchored.size, 0);
  assert.equal(placed.unanchored.length, 1);
  assert.equal(placed.unanchored[0].status, "saved");
  assert.equal(dedupeCredentialForms([{ formId: "x" }, { formId: "x" }]).length, 1);
});
