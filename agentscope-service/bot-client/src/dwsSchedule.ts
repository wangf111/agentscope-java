export type DwsScheduleMode = "always" | "off_hours" | "custom";

export interface DwsScheduleConfig {
  weekdays: number[]; // ISO 1=Mon ... 7=Sun
  startTime: string;  // "HH:mm"
  endTime: string;    // "HH:mm"
}

const WEEKDAY_LABELS: Record<number, string> = {
  1: "周一",
  2: "周二",
  3: "周三",
  4: "周四",
  5: "周五",
  6: "周六",
  7: "周日",
};

export function parseHHMM(raw: string): number | null {
  const parts = String(raw || "").trim().split(":");
  if (parts.length !== 2) return null;
  const h = Number(parts[0]);
  const m = Number(parts[1]);
  if (!Number.isInteger(h) || !Number.isInteger(m) || h < 0 || h > 23 || m < 0 || m > 59) {
    return null;
  }
  return h * 60 + m;
}

export function formatWeekdayList(weekdays: number[]): string {
  const sorted = Array.from(new Set((weekdays || []).filter((d) => d >= 1 && d <= 7))).sort((a, b) => a - b);
  if (sorted.length === 0 || sorted.length === 7) return "每天";
  if (sorted.length === 5 && sorted[0] === 1 && sorted[4] === 5) return "工作日（周一至周五）";
  if (sorted.length === 2 && sorted[0] === 6 && sorted[1] === 7) return "周末（周六至周日）";
  return sorted.map((d) => WEEKDAY_LABELS[d]).join("、");
}

export function describeDwsSchedule(mode: DwsScheduleMode | string, cfg?: Partial<DwsScheduleConfig> | null): string {
  if (mode === "always" || !mode) {
    return "全天候（北京时间）";
  }
  if (mode === "off_hours") {
    return "仅非工作时间（工作日 18:00–次日 09:00 及周末全天，北京时间）";
  }
  const start = String(cfg?.startTime || "18:00").trim();
  const end = String(cfg?.endTime || "09:00").trim();
  const sMin = parseHHMM(start);
  const eMin = parseHHMM(end);
  const days = formatWeekdayList(cfg?.weekdays || [1, 2, 3, 4, 5]);
  if (sMin !== null && eMin !== null && sMin > eMin) {
    return days + " " + start + "–次日 " + end + "（北京时间）";
  }
  if (sMin !== null && eMin !== null && sMin === eMin) {
    return days + " 全天（北京时间）";
  }
  return days + " " + start + "–" + end + "（北京时间）";
}

export function isWithinDwsSchedule(
  mode: DwsScheduleMode | string,
  cfg: Partial<DwsScheduleConfig> | null | undefined,
  date: Date = new Date(),
): boolean {
  if (mode === "always" || !mode) return true;
  // Convert to fixed UTC+8 (Asia/Shanghai)
  const bjMs = date.getTime() + 8 * 3600 * 1000;
  const bj = new Date(bjMs);
  const utcDay = bj.getUTCDay(); // 0=Sun..6=Sat
  const isoDay = utcDay === 0 ? 7 : utcDay;
  const minutes = bj.getUTCHours() * 60 + bj.getUTCMinutes();

  if (mode === "off_hours") {
    if (isoDay === 6 || isoDay === 7) return true;
    return minutes < 9 * 60 || minutes >= 18 * 60;
  }
  if (mode === "custom") {
    const startMin = parseHHMM(cfg?.startTime || "");
    const endMin = parseHHMM(cfg?.endTime || "");
    if (startMin === null || endMin === null) return true;
    const rawDays = (cfg?.weekdays || []).filter((d) => d >= 1 && d <= 7);
    const daySet = new Set<number>(rawDays.length > 0 ? rawDays : [1, 2, 3, 4, 5, 6, 7]);
    if (startMin === endMin) return daySet.has(isoDay);
    if (startMin < endMin) {
      return daySet.has(isoDay) && minutes >= startMin && minutes < endMin;
    }
    // Overnight span
    if (daySet.has(isoDay) && minutes >= startMin) return true;
    const prevDay = isoDay === 1 ? 7 : isoDay - 1;
    return daySet.has(prevDay) && minutes < endMin;
  }
  return true;
}

export function formatBeijingTime(iso: string | null | undefined): string {
  const raw = String(iso || "").trim();
  if (!raw) return "—";
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  const bj = new Date(d.getTime() + 8 * 3600 * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return (
    bj.getUTCFullYear() +
    "-" +
    pad(bj.getUTCMonth() + 1) +
    "-" +
    pad(bj.getUTCDate()) +
    " " +
    pad(bj.getUTCHours()) +
    ":" +
    pad(bj.getUTCMinutes()) +
    ":" +
    pad(bj.getUTCSeconds()) +
    "（北京时间）"
  );
}

export function triggerSourceLabel(src: string): string {
  if (src === "o2o_all") return "我的钉钉单聊";
  if (src === "at_me") return "群 @我";
  return "单聊 + 群 @我";
}

export function actionModeLabel(mode: string, replyPrefix?: string): string {
  if (mode === "direct_reply") {
    return replyPrefix
      ? "带「通过 AI 发送」角标直回（前缀：" + replyPrefix + "）"
      : "带「通过 AI 发送」角标直回";
  }
  if (mode === "summary_only") return "仅汇总提醒";
  return "生成草稿待本人确认";
}

export function buildDefaultDwsRouteName(
  triggerSource: string,
  botName: string,
  actionMode: string,
): string {
  const srcShort =
    triggerSource === "o2o_all"
      ? "单聊"
      : triggerSource === "at_me"
        ? "群@我"
        : "单聊+群@我";
  const botLabel = String(botName || "").trim() || "指定 Bot";
  const actShort =
    actionMode === "direct_reply"
      ? "自动直回"
      : actionMode === "summary_only"
        ? "汇总提醒"
        : "草稿确认";
  return srcShort + " · " + botLabel + " · " + actShort;
}
