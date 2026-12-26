import { useState } from "react";

export interface ToolConfirmationBlock {
  type?: "tool_confirmation";
  toolUseId: string;
  toolName: string;
  toolInput?: unknown;
  status: "pending" | "approved" | "rejected";
  denyMessage?: string;
}

const SENSITIVE_KEY_RE =
  /token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key/i;

function sanitizePreview(value: unknown, depth = 0): unknown {
  if (value == null || depth > 5) return value;
  if (typeof value === "string") {
    return value.length > 400 ? value.slice(0, 400) + "…" : value;
  }
  if (typeof value !== "object") return value;
  if (Array.isArray(value)) return value.slice(0, 20).map((item) => sanitizePreview(item, depth + 1));
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (SENSITIVE_KEY_RE.test(k) && v !== undefined && v !== null && v !== "") {
      out[k] = "********";
    } else {
      out[k] = sanitizePreview(v, depth + 1);
    }
  }
  return out;
}

function formatParams(input: unknown): string {
  const safe = sanitizePreview(input ?? {});
  if (typeof safe === "string") return safe.trim() || "{}";
  try {
    return JSON.stringify(safe, null, 2);
  } catch {
    return String(safe ?? "{}");
  }
}

export function ToolConfirmationCard({
  item,
  onDecide,
}: {
  item: ToolConfirmationBlock;
  onDecide: (toolUseId: string, allow: boolean, denyMessage?: string) => Promise<void>;
}) {
  const [submitting, setSubmitting] = useState<"approve" | "reject" | null>(null);
  const [error, setError] = useState("");

  async function handle(allow: boolean) {
    if (submitting || item.status !== "pending") return;
    setError("");
    setSubmitting(allow ? "approve" : "reject");
    try {
      await onDecide(item.toolUseId, allow, allow ? undefined : "用户终止了该工具调用");
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交确认失败，请重试");
    } finally {
      setSubmitting(null);
    }
  }

  const paramsText = formatParams(item.toolInput);
  const hasParams = paramsText !== "{}" && paramsText !== "null" && paramsText !== "";

  return (
    <div className={`tc-card tc-status-${item.status}`} data-tool-use-id={item.toolUseId}>
      <div className="tc-head">
        <div className="tc-title-row">
          <span className="tc-dot" aria-hidden="true" />
          <span className="tc-title">需要确认工具调用</span>
        </div>
        <code className="tc-tool-pill" title={item.toolName}>{item.toolName}</code>
      </div>

      {hasParams ? (
        <details className="tc-params" open>
          <summary className="tc-params-summary">参数摘要（敏感字段已脱敏）</summary>
          <pre className="tc-params-pre">{paramsText}</pre>
        </details>
      ) : (
        <div className="tc-params-empty">无附加参数</div>
      )}

      {error ? <div className="tc-error" role="alert">{error}</div> : null}

      {item.status === "pending" ? (
        <div className="tc-actions">
          <button
            type="button"
            className="tc-btn tc-btn-approve"
            disabled={submitting !== null}
            onClick={() => handle(true)}
          >
            {submitting === "approve" ? "提交中…" : "通过"}
          </button>
          <button
            type="button"
            className="tc-btn tc-btn-reject"
            disabled={submitting !== null}
            onClick={() => handle(false)}
          >
            {submitting === "reject" ? "提交中…" : "终止"}
          </button>
        </div>
      ) : item.status === "approved" ? (
        <div className="tc-status-bar">
          <span className="tc-badge tc-badge-approved">已通过，继续执行</span>
        </div>
      ) : (
        <div className="tc-status-bar">
          <span className="tc-badge tc-badge-rejected">已终止该工具调用</span>
          {item.denyMessage ? <span className="tc-deny-note">{item.denyMessage}</span> : null}
        </div>
      )}
    </div>
  );
}
