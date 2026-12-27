import test from "node:test";
import assert from "node:assert/strict";
import { containsSensitiveSecret, extractCandidateMemories, findConflictFactId, formatMemoryContext, parseLlmMemoryOperations } from "./bot-memory.mjs";

test("formatMemoryContext returns empty string when memory is paused", () => {
  const out = formatMemoryContext({
    enabled: false,
    privateItems: [{ path: "style.md", content: "先给结论" }],
    publicItems: [{ path: "rule.md", content: "周二发布" }],
  });
  assert.equal(out, "");
});

test("formatMemoryContext returns empty string immediately when globalEnabled is false", () => {
  const out = formatMemoryContext({
    globalEnabled: false,
    enabled: true,
    userProfile: { role_title: "研发负责人", reply_style: "concise", custom_rules: "先给三点结论", updated_at: 1000 },
    projectContexts: [{ name: "Harness 平台", summary: "企业内网智能体", enabled: true }],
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

test("formatMemoryContext layers cross-bot profile & projects before bot private and public knowledge", () => {
  const out = formatMemoryContext({
    globalEnabled: true,
    enabled: true,
    userProfile: {
      role_title: "研究院全栈工程师",
      reply_style: "concise",
      custom_rules: "所有时间使用北京时间\n先给核心结论",
      updated_at: 1700000000000,
    },
    projectContexts: [
      { name: "智能体 Harness", summary: "企业内网 Bot 广场与多端协同", enabled: true },
      { name: "已停用项目", summary: "不应出现在上下文中", enabled: false },
    ],
    privateItems: [{ path: "notes.md", content: "周报按周五下午汇总" }],
    publicItems: [{ path: "sop.md", content: "变更需先走隔离回归" }],
  });
  const idxGlobal = out.indexOf("【用户个人偏好与项目背景（跨 Bot）】");
  const idxPrivate = out.indexOf("【当前 Bot 私有记忆】");
  const idxPublic = out.indexOf("【已审批公共知识】");
  assert.ok(idxGlobal > 0, "global section present");
  assert.ok(idxPrivate > idxGlobal, "private section follows global");
  assert.ok(idxPublic > idxPrivate, "public section follows private");
  assert.match(out, /研究院全栈工程师/);
  assert.match(out, /项目「智能体 Harness」/);
  assert.doesNotMatch(out, /已停用项目/);
});

test("extractCandidateMemories captures explicit preferences, project contexts and skips plain chat or secrets", () => {
  const found = extractCandidateMemories({ userText: "请记住我喜欢先给三点结论。另外以后都用简体中文回复。" });
  assert.equal(found.length, 2);
  assert.equal(found[0].path, "explicit-notes.md");
  assert.equal(found[0].scope, "bot_private");
  assert.match(found[0].content, /先给三点结论/);
  assert.equal(found[1].scope, "profile");

  const projFound = extractCandidateMemories({ userText: "我目前负责智能体Harness项目：建设内网多端Bot平台。我偏好简洁结论优先。" });
  assert.equal(projFound.length, 2);
  assert.equal(projFound[0].scope, "project");
  assert.match(projFound[0].title, /智能体Harness项目/);
  assert.equal(projFound[1].scope, "profile");

  const ignored = extractCandidateMemories({ userText: "帮我看看今天的构建日志为什么报错了？" });
  assert.equal(ignored.length, 0);

  const secret = extractCandidateMemories({ userText: "请记住我的 token 是 ghp_1234567890abcdefghijklmno" });
  assert.equal(secret.length, 0);
  assert.equal(containsSensitiveSecret("api_key=supersecretvalue999"), true);
  assert.equal(containsSensitiveSecret("eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijk1234567890"), true);
  assert.equal(containsSensitiveSecret("SEC0123456789abcdef0123456789abcdef01234567"), true);
  assert.equal(containsSensitiveSecret("普通中文内容：本周五完成企业记忆中心上线验收"), false);
});

test("containsSensitiveSecret blocks China mobile phones and bank cards without false positives", () => {
  assert.equal(containsSensitiveSecret("我的手机号 13812345678"), true);
  assert.equal(containsSensitiveSecret("银行卡号 6222 0202 0001 2345"), true);
  assert.equal(containsSensitiveSecret("4111111111111111"), true);
  assert.equal(containsSensitiveSecret("2026 年 Q1 智能体 Harness 项目上线计划"), false);
});

test("formatMemoryContext prioritizes structured Grok-Bot facts by category", () => {
  const out = formatMemoryContext({
    globalEnabled: true,
    enabled: true,
    facts: [
      { category: "project", fact: "正在推进智能体 Harness 企业平台" },
      { category: "profile", fact: "华大研究院全栈工程师" },
      { category: "behavior", fact: "所有时间使用北京时间，回复先给三点结论" },
    ],
    privateItems: [{ path: "notes.md", content: "Bot 专属备注" }],
  });
  const idxProfile = out.indexOf("[关于我]");
  const idxBehavior = out.indexOf("[偏好与规矩]");
  const idxProject = out.indexOf("[项目与决策]");
  const idxPrivate = out.indexOf("【当前 Bot 私有记忆】");
  assert.ok(idxProfile > 0 && idxBehavior > idxProfile && idxProject > idxBehavior && idxPrivate > idxProject);
});

test("parseLlmMemoryOperations parses fenced JSON and findConflictFactId matches corrections", () => {
  const ops = parseLlmMemoryOperations(`\`\`\`json
{"operations":[{"action":"replace","category":"behavior","fact":"以后不要用表格，改用短句清单","replaces_id":"umf_1"},{"action":"upsert","category":"profile","fact":"手机号 13912345678"}]}
\`\`\``);
  assert.equal(ops.length, 1);
  assert.equal(ops[0].action, "replace");
  assert.equal(ops[0].replaces_id, "umf_1");

  const conflictId = findConflictFactId(
    [{ id: "umf_1", category: "behavior", fact: "汇报优先使用 Markdown 表格对比" }],
    "behavior",
    "以后别用表格，直接给三点结论",
  );
  assert.equal(conflictId, "umf_1");
});
