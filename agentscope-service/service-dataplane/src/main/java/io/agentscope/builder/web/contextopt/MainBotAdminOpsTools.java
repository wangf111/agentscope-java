package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Categories F (Skills, 1), G (Members &amp; Roles, 2), H (Quota &amp; Audit, 6), I (Desktop Releases, 2) = 11 tools.
 */
public final class MainBotAdminOpsTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotAdminOpsTools(MainBotToolClient client, String sessionId) {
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

    // F: Skills (1)
    @Tool(name = "list_bot_skills", description = "查看指定 Bot 已挂载的技能（Skills）列表。")
    public String listBotSkills(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("list_bot_skills", "bot", bot);
    }

    // G: Members & Roles (2)
    @Tool(name = "list_enterprise_members", description = "管理员查看企业成员列表及其角色分配。")
    public String listEnterpriseMembers(
            @ToolParam(name = "query", description = "可选，按用户名或姓名筛选", required = false)
                    String query) {
        return call("list_enterprise_members", "query", query == null ? "" : query);
    }

    @Tool(name = "set_member_roles", description = "管理员修改指定企业成员的角色（硬边界权限变更操作，必须经用户确认）。")
    public String setMemberRoles(
            @ToolParam(name = "user", description = "成员用户名或 user_id") String user,
            @ToolParam(
                            name = "roles",
                            description = "逗号分隔角色列表：admin | bot_admin | reviewer | member")
                    String roles) {
        return call("set_member_roles", "user", user, "roles", roles);
    }

    // H: Quota & Audit (6)
    @Tool(name = "get_quota_status", description = "查看当前用户或指定 Bot 的额度/配额使用状态。")
    public String getQuotaStatus(
            @ToolParam(name = "bot", description = "可选，Bot 名称或 ID", required = false) String bot) {
        return call("get_quota_status", "bot", bot);
    }

    @Tool(name = "list_quota_rules", description = "管理员查看企业配额规则列表。")
    public String listQuotaRules() {
        return call("list_quota_rules");
    }

    @Tool(name = "save_quota_rule", description = "管理员新增或更新企业配额规则（需用户确认）。")
    public String saveQuotaRule(
            @ToolParam(name = "id", description = "可选，更新时传已有规则 ID", required = false) String id,
            @ToolParam(name = "name", description = "规则名称") String name,
            @ToolParam(name = "scope", description = "作用范围：tenant | user | bot") String scope,
            @ToolParam(name = "daily_token_limit", description = "日 Token 上限", required = false)
                    Long dailyTokenLimit,
            @ToolParam(name = "monthly_token_limit", description = "月 Token 上限", required = false)
                    Long monthlyTokenLimit) {
        return call(
                "save_quota_rule",
                "id",
                id,
                "name",
                name,
                "scope",
                scope,
                "daily_token_limit",
                dailyTokenLimit,
                "monthly_token_limit",
                monthlyTokenLimit);
    }

    @Tool(name = "set_quota_rule_enabled", description = "管理员启用或停用指定配额规则（需用户确认）。")
    public String setQuotaRuleEnabled(
            @ToolParam(name = "rule", description = "规则名称或 ID") String rule,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_quota_rule_enabled", "rule", rule, "enabled", enabled);
    }

    @Tool(name = "delete_quota_rule", description = "管理员删除指定企业配额规则（硬边界删除操作，需确认）。")
    public String deleteQuotaRule(@ToolParam(name = "rule", description = "规则名称或 ID") String rule) {
        return call("delete_quota_rule", "rule", rule);
    }

    @Tool(name = "list_audit_logs", description = "管理员查询企业操作审计日志（最多返回最近 20 条）。")
    public String listAuditLogs(
            @ToolParam(name = "limit", description = "返回条数，默认 20", required = false) Integer limit,
            @ToolParam(name = "action", description = "可选，按动作关键词过滤", required = false)
                    String action) {
        return call(
                "list_audit_logs",
                "limit",
                limit == null ? 20 : Math.min(20, Math.max(1, limit)),
                "action",
                action);
    }

    // I: Desktop Releases (2)
    @Tool(name = "list_desktop_releases", description = "管理员查看桌面客户端已发布版本列表。")
    public String listDesktopReleases() {
        return call("list_desktop_releases");
    }

    @Tool(name = "delete_desktop_release", description = "管理员删除指定历史桌面客户端版本（硬边界删除操作，需确认；当前最新版本受保护）。")
    public String deleteDesktopRelease(
            @ToolParam(name = "version", description = "要删除的版本号，如 0.2.0") String version) {
        return call("delete_desktop_release", "version", version);
    }
}
