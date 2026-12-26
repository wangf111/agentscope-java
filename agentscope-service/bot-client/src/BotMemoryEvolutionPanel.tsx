import { useEffect, useState } from "react";
import { api } from "./api";

type MemoryItem = {
  memory_id: string;
  store_id: string;
  path: string;
  content: string;
  head_version: number;
  created_at: number;
  updated_at: number;
};

type MemoryVersion = {
  version: number;
  content: string;
  created_at: number;
};

type EvolutionProposal = {
  proposal_id: string;
  agent_id: string;
  kind: "system_prompt" | "public_knowledge";
  title: string;
  rationale: string;
  current_content: string;
  proposed_content: string;
  target_path: string;
  submitter_id: string;
  submitter_name: string;
  status: "pending" | "approved" | "rejected" | "rolled_back";
  reviewer_id: string;
  review_reason: string;
  applied_version: number;
  previous_version: number;
  created_at: string;
  updated_at: string;
};

type AgentVersionItem = {
  version: number;
  name: string;
  description: string;
  system_prompt: string;
  created_at: number;
  is_head: boolean;
};

function formatTime(ts: number | string | undefined): string {
  if (!ts) return "";
  const d = typeof ts === "number" ? new Date(ts) : new Date(ts);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString("zh-CN", { hour12: false, month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" });
}

function statusBadgeClass(status: string): string {
  if (status === "approved") return "bme-badge approved";
  if (status === "rejected") return "bme-badge rejected";
  if (status === "rolled_back") return "bme-badge rolled-back";
  return "bme-badge pending";
}

function statusLabel(p: EvolutionProposal): string {
  if (p.status === "approved") return `已生效 v${p.applied_version}`;
  if (p.status === "rejected") return "已驳回";
  if (p.status === "rolled_back") return "已回滚";
  return "待审批";
}

export function BotMemoryEvolutionPanel({
  agentId,
  botName,
  isAdmin,
  onBotUpdated,
}: {
  agentId: string;
  botName?: string;
  isAdmin: boolean;
  onBotUpdated?: () => Promise<void> | void;
}) {
  const [subTab, setSubTab] = useState<"memory" | "evolution">("memory");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  // Private memory state
  const [enabled, setEnabled] = useState(true);
  const [items, setItems] = useState<MemoryItem[]>([]);
  const [publicItems, setPublicItems] = useState<MemoryItem[]>([]);
  const [editingPath, setEditingPath] = useState<string | null>(null);
  const [draftPath, setDraftPath] = useState("");
  const [draftContent, setDraftContent] = useState("");
  const [showAddForm, setShowAddForm] = useState(false);
  const [confirmDeletePath, setConfirmDeletePath] = useState<string | null>(null);

  // Memory versions state
  const [expandedMemPath, setExpandedMemPath] = useState<string | null>(null);
  const [memVersions, setMemVersions] = useState<MemoryVersion[]>([]);
  const [confirmMemRollback, setConfirmMemRollback] = useState<{ path: string; version: number } | null>(null);

  // Evolution state
  const [proposals, setProposals] = useState<EvolutionProposal[]>([]);
  const [agentVersions, setAgentVersions] = useState<AgentVersionItem[]>([]);
  const [headVersion, setHeadVersion] = useState(1);
  const [showProposalForm, setShowProposalForm] = useState(false);
  const [propKind, setPropKind] = useState<"system_prompt" | "public_knowledge">("system_prompt");
  const [propTitle, setPropTitle] = useState("");
  const [propRationale, setPropRationale] = useState("");
  const [propTargetPath, setPropTargetPath] = useState("");
  const [propContent, setPropContent] = useState("");
  const [expandedProposalId, setExpandedProposalId] = useState<string | null>(null);
  const [rejectReasonById, setRejectReasonById] = useState<Record<string, string>>({});
  const [confirmAgentRollback, setConfirmAgentRollback] = useState<number | null>(null);

  async function loadMemory() {
    const data = await api.botMemory(agentId);
    setEnabled(data?.enabled !== false);
    setItems(Array.isArray(data?.items) ? data.items : []);
    setPublicItems(Array.isArray(data?.public_items) ? data.public_items : []);
  }

  async function loadEvolution() {
    const [propRes, verRes] = await Promise.all([
      api.botEvolutionProposals(agentId),
      api.botEvolutionVersions(agentId).catch(() => ({ head_version: 1, versions: [] })),
    ]);
    setProposals(Array.isArray(propRes?.items) ? propRes.items : []);
    setHeadVersion(Number(verRes?.head_version || 1));
    setAgentVersions(Array.isArray(verRes?.versions) ? verRes.versions : []);
  }

  async function loadAll() {
    if (!agentId) return;
    setLoading(true);
    setError("");
    try {
      await Promise.all([loadMemory(), loadEvolution()]);
    } catch (e: any) {
      setError(e?.message || "加载记忆与进化数据失败");
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    setError("");
    setNotice("");
    setExpandedMemPath(null);
    setExpandedProposalId(null);
    setConfirmDeletePath(null);
    setConfirmMemRollback(null);
    setConfirmAgentRollback(null);
    void loadAll();
  }, [agentId]);

  async function handleToggleMemory() {
    setError("");
    setNotice("");
    try {
      const next = !enabled;
      await api.toggleBotMemory(agentId, next);
      setEnabled(next);
      setNotice(next ? "已开启私有记忆注入，下一轮对话生效。" : "已暂停私有记忆注入，下一轮对话不再携带历史记忆。");
    } catch (e: any) {
      setError(e?.message || "切换记忆开关失败");
    }
  }

  async function handleSaveMemoryItem() {
    setError("");
    setNotice("");
    const targetPath = (editingPath ?? draftPath).trim();
    const content = draftContent.trim();
    if (!targetPath || !content) {
      setError("请填写记忆条目名称和内容。");
      return;
    }
    try {
      await api.putBotMemoryItem(agentId, targetPath, content);
      setShowAddForm(false);
      setEditingPath(null);
      setDraftPath("");
      setDraftContent("");
      await loadMemory();
      if (expandedMemPath === targetPath) {
        const vRes = await api.botMemoryVersions(agentId, targetPath);
        setMemVersions(Array.isArray(vRes?.versions) ? vRes.versions : []);
      }
      setNotice(`已保存记忆「${targetPath}」。`);
    } catch (e: any) {
      setError(e?.message || "保存记忆失败");
    }
  }

  async function handleDeleteMemoryItem(path: string) {
    setError("");
    setNotice("");
    try {
      await api.deleteBotMemoryItem(agentId, path);
      setConfirmDeletePath(null);
      if (expandedMemPath === path) {
        setExpandedMemPath(null);
        setMemVersions([]);
      }
      await loadMemory();
      setNotice(`已删除记忆「${path}」。`);
    } catch (e: any) {
      setError(e?.message || "删除记忆失败");
    }
  }

  async function handleOpenMemVersions(path: string) {
    setError("");
    if (expandedMemPath === path) {
      setExpandedMemPath(null);
      setConfirmMemRollback(null);
      return;
    }
    try {
      const res = await api.botMemoryVersions(agentId, path);
      setMemVersions(Array.isArray(res?.versions) ? res.versions : []);
      setExpandedMemPath(path);
      setConfirmMemRollback(null);
    } catch (e: any) {
      setError(e?.message || "读取记忆版本历史失败");
    }
  }

  async function handleRollbackMemory(path: string, version: number) {
    setError("");
    setNotice("");
    try {
      const res = await api.rollbackBotMemoryItem(agentId, path, version);
      setConfirmMemRollback(null);
      await loadMemory();
      const vRes = await api.botMemoryVersions(agentId, path);
      setMemVersions(Array.isArray(vRes?.versions) ? vRes.versions : []);
      setNotice(`已将「${path}」回滚至 v${version}（生成新版本 v${res?.new_head_version || ""}）。`);
    } catch (e: any) {
      setError(e?.message || "回滚记忆失败");
    }
  }

  async function handleCreateProposal() {
    setError("");
    setNotice("");
    if (!propTitle.trim() || !propContent.trim()) {
      setError("请填写提案标题与建议内容。");
      return;
    }
    try {
      await api.createBotEvolutionProposal(agentId, {
        kind: propKind,
        title: propTitle.trim(),
        rationale: propRationale.trim(),
        target_path: propKind === "public_knowledge" ? propTargetPath.trim() : "",
        proposed_content: propContent.trim(),
      });
      setShowProposalForm(false);
      setPropTitle("");
      setPropRationale("");
      setPropTargetPath("");
      setPropContent("");
      await loadEvolution();
      setNotice("进化提案已提交，需管理员审批后才会生效。");
    } catch (e: any) {
      setError(e?.message || "提交进化提案失败");
    }
  }

  async function handleReviewProposal(proposalId: string, decision: "approve" | "reject") {
    setError("");
    setNotice("");
    const reason = (rejectReasonById[proposalId] || "").trim();
    if (decision === "reject" && !reason) {
      setError("驳回提案时请填写审批原因。");
      return;
    }
    try {
      const updated = await api.reviewBotEvolutionProposal(agentId, proposalId, { decision, reason });
      await Promise.all([loadEvolution(), loadMemory()]);
      if (decision === "approve" && onBotUpdated) {
        await onBotUpdated();
      }
      setNotice(
        decision === "approve"
          ? `已批准提案并生效（v${updated?.applied_version || ""}）。`
          : "已驳回该进化提案。",
      );
    } catch (e: any) {
      setError(e?.message || "审批失败");
    }
  }

  async function handleRollbackAgentVersion(targetVersion: number) {
    setError("");
    setNotice("");
    try {
      const res = await api.rollbackBotEvolutionVersion(agentId, targetVersion, `管理员一键回滚至 v${targetVersion}`);
      setConfirmAgentRollback(null);
      await loadEvolution();
      if (onBotUpdated) await onBotUpdated();
      setNotice(`已回滚「${botName || agentId}」至 v${targetVersion}（新版本 v${res?.head_version || ""}）。`);
    } catch (e: any) {
      setError(e?.message || "回滚 Bot 版本失败");
    }
  }

  return (
    <div className="bme-panel" data-testid="bot-memory-evolution-panel">
      <div className="bme-header">
        <h3 className="bme-title">记忆与可控进化</h3>
        <button type="button" className="bme-btn" onClick={() => void loadAll()} disabled={loading}>
          {loading ? "刷新中..." : "刷新"}
        </button>
      </div>

      <div className="bme-segmented" role="tablist" aria-label="记忆与进化页签">
        <button
          type="button"
          role="tab"
          aria-selected={subTab === "memory"}
          className={subTab === "memory" ? "bme-seg-btn active" : "bme-seg-btn"}
          onClick={() => setSubTab("memory")}
        >
          我的记忆 ({items.length})
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={subTab === "evolution"}
          className={subTab === "evolution" ? "bme-seg-btn active" : "bme-seg-btn"}
          onClick={() => setSubTab("evolution")}
        >
          可控进化 ({proposals.filter((p) => p.status === "pending").length})
        </button>
      </div>

      {error ? <div className="bme-notice error" role="alert">{error}</div> : null}
      {notice ? <div className="bme-notice success" role="status">{notice}</div> : null}

      {subTab === "memory" ? (
        <>
          <div className="bme-banner">
            <div className="bme-banner-text">
              <span className="bme-banner-title">私有记忆隔离（当前用户 × 当前 Bot）</span>
              <span className="bme-banner-sub">
                仅本人可见、原生数据库存储；暂停或删除后下一轮立即生效。
              </span>
            </div>
            <button
              type="button"
              data-testid="memory-toggle-btn"
              className={enabled ? "bme-toggle on" : "bme-toggle off"}
              onClick={() => void handleToggleMemory()}
            >
              {enabled ? "记忆开启" : "已暂停"}
            </button>
          </div>

          <div className="bme-actions">
            <button
              type="button"
              className="bme-btn primary"
              onClick={() => {
                setShowAddForm((v) => !v);
                setEditingPath(null);
                setDraftPath("");
                setDraftContent("");
              }}
            >
              {showAddForm && !editingPath ? "收起表单" : "新增记忆条目"}
            </button>
          </div>

          {showAddForm || editingPath ? (
            <div className="bme-form">
              <label className="bme-label">
                条目名称
                <input
                  className="bme-input"
                  value={editingPath ?? draftPath}
                  disabled={Boolean(editingPath)}
                  onChange={(e) => setDraftPath(e.target.value)}
                  placeholder="例如：style.md 或 working-rules.md"
                />
              </label>
              <label className="bme-label">
                记忆内容（系统自动拦截明文密钥）
                <textarea
                  className="bme-textarea"
                  value={draftContent}
                  onChange={(e) => setDraftContent(e.target.value)}
                  placeholder="例如：汇报时优先给出三点核心结论，并用表格对比风险。"
                />
              </label>
              <div className="bme-actions">
                <button type="button" className="bme-btn primary" onClick={() => void handleSaveMemoryItem()}>
                  保存记忆
                </button>
                <button
                  type="button"
                  className="bme-btn"
                  onClick={() => {
                    setShowAddForm(false);
                    setEditingPath(null);
                    setDraftPath("");
                    setDraftContent("");
                  }}
                >
                  取消
                </button>
              </div>
            </div>
          ) : null}

          <div className="bme-list">
            {items.length === 0 ? (
              <div className="bme-empty">暂无私有记忆。可点击上方新增，或在对话中说「请记住…」。</div>
            ) : (
              items.map((item) => (
                <div className="bme-card" key={item.memory_id}>
                  <div className="bme-card-head">
                    <span className="bme-card-title">{item.path}</span>
                    <span className="bme-badge version">v{item.head_version}</span>
                  </div>
                  <div className="bme-content">{item.content}</div>
                  <div className="bme-meta">更新于 {formatTime(item.updated_at)}</div>
                  <div className="bme-actions">
                    <button
                      type="button"
                      className="bme-btn"
                      onClick={() => {
                        setEditingPath(item.path);
                        setDraftPath(item.path);
                        setDraftContent(item.content);
                        setShowAddForm(false);
                      }}
                    >
                      编辑
                    </button>
                    <button
                      type="button"
                      className="bme-btn"
                      onClick={() => void handleOpenMemVersions(item.path)}
                    >
                      {expandedMemPath === item.path ? "收起历史" : "版本历史"}
                    </button>
                    <button
                      type="button"
                      className="bme-btn danger"
                      onClick={() => setConfirmDeletePath(item.path)}
                    >
                      删除
                    </button>
                  </div>

                  {confirmDeletePath === item.path ? (
                    <div className="bme-confirm-bar">
                      <span>确认删除「{item.path}」及其版本历史？</span>
                      <div className="bme-actions">
                        <button
                          type="button"
                          className="bme-btn danger"
                          onClick={() => void handleDeleteMemoryItem(item.path)}
                        >
                          确认删除
                        </button>
                        <button type="button" className="bme-btn" onClick={() => setConfirmDeletePath(null)}>
                          取消
                        </button>
                      </div>
                    </div>
                  ) : null}

                  {expandedMemPath === item.path ? (
                    <div className="bme-versions-box">
                      {memVersions.map((ver) => (
                        <div className="bme-version-row" key={ver.version}>
                          <div className="bme-card-head">
                            <span className="bme-badge version">v{ver.version}</span>
                            <span className="bme-meta">{formatTime(ver.created_at)}</span>
                          </div>
                          <div className="bme-content">{ver.content}</div>
                          {ver.version !== item.head_version ? (
                            <div className="bme-actions">
                              <button
                                type="button"
                                className="bme-btn"
                                onClick={() => setConfirmMemRollback({ path: item.path, version: ver.version })}
                              >
                                回滚到此版本
                              </button>
                            </div>
                          ) : (
                            <span className="bme-meta">当前生效版本</span>
                          )}
                          {confirmMemRollback?.path === item.path && confirmMemRollback?.version === ver.version ? (
                            <div className="bme-confirm-bar">
                              <span>确认将「{item.path}」恢复为 v{ver.version} 的内容？</span>
                              <div className="bme-actions">
                                <button
                                  type="button"
                                  className="bme-btn primary"
                                  onClick={() => void handleRollbackMemory(item.path, ver.version)}
                                >
                                  确认回滚
                                </button>
                                <button
                                  type="button"
                                  className="bme-btn"
                                  onClick={() => setConfirmMemRollback(null)}
                                >
                                  取消
                                </button>
                              </div>
                            </div>
                          ) : null}
                        </div>
                      ))}
                    </div>
                  ) : null}
                </div>
              ))
            )}
          </div>

          {publicItems.length > 0 ? (
            <>
              <div className="bme-section-title">已审批公共知识（全员共享）</div>
              <div className="bme-list">
                {publicItems.map((item) => (
                  <div className="bme-card" key={item.memory_id}>
                    <div className="bme-card-head">
                      <span className="bme-card-title">{item.path}</span>
                      <span className="bme-badge approved">公共 v{item.head_version}</span>
                    </div>
                    <div className="bme-content">{item.content}</div>
                  </div>
                ))}
              </div>
            </>
          ) : null}
        </>
      ) : (
        <>
          <div className="bme-banner">
            <div className="bme-banner-text">
              <span className="bme-banner-title">公共 Bot 可控进化（当前 v{headVersion}）</span>
              <span className="bme-banner-sub">
                所有提案默认挂起，仅管理员审查 Diff 批准后生成新版本，支持一键回滚。
              </span>
            </div>
            <button
              type="button"
              className="bme-btn primary"
              onClick={() => setShowProposalForm((v) => !v)}
            >
              {showProposalForm ? "收起提案" : "提交进化提案"}
            </button>
          </div>

          {showProposalForm ? (
            <div className="bme-form">
              <label className="bme-label">
                进化类型
                <select
                  className="bme-select"
                  value={propKind}
                  onChange={(e) => setPropKind(e.target.value as "system_prompt" | "public_knowledge")}
                >
                  <option value="system_prompt">系统提示词优化</option>
                  <option value="public_knowledge">公共知识补充</option>
                </select>
              </label>
              <label className="bme-label">
                提案标题
                <input
                  className="bme-input"
                  value={propTitle}
                  onChange={(e) => setPropTitle(e.target.value)}
                  placeholder="例如：补充生产发布窗口与评审清单"
                />
              </label>
              {propKind === "public_knowledge" ? (
                <label className="bme-label">
                  知识路径（可选）
                  <input
                    className="bme-input"
                    value={propTargetPath}
                    onChange={(e) => setPropTargetPath(e.target.value)}
                    placeholder="例如：release-window.md"
                  />
                </label>
              ) : null}
              <label className="bme-label">
                优化理由
                <input
                  className="bme-input"
                  value={propRationale}
                  onChange={(e) => setPropRationale(e.target.value)}
                  placeholder="说明为什么要对公共 Bot 做此调整"
                />
              </label>
              <label className="bme-label">
                建议内容
                <textarea
                  className="bme-textarea"
                  value={propContent}
                  onChange={(e) => setPropContent(e.target.value)}
                  placeholder="输入优化后的系统提示词或公共知识内容"
                />
              </label>
              <div className="bme-actions">
                <button type="button" className="bme-btn primary" onClick={() => void handleCreateProposal()}>
                  提交审批
                </button>
                <button type="button" className="bme-btn" onClick={() => setShowProposalForm(false)}>
                  取消
                </button>
              </div>
            </div>
          ) : null}

          <div className="bme-section-title">进化提案列表</div>
          <div className="bme-list">
            {proposals.length === 0 ? (
              <div className="bme-empty">暂无进化提案。</div>
            ) : (
              proposals.map((prop) => {
                const expanded = expandedProposalId === prop.proposal_id;
                return (
                  <div className="bme-card" key={prop.proposal_id}>
                    <div className="bme-card-head">
                      <span className="bme-card-title">{prop.title}</span>
                      <span className={statusBadgeClass(prop.status)}>{statusLabel(prop)}</span>
                    </div>
                    <div className="bme-meta">
                      {prop.kind === "system_prompt" ? "系统提示词" : `公共知识 · ${prop.target_path}`} · 提交人：{prop.submitter_name || prop.submitter_id} · {formatTime(prop.created_at)}
                    </div>
                    {prop.rationale ? <div className="bme-content">理由：{prop.rationale}</div> : null}
                    {prop.review_reason ? <div className="bme-meta">审批意见：{prop.review_reason}</div> : null}

                    <div className="bme-actions">
                      <button
                        type="button"
                        className="bme-btn"
                        onClick={() => setExpandedProposalId(expanded ? null : prop.proposal_id)}
                      >
                        {expanded ? "收起 Diff 对照" : "查看 Diff 对照"}
                      </button>
                    </div>

                    {expanded ? (
                      <>
                        <div className="bme-diff-grid">
                          <div className="bme-diff-col before">
                            <span className="bme-diff-label">改前（当前生效）</span>
                            <pre className="bme-diff-text">{prop.current_content || "（空）"}</pre>
                          </div>
                          <div className="bme-diff-col after">
                            <span className="bme-diff-label">改后（提案建议）</span>
                            <pre className="bme-diff-text">{prop.proposed_content}</pre>
                          </div>
                        </div>

                        {isAdmin && prop.status === "pending" ? (
                          <div className="bme-form">
                            <label className="bme-label">
                              审批意见（驳回必填，批准可选）
                              <input
                                className="bme-input"
                                value={rejectReasonById[prop.proposal_id] || ""}
                                onChange={(e) =>
                                  setRejectReasonById((prev) => ({ ...prev, [prop.proposal_id]: e.target.value }))
                                }
                                placeholder="填写批准说明或驳回原因"
                              />
                            </label>
                            <div className="bme-actions">
                              <button
                                type="button"
                                className="bme-btn approve"
                                onClick={() => void handleReviewProposal(prop.proposal_id, "approve")}
                              >
                                批准生效
                              </button>
                              <button
                                type="button"
                                className="bme-btn danger"
                                onClick={() => void handleReviewProposal(prop.proposal_id, "reject")}
                              >
                                驳回提案
                              </button>
                            </div>
                          </div>
                        ) : null}
                      </>
                    ) : null}
                  </div>
                );
              })
            )}
          </div>

          {isAdmin ? (
            <>
              <div className="bme-section-title">Bot 版本历史（agent_versions）</div>
              <div className="bme-list">
                {agentVersions.length === 0 ? (
                  <div className="bme-empty">暂无历史版本记录。</div>
                ) : (
                  agentVersions.map((ver) => (
                    <div className="bme-card" key={ver.version}>
                      <div className="bme-card-head">
                        <span className="bme-badge version">v{ver.version}</span>
                        {ver.is_head ? <span className="bme-badge approved">当前生效</span> : null}
                        <span className="bme-meta">{formatTime(ver.created_at)}</span>
                      </div>
                      <div className="bme-content">{ver.system_prompt || "（未设置系统提示词）"}</div>
                      {!ver.is_head ? (
                        <div className="bme-actions">
                          <button
                            type="button"
                            className="bme-btn"
                            onClick={() => setConfirmAgentRollback(ver.version)}
                          >
                            回滚到此版本
                          </button>
                        </div>
                      ) : null}
                      {confirmAgentRollback === ver.version ? (
                        <div className="bme-confirm-bar">
                          <span>确认将公共 Bot 回滚至 v{ver.version}？将生成新版本并保留全部历史。</span>
                          <div className="bme-actions">
                            <button
                              type="button"
                              className="bme-btn primary"
                              onClick={() => void handleRollbackAgentVersion(ver.version)}
                            >
                              确认回滚
                            </button>
                            <button
                              type="button"
                              className="bme-btn"
                              onClick={() => setConfirmAgentRollback(null)}
                            >
                              取消
                            </button>
                          </div>
                        </div>
                      ) : null}
                    </div>
                  ))
                )}
              </div>
            </>
          ) : null}
        </>
      )}
    </div>
  );
}
