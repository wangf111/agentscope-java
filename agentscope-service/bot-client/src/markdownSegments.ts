/** Split fenced code blocks from surrounding text. Code fences stay literal. */
export type MarkdownSegment = { type: "text" | "code"; text: string };

export function splitFencedCode(src: string): MarkdownSegment[] {
  const text = String(src || "").replace(/\r\n/g, "\n");
  const lines = text.split("\n");
  const out: MarkdownSegment[] = [];
  let buf: string[] = [];
  let inCode = false;
  const flush = (type: "text" | "code") => {
    if (!buf.length) return;
    out.push({ type, text: buf.join("\n") });
    buf = [];
  };
  for (const line of lines) {
    if (/^\s*```/.test(line)) {
      if (!inCode) {
        flush("text");
        inCode = true;
        buf.push(line);
      } else {
        buf.push(line);
        flush("code");
        inCode = false;
      }
      continue;
    }
    buf.push(line);
  }
  flush(inCode ? "code" : "text");
  return out;
}
