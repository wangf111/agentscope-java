import test from "node:test";
import assert from "node:assert/strict";
import { parseMarkdownBlocks, stripMarkdownForPreview } from "./src/markdownBlocks.ts";
import { tokenizeInlineMarkdown, safeHttpHref } from "./src/groupInlineMarkdown.ts";
import { isCompressCommand, formatCompressFeedback } from "./src/compressCommand.ts";
import fs from "node:fs";

test("headings # through ######", () => {
  const blocks = parseMarkdownBlocks("# 一\n## 二\n### 三\n#### 四\n##### 五\n###### 六");
  assert.deepEqual(blocks.map((b: any) => [b.type, b.level, b.text]), [
    ["heading", 1, "一"],
    ["heading", 2, "二"],
    ["heading", 3, "三"],
    ["heading", 4, "四"],
    ["heading", 5, "五"],
    ["heading", 6, "六"],
  ]);
});

test("horizontal rules", () => {
  const blocks = parseMarkdownBlocks("前文\n\n---\n\n***\n\n___\n\n- - -");
  assert.equal(blocks.filter((b) => b.type === "hr").length, 4);
});

test("GFM table with alignments and normalized cells", () => {
  const src = "| 名称 | 数量 | 说明 |\n| :--- | :---: | ---: |\n| A | 1 | 甲 |\n| B | 2 |";
  const [table] = parseMarkdownBlocks(src) as any[];
  assert.equal(table.type, "table");
  assert.deepEqual(table.header, ["名称", "数量", "说明"]);
  assert.deepEqual(table.align, ["left", "center", "right"]);
  assert.deepEqual(table.rows, [["A", "1", "甲"], ["B", "2", ""]]);
});

test("unordered and ordered lists stay distinct", () => {
  const blocks = parseMarkdownBlocks("- 甲\n- 乙\n\n1. 一\n2. 二") as any[];
  assert.deepEqual(blocks.map((b) => [b.type, b.ordered, b.items]), [
    ["list", false, ["甲", "乙"]],
    ["list", true, ["一", "二"]],
  ]);
});

test("blockquote groups consecutive lines", () => {
  const [quote] = parseMarkdownBlocks("> 第一行\n> 第二行\n\n正文") as any[];
  assert.equal(quote.type, "blockquote");
  assert.deepEqual(quote.lines, ["第一行", "第二行"]);
});

test("fenced code block keeps language and literal content", () => {
  const blocks = parseMarkdownBlocks("```ts\nconst a = **x**;\n## not heading\n```\n后文") as any[];
  assert.equal(blocks[0].type, "code");
  assert.equal(blocks[0].lang, "ts");
  assert.equal(blocks[0].code, "const a = **x**;\n## not heading");
  assert.equal(blocks[1].type, "paragraph");
  const unclosed = parseMarkdownBlocks("```\nabc") as any[];
  assert.equal(unclosed[0].type, "code");
  assert.equal(unclosed[0].code, "abc");
});

test("safe http/https links become link tokens", () => {
  assert.deepEqual(tokenizeInlineMarkdown("见 [安全链接](https://example.com) 与 [文档](HTTP://example.org/a)"), [
    { type: "text", text: "见 " },
    { type: "link", text: "安全链接", href: "https://example.com" },
    { type: "text", text: " 与 " },
    { type: "link", text: "文档", href: "HTTP://example.org/a" },
  ]);
  assert.equal(safeHttpHref("https://example.com"), "https://example.com");
});

test("dangerous protocols stay literal text (XSS rejection)", () => {
  for (const bad of [
    "[点我](javascript:alert(1))",
    "[点我](data:text/html,hello)",
    "[点我](vbscript:msgbox(1))",
    "[点我](JAVASCRIPT:alert(1))",
  ]) {
    const toks = tokenizeInlineMarkdown(bad);
    assert.equal(toks.some((t) => t.type === "link"), false, bad);
    assert.equal(toks.map((t) => t.text).join(""), bad);
  }
  const script = "<script>alert(1)</script>";
  const blocks = parseMarkdownBlocks(script) as any[];
  assert.equal(blocks[0].type, "paragraph");
  assert.deepEqual(tokenizeInlineMarkdown(script), [{ type: "text", text: script }]);
  const renderer = fs.readFileSync(new URL("./src/InlineMarkdown.tsx", import.meta.url), "utf8");
  assert.equal(renderer.includes("dangerouslySetInnerHTML"), false);
  assert.match(renderer, /rel="noopener noreferrer"/);
});

test("stripMarkdownForPreview removes common markers", () => {
  assert.equal(stripMarkdownForPreview("**加粗** ## 标题"), "加粗 标题");
  assert.equal(stripMarkdownForPreview("## 标题 **加粗** `代码` *斜体*"), "标题 加粗 代码 斜体");
  assert.equal(stripMarkdownForPreview("> 引用\n- 列表\n1. 有序"), "引用 列表 有序");
  assert.equal(stripMarkdownForPreview("看 [文档](https://example.com)"), "看 文档");
  assert.equal(stripMarkdownForPreview("| a | b |\n| --- | --- |\n| 1 | 2 |"), "a b 1 2");
  const sidebar = fs.readFileSync(new URL("./src/Sidebar.tsx", import.meta.url), "utf8");
  assert.match(sidebar, /stripMarkdownForPreview\(stripInjectedMemoryContext\(preview\)\)/);
});

test("isCompressCommand matches trimmed case-insensitive command without uploads", () => {
  assert.equal(isCompressCommand("/compress", false), true);
  assert.equal(isCompressCommand("  /COMPRESS  ", false), true);
  assert.equal(isCompressCommand("/compress", true), false);
  assert.equal(isCompressCommand("hello /compress", false), false);
  assert.equal(isCompressCommand("/compress now", false), false);
});

test("formatCompressFeedback returns clean Chinese feedback", () => {
  const done = formatCompressFeedback({
    ok: true,
    command: "compress",
    compress: { status: "compacted", beforeMessages: 24, afterMessages: 6, beforeChars: 12480, afterChars: 3120, sessionId: "sess_secret" },
  });
  assert.equal(done.tone, "success");
  assert.equal(done.title, "上下文压缩完成");
  assert.equal(done.detail, "消息 24 → 6 条，字符 12480 → 3120（释放 9360 字符）");
  const skipped = formatCompressFeedback({ status: "skipped", beforeMessages: 2, detail: "conversation too short to compact" });
  assert.equal(skipped.title, "当前上下文无需压缩");
  assert.match(skipped.detail, /2 条/);
  const busy = formatCompressFeedback({ status: "busy" });
  assert.equal(busy.title, "会话正在回复中");
  const err = formatCompressFeedback({ status: "boom", detail: "Error: sess_abc stack" });
  assert.equal(err.tone, "error");
  assert.equal(err.detail.includes("sess_"), false);
});
