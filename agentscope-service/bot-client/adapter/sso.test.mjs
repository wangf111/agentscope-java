import test from "node:test";
import assert from "node:assert/strict";
import {
  buildAuthorizeUrl,
  consumeTicket,
  consumeState,
  createSsoSession,
  extractUmsProfile,
  issueTicket,
  parseTokenPayload,
} from "./sso.mjs";

test("reads IAM username from id and falls back to account_no", () => {
  assert.deepEqual(extractUmsProfile({ id: "A1001", attributes: { realName: "张三" } }), {
    username: "A1001",
    displayName: "张三",
  });
  assert.deepEqual(
    extractUmsProfile({ attributes: { account_no: "B2002", cn: "李四" } }),
    { username: "B2002", displayName: "李四" },
  );
});

test("rejects IAM profile without a stable username", () => {
  assert.throws(() => extractUmsProfile({ attributes: { email: "a@b.c" } }), /用户名/);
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
