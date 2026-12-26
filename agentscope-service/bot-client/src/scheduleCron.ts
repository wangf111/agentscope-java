export type ScheduleFrequency =
  | "daily"
  | "weekdays"
  | "weekly"
  | "monthly"
  | "interval_hours"
  | "custom";

export interface VisualScheduleConfig {
  frequency: ScheduleFrequency;
  hour: number;
  minute: number;
  weekdays: number[]; // 1=周一 .. 7=周日
  monthDay: number; // 1..28
  intervalHours: number; // 1 | 2 | 3 | 4 | 6 | 8 | 12
  timezone: string;
  customCron: string;
}

export const INTERVAL_HOUR_OPTIONS = [1, 2, 3, 4, 6, 8, 12] as const;

export const WEEKDAY_OPTIONS: { value: number; short: string; label: string }[] = [
  { value: 1, short: "一", label: "周一" },
  { value: 2, short: "二", label: "周二" },
  { value: 3, short: "三", label: "周三" },
  { value: 4, short: "四", label: "周四" },
  { value: 5, short: "五", label: "周五" },
  { value: 6, short: "六", label: "周六" },
  { value: 7, short: "日", label: "周日" },
];

export function defaultVisualSchedule(): VisualScheduleConfig {
  return {
    frequency: "weekdays",
    hour: 9,
    minute: 0,
    weekdays: [1, 3, 5],
    monthDay: 1,
    intervalHours: 4,
    timezone: "Asia/Shanghai",
    customCron: "0 9 * * 1-5",
  };
}

function pad2(n: number): string {
  const clamped = Math.max(0, Math.floor(Number.isFinite(n) ? n : 0));
  return clamped < 10 ? `0${clamped}` : String(clamped);
}

export function formatTimezoneLabel(tz = "Asia/Shanghai"): string {
  const clean = String(tz || "Asia/Shanghai").trim();
  if (!clean || clean === "Asia/Shanghai" || clean === "Asia/Chongqing" || clean === "PRC") {
    return "北京时间";
  }
  if (clean === "UTC" || clean === "Etc/UTC") return "UTC";
  return clean;
}

export function buildCronFromVisual(cfg: VisualScheduleConfig): string {
  const minute = Math.max(0, Math.min(59, Math.round(cfg.minute || 0)));
  const hour = Math.max(0, Math.min(23, Math.round(cfg.hour || 0)));

  switch (cfg.frequency) {
    case "daily":
      return `${minute} ${hour} * * *`;
    case "weekdays":
      return `${minute} ${hour} * * 1-5`;
    case "weekly": {
      const normalized = Array.from(
        new Set(
          (cfg.weekdays || [])
            .map((d) => Number(d))
            .filter((d) => Number.isInteger(d) && d >= 1 && d <= 7),
        ),
      ).sort((a, b) => a - b);
      const days = normalized.length ? normalized : [1];
      const cronDays = days.map((d) => (d === 7 ? 0 : d)).join(",");
      return `${minute} ${hour} * * ${cronDays}`;
    }
    case "monthly": {
      const day = Math.max(1, Math.min(28, Math.round(cfg.monthDay || 1)));
      return `${minute} ${hour} ${day} * *`;
    }
    case "interval_hours": {
      const step = INTERVAL_HOUR_OPTIONS.includes(cfg.intervalHours as any)
        ? cfg.intervalHours
        : 4;
      return `${minute} */${step} * * *`;
    }
    case "custom":
    default:
      return String(cfg.customCron || "").trim();
  }
}

export function parseCronToVisual(
  cron: string,
  timezone = "Asia/Shanghai",
): VisualScheduleConfig {
  const base = defaultVisualSchedule();
  const tz = String(timezone || "Asia/Shanghai").trim() || "Asia/Shanghai";
  const trimmed = String(cron || "").trim();
  const parts = trimmed.split(/\s+/);
  if (parts.length !== 5) {
    return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
  }
  const [minPart, hourPart, domPart, monthPart, dowPart] = parts;
  const isInt = (s: string) => /^\d+$/.test(s);
  if (!isInt(minPart) || monthPart !== "*") {
    return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
  }
  const minute = Number(minPart);
  if (minute < 0 || minute > 59) {
    return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
  }

  // Every N hours: "<m> */N * * *"
  const intervalMatch = hourPart.match(/^\*\/(\d+)$/);
  if (intervalMatch && domPart === "*" && dowPart === "*") {
    const step = Number(intervalMatch[1]);
    if (INTERVAL_HOUR_OPTIONS.includes(step as any)) {
      return {
        ...base,
        frequency: "interval_hours",
        minute,
        intervalHours: step,
        timezone: tz,
        customCron: trimmed,
      };
    }
  }

  if (!isInt(hourPart)) {
    return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
  }
  const hour = Number(hourPart);
  if (hour < 0 || hour > 23) {
    return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
  }

  // Daily: "<m> <h> * * *"
  if (domPart === "*" && dowPart === "*") {
    return { ...base, frequency: "daily", hour, minute, timezone: tz, customCron: trimmed };
  }

  // Weekdays: "<m> <h> * * 1-5"
  if (domPart === "*" && (dowPart === "1-5" || dowPart === "1,2,3,4,5")) {
    return { ...base, frequency: "weekdays", hour, minute, timezone: tz, customCron: trimmed };
  }

  // Monthly: "<m> <h> <1..28> * *"
  if (isInt(domPart) && dowPart === "*") {
    const day = Number(domPart);
    if (day >= 1 && day <= 28) {
      return {
        ...base,
        frequency: "monthly",
        hour,
        minute,
        monthDay: day,
        timezone: tz,
        customCron: trimmed,
      };
    }
  }

  // Weekly: "<m> <h> * * <d1,d2,...>"
  if (domPart === "*" && /^[0-7](,[0-7])*$/.test(dowPart)) {
    const days = Array.from(
      new Set(
        dowPart
          .split(",")
          .map((d) => Number(d))
          .map((d) => (d === 0 ? 7 : d))
          .filter((d) => d >= 1 && d <= 7),
      ),
    ).sort((a, b) => a - b);
    if (days.length > 0) {
      return {
        ...base,
        frequency: "weekly",
        hour,
        minute,
        weekdays: days,
        timezone: tz,
        customCron: trimmed,
      };
    }
  }

  return { ...base, frequency: "custom", timezone: tz, customCron: trimmed };
}

export function describeVisualSchedule(cfg: VisualScheduleConfig): string {
  const tzLabel = formatTimezoneLabel(cfg.timezone);
  const timeText = `${pad2(cfg.hour)}:${pad2(cfg.minute)}`;

  switch (cfg.frequency) {
    case "daily":
      return `每天 ${timeText}（${tzLabel}）`;
    case "weekdays":
      return `每个工作日 ${timeText}（${tzLabel}）`;
    case "weekly": {
      const days = Array.from(new Set(cfg.weekdays || []))
        .filter((d) => d >= 1 && d <= 7)
        .sort((a, b) => a - b);
      const labels = (days.length ? days : [1]).map(
        (d) => WEEKDAY_OPTIONS.find((opt) => opt.value === d)?.label || `周${d}`,
      );
      return `每${labels.join("、")} ${timeText}（${tzLabel}）`;
    }
    case "monthly": {
      const day = Math.max(1, Math.min(28, Math.round(cfg.monthDay || 1)));
      return `每月 ${day} 号 ${timeText}（${tzLabel}）`;
    }
    case "interval_hours": {
      const step = INTERVAL_HOUR_OPTIONS.includes(cfg.intervalHours as any)
        ? cfg.intervalHours
        : 4;
      const minNote = cfg.minute > 0 ? `（第 ${cfg.minute} 分）` : "";
      return `每隔 ${step} 小时执行一次${minNote}（${tzLabel}）`;
    }
    case "custom":
    default:
      return `自定义计划（${cfg.customCron || "未设置"} · ${tzLabel}）`;
  }
}

export function describeScheduleHuman(
  cron: string,
  timezone = "Asia/Shanghai",
): string {
  const parsed = parseCronToVisual(cron, timezone);
  return describeVisualSchedule(parsed);
}

export function formatBeijingDateTime(input?: string | number | Date | null): string {
  if (input === undefined || input === null || input === "") return "—";
  const d = input instanceof Date ? input : new Date(input);
  if (Number.isNaN(d.getTime())) return String(input);
  const parts = new Intl.DateTimeFormat("zh-CN", {
    timeZone: "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).formatToParts(d);
  const get = (t: string) => parts.find((p) => p.type === t)?.value || "00";
  return get("year") + "-" + get("month") + "-" + get("day") + " " + get("hour") + ":" + get("minute") + ":" + get("second") + "（北京时间）";
}
