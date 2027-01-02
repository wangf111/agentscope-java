package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.function.BiFunction;

/**
 * Incremental 1:1 delegation tools. Calls control-plane internal APIs and returns immediately
 * after a delegation is accepted.
 */
public final class BotDelegationTools {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final String sessionId;
    private final BiFunction<String, Object, String> caller;

    public BotDelegationTools(ControlPlaneClient controlPlaneClient, String sessionId) {
        this(
                sessionId,
                (pathAndMethod, body) -> {
                    int split = pathAndMethod.indexOf(' ');
                    String method = pathAndMethod.substring(0, split);
                    String path = pathAndMethod.substring(split + 1);
                    return controlPlaneClient.callDelegationApi(method, path, body);
                });
    }

    BotDelegationTools(String sessionId, BiFunction<String, Object, String> caller) {
        this.sessionId = sessionId == null ? "" : sessionId;
        this.caller = caller;
    }

    @Tool(name = "list_available_bots", description = "列出当前用户有权访问、可用于 1对1 后台协作的其他 Bot。不要列出或派活给自己。")
    public String listAvailableBots() {
        if (sessionId.isBlank()) {
            return "当前会话不可用，无法列出协作 Bot。";
        }
        return caller.apply("GET /api/internal/sessions/" + sessionId + "/available-bots", null);
    }

    @Tool(
            name = "delegate_to_bot",
            description =
                    "把需要其他 Bot 协同的任务异步派发出去，立即返回 delegationId，不要等待子 Bot 完成。"
                            + "可一次派给多个 Bot 并行执行。继续同一接力链时传入 chainId。"
                            + "派活后只向用户给一句简短确认并结束本轮。"
                            + "派活只传递任务文本，不会自动把你的文件交给对方；对方在自己隔离的会话工作区用相对路径读写，其交付文件会自动交接回你的工作区。")
    public String delegateToBot(
            @ToolParam(name = "target_bot_id", description = "单个目标 Bot ID", required = false)
                    String targetBotId,
            @ToolParam(
                            name = "task",
                            description = "交给目标 Bot 的任务说明。只传文本；需要对方处理的内容请写在说明里，不要指定共享目录或其他会话的路径",
                            required = false)
                    String task,
            @ToolParam(
                            name = "tasks_json",
                            description =
                                    "可选，多个并行子任务的 JSON 数组，元素含 targetBotId、task、role。task"
                                            + " 只传文本，不要指定共享目录或其他会话的路径",
                            required = false)
                    String tasksJson,
            @ToolParam(
                            name = "chain_id",
                            description = "可选，继续已有接力链时传入；传入原 chainId 后，前序交付文件会自动交接给下一环节",
                            required = false)
                    String chainId,
            @ToolParam(name = "title", description = "可选，本次派活标题", required = false) String title,
            @ToolParam(
                            name = "role",
                            description = "可选，子任务角色，如 executor/reviewer/fix",
                            required = false)
                    String role) {
        if (sessionId.isBlank()) {
            return "当前会话不可用，无法派活。";
        }
        Map<String, Object> body = new LinkedHashMap<>();
        if (title != null && !title.isBlank()) {
            body.put("title", title.trim());
        }
        if (chainId != null && !chainId.isBlank()) {
            body.put("chainId", chainId.trim());
        }
        List<Map<String, Object>> tasks = new ArrayList<>();
        if (tasksJson != null && !tasksJson.isBlank()) {
            try {
                JsonNode arr = MAPPER.readTree(tasksJson);
                if (!arr.isArray() || arr.isEmpty()) {
                    return "tasks_json 必须是非空 JSON 数组。";
                }
                for (JsonNode n : arr) {
                    String id = text(n, "targetBotId", "target_bot_id");
                    String t = text(n, "task", "taskText");
                    if (id.isBlank() || t.isBlank()) {
                        return "每个子任务都需要 targetBotId 和 task。";
                    }
                    Map<String, Object> item = new LinkedHashMap<>();
                    item.put("targetBotId", id);
                    item.put("task", t);
                    String r = text(n, "role");
                    if (!r.isBlank()) {
                        item.put("role", r);
                    }
                    tasks.add(item);
                }
            } catch (Exception ex) {
                return "tasks_json 不是合法 JSON。";
            }
        } else {
            if (targetBotId == null || targetBotId.isBlank() || task == null || task.isBlank()) {
                return "请提供 target_bot_id 和 task，或提供 tasks_json。";
            }
            Map<String, Object> item = new LinkedHashMap<>();
            item.put("targetBotId", targetBotId.trim());
            item.put("task", task.trim());
            if (role != null && !role.isBlank()) {
                item.put("role", role.trim());
            }
            tasks.add(item);
        }
        body.put("tasks", tasks);
        return caller.apply("POST /api/internal/sessions/" + sessionId + "/delegations", body);
    }

    @Tool(name = "check_delegations", description = "查询当前 1对1 会话的后台派活状态、轮次和子 Bot 结果摘要。")
    public String checkDelegations() {
        if (sessionId.isBlank()) {
            return "当前会话不可用，无法查询派活。";
        }
        return caller.apply("GET /api/internal/sessions/" + sessionId + "/delegations", null);
    }

    @Tool(name = "cancel_delegation", description = "取消当前 1对1 会话中一项进行中的后台派活。取消后不会再自动唤醒汇总。")
    public String cancelDelegation(
            @ToolParam(name = "delegation_id", description = "要取消的 delegationId")
                    String delegationId) {
        if (delegationId == null || delegationId.isBlank()) {
            return "delegation_id 不能为空。";
        }
        if (sessionId.isBlank()) {
            return "当前会话不可用，无法取消派活。";
        }
        return caller.apply(
                "POST /api/internal/sessions/"
                        + sessionId
                        + "/delegations/"
                        + delegationId.trim()
                        + "/cancel",
                Map.of());
    }

    private static String text(JsonNode n, String... keys) {
        for (String k : keys) {
            JsonNode v = n.get(k);
            if (v != null && !v.isNull() && !v.asText("").isBlank()) {
                return v.asText().trim();
            }
        }
        return "";
    }
}
