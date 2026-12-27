import test from "node:test";
import assert from "node:assert/strict";
import { stripInjectedMemoryContext } from "./src/memory-text.ts";

test("stripInjectedMemoryContext strips standard injected block and leading blank lines", () => {
  const input = "<memory_context>\n- 偏好简体中文\n</memory_context>\n\n以后汇报请先给三点结论";
  assert.equal(stripInjectedMemoryContext(input), "以后汇报请先给三点结论");
});

test("stripInjectedMemoryContext strips multiline Chinese layered memory context with punctuation", () => {
  const input = [
    "  ",
    "<memory_context>",
    "【用户个人偏好与项目背景（跨 Bot）】",
    "[关于我] 我是华大研究院智能体 Harness 产品负责人，偏好简体中文交流。",
    "[偏好与规矩] 汇报先给三点结论，不要使用大表格；时间统一按北京时间（UTC+8）标注！",
    "[项目与决策] 当前主线推进 PR #12：Grok Bot 风格记忆体系升级（不碰 Java 核心模块）。",
    "</memory_context>",
    "",
    "",
    "请帮我梳理一下本周 PR #12 的验收清单，按三点结论输出。",
  ].join("\n");
  assert.equal(
    stripInjectedMemoryContext(input),
    "请帮我梳理一下本周 PR #12 的验收清单，按三点结论输出。",
  );
});

test("stripInjectedMemoryContext returns plain messages without tags unchanged", () => {
  const plain = "今天下午三点开评审会，请准备两页 PPT。";
  assert.equal(stripInjectedMemoryContext(plain), plain);
  assert.equal(stripInjectedMemoryContext(""), "");
});

test("stripInjectedMemoryContext does not delete unclosed <memory_context> tag", () => {
  const unclosed = "<memory_context>\n这是一段用户手打的未闭合标签示例\n不要误删";
  assert.equal(stripInjectedMemoryContext(unclosed), unclosed);
});

test("stripInjectedMemoryContext falls back to original text when only memory block is present", () => {
  const onlyBlock = "<memory_context>\n【仅含记忆块】\n- 无用户正文\n</memory_context>\n  ";
  assert.equal(stripInjectedMemoryContext(onlyBlock), onlyBlock);
});
