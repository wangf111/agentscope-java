import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { api } from "./api";
import {
  AUDIT_ACTION_FILTER_OPTIONS,
  auditActionLabel,
  auditStatusMeta,
  clampProgressPercent,
  formatAuditSummary,
  formatAuditTimestamp,
  formatQuotaPercent,
  formatQuotaTokens,
  progressTone,
  quotaActionLabel,
  quotaPeriodLabel,
  quotaScopeLabel,
  resolveQuotaAuditRole,
  type AdminAuditLogItem,
  type AuditLogsResponse,
  type QuotaAction,
  type QuotaPeriod,
  type QuotaRuleMatch,
  type QuotaScopeType,
  type QuotaStatusResponse,
  type TokenQuotaRule,
} from "./quotaAudit";

type BotOption = {
  agent_id?: string;
  id?: string;
  name?: string;
};

type RuleFormState = {
  id: string;
  scopeType: QuotaScopeType;
  scopeId: string;
  period: QuotaPeriod;
  limitTokens: string;
  warnPercent: string;
  action: QuotaAction;
  enabled: boolean;
  note: string;
};

const EMPTY_FORM: RuleFormState = {
  id: "",
  scopeType: "user",
  scopeId: "",
  period: "daily",
  limitTokens: "100000",
  warnPercent: "80",
  action: "warn",
  enabled: true,
  note: "",
};

const DEFAULT_AUDIT_LIMIT = 20;

export function QuotaAuditView({
  user,
  bots = [],
  onBack,
}: {
  user: any;
  bots?: BotOption[];
  onBack: () => void;
}) {
  const role = resolveQuotaAuditRole(user);
  const isAdmin = role === "admin";
  const isBotAdmin = role === "bot_admin";
  const canViewAudit = isAdmin || isBotAdmin;

  const [activeTab, setActiveTab] = useState<"quota" | "audit">("quota");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  // Quota state
  const [statusData, setStatusData] = useState<QuotaStatusResponse | null>(null);
  const [rules, setRules] = useState<TokenQuotaRule[]>([]);
  const [formOpen, setFormOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [form, setForm] = useState<RuleFormState>(EMPTY_FORM);
  const [confirmDeleteId, setConfirmDeleteId] = useState("");

  // Audit state
  const [auditData, setAuditData] = useState<AuditLogsResponse>({
    total: 0,
    limit: DEFAULT_AUDIT_LIMIT,
    offset: 0,
    items: [],
  });
  const [auditLoading, setAuditLoading] = useState(false);
  const [filterAction, setFilterAction] = useState("");
  const [filterActor, setFilterActor] = useState("");
  const [filterStatus, setFilterStatus] = useState("");
  const [filterFrom, setFilterFrom] = useState("");
  const [filterTo, setFilterTo] = useState("");
  const [auditOffset, setAuditOffset] = useState(0);

  const botNameById = useMemo(() => {
    const m = new Map<string, string>();
    for (const b of bots || []) {
      const id = String(b.agent_id || b.id || "");
      if (id) m.set(id, String(b.name || id));
    }
    return m;
  }, [bots]);

  const statusByRuleId = useMemo(() => {
    const m = new Map<string, QuotaRuleMatch>();
    const list = [
      ...(statusData?.allRules || []),
      ...(statusData?.managedBotRules || []),
      ...(statusData?.myStatus?.matchedRules || []),
    ];
    for (const item of list) {
      if (item?.ruleId && !m.has(item.ruleId)) {
        m.set(item.ruleId, item);
      }
    }
    return m;
  }, [statusData]);

  const loadQuotaData = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const tasks: Promise<any>[] = [api.getQuotaStatus()];
      if (isAdmin || isBotAdmin) {
        tasks.push(api.listQuotaRules());
      }
      const [st, ruleRes] = await Promise.all(tasks);
      setStatusData(st || null);
      if (ruleRes && Array.isArray(ruleRes.items)) {
        setRules(ruleRes.items);
      } else {
        setRules([]);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载配额数据失败");
    } finally {
      setLoading(false);
    }
  }, [isAdmin, isBotAdmin]);

  const loadAuditData = useCallback(
    async (nextOffset: number, overrides?: { action?: string; actor?: string; status?: string; from?: string; to?: string }) => {
      if (!canViewAudit) return;
      setAuditLoading(true);
      setError("");
      try {
        const res = await api.listAuditLogs({
          limit: DEFAULT_AUDIT_LIMIT,
          offset: nextOffset,
          action: overrides ? overrides.action : filterAction,
          actor: overrides ? overrides.actor : filterActor,
          status: overrides ? overrides.status : filterStatus,
          from: overrides ? overrides.from : filterFrom,
          to: overrides ? overrides.to : filterTo,
        });
        setAuditData({
          total: Number(res?.total || 0),
          limit: Number(res?.limit || DEFAULT_AUDIT_LIMIT),
          offset: Number(res?.offset || 0),
          items: Array.isArray(res?.items) ? res.items : [],
        });
        setAuditOffset(Number(res?.offset || 0));
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载审计日志失败");
      } finally {
        setAuditLoading(false);
      }
    },
    [canViewAudit, filterAction, filterActor, filterStatus, filterFrom, filterTo],
  );

  useEffect(() => {
    void loadQuotaData();
  }, [loadQuotaData]);

  useEffect(() => {
    if (canViewAudit && activeTab === "audit") {
      void loadAuditData(0);
    }
  }, [canViewAudit, activeTab, loadAuditData]);

  function openCreateForm() {
    setForm({ ...EMPTY_FORM });
    setFormOpen(true);
    setNotice("");
    setError("");
  }

  function openEditForm(rule: TokenQuotaRule) {
    setForm({
      id: rule.id,
      scopeType: rule.scopeType,
      scopeId: rule.scopeId || "",
      period: rule.period,
      limitTokens: String(rule.limitTokens),
      warnPercent: String(rule.warnPercent),
      action: rule.action,
      enabled: rule.enabled,
      note: rule.note || "",
    });
    setFormOpen(true);
    setNotice("");
    setError("");
  }

  async function handleSubmitRule(e: FormEvent) {
    e.preventDefault();
    if (!isAdmin) return;
    const limitTokens = Number(form.limitTokens);
    const warnPercent = Number(form.warnPercent);
    if (!Number.isFinite(limitTokens) || limitTokens <= 0) {
      setError("Token 上限必须为大于 0 的正整数");
      return;
    }
    if (!Number.isFinite(warnPercent) || warnPercent < 1 || warnPercent > 100) {
      setError("预警阈值必须在 1% 到 100% 之间");
      return;
    }
    if (form.scopeType !== "global" && !form.scopeId.trim()) {
      setError("非全局规则必须填写目标对象 ID");
      return;
    }
    setSaving(true);
    setError("");
    setNotice("");
    try {
      const payload = {
        scopeType: form.scopeType,
        scopeId: form.scopeType === "global" ? "" : form.scopeId.trim(),
        period: form.period,
        limitTokens: Math.round(limitTokens),
        warnPercent: Math.round(warnPercent),
        action: form.action,
        enabled: form.enabled,
        note: form.note.trim(),
      };
      if (form.id) {
        await api.updateQuotaRule(form.id, payload);
        setNotice("配额规则已更新");
      } else {
        await api.createQuotaRule(payload);
        setNotice("配额规则已创建");
      }
      setFormOpen(false);
      setForm({ ...EMPTY_FORM });
      await loadQuotaData();
    } catch (err) {
      setError(err instanceof Error ? err.message : "保存配额规则失败");
    } finally {
      setSaving(false);
    }
  }

  async function handleToggleEnabled(rule: TokenQuotaRule) {
    if (!isAdmin) return;
    setError("");
    setNotice("");
    try {
      await api.updateQuotaRule(rule.id, { enabled: !rule.enabled });
      setNotice(rule.enabled ? "已停用该配额规则" : "已启用该配额规则");
      await loadQuotaData();
    } catch (err) {
      setError(err instanceof Error ? err.message : "切换状态失败");
    }
  }

  async function handleDeleteRule(id: string) {
    if (!isAdmin) return;
    setError("");
    setNotice("");
    try {
      await api.deleteQuotaRule(id);
      setConfirmDeleteId("");
      setNotice("配额规则已删除");
      await loadQuotaData();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除配额规则失败");
    }
  }

  function handleAuditSearch(e: FormEvent) {
    e.preventDefault();
    void loadAuditData(0);
  }

  function handleAuditReset() {
    setFilterAction("");
    setFilterActor("");
    setFilterStatus("");
    setFilterFrom("");
    setFilterTo("");
    void loadAuditData(0, { action: "", actor: "", status: "", from: "", to: "" });
  }

  function formatScopeTarget(scopeType: string, scopeId: string): string {
    if (scopeType === "global") return "全平台";
    if (scopeType === "agent") {
      const name = botNameById.get(scopeId);
      return name ? `${name} (${scopeId})` : scopeId;
    }
    return scopeId || "-";
  }

  const myMatches = statusData?.myStatus?.matchedRules || [];
  const allRuleStatuses = statusData?.allRules || [];
  const managedBotStatuses = statusData?.managedBotRules || [];

  const warnCount = allRuleStatuses.filter((r) => r.warnReached && !r.exceeded).length;
  const exceededCount = allRuleStatuses.filter((r) => r.exceeded).length;

  const roleBadgeLabel = isAdmin ? "超级管理员视角" : isBotAdmin ? "Bot 管理员只读视角" : "个人配额视角";
  const subtitle = isAdmin
    ? "管理全平台员工、部门、Bot 与全局 Token 配额预算，并审计关键管理与安全变更。"
    : isBotAdmin
      ? "查看本人配额进度、本人负责 Bot 的配额消耗与相关管理审计记录（只读，不含他人明细）。"
      : "查看本人当前日度 / 月度 Token 配额使用进度与预警提示。";

  const hasPrevPage = auditOffset > 0;
  const hasNextPage = auditOffset + auditData.limit < auditData.total;
  const currentPage = Math.floor(auditOffset / Math.max(1, auditData.limit)) + 1;
  const totalPages = Math.max(1, Math.ceil(auditData.total / Math.max(1, auditData.limit)));

  return (
    <div className="qa-page">
      <div className="qa-header">
        <div className="qa-header-left">
          <div className="qa-title-row">
            <h1 className="qa-title">配额与审计</h1>
            <span className={`qa-badge qa-badge--${role}`}>{roleBadgeLabel}</span>
          </div>
          <p className="qa-subtitle">{subtitle}</p>
        </div>
        <div className="qa-header-actions">
          <button
            type="button"
            className="qa-btn"
            onClick={() => (activeTab === "audit" ? void loadAuditData(auditOffset) : void loadQuotaData())}
          >
            刷新
          </button>
          <button type="button" className="qa-btn" onClick={onBack}>
            返回 Bot 广场
          </button>
        </div>
      </div>

      {canViewAudit ? (
        <div className="qa-tabs" role="tablist">
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "quota"}
            className={`qa-tab${activeTab === "quota" ? " qa-tab--active" : ""}`}
            onClick={() => setActiveTab("quota")}
          >
            {isAdmin ? "配额预算管理" : "配额进度"}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === "audit"}
            className={`qa-tab${activeTab === "audit" ? " qa-tab--active" : ""}`}
            onClick={() => setActiveTab("audit")}
          >
            {isAdmin ? "管理审计日志" : "相关审计"}
          </button>
        </div>
      ) : null}

      {error ? (
        <div className="qa-banner qa-banner--error" role="alert">
          <span>{error}</span>
          <button type="button" className="qa-btn qa-btn--sm" onClick={() => setError("")}>
            关闭
          </button>
        </div>
      ) : null}

      {notice ? (
        <div className="qa-banner qa-banner--success" role="status">
          <span>{notice}</span>
          <button type="button" className="qa-btn qa-btn--sm" onClick={() => setNotice("")}>
            关闭
          </button>
        </div>
      ) : null}

      {statusData?.myStatus?.blocked && statusData.myStatus.message ? (
        <div className="qa-banner qa-banner--error" role="alert">
          <span>{statusData.myStatus.message}</span>
        </div>
      ) : statusData?.myStatus?.warning && statusData.myStatus.message ? (
        <div className="qa-banner qa-banner--warn" role="status">
          <span>{statusData.myStatus.message}</span>
        </div>
      ) : null}

      {/* ---- TAB 1: QUOTA ---- */}
      {activeTab === "quota" ? (
        <>
          {isAdmin ? (
            <div className="qa-summary-grid">
              <div className="qa-stat-card">
                <span className="qa-stat-label">配额规则总数</span>
                <span className="qa-stat-value">{rules.length}</span>
                <span className="qa-stat-hint">覆盖全局 / 部门 / 员工 / Bot 四维度</span>
              </div>
              <div className="qa-stat-card">
                <span className="qa-stat-label">启用中规则</span>
                <span className="qa-stat-value">{allRuleStatuses.length}</span>
                <span className="qa-stat-hint">按 Asia/Shanghai 日/月切分实时统计</span>
              </div>
              <div className="qa-stat-card">
                <span className="qa-stat-label">达到预警阈值</span>
                <span className="qa-stat-value">{warnCount}</span>
                <span className="qa-stat-hint">已触发预警但尚未超限</span>
              </div>
              <div className="qa-stat-card">
                <span className="qa-stat-label">已超限规则</span>
                <span className="qa-stat-value">{exceededCount}</span>
                <span className="qa-stat-hint">block 策略将拦截新对话轮次</span>
              </div>
            </div>
          ) : null}

          {/* Personal quota progress (shown for member & bot_admin, and also if admin has matched rules) */}
          {(!isAdmin || myMatches.length > 0) ? (
            <section className="qa-card">
              <div className="qa-card-header">
                <div>
                  <h2 className="qa-card-title">本人实时配额进度</h2>
                  <p className="qa-card-sub">依据当前生效的个人、所属部门与全局配额规则实时汇总（Asia/Shanghai）。</p>
                </div>
              </div>
              {loading && myMatches.length === 0 ? (
                <div className="qa-empty">正在加载配额进度...</div>
              ) : myMatches.length === 0 ? (
                <div className="qa-empty">当前暂无生效中的个人或全局配额限制。</div>
              ) : (
                <div className="qa-progress-list">
                  {myMatches.map((m) => {
                    const tone = progressTone(m);
                    return (
                      <div className="qa-progress-card" key={m.ruleId}>
                        <div className="qa-progress-top">
                          <span className="qa-progress-title">
                            {quotaPeriodLabel(m.period)} · {quotaScopeLabel(m.scopeType)}
                            {m.scopeId ? `（${formatScopeTarget(m.scopeType, m.scopeId)}）` : ""}
                          </span>
                          <span className={`qa-badge qa-badge--${m.action}`}>{quotaActionLabel(m.action)}</span>
                        </div>
                        <progress
                          className={`qa-progress qa-progress--${tone}`}
                          max={100}
                          value={clampProgressPercent(m.usagePercent)}
                          aria-label={`${quotaScopeLabel(m.scopeType)}配额使用率`}
                        />
                        <div className="qa-progress-meta">
                          <span>
                            已用 {formatQuotaTokens(m.usedTokens)} / 上限 {formatQuotaTokens(m.limitTokens)} Token
                          </span>
                          <span>
                            {formatQuotaPercent(m.usagePercent)}（预警 {m.warnPercent}%）
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </section>
          ) : null}

          {/* Managed Bots quota progress for bot_admin */}
          {isBotAdmin ? (
            <section className="qa-card">
              <div className="qa-card-header">
                <div>
                  <h2 className="qa-card-title">本人负责 Bot 的配额规则与进度</h2>
                  <p className="qa-card-sub">仅展示您负责的 Bot 总体配额消耗（只读，不含其他员工明细）。</p>
                </div>
              </div>
              {managedBotStatuses.length === 0 ? (
                <div className="qa-empty">您负责的 Bot 当前暂无已启用的配额规则。</div>
              ) : (
                <div className="qa-progress-list">
                  {managedBotStatuses.map((m) => {
                    const tone = progressTone(m);
                    return (
                      <div className="qa-progress-card" key={m.ruleId}>
                        <div className="qa-progress-top">
                          <span className="qa-progress-title">
                            {formatScopeTarget("agent", m.scopeId)} · {quotaPeriodLabel(m.period)}
                          </span>
                          <span className={`qa-badge qa-badge--${m.action}`}>{quotaActionLabel(m.action)}</span>
                        </div>
                        <progress
                          className={`qa-progress qa-progress--${tone}`}
                          max={100}
                          value={clampProgressPercent(m.usagePercent)}
                          aria-label={`Bot ${m.scopeId} 配额使用率`}
                        />
                        <div className="qa-progress-meta">
                          <span>
                            已用 {formatQuotaTokens(m.usedTokens)} / 上限 {formatQuotaTokens(m.limitTokens)} Token
                          </span>
                          <span>
                            {formatQuotaPercent(m.usagePercent)}（周期 {m.periodKey}）
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </section>
          ) : null}

          {/* Admin Quota Rules CRUD Table + Inline Form */}
          {isAdmin ? (
            <section className="qa-card">
              <div className="qa-card-header">
                <div>
                  <h2 className="qa-card-title">配额规则列表</h2>
                  <p className="qa-card-sub">支持全局、部门、员工、Bot 四维度配置日度/月度 Token 上限与预警/拦截策略。</p>
                </div>
                <button type="button" className="qa-btn qa-btn--primary" onClick={openCreateForm}>
                  + 新增配额规则
                </button>
              </div>

              {formOpen ? (
                <form className="qa-card" onSubmit={handleSubmitRule}>
                  <div className="qa-card-header">
                    <h3 className="qa-card-title">{form.id ? "编辑配额规则" : "新增配额规则"}</h3>
                  </div>
                  <div className="qa-form-grid">
                    <label className="qa-field">
                      <span className="qa-label">适用维度</span>
                      <select
                        className="qa-select"
                        value={form.scopeType}
                        onChange={(e) => {
                          const next = e.target.value as QuotaScopeType;
                          setForm((prev) => ({
                            ...prev,
                            scopeType: next,
                            scopeId: next === "global" ? "" : prev.scopeId,
                          }));
                        }}
                      >
                        <option value="global">全局（global）</option>
                        <option value="department">部门（department）</option>
                        <option value="user">员工（user）</option>
                        <option value="agent">Bot（agent）</option>
                      </select>
                    </label>

                    <label className="qa-field">
                      <span className="qa-label">目标对象 ID</span>
                      <input
                        className="qa-input"
                        type="text"
                        disabled={form.scopeType === "global"}
                        placeholder={
                          form.scopeType === "global"
                            ? "全局规则无需填写"
                            : form.scopeType === "department"
                              ? "例如：华大研究院"
                              : form.scopeType === "agent"
                                ? "输入 Bot agent_id"
                                : "输入员工 user_id"
                        }
                        value={form.scopeId}
                        onChange={(e) => setForm((prev) => ({ ...prev, scopeId: e.target.value }))}
                      />
                    </label>

                    <label className="qa-field">
                      <span className="qa-label">统计周期</span>
                      <select
                        className="qa-select"
                        value={form.period}
                        onChange={(e) => setForm((prev) => ({ ...prev, period: e.target.value as QuotaPeriod }))}
                      >
                        <option value="daily">日度（daily）</option>
                        <option value="monthly">月度（monthly）</option>
                      </select>
                    </label>

                    <label className="qa-field">
                      <span className="qa-label">Token 上限</span>
                      <input
                        className="qa-input"
                        type="number"
                        min={1}
                        step={1}
                        required
                        value={form.limitTokens}
                        onChange={(e) => setForm((prev) => ({ ...prev, limitTokens: e.target.value }))}
                      />
                    </label>

                    <label className="qa-field">
                      <span className="qa-label">预警阈值（%）</span>
                      <input
                        className="qa-input"
                        type="number"
                        min={1}
                        max={100}
                        required
                        value={form.warnPercent}
                        onChange={(e) => setForm((prev) => ({ ...prev, warnPercent: e.target.value }))}
                      />
                    </label>

                    <label className="qa-field">
                      <span className="qa-label">超额策略</span>
                      <select
                        className="qa-select"
                        value={form.action}
                        onChange={(e) => setForm((prev) => ({ ...prev, action: e.target.value as QuotaAction }))}
                      >
                        <option value="warn">仅预警放行（warn）</option>
                        <option value="block">超额拦截（block）</option>
                      </select>
                    </label>

                    <label className="qa-field qa-field--wide">
                      <span className="qa-label">备注说明</span>
                      <input
                        className="qa-input"
                        type="text"
                        placeholder="可选：说明该预算规则的用途或审批背景"
                        value={form.note}
                        onChange={(e) => setForm((prev) => ({ ...prev, note: e.target.value }))}
                      />
                    </label>
                  </div>

                  <label className="qa-checkbox-row">
                    <input
                      type="checkbox"
                      checked={form.enabled}
                      onChange={(e) => setForm((prev) => ({ ...prev, enabled: e.target.checked }))}
                    />
                    <span>启用此配额规则</span>
                  </label>

                  <div className="qa-form-actions">
                    <button type="submit" className="qa-btn qa-btn--primary" disabled={saving}>
                      {saving ? "保存中..." : form.id ? "保存修改" : "创建规则"}
                    </button>
                    <button
                      type="button"
                      className="qa-btn"
                      onClick={() => {
                        setFormOpen(false);
                        setForm({ ...EMPTY_FORM });
                      }}
                    >
                      取消
                    </button>
                  </div>
                </form>
              ) : null}

              {loading && rules.length === 0 ? (
                <div className="qa-empty">正在加载配额规则...</div>
              ) : rules.length === 0 ? (
                <div className="qa-empty">暂无配额规则，点击右上角「+ 新增配额规则」创建。</div>
              ) : (
                <div className="qa-table-wrap">
                  <table className="qa-table">
                    <thead>
                      <tr>
                        <th>维度</th>
                        <th>目标对象</th>
                        <th>周期</th>
                        <th>上限 Token</th>
                        <th>实时进度</th>
                        <th>策略</th>
                        <th>状态</th>
                        <th>操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rules.map((r) => {
                        const match = statusByRuleId.get(r.id);
                        const pct = match ? match.usagePercent : 0;
                        const tone = match ? progressTone(match) : "ok";
                        return (
                          <tr key={r.id}>
                            <td>
                              <span className="qa-badge qa-badge--scope">{quotaScopeLabel(r.scopeType)}</span>
                            </td>
                            <td>
                              <div>{formatScopeTarget(r.scopeType, r.scopeId)}</div>
                              {r.note ? <div className="qa-cell-sub">{r.note}</div> : null}
                            </td>
                            <td>{quotaPeriodLabel(r.period)}</td>
                            <td>
                              <div>{formatQuotaTokens(r.limitTokens)}</div>
                              <div className="qa-cell-sub">预警 {r.warnPercent}%</div>
                            </td>
                            <td>
                              <div className="qa-cell-progress">
                                <progress
                                  className={`qa-progress qa-progress--${tone}`}
                                  max={100}
                                  value={clampProgressPercent(pct)}
                                  aria-label={`规则 ${r.id} 进度`}
                                />
                                <span className="qa-cell-sub">
                                  {match
                                    ? `${formatQuotaTokens(match.usedTokens)}（${formatQuotaPercent(pct)}）`
                                    : r.enabled
                                      ? "0（0.0%）"
                                      : "已停用"}
                                </span>
                              </div>
                            </td>
                            <td>
                              <span className={`qa-badge qa-badge--${r.action}`}>{quotaActionLabel(r.action)}</span>
                            </td>
                            <td>
                              <span className={`qa-badge qa-badge--${r.enabled ? "enabled" : "disabled"}`}>
                                {r.enabled ? "已启用" : "已停用"}
                              </span>
                            </td>
                            <td>
                              <div className="qa-actions-cell">
                                <button type="button" className="qa-btn qa-btn--sm" onClick={() => openEditForm(r)}>
                                  编辑
                                </button>
                                <button type="button" className="qa-btn qa-btn--sm" onClick={() => void handleToggleEnabled(r)}>
                                  {r.enabled ? "停用" : "启用"}
                                </button>
                                {confirmDeleteId === r.id ? (
                                  <>
                                    <button
                                      type="button"
                                      className="qa-btn qa-btn--sm qa-btn--danger"
                                      onClick={() => void handleDeleteRule(r.id)}
                                    >
                                      确认删除
                                    </button>
                                    <button
                                      type="button"
                                      className="qa-btn qa-btn--sm"
                                      onClick={() => setConfirmDeleteId("")}
                                    >
                                      取消
                                    </button>
                                  </>
                                ) : (
                                  <button
                                    type="button"
                                    className="qa-btn qa-btn--sm qa-btn--danger"
                                    onClick={() => setConfirmDeleteId(r.id)}
                                  >
                                    删除
                                  </button>
                                )}
                              </div>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          ) : null}
        </>
      ) : null}

      {/* ---- TAB 2: AUDIT LOGS (admin & bot_admin only) ---- */}
      {canViewAudit && activeTab === "audit" ? (
        <section className="qa-card">
          <div className="qa-card-header">
            <div>
              <h2 className="qa-card-title">{isAdmin ? "全平台管理审计日志" : "本人与负责 Bot 相关审计日志"}</h2>
              <p className="qa-card-sub">
                自动记录角色变更、模型配置、配额规则、超额拦截、连接器与钉钉通道变更；所有密钥字段已服务端递归脱敏。
              </p>
            </div>
          </div>

          <form className="qa-filter-bar" onSubmit={handleAuditSearch}>
            <label className="qa-filter-item">
              <span className="qa-label">动作类型</span>
              <select
                className="qa-select"
                value={filterAction}
                onChange={(e) => setFilterAction(e.target.value)}
              >
                {AUDIT_ACTION_FILTER_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
            </label>

            <label className="qa-filter-item">
              <span className="qa-label">操作者关键词</span>
              <input
                className="qa-input"
                type="text"
                placeholder="姓名 / 工号 / userId"
                value={filterActor}
                onChange={(e) => setFilterActor(e.target.value)}
              />
            </label>

            <label className="qa-filter-item">
              <span className="qa-label">状态</span>
              <select
                className="qa-select"
                value={filterStatus}
                onChange={(e) => setFilterStatus(e.target.value)}
              >
                <option value="">全部状态</option>
                <option value="success">成功</option>
                <option value="blocked">已拦截</option>
                <option value="denied">越权拒绝</option>
                <option value="failed">失败</option>
              </select>
            </label>

            <label className="qa-filter-item">
              <span className="qa-label">开始日期</span>
              <input
                className="qa-input"
                type="date"
                value={filterFrom}
                onChange={(e) => setFilterFrom(e.target.value)}
              />
            </label>

            <label className="qa-filter-item">
              <span className="qa-label">结束日期</span>
              <input
                className="qa-input"
                type="date"
                value={filterTo}
                onChange={(e) => setFilterTo(e.target.value)}
              />
            </label>

            <div className="qa-filter-actions">
              <button type="submit" className="qa-btn qa-btn--primary" disabled={auditLoading}>
                查询
              </button>
              <button type="button" className="qa-btn" onClick={handleAuditReset} disabled={auditLoading}>
                重置
              </button>
            </div>
          </form>

          {auditLoading && auditData.items.length === 0 ? (
            <div className="qa-empty">正在加载审计日志...</div>
          ) : auditData.items.length === 0 ? (
            <div className="qa-empty">当前筛选条件下暂无审计记录。</div>
          ) : (
            <div className="qa-table-wrap">
              <table className="qa-table">
                <thead>
                  <tr>
                    <th className="qa-audit-time">时间（UTC+8）</th>
                    <th>操作者</th>
                    <th>动作</th>
                    <th>目标</th>
                    <th>脱敏摘要</th>
                    <th>状态</th>
                    <th>来源</th>
                  </tr>
                </thead>
                <tbody>
                  {auditData.items.map((item: AdminAuditLogItem) => {
                    const st = auditStatusMeta(item.status);
                    return (
                      <tr key={item.id}>
                        <td className="qa-cell-mono qa-audit-time">{formatAuditTimestamp(item.createdAt)}</td>
                        <td>
                          <div>
                            {item.actorName || item.actorUserId || "-"}
                            {item.actorEmployeeNo ? `（${item.actorEmployeeNo}）` : ""}
                          </div>
                          {item.actorRoles ? <div className="qa-cell-sub">{item.actorRoles}</div> : null}
                        </td>
                        <td>
                          <div>{auditActionLabel(item.action)}</div>
                          <div className="qa-cell-sub qa-cell-mono">{item.action}</div>
                        </td>
                        <td>
                          <div>{item.targetType || "-"}</div>
                          {item.targetId ? <div className="qa-cell-sub qa-cell-mono">{item.targetId}</div> : null}
                        </td>
                        <td className="qa-cell-summary">{formatAuditSummary(item.summary)}</td>
                        <td>
                          <span className={`qa-badge qa-badge--status-${st.tone}`}>{st.label}</span>
                        </td>
                        <td>{item.source || "-"}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}

          <div className="qa-pagination">
            <span>
              共 {auditData.total} 条记录 · 第 {currentPage} / {totalPages} 页（每页 {auditData.limit} 条）
            </span>
            <div className="qa-pagination-btns">
              <button
                type="button"
                className="qa-btn qa-btn--sm"
                disabled={!hasPrevPage || auditLoading}
                onClick={() => void loadAuditData(Math.max(0, auditOffset - auditData.limit))}
              >
                上一页
              </button>
              <button
                type="button"
                className="qa-btn qa-btn--sm"
                disabled={!hasNextPage || auditLoading}
                onClick={() => void loadAuditData(auditOffset + auditData.limit)}
              >
                下一页
              </button>
            </div>
          </div>
        </section>
      ) : null}
    </div>
  );
}
