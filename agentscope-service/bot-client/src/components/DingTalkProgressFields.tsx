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
    <div style={{ display: "flex", flexDirection: "column", gap: 6, width: "100%" }}>
      <label className="muted" style={{ display: "flex", flexDirection: "column", gap: 4, fontSize: 12 }}>
        回复进度与思考展示
        <select
          aria-label={idPrefix + "-回复进度与思考展示"}
          value={value.progressFeedback}
          onChange={(e) =>
            onChange({
              ...value,
              progressFeedback: e.target.value as ProgressFeedbackMode,
            })
          }
          style={{ padding: "4px 8px", height: 34, lineHeight: "22px", width: "100%", flex: "none", borderRadius: 8, border: "1px solid var(--border, #d9dce3)", fontSize: 12, background: "#fff" }}
        >
          <option value="receipt">即时回执 + 思考摘要（推荐）</option>
          <option value="card">AI 卡片流式更新（需卡片模板与权限）</option>
          <option value="off">关闭</option>
        </select>
      </label>

      {value.progressFeedback !== "off" ? (
        <>
          <label className="muted" style={{ display: "inline-flex", alignItems: "center", gap: 4, fontSize: 12 }}>
            <input
              type="checkbox"
              aria-label={idPrefix + "-在回复中附带思考摘要与工具步骤"}
              checked={value.showThinkingSummary}
              onChange={(e) => onChange({ ...value, showThinkingSummary: e.target.checked })}
            />
            在回复中附带思考摘要与工具步骤
          </label>
          <label className="muted" style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 12 }}>
            思考摘要字数上限
            <input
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
              style={{ width: 88 }}
            />
          </label>
        </>
      ) : null}

      {value.progressFeedback === "card" ? (
        <>
          <input
            aria-label={idPrefix + "-AI 卡片模板 ID"}
            placeholder="AI 卡片模板 ID（如 xxx.schema）"
            style={{ height: 34, flex: "none" }}
            value={value.aiCardTemplateId}
            onChange={(e) => onChange({ ...value, aiCardTemplateId: e.target.value })}
          />
          <input
            aria-label={idPrefix + "-内容字段名"}
            placeholder="内容字段名（默认 content）"
            style={{ height: 34, flex: "none" }}
            value={value.aiCardContentKey}
            onChange={(e) => onChange({ ...value, aiCardContentKey: e.target.value })}
          />
        </>
      ) : null}
    </div>
  );
}
