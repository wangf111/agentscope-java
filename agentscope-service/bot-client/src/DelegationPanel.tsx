import { useEffect, useState } from "react";
import { api } from "./api";
import { startSerialPolling } from "./polling";
import { InlineMarkdown } from "./InlineMarkdown";
import { formatDelegationRole } from "./delegationRole";

type Step = {
  id: string;
  targetBotId: string;
  targetBotName?: string;
  role?: string;
  status: string;
  taskText?: string;
  outputSummary?: string;
  errorMessage?: string;
  durationMs?: number;
};

type Delegation = {
  id: string;
  chainId: string;
  coordinatorBotId?: string;
  status: string;
  stage?: string;
  roundNo: number;
  maxRounds: number;
  title?: string;
  summary?: string;
  errorMessage?: string;
  steps?: Step[];
};

const STATUS_LABEL: Record<string, string> = {
  queued: "排队中",
  running: "进行中",
  waking: "汇总中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
};

function statusClass(status: string): string {
  if (status === "completed") return "deleg-badge deleg-badge-ok";
  if (status === "failed" || status === "cancelled") return "deleg-badge deleg-badge-err";
  return "deleg-badge deleg-badge-run";
}

function activeOf(items: Delegation[]) {
  return items.filter((item) => item.status === "queued" || item.status === "running" || item.status === "waking");
}

export function DelegationPanel({ agentId }: { agentId: string }) {
  const [items, setItems] = useState<Delegation[]>([]);
  const [open, setOpen] = useState(false);
  const [userToggled, setUserToggled] = useState(false);
  const [stopping, setStopping] = useState("");

  useEffect(() => {
    setUserToggled(false);
    setOpen(false);
    let stopped = false;
    const load = async () => {
      const data = await api.botDelegations(agentId);
      if (!stopped) {
        const list: Delegation[] = Array.isArray(data?.items) ? data.items : [];
        setItems(list);
      }
    };
    load().catch(() => undefined);
    const stop = startSerialPolling(() => load().catch(() => undefined), 4000);
    return () => {
      stopped = true;
      stop();
    };
  }, [agentId]);

  const isChildBotView = items.some(
    (item) => item.coordinatorBotId !== agentId && (item.steps || []).some((s) => s.targetBotId === agentId)
  );
  const active = activeOf(items);

  useEffect(() => {
    if (userToggled || !items.length) return;
    if (active.length > 0 || isChildBotView) {
      setOpen(true);
    }
  }, [active.length, isChildBotView, items.length, userToggled]);

  if (!items.length) return null;

  const runningSteps = active.flatMap((item) => (item.steps || []).filter((s) => s.status === "queued" || s.status === "running"));
  const latest = items[0];
  const recentSteps = items
    .flatMap((item) =>
      (item.steps || [])
        .filter((s) => !isChildBotView || s.targetBotId === agentId)
        .map((s) => ({ roundNo: item.roundNo, step: s }))
    )
    .slice(0, 6);

  async function cancel(id: string) {
    setStopping(id);
    try {
      await api.cancelDelegation(id);
      const data = await api.botDelegations(agentId);
      setItems(Array.isArray(data?.items) ? data.items : []);
    } finally {
      setStopping("");
    }
  }

  return (
    <div className="delegation-wrap" data-testid="delegation-panel">
      <button
        type="button"
        className="delegation-bar"
        onClick={() => {
          setUserToggled(true);
          setOpen((v) => !v);
        }}
      >
        <span className="status-dot" />
        <span className="delegation-bar-title">
          {isChildBotView
            ? `协作执行记录 · ${recentSteps.length} 条委派任务`
            : active.length
              ? `后台协作进行中 · ${runningSteps.length || active.length} 个子任务 · 第 ${latest.roundNo}/${latest.maxRounds} 轮`
              : `后台协作记录 · 共 ${items.length} 轮 · ${STATUS_LABEL[latest.status] || latest.status}`}
        </span>
        <span className="delegation-chips">
          {recentSteps.map(({ roundNo, step }) => (
            <span className={statusClass(step.status)} key={step.id}>
              R{roundNo} @{step.targetBotName || step.targetBotId} · {STATUS_LABEL[step.status] || step.status}
            </span>
          ))}
        </span>
        <span className="delegation-bar-toggle">{open ? "收起" : "展开"}</span>
      </button>
      {open ? (
        <div className="process-panel delegation-panel" aria-label={isChildBotView ? "协作执行记录" : "协作过程"}>
          {items.map((item) => {
            const visibleSteps = (item.steps || []).filter((s) => !isChildBotView || s.targetBotId === agentId);
            if (!visibleSteps.length) return null;
            return (
              <div className="delegation-round" key={item.id}>
                <div className="process-item-head">
                  <strong>{item.title || `第 ${item.roundNo} 轮协作`}</strong>
                  <span className={statusClass(item.status)}>{STATUS_LABEL[item.status] || item.status}</span>
                  <span className="process-time">
                    第 {item.roundNo}/{item.maxRounds} 轮
                  </span>
                  {!isChildBotView && (item.status === "queued" || item.status === "running" || item.status === "waking") ? (
                    <button
                      type="button"
                      className="delegation-stop"
                      disabled={stopping === item.id}
                      onClick={() => void cancel(item.id)}
                    >
                      {stopping === item.id ? "停止中…" : "停止协作"}
                    </button>
                  ) : null}
                </div>
                {visibleSteps.map((step) => (
                  <div className="process-item" key={step.id}>
                    <div className="process-item-head">
                      <strong>@{step.targetBotName || step.targetBotId}</strong>
                      <span className={statusClass(step.status)}>{STATUS_LABEL[step.status] || step.status}</span>
                      <span className="process-time">{formatDelegationRole(step.role)}</span>
                      {typeof step.durationMs === "number" && step.durationMs > 0 ? (
                        <span className="process-time">{(step.durationMs / 1000).toFixed(1)} 秒</span>
                      ) : null}
                    </div>
                    {step.taskText ? (
                      <div className="process-task">委派任务：{step.taskText}</div>
                    ) : null}
                    {step.outputSummary ? (
                      <div className="process-content">
                        <InlineMarkdown text={step.outputSummary} />
                      </div>
                    ) : null}
                    {step.errorMessage ? (
                      <div className="deleg-error-note">失败原因：{step.errorMessage}</div>
                    ) : null}
                  </div>
                ))}
                {item.errorMessage ? <div className="deleg-error-note">{item.errorMessage}</div> : null}
              </div>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
