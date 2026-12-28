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
  outputSummary?: string;
  errorMessage?: string;
  durationMs?: number;
};

type Delegation = {
  id: string;
  chainId: string;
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

function activeOf(items: Delegation[]) {
  return items.filter((item) => item.status === "queued" || item.status === "running" || item.status === "waking");
}

export function DelegationPanel({ agentId }: { agentId: string }) {
  const [items, setItems] = useState<Delegation[]>([]);
  const [open, setOpen] = useState(false);
  const [stopping, setStopping] = useState("");

  useEffect(() => {
    let stopped = false;
    const load = async () => {
      const data = await api.botDelegations(agentId);
      if (!stopped) setItems(Array.isArray(data?.items) ? data.items : []);
    };
    load().catch(() => undefined);
    const stop = startSerialPolling(() => load().catch(() => undefined), 4000);
    return () => {
      stopped = true;
      stop();
    };
  }, [agentId]);

  if (!items.length) return null;
  const active = activeOf(items);
  const runningSteps = active.flatMap((item) => (item.steps || []).filter((s) => s.status === "queued" || s.status === "running"));
  const latest = items[0];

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
    <div className="delegation-wrap">
      <button type="button" className="delegation-bar" onClick={() => setOpen((v) => !v)}>
        <span className="status-dot" />
        <span>
          {active.length
            ? `后台协作进行中 · ${runningSteps.length || active.length} 个子任务 · 第 ${latest.roundNo}/${latest.maxRounds} 轮`
            : `后台协作记录 · ${STATUS_LABEL[latest.status] || latest.status}`}
        </span>
        <span className="delegation-bar-toggle">{open ? "收起" : "展开"}</span>
      </button>
      {open ? (
        <div className="process-panel delegation-panel" aria-label="协作过程">
          {items.map((item) => (
            <div className="delegation-round" key={item.id}>
              <div className="process-item-head">
                <strong>{item.title || `第 ${item.roundNo} 轮协作`}</strong>
                <em>{STATUS_LABEL[item.status] || item.status}</em>
                <span className="process-time">
                  第 {item.roundNo}/{item.maxRounds} 轮
                </span>
                {item.status === "queued" || item.status === "running" || item.status === "waking" ? (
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
              {(item.steps || []).map((step) => (
                <div className="process-item" key={step.id}>
                  <div className="process-item-head">
                    <strong>@{step.targetBotName || step.targetBotId}</strong>
                    <em>{STATUS_LABEL[step.status] || step.status}</em>
                    <span className="process-time">{formatDelegationRole(step.role)}</span>
                    {typeof step.durationMs === "number" && step.durationMs > 0 ? (
                      <span className="process-time">{(step.durationMs / 1000).toFixed(1)} 秒</span>
                    ) : null}
                  </div>
                  {step.outputSummary ? <div className="process-content"><InlineMarkdown text={step.outputSummary} /></div> : null}
                  {step.errorMessage ? <div className="process-task">{step.errorMessage}</div> : null}
                </div>
              ))}
              {item.errorMessage ? <div className="muted">{item.errorMessage}</div> : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}
