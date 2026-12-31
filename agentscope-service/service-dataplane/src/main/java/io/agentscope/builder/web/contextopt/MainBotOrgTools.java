package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category A: Bot &amp; Session Organization tools (26 tools; with create_bot = 27 total).
 * All calls route through adapter resolveOwner with main-Bot-only &amp; UI-identical RBAC.
 */
public final class MainBotOrgTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotOrgTools(MainBotToolClient client, String sessionId) {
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

    @Tool(name = "rename_bot", description = "重命名指定 Bot（传入 Bot 名称或 ID 与新名称）。")
    public String renameBot(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "new_name", description = "新名称") String newName) {
        return call("rename_bot", "bot", bot, "new_name", newName);
    }

    @Tool(name = "delete_bot", description = "删除指定 Bot（高风险硬边界操作，执行前必须经用户通过确认）。主 Bot 不可删除。")
    public String deleteBot(@ToolParam(name = "bot", description = "要删除的 Bot 名称或 ID") String bot) {
        return call("delete_bot", "bot", bot);
    }

    @Tool(name = "set_primary_bot", description = "将指定 Bot 设为当前用户的主 Bot。")
    public String setPrimaryBot(@ToolParam(name = "bot", description = "Bot 名称或 ID") String bot) {
        return call("set_primary_bot", "bot", bot);
    }

    @Tool(name = "get_bot_detail", description = "查看指定 Bot 的详情（名称、简介、系统提示词、沟通规则、可见性等）。")
    public String getBotDetail(@ToolParam(name = "bot", description = "Bot 名称或 ID") String bot) {
        return call("get_bot_detail", "bot", bot);
    }

    @Tool(name = "search_conversations", description = "按关键词搜索当前用户可见的 Bot、群聊或会话。")
    public String searchConversations(
            @ToolParam(name = "query", description = "搜索关键词", required = false) String query) {
        return call("search_conversations", "query", query == null ? "" : query);
    }

    @Tool(name = "update_bot_rules", description = "更新指定 Bot 的沟通规则。")
    public String updateBotRules(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "rules", description = "新的沟通规则文本") String rules) {
        return call("update_bot_rules", "bot", bot, "rules", rules);
    }

    @Tool(
            name = "save_bot_persona",
            description = "在主人确认后，把当前 Bot 的人设写入系统提示词。仅 Bot Client 中的主人或管理员可调用。")
    public String saveBotPersona(
            @ToolParam(name = "system", description = "完整人设正文，需包含职责、资料、边界和风格") String system,
            @ToolParam(name = "description", description = "一句职责摘要，用于列表展示", required = false)
                    String description) {
        return call(
                "save_bot_persona",
                "system",
                system,
                "description",
                description == null ? "" : description);
    }

    @Tool(name = "add_bot_preference", description = "为指定 Bot 记下一条偏好或纠错规则。")
    public String addBotPreference(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "content", description = "偏好或纠错内容") String content) {
        return call("add_bot_preference", "bot", bot, "content", content);
    }

    @Tool(name = "create_sidebar_folder", description = "在左侧边栏创建一个新的会话分组。")
    public String createSidebarFolder(@ToolParam(name = "name", description = "分组名称") String name) {
        return call("create_sidebar_folder", "name", name);
    }

    @Tool(name = "rename_sidebar_folder", description = "重命名左侧边栏的会话分组。")
    public String renameSidebarFolder(
            @ToolParam(name = "folder", description = "分组名称或 ID") String folder,
            @ToolParam(name = "new_name", description = "新分组名称") String newName) {
        return call("rename_sidebar_folder", "folder", folder, "new_name", newName);
    }

    @Tool(name = "reorder_sidebar_folder", description = "调整左侧边栏分组顺序（up 上移 / down 下移）。")
    public String reorderSidebarFolder(
            @ToolParam(name = "folder", description = "分组名称或 ID") String folder,
            @ToolParam(name = "direction", description = "方向：up 或 down") String direction) {
        return call("reorder_sidebar_folder", "folder", folder, "direction", direction);
    }

    @Tool(name = "delete_sidebar_folder", description = "删除左侧边栏的会话分组（仅删除分组，不删除会话本身）。")
    public String deleteSidebarFolder(
            @ToolParam(name = "folder", description = "分组名称或 ID") String folder) {
        return call("delete_sidebar_folder", "folder", folder);
    }

    @Tool(name = "move_conversation_to_folder", description = "将指定会话移入某个侧栏分组，或移出到未分组（folder 留空）。")
    public String moveConversationToFolder(
            @ToolParam(name = "item_type", description = "会话类型：bot | group | thread")
                    String itemType,
            @ToolParam(name = "item_id", description = "会话对象名称或 ID") String itemId,
            @ToolParam(name = "folder", description = "目标分组名称或 ID；留空表示移到未分组", required = false)
                    String folder) {
        return call(
                "move_conversation_to_folder",
                "item_type",
                itemType,
                "item_id",
                itemId,
                "folder",
                folder == null ? "" : folder);
    }

    @Tool(name = "pin_conversation", description = "置顶或取消置顶侧边栏中的某个会话。")
    public String pinConversation(
            @ToolParam(name = "item_type", description = "会话类型：bot | group | thread")
                    String itemType,
            @ToolParam(name = "item_id", description = "会话对象名称或 ID") String itemId,
            @ToolParam(name = "pinned", description = "true 置顶，false 取消置顶") Boolean pinned) {
        return call("pin_conversation", "item_type", itemType, "item_id", itemId, "pinned", pinned);
    }

    @Tool(name = "hide_conversation", description = "从左侧边栏隐藏某个会话。")
    public String hideConversation(
            @ToolParam(name = "item_type", description = "会话类型：bot | group | thread")
                    String itemType,
            @ToolParam(name = "item_id", description = "会话对象名称或 ID") String itemId) {
        return call("hide_conversation", "item_type", itemType, "item_id", itemId);
    }

    @Tool(name = "show_hidden_conversations", description = "恢复显示左侧边栏中所有已隐藏的会话。")
    public String showHiddenConversations() {
        return call("show_hidden_conversations");
    }

    @Tool(name = "mark_conversation_unread", description = "将指定会话标记为未读。")
    public String markConversationUnread(
            @ToolParam(name = "kind", description = "会话类型：bot | group | thread") String kind,
            @ToolParam(name = "ref_id", description = "会话对象名称或 ID") String refId) {
        return call("mark_conversation_unread", "kind", kind, "ref_id", refId);
    }

    @Tool(name = "create_group_chat", description = "创建一个包含多个 Bot 的工作群聊。")
    public String createGroupChat(
            @ToolParam(name = "name", description = "群名称") String name,
            @ToolParam(name = "member_bots", description = "逗号分隔的成员 Bot 名称或 ID 列表")
                    String memberBots) {
        return call("create_group_chat", "name", name, "member_bots", memberBots);
    }

    @Tool(name = "rename_group_chat", description = "重命名工作群聊。")
    public String renameGroupChat(
            @ToolParam(name = "group", description = "群名称或 ID") String group,
            @ToolParam(name = "new_name", description = "新群名称") String newName) {
        return call("rename_group_chat", "group", group, "new_name", newName);
    }

    @Tool(name = "delete_group_chat", description = "删除工作群聊（硬边界删除操作，需用户确认）。")
    public String deleteGroupChat(
            @ToolParam(name = "group", description = "群名称或 ID") String group) {
        return call("delete_group_chat", "group", group);
    }

    @Tool(name = "add_group_chat_members", description = "向已有群聊拉入一个或多个 Bot 成员。")
    public String addGroupChatMembers(
            @ToolParam(name = "group", description = "群名称或 ID") String group,
            @ToolParam(name = "member_bots", description = "逗号分隔的 Bot 名称或 ID") String memberBots) {
        return call("add_group_chat_members", "group", group, "member_bots", memberBots);
    }

    @Tool(name = "stop_group_chat", description = "停止指定群聊中正在进行的全部协作回复。")
    public String stopGroupChat(@ToolParam(name = "group", description = "群名称或 ID") String group) {
        return call("stop_group_chat", "group", group);
    }

    @Tool(name = "send_group_chat_message", description = "在指定工作群聊中发送一条消息。")
    public String sendGroupChatMessage(
            @ToolParam(name = "group", description = "群名称或 ID") String group,
            @ToolParam(name = "content", description = "消息内容") String content,
            @ToolParam(
                            name = "mention_bots",
                            description = "可选，逗号分隔要 @ 的 Bot 名称或 ID",
                            required = false)
                    String mentionBots) {
        return call(
                "send_group_chat_message",
                "group",
                group,
                "content",
                content,
                "mention_bots",
                mentionBots == null ? "" : mentionBots);
    }

    @Tool(name = "start_bot_thread", description = "发起两个 Bot 之间的互聊记录。")
    public String startBotThread(
            @ToolParam(name = "bot_a", description = "Bot A 名称或 ID") String botA,
            @ToolParam(name = "bot_b", description = "Bot B 名称或 ID") String botB,
            @ToolParam(name = "content", description = "开场话题或任务内容") String content) {
        return call("start_bot_thread", "bot_a", botA, "bot_b", botB, "content", content);
    }

    @Tool(name = "delete_bot_thread", description = "删除一条 Bot 互聊记录（硬边界删除操作，需用户确认）。")
    public String deleteBotThread(
            @ToolParam(name = "thread_id", description = "互聊记录 ID") String threadId) {
        return call("delete_bot_thread", "thread_id", threadId);
    }

    @Tool(name = "cancel_delegation", description = "停止正在执行的协作派活任务。")
    public String cancelDelegation(
            @ToolParam(name = "delegation_id", description = "协作派活 ID") String delegationId) {
        return call("cancel_delegation", "delegation_id", delegationId);
    }

    @Tool(name = "list_bot_artifacts", description = "查看指定 Bot 工作区生成的产物文件列表。")
    public String listBotArtifacts(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot) {
        return call("list_bot_artifacts", "bot", bot);
    }
}
