import { useEffect, useState } from "react";
import {
  cancelCredentialForm,
  openCredentialForm,
  submitCredentialForm,
  type CredentialFormAutoContinuation,
  type CredentialFormBlock,
  type CredentialFormFieldDef,
} from "../api";

interface Props {
  item: CredentialFormBlock;
  onUpdated?: (updated: CredentialFormBlock) => void;
}

export function CredentialFormCard({ item, onUpdated }: Props) {
  const [expanded, setExpanded] = useState(false);
  const [opening, setOpening] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [formToken, setFormToken] = useState("");
  const [fields, setFields] = useState<CredentialFormFieldDef[]>(item.fields || []);
  const [values, setValues] = useState<Record<string, string>>({});
  const [status, setStatus] = useState(item.status || "pending");
  const [credentialRef, setCredentialRef] = useState(item.credentialRef || "");
  const [autoCont, setAutoCont] = useState<CredentialFormAutoContinuation | null>(item.autoContinuation || null);
  const [error, setError] = useState("");

  // Clear sensitive memory on unmount
  useEffect(() => {
    return () => {
      setFormToken("");
      setValues({});
    };
  }, []);

  // 历史卡片以最新状态为准，不保留较早的失败提示。
  useEffect(() => {
    setStatus(item.status || "pending");
    setCredentialRef(item.credentialRef || "");
    setAutoCont(item.autoContinuation || null);
    if (item.status && item.status !== "pending") {
      setError("");
    }
  }, [item.status, item.credentialRef, item.autoContinuation]);

  async function handleOpen() {
    if (opening || status !== "pending") return;
    setOpening(true);
    setError("");
    try {
      const opened = await openCredentialForm(item.formId);
      setFormToken(opened.formToken);
      if (Array.isArray(opened.fields) && opened.fields.length > 0) {
        setFields(opened.fields);
      }
      setExpanded(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : "打开安全凭证卡片失败");
    } finally {
      setOpening(false);
    }
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (submitting || !formToken || status !== "pending") return;
    for (const f of fields) {
      if (f.required && !(values[f.name] || "").trim()) {
        setError(`请填写必填项：${f.label}`);
        return;
      }
    }
    setSubmitting(true);
    setError("");
    try {
      const res = await submitCredentialForm(item.formId, formToken, values);
      // Immediately wipe secret inputs and one-time token from memory
      setValues({});
      setFormToken("");
      setExpanded(false);
      setStatus("saved");
      setCredentialRef(res.credentialRef || "");
      setAutoCont(res.autoContinuation || null);
      onUpdated?.({
        ...item,
        status: "saved",
        credentialRef: res.credentialRef || "",
        targetId: res.targetId || item.targetId,
        autoContinuation: res.autoContinuation || null,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存凭证失败，请检查后重试");
    } finally {
      setSubmitting(false);
    }
  }

  async function handleCancel() {
    if (submitting || status !== "pending") return;
    setError("");
    try {
      await cancelCredentialForm(item.formId);
      setValues({});
      setFormToken("");
      setExpanded(false);
      setStatus("cancelled");
      onUpdated?.({ ...item, status: "cancelled" });
    } catch (err) {
      setError(err instanceof Error ? err.message : "取消失败");
    }
  }

  const scopeLabel = item.scope === "enterprise" ? "全企业" : "仅本人";
  const opLabel = item.operation === "replace" ? "覆盖更新" : "新建配置";

  return (
    <div className={`cf-card cf-status-${status}`} data-form-id={item.formId}>
      <div className="cf-head">
        <div className="cf-title-row">
          <span className="cf-lock-dot" aria-hidden="true" />
          <span className="cf-title">{item.title || "填写安全凭证"}</span>
        </div>
        <div className="cf-badges">
          <span className="cf-badge">{scopeLabel}</span>
          <span className="cf-badge cf-badge--op">{opLabel}</span>
        </div>
      </div>

      <div className="cf-meta">
        <span>目标配置：<strong>{item.targetName || item.targetType}</strong></span>
        <span className="cf-hint">提交即视为确认保存；凭证直接加密落库且只写不读，不会进入聊天记录、日志或模型上下文。</span>
      </div>

      {error ? (
        <div className="cf-error" role="alert" aria-live="polite">{error}</div>
      ) : null}

      {status === "pending" ? (
        expanded ? (
          <form className="cf-form" onSubmit={(e) => void handleSubmit(e)}>
            {fields.map((f) => (
              <label key={f.name} className="cf-field">
                <span className="cf-label">
                  {f.label}
                  {f.required ? <span className="cf-req" aria-hidden="true"> *</span> : null}
                </span>
                <input
                  type="password"
                  name={`cf_${f.name}`}
                  autoComplete="new-password"
                  className="cf-input"
                  placeholder={`请输入 ${f.label}`}
                  value={values[f.name] || ""}
                  onChange={(e) => setValues((prev) => ({ ...prev, [f.name]: e.target.value }))}
                  disabled={submitting}
                />
              </label>
            ))}
            <div className="cf-actions">
              <button type="submit" className="cf-btn cf-btn--primary" disabled={submitting}>
                {submitting ? "正在加密保存…" : "确认并加密保存"}
              </button>
              <button type="button" className="cf-btn cf-btn--ghost" disabled={submitting} onClick={() => void handleCancel()}>
                取消
              </button>
            </div>
          </form>
        ) : (
          <div className="cf-actions">
            <button type="button" className="cf-btn cf-btn--primary" disabled={opening} onClick={() => void handleOpen()}>
              {opening ? "正在打开…" : "展开安全填写"}
            </button>
            <button type="button" className="cf-btn cf-btn--ghost" disabled={opening} onClick={() => void handleCancel()}>
              取消
            </button>
          </div>
        )
      ) : status === "saved" ? (
        <div className="cf-done">
          <div className="cf-status-row">
            <span className="cf-state-pill cf-state-pill--ok">已加密保存</span>
            {credentialRef ? <code className="cf-ref">{credentialRef}</code> : null}
          </div>
          {autoCont?.tested ? (
            <div className={autoCont.ok ? "cf-cont cf-cont--ok" : "cf-cont cf-cont--warn"} aria-live="polite">
              {autoCont.ok
                ? `自动连通性测试通过 · 可用工具 ${autoCont.toolCount} 个`
                : `自动连通性测试未通过：${autoCont.testMessage}（已保存凭证未回滚，可重新发起更新）`}
            </div>
          ) : null}
        </div>
      ) : status === "expired" ? (
        <div className="cf-status-row">
          <span className="cf-state-pill cf-state-pill--muted">已过期，未保存</span>
        </div>
      ) : (
        <div className="cf-status-row">
          <span className="cf-state-pill cf-state-pill--muted">已取消，未保存</span>
        </div>
      )}
    </div>
  );
}
