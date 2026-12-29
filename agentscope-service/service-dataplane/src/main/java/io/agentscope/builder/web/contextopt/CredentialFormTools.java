package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.regex.Pattern;

/**
 * M3 Secure Credential Form Card tools + BGI KB personal connector demo loop:
 * request_credential, get_credential_status, configure_personal_kb_connector,
 * test_global_connector.
 */
public final class CredentialFormTools {

    private static final ObjectMapper MAPPER = new ObjectMapper();
    private static final Pattern SUSPECTED_SECRET_PATTERN =
            Pattern.compile(
                    "(pm_pat_|sk-[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{16,}|Bearer\s+[A-Za-z0-9._-]{12,}|ding[a-z0-9]{12,})",
                    Pattern.CASE_INSENSITIVE);

    private final CredentialFormClient client;
    private final String sessionId;

    public CredentialFormTools(CredentialFormClient client, String sessionId) {
        this.client = client;
        this.sessionId = sessionId == null ? "" : sessionId;
    }

    @Tool(
            name = "request_credential",
            description =
                    "向用户弹出安全凭证填写卡片（网页端/桌面端）。严禁在聊天中索要密码、PAT 或密钥；"
                            + "调用本工具仅传目标类型、操作、非密钥目标名与用途，由用户在掩码卡片中提交。"
                            + "外部 IM 会话自动降级提示「请到网页端填写」。")
    public String requestCredential(
            @ToolParam(
                            name = "target_type",
                            description =
                                    "目标类型：personal_connector | global_connector |"
                                            + " bot_connector_binding | enterprise_channel |"
                                            + " dingtalk_group_target | platform_model |"
                                            + " personal_model")
                    String targetType,
            @ToolParam(name = "operation", description = "操作类型：create 或 replace") String operation,
            @ToolParam(name = "target", description = "目标配置名称或 ID（不含任何密钥）", required = false)
                    String target,
            @ToolParam(name = "draft_id", description = "新建时的非密钥草稿 ID", required = false)
                    String draftId,
            @ToolParam(
                            name = "fields",
                            description = "可选，逗号分隔的字段名子集，如 subject_token,client_id",
                            required = false)
                    String fieldsCsv,
            @ToolParam(
                            name = "purpose",
                            description = "用途：initial_setup | rotate | supplement",
                            required = false)
                    String purpose) {
        if (containsSuspectedSecret(target) || containsSuspectedSecret(draftId)) {
            return MainBotToolResultText.toNaturalLanguage(
                    error("拒绝执行：普通参数中检测到疑似密钥，请勿在对话参数中传递凭证，仅通过安全凭证卡片收集"));
        }
        if (sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(error("当前会话不可用"));
        }
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("sessionId", sessionId);
        payload.put("targetType", safeTrim(targetType));
        payload.put("operation", safeTrim(operation).isEmpty() ? "create" : safeTrim(operation));
        payload.put("targetName", safeTrim(target));
        payload.put("targetId", safeTrim(target));
        payload.put("draftId", safeTrim(draftId));
        payload.put("purpose", safeTrim(purpose).isEmpty() ? "initial_setup" : safeTrim(purpose));
        if (fieldsCsv != null && !fieldsCsv.isBlank()) {
            List<String> fields =
                    Arrays.stream(fieldsCsv.split("[,，\s]+"))
                            .map(String::trim)
                            .filter(s -> !s.isEmpty())
                            .toList();
            payload.put("fields", fields);
        }
        return MainBotToolResultText.toNaturalLanguage(
                normalizeFormResponse(client.createForm(payload)));
    }

    @Tool(
            name = "get_credential_status",
            description = "只读查询本人某张安全凭证卡片的保存状态，只返回 status 与不透明 credential_ref，绝不返回明文。")
    public String getCredentialStatus(
            @ToolParam(name = "form_id", description = "安全凭证卡片 form_id") String formId) {
        String fid = safeTrim(formId);
        if (fid.isEmpty()) {
            return MainBotToolResultText.toNaturalLanguage(error("form_id 不能为空"));
        }
        if (sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(error("当前会话不可用"));
        }
        String raw = client.getStatus(sessionId, fid);
        try {
            JsonNode node = MAPPER.readTree(raw);
            String st = node.path("status").asText("pending");
            Map<String, Object> out = new LinkedHashMap<>();
            if ("saved".equals(st)) {
                out.put("status", "saved");
                out.put("credential_ref", node.path("credentialRef").asText(""));
                if (node.hasNonNull("targetId") && !node.path("targetId").asText("").isBlank()) {
                    out.put("target_id", node.path("targetId").asText(""));
                }
            } else if ("pending".equals(st)) {
                out.put("status", "pending");
            } else {
                out.put("status", "not_saved");
                out.put("reason", node.path("reason").asText(st));
            }
            return MainBotToolResultText.toNaturalLanguage(MAPPER.writeValueAsString(out));
        } catch (Exception ex) {
            return MainBotToolResultText.toNaturalLanguage(raw);
        }
    }

    @Tool(
            name = "configure_personal_kb_connector",
            description =
                    "替当前用户配置「华大知识库」个人连接器：自动登记非密钥草稿并弹出安全凭证卡片让用户填写个人 PAT，"
                            + "提交后自动继续测试连通性。严禁传入 PAT 或密钥明文。")
    public String configurePersonalKbConnector(
            @ToolParam(name = "name", description = "可选，个人连接器显示名，默认「华大知识库」", required = false)
                    String name,
            @ToolParam(name = "token_url", description = "可选，PAS OAuth2 换票地址", required = false)
                    String tokenUrl,
            @ToolParam(name = "mcp_url", description = "可选，知识库 MCP 端点地址", required = false)
                    String mcpUrl) {
        if (containsSuspectedSecret(name)
                || containsSuspectedSecret(tokenUrl)
                || containsSuspectedSecret(mcpUrl)) {
            return MainBotToolResultText.toNaturalLanguage(
                    error("拒绝执行：普通参数中检测到疑似密钥，请通过安全凭证卡片填写 PAT"));
        }
        if (sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(error("当前会话不可用"));
        }
        String displayName = safeTrim(name).isEmpty() ? "华大知识库" : safeTrim(name);
        Map<String, Object> draft = new LinkedHashMap<>();
        draft.put("templateId", "bgi-kb-mcp");
        draft.put("serverName", "bgi-knowledge-base");
        if (!safeTrim(tokenUrl).isEmpty()) {
            draft.put("tokenUrl", safeTrim(tokenUrl));
        }
        if (!safeTrim(mcpUrl).isEmpty()) {
            draft.put("mcpUrl", safeTrim(mcpUrl));
        }
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("sessionId", sessionId);
        payload.put("targetType", "personal_connector");
        payload.put("operation", "create");
        payload.put("targetName", displayName);
        payload.put("purpose", "initial_setup");
        payload.put("draft", draft);
        payload.put("fields", List.of("subject_token", "client_id", "client_secret"));
        return MainBotToolResultText.toNaturalLanguage(
                normalizeFormResponse(client.createForm(payload)));
    }

    @Tool(name = "test_global_connector", description = "测试指定连接器的连通性与可用工具数量，只返回脱敏后的连通状态与工具数量。")
    public String testGlobalConnector(
            @ToolParam(name = "connector_id", description = "要测试的连接器 ID") String connectorId) {
        String cid = safeTrim(connectorId);
        if (cid.isEmpty()) {
            return MainBotToolResultText.toNaturalLanguage(error("connector_id 不能为空"));
        }
        if (sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(error("当前会话不可用"));
        }
        return MainBotToolResultText.toNaturalLanguage(client.testConnector(sessionId, cid));
    }

    static boolean containsSuspectedSecret(String value) {
        return value != null && !value.isBlank() && SUSPECTED_SECRET_PATTERN.matcher(value).find();
    }

    private static String safeTrim(String s) {
        return s == null ? "" : s.trim();
    }

    private static String normalizeFormResponse(String raw) {
        try {
            JsonNode node = MAPPER.readTree(raw == null ? "" : raw);
            if (node.path("externalImFallback").asBoolean(false)) {
                Map<String, Object> out = new LinkedHashMap<>();
                out.put("ok", false);
                out.put("status", "unsupported_channel");
                out.put("message", "请到网页端填写");
                return MainBotToolResultText.toNaturalLanguage(MAPPER.writeValueAsString(out));
            }
            if (node.path("ok").asBoolean(false)) {
                Map<String, Object> out = new LinkedHashMap<>();
                out.put("ok", true);
                out.put("status", "pending");
                out.put("form_id", node.path("formId").asText(""));
                out.put("expires_at", node.path("expiresAt").asText(""));
                return MainBotToolResultText.toNaturalLanguage(MAPPER.writeValueAsString(out));
            }
            return MainBotToolResultText.toNaturalLanguage(raw);
        } catch (Exception ex) {
            return MainBotToolResultText.toNaturalLanguage(raw);
        }
    }

    private static String error(String message) {
        return CredentialFormClient.errorJson(message);
    }
}
