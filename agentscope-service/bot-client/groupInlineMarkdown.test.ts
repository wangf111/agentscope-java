import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { tokenizeInlineMarkdown, type InlineMarkdownToken } from "./src/groupInlineMarkdown.ts";

const types = (s: string) => tokenizeInlineMarkdown(s).map((t) => t.type + ":" + t.text);
const joined = (toks: InlineMarkdownToken[]) =>
  toks.map((t) => (t.type === "strong" ? "**" + t.text + "**" : t.type === "em" ? "*" + t.text + "*" : t.type === "code" ? "`" + t.text + "`" : t.text)).join("");
const noEm = (s: string) => {
  const toks = tokenizeInlineMarkdown(s);
  assert.equal(toks.some((t) => t.type === "em"), false, "should not produce em: " + s);
  assert.equal(joined(toks), s, "literal text preserved: " + s);
};

describe("tokenizeInlineMarkdown: italics", () => {
  it("renders the real analyst sample as em", () => {
    const s = "*（本部分为分析师独立交付内容，未做最终选型结论，可直接用于汇总成文。）*";
    assert.deepEqual(tokenizeInlineMarkdown(s), [
      { type: "em", text: "（本部分为分析师独立交付内容，未做最终选型结论，可直接用于汇总成文。）" },
    ]);
  });
  it("handles single-character italics", () => {
    assert.deepEqual(tokenizeInlineMarkdown("*注*"), [{ type: "em", text: "注" }]);
  });
  it("handles italics in the middle of a sentence", () => {
    assert.deepEqual(types("这是*重点*内容"), ["text:这是", "em:重点", "text:内容"]);
  });
  it("allows spaces inside italics", () => {
    assert.deepEqual(tokenizeInlineMarkdown("*foo bar*"), [{ type: "em", text: "foo bar" }]);
  });
  it("handles several italics on one line", () => {
    assert.deepEqual(types("*甲* 与 *乙*"), ["em:甲", "text: 与 ", "em:乙"]);
  });
});

describe("tokenizeInlineMarkdown: bold", () => {
  it("keeps **bold** as strong", () => {
    assert.deepEqual(tokenizeInlineMarkdown("**首选【A】**"), [{ type: "strong", text: "首选【A】" }]);
  });
  it("mixes bold and italics on one line", () => {
    assert.deepEqual(types("**加粗** 和 *斜体* 以及 **再加粗**"), [
      "strong:加粗", "text: 和 ", "em:斜体", "text: 以及 ", "strong:再加粗",
    ]);
  });
  it("does not turn ***bold italic*** into a broken em", () => {
    const toks = tokenizeInlineMarkdown("***粗斜体***");
    assert.equal(toks.some((t) => t.type === "em"), false);
    assert.equal(joined(toks), "***粗斜体***");
  });
});

describe("tokenizeInlineMarkdown: code", () => {
  it("keeps markers inside code literal", () => {
    assert.deepEqual(tokenizeInlineMarkdown("`*斜体* **加粗** @user __`"), [
      { type: "code", text: "*斜体* **加粗** @user __" },
    ]);
  });
  it("keeps code next to italics", () => {
    assert.deepEqual(types("*斜体* `*x*`"), ["em:斜体", "text: ", "code:*x*"]);
  });
});

describe("tokenizeInlineMarkdown: mentions", () => {
  it("recognizes @mentions", () => {
    assert.deepEqual(types("@调研员 请对比 @分析师"), ["mention:@调研员", "text: 请对比 ", "mention:@分析师"]);
  });
});

describe("tokenizeInlineMarkdown: underscore blanks", () => {
  it("keeps __ and ____ literal", () => {
    assert.deepEqual(tokenizeInlineMarkdown("飞书 __、钉钉 ____"), [{ type: "text", text: "飞书 __、钉钉 ____" }]);
    assert.deepEqual(tokenizeInlineMarkdown("__加粗__"), [{ type: "text", text: "__加粗__" }]);
  });
  it("keeps the QA template line bold and blanks intact", () => {
    const s = "> 综合六维加权评估，三家总分分别为：飞书 __、钉钉 __、企业微信 __。**首选【A】**：其在【核心取胜维度】显著领先，三年 TCO 较【B】低/持平（差额 __ 万元），满足【核心诉求】；**备选【B】**：若出现【预算收紧/集成无法完成等触发条件】可切换；建议分三阶段落地：**试点（__ 周）→ 全量推广（__ 周）→ 验收复盘（__ 周）**；在【验收指标：活跃率 ≥ __%、关键集成全部通过】达成前，保留对【C】的商务关系作为对冲。";
    const toks = tokenizeInlineMarkdown(s);
    assert.deepEqual(toks.filter((t) => t.type === "strong").map((t) => t.text), [
      "首选【A】",
      "备选【B】",
      "试点（__ 周）→ 全量推广（__ 周）→ 验收复盘（__ 周）",
    ]);
    assert.equal(toks.some((t) => t.type === "em"), false);
    const plain = toks.map((t) => t.text).join("");
    assert.equal((plain.match(/__/g) || []).length, 8);
    assert.equal(plain.includes("**"), false);
    assert.equal(joined(toks), s);
  });
});

describe("tokenizeInlineMarkdown: stray asterisks stay literal", () => {
  for (const s of ["*", "散落 * 星号", "未闭合 *foo", "*foo", "3 * 4", "a * b * c", "3*4*5", "* 空格开头*", "*空格结尾 *", "**", "***", "2*3", "面积=长*宽"]) {
    it("literal: " + s, () => noEm(s));
  }
});
