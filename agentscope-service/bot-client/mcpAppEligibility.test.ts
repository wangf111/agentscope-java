import test from "node:test";
import assert from "node:assert/strict";
import { isUnmatchedMcpAppError, shouldResolveMcpApp } from "./src/mcpAppEligibility.ts";

test("built-in tools do not probe mcp-apps/resolve", () => {
  for (const name of [
    "delegate_to_bot",
    "list_available_bots",
    "check_delegations",
    "cancel_delegation",
    "user_memory_search",
    "ask_user_question",
    "read_file",
    "bash",
  ]) {
    assert.equal(shouldResolveMcpApp(name), false, name);
  }
});

test("prefixed MCP app tools still resolve", () => {
  assert.equal(shouldResolveMcpApp("demo__show_form"), true);
  assert.equal(shouldResolveMcpApp("weather__forecast"), true);
});

test("unprefixed non-builtin tools still resolve so real MCP apps keep rendering", () => {
  assert.equal(shouldResolveMcpApp("show_invoice_form"), true);
});

test("404 resolve errors are treated as unmatched", () => {
  assert.equal(isUnmatchedMcpAppError("404 page not found"), true);
  assert.equal(isUnmatchedMcpAppError("MCP App resource did not return HTML"), false);
});
