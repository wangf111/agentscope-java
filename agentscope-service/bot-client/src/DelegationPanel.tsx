import { useEffect, useState } from "react";
import { api } from "./api";
import { startSerialPolling } from "./polling";
import { InlineMarkdown } from "./InlineMarkdown";
import { formatDelegationRole } from "./delegationRole";
import { ToolStepsCard } from "./ToolStepsCard";
import { toolStepsFromDelegationEvents } from "./toolSteps";

export type DelegationStep = {
  id: string;
  seq?: number;
  targetBotId: string;
  targetBotName?: string;
  role?: string;
  status: string;
  scopeSessionId?: string;
  taskText?: string;
  outputSummary?: string;
  errorMessage?: string;
  durationMs?: number;
  toolEvents?: unknown[];
};

export type DelegationRecord = {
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
  resumable?: boolean;
  steps?: DelegationStep[];
};

type DelegationListener = (items: DelegationRecord[]) => void;
const delegationCache = new Map<string, DelegationRecord[]>();
const delegationListeners = new Map<string, Set<DelegationListener>>();

function publishDelegations(agentId: string, items: DelegationRecord[]) {
  delegationCache.set(agentId, items);
  const set = delegationListeners.get(agentId);
  if (set) {
    for (const fn of set) fn(items);
  }
}

export function subscribeBotDelegations(agentId: string, listener: DelegationListener): () => void {
  if (!agentId) return () => {};
  let set = delegationListeners.get(agentId);
  if (!set) {
    set = new Set();
    delegationListeners.set(agentId, set);
  }
  set.add(listener);
  const cached = delegationCache.get(agentId);
  if (cached) listener(cached);
  return () => {
    set?.delete(listener);
    if (set && set.size === 0) delegationListeners.delete(agentId);
  };
}

export const DELEGATION_STATUS_LABEL: Record<string, string> = {
  queued: "排队中",
  running: "进行中",
  waking: "汇总中",
  interrupted: "已中断",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
};

export function delegationStatusClass(status: string): string {
  if (status === "completed") return "deleg-badge deleg-badge-ok";
  if (status === "interrupted") return "deleg-badge deleg-badge-warn";
  if (status === "failed" || status === "cancelled") return "deleg-badge deleg-badge-err";
  return "deleg-badge deleg-badge-run";
}

export function isDelegationResumable(item: DelegationRecord): boolean {
  if (typeof item.resumable === "boolean") return item.resumable;
  return item.status === "failed" || item.status === "interrupted";
}

function activeOf(items: DelegationRecord[]) {
  return items.filter((item) => item.status === "queued" || item.status === "running" || item.status === "waking");
}

export function DelegationPanel({ agentId }: { agentId: string }) {
  const [items, setItems] = useState<DelegationRecord[]>([]);
  const [open, setOpen] = useState(false);
  const [userToggled, setUserToggled] = useState(false);
  const [stopping, setStopping] = useState("");
  const [resuming, setResuming] = useState("");
  const [actionError, setActionError] = useState("");

  useEffect(() => {
    setUserToggled(false);
    setOpen(false);
    setActionError("");
    let stopped = false;
    const load = async () => {
      const data = await api.botDelegations(agentId, { includeEvents: true });
      if (!stopped) {
        const list: DelegationRecord[] = Array.isArray(data?.items) ? data.items : [];
        setItems(list);
        publishDelegations(agentId, list);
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

  // 协作进行中自动展开，完成后自动收起，避免长期挤压聊天区域；尊重用户手动切换。
  useEffect(() => {
    if (userToggled || !items.length) return;
    setOpen(active.length > 0);
  }, [active.length, items.length, userToggled]);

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

  async function refresh() {
    const data = await api.botDelegations(agentId, { includeEvents: true });
    const list: DelegationRecord[] = Array.isArray(data?.items) ? data.items : [];
    setItems(list);
    publishDelegations(agentId, list);
  }

  async function cancel(id: string) {
    setActionError("");
    setStopping(id);
    try {
      await api.cancelDelegation(id);
      await refresh();
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "停止协作失败，请稍后重试");
    } finally {
      setStopping("");
    }
  }

  async function resume(id: string) {
    setActionError("");
    setResuming(id);
    try {
      await api.resumeDelegation(id);
      setOpen(true);
      await refresh();
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "续跑失败，请稍后重试");
    } finally {
      setResuming("");
    }
  }

  return (
    <div className="delegation-wrap" data-testid="delegation-panel">
      <button
        type="button"
        className="delegation-bar"
        aria-expanded={open}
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
              ? `${runningSteps.length > 1 ? "后台协作进行中（并行）" : "后台协作进行中"} · ${runningSteps.length || active.length} 个子任务 · 第 ${latest.roundNo}/${latest.maxRounds} 轮`
              : `后台协作记录 · 共 ${items.length} 轮 · ${DELEGATION_STATUS_LABEL[latest.status] || latest.status}`}
        </span>
        <span className="delegation-chips">
          {recentSteps.map(({ roundNo, step }) => (
            <span className={delegationStatusClass(step.status)} key={step.id}>
              R{roundNo} @{step.targetBotName || step.targetBotId} · {DELEGATION_STATUS_LABEL[step.status] || step.status}
            </span>
          ))}
        </span>
        <span className="delegation-bar-toggle">{open ? "收起" : "展开"}</span>
      </button>
      {open ? (
        <div className="process-panel delegation-panel" aria-label={isChildBotView ? "协作执行记录" : "协作过程"}>
          {actionError ? <div className="deleg-error-note">{actionError}</div> : null}
          {items.map((item) => {
            const visibleSteps = (item.steps || []).filter((s) => !isChildBotView || s.targetBotId === agentId);
            if (!visibleSteps.length) return null;
            const isActive = item.status === "queued" || item.status === "running" || item.status === "waking";
            const canResume = !isChildBotView && isDelegationResumable(item);
            const isParallel = visibleSteps.length > 1;
            return (
              <div className="delegation-round" key={item.id}>
                <div className="process-item-head">
                  <strong>{item.title || `第 ${item.roundNo} 轮协作`}</strong>
                  <span className={delegationStatusClass(item.status)}>{DELEGATION_STATUS_LABEL[item.status] || item.status}</span>
                  {isParallel ? <span className="deleg-parallel-tag">并行 {visibleSteps.length} 路</span> : null}
                  <span className="process-time">
                    第 {item.roundNo}/{item.maxRounds} 轮
                  </span>
                  {!isChildBotView && isActive ? (
                    <button
                      type="button"
                      className="delegation-stop"
                      disabled={stopping === item.id}
                      onClick={() => void cancel(item.id)}
                    >
                      {stopping === item.id ? "停止中…" : "停止协作"}
                    </button>
                  ) : null}
                  {canResume ? (
                    <button
                      type="button"
                      className="delegation-resume"
                      data-testid="delegation-resume-btn"
                      disabled={resuming === item.id}
                      onClick={() => void resume(item.id)}
                    >
                      {resuming === item.id ? "续跑中…" : "续跑"}
                    </button>
                  ) : null}
                </div>
                <div className={isParallel ? "delegation-steps-grid" : "delegation-steps-list"}>
                  {visibleSteps.map((step) => {
                    const stepTools = toolStepsFromDelegationEvents(step.toolEvents);
                    return (
                      <div className="process-item delegation-step-card" key={step.id}>
                        <div className="process-item-head">
                          <strong>
                            {isParallel && step.seq ? `s${step.seq} · ` : ""}@{step.targetBotName || step.targetBotId}
                          </strong>
                          <span className={delegationStatusClass(step.status)}>{DELEGATION_STATUS_LABEL[step.status] || step.status}</span>
                          <span className="process-time">{formatDelegationRole(step.role)}</span>
                          {typeof step.durationMs === "number" && step.durationMs > 0 ? (
                            <span className="process-time">{(step.durationMs / 1000).toFixed(1)} 秒</span>
                          ) : null}
                        </div>
                        {step.taskText ? (
                          <div className="process-task">委派任务：{step.taskText}</div>
                        ) : null}
                        {stepTools.length ? (
                          <div className="delegation-step-tools">
                            <ToolStepsCard steps={stepTools} />
                          </div>
                        ) : null}
                        {step.outputSummary ? (
                          <div className="process-content"><InlineMarkdown text={step.outputSummary} /></div>
                        ) : null}
                        {step.errorMessage ? (
                          <div className="deleg-error-note">失败原因：{step.errorMessage}</div>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
                {item.errorMessage ? <div className="deleg-error-note">{item.errorMessage}</div> : null}
              </div>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
