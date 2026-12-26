import { useEffect, useRef, useState } from "react";
import {
  clampQuestionPageIndex,
  isEditableTarget,
  stepQuestionPageIndex,
  type FloatingQuestionItem,
  type FloatingQuestionOption,
  type FloatingQuestionOptionTone,
  type FloatingQuestionTone,
} from "../floatingQuestion";

export type {
  FloatingQuestionItem,
  FloatingQuestionOption,
  FloatingQuestionOptionTone,
  FloatingQuestionTone,
};

export interface FloatingQuestionPopoverProps {
  items: FloatingQuestionItem[];
  collapsed: boolean;
  onCollapsedChange: (collapsed: boolean) => void;
  onSelectOption: (itemId: string, option: FloatingQuestionOption) => Promise<void>;
  onSubmitCustom?: (itemId: string, text: string) => Promise<void>;
  collapsedText?: (count: number) => string;
  ariaLabel?: string;
}

export function FloatingQuestionPopover({
  items,
  collapsed,
  onCollapsedChange,
  onSelectOption,
  onSubmitCustom,
  collapsedText,
  ariaLabel = "待确认操作",
}: FloatingQuestionPopoverProps) {
  const [pageIndex, setPageIndex] = useState(0);
  const [detailsOpen, setDetailsOpen] = useState(false);
  const [customText, setCustomText] = useState("");
  const [composing, setComposing] = useState(false);
  const [submittingId, setSubmittingId] = useState<string | null>(null);
  const [error, setError] = useState("");
  const customInputRef = useRef<HTMLInputElement>(null);

  const total = items.length;
  const safeIndex = clampQuestionPageIndex(pageIndex, total);
  const current = total > 0 ? items[safeIndex] : null;
  const currentId = current?.id || "";

  useEffect(() => {
    setPageIndex((prev) => clampQuestionPageIndex(prev, total));
  }, [total]);

  useEffect(() => {
    setDetailsOpen(false);
    setCustomText("");
    setError("");
  }, [currentId]);

  async function handleSelectOption(option: FloatingQuestionOption) {
    if (!current || submittingId) return;
    setError("");
    setSubmittingId(option.id);
    try {
      await onSelectOption(current.id, option);
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交失败，请重试");
    } finally {
      setSubmittingId(null);
    }
  }

  async function handleSubmitCustom() {
    if (!current || submittingId || !onSubmitCustom) return;
    const trimmed = customText.trim();
    if (!trimmed) return;
    setError("");
    setSubmittingId("__custom__");
    try {
      await onSubmitCustom(current.id, trimmed);
      setCustomText("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交补充意见失败，请重试");
    } finally {
      setSubmittingId(null);
    }
  }

  useEffect(() => {
    if (!current || collapsed) return;
    const activeItem = current;
    function onKeyDown(event: KeyboardEvent) {
      if (submittingId) return;
      if (event.metaKey || event.ctrlKey || event.altKey) return;

      const targetEditable =
        isEditableTarget(event.target) || isEditableTarget(document.activeElement);

      if (event.key === "Escape") {
        if (!targetEditable) {
          event.preventDefault();
          onCollapsedChange(true);
        }
        return;
      }

      if (targetEditable) return;

      if (/^[1-9]$/.test(event.key)) {
        const idx = Number(event.key) - 1;
        const option = activeItem.options[idx];
        if (option) {
          event.preventDefault();
          void handleSelectOption(option);
        }
      }
    }

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [current, collapsed, submittingId, onCollapsedChange]);

  if (!current) return null;

  if (collapsed) {
    return (
      <div className="wb-confirm-dock" data-testid="workbuddy-confirm-dock">
        <button
          type="button"
          className="wb-confirm-collapsed"
          onClick={() => onCollapsedChange(false)}
          data-testid="workbuddy-confirm-expand"
        >
          <span className="wb-confirm-collapsed-dot" aria-hidden="true" />
          <span className="wb-confirm-collapsed-text">
            {collapsedText ? (
              collapsedText(total)
            ) : (
              <>
                有 <strong className="num">{total}</strong> 项操作待确认 · 点击展开
              </>
            )}
          </span>
          <span className="wb-confirm-collapsed-action" aria-hidden="true">
            展开 ↑
          </span>
        </button>
      </div>
    );
  }

  const showDetails = Boolean(current.detailTitle || current.detailContent);
  const showCustom = current.allowCustom !== false && Boolean(onSubmitCustom);
  const trimmedCustom = customText.trim();
  const canSendCustom = trimmedCustom.length > 0 && submittingId === null;

  return (
    <div className="wb-confirm-dock" data-testid="workbuddy-confirm-dock">
      <section
        className="wb-confirm-card"
        role="region"
        aria-label={ariaLabel}
        data-tool-use-id={current.id}
        data-question-id={current.id}
      >
        <div className="wb-confirm-head">
          <div className="wb-confirm-heading">
            <h3 className="wb-confirm-title">{current.title}</h3>
            {current.description ? (
              <p className="wb-confirm-subtitle">{current.description}</p>
            ) : null}
          </div>

          <div className="wb-confirm-controls">
            <div className="wb-confirm-pager" aria-label="切换待处理项">
              <button
                type="button"
                className="wb-confirm-pager-btn"
                disabled={total <= 1 || safeIndex <= 0 || submittingId !== null}
                onClick={() => setPageIndex((prev) => stepQuestionPageIndex(prev, -1, total))}
                aria-label="上一条"
                data-testid="workbuddy-confirm-prev"
              >
                &lt;
              </button>
              <span className="wb-confirm-page-num num" data-testid="workbuddy-confirm-page">
                {safeIndex + 1}/{total}
              </span>
              <button
                type="button"
                className="wb-confirm-pager-btn"
                disabled={total <= 1 || safeIndex >= total - 1 || submittingId !== null}
                onClick={() => setPageIndex((prev) => stepQuestionPageIndex(prev, 1, total))}
                aria-label="下一条"
                data-testid="workbuddy-confirm-next"
              >
                &gt;
              </button>
            </div>

            <button
              type="button"
              className="wb-confirm-close"
              onClick={() => onCollapsedChange(true)}
              aria-label="收起选框"
              title="收起选框"
              data-testid="workbuddy-confirm-close"
            >
              ×
            </button>
          </div>
        </div>

        {showDetails ? (
          <div className="wb-confirm-details-wrap">
            <button
              type="button"
              className="wb-confirm-details-toggle"
              aria-expanded={detailsOpen}
              onClick={() => setDetailsOpen((open) => !open)}
              data-testid="workbuddy-confirm-params-toggle"
            >
              <span>
                {detailsOpen
                  ? `收起${current.detailTitle || "详情"}`
                  : `查看${current.detailTitle || "详情"}`}
              </span>
              {current.detailBadge ? (
                <code className="wb-confirm-tool-code" title={current.detailBadge}>
                  {current.detailBadge}
                </code>
              ) : null}
            </button>
            {detailsOpen ? (
              <div className="wb-confirm-details-body" data-testid="workbuddy-confirm-params-body">
                {current.detailContent ? (
                  <pre className="wb-confirm-params-pre">{current.detailContent}</pre>
                ) : (
                  <div className="wb-confirm-params-empty">无附加参数</div>
                )}
              </div>
            ) : null}
          </div>
        ) : null}

        {error ? (
          <div className="wb-confirm-error" role="alert">
            {error}
          </div>
        ) : null}

        {current.options.length > 0 ? (
          <div className="wb-confirm-options" role="list">
            {current.options.map((option, index) => {
              const isSubmittingThis = submittingId === option.id;
              const toneClass =
                option.tone === "primary"
                  ? " is-primary"
                  : option.tone === "danger"
                    ? " is-danger"
                    : index === 0 && !option.tone
                      ? " is-primary"
                      : "";
              return (
                <button
                  key={option.id}
                  type="button"
                  role="listitem"
                  className={`wb-confirm-option${toneClass}${isSubmittingThis ? " is-submitting" : ""}`}
                  disabled={submittingId !== null}
                  onClick={() => void handleSelectOption(option)}
                  data-testid={`workbuddy-confirm-opt-${index + 1}`}
                >
                  <span className="wb-confirm-num num" aria-hidden="true">
                    {index + 1}
                  </span>
                  <span className="wb-confirm-option-body">
                    <span className="wb-confirm-option-label">{option.label}</span>
                    {option.description ? (
                      <span className="wb-confirm-option-desc">{option.description}</span>
                    ) : null}
                  </span>
                  <span className="wb-confirm-arrow" aria-hidden="true">
                    {isSubmittingThis ? "…" : "→"}
                  </span>
                </button>
              );
            })}
          </div>
        ) : null}

        {showCustom ? (
          <div className="wb-confirm-other">
            <span className="wb-confirm-other-icon" aria-hidden="true">
              <svg
                viewBox="0 0 16 16"
                width="15"
                height="15"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              >
                <path d="M11.5 2.5a1.414 1.414 0 0 1 2 2L5.25 12.75 2 13.75l1-3.25L11.5 2.5z" />
              </svg>
            </span>
            <input
              ref={customInputRef}
              type="text"
              className="wb-confirm-other-input"
              value={customText}
              placeholder={current.customPlaceholder || "其他补充…"}
              disabled={submittingId !== null}
              onChange={(e) => setCustomText(e.target.value)}
              onCompositionStart={() => setComposing(true)}
              onCompositionEnd={() => setComposing(false)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !composing && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void handleSubmitCustom();
                }
              }}
              aria-label={current.customPlaceholder || "其他补充意见"}
              data-testid="workbuddy-confirm-other-input"
            />
            <button
              type="button"
              className="wb-confirm-send"
              disabled={!canSendCustom}
              onClick={() => void handleSubmitCustom()}
              aria-label="提交补充意见"
              title="提交补充意见"
              data-testid="workbuddy-confirm-other-send"
            >
              <svg
                viewBox="0 0 16 16"
                width="15"
                height="15"
                fill="none"
                stroke="currentColor"
                strokeWidth="1.8"
                strokeLinecap="round"
                strokeLinejoin="round"
                aria-hidden="true"
              >
                <path d="M8 12.5V3.5" />
                <path d="M4.25 7.25 8 3.5l3.75 3.75" />
              </svg>
            </button>
          </div>
        ) : null}
      </section>
    </div>
  );
}
