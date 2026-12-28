import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { rolldown } from "rolldown";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  applyToolCallStart,
  applyToolResultEnd,
  formatDuration,
  summarizeToolSteps,
  toolStepsFromContent,
} from "./src/toolSteps.ts";

const history = [
  { type: "thinking", thinking: "想" },
  {
    type: "tool",
    toolUseId: "c1",
    toolName: "web_search",
    toolInput: { q: "差旅", api_key: "********" },
    toolOutput: '{"ok":true}',
    toolOutputPreview: '{"ok":true}',
    status: "done",
    durationMs: 1400,
  },
  {
    type: "tool",
    toolUseId: "c2",
    toolName: "read_doc",
    toolInput: { path: "/a.md" },
    toolOutputPreview: '{"ok":false}',
    status: "error",
    durationMs: null,
  },
  { type: "text", text: "好的。" },
];

test("toolSteps: history blocks map to steps and summary shows count, duration and failures", () => {
  const steps = toolStepsFromContent(history);
  assert.equal(steps.length, 2);
  assert.equal(steps[0].status, "done");
  assert.equal(steps[1].status, "error");
  const summary = summarizeToolSteps(steps);
  assert.equal(summary.text, "已调用 2 个工具 · 1 个失败");
  assert.equal(summary.failed, 1);
  const timed = summarizeToolSteps([steps[0]]);
  assert.equal(timed.text, "已调用 1 个工具 · 1.4s");
  assert.equal(formatDuration(null), "");
  assert.equal(formatDuration(320), "320ms");
});

test("toolSteps: live stream start/end updates status, result and duration", () => {
  let steps = applyToolCallStart([], { toolUseId: "c9", tool_call_name: "web_search", toolInput: { q: 1 } });
  assert.equal(summarizeToolSteps(steps).text, "正在调用 web_search…");
  steps = applyToolResultEnd(steps, { toolUseId: "c9", status: "done", toolOutputPreview: "ok", durationMs: 800 });
  assert.equal(steps[0].status, "done");
  assert.equal(steps[0].toolOutputPreview, "ok");
  assert.equal(steps[0].durationMs, 800);
  let failed = applyToolCallStart([], { name: "shell" });
  failed = applyToolResultEnd(failed, { toolName: "shell", status: "error" });
  assert.equal(failed[0].status, "error");
  assert.equal(failed[0].durationMs, null);
});

async function loadCard() {
  const dir = fs.mkdtempSync(path.resolve("node_modules/.tool-steps-card-"));
  const bundle = await rolldown({
    input: path.resolve("src/ToolStepsCard.tsx"),
    external: ["react", "react-dom", "react/jsx-runtime"],
    logLevel: "silent",
  });
  const file = path.join(dir, "card.mjs");
  await bundle.write({ file, format: "esm" });
  return (await import(pathToFileURL(file).href)).ToolStepsCard;
}

test("ToolStepsCard: collapsed by default, expands to show status badges, duration and redacted details", async () => {
  const ToolStepsCard = await loadCard();
  const steps = toolStepsFromContent(history);
  const collapsed = renderToStaticMarkup(createElement(ToolStepsCard, { steps }));
  assert.match(collapsed, /aria-expanded="false"/);
  assert.match(collapsed, /已调用 2 个工具/);
  assert.doesNotMatch(collapsed, /tool-steps-list/);
  assert.doesNotMatch(collapsed, /web_search/);

  const expanded = renderToStaticMarkup(createElement(ToolStepsCard, { steps, defaultOpen: true }));
  assert.match(expanded, /aria-expanded="true"/);
  assert.match(expanded, /web_search/);
  assert.match(expanded, /已完成/);
  assert.match(expanded, /失败/);
  assert.match(expanded, /1\.4s/);
  // 无真实耗时的步骤不显示耗时
  const readDocRow = expanded.slice(expanded.indexOf("read_doc"));
  assert.doesNotMatch(readDocRow.slice(0, readDocRow.indexOf("</li>")), /tool-step-duration/);
  // 二级详情默认收起
  assert.doesNotMatch(expanded, /tool-step-detail/);

  const detail = renderToStaticMarkup(createElement(ToolStepsCard, { steps, defaultOpen: true, defaultDetailOpen: true }));
  assert.match(detail, /入参/);
  assert.match(detail, /结果/);
  assert.match(detail, /\*\*\*\*\*\*\*\*/);
  assert.doesNotMatch(detail, /style=/);

  const running = renderToStaticMarkup(
    createElement(ToolStepsCard, { steps: applyToolCallStart([], { tool_call_name: "web_search" }) }),
  );
  assert.match(running, /正在调用 web_search…/);
  assert.match(running, /tool-steps-dot running/);
  assert.equal(renderToStaticMarkup(createElement(ToolStepsCard, { steps: [] })), "");
});

test("ToolStepsCard source keeps frontend red lines", () => {
  const src = fs.readFileSync(new URL("./src/ToolStepsCard.tsx", import.meta.url), "utf8");
  assert.doesNotMatch(src, /style=\{/);
  assert.doesNotMatch(src, /dangerouslySetInnerHTML/);
  assert.doesNotMatch(src, /\b(alert|confirm|prompt)\(/);
  const app = fs.readFileSync(new URL("./src/App.tsx", import.meta.url), "utf8");
  assert.match(app, /<ToolStepsCard steps=\{toolSteps\} \/>/);
  assert.doesNotMatch(app, /liveTool\b/);
});
