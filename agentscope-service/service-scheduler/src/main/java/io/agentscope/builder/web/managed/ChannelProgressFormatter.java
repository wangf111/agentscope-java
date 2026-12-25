/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package io.agentscope.builder.web.managed;

import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.regex.Pattern;

/**
 * Pure formatter and sanitizer for DingTalk progress receipts, thinking summaries, tool step
 * labels, and AI card markdown payloads.
 *
 * <p>Security invariant: tool step extraction NEVER reads or outputs tool arguments ({@code
 * input}/{@code arguments}/{@code params}/{@code output}). Only tool name and execution state are
 * surfaced.
 */
public final class ChannelProgressFormatter {

    public static final String RECEIPT_TEXT = "已收到，正在思考…";
    public static final int MAX_CARD_STREAMING_CHARS = 4000;
    public static final int MAX_CARD_FINAL_CHARS = 16000;
    private static final int MAX_TOOL_NAME_CHARS = 80;

    private static final Pattern BEARER_PATTERN =
            Pattern.compile("(?i)(Bearer\\s+)[A-Za-z0-9._~+/=-]{6,}");
    private static final Pattern SK_KEY_PATTERN = Pattern.compile("\\b(sk-[A-Za-z0-9_-]{8,})\\b");
    private static final Pattern KV_SECRET_PATTERN =
            Pattern.compile(
                    "(?i)(\\b(?:api[_-]?key|access[_-]?token|auth[_-]?token|token|secret|password|app[_-]?secret|authorization)\\b\\s*[:=]\\s*)([^\\s,;\"'\\]\\}]+)");

    private ChannelProgressFormatter() {}

    public enum ToolStatus {
        RUNNING,
        COMPLETED,
        FAILED
    }

    public record ToolStep(String id, String name, ToolStatus status) {
        public ToolStep withStatus(ToolStatus nextStatus) {
            return new ToolStep(id, name, nextStatus);
        }
    }

    /** Extracts tool call identifier without touching any input/arguments fields. */
    public static String extractToolCallId(Map<String, Object> payload) {
        if (payload == null) {
            return "";
        }
        for (String key : List.of("toolCallId", "tool_use_id", "id")) {
            Object v = payload.get(key);
            if (v != null) {
                String s = String.valueOf(v).trim();
                if (!s.isEmpty()) {
                    return s;
                }
            }
        }
        return "";
    }

    /** Extracts sanitized tool name ONLY; never inspects input/arguments/output. */
    public static String extractToolName(Map<String, Object> payload) {
        if (payload == null) {
            return "tool";
        }
        for (String key : List.of("toolName", "name")) {
            Object v = payload.get(key);
            if (v != null) {
                String s = sanitizeToolName(String.valueOf(v));
                if (!s.isEmpty()) {
                    return s;
                }
            }
        }
        return "tool";
    }

    /** Maps tool result state string to {@link ToolStatus}. */
    public static ToolStatus extractToolResultStatus(Map<String, Object> payload) {
        if (payload == null) {
            return ToolStatus.COMPLETED;
        }
        Object state = payload.get("state");
        if (state != null) {
            String upper = String.valueOf(state).trim().toUpperCase(Locale.ROOT);
            if (upper.contains("ERROR") || upper.contains("FAIL") || upper.contains("DENIED")) {
                return ToolStatus.FAILED;
            }
        }
        Object isError = payload.get("isError");
        if (isError instanceof Boolean b && b) {
            return ToolStatus.FAILED;
        }
        return ToolStatus.COMPLETED;
    }

    public static String sanitizeToolName(String raw) {
        if (raw == null) {
            return "";
        }
        String cleaned = raw.replaceAll("[\\r\\n\\t`<>]", " ").replaceAll("\\s+", " ").trim();
        if (cleaned.length() > MAX_TOOL_NAME_CHARS) {
            return cleaned.substring(0, MAX_TOOL_NAME_CHARS);
        }
        return cleaned;
    }

    /** Redacts accidental secret-like patterns from freeform thinking text. */
    public static String sanitizeText(String raw) {
        if (raw == null || raw.isEmpty()) {
            return "";
        }
        String out = BEARER_PATTERN.matcher(raw).replaceAll("$1***");
        out = SK_KEY_PATTERN.matcher(out).replaceAll("***");
        out = KV_SECRET_PATTERN.matcher(out).replaceAll("$1***");
        return out;
    }

    /** Truncates sanitized text to at most {@code maxChars} characters, appending {@code …}. */
    public static String truncateSummary(String raw, int maxChars) {
        if (raw == null || raw.isBlank()) {
            return "";
        }
        int limit = Math.max(1, maxChars);
        String normalized =
                sanitizeText(raw)
                        .replace("\r\n", "\n")
                        .replace('\r', '\n')
                        .replaceAll("\\n{3,}", "\n\n")
                        .trim();
        if (normalized.length() <= limit) {
            return normalized;
        }
        return normalized.substring(0, limit) + "…";
    }

    /** Formats the final DingTalk reply for {@code receipt} (or degraded {@code card}) mode. */
    public static String formatFinalReply(
            String finalText,
            String thinkingText,
            List<ToolStep> tools,
            boolean showThinkingSummary,
            int maxChars) {
        String answer = finalText == null ? "" : finalText;
        if (!showThinkingSummary) {
            return answer;
        }
        String header = buildThinkingAndToolsQuote(thinkingText, tools, maxChars);
        if (header.isEmpty()) {
            return answer;
        }
        if (answer.isBlank()) {
            return header;
        }
        return header + "\n\n" + answer;
    }

    /** Formats intermediate or final Markdown content for DingTalk AI Card streaming updates. */
    public static String formatCardMarkdown(
            String thinkingText,
            List<ToolStep> tools,
            String finalText,
            boolean finalized,
            boolean showThinkingSummary,
            int maxChars) {
        if (finalized) {
            String full =
                    formatFinalReply(finalText, thinkingText, tools, showThinkingSummary, maxChars);
            if (full.length() > MAX_CARD_FINAL_CHARS) {
                return full.substring(0, MAX_CARD_FINAL_CHARS) + "…";
            }
            return full;
        }
        StringBuilder sb = new StringBuilder();
        sb.append(RECEIPT_TEXT);
        if (showThinkingSummary) {
            String quote = buildThinkingAndToolsQuote(thinkingText, tools, maxChars);
            if (!quote.isEmpty()) {
                sb.append("\n\n").append(quote);
            }
        } else if (tools != null && !tools.isEmpty()) {
            sb.append("\n\n").append(buildToolsQuote(tools));
        }
        String out = sb.toString();
        if (out.length() > MAX_CARD_STREAMING_CHARS) {
            return out.substring(0, MAX_CARD_STREAMING_CHARS) + "…";
        }
        return out;
    }

    private static String buildThinkingAndToolsQuote(
            String thinkingText, List<ToolStep> tools, int maxChars) {
        String summary = truncateSummary(thinkingText, maxChars);
        boolean hasThinking = !summary.isEmpty();
        boolean hasTools = tools != null && !tools.isEmpty();
        if (!hasThinking && !hasTools) {
            return "";
        }
        StringBuilder sb = new StringBuilder();
        if (hasThinking) {
            sb.append("> **思考过程**\n");
            for (String line : summary.split("\n", -1)) {
                sb.append("> ").append(line).append("\n");
            }
        }
        if (hasTools) {
            if (hasThinking) {
                sb.append(">\n");
            }
            sb.append(buildToolsQuote(tools));
        }
        return sb.toString().trim();
    }

    private static String buildToolsQuote(List<ToolStep> tools) {
        StringBuilder sb = new StringBuilder();
        sb.append("> **工具调用**\n");
        for (ToolStep step : tools) {
            String statusLabel =
                    switch (step.status()) {
                        case RUNNING -> "调用中";
                        case COMPLETED -> "已完成";
                        case FAILED -> "执行失败";
                    };
            sb.append("> - `")
                    .append(sanitizeToolName(step.name()))
                    .append("`（")
                    .append(statusLabel)
                    .append("）\n");
        }
        return sb.toString().trim();
    }
}
