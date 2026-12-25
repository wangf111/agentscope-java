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
  const rawMode = String(props?.progressFeedback || "receipt").toLowerCase();
  const mode: ProgressFeedbackMode =
    rawMode === "off" || rawMode === "card" ? rawMode : "receipt";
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
  switch (String(mode || "receipt").toLowerCase()) {
    case "card":
      return "AI 卡片流式";
    case "off":
      return "关闭进度反馈";
    default:
      return "即时回执 + 思考摘要";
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
          value={value.progressFeedback}
          onChange={(e) =>
            onChange({
              ...value,
              progressFeedback: e.target.value as ProgressFeedbackMode,
            })
          }
        >
          <option value="receipt">即时回执 + 思考摘要（推荐）</option>
          <option value="card">AI 卡片流式更新</option>
          <option value="off">关闭</option>
        </select>
      </div>

      {value.progressFeedback !== "off" ? (
        <>
          <label className="cm-check-label">
            <input
              type="checkbox"
              aria-label={idPrefix + "-在回复中附带思考摘要与工具步骤"}
              checked={value.showThinkingSummary}
              onChange={(e) => onChange({ ...value, showThinkingSummary: e.target.checked })}
            />
            附带思考摘要与工具步骤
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
        </>
      ) : null}

      {value.progressFeedback === "card" ? (
        <>
          <div className="cm-field">
            <label className="cm-label" htmlFor={`${idPrefix}-card-tpl`}>
              AI 卡片模板 ID
            </label>
            <input
              id={`${idPrefix}-card-tpl`}
              className="cm-input"
              aria-label={idPrefix + "-AI 卡片模板 ID"}
              placeholder="如 xxx.schema"
              value={value.aiCardTemplateId}
              onChange={(e) => onChange({ ...value, aiCardTemplateId: e.target.value })}
            />
          </div>
          <div className="cm-field">
            <label className="cm-label" htmlFor={`${idPrefix}-card-key`}>
              内容字段名
            </label>
            <input
              id={`${idPrefix}-card-key`}
              className="cm-input"
              aria-label={idPrefix + "-内容字段名"}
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
