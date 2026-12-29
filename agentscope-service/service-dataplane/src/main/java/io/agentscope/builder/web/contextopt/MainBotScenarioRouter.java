package io.agentscope.builder.web.contextopt;

import java.util.Collection;
import java.util.LinkedHashSet;
import java.util.Locale;
import java.util.Set;

/**
 * Scenario-based tool router for the main Bot so each turn exposes only
 * relevant management tool groups instead of flooding the model with 150+ tools.
 */
public final class MainBotScenarioRouter {

    private static final Set<String> ALWAYS_ON_TOOLS = Set.of("get_credential_status");

    private MainBotScenarioRouter() {}

    /** Classifies the user utterance into active management tool categories. */
    public static Set<String> routeCategories(String userMessage) {
        Set<String> cats = new LinkedHashSet<>();
        if (userMessage == null || userMessage.isBlank()) {
            return cats;
        }
        String low = userMessage.toLowerCase(Locale.ROOT);
        if (containsAny(low, "bot", "机器人", "助手", "新建", "创建", "删除", "重命名", "改名")) {
            cats.add("bot");
        }
        if (containsAny(low, "连接器", "connector", "知识库", "mcp", "白名单", "pat", "连通", "换票")) {
            cats.add("connector");
            cats.add("credential");
        }
        if (containsAny(low, "钉钉", "通道", "channel", "推群", "群消息", "dws", "分身", "急停")) {
            cats.add("channel");
            cats.add("credential");
        }
        if (containsAny(low, "模型", "model", "切换", "deepseek", "qwen", "api key")) {
            cats.add("model");
            cats.add("credential");
        }
        if (containsAny(low, "定时", "调度", "schedule", "cron", "每天", "每周", "简报", "任务")) {
            cats.add("schedule");
        }
        if (containsAny(low, "成员", "角色", "权限", "管理员", "admin", "member")) {
            cats.add("member");
        }
        if (containsAny(low, "凭证", "密钥", "密码", "token", "secret", "pat", "卡片")) {
            cats.add("credential");
        }
        return cats;
    }

    /** Filters registered management tools down to only those matching the active scenario categories. */
    public static Set<String> selectToolsForTurn(
            String userMessage, Collection<String> registeredTools) {
        Set<String> activeCats = routeCategories(userMessage);
        Set<String> selected = new LinkedHashSet<>();
        if (registeredTools == null) {
            return selected;
        }
        for (String tool : registeredTools) {
            if (tool == null || tool.isBlank()) {
                continue;
            }
            if (ALWAYS_ON_TOOLS.contains(tool)) {
                selected.add(tool);
                continue;
            }
            MainBotToolMetadata.Entry meta = MainBotToolMetadata.lookup(tool).orElse(null);
            if (meta == null) {
                // Non-management tools (e.g. MCP connector tools) stay untouched.
                selected.add(tool);
                continue;
            }
            if (activeCats.contains(meta.category())) {
                selected.add(tool);
            }
        }
        return selected;
    }

    private static boolean containsAny(String haystack, String... needles) {
        for (String n : needles) {
            if (haystack.contains(n)) {
                return true;
            }
        }
        return false;
    }
}
