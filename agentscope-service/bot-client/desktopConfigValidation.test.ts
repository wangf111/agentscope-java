import test from "node:test";
import assert from "node:assert/strict";
import {
  INVALID_REMOTE_SERVER_URL_ERROR,
  INVALID_UPDATE_FEED_URL_ERROR,
  validateRemoteServerUrl,
  validateUpdateFeedUrl,
} from "./src/desktopConfigValidation.ts";

test("validateUpdateFeedUrl allows empty and whitespace-only values", () => {
  assert.deepEqual(validateUpdateFeedUrl(""), { ok: true, normalized: "" });
  assert.deepEqual(validateUpdateFeedUrl("   "), { ok: true, normalized: "" });
  assert.deepEqual(validateUpdateFeedUrl(null), { ok: true, normalized: "" });
});

test("validateUpdateFeedUrl accepts valid http and https URLs", () => {
  assert.deepEqual(validateUpdateFeedUrl("https://intranet.local/releases/latest.json"), {
    ok: true,
    normalized: "https://intranet.local/releases/latest.json",
  });
  assert.deepEqual(validateUpdateFeedUrl("  http://10.0.0.8:8080/latest.yml  "), {
    ok: true,
    normalized: "http://10.0.0.8:8080/latest.yml",
  });
});

test("validateUpdateFeedUrl rejects invalid schemes, missing hostname, and non-URLs", () => {
  for (const bad of [
    "ftp://intranet.local/latest.json",
    "javascript:alert(1)",
    "file:///etc/passwd",
    "not-a-url",
    "intranet.local/latest.json",
    "http://",
    "https://",
  ]) {
    const res = validateUpdateFeedUrl(bad);
    assert.equal(res.ok, false, `expected invalid for ${bad}`);
    if (!res.ok) {
      assert.equal(res.error, INVALID_UPDATE_FEED_URL_ERROR);
    }
  }
});

test("validateRemoteServerUrl enforces non-empty valid http/https URL unless allowEmpty=true", () => {
  assert.equal(validateRemoteServerUrl("").ok, false);
  assert.deepEqual(validateRemoteServerUrl("", true), { ok: true, normalized: "" });
  assert.deepEqual(validateRemoteServerUrl("  https://harness.example.internal  "), {
    ok: true,
    normalized: "https://harness.example.internal",
  });
  const bad = validateRemoteServerUrl("javascript:alert(1)");
  assert.equal(bad.ok, false);
  if (!bad.ok) {
    assert.equal(bad.error, INVALID_REMOTE_SERVER_URL_ERROR);
  }
});
