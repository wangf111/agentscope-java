const PAIRED_MEMORY_CONTEXT_RE = /<memory_context>[\s\S]*?<\/memory_context>[ \t]*(?:\r?\n)*/g;

/**
 * Strip paired <memory_context>...</memory_context> blocks injected by the adapter
 * for model prompting so the UI only displays what the user actually said.
 *
 * Rules:
 * - Paired <memory_context>...</memory_context> blocks and immediate following
 *   blank lines/leading whitespace are removed.
 * - Unclosed <memory_context> tags (without a matching </memory_context>) are
 *   left untouched.
 * - If stripping leaves an empty/whitespace-only string, fall back to the
 *   original text so chat bubbles never render blank.
 */
export function stripInjectedMemoryContext(text: unknown): string {
  if (typeof text !== "string") return "";
  if (!text.includes("<memory_context>") || !text.includes("</memory_context>")) {
    return text;
  }
  const replaced = text.replace(PAIRED_MEMORY_CONTEXT_RE, "");
  if (replaced === text) {
    return text;
  }
  const cleaned = replaced.replace(/^[ \t\r\n]+/, "").replace(/[ \t\r\n]+$/, "");
  if (!cleaned) {
    return text;
  }
  return cleaned;
}
