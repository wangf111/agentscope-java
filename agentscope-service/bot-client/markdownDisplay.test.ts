import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import { tokenizeInlineMarkdown } from "./src/groupInlineMarkdown.ts";
import { splitFencedCode } from "./src/markdownSegments.ts";
import { formatDelegationRole } from "./src/delegationRole.ts";

test("inline markdown tokens cover bold italic and code", () => {
  const tokens = tokenizeInlineMarkdown("**行动建议** 与 **技术趋势（3条）** *斜体* `code`");
  assert.deepEqual(
    tokens.filter((tok) => tok.type !== "text").map((tok) => [tok.type, tok.text]),
    [
      ["strong", "行动建议"],
      ["strong", "技术趋势（3条）"],
      ["em", "斜体"],
      ["code", "code"],
    ],
  );
});

test("fenced code keeps literal bold markers", () => {
  const parts = splitFencedCode("前文 **行动建议**\n```\n**literal**\n```\n后文");
  assert.equal(parts[0].type, "text");
  assert.equal(parts[0].text.includes("**行动建议**"), true);
  assert.equal(parts[1].type, "code");
  assert.equal(parts[1].text.includes("**literal**"), true);
  const renderer = fs.readFileSync(new URL("./src/InlineMarkdown.tsx", import.meta.url), "utf8");
  assert.match(renderer, /parseMarkdownBlocks/);
  assert.match(renderer, /block\.type === "code"|case "code"/);
  assert.match(renderer, /<strong/);
});

test("1:1 bubbles and delegation summaries use inline markdown", () => {
  const app = fs.readFileSync(new URL("./src/App.tsx", import.meta.url), "utf8");
  const panel = fs.readFileSync(new URL("./src/DelegationPanel.tsx", import.meta.url), "utf8");
  assert.match(app, /bubble-text"><InlineMarkdown text=\{text\}/);
  assert.match(app, /bubble me"><InlineMarkdown/);
  assert.match(panel, /<InlineMarkdown text=\{step\.outputSummary\}/);
  assert.match(panel, /formatDelegationRole\(step\.role\)/);
});

test("delegation roles are localized", () => {
  assert.equal(formatDelegationRole("executor"), "执行");
  assert.equal(formatDelegationRole(" Researcher "), "调研");
  assert.equal(formatDelegationRole("WRITER"), "文档");
  assert.equal(formatDelegationRole("reviewer"), "复验");
  assert.equal(formatDelegationRole("analyst"), "分析");
  assert.equal(formatDelegationRole("coordinator"), "协调");
  assert.equal(formatDelegationRole("qa"), "测试");
  assert.equal(formatDelegationRole("fixer"), "修复");
  assert.equal(formatDelegationRole("资料调研"), "资料调研");
  assert.equal(formatDelegationRole("worker"), "执行");
  assert.equal(formatDelegationRole("subagent"), "执行");
  assert.equal(formatDelegationRole("agent_1"), "执行");
  assert.equal(formatDelegationRole(""), "执行");
});
