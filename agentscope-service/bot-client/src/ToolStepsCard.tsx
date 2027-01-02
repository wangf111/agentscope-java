import { useEffect, useState } from "react";
import {
  formatDuration,
  inputPreview,
  statusLabel,
  summarizeToolSteps,
  type ToolStep,
} from "./toolSteps";

function ToolStepRow({ step, defaultDetailOpen = false }: { step: ToolStep; defaultDetailOpen?: boolean }) {
  const [open, setOpen] = useState(defaultDetailOpen);
  const input = inputPreview(step.toolInput);
  const output = step.toolOutputPreview;
  const hasDetail = Boolean(input || output);
  const duration = formatDuration(step.durationMs);
  return (
    <li className={"tool-step tool-step-" + step.status}>
      <button
        type="button"
        className="tool-step-row"
        aria-expanded={hasDetail ? open : undefined}
        disabled={!hasDetail}
        onClick={() => setOpen((value) => !value)}
      >
        <span className={"tool-step-dot " + step.status} aria-hidden="true" />
        <span className="tool-step-name" title={step.toolName}>{step.toolName}</span>
        <span className={"tool-step-badge " + step.status}>{statusLabel(step.status)}</span>
        {duration ? <span className="tool-step-duration">{duration}</span> : null}
        {hasDetail ? <span className="tool-step-caret" aria-hidden="true">{open ? "▾" : "▸"}</span> : null}
      </button>
      {hasDetail && open ? (
        <div className="tool-step-detail">
          {input ? (
            <div className="tool-step-detail-block">
              <div className="tool-step-detail-label">入参</div>
              <pre className="tool-step-detail-pre">{input}</pre>
            </div>
          ) : null}
          {output ? (
            <div className="tool-step-detail-block">
              <div className="tool-step-detail-label">
                结果
                {step.truncated ? <span className="tool-step-truncated-note">（输出已截断）</span> : null}
              </div>
              <pre className="tool-step-detail-pre tool-step-output-pre">{output}</pre>
            </div>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}

/** 聊天气泡内的轻量可折叠工具调用步骤卡片：执行中默认展开，完成后自动收起（尊重用户手动切换）。 */
export function ToolStepsCard({
  steps,
  defaultOpen = false,
  defaultDetailOpen = false,
}: {
  steps: ToolStep[];
  /** 仅用于测试/受控初始态；已完成历史默认折叠，执行中自动展开。 */
  defaultOpen?: boolean;
  defaultDetailOpen?: boolean;
}) {
  const summary = steps.length ? summarizeToolSteps(steps) : null;
  const isRunning = Boolean(summary?.running);
  const [open, setOpen] = useState(defaultOpen || isRunning);
  const [userToggled, setUserToggled] = useState(false);

  useEffect(() => {
    if (userToggled) return;
    setOpen(defaultOpen || isRunning);
  }, [defaultOpen, isRunning, userToggled]);

  if (!steps.length || !summary) return null;
  return (
    <div className={"tool-steps" + (open ? " open" : "") + (summary.running ? " running" : "")} data-testid="tool-steps">
      <button
        type="button"
        className="tool-steps-toggle"
        aria-expanded={open}
        onClick={() => {
          setUserToggled(true);
          setOpen((value) => !value);
        }}
      >
        {summary.running ? (
          <span className="tool-steps-dot running" aria-hidden="true" />
        ) : summary.failed ? (
          <span className="tool-steps-dot error" aria-hidden="true" />
        ) : (
          <span className="tool-steps-dot done" aria-hidden="true" />
        )}
        <span className="tool-steps-text">{summary.text}</span>
        <span className="tool-steps-caret" aria-hidden="true">{open ? "▾" : "▸"}</span>
      </button>
      {open ? (
        <ol className="tool-steps-list">
          {steps.map((step) => (
            <ToolStepRow key={step.key} step={step} defaultDetailOpen={defaultDetailOpen} />
          ))}
        </ol>
      ) : null}
    </div>
  );
}
