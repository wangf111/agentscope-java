import test from "node:test";
import assert from "node:assert/strict";
import { containsSensitiveSecret, extractCandidateMemories, formatMemoryContext } from "./bot-memory.mjs";

test("formatMemoryContext returns empty string when memory is paused", () => {
  const out = formatMemoryContext({
    enabled: false,
    privateItems: [{ path: "style.md", content: "先给结论" }],
    publicItems: [{ path: "rule.md", content: "周二发布" }],
  });
  assert.equal(out, "");
});

test("formatMemoryContext emits native <memory_context> and filters secret lines", () => {
  const out = formatMemoryContext({
    enabled: true,
    privateItems: [
      { path: "style.md", content: "先给三点结论\nsk-1234567890abcdefghijklmn" },
    ],
    publicItems: [
      { path: "release.md", content: "生产发布窗口为周二周四" },
    ],
  });
  assert.match(out, /^<memory_context>/);
  assert.match(out, /<\/memory_context>$/);
  assert.match(out, /先给三点结论/);
  assert.match(out, /生产发布窗口为周二周四/);
  assert.doesNotMatch(out, /sk-1234567890/);
});

test("extractCandidateMemories captures explicit preferences and skips plain chat or secrets", () => {
  const found = extractCandidateMemories({ userText: "请记住我喜欢先给三点结论。另外以后都用简体中文回复。" });
  assert.equal(found.length, 2);
  assert.equal(found[0].path, "explicit-notes.md");
  assert.match(found[0].content, /先给三点结论/);

  const ignored = extractCandidateMemories({ userText: "帮我看看今天的构建日志为什么报错了？" });
  assert.equal(ignored.length, 0);

  const secret = extractCandidateMemories({ userText: "请记住我的 token 是 ghp_1234567890abcdefghijklmno" });
  assert.equal(secret.length, 0);
  assert.equal(containsSensitiveSecret("api_key=supersecretvalue999"), true);
});
