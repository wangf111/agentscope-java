package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category C (Part 2): DWS personal DingTalk avatar tools (15 tools).
 */
public final class MainBotDwsTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotDwsTools(MainBotToolClient client, String sessionId) {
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

    @Tool(name = "get_dws_avatar_status", description = "查看当前用户的 DWS 钉钉分身账号绑定与运行状态。")
    public String getDwsAvatarStatus() {
        return call("get_dws_avatar_status");
    }

    @Tool(name = "start_dws_avatar_login", description = "发起 DWS 钉钉分身授权登录流程（需用户确认）。")
    public String startDwsAvatarLogin() {
        return call("start_dws_avatar_login");
    }

    @Tool(name = "get_dws_avatar_login_status", description = "查询正在进行的 DWS 钉钉分身授权登录状态。")
    public String getDwsAvatarLoginStatus() {
        return call("get_dws_avatar_login_status");
    }

    @Tool(name = "update_dws_avatar_settings", description = "更新 DWS 钉钉分身的默认响应模式、工作时段或开关配置。")
    public String updateDwsAvatarSettings(
            @ToolParam(
                            name = "default_mode",
                            description = "可选：draft | auto_reply | ignore",
                            required = false)
                    String defaultMode,
            @ToolParam(name = "bot", description = "可选，默认绑定的 Bot 名称或 ID", required = false)
                    String bot,
            @ToolParam(name = "enabled", description = "可选，是否启用", required = false)
                    Boolean enabled) {
        return call(
                "update_dws_avatar_settings",
                "default_mode",
                defaultMode,
                "bot",
                bot,
                "enabled",
                enabled);
    }

    @Tool(name = "emergency_stop_dws_avatar", description = "一键急停 DWS 钉钉分身（立即停止所有自动响应，无需确认）。")
    public String emergencyStopDwsAvatar() {
        return call("emergency_stop_dws_avatar");
    }

    @Tool(name = "resume_dws_avatar", description = "解除 DWS 钉钉分身急停状态并恢复运行（需用户确认）。")
    public String resumeDwsAvatar() {
        return call("resume_dws_avatar");
    }

    @Tool(name = "unbind_dws_avatar", description = "解绑当前用户的 DWS 钉钉分身账号（高风险硬边界操作，需确认）。")
    public String unbindDwsAvatar() {
        return call("unbind_dws_avatar");
    }

    @Tool(name = "list_dws_avatar_routes", description = "查看当前用户的 DWS 钉钉分身消息路由规则列表。")
    public String listDwsAvatarRoutes() {
        return call("list_dws_avatar_routes");
    }

    @Tool(
            name = "save_dws_avatar_route",
            description = "新建或更新一条 DWS 钉钉分身消息路由规则（auto_reply 自动回复需确认）。")
    public String saveDwsAvatarRoute(
            @ToolParam(name = "route_id", description = "可选，更新时传已有规则 ID", required = false)
                    String routeId,
            @ToolParam(name = "name", description = "规则名称") String name,
            @ToolParam(name = "mode", description = "响应模式：draft | auto_reply | ignore") String mode,
            @ToolParam(name = "bot", description = "可选，路由到的 Bot 名称或 ID", required = false)
                    String bot,
            @ToolParam(name = "chat_type", description = "可选：dm | group | all", required = false)
                    String chatType) {
        return call(
                "save_dws_avatar_route",
                "route_id",
                routeId,
                "name",
                name,
                "mode",
                mode,
                "bot",
                bot,
                "chat_type",
                chatType);
    }

    @Tool(name = "set_dws_avatar_route_enabled", description = "启用或停用指定 DWS 钉钉分身路由规则。")
    public String setDwsAvatarRouteEnabled(
            @ToolParam(name = "route_id", description = "路由规则 ID") String routeId,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_dws_avatar_route_enabled", "route_id", routeId, "enabled", enabled);
    }

    @Tool(name = "delete_dws_avatar_route", description = "删除指定 DWS 钉钉分身路由规则（硬边界删除操作，需确认）。")
    public String deleteDwsAvatarRoute(
            @ToolParam(name = "route_id", description = "路由规则 ID") String routeId) {
        return call("delete_dws_avatar_route", "route_id", routeId);
    }

    @Tool(name = "list_dws_avatar_drafts", description = "查看 DWS 钉钉分身待审核发送的回复草稿列表。")
    public String listDwsAvatarDrafts(
            @ToolParam(
                            name = "status",
                            description = "可选：pending | sent | dismissed",
                            required = false)
                    String status) {
        return call("list_dws_avatar_drafts", "status", status == null ? "pending" : status);
    }

    @Tool(name = "send_dws_avatar_draft", description = "发送指定 DWS 钉钉分身草稿给真实联系人/群（对外发消息硬边界，必须确认）。")
    public String sendDwsAvatarDraft(
            @ToolParam(name = "draft_id", description = "草稿 ID") String draftId,
            @ToolParam(name = "content", description = "可选，修改后的发送内容", required = false)
                    String content) {
        return call("send_dws_avatar_draft", "draft_id", draftId, "content", content);
    }

    @Tool(name = "dismiss_dws_avatar_draft", description = "忽略/驳回指定 DWS 钉钉分身草稿。")
    public String dismissDwsAvatarDraft(
            @ToolParam(name = "draft_id", description = "草稿 ID") String draftId) {
        return call("dismiss_dws_avatar_draft", "draft_id", draftId);
    }

    @Tool(name = "list_dws_avatar_audit_logs", description = "查看 DWS 钉钉分身的审计日志记录。")
    public String listDwsAvatarAuditLogs(
            @ToolParam(name = "limit", description = "可选，返回条数上限，默认 20", required = false)
                    Integer limit) {
        return call(
                "list_dws_avatar_audit_logs",
                "limit",
                limit == null ? 20 : Math.min(20, Math.max(1, limit)));
    }
}
