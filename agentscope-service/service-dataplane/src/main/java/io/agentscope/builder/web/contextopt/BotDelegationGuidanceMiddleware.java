package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.middleware.MiddlewareBase;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Supplier;
import reactor.core.publisher.Mono;

/**
 * Generic system-prompt guidance for Bot-to-Bot A2A delegation. Injects visible collaborating Bots
 * and their duties into every Bot without coordinator keyword heuristics.
 */
public class BotDelegationGuidanceMiddleware implements MiddlewareBase {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final String SECTION_HEADER = "## 1对1 后台协作";

    public static final String GUIDANCE =
            """
            ## 1对1 后台协作（A2A 跨 Bot 派活）
            你可以调用 delegate_to_bot 把任务交给其他有明确分工的协作 Bot 执行。注意：delegate_to_bot 是跨 Bot 协作派活，与你自己的内部子代理（subagent）完全不是一回事，不要混淆。
            分工与派活原则：
            - 当用户交办的执行类任务明确属于下方某个协作 Bot 的职责范围时，必须调用 delegate_to_bot 派发给职责匹配的协作 Bot 执行，不要越界代替协作 Bot 自己完成其职责内的执行工作。
            - 当用户提出普通问答（知识问答、翻译、总结、闲聊）或完全属于你自己职责范围内的轻量请求时，直接自己回答或处理，不要调用 delegate_to_bot。
            - 当用户交办的任务可拆分为多个互相独立的子任务并由不同协作 Bot 同时推进时，优先在一次 delegate_to_bot 调用中通过 tasks_json 批量并行派发（同一轮并行执行、全部完成后统一汇总一次，各子 Bot 的交付文件会自动按 s1/、s2/ 子目录隔离交接，避免同名覆盖）。
            - 派活后只向用户给一句简短确认并立即结束本轮，不要等待子 Bot。
            - 当你收到以 [DELEGATION_WAKE] 开头的内部唤醒时，根据各协作 Bot 的职责说明以及当前子 Bot 返回的摘要和交接文件决定：是否需要继续调用 delegate_to_bot 并传入原 chainId 派给下一环节职责匹配的协作 Bot，或者直接汇总给用户一条简洁可用的最终结论。不要向用户复述内部唤醒标记。
            - 可用 list_available_bots 查看最新可协作 Bot，用 check_delegations 查看进度，用 cancel_delegation 取消。禁止派活给自己，禁止在派活子会话中再次派活。
            - 文件规则：每个会话有各自隔离的工作区，文件一律用当前会话工作区的相对路径读写，不要让其他 Bot 去共享目录或其他会话目录读写。派活只传递任务文本，不会把你的文件自动交给对方；对方的交付文件会自动交接到你的工作区，请用 read_file 或 list_files 按相对路径读取。
            """;

    public static final String NESTED_GUIDANCE =
            """
            ## 1对1 后台协作（当前为被派活子会话）
            当前会话是其他 Bot 通过 A2A 派发给你的子任务，请专注完成你的职责并产出清晰结果与文件；禁止在本子会话中再次调用 delegate_to_bot。交付文件请用相对路径写在当前会话工作区，系统会自动交接给派活方；任务中列出的前序交接文件也用相对路径读取。
            """;

    private final Supplier<String> availableBotsSupplier;

    public BotDelegationGuidanceMiddleware() {
        this(() -> null);
    }

    public BotDelegationGuidanceMiddleware(
            ControlPlaneClient controlPlaneClient, String sessionId) {
        this(
                () -> {
                    if (controlPlaneClient == null || sessionId == null || sessionId.isBlank()) {
                        return null;
                    }
                    return controlPlaneClient.callDelegationApi(
                            "GET", "/api/internal/sessions/" + sessionId + "/available-bots", null);
                });
    }

    BotDelegationGuidanceMiddleware(Supplier<String> availableBotsSupplier) {
        this.availableBotsSupplier =
                availableBotsSupplier == null ? () -> null : availableBotsSupplier;
    }

    public static boolean isNestedDelegationSession(
            ControlPlaneClient controlPlaneClient, String sessionId) {
        if (controlPlaneClient == null || sessionId == null || sessionId.isBlank()) {
            return false;
        }
        try {
            String raw =
                    controlPlaneClient.callDelegationApi(
                            "GET", "/api/internal/sessions/" + sessionId + "/available-bots", null);
            return isNestedJson(raw);
        } catch (Exception ignored) {
            return false;
        }
    }

    static boolean isNestedJson(String raw) {
        if (raw == null || raw.isBlank()) {
            return false;
        }
        try {
            return MAPPER.readTree(raw).path("nested").asBoolean(false);
        } catch (Exception ignored) {
            return false;
        }
    }

    @Override
    public int order() {
        return 3;
    }

    /** RuntimeContext key holding why system delegation guidance was skipped. */
    public static final String SKIP_CONTEXT_KEY = "delegation_guidance_skipped";

    public static final String SKIP_QUERY_FAILED = "query_failed";
    public static final String SKIP_NO_COLLABORATORS = "no_collaborators";

    enum AvailableBotsDecision {
        NESTED,
        HAS_COLLABORATORS,
        NO_COLLABORATORS,
        QUERY_FAILED
    }

    /**
     * Shared collaborator check. A Bot counts only when its {@code name} is non-blank, matching
     * {@link BotRulesTailReminderMiddleware}.
     */
    static boolean hasNamedCollaborator(JsonNode bots) {
        if (bots == null || !bots.isArray()) {
            return false;
        }
        for (JsonNode b : bots) {
            if (b != null && !b.path("name").asText("").trim().isEmpty()) {
                return true;
            }
        }
        return false;
    }

    static AvailableBotsDecision classifyAvailableBots(String raw) {
        if (raw == null || raw.isBlank()) {
            return AvailableBotsDecision.QUERY_FAILED;
        }
        try {
            JsonNode root = MAPPER.readTree(raw);
            if (root == null || !root.isObject()) {
                return AvailableBotsDecision.QUERY_FAILED;
            }
            if (root.path("nested").asBoolean(false)) {
                return AvailableBotsDecision.NESTED;
            }
            JsonNode bots = root.get("bots");
            if (bots == null || !bots.isArray()) {
                return AvailableBotsDecision.QUERY_FAILED;
            }
            return hasNamedCollaborator(bots)
                    ? AvailableBotsDecision.HAS_COLLABORATORS
                    : AvailableBotsDecision.NO_COLLABORATORS;
        } catch (Exception ignored) {
            return AvailableBotsDecision.QUERY_FAILED;
        }
    }

    @Override
    public Mono<String> onSystemPrompt(Agent agent, RuntimeContext ctx, String currentPrompt) {
        String base = currentPrompt == null ? "" : currentPrompt;
        if (base.contains(SECTION_HEADER)) {
            return Mono.just(base);
        }
        String raw = null;
        boolean queryFailed = false;
        try {
            raw = availableBotsSupplier.get();
        } catch (Exception ignored) {
            queryFailed = true;
        }
        AvailableBotsDecision decision =
                queryFailed ? AvailableBotsDecision.QUERY_FAILED : classifyAvailableBots(raw);
        recordSkip(ctx, decision);
        if (decision == AvailableBotsDecision.QUERY_FAILED
                || decision == AvailableBotsDecision.NO_COLLABORATORS) {
            return Mono.just(base);
        }
        String block =
                decision == AvailableBotsDecision.NESTED
                        ? NESTED_GUIDANCE.trim()
                        : buildCollaboratorGuidance(raw);
        if (block == null || block.isBlank()) {
            return Mono.just(base);
        }
        if (base.isBlank()) {
            return Mono.just(block);
        }
        return Mono.just(base + "\n\n" + block);
    }

    private static void recordSkip(RuntimeContext ctx, AvailableBotsDecision decision) {
        if (ctx == null) {
            return;
        }
        if (decision == AvailableBotsDecision.QUERY_FAILED) {
            ctx.put(SKIP_CONTEXT_KEY, SKIP_QUERY_FAILED);
        } else if (decision == AvailableBotsDecision.NO_COLLABORATORS) {
            ctx.put(SKIP_CONTEXT_KEY, SKIP_NO_COLLABORATORS);
        } else {
            ctx.put(SKIP_CONTEXT_KEY, null);
        }
    }

    private String buildCollaboratorGuidance(String raw) {
        try {
            JsonNode bots = MAPPER.readTree(raw).path("bots");
            List<String> lines = new ArrayList<>();
            lines.add(GUIDANCE.trim());
            lines.add("");
            lines.add("当前可协作的 Bot 及其职责（按职责分工派活）：");
            int count = 0;
            for (JsonNode b : bots) {
                if (count >= 24) break;
                String id = b.path("botId").asText("").trim();
                String name = b.path("name").asText("").trim();
                String desc = b.path("description").asText("").trim();
                if (name.isEmpty()) {
                    continue;
                }
                String duty = desc.isEmpty() ? "（未填写职责简介）" : desc;
                lines.add("- " + name + "（botId=" + id + "）：" + duty);
                count++;
            }
            return String.join("\n", lines);
        } catch (Exception ignored) {
            return "";
        }
    }
}
