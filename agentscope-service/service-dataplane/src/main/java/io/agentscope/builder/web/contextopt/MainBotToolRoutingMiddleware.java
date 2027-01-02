package io.agentscope.builder.web.contextopt;

import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.model.ToolSchema;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Locale;
import java.util.Optional;
import java.util.Set;
import java.util.function.Function;
import reactor.core.publisher.Flux;

/**
 * Per-turn scenario-based tool routing middleware for main-Bot management tools.
 * Non-management tools (MCP connectors, delegation, memory search, ask_user_question, etc.)
 * are always preserved; management tools registered in {@link MainBotToolMetadata} are filtered
 * to only the active scenario categories inferred from the latest user message and in-flight
 * tool calls, avoiding schema bloat on normal turns.
 */
public final class MainBotToolRoutingMiddleware implements MiddlewareBase {

    private static final Set<String> CORE_FALLBACK_TOOLS =
            Set.of(
                    "create_bot",
                    "get_bot_detail",
                    "list_bot_connectors",
                    "get_conversation_model",
                    "list_schedules",
                    "request_credential",
                    "get_credential_status");

    @Override
    public Flux<AgentEvent> onModelCall(
            Agent agent,
            RuntimeContext ctx,
            ModelCallInput input,
            Function<ModelCallInput, Flux<AgentEvent>> next) {
        List<ToolSchema> tools = input.tools();
        if (tools == null || tools.isEmpty()) {
            return next.apply(input);
        }
        String latestUserText = extractLatestUserText(input.messages());
        Set<String> activeCategories = detectCategories(latestUserText);
        // Also keep categories of any management tool already invoked in the last 4 messages
        // so multi-step tool follow-ups (e.g. request_credential -> test_global_connector) work
        // smoothly.
        addRecentToolCategories(input.messages(), activeCategories);

        List<ToolSchema> filtered = filterTools(tools, activeCategories);
        if (filtered.size() == tools.size()) {
            return next.apply(input);
        }
        ModelCallInput updated =
                new ModelCallInput(input.messages(), filtered, input.options(), input.model());
        return next.apply(updated);
    }

    static List<ToolSchema> filterTools(List<ToolSchema> tools, Set<String> activeCategories) {
        List<ToolSchema> out = new ArrayList<>(tools.size());
        boolean hasMatch = activeCategories != null && !activeCategories.isEmpty();
        for (ToolSchema schema : tools) {
            if (schema == null || schema.getName() == null) continue;
            String name = schema.getName();
            Optional<MainBotToolMetadata.Entry> meta = MainBotToolMetadata.lookup(name);
            if (meta.isEmpty()) {
                // Non-management tool: always expose
                out.add(schema);
                continue;
            }
            if (!hasMatch) {
                if (CORE_FALLBACK_TOOLS.contains(name)) {
                    out.add(schema);
                }
                continue;
            }
            String cat = meta.get().category();
            if (activeCategories.contains(cat)
                    || "credential".equals(cat)
                    || CORE_FALLBACK_TOOLS.contains(name)) {
                out.add(schema);
            }
        }
        return out;
    }

    static Set<String> detectCategories(String rawText) {
        Set<String> cats = new LinkedHashSet<>();
        if (rawText == null || rawText.isBlank()) {
            return cats;
        }
        String text = rawText.toLowerCase(Locale.ROOT);
        if (containsAny(
                text, "bot", "机器人", "助手", "主bot", "主 bot", "分组", "侧栏", "侧边栏", "置顶", "隐藏", "未读",
                "群聊", "互聊", "协作", "派活", "产物", "沟通规则", "偏好", "纠错", "人设", "职责", "重命名", "删除", "新建",
                "创建")) {
            cats.add("bot");
        }
        // 建 Bot 场景：用户常在同一句里要求挂参考资料或连接器，一并放出参考链接与连接器工具。
        if (isBotCreationIntent(text)) {
            cats.add("bot");
            cats.add("connector");
        }
        if (containsAny(text, "参考资料", "参考链接", "参考文档", "链接", "网址")) {
            cats.add("bot");
        }
        if (containsAny(
                text,
                "连接器",
                "connector",
                "mcp",
                "白名单",
                "知识库",
                "pat",
                "连通性",
                "工具市场",
                "连接器市场",
                "连接器模板",
                "审核",
                "提交")) {
            cats.add("connector");
        }
        if (containsAny(
                text,
                "通道",
                "渠道",
                "钉钉",
                "dingtalk",
                "webhook",
                "推群",
                "群目标",
                "群推送",
                "dws",
                "分身",
                "急停",
                "草稿",
                "企业通道")) {
            cats.add("channel");
        }
        if (containsAny(
                text,
                "模型",
                "model",
                "切换模型",
                "默认模型",
                "平台模型",
                "个人模型",
                "温度",
                "temperature",
                "deepseek",
                "qwen",
                "gpt",
                "claude",
                "glm")) {
            cats.add("model");
        }
        if (containsAny(
                text, "定时", "计划", "日程", "任务", "cron", "每天", "每周", "工作日", "简报", "日报", "周报", "巡检",
                "触发", "推送日志", "投递")) {
            cats.add("schedule");
        }
        if (containsAny(text, "技能", "skill")) {
            cats.add("skill");
        }
        if (containsAny(text, "成员", "角色", "权限", "管理员", "role", "member")) {
            cats.add("member");
        }
        if (containsAny(text, "配额", "额度", "限额", "审计", "日志", "quota", "audit")) {
            cats.add("quota");
        }
        if (containsAny(text, "发版", "客户端", "安装包", "桌面版", "版本", "release", "desktop")) {
            cats.add("release");
        }
        if (containsAny(text, "广场", "上架", "安装", "导出", "资料库", "知识库", "文档", "plaza", "kb")) {
            cats.add("plaza_kb");
        }
        if (containsAny(
                text,
                "记忆",
                "偏好",
                "事实",
                "进化",
                "提案",
                "回滚",
                "用量",
                "token",
                "memory",
                "usage",
                "evolution")) {
            cats.add("memory");
        }
        return cats;
    }

    static boolean isBotCreationIntent(String text) {
        if (text == null || text.isBlank()) {
            return false;
        }
        String lower = text.toLowerCase(Locale.ROOT);
        boolean verb =
                containsAny(
                        lower, "新建", "创建", "建一个", "建个", "做一个", "做个", "搭一个", "搭个", "create",
                        "build");
        boolean noun = containsAny(lower, "bot", "机器人", "助手");
        return verb && noun;
    }

    private static boolean containsAny(String text, String... needles) {
        for (String n : needles) {
            if (text.contains(n)) return true;
        }
        return false;
    }

    private static String extractLatestUserText(List<Msg> messages) {
        if (messages == null) return "";
        for (int i = messages.size() - 1; i >= 0; i--) {
            Msg m = messages.get(i);
            if (m != null && m.getRole() == MsgRole.USER) {
                StringBuilder sb = new StringBuilder();
                if (m.getContent() != null) {
                    for (var block : m.getContent()) {
                        if (block instanceof TextBlock tb && tb.getText() != null) {
                            sb.append(tb.getText()).append(' ');
                        }
                    }
                }
                return sb.toString().trim();
            }
        }
        return "";
    }

    private static void addRecentToolCategories(List<Msg> messages, Set<String> cats) {
        if (messages == null) return;
        int start = Math.max(0, messages.size() - 6);
        for (int i = start; i < messages.size(); i++) {
            Msg m = messages.get(i);
            if (m == null || m.getContent() == null) continue;
            for (var block : m.getContent()) {
                if (block instanceof ToolUseBlock tub && tub.getName() != null) {
                    MainBotToolMetadata.lookup(tub.getName())
                            .ifPresent(entry -> cats.add(entry.category()));
                }
            }
        }
    }
}
