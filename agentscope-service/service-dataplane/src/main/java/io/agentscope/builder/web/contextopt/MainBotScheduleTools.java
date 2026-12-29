package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category E: Scheduled automation tools (10 tools).
 */
public final class MainBotScheduleTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotScheduleTools(MainBotToolClient client, String sessionId) {
        this.client = client;
        this.sessionId = sessionId == null ? "" : sessionId;
    }

    private String call(String toolName, Object... kv) {
        Map<String, Object> args = new LinkedHashMap<>();
        for (int i = 0; i + 1 < kv.length; i += 2) {
            if (kv[i + 1] != null) {
                args.put(String.valueOf(kv[i]), kv[i + 1]);
            }
        }
        return client.execute(sessionId, toolName, args);
    }

    @Tool(name = "list_schedules", description = "列出当前用户的定时任务列表（可按 Bot 过滤）。")
    public String listSchedules(
            @ToolParam(name = "bot", description = "可选，Bot 名称或 ID", required = false) String bot) {
        return call("list_schedules", "bot", bot);
    }

    @Tool(name = "create_schedule", description = "创建一个新的定时任务（默认 Asia/Shanghai 时区）。")
    public String createSchedule(
            @ToolParam(name = "name", description = "任务名称") String name,
            @ToolParam(name = "cron_expression", description = "Cron 表达式，如 0 9 * * 1-5 表示工作日 09:00")
                    String cronExpression,
            @ToolParam(name = "prompt", description = "每次定时触发时发给 Bot 的执行指令") String prompt,
            @ToolParam(
                            name = "bot",
                            description = "可选，执行任务的 Bot 名称或 ID，默认当前主 Bot",
                            required = false)
                    String bot,
            @ToolParam(name = "timezone", description = "可选，时区，默认 Asia/Shanghai", required = false)
                    String timezone,
            @ToolParam(name = "enabled", description = "可选，是否立即启用，默认 true", required = false)
                    Boolean enabled) {
        return call(
                "create_schedule",
                "name",
                name,
                "cron_expression",
                cronExpression,
                "prompt",
                prompt,
                "bot",
                bot,
                "timezone",
                timezone,
                "enabled",
                enabled);
    }

    @Tool(name = "update_schedule", description = "修改已有定时任务的名称、Cron、提示词或时区。")
    public String updateSchedule(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule,
            @ToolParam(name = "name", description = "新名称", required = false) String name,
            @ToolParam(name = "cron_expression", description = "新 Cron 表达式", required = false)
                    String cronExpression,
            @ToolParam(name = "prompt", description = "新执行指令", required = false) String prompt,
            @ToolParam(name = "timezone", description = "新时区", required = false) String timezone) {
        return call(
                "update_schedule",
                "schedule",
                schedule,
                "name",
                name,
                "cron_expression",
                cronExpression,
                "prompt",
                prompt,
                "timezone",
                timezone);
    }

    @Tool(name = "set_schedule_enabled", description = "启用或停用指定定时任务。")
    public String setScheduleEnabled(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_schedule_enabled", "schedule", schedule, "enabled", enabled);
    }

    @Tool(name = "trigger_schedule", description = "手动立即触发一次指定定时任务。")
    public String triggerSchedule(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule) {
        return call("trigger_schedule", "schedule", schedule);
    }

    @Tool(name = "list_schedule_runs", description = "查看指定定时任务的历史运行记录。")
    public String listScheduleRuns(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule) {
        return call("list_schedule_runs", "schedule", schedule);
    }

    @Tool(name = "delete_schedule", description = "删除指定定时任务（硬边界删除操作，需用户确认）。")
    public String deleteSchedule(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule) {
        return call("delete_schedule", "schedule", schedule);
    }

    @Tool(name = "set_schedule_delivery_targets", description = "为指定定时任务绑定钉钉推群目标（对外推送配置，需用户确认）。")
    public String setScheduleDeliveryTargets(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule,
            @ToolParam(name = "targets", description = "逗号分隔的推群目标名称或 ID；留空表示解绑全部", required = false)
                    String targets) {
        return call(
                "set_schedule_delivery_targets",
                "schedule",
                schedule,
                "targets",
                targets == null ? "" : targets);
    }

    @Tool(name = "deliver_schedule_briefing", description = "向已绑定的钉钉群手动推送一次定时任务简报（对外发消息硬边界，需用户确认）。")
    public String deliverScheduleBriefing(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule) {
        return call("deliver_schedule_briefing", "schedule", schedule);
    }

    @Tool(name = "list_schedule_delivery_logs", description = "查看指定定时任务的钉钉推群投递日志。")
    public String listScheduleDeliveryLogs(
            @ToolParam(name = "schedule", description = "定时任务名称或 ID") String schedule) {
        return call("list_schedule_delivery_logs", "schedule", schedule);
    }
}
