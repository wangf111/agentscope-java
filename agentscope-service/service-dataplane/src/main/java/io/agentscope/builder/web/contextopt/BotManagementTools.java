package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.core.tool.Tool;
import io.agentscope.core.tool.ToolParam;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Incremental conversational bot-creation tool. The adapter resolves the human owner from the
 * session and enforces private ownership plus the nested-delegation guard.
 */
public final class BotManagementTools {

    public static final String TOOL_NAME = "create_bot";
    static final int MAX_NAME_CHARS = 64;
    static final int MAX_DESCRIPTION_CHARS = 500;
    static final int MAX_SYSTEM_PROMPT_CHARS = 8000;

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @FunctionalInterface
    interface Creator {
        String create(String sessionId, String name, String description, String systemPrompt);
    }

    private final String sessionId;
    private final Creator creator;

    public BotManagementTools(BotManagementClient client, String sessionId) {
        this(sessionId, client::createBot);
    }

    BotManagementTools(String sessionId, Creator creator) {
        this.sessionId = sessionId == null ? "" : sessionId;
        this.creator = creator;
    }

    @Tool(
            name = TOOL_NAME,
            description =
                    "替当前用户创建一个新的 Bot（仅本人可见）。当用户要求新建/创建一个 Bot 时直接调用。"
                            + "name 必填（1-64 字符），description 与 system_prompt 选填。"
                            + "成功返回新 Bot 的 id、name、description。")
    public String createBot(
            @ToolParam(name = "name", description = "新 Bot 的名称，1-64 个字符") String name,
            @ToolParam(name = "description", description = "可选，新 Bot 的简介", required = false)
                    String description,
            @ToolParam(
                            name = "system_prompt",
                            description = "可选，新 Bot 的系统提示词/角色设定",
                            required = false)
                    String systemPrompt) {
        String trimmedName = name == null ? "" : name.trim();
        if (trimmedName.isEmpty()) {
            return MainBotToolResultText.toNaturalLanguage(error("Bot 名称不能为空"));
        }
        if (trimmedName.length() > MAX_NAME_CHARS) {
            return MainBotToolResultText.toNaturalLanguage(
                    error("Bot 名称过长，最多 " + MAX_NAME_CHARS + " 个字符"));
        }
        String desc = description == null ? "" : description.trim();
        if (desc.length() > MAX_DESCRIPTION_CHARS) {
            return MainBotToolResultText.toNaturalLanguage(
                    error("Bot 简介过长，最多 " + MAX_DESCRIPTION_CHARS + " 个字符"));
        }
        String prompt = systemPrompt == null ? "" : systemPrompt.trim();
        if (prompt.length() > MAX_SYSTEM_PROMPT_CHARS) {
            return MainBotToolResultText.toNaturalLanguage(
                    error("system_prompt 过长，最多 " + MAX_SYSTEM_PROMPT_CHARS + " 个字符"));
        }
        if (sessionId.isBlank()) {
            return MainBotToolResultText.toNaturalLanguage(error("当前会话不可用，无法创建 Bot"));
        }
        String raw = creator.create(sessionId, trimmedName, desc, prompt);
        return MainBotToolResultText.toNaturalLanguage(normalize(raw, trimmedName, desc));
    }

    private static String normalize(String raw, String name, String description) {
        try {
            JsonNode node = MAPPER.readTree(raw == null ? "" : raw);
            if (node != null && node.isObject()) {
                if (node.path("ok").asBoolean(false)) {
                    JsonNode bot = node.path("bot");
                    Map<String, Object> botOut = new LinkedHashMap<>();
                    botOut.put("id", bot.path("id").asText(""));
                    botOut.put("name", bot.path("name").asText(name));
                    botOut.put("description", bot.path("description").asText(description));
                    Map<String, Object> out = new LinkedHashMap<>();
                    out.put("ok", true);
                    out.put("bot", botOut);
                    String summary =
                            MainBotToolResultText.toNaturalLanguage(MAPPER.writeValueAsString(out));
                    String botId = bot.path("id").asText("").trim();
                    if (botId.isEmpty()) {
                        return summary;
                    }
                    // 附上新 Bot id，供后续 update_bot_rules / 参考资料 / 连接器工具精确定位，
                    // 也供前端在对话中渲染「打开新 Bot」按钮。
                    String base =
                            summary.endsWith("。")
                                    ? summary.substring(0, summary.length() - 1)
                                    : summary;
                    return base + "，Bot id：" + botId + "。";
                }
                String message = node.path("error").asText("");
                if (message.isBlank()) {
                    message = node.path("detail").asText("");
                }
                return MainBotToolResultText.toNaturalLanguage(
                        error(message.isBlank() ? "创建 Bot 失败" : message));
            }
        } catch (Exception ignored) {
            // fall through to generic error
        }
        return MainBotToolResultText.toNaturalLanguage(error("创建 Bot 失败：返回结果无法解析"));
    }

    static String error(String message) {
        try {
            Map<String, Object> out = new LinkedHashMap<>();
            out.put("ok", false);
            out.put("error", message);
            return MainBotToolResultText.toNaturalLanguage(MAPPER.writeValueAsString(out));
        } catch (Exception ex) {
            return MainBotToolResultText.toNaturalLanguage(
                    "{\"ok\":false,\"error\":\"创建 Bot 失败\"}");
        }
    }
}
