import {
  buildCronFromVisual,
  describeVisualSchedule,
  INTERVAL_HOUR_OPTIONS,
  parseCronToVisual,
  WEEKDAY_OPTIONS,
  type ScheduleFrequency,
  type VisualScheduleConfig,
} from "./scheduleCron";

const FREQ_OPTIONS: { value: ScheduleFrequency; label: string }[] = [
  { value: "daily", label: "每天" },
  { value: "weekdays", label: "工作日（周一至周五）" },
  { value: "weekly", label: "每周" },
  { value: "monthly", label: "每月" },
  { value: "interval_hours", label: "每隔 N 小时" },
];

function pad2(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

export function VisualSchedulePicker({
  value,
  onChange,
}: {
  value: VisualScheduleConfig;
  onChange: (next: VisualScheduleConfig) => void;
}) {
  const effectiveCron = buildCronFromVisual(value);
  const summaryText = describeVisualSchedule(value);
  const timeValue = `${pad2(value.hour)}:${pad2(value.minute)}`;

  function update(patch: Partial<VisualScheduleConfig>) {
    const merged: VisualScheduleConfig = { ...value, ...patch };
    if (patch.frequency !== "custom" && patch.customCron === undefined) {
      merged.customCron = buildCronFromVisual(merged);
    }
    onChange(merged);
  }

  return (
    <div className="vsp-wrap">
      <div className="vsp-freq-row" role="group" aria-label="执行频率">
        {FREQ_OPTIONS.map((opt) => (
          <button
            key={opt.value}
            type="button"
            className={`vsp-pill${value.frequency === opt.value ? " active" : ""}`}
            onClick={() => update({ frequency: opt.value })}
          >
            {opt.label}
          </button>
        ))}
      </div>

      {value.frequency === "weekly" ? (
        <div className="vsp-freq-row" role="group" aria-label="选择星期">
          {WEEKDAY_OPTIONS.map((day) => {
            const active = value.weekdays.includes(day.value);
            return (
              <button
                key={day.value}
                type="button"
                className={`vsp-pill${active ? " active" : ""}`}
                onClick={() => {
                  const nextDays = active
                    ? value.weekdays.filter((d) => d !== day.value)
                    : [...value.weekdays, day.value].sort((a, b) => a - b);
                  update({ weekdays: nextDays.length ? nextDays : [day.value] });
                }}
              >
                {day.label}
              </button>
            );
          })}
        </div>
      ) : null}

      <div className="vsp-inline">
        {value.frequency === "monthly" ? (
          <>
            <span className="cc-hint">每月</span>
            <select
              aria-label="每月执行日期"
              className="vsp-time-input"
              value={value.monthDay}
              onChange={(e) => update({ monthDay: Number(e.target.value) || 1 })}
            >
              {Array.from({ length: 28 }, (_, i) => i + 1).map((day) => (
                <option key={day} value={day}>
                  {day} 号
                </option>
              ))}
            </select>
          </>
        ) : null}

        {value.frequency === "interval_hours" ? (
          <>
            <span className="cc-hint">间隔</span>
            <select
              aria-label="间隔小时数"
              className="vsp-time-input"
              value={value.intervalHours}
              onChange={(e) => update({ intervalHours: Number(e.target.value) || 4 })}
            >
              {INTERVAL_HOUR_OPTIONS.map((h) => (
                <option key={h} value={h}>
                  每隔 {h} 小时
                </option>
              ))}
            </select>
          </>
        ) : (
          <>
            <span className="cc-hint">执行时间</span>
            <input
              type="time"
              aria-label="执行时间"
              className="vsp-time-input"
              value={timeValue}
              onChange={(e) => {
                const [hStr, mStr] = String(e.target.value || "09:00").split(":");
                const h = Math.max(0, Math.min(23, Number(hStr) || 0));
                const m = Math.max(0, Math.min(59, Number(mStr) || 0));
                update({ hour: h, minute: m });
              }}
            />
          </>
        )}
      </div>

      <div className="vsp-summary" data-testid="schedule-human-preview">
        执行计划：{summaryText}
      </div>

      <details className="vsp-advanced">
        <summary>高级：自定义 Cron 与时区</summary>
        <div className="vsp-advanced-body">
          <div className="cc-field">
            <label>5 段 Cron 表达式</label>
            <input
              aria-label="自定义 Cron 表达式"
              className="cc-input"
              value={value.frequency === "custom" ? value.customCron : effectiveCron}
              onChange={(e) => {
                const parsed = parseCronToVisual(e.target.value, value.timezone);
                onChange(parsed);
              }}
              placeholder="0 9 * * 1-5"
            />
          </div>
          <div className="cc-field">
            <label>时区</label>
            <input
              aria-label="执行时区"
              className="cc-input"
              value={value.timezone}
              onChange={(e) => update({ timezone: e.target.value })}
              placeholder="Asia/Shanghai"
            />
          </div>
        </div>
      </details>
    </div>
  );
}
