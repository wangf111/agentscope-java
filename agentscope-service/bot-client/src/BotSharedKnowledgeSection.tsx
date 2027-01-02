import { useEffect, useMemo, useState } from "react";
import { api } from "./api";
import {
  sharedKbScopeLabel,
  type ActorTier,
  type BotKnowledgeBinding,
  type SharedKnowledgeBase,
} from "./templatesKb";

export function BotSharedKnowledgeSection({
  agentId,
}: {
  agentId: string;
}) {
  const [bindings, setBindings] = useState<BotKnowledgeBinding[]>([]);
  const [allKbs, setAllKbs] = useState<SharedKnowledgeBase[]>([]);
  const [actorTier, setActorTier] = useState<ActorTier>("member");
  const [pickId, setPickId] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const load = async () => {
    setError("");
    try {
      const [bResp, kResp] = await Promise.all([
        api.listBotSharedKbs(agentId),
        api.listSharedKbs(),
      ]);
      const bItems: BotKnowledgeBinding[] = Array.isArray(bResp?.items) ? bResp.items : [];
      const kItems: SharedKnowledgeBase[] = Array.isArray(kResp?.items) ? kResp.items : [];
      setBindings(bItems);
      setAllKbs(kItems);
      if (kResp?.actorTier) setActorTier(kResp.actorTier);
      const boundSet = new Set(bItems.map((b) => b.kbId));
      const firstAvail = kItems.find((k) => k.status === "active" && !boundSet.has(k.id));
      setPickId(firstAvail?.id || "");
    } catch (err: any) {
      setError(err?.message || "加载共享资料库挂载失败");
    }
  };

  useEffect(() => {
    if (agentId) load();
  }, [agentId]);

  const availableToBind = useMemo(() => {
    const boundSet = new Set(bindings.map((b) => b.kbId));
    return allKbs.filter((k) => k.status === "active" && !boundSet.has(k.id));
  }, [allKbs, bindings]);

  const canModify = actorTier !== "viewer";

  const handleBind = async () => {
    if (!pickId) return;
    setBusy(true);
    setError("");
    try {
      await api.bindBotSharedKb(agentId, pickId);
      await load();
    } catch (err: any) {
      setError(err?.message || "挂载共享资料库失败");
    } finally {
      setBusy(false);
    }
  };

  const handleUnbind = async (kbId: string) => {
    setBusy(true);
    setError("");
    try {
      await api.unbindBotSharedKb(agentId, kbId);
      await load();
    } catch (err: any) {
      setError(err?.message || "解绑共享资料库失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="tk-drawer-section">
      <h3>共享资料库</h3>
      <div className="tk-drawer-note">
        已挂载的共享资料库可在对话中由 Bot 按需检索相关片段（通常 ≤ 3000 字符），不会自动整库注入上下文，也不影响单 Bot 偏好与记忆。
      </div>
      {error ? <div className="tk-alert tk-alert-error">{error}</div> : null}
      {bindings.length === 0 ? (
        <div className="muted">暂未挂载共享资料库。</div>
      ) : (
        <div className="tk-bound-list">
          {bindings.map((b) => (
            <div className="tk-bound-item" key={b.kbId}>
              <div className="tk-bound-meta">
                <span className="tk-bound-name">{b.kb?.name || b.kbId}</span>
                <span className="tk-doc-meta">
                  {sharedKbScopeLabel(b.kb?.scopeType || "public")} · {b.kb?.documentCount ?? 0} 篇文档
                </span>
              </div>
              {canModify ? (
                <button
                  type="button"
                  className="tk-btn-soft"
                  disabled={busy}
                  onClick={() => handleUnbind(b.kbId)}
                >
                  解绑
                </button>
              ) : null}
            </div>
          ))}
        </div>
      )}
      {canModify && availableToBind.length > 0 ? (
        <div className="tk-drawer-bind-row">
          <select
            className="tk-select"
            value={pickId}
            onChange={(e) => setPickId(e.target.value)}
            aria-label="选择要挂载的共享资料库"
          >
            {availableToBind.map((kb) => (
              <option key={kb.id} value={kb.id}>
                {kb.name}（{sharedKbScopeLabel(kb.scopeType)}）
              </option>
            ))}
          </select>
          <button type="button" className="tk-btn-primary" disabled={busy || !pickId} onClick={handleBind}>
            挂载
          </button>
        </div>
      ) : null}
    </div>
  );
}
