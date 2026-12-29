package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category J (Part 2): User Memory, Bot Memory &amp; Evolution, and Token Usage tools (17 tools).
 */
public final class MainBotMemoryTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotMemoryTools(MainBotToolClient client, String sessionId) {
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

    // User Memory (7)
    @Tool(name = "list_user_memory", description = "查看当前用户的个人记忆事实列表（可按分类或关键词筛选）。")
    public String listUserMemory(
            @ToolParam(
                            name = "category",
                            description = "可选：profile | behavior | preference | project",
                            required = false)
                    String category,
            @ToolParam(name = "query", description = "可选搜索关键词", required = false) String query) {
        return call("list_user_memory", "category", category, "query", query);
    }

    @Tool(name = "update_user_memory_settings", description = "更新当前用户的个人记忆画像或自动记忆开关设置。")
    public String updateUserMemorySettings(
            @ToolParam(name = "enabled", description = "可选，是否启用个人记忆", required = false)
                    Boolean enabled,
            @ToolParam(name = "summary", description = "可选，个人画像摘要", required = false)
                    String summary) {
        return call("update_user_memory_settings", "enabled", enabled, "summary", summary);
    }

    @Tool(name = "add_user_memory_fact", description = "向当前用户的个人记忆新增一条长期事实。")
    public String addUserMemoryFact(
            @ToolParam(
                            name = "category",
                            description = "分类：profile | behavior | preference | project",
                            required = false)
                    String category,
            @ToolParam(name = "content", description = "记忆内容") String content) {
        return call(
                "add_user_memory_fact",
                "category",
                category == null ? "preference" : category,
                "content",
                content);
    }

    @Tool(name = "update_user_memory_fact", description = "修改当前用户的某条个人记忆事实。")
    public String updateUserMemoryFact(
            @ToolParam(name = "fact_id", description = "记忆事实 ID") String factId,
            @ToolParam(name = "content", description = "新的记忆内容") String content,
            @ToolParam(name = "category", description = "可选新分类", required = false)
                    String category) {
        return call(
                "update_user_memory_fact",
                "fact_id",
                factId,
                "content",
                content,
                "category",
                category);
    }

    @Tool(name = "delete_user_memory_fact", description = "删除当前用户的某条个人记忆事实（硬边界删除操作，需确认）。")
    public String deleteUserMemoryFact(
            @ToolParam(name = "fact_id", description = "记忆事实 ID") String factId) {
        return call("delete_user_memory_fact", "fact_id", factId);
    }

    @Tool(name = "undo_user_memory_fact", description = "撤销最近一次对某条个人记忆事实的修改或删除。")
    public String undoUserMemoryFact(
            @ToolParam(name = "fact_id", description = "记忆事实 ID") String factId) {
        return call("undo_user_memory_fact", "fact_id", factId);
    }

    @Tool(
            name = "review_user_memory_suggestion",
            description = "采纳（accept）或忽略（dismiss）一条待确认的个人记忆建议。")
    public String reviewUserMemorySuggestion(
            @ToolParam(name = "suggestion_id", description = "记忆建议 ID") String suggestionId,
            @ToolParam(name = "decision", description = "accept 或 dismiss") String decision) {
        return call(
                "review_user_memory_suggestion",
                "suggestion_id",
                suggestionId,
                "decision",
                decision);
    }

    // Bot Memory & Evolution (9)
    @Tool(name = "set_bot_memory_enabled", description = "开启或关闭指定 Bot 的专属记忆功能。")
    public String setBotMemoryEnabled(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "enabled", description = "true 开启，false 关闭") Boolean enabled) {
        return call("set_bot_memory_enabled", "bot", bot, "enabled", enabled);
    }

    @Tool(name = "get_bot_memory", description = "查看指定 Bot 的专属记忆条目列表与开关状态。")
    public String getBotMemory(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("get_bot_memory", "bot", bot);
    }

    @Tool(name = "save_bot_memory_item", description = "写入或更新指定 Bot 记忆库中的某条记忆文件。")
    public String saveBotMemoryItem(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "path", description = "记忆条目路径，如 rules/style.md") String path,
            @ToolParam(name = "content", description = "记忆内容") String content) {
        return call("save_bot_memory_item", "bot", bot, "path", path, "content", content);
    }

    @Tool(name = "delete_bot_memory_item", description = "删除指定 Bot 记忆库中的某条记忆文件（硬边界删除操作，需确认）。")
    public String deleteBotMemoryItem(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "path", description = "记忆条目路径") String path) {
        return call("delete_bot_memory_item", "bot", bot, "path", path);
    }

    @Tool(name = "list_bot_memory_versions", description = "查看指定 Bot 某条记忆文件的历史版本列表。")
    public String listBotMemoryVersions(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "path", description = "记忆条目路径") String path) {
        return call("list_bot_memory_versions", "bot", bot, "path", path);
    }

    @Tool(name = "rollback_bot_memory_item", description = "将指定 Bot 的某条记忆文件回滚到指定历史版本。")
    public String rollbackBotMemoryItem(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "path", description = "记忆条目路径") String path,
            @ToolParam(name = "version", description = "目标版本号") Integer version) {
        return call("rollback_bot_memory_item", "bot", bot, "path", path, "version", version);
    }

    @Tool(name = "create_bot_evolution_proposal", description = "为指定 Bot 提交一条提示词/角色设定进化提案。")
    public String createBotEvolutionProposal(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "title", description = "提案标题") String title,
            @ToolParam(name = "proposed_system_prompt", description = "建议的新系统提示词")
                    String proposedSystemPrompt,
            @ToolParam(name = "reason", description = "优化理由", required = false) String reason) {
        return call(
                "create_bot_evolution_proposal",
                "bot",
                bot,
                "title",
                title,
                "proposed_system_prompt",
                proposedSystemPrompt,
                "reason",
                reason);
    }

    @Tool(
            name = "review_bot_evolution_proposal",
            description = "审批（approve/reject）指定 Bot 的进化提案（需用户确认）。")
    public String reviewBotEvolutionProposal(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "proposal_id", description = "进化提案 ID") String proposalId,
            @ToolParam(name = "decision", description = "approve 或 reject") String decision,
            @ToolParam(name = "comment", description = "审批备注", required = false) String comment) {
        return call(
                "review_bot_evolution_proposal",
                "bot",
                bot,
                "proposal_id",
                proposalId,
                "decision",
                decision,
                "comment",
                comment);
    }

    @Tool(name = "rollback_bot_evolution_version", description = "将指定 Bot 的系统提示词回滚到历史进化版本（需用户确认）。")
    public String rollbackBotEvolutionVersion(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "target_version", description = "目标版本号") Integer targetVersion,
            @ToolParam(name = "reason", description = "回滚原因", required = false) String reason) {
        return call(
                "rollback_bot_evolution_version",
                "bot",
                bot,
                "target_version",
                targetVersion,
                "reason",
                reason);
    }

    // Token Usage (1)
    @Tool(name = "get_token_usage", description = "查询 Token 用量统计汇总（支持 range=7d|30d|today 及 scope）。")
    public String getTokenUsage(
            @ToolParam(name = "range", description = "可选：today | 7d | 30d，默认 7d", required = false)
                    String range,
            @ToolParam(
                            name = "scope",
                            description = "可选：mine | managed | all（按权限校验）",
                            required = false)
                    String scope) {
        return call("get_token_usage", "range", range == null ? "7d" : range, "scope", scope);
    }
}
