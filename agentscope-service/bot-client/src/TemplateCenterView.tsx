import { useEffect, useMemo, useState } from "react";
import { api } from "./api";
import {
  allowedTemplateCreateScopes,
  canEditTemplate,
  evaluateTemplateSoftDegradation,
  templateScopeLabel,
  type ActorTier,
  type BotTemplate,
  type TemplateScope,
} from "./templatesKb";

export function TemplateCenterView({
  home,
  onBack,
  onRefresh,
  onOpenBot,
}: {
  home: any;
  onBack: () => void;
  onRefresh: () => Promise<void>;
  onOpenBot: (agentId: string) => void;
}) {
  const [items, setItems] = useState<BotTemplate[]>([]);
  const [actorTier, setActorTier] = useState<ActorTier>("member");
  const [actorDept, setActorDept] = useState("");
  const [scopeFilter, setScopeFilter] = useState<"all" | TemplateScope>("all");
  const [query, setQuery] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  // Models & connectors for soft-degradation preview
  const [platformModels, setPlatformModels] = useState<any[]>([]);
  const [connectorTemplates, setConnectorTemplates] = useState<any[]>([]);

  // Create / Edit template modal
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingTpl, setEditingTpl] = useState<BotTemplate | null>(null);
  const [formName, setFormName] = useState("");
  const [formSummary, setFormSummary] = useState("");
  const [formScope, setFormScope] = useState<TemplateScope>("personal");
  const [formDept, setFormDept] = useState("");
  const [formPrompt, setFormPrompt] = useState("");
  const [formRules, setFormRules] = useState("");
  const [formRoutines, setFormRoutines] = useState("");
  const [formModelId, setFormModelId] = useState("");
  const [formConnectorIds, setFormConnectorIds] = useState("");
  const [saving, setSaving] = useState(false);

  // Create Bot from template modal
  const [useTpl, setUseTpl] = useState<BotTemplate | null>(null);
  const [botName, setBotName] = useState("");
  const [botSummary, setBotSummary] = useState("");
  const [botPrompt, setBotPrompt] = useState("");
  const [botRules, setBotRules] = useState("");
  const [creatingBot, setCreatingBot] = useState(false);

  // Confirm delete modal (no native confirm)
  const [deleteTarget, setDeleteTarget] = useState<BotTemplate | null>(null);

  const actorUserId = String(home?.user?.id || "");
  const createScopes = useMemo(() => allowedTemplateCreateScopes(actorTier), [actorTier]);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const [tplResp, modelsResp, connResp] = await Promise.all([
        api.listBotTemplates(),
        api.listPlatformModels().catch(() => ({ items: [] })),
        api.connectorTemplates().catch(() => ({ items: [] })),
      ]);
      setItems(Array.isArray(tplResp?.items) ? tplResp.items : []);
      if (tplResp?.actorTier) setActorTier(tplResp.actorTier);
      if (typeof tplResp?.actorDepartment === "string") setActorDept(tplResp.actorDepartment);
      setPlatformModels(Array.isArray(modelsResp?.items) ? modelsResp.items : []);
      setConnectorTemplates(Array.isArray(connResp) ? connResp : Array.isArray(connResp?.items) ? connResp.items : []);
    } catch (err: any) {
      setError(err?.message || "加载模板中心失败");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
  }, []);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return items.filter((t) => {
      if (scopeFilter !== "all" && t.scopeType !== scopeFilter) return false;
      if (!q) return true;
      return (
        t.name.toLowerCase().includes(q) ||
        t.summary.toLowerCase().includes(q) ||
        t.department.toLowerCase().includes(q)
      );
    });
  }, [items, scopeFilter, query]);

  const softCheck = useMemo(() => {
    if (!useTpl) return { warnings: [], modelAvailable: true, missingConnectorIds: [] };
    return evaluateTemplateSoftDegradation(useTpl, platformModels, connectorTemplates);
  }, [useTpl, platformModels, connectorTemplates]);

  const openCreateModal = () => {
    setEditingTpl(null);
    setFormName("");
    setFormSummary("");
    setFormScope(createScopes[0] || "personal");
    setFormDept(actorDept);
    setFormPrompt("");
    setFormRules("");
    setFormRoutines("");
    setFormModelId("");
    setFormConnectorIds("");
    setError("");
    setEditorOpen(true);
  };

  const openEditModal = (tpl: BotTemplate) => {
    setEditingTpl(tpl);
    setFormName(tpl.name);
    setFormSummary(tpl.summary || "");
    setFormScope(tpl.scopeType);
    setFormDept(tpl.department || actorDept);
    setFormPrompt(tpl.systemPrompt || "");
    setFormRules(tpl.communicationRules || "");
    setFormRoutines((tpl.suggestedRoutines || []).map((r) => (typeof r === "string" ? r : JSON.stringify(r))).join("\n"));
    setFormModelId(tpl.recommendedModelId || "");
    setFormConnectorIds((tpl.recommendedConnectorIds || []).join(", "));
    setError("");
    setEditorOpen(true);
  };

  const handleSaveTemplate = async () => {
    if (!formName.trim()) {
      setError("请输入模板名称");
      return;
    }
    setSaving(true);
    setError("");
    try {
      const payload = {
        name: formName.trim(),
        summary: formSummary.trim(),
        scopeType: formScope,
        department: formScope === "department" ? formDept.trim() : "",
        systemPrompt: formPrompt,
        communicationRules: formRules,
        suggestedRoutines: formRoutines
          .split("\n")
          .map((s) => s.trim())
          .filter(Boolean),
        recommendedModelId: formModelId.trim(),
        recommendedModelParams: editingTpl?.recommendedModelParams || {},
        recommendedConnectorIds: formConnectorIds
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      };
      if (editingTpl) {
        await api.updateBotTemplate(editingTpl.id, payload);
        setNotice(`已更新模板「${payload.name}」`);
      } else {
        await api.createBotTemplate(payload);
        setNotice(`已创建模板「${payload.name}」`);
      }
      setEditorOpen(false);
      await load();
    } catch (err: any) {
      setError(err?.message || "保存模板失败");
    } finally {
      setSaving(false);
    }
  };

  const handleToggleStatus = async (tpl: BotTemplate) => {
    setError("");
    const nextStatus = tpl.status === "active" ? "disabled" : "active";
    try {
      await api.patchBotTemplateStatus(tpl.id, nextStatus);
      setNotice(nextStatus === "active" ? `已启用模板「${tpl.name}」` : `已停用模板「${tpl.name}」`);
      await load();
    } catch (err: any) {
      setError(err?.message || "更新模板状态失败");
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setError("");
    try {
      await api.deleteBotTemplate(deleteTarget.id);
      setNotice(`已删除模板「${deleteTarget.name}」`);
      setDeleteTarget(null);
      await load();
    } catch (err: any) {
      setError(err?.message || "删除模板失败");
    }
  };

  const openUseTemplate = (tpl: BotTemplate) => {
    setUseTpl(tpl);
    setBotName(tpl.name.replace(/\s*模板$/, ""));
    setBotSummary(tpl.summary || "");
    setBotPrompt(tpl.systemPrompt || "");
    setBotRules(tpl.communicationRules || "");
    setError("");
  };

  const handleCreateBotFromTemplate = async () => {
    if (!useTpl || !botName.trim()) return;
    setCreatingBot(true);
    setError("");
    try {
      const created = await api.createBotFromTemplate(useTpl.id, {
        name: botName.trim(),
        summary: botSummary.trim(),
        systemPrompt: botPrompt,
        communicationRules: botRules,
        recommendedModelId: useTpl.recommendedModelId,
        recommendedConnectorIds: useTpl.recommendedConnectorIds,
      });
      setUseTpl(null);
      await onRefresh();
      if (created?.agent_id) {
        onOpenBot(created.agent_id);
      }
    } catch (err: any) {
      setError(err?.message || "从模板创建 Bot 失败");
    } finally {
      setCreatingBot(false);
    }
  };

  return (
    <main className="tk-page">
      <div className="tk-container">
        <div className="tk-header">
          <div className="tk-header-left">
            <button className="tk-back-btn" onClick={onBack}>← 返回广场</button>
            <div>
              <h1 className="tk-title">模板中心</h1>
              <p className="tk-subtitle">
                全企业公共、部门级与个人级 Bot 模板库（自动剥离密钥与个人凭证），支持一键预填创建新 Bot。
              </p>
            </div>
          </div>
          {createScopes.length > 0 ? (
            <button className="tk-btn-primary" onClick={openCreateModal}>+ 新建模板</button>
          ) : null}
        </div>

        {error ? <div className="tk-alert tk-alert-error">{error}</div> : null}
        {notice ? <div className="tk-alert tk-alert-success">{notice}</div> : null}

        <div className="tk-toolbar">
          <div className="tk-segmented" role="tablist" aria-label="模板作用域筛选">
            {([
              ["all", "全部"],
              ["public", "全企业公共"],
              ["department", "部门级"],
              ["personal", "个人级"],
            ] as const).map(([key, label]) => (
              <button
                key={key}
                type="button"
                className={`tk-seg-btn${scopeFilter === key ? " active" : ""}`}
                onClick={() => setScopeFilter(key)}
              >
                {label}
              </button>
            ))}
          </div>
          <input
            className="tk-search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="搜索模板名称、简介或部门..."
          />
        </div>

        {loading ? (
          <div className="tk-empty">正在加载模板列表…</div>
        ) : filtered.length === 0 ? (
          <div className="tk-empty">暂无可见模板。点击右上角「+ 新建模板」，或在 Bot 详情中点击「发布为模板」。</div>
        ) : (
          <div className="tk-grid">
            {filtered.map((tpl) => {
              const editable = canEditTemplate(tpl, actorUserId, actorTier, actorDept);
              return (
                <article className="tk-card" key={tpl.id}>
                  <div className="tk-card-top">
                    <h3 className="tk-card-title" title={tpl.name}>{tpl.name}</h3>
                    <div className="tk-badges">
                      <span className={`tk-badge tk-badge-${tpl.scopeType}`}>{templateScopeLabel(tpl.scopeType)}</span>
                      {tpl.department ? <span className="tk-badge tk-badge-personal">{tpl.department}</span> : null}
                      <span className={`tk-badge tk-badge-${tpl.status}`}>
                        {tpl.status === "active" ? "启用中" : "已停用"}
                      </span>
                    </div>
                  </div>
                  <p className="tk-card-desc">{tpl.summary || tpl.systemPrompt || "暂无简介"}</p>
                  <div className="tk-meta-row">
                    {tpl.recommendedModelId ? (
                      <span className="tk-meta-pill">推荐模型：{tpl.recommendedModelId}</span>
                    ) : null}
                    {(tpl.recommendedConnectorIds || []).length > 0 ? (
                      <span className="tk-meta-pill">推荐连接器：{tpl.recommendedConnectorIds.length} 个</span>
                    ) : null}
                    {(tpl.suggestedRoutines || []).length > 0 ? (
                      <span className="tk-meta-pill">建议例行：{tpl.suggestedRoutines.length} 项</span>
                    ) : null}
                  </div>
                  <div className="tk-card-actions">
                    <button
                      type="button"
                      className="tk-btn-primary"
                      disabled={tpl.status !== "active" || actorTier === "viewer"}
                      onClick={() => openUseTemplate(tpl)}
                    >
                      从此模板创建 Bot
                    </button>
                    {editable ? (
                      <div className="tk-action-group">
                        <button type="button" className="tk-btn-soft" onClick={() => openEditModal(tpl)}>编辑</button>
                        <button type="button" className="tk-btn-soft" onClick={() => handleToggleStatus(tpl)}>
                          {tpl.status === "active" ? "停用" : "启用"}
                        </button>
                        <button type="button" className="tk-btn-danger" onClick={() => setDeleteTarget(tpl)}>删除</button>
                      </div>
                    ) : null}
                  </div>
                </article>
              );
            })}
          </div>
        )}
      </div>

      {/* Create / Edit Template Modal */}
      {editorOpen ? (
        <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
          <div className="tk-modal">
            <h3 className="tk-modal-title">{editingTpl ? "编辑 Bot 模板" : "新建 Bot 模板"}</h3>
            <div className="tk-form-group">
              <label className="tk-label">模板名称</label>
              <input className="tk-input" value={formName} onChange={(e) => setFormName(e.target.value)} placeholder="例如：生信文献速读助手模板" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">作用域</label>
              <select className="tk-select" value={formScope} onChange={(e) => setFormScope(e.target.value as TemplateScope)}>
                {createScopes.map((sc) => (
                  <option key={sc} value={sc}>{templateScopeLabel(sc)}</option>
                ))}
              </select>
            </div>
            {formScope === "department" ? (
              <div className="tk-form-group">
                <label className="tk-label">所属部门</label>
                <input
                  className="tk-input"
                  value={formDept}
                  onChange={(e) => setFormDept(e.target.value)}
                  disabled={actorTier === "bot_admin" && Boolean(actorDept)}
                  placeholder="输入部门名称"
                />
              </div>
            ) : null}
            <div className="tk-form-group">
              <label className="tk-label">模板简介</label>
              <input className="tk-input" value={formSummary} onChange={(e) => setFormSummary(e.target.value)} placeholder="一句话描述适用场景" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">基础人设 / 系统提示词（严禁填写任何密钥或个人凭证）</label>
              <textarea className="tk-textarea" value={formPrompt} onChange={(e) => setFormPrompt(e.target.value)} placeholder="描述 Bot 的角色定位与工作方式" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">沟通规则</label>
              <input className="tk-input" value={formRules} onChange={(e) => setFormRules(e.target.value)} placeholder="例如：始终先给结论，再给数据来源" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">建议例行任务（每行一条）</label>
              <textarea className="tk-textarea" value={formRoutines} onChange={(e) => setFormRoutines(e.target.value)} placeholder="例如：每日 09:30 汇总部门进展" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">推荐模型 ID（可选）</label>
              <input className="tk-input" value={formModelId} onChange={(e) => setFormModelId(e.target.value)} placeholder="例如：qwen3-max" />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">推荐连接器模板 ID（逗号分隔，可选）</label>
              <input className="tk-input" value={formConnectorIds} onChange={(e) => setFormConnectorIds(e.target.value)} placeholder="例如：conn_docs, conn_gitlab" />
            </div>
            <div className="tk-modal-footer">
              <button type="button" className="tk-btn-soft" onClick={() => setEditorOpen(false)}>取消</button>
              <button type="button" className="tk-btn-primary" disabled={saving} onClick={handleSaveTemplate}>
                {saving ? "保存中…" : "保存模板"}
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Create Bot From Template Modal (with soft-degradation banner) */}
      {useTpl ? (
        <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
          <div className="tk-modal">
            <h3 className="tk-modal-title">从此模板创建 Bot</h3>
            {softCheck.warnings.length > 0 ? (
              <div className="tk-alert tk-alert-warning">
                {softCheck.warnings.map((w, idx) => (
                  <div key={idx}>⚠ {w}</div>
                ))}
              </div>
            ) : null}
            <div className="tk-form-group">
              <label className="tk-label">新 Bot 名称</label>
              <input className="tk-input" value={botName} onChange={(e) => setBotName(e.target.value)} />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">简介</label>
              <input className="tk-input" value={botSummary} onChange={(e) => setBotSummary(e.target.value)} />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">预填系统提示词</label>
              <textarea className="tk-textarea" value={botPrompt} onChange={(e) => setBotPrompt(e.target.value)} />
            </div>
            <div className="tk-form-group">
              <label className="tk-label">预填沟通规则</label>
              <input className="tk-input" value={botRules} onChange={(e) => setBotRules(e.target.value)} />
            </div>
            <div className="tk-modal-footer">
              <button type="button" className="tk-btn-soft" onClick={() => setUseTpl(null)}>取消</button>
              <button type="button" className="tk-btn-primary" disabled={creatingBot || !botName.trim()} onClick={handleCreateBotFromTemplate}>
                {creatingBot ? "正在创建…" : "确认创建 Bot"}
              </button>
            </div>
          </div>
        </div>
      ) : null}

      {/* Custom Delete Confirm Modal */}
      {deleteTarget ? (
        <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
          <div className="tk-modal">
            <h3 className="tk-modal-title">确认删除模板</h3>
            <p className="tk-subtitle">删除后「{deleteTarget.name}」将无法恢复，已基于此模板创建的 Bot 不受影响。</p>
            <div className="tk-modal-footer">
              <button type="button" className="tk-btn-soft" onClick={() => setDeleteTarget(null)}>取消</button>
              <button type="button" className="tk-btn-danger" onClick={handleConfirmDelete}>确认删除</button>
            </div>
          </div>
        </div>
      ) : null}
    </main>
  );
}
