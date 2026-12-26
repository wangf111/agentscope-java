import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "./api";
import {
  clampProgressPercent,
  formatQuotaPercent,
  formatQuotaTokens,
  progressTone,
  quotaActionLabel,
  quotaPeriodLabel,
  quotaScopeLabel,
  type QuotaStatusResponse,
} from "./quotaAudit";
import {
  computeDailyBarMetrics,
  computeHorizontalBarWidth,
  formatTokensCompact,
  formatTokensFull,
  scopeBadgeMeta,
  validateCustomDateRange,
  type TokenUsageDailyPoint,
  type TokenUsageRange,
  type TokenUsageSummary,
} from "./tokenUsage";
import "./token-usage.css";

type AdminRankTab = "department" | "user" | "bot";

function DailyTrendChart({
  points,
  variant = "primary",
  height = 195,
}: {
  points: TokenUsageDailyPoint[];
  variant?: "primary" | "managed";
  height?: number;
}) {
  const chartHeight = height - 30;
  const bars = useMemo(
    () => computeDailyBarMetrics(points, 640, chartHeight, 24, 16, 16),
    [points, chartHeight],
  );

  if (bars.length === 0) {
    return <div className="tu-empty">当前时间范围暂无按天趋势数据</div>;
  }

  return (
    <div className="tu-chart-wrap">
      <svg
        className="tu-trend-svg"
        viewBox={`0 0 640 ${height}`}
        role="img"
        aria-label="按天 Token 消耗趋势柱状图"
      >
        <line
          className="tu-svg-axis"
          x1={16}
          y1={chartHeight}
          x2={624}
          y2={chartHeight}
        />
        {bars.map((bar) => (
          <g key={bar.date}>
            <title>
              {`${bar.date}：总计 ${formatTokensFull(bar.totalTokens)}（输入 ${formatTokensFull(bar.inputTokens)} / 输出 ${formatTokensFull(bar.outputTokens)}，${bar.callCount} 次调用）`}
            </title>
            <rect
              className={
                bar.totalTokens > 0
                  ? variant === "managed"
                    ? "tu-bar-rect tu-bar-rect--managed"
                    : "tu-bar-rect"
                  : "tu-bar-rect tu-bar-rect--zero"
              }
              x={bar.x}
              y={bar.y}
              width={bar.width}
              height={bar.height}
              rx={3}
            />
            {bar.totalTokens > 0 && bars.length <= 14 ? (
              <text
                className="tu-svg-val"
                x={bar.labelX}
                y={Math.max(12, bar.y - 6)}
                textAnchor="middle"
              >
                {formatTokensCompact(bar.totalTokens)}
              </text>
            ) : null}
            {bar.showDateLabel ? (
              <text
                className="tu-svg-date"
                x={bar.labelX}
                y={chartHeight + 18}
                textAnchor="middle"
              >
                {bar.shortDate}
              </text>
            ) : null}
          </g>
        ))}
      </svg>
    </div>
  );
}

function HorizontalBar({
  value,
  maxValue,
  tone = "blue",
}: {
  value: number;
  maxValue: number;
  tone?: "blue" | "teal";
}) {
  const w = computeHorizontalBarWidth(value, maxValue, 180);
  return (
    <svg className="tu-hbar-svg" viewBox="0 0 180 12" aria-hidden="true">
      <rect className="tu-hbar-track" x={0} y={2} width={180} height={8} rx={4} />
      {w > 0 ? (
        <rect
          className={tone === "teal" ? "tu-hbar-fill tu-hbar-fill--teal" : "tu-hbar-fill"}
          x={0}
          y={2}
          width={w}
          height={8}
          rx={4}
        />
      ) : null}
    </svg>
  );
}

export function TokenUsageView({ onBack }: { onBack: () => void }) {
  const [range, setRange] = useState<TokenUsageRange>("7d");
  const [customFrom, setCustomFrom] = useState("");
  const [customTo, setCustomTo] = useState("");
  const [validationError, setValidationError] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [summary, setSummary] = useState<TokenUsageSummary | null>(null);
  const [quotaStatus, setQuotaStatus] = useState<QuotaStatusResponse | null>(null);
  const [adminTab, setAdminTab] = useState<AdminRankTab>("department");

  const loadSummary = useCallback(
    async (nextRange: TokenUsageRange, fromVal = "", toVal = "") => {
      setLoading(true);
      setError("");
      try {
        const data = await api.tokenUsageSummary({
          range: nextRange,
          from: nextRange === "custom" ? fromVal : "",
          to: nextRange === "custom" ? toVal : "",
        });
        setSummary(data);
        if (!customFrom && data?.from) setCustomFrom(data.from);
        if (!customTo && data?.to) setCustomTo(data.to);
      } catch (err: any) {
        setError(err?.message || "加载用量统计失败");
      } finally {
        setLoading(false);
      }
    },
    [customFrom, customTo],
  );

  useEffect(() => {
    loadSummary("7d");
    void api.getQuotaStatus().then((st) => setQuotaStatus(st || null)).catch(() => undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  function handleSelectPreset(preset: "7d" | "30d") {
    setRange(preset);
    setValidationError("");
    loadSummary(preset);
  }

  function handleSelectCustom() {
    setRange("custom");
    setValidationError("");
  }

  function handleApplyCustom() {
    const err = validateCustomDateRange(customFrom, customTo);
    if (err) {
      setValidationError(err);
      return;
    }
    setValidationError("");
    loadSummary("custom", customFrom, customTo);
  }

  const scope = summary?.scope || "member";
  const badge = scopeBadgeMeta(scope);
  const overview = summary?.overview;

  const maxDeptTokens = Math.max(1, ...(summary?.byDepartment || []).map((d) => d.totalTokens));
  const maxUserTokens = Math.max(1, ...(summary?.byUser || []).map((u) => u.totalTokens));
  const maxBotTokens = Math.max(1, ...(summary?.byBot || []).map((b) => b.totalTokens));
  const maxPersonalBotTokens = Math.max(1, ...(summary?.personalByBot || []).map((b) => b.totalTokens));

  return (
    <div className="tu-page">
      <div className="tu-header">
        <div className="tu-header-left">
          <div className="tu-title-row">
            <h1 className="tu-title">用量统计</h1>
            <span className={`tu-scope-badge tu-scope-badge--${badge.tone}`}>
              {badge.label}
            </span>
          </div>
          <p className="tu-subtitle">{badge.description}</p>
        </div>
        <div className="tu-header-actions">
          <button type="button" className="tu-btn" onClick={() => loadSummary(range, customFrom, customTo)}>
            刷新
          </button>
          <button type="button" className="tu-btn" onClick={onBack}>
            返回 Bot 广场
          </button>
        </div>
      </div>

      <div className="tu-filter-bar">
        <div className="tu-range-group">
          <button
            type="button"
            className={`tu-range-btn${range === "7d" ? " tu-range-btn--active" : ""}`}
            onClick={() => handleSelectPreset("7d")}
          >
            近 7 天
          </button>
          <button
            type="button"
            className={`tu-range-btn${range === "30d" ? " tu-range-btn--active" : ""}`}
            onClick={() => handleSelectPreset("30d")}
          >
            近 30 天
          </button>
          <button
            type="button"
            className={`tu-range-btn${range === "custom" ? " tu-range-btn--active" : ""}`}
            onClick={handleSelectCustom}
          >
            自定义
          </button>
          {range === "custom" ? (
            <div className="tu-custom-dates">
              <input
                type="date"
                className="tu-date-input"
                aria-label="开始日期"
                value={customFrom}
                onChange={(e) => setCustomFrom(e.target.value)}
              />
              <span className="tu-date-sep">至</span>
              <input
                type="date"
                className="tu-date-input"
                aria-label="结束日期"
                value={customTo}
                onChange={(e) => setCustomTo(e.target.value)}
              />
              <button type="button" className="tu-btn tu-btn--primary" onClick={handleApplyCustom}>
                查询
              </button>
            </div>
          ) : null}
        </div>
        {summary ? (
          <span className="tu-meta-tag">
            统计区间：{summary.from} 至 {summary.to}（{summary.timezone}）
          </span>
        ) : null}
      </div>

      {quotaStatus?.myStatus?.matchedRules?.length ? (
        <section className="qa-usage-strip">
          <div className="qa-usage-strip-head">
            <span className="qa-usage-strip-title">本人配额进度</span>
            {quotaStatus.myStatus.message ? (
              <span className={`qa-badge qa-badge--${quotaStatus.myStatus.blocked ? "block" : "warn"}`}>
                {quotaStatus.myStatus.message}
              </span>
            ) : null}
          </div>
          <div className="qa-progress-list">
            {quotaStatus.myStatus.matchedRules.map((m) => (
              <div className="qa-progress-card" key={m.ruleId}>
                <div className="qa-progress-top">
                  <span className="qa-progress-title">
                    {quotaPeriodLabel(m.period)} · {quotaScopeLabel(m.scopeType)}
                  </span>
                  <span className={`qa-badge qa-badge--${m.action}`}>{quotaActionLabel(m.action)}</span>
                </div>
                <progress
                  className={`qa-progress qa-progress--${progressTone(m)}`}
                  max={100}
                  value={clampProgressPercent(m.usagePercent)}
                  aria-label={`${quotaScopeLabel(m.scopeType)}配额使用率`}
                />
                <div className="qa-progress-meta">
                  <span>
                    已用 {formatQuotaTokens(m.usedTokens)} / 上限 {formatQuotaTokens(m.limitTokens)} Token
                  </span>
                  <span>{formatQuotaPercent(m.usagePercent)}</span>
                </div>
              </div>
            ))}
          </div>
        </section>
      ) : null}

      {validationError ? (
        <div className="tu-banner tu-banner--error" role="alert">
          {validationError}
        </div>
      ) : null}

      {error ? (
        <div className="tu-banner tu-banner--error" role="alert">
          {error}
        </div>
      ) : null}

      {loading && !summary ? (
        <div className="tu-card">
          <div className="tu-empty">正在加载 Token 消耗统计…</div>
        </div>
      ) : summary && overview ? (
        <>
          <div className={scope === "admin" ? "tu-kpi-grid tu-kpi-grid--admin" : "tu-kpi-grid"}>
            <div className="tu-kpi-card">
              <span className="tu-kpi-label">{scope === "admin" ? "全公司总 Token" : "个人总 Token"}</span>
              <span className="tu-kpi-value">{formatTokensFull(overview.totalTokens)}</span>
              <span className="tu-kpi-sub">含输入与输出合计</span>
            </div>
            <div className="tu-kpi-card">
              <span className="tu-kpi-label">输入 Token</span>
              <span className="tu-kpi-value">{formatTokensFull(overview.inputTokens)}</span>
              <span className="tu-kpi-sub">Prompt / 上下文</span>
            </div>
            <div className="tu-kpi-card">
              <span className="tu-kpi-label">输出 Token</span>
              <span className="tu-kpi-value">{formatTokensFull(overview.outputTokens)}</span>
              <span className="tu-kpi-sub">模型生成回复</span>
            </div>
            <div className="tu-kpi-card">
              <span className="tu-kpi-label">模型调用次数</span>
              <span className="tu-kpi-value">{formatTokensFull(overview.callCount)}</span>
              <span className="tu-kpi-sub">span.model_request_end</span>
            </div>
            {scope === "admin" ? (
              <>
                <div className="tu-kpi-card">
                  <span className="tu-kpi-label">活跃员工数</span>
                  <span className="tu-kpi-value">{formatTokensFull(overview.activeUsers)}</span>
                  <span className="tu-kpi-sub">含跨渠道归属员工</span>
                </div>
                <div className="tu-kpi-card">
                  <span className="tu-kpi-label">活跃 Bot 数</span>
                  <span className="tu-kpi-value">{formatTokensFull(overview.activeBots)}</span>
                  <span className="tu-kpi-sub">区间内有消耗的 Bot</span>
                </div>
              </>
            ) : null}
          </div>

          {summary.byChannel.length > 0 ? (
            <div className="tu-channel-strip">
              {summary.byChannel.map((ch) => (
                <div key={ch.channel} className="tu-channel-pill">
                  <span className={`tu-channel-dot tu-channel-dot--${ch.channel}`} />
                  <span>{ch.label}</span>
                  <strong>{formatTokensFull(ch.totalTokens)}</strong>
                  <span>（{ch.callCount} 次）</span>
                </div>
              ))}
            </div>
          ) : null}

          <section className="tu-card">
            <div className="tu-card-head">
              <h2 className="tu-card-title">
                {scope === "admin" ? "全公司按天 Token 消耗趋势" : "个人按天 Token 消耗趋势"}
              </h2>
              <span className="tu-card-hint">按 Asia/Shanghai（UTC+8）自然日分桶</span>
            </div>
            <DailyTrendChart points={summary.dailyTrend} />
          </section>

          {scope === "bot_admin" ? (
            <section className="tu-card">
              <div className="tu-card-head">
                <h2 className="tu-card-title">我负责的 Bot 总体消耗</h2>
                <span className="tu-card-hint">仅含 Bot 总体消耗，不含其他员工个人明细</span>
              </div>
              {summary.managedBots.length === 0 ? (
                <div className="tu-empty">当前时间范围内您负责的 Bot 暂无 Token 消耗记录</div>
              ) : (
                <div className="tu-managed-grid">
                  {summary.managedBots.map((bot) => (
                    <div key={bot.agentId} className="tu-managed-card">
                      <div className="tu-managed-head">
                        <span className="tu-managed-name" title={bot.botName}>
                          {bot.botName}
                        </span>
                        <span className="tu-managed-total">
                          {formatTokensFull(bot.totalTokens)}
                        </span>
                      </div>
                      <div className="tu-managed-stats">
                        <span>输入 {formatTokensFull(bot.inputTokens)}</span>
                        <span>输出 {formatTokensFull(bot.outputTokens)}</span>
                        <span>调用 {formatTokensFull(bot.callCount)} 次</span>
                      </div>
                      <DailyTrendChart points={bot.dailyTrend} variant="managed" height={135} />
                    </div>
                  ))}
                </div>
              )}
            </section>
          ) : null}

          {scope !== "admin" ? (
            <section className="tu-card">
              <div className="tu-card-head">
                <h2 className="tu-card-title">我常用的 Bot 分布</h2>
                <span className="tu-card-hint">仅统计您本人产生的调用消耗</span>
              </div>
              {summary.personalByBot.length === 0 ? (
                <div className="tu-empty">当前时间范围内暂无个人 Bot 消耗记录</div>
              ) : (
                <div className="tu-table-wrap">
                  <table className="tu-table">
                    <thead>
                      <tr>
                        <th>Bot 名称</th>
                        <th>占比分布</th>
                        <th className="tu-col-num">输入 Token</th>
                        <th className="tu-col-num">输出 Token</th>
                        <th className="tu-col-num">总 Token</th>
                        <th className="tu-col-num">调用次数</th>
                      </tr>
                    </thead>
                    <tbody>
                      {summary.personalByBot.map((b) => (
                        <tr key={b.agentId || b.botName}>
                          <td title={b.botName}>{b.botName}</td>
                          <td>
                            <HorizontalBar value={b.totalTokens} maxValue={maxPersonalBotTokens} />
                          </td>
                          <td className="tu-col-num">{formatTokensFull(b.inputTokens)}</td>
                          <td className="tu-col-num">{formatTokensFull(b.outputTokens)}</td>
                          <td className="tu-col-num">{formatTokensFull(b.totalTokens)}</td>
                          <td className="tu-col-num">{formatTokensFull(b.callCount)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          ) : (
            <section className="tu-card">
              <div className="tu-card-head">
                <h2 className="tu-card-title">全公司消耗排行明细</h2>
                <div className="tu-tabs" role="tablist" aria-label="消耗排行维度">
                  <button
                    type="button"
                    role="tab"
                    aria-selected={adminTab === "department"}
                    className={`tu-tab${adminTab === "department" ? " tu-tab--active" : ""}`}
                    onClick={() => setAdminTab("department")}
                  >
                    按部门（{summary.byDepartment.length}）
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={adminTab === "user"}
                    className={`tu-tab${adminTab === "user" ? " tu-tab--active" : ""}`}
                    onClick={() => setAdminTab("user")}
                  >
                    按员工（{summary.byUser.length}）
                  </button>
                  <button
                    type="button"
                    role="tab"
                    aria-selected={adminTab === "bot"}
                    className={`tu-tab${adminTab === "bot" ? " tu-tab--active" : ""}`}
                    onClick={() => setAdminTab("bot")}
                  >
                    按 Bot（{summary.byBot.length}）
                  </button>
                </div>
              </div>

              {adminTab === "department" ? (
                summary.byDepartment.length === 0 ? (
                  <div className="tu-empty">当前时间范围暂无部门消耗数据</div>
                ) : (
                  <div className="tu-table-wrap">
                    <table className="tu-table">
                      <thead>
                        <tr>
                          <th>部门</th>
                          <th>占比分布</th>
                          <th className="tu-col-num">活跃人数</th>
                          <th className="tu-col-num">输入 Token</th>
                          <th className="tu-col-num">输出 Token</th>
                          <th className="tu-col-num">总 Token</th>
                          <th className="tu-col-num">调用次数</th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.byDepartment.map((d) => (
                          <tr key={d.department}>
                            <td title={d.department}>{d.department}</td>
                            <td>
                              <HorizontalBar value={d.totalTokens} maxValue={maxDeptTokens} />
                            </td>
                            <td className="tu-col-num">{formatTokensFull(d.userCount)}</td>
                            <td className="tu-col-num">{formatTokensFull(d.inputTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(d.outputTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(d.totalTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(d.callCount)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )
              ) : null}

              {adminTab === "user" ? (
                summary.byUser.length === 0 ? (
                  <div className="tu-empty">当前时间范围暂无员工消耗数据</div>
                ) : (
                  <div className="tu-table-wrap">
                    <table className="tu-table">
                      <thead>
                        <tr>
                          <th>员工</th>
                          <th>工号</th>
                          <th>部门</th>
                          <th>占比分布</th>
                          <th className="tu-col-num">总 Token</th>
                          <th className="tu-col-num">调用次数</th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.byUser.map((u) => (
                          <tr key={u.userId}>
                            <td title={u.displayName}>
                              {u.displayName}
                              {u.isUnboundDingTalk ? (
                                <span className="tu-unbound-tag">未绑定钉钉</span>
                              ) : null}
                            </td>
                            <td>{u.employeeNo || "—"}</td>
                            <td title={u.department}>{u.department}</td>
                            <td>
                              <HorizontalBar value={u.totalTokens} maxValue={maxUserTokens} />
                            </td>
                            <td className="tu-col-num">{formatTokensFull(u.totalTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(u.callCount)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )
              ) : null}

              {adminTab === "bot" ? (
                summary.byBot.length === 0 ? (
                  <div className="tu-empty">当前时间范围暂无 Bot 消耗数据</div>
                ) : (
                  <div className="tu-table-wrap">
                    <table className="tu-table">
                      <thead>
                        <tr>
                          <th>Bot 名称</th>
                          <th>占比分布</th>
                          <th className="tu-col-num">输入 Token</th>
                          <th className="tu-col-num">输出 Token</th>
                          <th className="tu-col-num">总 Token</th>
                          <th className="tu-col-num">调用次数</th>
                        </tr>
                      </thead>
                      <tbody>
                        {summary.byBot.map((b) => (
                          <tr key={b.agentId || b.botName}>
                            <td title={b.botName}>{b.botName}</td>
                            <td>
                              <HorizontalBar value={b.totalTokens} maxValue={maxBotTokens} tone="teal" />
                            </td>
                            <td className="tu-col-num">{formatTokensFull(b.inputTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(b.outputTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(b.totalTokens)}</td>
                            <td className="tu-col-num">{formatTokensFull(b.callCount)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                )
              ) : null}
            </section>
          )}
        </>
      ) : null}
    </div>
  );
}
