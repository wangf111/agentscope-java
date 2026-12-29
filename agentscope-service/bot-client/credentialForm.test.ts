import { describe, it } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { handleInternalCredentialFormRoute } from "./adapter/credential-form-routes.mjs";

describe("M3 credential form routes & card", () => {
  it("rejects external IM sessions with web-only fallback message", async () => {
    process.env.BUILDER_INTERNAL_TOKEN = "test-internal-tok";
    let statusCode = 0;
    let payload: Record<string, unknown> = {};
    const headers: Record<string, string> = {};
    const req = {
      headers: { "x-builder-internal-token": "test-internal-tok" },
    };
    const res = {
      setHeader(k: string, v: string) {
        headers[k.toLowerCase()] = v;
      },
    };
    const handled = await handleInternalCredentialFormRoute({
      req,
      res,
      pathname: "/internal/bot-management/credential-forms",
      method: "POST",
      url: new URL("http://localhost/internal/bot-management/credential-forms"),
      readBody: async () => ({
        sessionId: "dingtalk:chat_12345",
        targetType: "personal_connector",
        targetName: "华大知识库（个人）",
      }),
      json: (_r: unknown, code: number, data: Record<string, unknown>) => {
        statusCode = code;
        payload = data;
      },
      botManagementService: {
        resolveOwner: async () => ({ userId: "u1", agentId: "a1" }),
      },
      store: { state: { sessions: {} } },
    });
    assert.equal(handled, true);
    assert.equal(statusCode, 200);
    assert.equal(payload.externalImFallback, true);
    assert.match(String(payload.message), /请到网页端填写/);
    assert.match(headers["cache-control"] || "", /no-store/);
  });

  it("CredentialFormCard keeps frontend red lines (no inline style, native dialogs, or dangerouslySetInnerHTML)", () => {
    const src = fs.readFileSync(path.join(process.cwd(), "src/components/CredentialFormCard.tsx"), "utf8");
    assert.doesNotMatch(src, /style=/);
    assert.doesNotMatch(src, /window\.(alert|confirm|prompt)/);
    assert.doesNotMatch(src, /dangerouslySetInnerHTML/);
    assert.match(src, /type="password"/);
    assert.match(src, /autoComplete="new-password"/);
    assert.match(src, /提交即视为确认保存/);
  });
});
