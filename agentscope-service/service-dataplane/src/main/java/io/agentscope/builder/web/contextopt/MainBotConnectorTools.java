package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category B: Connector tools (28 tools; combined with test_global_connector = 29 total).
 * All secret values must be collected via request_credential (masked form card).
 */
public final class MainBotConnectorTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotConnectorTools(MainBotToolClient client, String sessionId) {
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

    @Tool(name = "list_connector_templates", description = "浏览或搜索连接器市场模板列表。")
    public String listConnectorTemplates(
            @ToolParam(name = "query", description = "可选搜索关键词", required = false) String query,
            @ToolParam(
                            name = "include_unpublished",
                            description = "是否包含未发布模板（仅管理员）",
                            required = false)
                    Boolean includeUnpublished) {
        return call(
                "list_connector_templates",
                "query",
                query,
                "include_unpublished",
                includeUnpublished);
    }

    @Tool(name = "get_connector_template", description = "查看指定连接器模板的详细信息。")
    public String getConnectorTemplate(
            @ToolParam(name = "template", description = "模板名称或 ID") String template) {
        return call("get_connector_template", "template", template);
    }

    @Tool(name = "publish_connector_template", description = "管理员发布新的连接器模板（不含明文密钥）。")
    public String publishConnectorTemplate(
            @ToolParam(name = "name", description = "模板名称") String name,
            @ToolParam(name = "endpoint", description = "MCP 服务地址") String endpoint,
            @ToolParam(
                            name = "category",
                            description = "分类，如 knowledge/productivity",
                            required = false)
                    String category,
            @ToolParam(name = "description", description = "模板说明", required = false)
                    String description) {
        return call(
                "publish_connector_template",
                "name",
                name,
                "endpoint",
                endpoint,
                "category",
                category,
                "description",
                description);
    }

    @Tool(name = "set_connector_template_published", description = "管理员上架或下架指定连接器模板。")
    public String setConnectorTemplatePublished(
            @ToolParam(name = "template", description = "模板名称或 ID") String template,
            @ToolParam(name = "published", description = "true 上架，false 下架") Boolean published) {
        return call(
                "set_connector_template_published", "template", template, "published", published);
    }

    @Tool(name = "delete_connector_template", description = "管理员删除指定连接器模板（硬边界删除操作，需确认）。")
    public String deleteConnectorTemplate(
            @ToolParam(name = "template", description = "模板名称或 ID") String template) {
        return call("delete_connector_template", "template", template);
    }

    @Tool(name = "list_global_connectors", description = "列出当前可见的企业公共连接器和/或个人连接器。")
    public String listGlobalConnectors(
            @ToolParam(name = "scope", description = "all | org | personal", required = false)
                    String scope) {
        return call("list_global_connectors", "scope", scope == null ? "all" : scope);
    }

    @Tool(
            name = "create_global_connector",
            description = "管理员创建企业公共连接器（非密钥参数；需要填写密钥时请继续调用 request_credential 弹卡片）。")
    public String createGlobalConnector(
            @ToolParam(name = "name", description = "连接器名称") String name,
            @ToolParam(name = "template", description = "模板名称或 ID", required = false)
                    String template,
            @ToolParam(name = "endpoint", description = "MCP 地址", required = false)
                    String endpoint) {
        return call(
                "create_global_connector",
                "name",
                name,
                "template",
                template,
                "endpoint",
                endpoint);
    }

    @Tool(
            name = "create_personal_connector",
            description = "创建当前用户的个人连接器（非密钥参数；如需填写 PAT/密钥请调用 request_credential 弹安全凭证卡片）。")
    public String createPersonalConnector(
            @ToolParam(name = "name", description = "连接器名称") String name,
            @ToolParam(name = "template", description = "模板名称或 ID", required = false)
                    String template,
            @ToolParam(name = "endpoint", description = "MCP 地址", required = false)
                    String endpoint) {
        return call(
                "create_personal_connector",
                "name",
                name,
                "template",
                template,
                "endpoint",
                endpoint);
    }

    @Tool(name = "update_global_connector", description = "管理员更新企业公共连接器的非密钥配置。")
    public String updateGlobalConnector(
            @ToolParam(name = "connector", description = "连接器名称或 ID") String connector,
            @ToolParam(name = "name", description = "新名称", required = false) String name,
            @ToolParam(name = "endpoint", description = "新地址", required = false) String endpoint) {
        return call(
                "update_global_connector",
                "connector",
                connector,
                "name",
                name,
                "endpoint",
                endpoint);
    }

    @Tool(
            name = "update_personal_connector",
            description = "更新个人连接器的非密钥配置（改 PAT 请走 request_credential）。")
    public String updatePersonalConnector(
            @ToolParam(name = "connector", description = "连接器名称或 ID") String connector,
            @ToolParam(name = "name", description = "新名称", required = false) String name,
            @ToolParam(name = "endpoint", description = "新地址", required = false) String endpoint) {
        return call(
                "update_personal_connector",
                "connector",
                connector,
                "name",
                name,
                "endpoint",
                endpoint);
    }

    @Tool(name = "set_global_connector_enabled", description = "启用或停用指定企业公共/个人连接器。")
    public String setGlobalConnectorEnabled(
            @ToolParam(name = "connector", description = "连接器名称或 ID") String connector,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_global_connector_enabled", "connector", connector, "enabled", enabled);
    }

    @Tool(name = "delete_global_connector", description = "删除指定企业公共或个人连接器（硬边界删除操作，需确认）。")
    public String deleteGlobalConnector(
            @ToolParam(name = "connector", description = "连接器名称或 ID") String connector) {
        return call("delete_global_connector", "connector", connector);
    }

    @Tool(name = "get_bot_connector_policy", description = "查看指定 Bot 的连接器继承/白名单策略。")
    public String getBotConnectorPolicy(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("get_bot_connector_policy", "bot", bot);
    }

    @Tool(
            name = "set_bot_connector_allowlist",
            description = "将指定 Bot 的连接器策略设为白名单模式，仅允许使用指定的连接器（支持逗号分隔名称或 ID）。")
    public String setBotConnectorAllowlist(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot,
            @ToolParam(name = "connectors", description = "逗号分隔的允许连接器名称或 ID 列表")
                    String connectors) {
        return call("set_bot_connector_allowlist", "bot", bot, "connectors", connectors);
    }

    @Tool(
            name = "reset_bot_connector_policy",
            description = "将指定 Bot 的连接器策略恢复为默认继承全部（inherit_all）。")
    public String resetBotConnectorPolicy(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("reset_bot_connector_policy", "bot", bot);
    }

    @Tool(name = "list_bot_connectors", description = "查看指定 Bot 实际生效的连接器列表与绑定配置。")
    public String listBotConnectors(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("list_bot_connectors", "bot", bot);
    }

    @Tool(name = "add_bot_connector_binding", description = "为指定 Bot 添加专属连接器绑定（非密钥参数）。")
    public String addBotConnectorBinding(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "template", description = "模板名称或 ID") String template,
            @ToolParam(name = "server_name", description = "可选服务名称", required = false)
                    String serverName) {
        return call(
                "add_bot_connector_binding",
                "bot",
                bot,
                "template",
                template,
                "server_name",
                serverName);
    }

    @Tool(name = "set_bot_connector_binding_enabled", description = "启用或停用指定 Bot 的某条专属连接器绑定。")
    public String setBotConnectorBindingEnabled(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "binding_id", description = "绑定 ID") String bindingId,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call(
                "set_bot_connector_binding_enabled",
                "bot",
                bot,
                "binding_id",
                bindingId,
                "enabled",
                enabled);
    }

    @Tool(name = "update_bot_connector_binding", description = "更新指定 Bot 专属连接器绑定的非密钥参数。")
    public String updateBotConnectorBinding(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "binding_id", description = "绑定 ID") String bindingId,
            @ToolParam(name = "server_name", description = "新服务名称", required = false)
                    String serverName) {
        return call(
                "update_bot_connector_binding",
                "bot",
                bot,
                "binding_id",
                bindingId,
                "server_name",
                serverName);
    }

    @Tool(name = "remove_bot_connector_binding", description = "移除指定 Bot 的专属连接器绑定（硬边界删除操作，需确认）。")
    public String removeBotConnectorBinding(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "binding_id", description = "绑定 ID") String bindingId) {
        return call("remove_bot_connector_binding", "bot", bot, "binding_id", bindingId);
    }

    @Tool(name = "list_bot_manual_mcp", description = "查看指定 Bot 的手动 MCP 服务器配置列表（凭证已脱敏）。")
    public String listBotManualMcp(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("list_bot_manual_mcp", "bot", bot);
    }

    @Tool(name = "save_bot_manual_mcp", description = "保存指定 Bot 的手动 MCP 服务器（URL 禁止携带明文 token）。")
    public String saveBotManualMcp(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "name", description = "MCP 名称") String name,
            @ToolParam(name = "url", description = "MCP 地址（不含明文 token）") String url,
            @ToolParam(
                            name = "transport",
                            description = "传输方式：streamable_http | sse",
                            required = false)
                    String transport) {
        return call(
                "save_bot_manual_mcp",
                "bot",
                bot,
                "name",
                name,
                "url",
                url,
                "transport",
                transport);
    }

    @Tool(name = "delete_bot_manual_mcp", description = "删除指定 Bot 的某条手动 MCP 配置（硬边界删除操作，需确认）。")
    public String deleteBotManualMcp(
            @ToolParam(name = "bot", description = "Bot 名称或 ID") String bot,
            @ToolParam(name = "name", description = "要删除的 MCP 名称") String name) {
        return call("delete_bot_manual_mcp", "bot", bot, "name", name);
    }

    @Tool(name = "submit_connector_manifest", description = "向连接器审核工作台提交连接器上架申请（不含明文密钥）。")
    public String submitConnectorManifest(
            @ToolParam(name = "name", description = "连接器名称") String name,
            @ToolParam(name = "endpoint", description = "MCP 地址") String endpoint,
            @ToolParam(name = "description", description = "说明", required = false)
                    String description) {
        return call(
                "submit_connector_manifest",
                "name",
                name,
                "endpoint",
                endpoint,
                "description",
                description);
    }

    @Tool(name = "list_my_connector_submissions", description = "查看我提交的连接器上架申请记录。")
    public String listMyConnectorSubmissions() {
        return call("list_my_connector_submissions");
    }

    @Tool(name = "list_connector_submissions", description = "审核员/管理员查看待审核连接器申请列表。")
    public String listConnectorSubmissions(
            @ToolParam(
                            name = "status",
                            description = "pending | approved | rejected",
                            required = false)
                    String status) {
        return call("list_connector_submissions", "status", status == null ? "pending" : status);
    }

    @Tool(name = "approve_connector_submission", description = "审核员/管理员批准连接器上架申请。")
    public String approveConnectorSubmission(
            @ToolParam(name = "submission_id", description = "申请 ID") String submissionId,
            @ToolParam(name = "review_note", description = "审批备注", required = false)
                    String reviewNote) {
        return call(
                "approve_connector_submission",
                "submission_id",
                submissionId,
                "review_note",
                reviewNote);
    }

    @Tool(name = "reject_connector_submission", description = "审核员/管理员驳回连接器上架申请。")
    public String rejectConnectorSubmission(
            @ToolParam(name = "submission_id", description = "申请 ID") String submissionId,
            @ToolParam(name = "review_note", description = "驳回原因") String reviewNote) {
        return call(
                "reject_connector_submission",
                "submission_id",
                submissionId,
                "review_note",
                reviewNote);
    }
}
