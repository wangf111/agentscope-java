import { useState } from "react";
import {
  DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
  DEFAULT_REJECT_CONFIRMATION_MESSAGE,
  buildConfirmationSummary,
  formatToolInputPreview,
  type ToolConfirmationBlock,
  type ToolConfirmationStatus,
} from "../toolConfirmation";

export type { ToolConfirmationBlock, ToolConfirmationStatus };

export function ToolConfirmationCard({
  item,
  onDecide,
  dockManaged = false,
  onFocusDock,
}: {
  item: ToolConfirmationBlock;
  onDecide: (toolUseId: string, allow: boolean, denyMessage?: string) => Promise<void>;
  dockManaged?: boolean;
  onFocusDock?: () => void;
}) {
  const [submitting, setSubmitting] = useState<"approve" | "reject" | null>(null);
  const [error, setError] = useState("");

  async function handle(allow: boolean) {
    if (submitting || item.status !== "pending") return;
    setError("");
    setSubmitting(allow ? "approve" : "reject");
    try {
      await onDecide(item.toolUseId, allow, allow ? undefined : DEFAULT_REJECT_CONFIRMATION_MESSAGE);
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交确认失败，请重试");
    } finally {
      setSubmitting(null);
    }
  }

  const summary = buildConfirmationSummary(item);
  const paramsText = formatToolInputPreview(item.toolInput);
  const hasParams = paramsText !== "{}" && paramsText !== "null" && paramsText !== "";
  const isAborted = item.status === "aborted";

  return (
    <div
      className={`tc-card tc-status-${item.status}${isAborted ? " is-aborted" : ""}`}
      data-tool-use-id={item.toolUseId}
      aria-disabled={isAborted || undefined}
    >
      <div className="tc-head">
        <div className="tc-title-row">
          <span className="tc-dot" aria-hidden="true" />
          <span className="tc-title">{summary.title}</span>
        </div>
        <code className="tc-tool-pill" title={item.toolName}>{item.toolName}</code>
      </div>

      {hasParams ? (
        <details className="tc-params" open={false}>
          <summary className="tc-params-summary">参数摘要（敏感字段已脱敏）</summary>
          <pre className="tc-params-pre">{paramsText}</pre>
        </details>
      ) : (
        <div className="tc-params-empty">无附加参数</div>
      )}

      {error ? <div className="tc-error" role="alert">{error}</div> : null}

      {item.status === "pending" ? (
        dockManaged ? (
          <div className="tc-dock-hint">
            <span>等待底部确认选框处理</span>
            {onFocusDock ? (
              <button type="button" className="tc-dock-focus-btn" onClick={onFocusDock}>
                展开确认选框
              </button>
            ) : null}
          </div>
        ) : (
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
        )
      ) : item.status === "approved" ? (
        <div className="tc-status-bar">
          <span className="tc-badge tc-badge-approved">已通过，继续执行</span>
        </div>
      ) : item.status === "aborted" ? (
        <div className="tc-status-bar">
          <span className="tc-badge tc-badge-aborted">已终止</span>
          <span className="tc-deny-note">
            {item.denyMessage || DEFAULT_ABORTED_CONFIRMATION_MESSAGE}
          </span>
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
