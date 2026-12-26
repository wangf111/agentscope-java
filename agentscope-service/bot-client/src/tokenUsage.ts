export type TokenUsageScope = "admin" | "bot_admin" | "member";
export type TokenUsageRange = "7d" | "30d" | "custom";

export interface TokenUsageOverview {
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  cachedTokens: number;
  reasoningTokens: number;
  callCount: number;
  activeUsers: number;
  activeBots: number;
}

export interface TokenUsageDailyPoint {
  date: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
}

export interface TokenUsageChannelItem {
  channel: string;
  label: string;
  totalTokens: number;
  callCount: number;
}

export interface TokenUsageDepartmentItem {
  department: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
  userCount: number;
}

export interface TokenUsageUserItem {
  userId: string;
  displayName: string;
  employeeNo: string;
  department: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
  isUnboundDingTalk: boolean;
}

export interface TokenUsageBotItem {
  agentId: string;
  botName: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
}

export interface TokenUsageManagedBotItem {
  agentId: string;
  botName: string;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
  dailyTrend: TokenUsageDailyPoint[];
}

export interface TokenUsageSummary {
  range: TokenUsageRange;
  from: string;
  to: string;
  timezone: string;
  scope: TokenUsageScope;
  overview: TokenUsageOverview;
  dailyTrend: TokenUsageDailyPoint[];
  byChannel: TokenUsageChannelItem[];
  byDepartment: TokenUsageDepartmentItem[];
  byUser: TokenUsageUserItem[];
  byBot: TokenUsageBotItem[];
  personalByBot: TokenUsageBotItem[];
  managedBots: TokenUsageManagedBotItem[];
}

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const MAX_CUSTOM_SPAN_DAYS = 366;

export function formatTokensFull(value: number): string {
  const safe = Number.isFinite(value) ? Math.max(0, Math.round(value)) : 0;
  return safe.toLocaleString("en-US");
}

export function formatTokensCompact(value: number): string {
  const safe = Number.isFinite(value) ? Math.max(0, Math.round(value)) : 0;
  if (safe >= 1_000_000) {
    return `${(safe / 1_000_000).toFixed(safe >= 10_000_000 ? 1 : 2)}M`;
  }
  if (safe >= 1_000) {
    return `${(safe / 1_000).toFixed(safe >= 100_000 ? 0 : 1)}k`;
  }
  return String(safe);
}

export function scopeBadgeMeta(scope: TokenUsageScope): {
  label: string;
  tone: "admin" | "bot_admin" | "member";
  description: string;
} {
  if (scope === "admin") {
    return {
      label: "全公司视角（超级管理员）",
      tone: "admin",
      description: "汇总全公司跨渠道 Token 消耗，支持按部门、按员工与按 Bot 维度排查排行与趋势。",
    };
  }
  if (scope === "bot_admin") {
    return {
      label: "个人与所负责 Bot 视角（Bot 管理员）",
      tone: "bot_admin",
      description: "展示您个人的消耗趋势，以及您负责 Bot 的总体消耗（严禁包含其他员工个人明细）。",
    };
  }
  return {
    label: "个人用量视角",
    tone: "member",
    description: "仅展示您本人的 Token 消耗趋势与所用 Bot 分布。",
  };
}

function parseStrictUtcDate(ymd: string): Date | null {
  if (!DATE_RE.test(ymd)) return null;
  const [y, m, d] = ymd.split("-").map(Number);
  const dt = new Date(Date.UTC(y, m - 1, d));
  if (dt.getUTCFullYear() !== y || dt.getUTCMonth() !== m - 1 || dt.getUTCDate() !== d) {
    return null;
  }
  return dt;
}

export function validateCustomDateRange(from: string, to: string): string | null {
  const f = (from || "").trim();
  const t = (to || "").trim();
  if (!f || !t) {
    return "请选择开始日期和结束日期";
  }
  const fDt = parseStrictUtcDate(f);
  if (!fDt) {
    return "开始日期格式无效，应为 YYYY-MM-DD";
  }
  const tDt = parseStrictUtcDate(t);
  if (!tDt) {
    return "结束日期格式无效，应为 YYYY-MM-DD";
  }
  if (fDt.getTime() > tDt.getTime()) {
    return "开始日期不能晚于结束日期";
  }
  const spanDays = Math.floor((tDt.getTime() - fDt.getTime()) / 86_400_000) + 1;
  if (spanDays > MAX_CUSTOM_SPAN_DAYS) {
    return `自定义查询跨度不能超过 ${MAX_CUSTOM_SPAN_DAYS} 天`;
  }
  return null;
}

export interface DailyBarMetric {
  date: string;
  shortDate: string;
  x: number;
  y: number;
  width: number;
  height: number;
  labelX: number;
  showDateLabel: boolean;
  totalTokens: number;
  inputTokens: number;
  outputTokens: number;
  callCount: number;
}

export function computeDailyBarMetrics(
  points: TokenUsageDailyPoint[],
  chartWidth = 640,
  chartHeight = 160,
  topPad = 24,
  leftPad = 16,
  rightPad = 16,
): DailyBarMetric[] {
  if (!points || points.length === 0) return [];
  const maxVal = Math.max(1, ...points.map((p) => p.totalTokens || 0));
  const usableW = Math.max(60, chartWidth - leftPad - rightPad);
  const usableH = Math.max(40, chartHeight - topPad);
  const n = points.length;
  const slotW = usableW / n;
  const barW = Math.max(4, Math.min(36, slotW * 0.62));
  const labelStep = n <= 8 ? 1 : n <= 16 ? 2 : Math.ceil(n / 7);

  return points.map((p, idx) => {
    const val = Math.max(0, p.totalTokens || 0);
    const rawH = val > 0 ? Math.max(4, Math.round((val / maxVal) * usableH)) : 2;
    const x = Math.round((leftPad + idx * slotW + (slotW - barW) / 2) * 10) / 10;
    const y = Math.round((topPad + (usableH - rawH)) * 10) / 10;
    const shortDate = p.date.length >= 10 ? p.date.slice(5) : p.date;
    return {
      date: p.date,
      shortDate,
      x,
      y,
      width: Math.round(barW * 10) / 10,
      height: rawH,
      labelX: Math.round((x + barW / 2) * 10) / 10,
      showDateLabel: idx === 0 || idx === n - 1 || idx % labelStep === 0,
      totalTokens: val,
      inputTokens: p.inputTokens || 0,
      outputTokens: p.outputTokens || 0,
      callCount: p.callCount || 0,
    };
  });
}

export function computeHorizontalBarWidth(value: number, maxValue: number, trackWidth = 180): number {
  if (!Number.isFinite(value) || value <= 0 || !Number.isFinite(maxValue) || maxValue <= 0) {
    return 0;
  }
  const ratio = Math.min(1, value / maxValue);
  return Math.max(4, Math.round(ratio * trackWidth));
}
