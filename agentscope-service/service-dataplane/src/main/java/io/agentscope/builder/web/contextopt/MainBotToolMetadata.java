package io.agentscope.builder.web.contextopt;

import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.Set;

/**
 * Immutable metadata registry for main-Bot management & page-action tools.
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
