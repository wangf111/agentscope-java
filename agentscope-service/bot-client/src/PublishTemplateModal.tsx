import { useMemo, useState } from "react";
import { api } from "./api";
import {
  allowedTemplateCreateScopes,
  sanitizeBotConfigForTemplate,
  templateScopeLabel,
  type ActorTier,
  type TemplateScope,
} from "./templatesKb";

export function PublishTemplateModal({
  detail,
  actorTier,
  actorDepartment,
  onClose,
  onPublished,
}: {
  detail: any;
  actorTier: ActorTier;
  actorDepartment: string;
  onClose: () => void;
  onPublished?: (tplName: string) => void;
}) {
  const prefill = useMemo(() => sanitizeBotConfigForTemplate(detail), [detail]);
  const scopes = useMemo(() => allowedTemplateCreateScopes(actorTier), [actorTier]);

  const [name, setName] = useState(prefill.name);
  const [summary, setSummary] = useState(prefill.summary);
  const [scopeType, setScopeType] = useState<TemplateScope>(scopes[0] || "personal");
  const [department, setDepartment] = useState(actorDepartment);
  const [systemPrompt, setSystemPrompt] = useState(prefill.systemPrompt);
  const [communicationRules, setCommunicationRules] = useState(prefill.communicationRules);
  const [routines, setRoutines] = useState(prefill.suggestedRoutines.join("\n"));
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const handleSubmit = async () => {
    if (!name.trim()) {
      setError("请输入模板名称");
      return;
    }
    setSaving(true);
    setError("");
    try {
      await api.createBotTemplate({
        name: name.trim(),
        summary: summary.trim(),
        scopeType,
        department: scopeType === "department" ? department.trim() : "",
        systemPrompt,
        communicationRules,
        suggestedRoutines: routines.split("\n").map((s) => s.trim()).filter(Boolean),
        recommendedModelId: prefill.recommendedModelId,
        recommendedModelParams: prefill.recommendedModelParams,
        recommendedConnectorIds: prefill.recommendedConnectorIds,
        sourceAgentId: prefill.sourceAgentId,
      });
      onPublished?.(name.trim());
      onClose();
    } catch (err: any) {
      setError(err?.message || "发布为模板失败");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="tk-modal-backdrop" role="dialog" aria-modal="true">
      <div className="tk-modal">
        <h3 className="tk-modal-title">将当前 Bot 发布为模板</h3>
        <div className="tk-alert tk-alert-success">
          已自动预填非敏感配置并剔除所有密钥与个人凭证；服务端入库前将再次执行密钥红线校验。
        </div>
        {error ? <div className="tk-alert tk-alert-error">{error}</div> : null}
        <div className="tk-form-group">
          <label className="tk-label">模板名称</label>
          <input className="tk-input" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div className="tk-form-group">
          <label className="tk-label">发布作用域</label>
          <select className="tk-select" value={scopeType} onChange={(e) => setScopeType(e.target.value as TemplateScope)}>
            {scopes.map((sc) => (
              <option key={sc} value={sc}>{templateScopeLabel(sc)}</option>
            ))}
          </select>
        </div>
        {scopeType === "department" ? (
          <div className="tk-form-group">
            <label className="tk-label">目标部门</label>
            <input
              className="tk-input"
              value={department}
              onChange={(e) => setDepartment(e.target.value)}
              disabled={actorTier === "bot_admin" && Boolean(actorDepartment)}
            />
          </div>
        ) : null}
        <div className="tk-form-group">
          <label className="tk-label">简介</label>
          <input className="tk-input" value={summary} onChange={(e) => setSummary(e.target.value)} />
        </div>
        <div className="tk-form-group">
          <label className="tk-label">系统提示词</label>
          <textarea className="tk-textarea" value={systemPrompt} onChange={(e) => setSystemPrompt(e.target.value)} />
        </div>
        <div className="tk-form-group">
          <label className="tk-label">沟通规则</label>
          <input className="tk-input" value={communicationRules} onChange={(e) => setCommunicationRules(e.target.value)} />
        </div>
        <div className="tk-form-group">
          <label className="tk-label">建议例行任务（每行一条）</label>
          <textarea className="tk-textarea" value={routines} onChange={(e) => setRoutines(e.target.value)} />
        </div>
        <div className="tk-modal-footer">
          <button type="button" className="tk-btn-soft" onClick={onClose}>取消</button>
          <button type="button" className="tk-btn-primary" disabled={saving || scopes.length === 0} onClick={handleSubmit}>
            {saving ? "发布中…" : "确认发布模板"}
          </button>
        </div>
      </div>
    </div>
  );
}
