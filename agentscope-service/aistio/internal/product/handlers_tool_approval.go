// Copyright 2024-2026 the original author or authors.
// Licensed under the Apache License, Version 2.0.

package product

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

const (
	approvalModeAutoReview = "auto_review"
	approvalModeRunAll     = "run_all"

	approvalEffectAsk   = "ask"
	approvalEffectNever = "never"

	approvalClassNeverAsk   = "never_ask"
	approvalClassAlwaysAsk  = "always_ask"
	approvalClassAutoReview = "auto_review"
)

type ToolApprovalCatalogEntry struct {
	ToolName        string `json:"toolName"`
	DisplayName     string `json:"displayName"`
	Category        string `json:"category"`
	DefaultApproval string `json:"defaultApproval"`
	HardBoundary    bool   `json:"hardBoundary"`
	RequiredRole    string `json:"requiredRole"`
	ImpactScope     string `json:"impactScope"`
}

var builtinToolApprovalCatalog = []ToolApprovalCatalogEntry{
	{ToolName: "create_bot", DisplayName: "创建私有 Bot", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_bot", DisplayName: "删除 Bot", Category: "bot", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "rename_bot", DisplayName: "重命名 Bot", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "configure_personal_kb_connector", DisplayName: "配置华大知识库个人连接器", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "test_global_connector", DisplayName: "测试连接器连通性", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_bot_connector_policy", DisplayName: "更新 Bot 连接器白名单", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_connector", DisplayName: "删除连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "update_enterprise_channel", DisplayName: "修改企业钉钉通道", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "send_dingtalk_group_message", DisplayName: "向钉钉群发送消息", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "any", ImpactScope: "external"},
	{ToolName: "dws_emergency_stop", DisplayName: "DWS 一键急停", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "switch_chat_model", DisplayName: "切换当前对话模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "create_automation", DisplayName: "创建定时任务", Category: "schedule", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_automation", DisplayName: "删除定时任务", Category: "schedule", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "update_member_role", DisplayName: "修改成员角色", Category: "member", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "request_credential", DisplayName: "弹出安全凭证卡片", Category: "credential", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "get_credential_status", DisplayName: "查询凭证保存状态", Category: "credential", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	// Category A: Bot & Session Organization
	{ToolName: "set_primary_bot", DisplayName: "设为主 Bot", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "get_bot_detail", DisplayName: "查看 Bot 详情", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "search_conversations", DisplayName: "搜索会话", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_bot_rules", DisplayName: "更新 Bot 沟通规则", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "add_bot_preference", DisplayName: "记录 Bot 偏好与纠错", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "save_bot_persona", DisplayName: "保存 Bot 人设", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "create_sidebar_folder", DisplayName: "创建侧栏分组", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "rename_sidebar_folder", DisplayName: "重命名侧栏分组", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "reorder_sidebar_folder", DisplayName: "调整侧栏分组顺序", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_sidebar_folder", DisplayName: "删除侧栏分组", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: true, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "move_conversation_to_folder", DisplayName: "移动会话到分组", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "pin_conversation", DisplayName: "置顶/取消置顶会话", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "hide_conversation", DisplayName: "隐藏会话", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "show_hidden_conversations", DisplayName: "显示已隐藏会话", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "mark_conversation_unread", DisplayName: "标为未读", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "create_group_chat", DisplayName: "创建工作群聊", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "rename_group_chat", DisplayName: "重命名工作群聊", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_group_chat", DisplayName: "删除工作群聊", Category: "bot", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "add_group_chat_members", DisplayName: "群聊拉入 Bot", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "stop_group_chat", DisplayName: "停止群聊回复", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "send_group_chat_message", DisplayName: "群聊发送消息", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "start_bot_thread", DisplayName: "发起 Bot 互聊", Category: "bot", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_bot_thread", DisplayName: "删除 Bot 互聊记录", Category: "bot", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "cancel_delegation", DisplayName: "停止协作派活", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_bot_artifacts", DisplayName: "查看工作区产物", Category: "bot", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	// Category B: Connectors
	{ToolName: "list_connector_templates", DisplayName: "查看连接器市场模板", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "get_connector_template", DisplayName: "查看连接器模板详情", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "publish_connector_template", DisplayName: "发布连接器模板", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_connector_template_published", DisplayName: "上下架连接器模板", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "delete_connector_template", DisplayName: "删除连接器模板", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_global_connectors", DisplayName: "列出企业与个人连接器", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "create_global_connector", DisplayName: "创建企业公共连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "create_personal_connector", DisplayName: "创建个人连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_global_connector", DisplayName: "更新企业公共连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "update_personal_connector", DisplayName: "更新个人连接器", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "set_global_connector_enabled", DisplayName: "启停连接器", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_global_connector", DisplayName: "删除连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "get_bot_connector_policy", DisplayName: "查看 Bot 连接器策略", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "set_bot_connector_allowlist", DisplayName: "设置 Bot 连接器白名单", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "reset_bot_connector_policy", DisplayName: "重置 Bot 连接器策略", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_bot_connectors", DisplayName: "查看 Bot 连接器列表", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "add_bot_connector_binding", DisplayName: "添加 Bot 专属连接器", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "set_bot_connector_binding_enabled", DisplayName: "启停 Bot 专属连接器", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "update_bot_connector_binding", DisplayName: "更新 Bot 专属连接器", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "remove_bot_connector_binding", DisplayName: "移除 Bot 专属连接器", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_bot_manual_mcp", DisplayName: "查看 Bot 手动 MCP", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_bot_manual_mcp", DisplayName: "保存 Bot 手动 MCP", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_bot_manual_mcp", DisplayName: "删除 Bot 手动 MCP", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "submit_connector_manifest", DisplayName: "提交连接器上架申请", Category: "connector", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_my_connector_submissions", DisplayName: "查看我的连接器申请", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_connector_submissions", DisplayName: "查看待审连接器申请", Category: "connector", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "approve_connector_submission", DisplayName: "批准连接器上架申请", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "reject_connector_submission", DisplayName: "驳回连接器上架申请", Category: "connector", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	// Category D: Models
	{ToolName: "get_conversation_model", DisplayName: "查看当前对话模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "set_conversation_model", DisplayName: "切换当前对话模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "reset_conversation_model", DisplayName: "重置对话默认模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_platform_models", DisplayName: "列出平台模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_platform_model", DisplayName: "保存平台模型", Category: "model", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_platform_model_enabled", DisplayName: "启停平台模型", Category: "model", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_default_platform_model", DisplayName: "设为默认平台模型", Category: "model", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "delete_platform_model", DisplayName: "删除平台模型", Category: "model", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_personal_models", DisplayName: "列出个人模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_personal_model", DisplayName: "保存个人模型", Category: "model", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "set_personal_model_enabled", DisplayName: "启停个人模型", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_personal_model", DisplayName: "删除个人模型", Category: "model", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "get_bot_model_config", DisplayName: "查看 Bot 模型参数", Category: "model", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "set_bot_model_config", DisplayName: "修改 Bot 模型参数", Category: "model", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	// Category E: Schedules
	{ToolName: "list_schedules", DisplayName: "查看定时任务列表", Category: "schedule", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "create_schedule", DisplayName: "创建定时任务", Category: "schedule", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_schedule", DisplayName: "修改定时任务", Category: "schedule", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "set_schedule_enabled", DisplayName: "启停定时任务", Category: "schedule", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "trigger_schedule", DisplayName: "手动触发定时任务", Category: "schedule", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_schedule_runs", DisplayName: "查看定时任务运行记录", Category: "schedule", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_schedule", DisplayName: "删除定时任务", Category: "schedule", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "set_schedule_delivery_targets", DisplayName: "配置定时任务推群目标", Category: "schedule", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "external"},
	{ToolName: "deliver_schedule_briefing", DisplayName: "手动推送定时任务简报", Category: "schedule", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "external"},
	{ToolName: "list_schedule_delivery_logs", DisplayName: "查看定时任务投递日志", Category: "schedule", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	// Category C (Part 1): Enterprise Channels, Bot Channels & DingTalk Group Targets
	{ToolName: "list_bot_channels", DisplayName: "查看 Bot 绑定的通道", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_enterprise_channels", DisplayName: "查看企业钉钉通道", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "enterprise"},
	{ToolName: "create_enterprise_channel", DisplayName: "创建企业钉钉通道", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_enterprise_channel_disabled", DisplayName: "启停企业钉钉通道", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "delete_enterprise_channel", DisplayName: "删除企业钉钉通道", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_dingtalk_group_targets", DisplayName: "查看钉钉群推送目标", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "create_dingtalk_group_target", DisplayName: "创建钉钉群推送目标", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "any", ImpactScope: "external"},
	{ToolName: "update_dingtalk_group_target", DisplayName: "更新钉钉群推送目标", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "external"},
	{ToolName: "set_dingtalk_group_target_status", DisplayName: "启停钉钉群推送目标", Category: "channel", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_dingtalk_group_target", DisplayName: "删除钉钉群推送目标", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "test_dingtalk_group_target", DisplayName: "发送钉钉群测试消息", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "any", ImpactScope: "external"},
	// Category C (Part 2): DWS Avatar (15 tools)
	{ToolName: "get_dws_avatar_status", DisplayName: "查看 DWS 分身状态", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "start_dws_avatar_login", DisplayName: "发起 DWS 分身授权", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "get_dws_avatar_login_status", DisplayName: "查询 DWS 授权状态", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_dws_avatar_settings", DisplayName: "修改 DWS 分身配置", Category: "channel", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "emergency_stop_dws_avatar", DisplayName: "DWS 分身一键急停", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "resume_dws_avatar", DisplayName: "恢复 DWS 分身运行", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "unbind_dws_avatar", DisplayName: "解绑 DWS 分身账号", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_dws_avatar_routes", DisplayName: "查看 DWS 路由规则", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_dws_avatar_route", DisplayName: "保存 DWS 路由规则", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "external"},
	{ToolName: "set_dws_avatar_route_enabled", DisplayName: "启停 DWS 路由规则", Category: "channel", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_dws_avatar_route", DisplayName: "删除 DWS 路由规则", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_dws_avatar_drafts", DisplayName: "查看 DWS 回复草稿", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "send_dws_avatar_draft", DisplayName: "发送 DWS 钉钉草稿", Category: "channel", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "external"},
	{ToolName: "dismiss_dws_avatar_draft", DisplayName: "忽略 DWS 回复草稿", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_dws_avatar_audit_logs", DisplayName: "查看 DWS 审计日志", Category: "channel", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	// Categories F/G/H/I: Skills, Members, Quota & Audit, Desktop Releases (11 tools)
	{ToolName: "list_bot_skills", DisplayName: "查看 Bot 技能列表", Category: "skill", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_enterprise_members", DisplayName: "查看企业成员与角色", Category: "member", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_member_roles", DisplayName: "修改企业成员角色", Category: "member", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "get_quota_status", DisplayName: "查看配额使用状态", Category: "quota", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "list_quota_rules", DisplayName: "查看企业配额规则", Category: "quota", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "save_quota_rule", DisplayName: "保存企业配额规则", Category: "quota", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "set_quota_rule_enabled", DisplayName: "启停企业配额规则", Category: "quota", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "delete_quota_rule", DisplayName: "删除企业配额规则", Category: "quota", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_audit_logs", DisplayName: "查询企业审计日志", Category: "quota", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_desktop_releases", DisplayName: "查看客户端发版列表", Category: "release", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "delete_desktop_release", DisplayName: "删除客户端历史版本", Category: "release", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "admin", ImpactScope: "enterprise"},
	// Category J: Plaza, Shared KB, User Memory, Bot Memory & Evolution, Usage (34 tools)
	{ToolName: "list_plaza_listings", DisplayName: "浏览 Bot 广场", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "get_plaza_listing_package", DisplayName: "查看广场 Bot 配置包", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "install_plaza_bot", DisplayName: "从广场安装 Bot", Category: "plaza_kb", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "export_bot_package", DisplayName: "导出 Bot 配置包", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "preview_bot_publish", DisplayName: "预览 Bot 上架检查", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "submit_bot_to_plaza", DisplayName: "提交 Bot 上架广场", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "enterprise"},
	{ToolName: "publish_bot_to_plaza_directly", DisplayName: "管理员直接发布到广场", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_plaza_submissions", DisplayName: "查看广场上架申请", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "enterprise"},
	{ToolName: "review_plaza_submission", DisplayName: "审批广场上架申请", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "list_shared_kbs", DisplayName: "查看共享资料库", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "preview_shared_kb_document", DisplayName: "预览共享资料库文档", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_shared_kb", DisplayName: "保存共享资料库", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "enterprise"},
	{ToolName: "delete_shared_kb", DisplayName: "删除共享资料库", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "enterprise"},
	{ToolName: "delete_shared_kb_document", DisplayName: "删除共享资料库文档", Category: "plaza_kb", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "enterprise"},
	{ToolName: "list_bot_shared_kbs", DisplayName: "查看 Bot 挂载资料库", Category: "plaza_kb", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "bind_bot_shared_kb", DisplayName: "挂载共享资料库到 Bot", Category: "plaza_kb", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "unbind_bot_shared_kb", DisplayName: "解绑 Bot 共享资料库", Category: "plaza_kb", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_user_memory", DisplayName: "查看个人记忆", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_user_memory_settings", DisplayName: "更新个人记忆设置", Category: "memory", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "add_user_memory_fact", DisplayName: "新增个人记忆事实", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "update_user_memory_fact", DisplayName: "修改个人记忆事实", Category: "memory", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "delete_user_memory_fact", DisplayName: "删除个人记忆事实", Category: "memory", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "undo_user_memory_fact", DisplayName: "撤销个人记忆修改", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "review_user_memory_suggestion", DisplayName: "处理个人记忆建议", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "set_bot_memory_enabled", DisplayName: "开关 Bot 专属记忆", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "get_bot_memory", DisplayName: "查看 Bot 专属记忆", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "save_bot_memory_item", DisplayName: "写入 Bot 记忆条目", Category: "memory", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "delete_bot_memory_item", DisplayName: "删除 Bot 记忆条目", Category: "memory", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: true, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "list_bot_memory_versions", DisplayName: "查看 Bot 记忆版本", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
	{ToolName: "rollback_bot_memory_item", DisplayName: "回滚 Bot 记忆版本", Category: "memory", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "create_bot_evolution_proposal", DisplayName: "提交 Bot 进化提案", Category: "memory", DefaultApproval: approvalClassAutoReview, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "review_bot_evolution_proposal", DisplayName: "审批 Bot 进化提案", Category: "memory", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "admin", ImpactScope: "enterprise"},
	{ToolName: "rollback_bot_evolution_version", DisplayName: "回滚 Bot 进化版本", Category: "memory", DefaultApproval: approvalClassAlwaysAsk, HardBoundary: false, RequiredRole: "owner", ImpactScope: "personal"},
	{ToolName: "get_token_usage", DisplayName: "查询 Token 用量统计", Category: "memory", DefaultApproval: approvalClassNeverAsk, HardBoundary: false, RequiredRole: "any", ImpactScope: "personal"},
}

var hardBoundaryDescriptions = []string{
	"删除类操作（删除 Bot、群聊、连接器、通道、推群目标、模型、定时任务、配额规则、模板、资料库、记忆等）",
	"凭证类操作（写入或更换 PAT、API Key、App Key/Secret、Client ID/Secret、Webhook，以及 DWS 授权与解绑；提交安全凭证卡片即视为确认）",
	"对外发消息（测试推群、定时任务推群、DWS 草稿确认发送、启用自动回复、恢复 DWS 托管）",
	"权限与公开范围变更（修改成员角色、上架广场、审批上架、批准进化提案）",
	"企业级配置（企业通道、企业公共连接器、平台模型、配额规则、公共模板与资料库）",
}

func lookupToolCatalogEntry(toolName string) (ToolApprovalCatalogEntry, bool) {
	tn := strings.ToLower(strings.TrimSpace(toolName))
	for _, e := range builtinToolApprovalCatalog {
		if strings.ToLower(e.ToolName) == tn {
			return e, true
		}
	}
	return ToolApprovalCatalogEntry{}, false
}

func isHardBoundaryTool(toolName, category, resourceScope string, explicitHardBoundary bool) (bool, string) {
	tn := strings.ToLower(strings.TrimSpace(toolName))
	if tn == "dws_emergency_stop" {
		return false, ""
	}
	if explicitHardBoundary {
		return true, "硬边界（系统安全红线）"
	}
	if entry, ok := lookupToolCatalogEntry(tn); ok && entry.HardBoundary {
		return true, "硬边界（系统安全红线）"
	}
	if strings.HasPrefix(tn, "delete_") || strings.HasPrefix(tn, "remove_") || strings.HasPrefix(tn, "unbind_") {
		return true, "硬边界（删除/解绑类操作）"
	}
	if strings.Contains(tn, "send_dingtalk") || strings.Contains(tn, "test_push") || strings.Contains(tn, "deliver_briefing") || strings.Contains(tn, "resume_dws") {
		return true, "硬边界（对外发消息/托管恢复）"
	}
	if strings.Contains(tn, "role") || strings.Contains(tn, "publish_plaza") || strings.Contains(tn, "approve_") {
		return true, "硬边界（权限与公开范围变更）"
	}
	if strings.EqualFold(strings.TrimSpace(resourceScope), "enterprise") && !strings.HasPrefix(tn, "list_") && !strings.HasPrefix(tn, "get_") && !strings.HasPrefix(tn, "test_") {
		return true, "硬边界（企业级写配置）"
	}
	return false, ""
}

type toolApprovalRuleRow struct {
	RuleID      string            `json:"ruleId"`
	Scope       string            `json:"scope"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	Effect      string            `json:"effect"`
	RawText     string            `json:"rawText"`
	ParsedTools []string          `json:"parsedTools"`
	ParsedConds map[string]string `json:"parsedConditions"`
	ParseStatus string            `json:"parseStatus"`
	ParseError  string            `json:"parseError,omitempty"`
	CreatedBy   string            `json:"createdBy,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

func parseNaturalLanguageApprovalRule(rawText string, explicitTools []string, explicitConds map[string]string) ([]string, map[string]string, string, string) {
	tools := []string{}
	seen := map[string]bool{}
	addTool := func(t string) {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !seen[t] {
			seen[t] = true
			tools = append(tools, t)
		}
	}
	for _, t := range explicitTools {
		addTool(t)
	}
	conds := map[string]string{}
	for k, v := range explicitConds {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			conds[k] = v
		}
	}

	low := strings.ToLower(strings.TrimSpace(rawText))
	if len(tools) == 0 {
		for _, e := range builtinToolApprovalCatalog {
			if strings.Contains(low, strings.ToLower(e.ToolName)) {
				addTool(e.ToolName)
			}
		}
		if strings.Contains(low, "删除") || strings.Contains(low, "delete") {
			if strings.Contains(low, "bot") || strings.Contains(low, "机器人") {
				addTool("delete_bot")
			} else if strings.Contains(low, "连接器") || strings.Contains(low, "connector") {
				addTool("delete_connector")
			} else if strings.Contains(low, "定时") || strings.Contains(low, "任务") {
				addTool("delete_automation")
			} else {
				addTool("delete_*")
			}
		}
		if strings.Contains(low, "改名") || strings.Contains(low, "重命名") || strings.Contains(low, "rename") {
			addTool("rename_bot")
		}
		if strings.Contains(low, "新建") || strings.Contains(low, "创建") || strings.Contains(low, "create") {
			if strings.Contains(low, "bot") {
				addTool("create_bot")
			}
			if strings.Contains(low, "定时") || strings.Contains(low, "任务") {
				addTool("create_automation")
			}
		}
		if strings.Contains(low, "白名单") || strings.Contains(low, "连接器") {
			if strings.Contains(low, "白名单") || strings.Contains(low, "策略") {
				addTool("update_bot_connector_policy")
			} else if strings.Contains(low, "知识库") {
				addTool("configure_personal_kb_connector")
			} else if strings.Contains(low, "测试") || strings.Contains(low, "连通") {
				addTool("test_global_connector")
			}
		}
		if strings.Contains(low, "模型") || strings.Contains(low, "model") {
			addTool("switch_chat_model")
		}
		if strings.Contains(low, "钉钉群") || strings.Contains(low, "推群") || strings.Contains(low, "发消息") {
			addTool("send_dingtalk_group_message")
		}
		if strings.Contains(low, "企业通道") || strings.Contains(low, "通道") {
			addTool("update_enterprise_channel")
		}
		if strings.Contains(low, "角色") || strings.Contains(low, "权限") {
			addTool("update_member_role")
		}
	}

	if strings.Contains(low, "我自己") || strings.Contains(low, "本人") || strings.Contains(low, "个人") {
		if _, ok := conds["target_owner"]; !ok {
			conds["target_owner"] = "self"
		}
	}
	if strings.Contains(low, "私有") || strings.Contains(low, "private") {
		if _, ok := conds["bot_visibility"]; !ok {
			conds["bot_visibility"] = "private"
		}
	}
	if strings.Contains(low, "公共") || strings.Contains(low, "公开") || strings.Contains(low, "企业") {
		if _, ok := conds["scope"]; !ok {
			conds["scope"] = "enterprise"
		}
	}

	if len(tools) == 0 {
		return []string{}, conds, "invalid", "无法识别对应的工具或操作类别，请补充明确操作（如「删除 Bot」「切换模型」「修改连接器白名单」）或手动指定工具名"
	}
	return tools, conds, "active", ""
}

func toolPatternMatches(pattern, toolName string) bool {
	p := strings.ToLower(strings.TrimSpace(pattern))
	t := strings.ToLower(strings.TrimSpace(toolName))
	if p == "" || t == "" {
		return false
	}
	if p == "*" || p == t {
		return true
	}
	if strings.HasSuffix(p, "*") {
		return strings.HasPrefix(t, strings.TrimSuffix(p, "*"))
	}
	return false
}

func ruleMatchesEval(rule toolApprovalRuleRow, toolName, userID, resourceOwner, resourceScope, botVisibility string) bool {
	if rule.ParseStatus != "active" || len(rule.ParsedTools) == 0 {
		return false
	}
	matchedTool := false
	for _, pat := range rule.ParsedTools {
		if toolPatternMatches(pat, toolName) {
			matchedTool = true
			break
		}
	}
	if !matchedTool {
		return false
	}
	for k, want := range rule.ParsedConds {
		switch k {
		case "target_owner":
			if want == "self" && (strings.TrimSpace(resourceOwner) == "" || strings.TrimSpace(resourceOwner) != strings.TrimSpace(userID)) {
				return false
			}
		case "bot_visibility":
			if !strings.EqualFold(strings.TrimSpace(botVisibility), want) {
				return false
			}
		case "scope":
			if !strings.EqualFold(strings.TrimSpace(resourceScope), want) {
				return false
			}
		}
	}
	return true
}

func (s *Server) registerToolApproval(r gin.IRouter) {
	p := r.Group("/api/plaza/tool-approval")
	p.GET("/settings", s.plazaGetToolApprovalSettings)
	p.PUT("/mode", s.plazaUpdateToolApprovalMode)
	p.POST("/rules", s.plazaCreateToolApprovalRule)
	p.PUT("/rules/:ruleId", s.plazaUpdateToolApprovalRule)
	p.DELETE("/rules/:ruleId", s.plazaDeleteToolApprovalRule)

	r.GET("/api/internal/tool-approval/settings", s.plazaGetToolApprovalSettings)
	r.PUT("/api/internal/tool-approval/mode", s.plazaUpdateToolApprovalMode)
	r.POST("/api/internal/tool-approval/rules", s.plazaCreateToolApprovalRule)
	r.PUT("/api/internal/tool-approval/rules/:ruleId", s.plazaUpdateToolApprovalRule)
	r.DELETE("/api/internal/tool-approval/rules/:ruleId", s.plazaDeleteToolApprovalRule)
	r.POST("/api/internal/tool-approval/evaluate", s.internalEvaluateToolApproval)
}

func (s *Server) resolveToolApprovalActor(c *gin.Context) (string, bool, bool) {
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	if uid == "" {
		uid = strings.TrimSpace(currentUserID(c))
	}
	if uid == "" {
		writeErr(c, http.StatusUnauthorized, "unauthorized")
		return "", false, false
	}
	isAdmin, _ := s.isEnterpriseAdmin(c.Request.Context(), uid)
	return uid, isAdmin, true
}

func (s *Server) loadUserApprovalMode(ctx context.Context, userID string) string {
	var mode string
	err := s.db.Pool.QueryRow(ctx, "SELECT mode FROM cp.user_tool_approval_settings WHERE user_id = $1", userID).Scan(&mode)
	if err != nil || (mode != approvalModeAutoReview && mode != approvalModeRunAll) {
		return approvalModeAutoReview
	}
	return mode
}

func (s *Server) listApprovalRules(ctx context.Context, scope, ownerUserID string) ([]toolApprovalRuleRow, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if scope == "enterprise" {
		rows, err = s.db.Pool.Query(ctx,
			"SELECT rule_id, scope, owner_user_id, effect, raw_text, parsed_tools_json, parsed_conditions_json, parse_status, parse_error, created_by, created_at, updated_at FROM cp.tool_approval_rules WHERE scope = 'enterprise' ORDER BY created_at DESC")
	} else {
		rows, err = s.db.Pool.Query(ctx,
			"SELECT rule_id, scope, owner_user_id, effect, raw_text, parsed_tools_json, parsed_conditions_json, parse_status, parse_error, created_by, created_at, updated_at FROM cp.tool_approval_rules WHERE scope = 'personal' AND owner_user_id = $1 ORDER BY created_at DESC", ownerUserID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []toolApprovalRuleRow{}
	for rows.Next() {
		var r toolApprovalRuleRow
		var toolsJSON, condsJSON string
		if err := rows.Scan(&r.RuleID, &r.Scope, &r.OwnerUserID, &r.Effect, &r.RawText,
			&toolsJSON, &condsJSON, &r.ParseStatus, &r.ParseError, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(toolsJSON), &r.ParsedTools)
		if r.ParsedTools == nil {
			r.ParsedTools = []string{}
		}
		_ = json.Unmarshal([]byte(condsJSON), &r.ParsedConds)
		if r.ParsedConds == nil {
			r.ParsedConds = map[string]string{}
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) plazaGetToolApprovalSettings(c *gin.Context) {
	uid, isAdmin, ok := s.resolveToolApprovalActor(c)
	if !ok {
		return
	}
	mode := s.loadUserApprovalMode(c.Request.Context(), uid)
	entRules, err := s.listApprovalRules(c.Request.Context(), "enterprise", "")
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	personalRules, err := s.listApprovalRules(c.Request.Context(), "personal", uid)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	askRules := []toolApprovalRuleRow{}
	neverRules := []toolApprovalRuleRow{}
	for _, r := range personalRules {
		if r.Effect == approvalEffectNever {
			neverRules = append(neverRules, r)
		} else {
			askRules = append(askRules, r)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"mode":               mode,
		"isAdmin":            isAdmin,
		"enterpriseRules":    entRules,
		"personalAskRules":   askRules,
		"personalNeverRules": neverRules,
		"hardBoundaries":     hardBoundaryDescriptions,
		"toolCatalog":        builtinToolApprovalCatalog,
	})
}

func (s *Server) plazaUpdateToolApprovalMode(c *gin.Context) {
	uid, _, ok := s.resolveToolApprovalActor(c)
	if !ok {
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode != approvalModeAutoReview && mode != approvalModeRunAll {
		writeErr(c, http.StatusBadRequest, "mode must be auto_review or run_all")
		return
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		"INSERT INTO cp.user_tool_approval_settings (user_id, mode, updated_at) VALUES ($1, $2, NOW()) ON CONFLICT (user_id) DO UPDATE SET mode = EXCLUDED.mode, updated_at = NOW()",
		uid, mode)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, uid, "tool_approval.mode.update", "user_tool_approval_settings", uid, "success", "api", map[string]any{"mode": mode})
	c.JSON(http.StatusOK, gin.H{"ok": true, "mode": mode})
}

type toolApprovalRuleUpsertReq struct {
	Scope            string            `json:"scope"`
	Effect           string            `json:"effect"`
	RawText          string            `json:"rawText"`
	ParsedTools      []string          `json:"parsedTools"`
	ParsedConditions map[string]string `json:"parsedConditions"`
}

func (s *Server) plazaCreateToolApprovalRule(c *gin.Context) {
	uid, isAdmin, ok := s.resolveToolApprovalActor(c)
	if !ok {
		return
	}
	var req toolApprovalRuleUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	scope := strings.TrimSpace(req.Scope)
	if scope == "" {
		scope = "personal"
	}
	if scope != "personal" && scope != "enterprise" {
		writeErr(c, http.StatusBadRequest, "scope must be personal or enterprise")
		return
	}
	if scope == "enterprise" && !isAdmin {
		writeErr(c, http.StatusForbidden, "仅管理员可管理企业强制规则")
		return
	}
	effect := strings.TrimSpace(req.Effect)
	if effect != approvalEffectAsk && effect != approvalEffectNever {
		writeErr(c, http.StatusBadRequest, "effect must be ask or never")
		return
	}
	rawText := strings.TrimSpace(req.RawText)
	if rawText == "" {
		writeErr(c, http.StatusBadRequest, "规则描述不能为空")
		return
	}
	tools, conds, status, parseErr := parseNaturalLanguageApprovalRule(rawText, req.ParsedTools, req.ParsedConditions)
	if effect == approvalEffectNever && status == "active" {
		for _, tName := range tools {
			if hb, _ := isHardBoundaryTool(tName, "", conds["scope"], false); hb {
				writeErr(c, http.StatusBadRequest, "安全红线操作不允许配置为「从不询问」")
				return
			}
		}
	}
	ruleID := "tar_" + plazaNewID()[:16]
	ownerID := uid
	if scope == "enterprise" {
		ownerID = ""
	}
	_, err := s.db.Pool.Exec(c.Request.Context(),
		"INSERT INTO cp.tool_approval_rules (rule_id, scope, owner_user_id, effect, raw_text, parsed_tools_json, parsed_conditions_json, parse_status, parse_error, created_by, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW(),NOW())",
		ruleID, scope, ownerID, effect, rawText, mustJSON(tools), mustJSON(conds), status, parseErr, uid)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, uid, "tool_approval.rule.create", "tool_approval_rule", ruleID, "success", "api", map[string]any{"scope": scope, "effect": effect, "parseStatus": status, "tools": tools})
	c.JSON(http.StatusCreated, toolApprovalRuleRow{
		RuleID: ruleID, Scope: scope, OwnerUserID: ownerID, Effect: effect, RawText: rawText,
		ParsedTools: tools, ParsedConds: conds, ParseStatus: status, ParseError: parseErr, CreatedBy: uid,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	})
}

func (s *Server) plazaUpdateToolApprovalRule(c *gin.Context) {
	uid, isAdmin, ok := s.resolveToolApprovalActor(c)
	if !ok {
		return
	}
	ruleID := strings.TrimSpace(c.Param("ruleId"))
	var existingScope, existingOwner string
	err := s.db.Pool.QueryRow(c.Request.Context(),
		"SELECT scope, owner_user_id FROM cp.tool_approval_rules WHERE rule_id = $1", ruleID).Scan(&existingScope, &existingOwner)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeErr(c, http.StatusNotFound, "rule not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if existingScope == "enterprise" && !isAdmin {
		writeErr(c, http.StatusForbidden, "仅管理员可修改企业强制规则")
		return
	}
	if existingScope == "personal" && existingOwner != uid {
		writeErr(c, http.StatusNotFound, "rule not found")
		return
	}
	var req toolApprovalRuleUpsertReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	effect := strings.TrimSpace(req.Effect)
	if effect != approvalEffectAsk && effect != approvalEffectNever {
		writeErr(c, http.StatusBadRequest, "effect must be ask or never")
		return
	}
	rawText := strings.TrimSpace(req.RawText)
	if rawText == "" {
		writeErr(c, http.StatusBadRequest, "规则描述不能为空")
		return
	}
	tools, conds, status, parseErr := parseNaturalLanguageApprovalRule(rawText, req.ParsedTools, req.ParsedConditions)
	if effect == approvalEffectNever && status == "active" {
		for _, tName := range tools {
			if hb, _ := isHardBoundaryTool(tName, "", conds["scope"], false); hb {
				writeErr(c, http.StatusBadRequest, "安全红线操作不允许配置为「从不询问」")
				return
			}
		}
	}
	_, err = s.db.Pool.Exec(c.Request.Context(),
		"UPDATE cp.tool_approval_rules SET effect = $1, raw_text = $2, parsed_tools_json = $3, parsed_conditions_json = $4, parse_status = $5, parse_error = $6, updated_at = NOW() WHERE rule_id = $7",
		effect, rawText, mustJSON(tools), mustJSON(conds), status, parseErr, ruleID)
	if err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, uid, "tool_approval.rule.update", "tool_approval_rule", ruleID, "success", "api", map[string]any{"scope": existingScope, "effect": effect, "parseStatus": status, "tools": tools})
	c.JSON(http.StatusOK, gin.H{
		"ruleId": ruleID, "scope": existingScope, "effect": effect, "rawText": rawText,
		"parsedTools": tools, "parsedConditions": conds, "parseStatus": status, "parseError": parseErr,
	})
}

func (s *Server) plazaDeleteToolApprovalRule(c *gin.Context) {
	uid, isAdmin, ok := s.resolveToolApprovalActor(c)
	if !ok {
		return
	}
	ruleID := strings.TrimSpace(c.Param("ruleId"))
	var existingScope, existingOwner string
	err := s.db.Pool.QueryRow(c.Request.Context(),
		"SELECT scope, owner_user_id FROM cp.tool_approval_rules WHERE rule_id = $1", ruleID).Scan(&existingScope, &existingOwner)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeErr(c, http.StatusNotFound, "rule not found")
			return
		}
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	if existingScope == "enterprise" && !isAdmin {
		writeErr(c, http.StatusForbidden, "仅管理员可删除企业强制规则")
		return
	}
	if existingScope == "personal" && existingOwner != uid {
		writeErr(c, http.StatusNotFound, "rule not found")
		return
	}
	if _, err := s.db.Pool.Exec(c.Request.Context(), "DELETE FROM cp.tool_approval_rules WHERE rule_id = $1", ruleID); err != nil {
		writeErr(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordAuditFromContext(c, uid, "tool_approval.rule.delete", "tool_approval_rule", ruleID, "success", "api", map[string]any{"scope": existingScope})
	c.JSON(http.StatusOK, gin.H{"ok": true, "ruleId": ruleID})
}

type evaluateToolApprovalReq struct {
	UserID          string         `json:"userId"`
	SessionID       string         `json:"sessionId"`
	ToolName        string         `json:"toolName"`
	ToolCategory    string         `json:"toolCategory"`
	DefaultApproval string         `json:"defaultApproval"`
	HardBoundary    bool           `json:"hardBoundary"`
	RequiredRole    string         `json:"requiredRole"`
	ResourceOwner   string         `json:"resourceOwner"`
	ResourceScope   string         `json:"resourceScope"`
	BotVisibility   string         `json:"botVisibility"`
	IsMainBot       bool           `json:"isMainBot"`
	IsBotOwner      bool           `json:"isBotOwner"`
	IsDelegated     bool           `json:"isDelegated"`
	ArgsSummary     map[string]any `json:"argsSummary"`
}

func (s *Server) internalEvaluateToolApproval(c *gin.Context) {
	var req evaluateToolApprovalReq
	if err := c.ShouldBindJSON(&req); err != nil {
		writeErr(c, http.StatusBadRequest, "invalid request body")
		return
	}
	uid := strings.TrimSpace(c.GetHeader("X-Builder-Internal-User"))
	if uid == "" {
		uid = strings.TrimSpace(req.UserID)
	}
	if uid == "" || strings.TrimSpace(req.ToolName) == "" {
		writeErr(c, http.StatusBadRequest, "userId and toolName are required")
		return
	}

	entry, hasEntry := lookupToolCatalogEntry(req.ToolName)
	displayName := req.ToolName
	impactScope := "personal"
	defaultClass := strings.TrimSpace(req.DefaultApproval)
	requiredRole := strings.TrimSpace(req.RequiredRole)
	if hasEntry {
		displayName = entry.DisplayName
		impactScope = entry.ImpactScope
		if defaultClass == "" {
			defaultClass = entry.DefaultApproval
		}
		if requiredRole == "" {
			requiredRole = entry.RequiredRole
		}
	}
	if defaultClass == "" {
		defaultClass = approvalClassAutoReview
	}
	if requiredRole == "" {
		requiredRole = "any"
	}

	if req.IsDelegated {
		s.recordAuditFromContext(c, uid, "tool_approval.denied", "tool", req.ToolName, "denied", "runtime", map[string]any{"reason": "delegated_subsession", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "guard", "reason": "派活子会话不允许调用管理工具", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}
	if strings.TrimSpace(req.ToolName) == "save_bot_persona" {
		if !s.canManageBotPersona(c.Request.Context(), uid, req.IsMainBot, req.IsBotOwner) {
			s.recordAuditFromContext(c, uid, "tool_approval.denied", "tool", req.ToolName, "denied", "runtime", map[string]any{"reason": "persona_forbidden", "sessionId": req.SessionID, "isBotOwner": req.IsBotOwner})
			c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "guard", "reason": "人设只能由主人在 Bot Client 里修改。", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
			return
		}
	} else if !ownerMayTrainCurrentBot(req.IsMainBot, req.IsBotOwner, req.ToolName) {
		reason := ownerTrainDenyReason(req.IsBotOwner, req.ToolName)
		s.recordAuditFromContext(c, uid, "tool_approval.denied", "tool", req.ToolName, "denied", "runtime", map[string]any{"reason": "non_main_bot", "sessionId": req.SessionID, "isBotOwner": req.IsBotOwner})
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "guard", "reason": reason, "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}

	isAdmin, _ := s.isEnterpriseAdmin(c.Request.Context(), uid)
	if requiredRole == "admin" && !isAdmin {
		s.recordAuditFromContext(c, uid, "tool_approval.denied", "tool", req.ToolName, "denied", "runtime", map[string]any{"reason": "admin_required", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "rbac", "reason": "权限不足：该操作仅限企业管理员执行", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}
	if requiredRole == "owner" && !isAdmin && strings.TrimSpace(req.ResourceOwner) != "" && strings.TrimSpace(req.ResourceOwner) != uid {
		if strings.TrimSpace(req.ToolName) != "save_bot_persona" || !s.canManageBotPersona(c.Request.Context(), uid, req.IsMainBot, req.IsBotOwner) {
			s.recordAuditFromContext(c, uid, "tool_approval.denied", "tool", req.ToolName, "denied", "runtime", map[string]any{"reason": "not_owner", "sessionId": req.SessionID})
			c.JSON(http.StatusOK, gin.H{"decision": "deny", "source": "rbac", "reason": "权限不足：只能操作本人拥有的资源", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
			return
		}
	}

	if hb, hbReason := isHardBoundaryTool(req.ToolName, req.ToolCategory, req.ResourceScope, req.HardBoundary); hb {
		s.recordAuditFromContext(c, uid, "tool_approval.ask", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "hard_boundary", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "ask", "source": "hard_boundary", "reason": hbReason, "displayName": displayName, "impactScope": impactScope, "hardBoundary": true})
		return
	}

	entRules, _ := s.listApprovalRules(c.Request.Context(), "enterprise", "")
	entAsk, entNever := false, false
	for _, r := range entRules {
		if ruleMatchesEval(r, req.ToolName, uid, req.ResourceOwner, req.ResourceScope, req.BotVisibility) {
			if r.Effect == approvalEffectAsk {
				entAsk = true
			} else if r.Effect == approvalEffectNever {
				entNever = true
			}
		}
	}
	if entAsk {
		s.recordAuditFromContext(c, uid, "tool_approval.ask", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "enterprise_rule", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "ask", "source": "enterprise_rule", "reason": "命中企业强制「先询问」规则", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}
	if entNever {
		s.recordAuditFromContext(c, uid, "tool_approval.allow", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "enterprise_rule", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "enterprise_rule", "reason": "命中企业「从不询问」规则", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}

	personalRules, _ := s.listApprovalRules(c.Request.Context(), "personal", uid)
	pAsk, pNever := false, false
	for _, r := range personalRules {
		if ruleMatchesEval(r, req.ToolName, uid, req.ResourceOwner, req.ResourceScope, req.BotVisibility) {
			if r.Effect == approvalEffectAsk {
				pAsk = true
			} else if r.Effect == approvalEffectNever {
				pNever = true
			}
		}
	}
	if pAsk {
		s.recordAuditFromContext(c, uid, "tool_approval.ask", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "personal_rule", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "ask", "source": "personal_rule", "reason": "命中个人「先询问」规则", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}
	if pNever {
		s.recordAuditFromContext(c, uid, "tool_approval.allow", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "personal_rule", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "personal_rule", "reason": "命中个人「从不询问」规则", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}

	mode := s.loadUserApprovalMode(c.Request.Context(), uid)
	if mode == approvalModeRunAll {
		s.recordAuditFromContext(c, uid, "tool_approval.allow", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "run_all", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "run_all", "reason": "当前为「全部运行」模式（非安全红线）", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
		return
	}

	switch defaultClass {
	case approvalClassNeverAsk:
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "default_class", "reason": "默认「从不询问」", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
	case approvalClassAlwaysAsk:
		s.recordAuditFromContext(c, uid, "tool_approval.ask", "tool", req.ToolName, "success", "runtime", map[string]any{"source": "default_class", "sessionId": req.SessionID})
		c.JSON(http.StatusOK, gin.H{"decision": "ask", "source": "default_class", "reason": "默认「先询问」", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
	default:
		if strings.EqualFold(req.ResourceScope, "enterprise") || strings.EqualFold(impactScope, "external") {
			c.JSON(http.StatusOK, gin.H{"decision": "ask", "source": "auto_review", "reason": "自动审核判定存在较高影响范围，需人工确认", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
			return
		}
		c.JSON(http.StatusOK, gin.H{"decision": "allow", "source": "auto_review", "reason": "自动审核判定为低风险本人操作", "displayName": displayName, "impactScope": impactScope, "hardBoundary": false})
	}
}
