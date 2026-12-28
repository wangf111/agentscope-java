/**
 * 群消息行内 Markdown 分词。
 * 顺序：`code` -> [文字](链接) -> **加粗** -> *斜体* -> @提及 -> 普通文本。
 * __ / ____ 是填空留白，不当作加粗，原样保留。
 * 链接仅放行 http:// 与 https://，其他协议（javascript:、data: 等）保持字面文本。
 */
export type InlineMarkdownToken = {
  type: "text" | "strong" | "em" | "code" | "mention" | "link";
  text: string;
  href?: string;
};

// 单层成对 *斜体*：开星号前不紧邻 * 或数字；首尾内侧不紧邻空白；闭星号后不紧邻 * 或数字。
const INLINE_RE =
  /(`[^`]+`)|(!?\[[^\]\n]*\]\([^)\s]*\))|(\*\*[^*]+\*\*)|((?<![*\d])\*(?!\s)(?:[^*]*[^\s*])?\*(?![*\d]))|(@[\w\u4e00-\u9fa5._-]+)/g;

/** 仅允许 http/https 链接；返回规范化后的 href，否则返回 null。 */
export function safeHttpHref(raw: string): string | null {
  const href = String(raw || "").trim();
  if (!href || /[\s<>"'`]/.test(href)) return null;
  if (!/^https?:\/\//i.test(href)) return null;
  try {
    const parsed = new URL(href);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  } catch {
    return null;
  }
  return href;
}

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
      const link = tok.match(/^(!?)\[([^\]\n]*)\]\(([^)\s]*)\)$/);
      const href = link && !link[1] ? safeHttpHref(link[3]) : null;
      if (link && href && link[2].trim()) {
        out.push({ type: "link", text: link[2], href });
      } else {
        // 非 http/https 协议、图片语法或空文字：保持字面文本，绝不渲染 <a>。
        pushText(tok);
      }
    } else if (m[3] !== undefined) {
      out.push({ type: "strong", text: tok.slice(2, -2) });
    } else if (m[4] !== undefined) {
      const inner = tok.slice(1, -1);
      // 空内容（如孤立的 **）不当作斜体，保持字面。
      if (inner.length > 0) out.push({ type: "em", text: inner });
      else pushText(tok);
    } else if (m[5] !== undefined && tok.length > 1) {
      out.push({ type: "mention", text: tok });
    } else {
      pushText(tok);
    }
    last = m.index + tok.length;
  }
  if (last < src.length) pushText(src.slice(last));
  return out;
}
