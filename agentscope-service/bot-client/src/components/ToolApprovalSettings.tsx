import { useCallback, useEffect, useState } from "react";
import {
  createToolApprovalRule,
  deleteToolApprovalRule,
  getToolApprovalSettings,
  updateToolApprovalMode,
  updateToolApprovalRule,
  type ToolApprovalMode,
  type ToolApprovalRule,
  type ToolApprovalSettingsData,
} from "../api";

interface Props {
  onBack: () => void;
  onOpenAudit?: () => void;
}

interface RuleDraft {
  scope: "personal" | "enterprise";
  effect: "ask" | "never";
  ruleId?: string;
  rawText: string;
  toolsText: string;
}

export function ToolApprovalSettings({ onBack, onOpenAudit }: Props) {
  const [data, setData] = useState<ToolApprovalSettingsData | null>(null);
  const [loading, setLoading] = useState(true);
  const [savingMode, setSavingMode] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  const [draft, setDraft] = useState<RuleDraft | null>(null);
  const [submittingRule, setSubmittingRule] = useState(false);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getToolApprovalSettings();
      setData(res);
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "加载权限与审批设置失败" });
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleModeChange(next: ToolApprovalMode) {
    if (!data || data.mode === next || savingMode) return;
    setSavingMode(true);
    setNotice(null);
    try {
      await updateToolApprovalMode(next);
      setData({ ...data, mode: next });
      setNotice({
        kind: "ok",
        text: next === "run_all" ? "已切换为「全部运行」（安全红线仍需确认）" : "已切换为「自动审核」",
      });
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "切换审核模式失败" });
    } finally {
      setSavingMode(false);
    }
  }

  function openNewRule(scope: "personal" | "enterprise", effect: "ask" | "never") {
    setNotice(null);
    setDraft({ scope, effect, rawText: "", toolsText: "" });
  }

  function openEditRule(rule: ToolApprovalRule) {
    setNotice(null);
    setDraft({
      scope: rule.scope,
      effect: rule.effect,
      ruleId: rule.ruleId,
      rawText: rule.rawText,
      toolsText: (rule.parsedTools || []).join(", "),
    });
  }

  async function handleSaveRule(e: React.FormEvent) {
    e.preventDefault();
    if (!draft || submittingRule) return;
    const rawText = draft.rawText.trim();
    if (!rawText) {
      setNotice({ kind: "err", text: "请输入规则描述" });
      return;
    }
    const parsedTools = draft.toolsText
      .split(/[,，\s]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    setSubmittingRule(true);
    setNotice(null);
    try {
      if (draft.ruleId) {
        await updateToolApprovalRule(draft.ruleId, {
          scope: draft.scope,
          effect: draft.effect,
          rawText,
          parsedTools: parsedTools.length > 0 ? parsedTools : undefined,
        });
        setNotice({ kind: "ok", text: "规则已更新" });
      } else {
        await createToolApprovalRule({
          scope: draft.scope,
          effect: draft.effect,
          rawText,
          parsedTools: parsedTools.length > 0 ? parsedTools : undefined,
        });
        setNotice({ kind: "ok", text: "规则已添加" });
      }
      setDraft(null);
      await load();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "保存规则失败" });
    } finally {
      setSubmittingRule(false);
    }
  }

  async function handleDeleteRule(ruleId: string) {
    setNotice(null);
    try {
      await deleteToolApprovalRule(ruleId);
      setConfirmDeleteId(null);
      setNotice({ kind: "ok", text: "规则已删除" });
      await load();
    } catch (err) {
      setNotice({ kind: "err", text: err instanceof Error ? err.message : "删除规则失败" });
    }
  }

  function renderRuleItem(rule: ToolApprovalRule, editable: boolean) {
    const isDeleting = confirmDeleteId === rule.ruleId;
    return (
      <li key={rule.ruleId} className="ta-rule-item">
        <div className="ta-rule-main">
          <div className="ta-rule-text">{rule.rawText}</div>
          <div className="ta-rule-meta">
            {rule.parseStatus === "invalid" ? (
              <span className="ta-chip ta-chip--warn">未生效：{rule.parseError || "无法解析工具"}</span>
            ) : (
              (rule.parsedTools || []).map((t) => (
                <code key={t} className="ta-chip ta-chip--tool">{t}</code>
              ))
            )}
            {Object.entries(rule.parsedConditions || {}).map(([k, v]) => (
              <span key={k} className="ta-chip ta-chip--cond">{k}={v}</span>
            ))}
          </div>
        </div>
        {editable ? (
          <div className="ta-rule-actions">
            {isDeleting ? (
              <>
                <button
                  type="button"
                  className="ta-btn ta-btn--danger"
                  onClick={() => void handleDeleteRule(rule.ruleId)}
                >
                  确认删除
                </button>
                <button
                  type="button"
                  className="ta-btn ta-btn--ghost"
                  onClick={() => setConfirmDeleteId(null)}
                >
                  取消
                </button>
              </>
            ) : (
              <>
                <button
                  type="button"
                  className="ta-btn ta-btn--ghost"
                  onClick={() => openEditRule(rule)}
                >
                  编辑
                </button>
                <button
                  type="button"
                  className="ta-btn ta-btn--ghost ta-btn--danger-text"
                  onClick={() => setConfirmDeleteId(rule.ruleId)}
                >
                  删除
                </button>
              </>
            )}
          </div>
        ) : null}
      </li>
    );
  }

  return (
    <div className="ta-page">
      <header className="ta-header">
        <div>
          <h1 className="ta-title">权限与审批</h1>
          <p className="ta-subtitle">管理主 Bot 对话工具的审核模式与例外规则；安全红线始终需要人工确认。</p>
        </div>
        <button type="button" className="ta-btn ta-btn--ghost" onClick={onBack}>
          返回
        </button>
      </header>

      {notice ? (
        <div
          className={notice.kind === "err" ? "ta-banner ta-banner--err" : "ta-banner ta-banner--ok"}
          role="status"
          aria-live="polite"
        >
          {notice.text}
        </div>
      ) : null}

      {loading && !data ? (
        <div className="ta-empty">正在加载权限设置…</div>
      ) : data ? (
        <div className="ta-stack">
          <section className="ta-section" aria-labelledby="ta-mode-heading">
            <h2 id="ta-mode-heading" className="ta-section-title">审核模式</h2>
            <div className="ta-mode-grid" role="radiogroup" aria-label="审核模式">
              <button
                type="button"
                role="radio"
                aria-checked={data.mode === "auto_review"}
                className={data.mode === "auto_review" ? "ta-mode-card is-active" : "ta-mode-card"}
                disabled={savingMode}
                onClick={() => void handleModeChange("auto_review")}
              >
                <div className="ta-mode-head">
                  <span className="ta-radio-dot" aria-hidden="true" />
                  <span className="ta-mode-name">自动审核</span>
                  <span className="ta-badge ta-badge--default">推荐</span>
                </div>
                <p className="ta-mode-desc">系统按硬边界、企业规则、个人规则与风险逐项检查，需要时弹窗确认。</p>
              </button>

              <button
                type="button"
                role="radio"
                aria-checked={data.mode === "run_all"}
                className={data.mode === "run_all" ? "ta-mode-card is-active" : "ta-mode-card"}
                disabled={savingMode}
                onClick={() => void handleModeChange("run_all")}
              >
                <div className="ta-mode-head">
                  <span className="ta-radio-dot" aria-hidden="true" />
                  <span className="ta-mode-name">全部运行</span>
                </div>
                <p className="ta-mode-desc">低风险操作不询问直接执行（安全红线与企业强制规则除外）。</p>
              </button>
            </div>
          </section>

          {draft ? (
            <section className="ta-section ta-editor" aria-label="编辑审批规则">
              <h2 className="ta-section-title">
                {draft.ruleId ? "编辑规则" : "添加规则"}（
                {draft.scope === "enterprise" ? "企业强制规则" : draft.effect === "ask" ? "先询问" : "从不询问"}）
              </h2>
              <form className="ta-form" onSubmit={(e) => void handleSaveRule(e)}>
                <label className="ta-field">
                  <span className="ta-label">规则描述（自然语言）</span>
                  <input
                    type="text"
                    name="ruleRawText"
                    autoComplete="off"
                    className="ta-input"
                    placeholder="例如：给我自己的私有 Bot 改名从不询问"
                    value={draft.rawText}
                    onChange={(e) => setDraft({ ...draft, rawText: e.target.value })}
                  />
                </label>
                <label className="ta-field">
                  <span className="ta-label">匹配工具（选填，逗号分隔，留空自动解析）</span>
                  <input
                    type="text"
                    name="ruleParsedTools"
                    autoComplete="off"
                    className="ta-input"
                    placeholder="例如：rename_bot, switch_chat_model"
                    value={draft.toolsText}
                    onChange={(e) => setDraft({ ...draft, toolsText: e.target.value })}
                  />
                </label>
                <div className="ta-form-actions">
                  <button type="submit" className="ta-btn ta-btn--primary" disabled={submittingRule}>
                    {submittingRule ? "保存中…" : "保存规则"}
                  </button>
                  <button
                    type="button"
                    className="ta-btn ta-btn--ghost"
                    disabled={submittingRule}
                    onClick={() => setDraft(null)}
                  >
                    取消
                  </button>
                </div>
              </form>
            </section>
          ) : null}

          <section className="ta-section" aria-labelledby="ta-ent-heading">
            <div className="ta-section-head">
              <h2 id="ta-ent-heading" className="ta-section-title">企业强制规则（由管理员设置）</h2>
              <span className="ta-lock-badge">只读</span>
            </div>
            {data.enterpriseRules.length === 0 ? (
              <div className="ta-empty-inline">暂无企业强制规则</div>
            ) : (
              <ul className="ta-rule-list">
                {data.enterpriseRules.map((r) => renderRuleItem(r, false))}
              </ul>
            )}
          </section>

          <section className="ta-section" aria-labelledby="ta-ask-heading">
            <div className="ta-section-head">
              <h2 id="ta-ask-heading" className="ta-section-title">先询问</h2>
              <button
                type="button"
                className="ta-btn ta-btn--secondary"
                onClick={() => openNewRule("personal", "ask")}
              >
                ＋ 添加
              </button>
            </div>
            {data.personalAskRules.length === 0 ? (
              <div className="ta-empty-inline">暂无个人「先询问」规则</div>
            ) : (
              <ul className="ta-rule-list">
                {data.personalAskRules.map((r) => renderRuleItem(r, true))}
              </ul>
            )}
          </section>

          <section className="ta-section" aria-labelledby="ta-never-heading">
            <div className="ta-section-head">
              <h2 id="ta-never-heading" className="ta-section-title">从不询问</h2>
              <button
                type="button"
                className="ta-btn ta-btn--secondary"
                onClick={() => openNewRule("personal", "never")}
              >
                ＋ 添加
              </button>
            </div>
            {data.personalNeverRules.length === 0 ? (
              <div className="ta-empty-inline">暂无个人「从不询问」规则</div>
            ) : (
              <ul className="ta-rule-list">
                {data.personalNeverRules.map((r) => renderRuleItem(r, true))}
              </ul>
            )}
          </section>

          <section className="ta-section ta-section--redline" aria-labelledby="ta-redline-heading">
            <div className="ta-section-head">
              <h2 id="ta-redline-heading" className="ta-section-title">安全红线（系统固定，不可修改）</h2>
            </div>
            <ul className="ta-redline-list">
              {data.hardBoundaries.map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          </section>

          {data.isAdmin ? (
            <section className="ta-section ta-section--admin" aria-labelledby="ta-admin-heading">
              <div className="ta-section-head">
                <h2 id="ta-admin-heading" className="ta-section-title">企业管理（仅管理员可见）</h2>
                <div className="ta-admin-actions">
                  <button
                    type="button"
                    className="ta-btn ta-btn--secondary"
                    onClick={() => openNewRule("enterprise", "ask")}
                  >
                    ＋ 添加企业强制规则
                  </button>
                  {onOpenAudit ? (
                    <button type="button" className="ta-btn ta-btn--ghost" onClick={onOpenAudit}>
                      查看审批记录 →
                    </button>
                  ) : null}
                </div>
              </div>
              {data.enterpriseRules.length === 0 ? (
                <div className="ta-empty-inline">点击上方按钮为全企业配置强制审批规则。</div>
              ) : (
                <ul className="ta-rule-list">
                  {data.enterpriseRules.map((r) => renderRuleItem(r, true))}
                </ul>
              )}
            </section>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
