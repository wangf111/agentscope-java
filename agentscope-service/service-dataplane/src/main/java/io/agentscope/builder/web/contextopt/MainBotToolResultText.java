package io.agentscope.builder.web.contextopt;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.Map;

/** 把主 Bot 工具返回的 JSON 转成给模型看的中文摘要，避免对话里露出原始 JSON。 */
public final class MainBotToolResultText {
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private MainBotToolResultText() {}

    public static String toNaturalLanguage(String raw) {
        if (raw == null) {
            return "操作已完成。";
        }
        String text = raw.trim();
        if (text.isEmpty()) {
            return "操作已完成。";
        }
        if (!(text.startsWith("{") || text.startsWith("[") || text.startsWith("\""))) {
            return text;
        }
        try {
            JsonNode node = MAPPER.readTree(text);
            if (node.isTextual()) {
                return toNaturalLanguage(node.asText());
            }
            return summarize(node);
        } catch (Exception ex) {
            return text.startsWith("{") || text.startsWith("[") ? "操作已完成。" : text;
        }
    }

    private static String summarize(JsonNode node) {
        if (node == null || node.isNull()) {
            return "操作已完成。";
        }
        if (node.isArray()) {
            return "共返回 " + node.size() + " 条结果。";
        }
        if (!node.isObject()) {
            return node.asText("操作已完成。");
        }
        if (node.has("ok") && !node.path("ok").asBoolean(true)) {
            String err = firstText(node, "error", "message", "summary");
            return err.isEmpty() ? "操作未执行。" : "操作未执行：" + err;
        }
        if (node.has("error")
                && !node.path("error").asText("").isBlank()
                && !node.path("ok").asBoolean(false)) {
            return "操作未执行：" + node.path("error").asText();
        }
        String summary = firstText(node, "summary", "message", "hint");
        if (!summary.isEmpty() && !looksLikeJson(summary)) {
            return summary;
        }
        if (node.path("tested").asBoolean(false)
                || node.has("testStatus")
                || node.has("testMessage")) {
            boolean ok =
                    node.path("ok").asBoolean(false)
                            || "passed".equals(node.path("testStatus").asText());
            String msg = firstText(node, "testMessage");
            int count = node.path("toolCount").asInt(-1);
            if (ok) {
                return "连通性测试通过"
                        + (msg.isEmpty() ? "" : "，" + msg)
                        + (count >= 0 && !msg.contains("个工具") ? "，可用工具 " + count + " 个" : "")
                        + "。";
            }
            return "连通性测试未通过" + (msg.isEmpty() ? "。" : "：" + msg + "。");
        }
        if ("pending".equals(node.path("status").asText()) && node.has("form_id")) {
            return "已打开安全凭证卡片，请在卡片中填写并提交。凭证卡片编号 " + node.path("form_id").asText() + "。";
        }
        List<String> parts = new ArrayList<>();
        if (node.path("ok").asBoolean(false) || !node.has("ok")) {
            parts.add("操作已完成");
        }
        append(parts, "名称", firstText(node, "name", "model_name"));
        append(parts, "通道", firstText(node, "channel_id"));
        append(parts, "说明", firstText(node, "description"));
        append(parts, "模式", firstText(node, "mode"));
        if (node.has("total")) {
            parts.add("共 " + node.path("total").asInt() + " 条");
        }
        if (node.has("items") && node.get("items").isArray()) {
            parts.add("返回 " + node.get("items").size() + " 条");
        }
        JsonNode bot = node.get("bot");
        if (bot != null && bot.isObject()) {
            append(parts, "Bot", firstText(bot, "name", "id"));
        }
        JsonNode schedule = node.get("schedule");
        if (schedule != null && schedule.isObject()) {
            append(parts, "定时任务", firstText(schedule, "name", "id"));
        }
        if (parts.size() == 1) {
            Iterator<Map.Entry<String, JsonNode>> fields = node.fields();
            while (fields.hasNext() && parts.size() < 6) {
                Map.Entry<String, JsonNode> e = fields.next();
                if ("ok".equals(e.getKey()) || e.getValue().isObject() || e.getValue().isArray()) {
                    continue;
                }
                if (e.getValue().isTextual()
                        && !e.getValue().asText().isBlank()
                        && !looksLikeJson(e.getValue().asText())) {
                    parts.add(e.getKey() + "：" + e.getValue().asText());
                }
            }
        }
        return String.join("，", parts) + "。";
    }

    private static void append(List<String> parts, String label, String value) {
        if (value != null && !value.isBlank()) {
            parts.add(label + " " + value);
        }
    }

    private static String firstText(JsonNode node, String... keys) {
        for (String key : keys) {
            JsonNode v = node.get(key);
            if (v != null && v.isTextual() && !v.asText().isBlank()) {
                return v.asText().trim();
            }
        }
        return "";
    }

    private static boolean looksLikeJson(String value) {
        String t = value.trim();
        return t.startsWith("{") || t.startsWith("[");
    }
}
