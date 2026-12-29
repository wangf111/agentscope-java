package io.agentscope.builder.web.contextopt;

import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Category D: Model configuration tools (14 tools).
 * API keys are never accepted in tool arguments; use request_credential masked form cards.
 */
public final class MainBotModelTools {

    private final MainBotToolClient client;
    private final String sessionId;

    public MainBotModelTools(MainBotToolClient client, String sessionId) {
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

    @Tool(name = "get_conversation_model", description = "查看当前会话（或指定 Bot 会话）正在使用的模型配置。")
    public String getConversationModel(
            @ToolParam(name = "bot", description = "可选，Bot 名称或 ID，默认当前主 Bot", required = false)
                    String bot) {
        return call("get_conversation_model", "bot", bot);
    }

    @Tool(name = "set_conversation_model", description = "切换当前会话（或指定 Bot 会话）使用的平台模型或个人模型。")
    public String setConversationModel(
            @ToolParam(name = "model", description = "模型名称或 ID") String model,
            @ToolParam(
                            name = "scope",
                            description = "可选：platform | personal，默认自动匹配",
                            required = false)
                    String scope,
            @ToolParam(name = "bot", description = "可选，Bot 名称或 ID，默认当前主 Bot", required = false)
                    String bot) {
        return call("set_conversation_model", "model", model, "scope", scope, "bot", bot);
    }

    @Tool(name = "reset_conversation_model", description = "将当前会话恢复为默认模型（清除会话级模型覆盖）。")
    public String resetConversationModel(
            @ToolParam(name = "bot", description = "可选，Bot 名称或 ID，默认当前主 Bot", required = false)
                    String bot) {
        return call("reset_conversation_model", "bot", bot);
    }

    @Tool(name = "list_platform_models", description = "列出平台可用的企业模型列表。")
    public String listPlatformModels(
            @ToolParam(name = "include_disabled", description = "是否包含已停用模型（仅管理员）", required = false)
                    Boolean includeDisabled) {
        return call("list_platform_models", "include_disabled", includeDisabled);
    }

    @Tool(
            name = "save_platform_model",
            description = "管理员创建或更新平台模型的非密钥参数（API Key 须走 request_credential）。")
    public String savePlatformModel(
            @ToolParam(name = "id", description = "可选，更新时传已有模型 ID", required = false) String id,
            @ToolParam(name = "name", description = "模型展示名称") String name,
            @ToolParam(name = "model_id", description = "上游模型标识，如 deepseek-chat / qwen-max")
                    String modelId,
            @ToolParam(
                            name = "provider",
                            description = "提供方，如 openai / dashscope",
                            required = false)
                    String provider,
            @ToolParam(name = "base_url", description = "API Base URL", required = false)
                    String baseUrl) {
        return call(
                "save_platform_model",
                "id",
                id,
                "name",
                name,
                "model_id",
                modelId,
                "provider",
                provider,
                "base_url",
                baseUrl);
    }

    @Tool(name = "set_platform_model_enabled", description = "管理员启用或停用指定平台模型。")
    public String setPlatformModelEnabled(
            @ToolParam(name = "model", description = "平台模型名称或 ID") String model,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_platform_model_enabled", "model", model, "enabled", enabled);
    }

    @Tool(name = "set_default_platform_model", description = "管理员将指定平台模型设为全平台默认模型。")
    public String setDefaultPlatformModel(
            @ToolParam(name = "model", description = "平台模型名称或 ID") String model) {
        return call("set_default_platform_model", "model", model);
    }

    @Tool(name = "delete_platform_model", description = "管理员删除指定平台模型（硬边界删除操作，需确认）。")
    public String deletePlatformModel(
            @ToolParam(name = "model", description = "平台模型名称或 ID") String model) {
        return call("delete_platform_model", "model", model);
    }

    @Tool(name = "list_personal_models", description = "列出当前用户的个人自定义模型列表。")
    public String listPersonalModels() {
        return call("list_personal_models");
    }

    @Tool(
            name = "save_personal_model",
            description = "创建或更新当前用户的个人模型非密钥参数（API Key 须走 request_credential）。")
    public String savePersonalModel(
            @ToolParam(name = "id", description = "可选，更新时传已有模型 ID", required = false) String id,
            @ToolParam(name = "name", description = "模型展示名称") String name,
            @ToolParam(name = "model_id", description = "上游模型标识") String modelId,
            @ToolParam(name = "provider", description = "提供方", required = false) String provider,
            @ToolParam(name = "base_url", description = "API Base URL", required = false)
                    String baseUrl) {
        return call(
                "save_personal_model",
                "id",
                id,
                "name",
                name,
                "model_id",
                modelId,
                "provider",
                provider,
                "base_url",
                baseUrl);
    }

    @Tool(name = "set_personal_model_enabled", description = "启用或停用当前用户的某条个人模型。")
    public String setPersonalModelEnabled(
            @ToolParam(name = "model", description = "个人模型名称或 ID") String model,
            @ToolParam(name = "enabled", description = "true 启用，false 停用") Boolean enabled) {
        return call("set_personal_model_enabled", "model", model, "enabled", enabled);
    }

    @Tool(name = "delete_personal_model", description = "删除当前用户的某条个人模型（硬边界删除操作，需确认）。")
    public String deletePersonalModel(
            @ToolParam(name = "model", description = "个人模型名称或 ID") String model) {
        return call("delete_personal_model", "model", model);
    }

    @Tool(
            name = "get_bot_model_config",
            description = "查看指定 Bot 的默认模型与生成参数（如 temperature、max_tokens）。")
    public String getBotModelConfig(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot) {
        return call("get_bot_model_config", "bot", bot);
    }

    @Tool(
            name = "set_bot_model_config",
            description = "更新指定 Bot 的默认模型或生成参数（temperature / max_tokens / history_rounds）。")
    public String setBotModelConfig(
            @ToolParam(name = "bot", description = "Bot 名称或 ID", required = false) String bot,
            @ToolParam(name = "model", description = "可选，模型名称或 ID", required = false) String model,
            @ToolParam(name = "temperature", description = "可选，温度 0.0-2.0", required = false)
                    Double temperature,
            @ToolParam(name = "max_tokens", description = "可选，最大输出 token 数", required = false)
                    Integer maxTokens,
            @ToolParam(name = "history_rounds", description = "可选，上下文轮数", required = false)
                    Integer historyRounds) {
        return call(
                "set_bot_model_config",
                "bot",
                bot,
                "model",
                model,
                "temperature",
                temperature,
                "max_tokens",
                maxTokens,
                "history_rounds",
                historyRounds);
    }
}
