/**
 * 群消息行内 Markdown 分词。
 * 顺序：`code` -> **加粗** -> *斜体* -> @提及 -> 普通文本。
 * __ / ____ 是填空留白，不当作加粗，原样保留。
 */
export type InlineMarkdownToken = {
  type: "text" | "strong" | "em" | "code" | "mention";
  text: string;
};

// 单层成对 *斜体*：开星号前不紧邻 * 或数字；首尾内侧不紧邻空白；闭星号后不紧邻 * 或数字。
const INLINE_RE =
  /(`[^`]+`)|(\*\*[^*]+\*\*)|((?<![*\d])\*(?!\s)(?:[^*]*[^\s*])?\*(?![*\d]))|(@[\w\u4e00-\u9fa5._-]+)/g;

export function tokenizeInlineMarkdown(text: string): InlineMarkdownToken[] {
  const src = String(text || "");
  const out: InlineMarkdownToken[] = [];
  const pushText = (s: string) => {
    if (!s) return;
    const last = out[out.length - 1];
    if (last && last.type === "text") last.text += s;
    else out.push({ type: "text", text: s });
  };
  const re = new RegExp(INLINE_RE.source, "g");
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(src))) {
    if (m.index > last) pushText(src.slice(last, m.index));
    const tok = m[0];
    if (m[1] !== undefined) {
      out.push({ type: "code", text: tok.slice(1, -1) });
    } else if (m[2] !== undefined) {
      out.push({ type: "strong", text: tok.slice(2, -2) });
    } else if (m[3] !== undefined) {
      const inner = tok.slice(1, -1);
      // 空内容（如孤立的 **）不当作斜体，保持字面。
      if (inner.length > 0) out.push({ type: "em", text: inner });
      else pushText(tok);
    } else if (m[4] !== undefined && tok.length > 1) {
      out.push({ type: "mention", text: tok });
    } else {
      pushText(tok);
    }
    last = m.index + tok.length;
  }
  if (last < src.length) pushText(src.slice(last));
  return out;
}
