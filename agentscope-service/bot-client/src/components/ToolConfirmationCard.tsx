import { useState } from "react";
import {
  isDynamicQuestionTool,
  normalizeDynamicQuestionInput,
  parseUserAnswerMessage,
} from "../floatingQuestion";
import {
  DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
  DEFAULT_REJECT_CONFIRMATION_MESSAGE,
  buildConfirmationSummary,
  extractApprovalMeta,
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

  const isAborted = item.status === "aborted";

  if (isDynamicQuestionTool(item.toolName)) {
    const question = normalizeDynamicQuestionInput(item.toolUseId, item.toolInput);
    const parsedAnswer = parseUserAnswerMessage(item.denyMessage);
    const isAnswered =
      item.status === "approved" ||
      (item.status === "rejected" &&
        (parsedAnswer.kind === "choice" || parsedAnswer.kind === "note"));
    const visualStatusClass = isAnswered
      ? "tc-status-answered"
      : `tc-status-${item.status}`;

    return (
      <div
        className={`tc-card is-dynamic-question ${visualStatusClass}${isAborted ? " is-aborted" : ""}`}
        data-tool-use-id={item.toolUseId}
        data-dynamic-question="true"
        aria-disabled={isAborted || undefined}
      >
        <div className="tc-head">
          <div className="tc-title-row">
            <span className="tc-dot" aria-hidden="true" />
            <span className="tc-title">{question.title}</span>
          </div>
        </div>

        {question.description ? (
          <p className="tc-dynamic-desc">{question.description}</p>
        ) : null}

        {item.status === "pending" ? (
          <div className="tc-dock-hint">
            <span>等待在底部选框作答</span>
            {onFocusDock ? (
              <button type="button" className="tc-dock-focus-btn" onClick={onFocusDock}>
                展开选框
              </button>
            ) : null}
          </div>
        ) : item.status === "approved" ? (
          <div className="tc-status-bar">
            <span className="tc-badge tc-badge-answered">已确认</span>
            <span className="tc-answer-text">用户已确认继续</span>
          </div>
        ) : item.status === "aborted" ? (
          <div className="tc-status-bar">
            <span className="tc-badge tc-badge-aborted">已终止</span>
            <span className="tc-deny-note">
              {item.denyMessage || DEFAULT_ABORTED_CONFIRMATION_MESSAGE}
            </span>
          </div>
        ) : parsedAnswer.kind === "choice" ? (
          <div className="tc-status-bar">
            <span className="tc-badge tc-badge-answered">已选择</span>
            <span className="tc-answer-text">{parsedAnswer.text}</span>
          </div>
        ) : parsedAnswer.kind === "note" ? (
          <div className="tc-status-bar">
            <span className="tc-badge tc-badge-note">已补充意见</span>
            <span className="tc-answer-text">{parsedAnswer.text}</span>
          </div>
        ) : (
          <div className="tc-status-bar">
            <span className="tc-badge tc-badge-rejected">已取消</span>
            {item.denyMessage ? <span className="tc-deny-note">{item.denyMessage}</span> : null}
          </div>
        )}
      </div>
    );
  }

  const summary = buildConfirmationSummary(item);
  const approvalMeta = extractApprovalMeta(item.toolInput);
  const displayTitle = approvalMeta?.displayName || summary.title;
  const isTimedOut = Boolean(item.denyMessage && /超时|timed?\s*out/i.test(item.denyMessage));
  const paramsText = formatToolInputPreview(item.toolInput);
  const hasParams = paramsText !== "{}" && paramsText !== "null" && paramsText !== "";

  return (
    <div
      className={`tc-card tc-status-${item.status}${isAborted ? " is-aborted" : ""}`}
      data-tool-use-id={item.toolUseId}
      aria-disabled={isAborted || undefined}
    >
      <div className="tc-head">
        <div className="tc-title-row">
          <span className="tc-dot" aria-hidden="true" />
          <span className="tc-title">{displayTitle}</span>
        </div>
        <code className="tc-tool-pill" title={item.toolName}>{item.toolName}</code>
      </div>

      {approvalMeta ? (
        <div className="tc-meta-row">
          <span className={approvalMeta.hardBoundary ? "tc-meta-pill tc-meta-pill--redline" : "tc-meta-pill"}>
            {approvalMeta.sourceLabel}
          </span>
          <span className="tc-meta-pill">影响范围：{approvalMeta.impactScopeLabel}</span>
          {approvalMeta.reason ? <span className="tc-meta-reason">{approvalMeta.reason}</span> : null}
        </div>
      ) : null}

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
          <span className="tc-badge tc-badge-rejected">{isTimedOut ? "已超时，未执行" : "已终止该工具调用"}</span>
          {item.denyMessage ? <span className="tc-deny-note">{item.denyMessage}</span> : null}
        </div>
      )}
    </div>
  );
}
