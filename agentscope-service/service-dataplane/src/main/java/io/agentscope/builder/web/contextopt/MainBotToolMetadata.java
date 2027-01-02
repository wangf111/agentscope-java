package io.agentscope.builder.web.contextopt;

import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

/**
 * Immutable metadata registry for main-Bot management &amp; page-action tools.
 * Drives pre-execution RBAC, hard-boundary enforcement, approval UI display,
 * and scenario-based tool routing.
 */
public final class MainBotToolMetadata {

    public enum DefaultApproval {
        NEVER_ASK("never_ask"),
        ALWAYS_ASK("always_ask"),
        AUTO_REVIEW("auto_review");

        private final String wire;

        DefaultApproval(String wire) {
            this.wire = wire;
        }

        public String wire() {
            return wire;
        }
    }

    public record Entry(
            String toolName,
            String displayName,
            String category,
            DefaultApproval defaultApproval,
            boolean hardBoundary,
            String requiredRole,
            String impactScope) {}

    private static final Set<String> SECRET_KEY_NEEDLES =
            Set.of(
                    "secret",
                    "token",
                    "pat",
                    "password",
                    "passwd",
                    "apikey",
                    "api_key",
                    "appkey",
                    "app_key",
                    "clientid",
                    "client_id",
                    "authorization",
                    "webhook",
                    "credential");

    private static final Map<String, Entry> REGISTRY;

    static {
        Map<String, Entry> m = new LinkedHashMap<>();
        register(
                m,
                new Entry(
                        "create_bot",
                        "创建私有 Bot",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_bot",
                        "删除 Bot",
                        "bot",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "rename_bot",
                        "重命名 Bot",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "configure_personal_kb_connector",
                        "配置华大知识库个人连接器",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "test_global_connector",
                        "测试连接器连通性",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_bot_connector_policy",
                        "更新 Bot 连接器白名单",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_connector",
                        "删除连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_enterprise_channel",
                        "修改企业钉钉通道",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "send_dingtalk_group_message",
                        "向钉钉群发送消息",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "any",
                        "external"));
        register(
                m,
                new Entry(
                        "dws_emergency_stop",
                        "DWS 一键急停",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "switch_chat_model",
                        "切换当前对话模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_automation",
                        "创建定时任务",
                        "schedule",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_automation",
                        "删除定时任务",
                        "schedule",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_member_role",
                        "修改成员角色",
                        "member",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "request_credential",
                        "弹出安全凭证卡片",
                        "credential",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_credential_status",
                        "查询凭证保存状态",
                        "credential",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        // Category A: Bot & Session Organization
        register(
                m,
                new Entry(
                        "set_primary_bot",
                        "设为主 Bot",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_bot_detail",
                        "查看 Bot 详情",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "search_conversations",
                        "搜索会话",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_bot_rules",
                        "更新 Bot 沟通规则",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "add_bot_reference_link",
                        "添加 Bot 参考链接",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "add_bot_preference",
                        "记录 Bot 偏好与纠错",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_bot_persona",
                        "保存 Bot 人设",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_sidebar_folder",
                        "创建侧栏分组",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "rename_sidebar_folder",
                        "重命名侧栏分组",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "reorder_sidebar_folder",
                        "调整侧栏分组顺序",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_sidebar_folder",
                        "删除侧栏分组",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        true,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "move_conversation_to_folder",
                        "移动会话到分组",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "pin_conversation",
                        "置顶/取消置顶会话",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "hide_conversation",
                        "隐藏会话",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "show_hidden_conversations",
                        "显示已隐藏会话",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "mark_conversation_unread",
                        "标为未读",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_group_chat",
                        "创建工作群聊",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "rename_group_chat",
                        "重命名工作群聊",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_group_chat",
                        "删除工作群聊",
                        "bot",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "add_group_chat_members",
                        "群聊拉入 Bot",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "stop_group_chat",
                        "停止群聊回复",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "send_group_chat_message",
                        "群聊发送消息",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "start_bot_thread",
                        "发起 Bot 互聊",
                        "bot",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_bot_thread",
                        "删除 Bot 互聊记录",
                        "bot",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "cancel_delegation",
                        "停止协作派活",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_bot_artifacts",
                        "查看工作区产物",
                        "bot",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        // Category B: Connectors
        register(
                m,
                new Entry(
                        "list_connector_templates",
                        "查看连接器市场模板",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_connector_template",
                        "查看连接器模板详情",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "publish_connector_template",
                        "发布连接器模板",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_connector_template_published",
                        "上下架连接器模板",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_connector_template",
                        "删除连接器模板",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_global_connectors",
                        "列出企业与个人连接器",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_global_connector",
                        "创建企业公共连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "create_personal_connector",
                        "创建个人连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_global_connector",
                        "更新企业公共连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "update_personal_connector",
                        "更新个人连接器",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_global_connector_enabled",
                        "启停连接器",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_global_connector",
                        "删除连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_bot_connector_policy",
                        "查看 Bot 连接器策略",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_bot_connector_allowlist",
                        "设置 Bot 连接器白名单",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "reset_bot_connector_policy",
                        "重置 Bot 连接器策略",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_bot_connectors",
                        "查看 Bot 连接器列表",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "add_bot_connector_binding",
                        "添加 Bot 专属连接器",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_bot_connector_binding_enabled",
                        "启停 Bot 专属连接器",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_bot_connector_binding",
                        "更新 Bot 专属连接器",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "remove_bot_connector_binding",
                        "移除 Bot 专属连接器",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_bot_manual_mcp",
                        "查看 Bot 手动 MCP",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_bot_manual_mcp",
                        "保存 Bot 手动 MCP",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_bot_manual_mcp",
                        "删除 Bot 手动 MCP",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "submit_connector_manifest",
                        "提交连接器上架申请",
                        "connector",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_my_connector_submissions",
                        "查看我的连接器申请",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_connector_submissions",
                        "查看待审连接器申请",
                        "connector",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "approve_connector_submission",
                        "批准连接器上架申请",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "reject_connector_submission",
                        "驳回连接器上架申请",
                        "connector",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        // Category D: Models
        register(
                m,
                new Entry(
                        "get_conversation_model",
                        "查看当前对话模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_conversation_model",
                        "切换当前对话模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "reset_conversation_model",
                        "重置对话默认模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_platform_models",
                        "列出平台模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_platform_model",
                        "保存平台模型",
                        "model",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_platform_model_enabled",
                        "启停平台模型",
                        "model",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_default_platform_model",
                        "设为默认平台模型",
                        "model",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_platform_model",
                        "删除平台模型",
                        "model",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_personal_models",
                        "列出个人模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_personal_model",
                        "保存个人模型",
                        "model",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_personal_model_enabled",
                        "启停个人模型",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_personal_model",
                        "删除个人模型",
                        "model",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_bot_model_config",
                        "查看 Bot 模型参数",
                        "model",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_bot_model_config",
                        "修改 Bot 模型参数",
                        "model",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        // Category E: Schedules
        register(
                m,
                new Entry(
                        "list_schedules",
                        "查看定时任务列表",
                        "schedule",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_schedule",
                        "创建定时任务",
                        "schedule",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_schedule",
                        "修改定时任务",
                        "schedule",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_schedule_enabled",
                        "启停定时任务",
                        "schedule",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "trigger_schedule",
                        "手动触发定时任务",
                        "schedule",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_schedule_runs",
                        "查看定时任务运行记录",
                        "schedule",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_schedule",
                        "删除定时任务",
                        "schedule",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_schedule_delivery_targets",
                        "配置定时任务推群目标",
                        "schedule",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "external"));
        register(
                m,
                new Entry(
                        "deliver_schedule_briefing",
                        "手动推送定时任务简报",
                        "schedule",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "external"));
        register(
                m,
                new Entry(
                        "list_schedule_delivery_logs",
                        "查看定时任务投递日志",
                        "schedule",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        // Category C (Part 1): Enterprise Channels, Bot Channels & DingTalk Group Targets
        register(
                m,
                new Entry(
                        "list_bot_channels",
                        "查看 Bot 绑定的通道",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_enterprise_channels",
                        "查看企业钉钉通道",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "create_enterprise_channel",
                        "创建企业钉钉通道",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_enterprise_channel_disabled",
                        "启停企业钉钉通道",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_enterprise_channel",
                        "删除企业钉钉通道",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_dingtalk_group_targets",
                        "查看钉钉群推送目标",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_dingtalk_group_target",
                        "创建钉钉群推送目标",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "any",
                        "external"));
        register(
                m,
                new Entry(
                        "update_dingtalk_group_target",
                        "更新钉钉群推送目标",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "external"));
        register(
                m,
                new Entry(
                        "set_dingtalk_group_target_status",
                        "启停钉钉群推送目标",
                        "channel",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_dingtalk_group_target",
                        "删除钉钉群推送目标",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "test_dingtalk_group_target",
                        "发送钉钉群测试消息",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "any",
                        "external"));
        // Category C (Part 2): DWS Avatar (15 tools)
        register(
                m,
                new Entry(
                        "get_dws_avatar_status",
                        "查看 DWS 分身状态",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "start_dws_avatar_login",
                        "发起 DWS 分身授权",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_dws_avatar_login_status",
                        "查询 DWS 授权状态",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_dws_avatar_settings",
                        "修改 DWS 分身配置",
                        "channel",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "emergency_stop_dws_avatar",
                        "DWS 分身一键急停",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "resume_dws_avatar",
                        "恢复 DWS 分身运行",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "unbind_dws_avatar",
                        "解绑 DWS 分身账号",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_dws_avatar_routes",
                        "查看 DWS 路由规则",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_dws_avatar_route",
                        "保存 DWS 路由规则",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "external"));
        register(
                m,
                new Entry(
                        "set_dws_avatar_route_enabled",
                        "启停 DWS 路由规则",
                        "channel",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_dws_avatar_route",
                        "删除 DWS 路由规则",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_dws_avatar_drafts",
                        "查看 DWS 回复草稿",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "send_dws_avatar_draft",
                        "发送 DWS 钉钉草稿",
                        "channel",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "external"));
        register(
                m,
                new Entry(
                        "dismiss_dws_avatar_draft",
                        "忽略 DWS 回复草稿",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_dws_avatar_audit_logs",
                        "查看 DWS 审计日志",
                        "channel",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        // Categories F/G/H/I: Skills, Members, Quota & Audit, Desktop Releases (11 tools)
        register(
                m,
                new Entry(
                        "list_bot_skills",
                        "查看 Bot 技能列表",
                        "skill",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_enterprise_members",
                        "查看企业成员与角色",
                        "member",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_member_roles",
                        "修改企业成员角色",
                        "member",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "get_quota_status",
                        "查看配额使用状态",
                        "quota",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_quota_rules",
                        "查看企业配额规则",
                        "quota",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "save_quota_rule",
                        "保存企业配额规则",
                        "quota",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "set_quota_rule_enabled",
                        "启停企业配额规则",
                        "quota",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_quota_rule",
                        "删除企业配额规则",
                        "quota",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_audit_logs",
                        "查询企业审计日志",
                        "quota",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_desktop_releases",
                        "查看客户端发版列表",
                        "release",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_desktop_release",
                        "删除客户端历史版本",
                        "release",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "admin",
                        "enterprise"));
        // Category J: Plaza, Shared KB, User Memory, Bot Memory &amp; Evolution, Usage (34 tools)
        register(
                m,
                new Entry(
                        "list_plaza_listings",
                        "浏览 Bot 广场",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_plaza_listing_package",
                        "查看广场 Bot 配置包",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "install_plaza_bot",
                        "从广场安装 Bot",
                        "plaza_kb",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "export_bot_package",
                        "导出 Bot 配置包",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "preview_bot_publish",
                        "预览 Bot 上架检查",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "submit_bot_to_plaza",
                        "提交 Bot 上架广场",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "owner",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "publish_bot_to_plaza_directly",
                        "管理员直接发布到广场",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_plaza_submissions",
                        "查看广场上架申请",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "review_plaza_submission",
                        "审批广场上架申请",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_shared_kbs",
                        "查看共享资料库",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "preview_shared_kb_document",
                        "预览共享资料库文档",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_shared_kb",
                        "保存共享资料库",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "any",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_shared_kb",
                        "删除共享资料库",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "delete_shared_kb_document",
                        "删除共享资料库文档",
                        "plaza_kb",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "list_bot_shared_kbs",
                        "查看 Bot 挂载资料库",
                        "plaza_kb",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "bind_bot_shared_kb",
                        "挂载共享资料库到 Bot",
                        "plaza_kb",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "unbind_bot_shared_kb",
                        "解绑 Bot 共享资料库",
                        "plaza_kb",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_user_memory",
                        "查看个人记忆",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_user_memory_settings",
                        "更新个人记忆设置",
                        "memory",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "add_user_memory_fact",
                        "新增个人记忆事实",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "update_user_memory_fact",
                        "修改个人记忆事实",
                        "memory",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_user_memory_fact",
                        "删除个人记忆事实",
                        "memory",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "undo_user_memory_fact",
                        "撤销个人记忆修改",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "review_user_memory_suggestion",
                        "处理个人记忆建议",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "set_bot_memory_enabled",
                        "开关 Bot 专属记忆",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_bot_memory",
                        "查看 Bot 专属记忆",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "save_bot_memory_item",
                        "写入 Bot 记忆条目",
                        "memory",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "delete_bot_memory_item",
                        "删除 Bot 记忆条目",
                        "memory",
                        DefaultApproval.ALWAYS_ASK,
                        true,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "list_bot_memory_versions",
                        "查看 Bot 记忆版本",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        register(
                m,
                new Entry(
                        "rollback_bot_memory_item",
                        "回滚 Bot 记忆版本",
                        "memory",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "create_bot_evolution_proposal",
                        "提交 Bot 进化提案",
                        "memory",
                        DefaultApproval.AUTO_REVIEW,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "review_bot_evolution_proposal",
                        "审批 Bot 进化提案",
                        "memory",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "admin",
                        "enterprise"));
        register(
                m,
                new Entry(
                        "rollback_bot_evolution_version",
                        "回滚 Bot 进化版本",
                        "memory",
                        DefaultApproval.ALWAYS_ASK,
                        false,
                        "owner",
                        "personal"));
        register(
                m,
                new Entry(
                        "get_token_usage",
                        "查询 Token 用量统计",
                        "memory",
                        DefaultApproval.NEVER_ASK,
                        false,
                        "any",
                        "personal"));
        REGISTRY = Collections.unmodifiableMap(m);
    }

    private static void register(Map<String, Entry> map, Entry entry) {
        map.put(entry.toolName().toLowerCase(Locale.ROOT), entry);
    }

    private MainBotToolMetadata() {}

    public static Optional<Entry> lookup(String toolName) {
        if (toolName == null || toolName.isBlank()) {
            return Optional.empty();
        }
        return Optional.ofNullable(REGISTRY.get(toolName.trim().toLowerCase(Locale.ROOT)));
    }

    public static Map<String, Entry> all() {
        return REGISTRY;
    }

    public static boolean isSecretKey(String key) {
        if (key == null || key.isBlank()) {
            return false;
        }
        String low = key.toLowerCase(Locale.ROOT).replace("-", "_");
        for (String needle : SECRET_KEY_NEEDLES) {
            if (low.contains(needle)) {
                return true;
            }
        }
        return false;
    }

    /** Returns a deep-sanitized copy of toolInput so credentials never enter confirmation cards or logs. */
    public static Map<String, Object> sanitizeInput(Map<String, Object> input) {
        Map<String, Object> out = new LinkedHashMap<>();
        if (input == null) {
            return out;
        }
        for (Map.Entry<String, Object> e : input.entrySet()) {
            String k = e.getKey();
            Object v = e.getValue();
            if (isSecretKey(k)) {
                out.put(k, "将通过安全表单填写");
            } else if (v instanceof Map<?, ?> sub) {
                Map<String, Object> subMap = new LinkedHashMap<>();
                for (Map.Entry<?, ?> se : sub.entrySet()) {
                    if (se.getKey() != null) {
                        subMap.put(String.valueOf(se.getKey()), se.getValue());
                    }
                }
                out.put(k, sanitizeInput(subMap));
            } else {
                out.put(k, v);
            }
        }
        return out;
    }
}
