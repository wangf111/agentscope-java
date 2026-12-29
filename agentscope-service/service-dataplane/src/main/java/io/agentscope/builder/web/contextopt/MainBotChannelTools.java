package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category C (Part 1): Enterprise channels, Bot channels &amp; DingTalk group targets (12 tools).
 * App Key / App Secret / Webhook / Sign Secret are never accepted here; use request_credential.
 */
public final class MainBotChannelTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotChannelTools(MainBotToolClient client, String sessionId) {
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

    @Tool(name = "list_bot_channels", description = "查看指定 Bot 已绑定的钉钉通道列表（凭证已脱敏）。")
    public String listBotChannels(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("list_bot_channels", "bot", bot);
    }

    @Tool(name = "list_enterprise_channels", description = "查看企业级钉钉通道列表（凭证已脱敏）。")
    public String listEnterpriseChannels() {
        return call("list_enterprise_channels");
    }

    @Tool(
            name = "create_enterprise_channel",
            description = "管理员创建企业钉钉通道非密钥配置（App Key / App Secret 须走 request_credential 安全卡片）。")
    public String createEnterpriseChannel(
            @ToolParam(name = "name", description = "通道名称") String name,
            @ToolParam(name = "bot", description = "可选，默认路由 Bot 名称或 ID", required = false)
                    String bot) {
        return call("create_enterprise_channel", "name", name, "bot", bot);
    }

    @Tool(
            name = "update_enterprise_channel",
            description = "管理员修改企业钉钉通道配置（硬边界高风险操作，需用户通过确认；改密钥请走 request_credential）。")
    public String updateEnterpriseChannel(
            @ToolParam(name = "channel", description = "企业通道名称或 ID") String channel,
            @ToolParam(name = "name", description = "可选，新的通道名称", required = false) String name,
            @ToolParam(name = "bot", description = "可选，新的绑定 Bot 名称或 ID", required = false)
                    String bot,
            @ToolParam(name = "description", description = "可选，通道说明", required = false)
                    String description) {
        return call(
                "update_enterprise_channel",
                "channel",
                channel,
                "name",
                name,
                "bot",
                bot,
                "description",
                description);
    }

    @Tool(name = "set_enterprise_channel_disabled", description = "管理员启用或停用指定企业钉钉通道（硬边界操作，需确认）。")
    public String setEnterpriseChannelDisabled(
            @ToolParam(name = "channel", description = "企业通道名称或 ID") String channel,
            @ToolParam(name = "disabled", description = "true 停用，false 启用") Boolean disabled) {
        return call("set_enterprise_channel_disabled", "channel", channel, "disabled", disabled);
    }

    @Tool(name = "delete_enterprise_channel", description = "管理员删除指定企业钉钉通道（硬边界删除操作，需确认）。")
    public String deleteEnterpriseChannel(
            @ToolParam(name = "channel", description = "企业通道名称或 ID") String channel) {
        return call("delete_enterprise_channel", "channel", channel);
    }

    @Tool(name = "list_dingtalk_group_targets", description = "查看钉钉群推送目标列表（Webhook/Secret 已脱敏）。")
    public String listDingtalkGroupTargets(
            @ToolParam(name = "scope", description = "可选：personal | org | all", required = false)
                    String scope) {
        return call("list_dingtalk_group_targets", "scope", scope == null ? "" : scope);
    }

    @Tool(
            name = "create_dingtalk_group_target",
            description = "创建钉钉群推送目标草稿（Webhook URL 与加签 Secret 须走 request_credential 安全卡片）。")
    public String createDingtalkGroupTarget(
            @ToolParam(name = "name", description = "群推送目标名称") String name,
            @ToolParam(name = "scope", description = "personal 或 org", required = false)
                    String scope) {
        return call(
                "create_dingtalk_group_target",
                "name",
                name,
                "scope",
                scope == null ? "personal" : scope);
    }

    @Tool(
            name = "update_dingtalk_group_target",
            description = "更新钉钉群推送目标的非密钥信息（改 Webhook/Secret 请走 request_credential）。")
    public String updateDingtalkGroupTarget(
            @ToolParam(name = "target", description = "推群目标名称或 ID") String target,
            @ToolParam(name = "name", description = "新名称", required = false) String name) {
        return call("update_dingtalk_group_target", "target", target, "name", name);
    }

    @Tool(name = "set_dingtalk_group_target_status", description = "启用或停用指定钉钉群推送目标。")
    public String setDingtalkGroupTargetStatus(
            @ToolParam(name = "target", description = "推群目标名称或 ID") String target,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_dingtalk_group_target_status", "target", target, "enabled", enabled);
    }

    @Tool(name = "delete_dingtalk_group_target", description = "删除指定钉钉群推送目标（硬边界删除操作，需确认）。")
    public String deleteDingtalkGroupTarget(
            @ToolParam(name = "target", description = "推群目标名称或 ID") String target) {
        return call("delete_dingtalk_group_target", "target", target);
    }

    @Tool(name = "test_dingtalk_group_target", description = "向指定钉钉群发送一条测试消息（对外发消息硬边界，需用户确认）。")
    public String testDingtalkGroupTarget(
            @ToolParam(name = "target", description = "推群目标名称或 ID") String target,
            @ToolParam(name = "message", description = "可选，测试消息内容", required = false)
                    String message) {
        return call(
                "test_dingtalk_group_target",
                "target",
                target,
                "message",
                message == null ? "" : message);
    }
}
