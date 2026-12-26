export type QuotaScopeType = "global" | "department" | "user" | "agent";
export type QuotaPeriod = "daily" | "monthly";
export type QuotaAction = "warn" | "block";
export type QuotaAuditRole = "admin" | "bot_admin" | "member";

export type TokenQuotaRule = {
  id: string;
  scopeType: QuotaScopeType;
  scopeId: string;
  period: QuotaPeriod;
  limitTokens: number;
  warnPercent: number;
  action: QuotaAction;
  enabled: boolean;
  note?: string;
  createdBy?: string;
  updatedBy?: string;
  createdAt?: string;
  updatedAt?: string;
};

export type QuotaRuleMatch = {
  ruleId: string;
  scopeType: QuotaScopeType;
  scopeId: string;
  period: QuotaPeriod;
  periodKey: string;
  limitTokens: number;
  usedTokens: number;
  usagePercent: number;
  warnPercent: number;
  action: QuotaAction;
  warnReached: boolean;
  exceeded: boolean;
  note?: string;
};

export type QuotaEvaluationResult = {
  allowed: boolean;
  blocked: boolean;
  warning: boolean;
  message?: string;
  blockingRule?: QuotaRuleMatch | null;
  matchedRules: QuotaRuleMatch[];
};

export type QuotaStatusResponse = {
  actorUserId: string;
  myStatus: QuotaEvaluationResult;
  allRules?: QuotaRuleMatch[];
  managedBotRules?: QuotaRuleMatch[];
};

export type AdminAuditLogItem = {
  id: string;
  createdAt: string;
  actorUserId: string;
  actorEmployeeNo: string;
  actorName: string;
  actorRoles: string;
  action: string;
  targetType: string;
  targetId: string;
  summary: Record<string, unknown> | null;
  status: string;
  source: string;
  ipOrChannel: string;
};

export type AuditLogsResponse = {
  total: number;
  limit: number;
  offset: number;
  items: AdminAuditLogItem[];
};

export type AuditLogQuery = {
  limit?: number;
  offset?: number;
  from?: string;
  to?: string;
  actor?: string;
  action?: string;
  targetType?: string;
  targetId?: string;
  status?: string;
};

export const AUDIT_ACTION_LABELS: Record<string, string> = {
  "enterprise.roles.update": "角色变更",
  "model.platform.create": "新增平台模型",
  "model.platform.update": "修改平台模型",
  "model.platform.delete": "删除平台模型",
  "model.personal.create": "新增个人模型",
  "model.personal.update": "修改个人模型",
  "model.personal.delete": "删除个人模型",
  "model.bot.update": "Bot 模型配置",
  "quota.rule.create": "新增配额规则",
  "quota.rule.update": "修改配额规则",
  "quota.rule.delete": "删除配额规则",
  "quota.rule.list": "查看配额规则",
  "quota.blocked": "超额拦截",
  "quota.warned": "配额预警",
  "audit.logs.read": "查看审计日志",
  "connector.template.create": "新增连接器模板",
  "connector.template.update": "修改连接器模板",
  "connector.template.delete": "删除连接器模板",
  "connector.submission.approve": "审批通过连接器",
  "connector.submission.reject": "驳回连接器",
  "connector.binding.create": "挂载连接器",
  "connector.binding.update": "修改连接器挂载",
  "connector.binding.delete": "移除连接器挂载",
  "channel.dingtalk.create": "新增钉钉通道",
  "channel.dingtalk.update": "修改钉钉通道",
  "channel.dingtalk.delete": "删除钉钉通道",
  "channel.create": "新增消息通道",
  "channel.update": "修改消息通道",
  "channel.delete": "删除消息通道",
};

export const AUDIT_ACTION_FILTER_OPTIONS: { value: string; label: string }[] = [
  { value: "", label: "全部动作" },
  { value: "enterprise.roles.update", label: "角色变更" },
  { value: "model.platform.create", label: "新增平台模型" },
  { value: "model.platform.update", label: "修改平台模型" },
  { value: "model.platform.delete", label: "删除平台模型" },
  { value: "model.personal.create", label: "新增个人模型" },
  { value: "model.bot.update", label: "Bot 模型配置" },
  { value: "quota.rule.create", label: "新增配额规则" },
  { value: "quota.rule.update", label: "修改配额规则" },
  { value: "quota.rule.delete", label: "删除配额规则" },
  { value: "quota.blocked", label: "超额拦截" },
  { value: "quota.warned", label: "配额预警" },
  { value: "connector.template.create", label: "新增连接器模板" },
  { value: "connector.submission.approve", label: "审批通过连接器" },
  { value: "channel.dingtalk.update", label: "修改钉钉通道" },
];

export function resolveQuotaAuditRole(user: any): QuotaAuditRole {
  if (!user || typeof user !== "object") return "member";
  if (user.is_platform_admin === true) return "admin";
  const roles = Array.isArray(user.enterprise_roles)
    ? user.enterprise_roles.map((r: unknown) => String(r || "").toLowerCase())
    : [];
  if (roles.includes("admin")) return "admin";
  if (roles.includes("bot_admin")) return "bot_admin";
  return "member";
}

export function auditActionLabel(action: string): string {
  const key = String(action || "").trim();
  if (!key) return "-";
  if (AUDIT_ACTION_LABELS[key]) return AUDIT_ACTION_LABELS[key];
  if (key.startsWith("model.platform.")) return "平台模型变更";
  if (key.startsWith("model.personal.")) return "个人模型变更";
  if (key.startsWith("model.bot.")) return "Bot 模型配置";
  if (key.startsWith("quota.rule.")) return "配额规则变更";
  if (key.startsWith("quota.")) return "配额事件";
  if (key.startsWith("connector.")) return "连接器变更";
  if (key.startsWith("channel.")) return "钉钉通道变更";
  return key;
}

export function quotaScopeLabel(scopeType: string): string {
  switch (scopeType) {
    case "global":
      return "全局";
    case "department":
      return "部门";
    case "user":
      return "员工";
    case "agent":
      return "Bot";
    default:
      return scopeType || "-";
  }
}

export function quotaPeriodLabel(period: string): string {
  if (period === "daily") return "日度";
  if (period === "monthly") return "月度";
  return period || "-";
}

export function quotaActionLabel(action: string): string {
  if (action === "block") return "超额拦截";
  if (action === "warn") return "预警放行";
  return action || "-";
}

export function auditStatusMeta(status: string): { label: string; tone: "success" | "blocked" | "denied" | "failed" } {
  switch (String(status || "").toLowerCase()) {
    case "success":
      return { label: "成功", tone: "success" };
    case "blocked":
      return { label: "已拦截", tone: "blocked" };
    case "denied":
      return { label: "越权拒绝", tone: "denied" };
    default:
      return { label: "失败", tone: "failed" };
  }
}

export function clampProgressPercent(raw: number): number {
  const num = Number(raw);
  if (!Number.isFinite(num) || num <= 0) return 0;
  if (num >= 100) return 100;
  return Math.round(num * 10) / 10;
}

export function progressTone(match: Pick<QuotaRuleMatch, "exceeded" | "warnReached">): "danger" | "warn" | "ok" {
  if (match.exceeded) return "danger";
  if (match.warnReached) return "warn";
  return "ok";
}

export function formatQuotaTokens(value: number): string {
  const n = Number(value || 0);
  if (!Number.isFinite(n)) return "0";
  return Math.round(n).toLocaleString("zh-CN");
}

export function formatQuotaPercent(value: number): string {
  const n = Number(value || 0);
  if (!Number.isFinite(n) || n <= 0) return "0.0%";
  return `${n.toFixed(1)}%`;
}

export function formatAuditTimestamp(iso: string): string {
  const s = String(iso || "").trim();
  if (!s) return "-";
  const d = new Date(s);
  if (Number.isNaN(d.getTime())) return s;
  try {
    return new Intl.DateTimeFormat("zh-CN", {
      timeZone: "Asia/Shanghai",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    }).format(d);
  } catch {
    return d.toISOString();
  }
}

export function formatAuditSummary(summary: unknown): string {
  if (!summary || typeof summary !== "object") return "-";
  const entries = Object.entries(summary as Record<string, unknown>);
  if (entries.length === 0) return "-";
  const parts: string[] = [];
  for (const [k, v] of entries.slice(0, 6)) {
    if (v === null || v === undefined || v === "") continue;
    if (typeof v === "object") {
      try {
        const s = JSON.stringify(v);
        parts.push(`${k}=${s.length > 64 ? `${s.slice(0, 61)}...` : s}`);
      } catch {
        parts.push(`${k}=[object]`);
      }
    } else {
      parts.push(`${k}=${String(v)}`);
    }
  }
  return parts.length ? parts.join(" · ") : "-";
}
