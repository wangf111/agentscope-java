import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import {
  buildAuthorizeUrl,
  consumeTicket,
  consumeState,
  createSsoSession,
  extractUmsProfile,
  issueTicket,
  loadUmsConfig,
  parseTokenPayload,
} from "./sso.mjs";

test("reads IAM username, employeeNo, displayName and tolerates missing optional fields", () => {
  const p1 = extractUmsProfile({ id: "A1001", attributes: { realName: "张三" } });
  assert.equal(p1.username, "A1001");
  assert.equal(p1.employeeNo, "A1001");
  assert.equal(p1.displayName, "张三");
  assert.equal(p1.email, "");
  assert.equal(p1.department, "");
  assert.equal(p1.dingtalkUnionId, "");
  assert.equal(p1.dingtalkStaffId, "");

  const p2 = extractUmsProfile({
    attributes: {
      account_no: "B2002",
      cn: "李四",
      mail: "lisi@genomics.cn",
      deptName: "华大研究院",
      dingtalkUnionId: "dt-u-2002",
      dingtalkStaffId: "dt-s-2002",
    },
  });
  assert.equal(p2.username, "B2002");
  assert.equal(p2.employeeNo, "B2002");
  assert.equal(p2.displayName, "李四");
  assert.equal(p2.email, "lisi@genomics.cn");
  assert.equal(p2.department, "华大研究院");
  assert.equal(p2.dingtalkUnionId, "dt-u-2002");
  assert.equal(p2.dingtalkStaffId, "dt-s-2002");
});

test("rejects IAM profile without a stable username", () => {
  assert.throws(() => extractUmsProfile({ attributes: { email: "a@b.c" } }), /用户名/);
});

test("sso.mjs does not contain hardcoded Windows D:/ path fallback", () => {
  const src = fs.readFileSync(new URL("./sso.mjs", import.meta.url), "utf8");
  assert.equal(src.includes("D:/git_info_all"), false);
  const cfg = loadUmsConfig();
  assert.ok(cfg.authorizationUri.includes("esc-sso/oauth2.0/authorize"));
});

test("builds UMS authorize URL without PKCE", () => {
  const url = new URL(
    buildAuthorizeUrl({
      authorizationUri: "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/authorize",
      clientId: "client-1",
      redirectUri: "http://localhost:52774/bot-plaza/auth/sso/callback",
      state: "state-1",
    }),
  );
  assert.equal(url.origin + url.pathname, "https://testbgi-iam.genomics.cn/esc-sso/oauth2.0/authorize");
  assert.equal(url.searchParams.get("response_type"), "code");
  assert.equal(url.searchParams.get("client_id"), "client-1");
  assert.equal(url.searchParams.get("redirect_uri"), "http://localhost:52774/bot-plaza/auth/sso/callback");
  assert.equal(url.searchParams.get("state"), "state-1");
  assert.equal(url.searchParams.get("code_challenge"), null);
});

test("parses IAM token JSON and rejects missing access_token", () => {
  assert.equal(parseTokenPayload('{"access_token":"tok-1","expires_in":120}').accessToken, "tok-1");
  assert.throws(() => parseTokenPayload("invalid_request"), /access_token/);
});

test("consumes OAuth state and login ticket only once", () => {
  const session = createSsoSession();
  const state = session.issueState();
  assert.equal(consumeState(session, state), true);
  assert.equal(consumeState(session, state), false);

  const ticket = issueTicket(session, { token: "java-jwt", username: "A1001" });
  assert.deepEqual(consumeTicket(session, ticket), { token: "java-jwt", username: "A1001" });
  assert.equal(consumeTicket(session, ticket), null);
});
