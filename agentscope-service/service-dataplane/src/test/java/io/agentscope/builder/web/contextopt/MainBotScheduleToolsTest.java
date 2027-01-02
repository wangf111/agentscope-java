package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.tool.Tool;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.junit.jupiter.api.Test;

class MainBotScheduleToolsTest {

    private static final class RecordingClient extends MainBotToolClient {
        record Call(String sessionId, String toolName, Map<String, Object> args) {}

        final List<Call> calls = new ArrayList<>();

        RecordingClient() {
            super(new BotManagementProperties(true, "http://127.0.0.1:18081"), "test-token", null);
        }

        @Override
        public String execute(String sessionId, String toolName, Map<String, Object> args) {
            calls.add(new Call(sessionId, toolName, args));
            return "ok:" + toolName;
        }
    }

    @Test
    void registersAllTenScheduleToolsWithExpectedNames() {
        Set<String> names = new HashSet<>();
        for (Method m : MainBotScheduleTools.class.getDeclaredMethods()) {
            Tool ann = m.getAnnotation(Tool.class);
            if (ann != null) {
                names.add(ann.name());
            }
        }
        assertEquals(
                Set.of(
                        "list_schedules",
                        "create_schedule",
                        "update_schedule",
                        "set_schedule_enabled",
                        "trigger_schedule",
                        "list_schedule_runs",
                        "delete_schedule",
                        "set_schedule_delivery_targets",
                        "deliver_schedule_briefing",
                        "list_schedule_delivery_logs"),
                names);
    }

    @Test
    void forwardsPromptAndAllParametersCleanlyToControlPlane() {
        RecordingClient client = new RecordingClient();
        MainBotScheduleTools tools = new MainBotScheduleTools(client, "sess-private-001");

        String created =
                tools.createSchedule(
                        "每日研发早报",
                        "0 9 * * 1-5",
                        "汇总今日重点、阻塞项和跟进人",
                        "bot-private-001",
                        "Asia/Shanghai",
                        true);
        assertEquals("ok:create_schedule", created);
        assertEquals(1, client.calls.size());
        RecordingClient.Call c1 = client.calls.get(0);
        assertEquals("sess-private-001", c1.sessionId());
        assertEquals("create_schedule", c1.toolName());
        assertEquals("每日研发早报", c1.args().get("name"));
        assertEquals("0 9 * * 1-5", c1.args().get("cron_expression"));
        assertEquals("汇总今日重点、阻塞项和跟进人", c1.args().get("prompt"));
        assertEquals("bot-private-001", c1.args().get("bot"));
        assertEquals("Asia/Shanghai", c1.args().get("timezone"));
        assertEquals(Boolean.TRUE, c1.args().get("enabled"));

        tools.updateSchedule("每日研发早报", "工作日早报", "30 9 * * 1-5", "新的执行指令", "Asia/Shanghai");
        RecordingClient.Call c2 = client.calls.get(1);
        assertEquals("update_schedule", c2.toolName());
        assertEquals("新的执行指令", c2.args().get("prompt"));

        tools.setScheduleEnabled("每日研发早报", false);
        assertEquals(Boolean.FALSE, client.calls.get(2).args().get("enabled"));

        tools.triggerSchedule("每日研发早报");
        assertEquals("trigger_schedule", client.calls.get(3).toolName());

        tools.listScheduleRuns("每日研发早报");
        assertEquals("list_schedule_runs", client.calls.get(4).toolName());

        tools.setScheduleDeliveryTargets("每日研发早报", null);
        assertNotNull(client.calls.get(5).args().get("targets"));
        assertEquals("", client.calls.get(5).args().get("targets"));

        tools.deliverScheduleBriefing("每日研发早报");
        assertEquals("deliver_schedule_briefing", client.calls.get(6).toolName());

        tools.listScheduleDeliveryLogs("每日研发早报");
        assertEquals("list_schedule_delivery_logs", client.calls.get(7).toolName());

        tools.deleteSchedule("每日研发早报");
        assertEquals("delete_schedule", client.calls.get(8).toolName());

        tools.listSchedules(null);
        assertEquals("list_schedules", client.calls.get(9).toolName());
        assertTrue(client.calls.get(9).args().isEmpty());
    }
}
