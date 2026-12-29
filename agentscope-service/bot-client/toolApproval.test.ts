import test from "node:test";
import assert from "node:assert/strict";
import { extractApprovalMeta, formatToolInputPreview } from "./src/toolConfirmation.ts";

test("extractApprovalMeta parses _approvalMeta and hides it from params preview", () => {
  const input = {
    botId: "bot-1",
    appKey: "secret-ak",
    clientId: "secret-cid",
    subject_token: "pm_pat_123456",
    _approvalMeta: {
      displayName: "删除 Bot",
      impactScope: "personal",
      source: "hard_boundary",
      reason: "硬边界（删除/解绑类操作）",
      hardBoundary: true,
    },
  };
  const meta = extractApprovalMeta(input);
  assert.ok(meta);
  assert.equal(meta.displayName, "删除 Bot");
  assert.equal(meta.impactScopeLabel, "仅本人");
  assert.equal(meta.sourceLabel, "安全红线");
  assert.equal(meta.hardBoundary, true);

  const preview = formatToolInputPreview(input);
  assert.ok(!preview.includes("_approvalMeta"));
  assert.ok(!preview.includes("secret-ak"));
  assert.ok(!preview.includes("secret-cid"));
  assert.ok(!preview.includes("pm_pat_123456"));
});
