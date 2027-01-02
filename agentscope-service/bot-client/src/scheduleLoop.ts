export const MAX_SCHEDULE_RUN_OUTPUT_CHARS = 65536;

export interface ScheduleFormPayloadInput {
  name: string;
  fallbackName?: string;
  prompt: string;
  cron: string;
  timezone: string;
  agentId?: string;
  enabled: boolean;
  humanPlan?: string;
}

export function buildCreateSchedulePayload(input: ScheduleFormPayloadInput): Record<string, unknown> {
  const cron = input.cron.trim();
  const timezone = input.timezone.trim() || "Asia/Shanghai";
  const name = input.name.trim() || input.fallbackName || "例行任务";
  const prompt = input.prompt.trim();
  const fallbackDesc = input.humanPlan ? `定时任务：${input.humanPlan}` : `定时任务：${cron}`;
  const description = prompt || fallbackDesc;
  return {
    name,
    prompt: prompt || description,
    description,
    cron_expression: cron,
    timezone,
    agent_id: input.agentId || "",
    enabled: input.enabled,
  };
}

export function buildEditSchedulePayload(input: ScheduleFormPayloadInput): Record<string, unknown> {
  const cron = input.cron.trim();
  const timezone = input.timezone.trim() || "Asia/Shanghai";
  const name = input.name.trim() || input.fallbackName || "例行任务";
  const prompt = input.prompt.trim();
  const fallbackDesc = input.humanPlan ? `定时任务：${input.humanPlan}` : `定时任务：${cron}`;
  const description = prompt || fallbackDesc;
  return {
    name,
    prompt: prompt || description,
    description,
    cron_expression: cron,
    timezone,
    enabled: input.enabled,
  };
}

export function readSchedulePrompt(item: any): string {
  return String(
    item?.prompt ??
      item?.data?.prompt ??
      item?.description ??
      item?.data?.description ??
      "",
  ).trim();
}

export function formatScheduleRunTime(run: any): string {
  const raw =
    run?.created_at ||
    run?.createdAt ||
    run?.started_at ||
    run?.startedAt ||
    run?.completed_at ||
    run?.completedAt ||
    "";
  if (!raw) return "—";
  const date = raw instanceof Date ? raw : new Date(raw);
  if (Number.isNaN(date.getTime())) return String(raw);
  const parts = new Intl.DateTimeFormat("zh-CN", {
    timeZone: "Asia/Shanghai",
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  }).formatToParts(date);
  const pick = (type: string) => parts.find((p) => p.type === type)?.value || "00";
  return `${pick("year")}-${pick("month")}-${pick("day")} ${pick("hour")}:${pick("minute")}:${pick("second")} (UTC+8)`;
}

export function formatScheduleRunStatus(status?: string): string {
  switch (String(status || "").toLowerCase()) {
    case "completed":
      return "已完成";
    case "failed":
      return "执行失败";
    case "running":
      return "执行中";
    case "queued":
      return "排队中";
    case "cancelled":
      return "已取消";
    case "skipped":
      return "已跳过";
    default:
      return status || "未知状态";
  }
}

export function formatScheduleRunOutput(output: unknown): string {
  if (output == null) return "";
  const text = typeof output === "string" ? output : JSON.stringify(output, null, 2);
  if (text.length <= MAX_SCHEDULE_RUN_OUTPUT_CHARS) return text;
  return text.slice(0, MAX_SCHEDULE_RUN_OUTPUT_CHARS) + "\n…（输出超过 64 KiB 上限，已截断）";
}
