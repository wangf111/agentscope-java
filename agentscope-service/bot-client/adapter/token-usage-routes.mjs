import { hasEnterpriseRole } from "./enterprise-rbac.mjs";

const MAX_CUSTOM_SPAN_DAYS = 366;
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

export function resolveTokenUsageScope(user) {
  if (hasEnterpriseRole(user, "admin")) return "admin";
  if (hasEnterpriseRole(user, "bot_admin")) return "bot_admin";
  return "member";
}

function shanghaiTodayStr(now = new Date()) {
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(now);
  const y = parts.find((p) => p.type === "year")?.value || "2026";
  const m = parts.find((p) => p.type === "month")?.value || "01";
  const d = parts.find((p) => p.type === "day")?.value || "01";
  return `${y}-${m}-${d}`;
}

function parseStrictUtcDate(ymd) {
  if (!DATE_RE.test(ymd)) return null;
  const [y, m, d] = ymd.split("-").map(Number);
  const dt = new Date(Date.UTC(y, m - 1, d));
  if (dt.getUTCFullYear() !== y || dt.getUTCMonth() !== m - 1 || dt.getUTCDate() !== d) {
    return null;
  }
  return dt;
}

function formatUtcDate(dt) {
  const y = String(dt.getUTCFullYear()).padStart(4, "0");
  const m = String(dt.getUTCMonth() + 1).padStart(2, "0");
  const d = String(dt.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

export function validateTokenUsageRange(rangeParam, fromParam, toParam, now = new Date()) {
  const range = String(rangeParam || "7d").trim() || "7d";
  const today = parseStrictUtcDate(shanghaiTodayStr(now));
  let fromDt;
  let toDt;

  if (range === "7d") {
    toDt = today;
    fromDt = new Date(today.getTime() - 6 * 86400000);
  } else if (range === "30d") {
    toDt = today;
    fromDt = new Date(today.getTime() - 29 * 86400000);
  } else if (range === "custom") {
    const fStr = String(fromParam || "").trim();
    const tStr = String(toParam || "").trim();
    if (!fStr || !tStr) {
      return { error: "自定义范围必须同时提供 from 和 to（格式 YYYY-MM-DD）" };
    }
    fromDt = parseStrictUtcDate(fStr);
    if (!fromDt) {
      return { error: "开始日期 from 格式非法，应为 YYYY-MM-DD" };
    }
    toDt = parseStrictUtcDate(tStr);
    if (!toDt) {
      return { error: "结束日期 to 格式非法，应为 YYYY-MM-DD" };
    }
    if (fromDt.getTime() > toDt.getTime()) {
      return { error: "开始日期不能晚于结束日期" };
    }
    const spanDays = Math.floor((toDt.getTime() - fromDt.getTime()) / 86400000) + 1;
    if (spanDays > MAX_CUSTOM_SPAN_DAYS) {
      return { error: `自定义查询时间跨度不能超过 ${MAX_CUSTOM_SPAN_DAYS} 天` };
    }
  } else {
    return { error: "不支持的 range 参数，仅支持 7d、30d 或 custom" };
  }

  const dates = [];
  for (let ms = fromDt.getTime(); ms <= toDt.getTime(); ms += 86400000) {
    dates.push(formatUtcDate(new Date(ms)));
  }
  return {
    range,
    from: formatUtcDate(fromDt),
    to: formatUtcDate(toDt),
    dates,
  };
}

export function buildEmptyTokenUsageSummary({ range, from, to, dates, scope }) {
  return {
    range,
    from,
    to,
    timezone: "Asia/Shanghai",
    scope,
    overview: {
      totalTokens: 0,
      inputTokens: 0,
      outputTokens: 0,
      cachedTokens: 0,
      reasoningTokens: 0,
      callCount: 0,
      activeUsers: 0,
      activeBots: 0,
    },
    dailyTrend: dates.map((date) => ({
      date,
      totalTokens: 0,
      inputTokens: 0,
      outputTokens: 0,
      callCount: 0,
    })),
    byChannel: [],
    byDepartment: [],
    byUser: [],
    byBot: [],
    personalByBot: [],
    managedBots: [],
  };
}

export async function handleTokenUsageRoute({
  res,
  url,
  pathname,
  method,
  user,
  plazaDb,
  json,
  fail,
}) {
  if (method !== "GET" || pathname !== "/bot-plaza/usage/summary") {
    return false;
  }
  if (!user || !user.id) {
    fail(res, 401, "未登录或登录态已过期");
    return true;
  }

  const effectiveScope = resolveTokenUsageScope(user);
  const requestedScope = String(url.searchParams.get("scope") || "").trim().toLowerCase();
  if (requestedScope) {
    if (requestedScope === "admin" && effectiveScope !== "admin") {
      fail(res, 403, "仅超级管理员可查看全公司 Token 消耗视角");
      return true;
    }
    if (requestedScope === "bot_admin" && effectiveScope === "member") {
      fail(res, 403, "仅 Bot 管理员或超级管理员可查看负责 Bot 消耗视角");
      return true;
    }
    // 未知 scope（如 scope=all）不得被静默降级为本人视角返回 200，统一按越权拒绝。
    if (!["member", "reviewer", "bot_admin", "admin"].includes(requestedScope)) {
      fail(res, 403, "不支持的 scope 参数或无权查看该 Token 消耗视角");
      return true;
    }
  }

  const filterUserId = String(url.searchParams.get("filterUserId") || "").trim();
  const filterAgentId = String(url.searchParams.get("filterAgentId") || "").trim();

  if (filterUserId && effectiveScope !== "admin" && filterUserId !== user.id) {
    fail(res, 403, "无权查看其他员工的 Token 消耗数据");
    return true;
  }

  const parsedRange = validateTokenUsageRange(
    url.searchParams.get("range"),
    url.searchParams.get("from"),
    url.searchParams.get("to"),
  );
  if (parsedRange.error) {
    fail(res, 400, parsedRange.error);
    return true;
  }

  // server.mjs 在 PG 模式（PLAZA_USE_PG=1 / BUILDER_INTERNAL_TOKEN）下传入 PlazaDbClient 实例，否则为 null。
  // PlazaDbClient 没有 enabled 属性，因此与其他路由一致，仅以实例是否存在判断是否转发 aistio。
  if (plazaDb && typeof plazaDb.getTokenUsageSummary === "function") {
    try {
      const data = await plazaDb.getTokenUsageSummary({
        range: parsedRange.range,
        from: parsedRange.from,
        to: parsedRange.to,
        actorUserId: user.id,
        scope: effectiveScope,
        filterUserId,
        filterAgentId,
      });
      json(res, 200, data);
    } catch (err) {
      // PlazaDbClient.request 在非 2xx 时抛出带 err.status 的 Error；兼容 statusCode。
      const upstream = Number(err?.status ?? err?.statusCode);
      const status = Number.isInteger(upstream) && upstream >= 400 && upstream <= 599 ? upstream : 500;
      fail(res, status, err?.message || "获取 Token 消耗统计失败");
    }
    return true;
  }

  json(
    res,
    200,
    buildEmptyTokenUsageSummary({
      range: parsedRange.range,
      from: parsedRange.from,
      to: parsedRange.to,
      dates: parsedRange.dates,
      scope: effectiveScope,
    }),
  );
  return true;
}
