import React from "react";

export type ProgressFeedbackMode = "off" | "receipt" | "card";

export interface DingTalkProgressValue {
  progressFeedback: ProgressFeedbackMode;
  showThinkingSummary: boolean;
  thinkingSummaryMaxChars: number;
  aiCardTemplateId: string;
  aiCardContentKey: string;
}

export function normalizeProgressValue(props: any): DingTalkProgressValue {
  const rawMode = String(props?.progressFeedback || "card").toLowerCase();
  const mode: ProgressFeedbackMode = rawMode === "off" ? "off" : "card";
  const showThinking =
    typeof props?.showThinkingSummary === "boolean" ? props.showThinkingSummary : true;
  const maxCharsNum = Number(props?.thinkingSummaryMaxChars);
  const maxChars =
    Number.isFinite(maxCharsNum) && maxCharsNum >= 100 && maxCharsNum <= 2000
      ? Math.round(maxCharsNum)
      : 600;
  return {
    progressFeedback: mode,
    showThinkingSummary: showThinking,
    thinkingSummaryMaxChars: maxChars,
    aiCardTemplateId: typeof props?.aiCardTemplateId === "string" ? props.aiCardTemplateId : "",
    aiCardContentKey:
      typeof props?.aiCardContentKey === "string" && props.aiCardContentKey.trim()
        ? props.aiCardContentKey
        : "content",
  };
}

export function progressModeLabel(mode?: string): string {
  switch (String(mode || "card").toLowerCase()) {
    case "off":
      return "关闭思考展示（仅单条回复）";
    default:
      return "单卡片流式（无模板时静默单条回复）";
  }
}

export function DingTalkProgressFields({
  value,
  onChange,
  idPrefix = "ding",
}: {
  value: DingTalkProgressValue;
  onChange: (next: DingTalkProgressValue) => void;
  idPrefix?: string;
}) {
  const selectValue: ProgressFeedbackMode = value.progressFeedback === "off" ? "off" : "card";
  return (
    <div className="bc-section">
      <div className="cm-field">
        <label className="cm-label" htmlFor={`${idPrefix}-progress-mode`}>
          回复进度与思考展示
        </label>
        <select
          id={`${idPrefix}-progress-mode`}
          aria-label={idPrefix + "-回复进度与思考展示"}
          className="cm-select"
          value={selectValue}
          onChange={(e) =>
            onChange({
              ...value,
              progressFeedback: e.target.value as ProgressFeedbackMode,
            })
          }
        >
          <option value="card">单卡片实时流式（默认，无模板时静默单条回复）</option>
          <option value="off">关闭思考与进度展示（仅单条回复）</option>
        </select>
      </div>

      {selectValue !== "off" ? (
        <>
          <label className="cm-check-label">
            <input
              type="checkbox"
              aria-label={idPrefix + "-在卡片或回复中展示中文思考摘要与工具步骤"}
              checked={value.showThinkingSummary}
              onChange={(e) => onChange({ ...value, showThinkingSummary: e.target.checked })}
            />
            展示中文思考摘要与工具步骤（自动隐藏英文思维链）
          </label>
          <div className="cm-field">
            <label className="cm-label" htmlFor={`${idPrefix}-max-chars`}>
              思考摘要字数上限（100–2000）
            </label>
            <input
              id={`${idPrefix}-max-chars`}
              className="cm-input num"
              type="number"
              aria-label={idPrefix + "-思考摘要字数上限"}
              min={100}
              max={2000}
              step={50}
              value={value.thinkingSummaryMaxChars}
              onChange={(e) => {
                const n = Number(e.target.value);
                onChange({ ...value, thinkingSummaryMaxChars: Number.isFinite(n) ? n : 600 });
              }}
            />
          </div>
          <div className="cm-field">
            <label className="cm-label" htmlFor={`${idPrefix}-card-tpl`}>
              AI 卡片模板 ID（选填）
            </label>
            <input
              id={`${idPrefix}-card-tpl`}
              className="cm-input"
              aria-label={idPrefix + "-AI 卡片模板 ID"}
              placeholder="企业自建并发布的模板 ID，如 xxx.schema；留空则仅发单条最终回复"
              value={value.aiCardTemplateId}
              onChange={(e) => onChange({ ...value, aiCardTemplateId: e.target.value })}
            />
          </div>
          <div className="cm-field">
            <label className="cm-label" htmlFor={`${idPrefix}-card-key`}>
              流式内容字段名
            </label>
            <input
              id={`${idPrefix}-card-key`}
              className="cm-input"
              aria-label={idPrefix + "-流式内容字段名"}
              placeholder="默认 content"
              value={value.aiCardContentKey}
              onChange={(e) => onChange({ ...value, aiCardContentKey: e.target.value })}
            />
          </div>
        </>
      ) : null}
    </div>
  );
}
