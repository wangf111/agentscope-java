import test from "node:test";
import assert from "node:assert/strict";
import { claimSsoTicket, resetSsoBootForTest, sharedSsoBoot } from "./src/ssoBoot.ts";

test("claims an SSO ticket only once", () => {
  resetSsoBootForTest();
  assert.equal(claimSsoTicket("ticket-1"), true);
  assert.equal(claimSsoTicket("ticket-1"), false);
});

test("shares one in-flight SSO boot across StrictMode remounts", async () => {
  resetSsoBootForTest();
  let runs = 0;
  const start = async () => {
    runs += 1;
    await new Promise((resolve) => setTimeout(resolve, 20));
  };
  await Promise.all([sharedSsoBoot(start), sharedSsoBoot(start)]);
  assert.equal(runs, 1);
});
