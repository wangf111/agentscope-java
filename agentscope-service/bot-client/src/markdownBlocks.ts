/**
 * 块级 Markdown 解析（纯 TypeScript，零依赖）。
 * 支持：标题、分隔线、围栏代码块、GFM 表格、引用块、有序/无序列表、段落。
 * 输出为结构化数据，由 React 组件以纯 JSX 渲染（不使用 dangerouslySetInnerHTML）。
 */

export type TableAlign = "left" | "center" | "right" | null;

export type MarkdownBlock =
  | { type: "heading"; level: 1 | 2 | 3 | 4 | 5 | 6; text: string }
  | { type: "hr" }
  | { type: "code"; lang: string; code: string }
  | { type: "table"; header: string[]; align: TableAlign[]; rows: string[][] }
  | { type: "blockquote"; lines: string[] }
  | { type: "list"; ordered: boolean; start: number; items: string[] }
  | { type: "paragraph"; lines: string[] };

const HR_RE = /^\s{0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/;
const FENCE_OPEN_RE = /^\s{0,3}(`{3,}|~{3,})[ \t]*([^\s`]*)/;
const HEADING_RE = /^\s{0,3}(#{1,6})(?:[ \t]+(.*?))?[ \t]*$/;
const QUOTE_RE = /^\s{0,3}>[ \t]?(.*)$/;
const UL_RE = /^\s{0,3}[-*+][ \t]+(.*)$/;
const OL_RE = /^\s{0,3}(\d{1,9})[.)][ \t]+(.*)$/;
const SEP_CELL_RE = /^:?-+:?$/;

function splitTableRow(line: string): string[] {
  let s = line.trim();
  if (s.startsWith("|")) s = s.slice(1);
  if (s.endsWith("|") && !s.endsWith("\\|")) s = s.slice(0, -1);
  const cells: string[] = [];
  let cur = "";
  for (let i = 0; i < s.length; i += 1) {
    const ch = s[i];
    if (ch === "\\" && s[i + 1] === "|") {
      cur += "|";
      i += 1;
    } else if (ch === "|") {
      cells.push(cur.trim());
      cur = "";
    } else {
      cur += ch;
    }
  }
  cells.push(cur.trim());
  return cells;
}

function parseTableSeparator(line: string): TableAlign[] | null {
  if (!line.includes("-")) return null;
  const cells = splitTableRow(line);
  if (!cells.length) return null;
  const align: TableAlign[] = [];
  for (const cell of cells) {
    if (!SEP_CELL_RE.test(cell)) return null;
    const left = cell.startsWith(":");
    const right = cell.endsWith(":");
    align.push(left && right ? "center" : right ? "right" : left ? "left" : null);
  }
  return align;
}

function isTableStart(lines: string[], i: number): boolean {
  if (i + 1 >= lines.length) return false;
  if (!lines[i].includes("|")) return false;
  return parseTableSeparator(lines[i + 1]) !== null;
}

function isBlockStart(lines: string[], i: number): boolean {
  const line = lines[i];
  return (
    HR_RE.test(line) ||
    FENCE_OPEN_RE.test(line) ||
    (HEADING_RE.test(line) && /^\s{0,3}#{1,6}([ \t]+|$)/.test(line)) ||
    QUOTE_RE.test(line) ||
    UL_RE.test(line) ||
    OL_RE.test(line) ||
    isTableStart(lines, i)
  );
}

function normalizeRow(row: string[], width: number): string[] {
  const out = row.slice(0, width);
  while (out.length < width) out.push("");
  return out;
}

export function parseMarkdownBlocks(src: string): MarkdownBlock[] {
  const lines = String(src || "").replace(/\r\n?/g, "\n").split("\n");
  const blocks: MarkdownBlock[] = [];
  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (!line.trim()) {
      i += 1;
      continue;
    }

    const fence = line.match(FENCE_OPEN_RE);
    if (fence) {
      const marker = fence[1];
      const lang = (fence[2] || "").trim();
      const buf: string[] = [];
      i += 1;
      const closeRe = new RegExp("^\\s{0,3}" + marker[0] + "{" + marker.length + ",}\\s*$");
      while (i < lines.length && !closeRe.test(lines[i])) {
        buf.push(lines[i]);
        i += 1;
      }
      if (i < lines.length) i += 1; // 跳过结束围栏；未闭合时自然结束
      blocks.push({ type: "code", lang, code: buf.join("\n") });
      continue;
    }

    if (HR_RE.test(line)) {
      blocks.push({ type: "hr" });
      i += 1;
      continue;
    }

    const heading = line.match(HEADING_RE);
    if (heading && /^\s{0,3}#{1,6}([ \t]+|$)/.test(line)) {
      const text = String(heading[2] || "").replace(/[ \t]+#+[ \t]*$/, "").trim();
      blocks.push({ type: "heading", level: heading[1].length as 1 | 2 | 3 | 4 | 5 | 6, text });
      i += 1;
      continue;
    }

    if (isTableStart(lines, i)) {
      const header = splitTableRow(line);
      const align = parseTableSeparator(lines[i + 1]) || [];
      const width = Math.max(header.length, align.length);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes("|") && !FENCE_OPEN_RE.test(lines[i])) {
        rows.push(normalizeRow(splitTableRow(lines[i]), width));
        i += 1;
      }
      const normalizedAlign: TableAlign[] = [];
      for (let c = 0; c < width; c += 1) normalizedAlign.push(align[c] ?? null);
      blocks.push({ type: "table", header: normalizeRow(header, width), align: normalizedAlign, rows });
      continue;
    }

    if (QUOTE_RE.test(line)) {
      const buf: string[] = [];
      while (i < lines.length && QUOTE_RE.test(lines[i])) {
        buf.push((lines[i].match(QUOTE_RE) || ["", ""])[1].replace(/\s+$/, ""));
        i += 1;
      }
      blocks.push({ type: "blockquote", lines: buf });
      continue;
    }

    const ul = line.match(UL_RE);
    const ol = line.match(OL_RE);
    if ((ul || ol) && !HR_RE.test(line)) {
      const ordered = Boolean(ol);
      const start = ol ? Number(ol[1]) || 1 : 1;
      const items: string[] = [];
      while (i < lines.length) {
        const cur = lines[i];
        if (HR_RE.test(cur)) break;
        const m = ordered ? cur.match(OL_RE) : cur.match(UL_RE);
        if (m) {
          items.push((ordered ? m[2] : m[1]).trim());
          i += 1;
          continue;
        }
        // 列表项的缩进续行
        if (items.length && /^[ \t]{2,}\S/.test(cur) && !isBlockStart(lines, i)) {
          items[items.length - 1] += "\n" + cur.trim();
          i += 1;
          continue;
        }
        break;
      }
      blocks.push({ type: "list", ordered, start, items });
      continue;
    }

    const para: string[] = [line];
    i += 1;
    while (i < lines.length && lines[i].trim() && !isBlockStart(lines, i)) {
      para.push(lines[i]);
      i += 1;
    }
    blocks.push({ type: "paragraph", lines: para });
  }
  return blocks;
}

/** 左侧会话列表预览：剥离常见 Markdown 标记，折叠为单行纯文本。 */
export function stripMarkdownForPreview(src: string): string {
  let s = String(src || "").replace(/\r\n?/g, "\n");
  // 围栏标记
  s = s.replace(/^[ \t]*(`{3,}|~{3,})[^\n]*$/gm, "");
  // 表格分隔行
  s = s.replace(/^[ \t]*\|?[ \t]*:?-+:?[ \t]*(\|[ \t]*:?-*:?[ \t]*)*\|?[ \t]*$/gm, "");
  // 分隔线
  s = s.replace(/^[ \t]{0,3}([-*_])(?:[ \t]*\1){2,}[ \t]*$/gm, "");
  // 标题
  s = s.replace(/^[ \t]{0,3}#{1,6}[ \t]+/gm, "");
  s = s.replace(/(^|\s)#{1,6}(?=\s)/g, "$1");
  s = s.replace(/[ \t]+#+[ \t]*$/gm, "");
  // 引用
  s = s.replace(/^[ \t]{0,3}(?:>[ \t]?)+/gm, "");
  s = s.replace(/(^|\s)>(?=\s)/g, "$1");
  // 列表
  s = s.replace(/^[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+/gm, "");
  // 图片与链接
  s = s.replace(/!\[([^\]\n]*)\]\([^)\n]*\)/g, "$1");
  s = s.replace(/\[([^\]\n]+)\]\([^)\n]*\)/g, "$1");
  // 加粗 / 斜体 / 删除线
  s = s.replace(/\*\*([^*]+)\*\*/g, "$1");
  s = s.replace(/__([^_\n]+)__/g, "$1");
  s = s.replace(/~~([^~\n]+)~~/g, "$1");
  s = s.replace(/(^|[^*\d])\*(?!\s)([^*\n]*?[^\s*])\*(?![*\d])/g, "$1$2");
  s = s.replace(/\*\*/g, "");
  // 行内代码
  s = s.replace(/`+([^`\n]*)`+/g, "$1");
  s = s.replace(/`/g, "");
  // 表格竖线
  s = s.replace(/\|/g, " ");
  // 折叠空白
  return s.replace(/\s+/g, " ").trim();
}
