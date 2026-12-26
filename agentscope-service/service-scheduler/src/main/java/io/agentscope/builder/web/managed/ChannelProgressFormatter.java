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
 * Pure formatter and sanitizer for DingTalk AI Card single-card streaming Markdown and degraded
 * single-reply fallback messages.
 *
 * <p>Formatting follows DingTalk's official Markdown subset (blockquotes {@code > } + muted
 * footnote {@code <font sizeToken=... colorTokenV2=...>} tags; no {@code <details>}) and filters
 * out pure English/non-Chinese chain-of-thought so users see clean Chinese progress labels instead.
 *
 * <p>Security invariant: tool step extraction NEVER reads or outputs tool arguments ({@code
 * input}/{@code arguments}/{@code params}/{@code output}). Only tool name and execution state are
 * surfaced.
 */
public final class ChannelProgressFormatter {

    public static final String FOOTNOTE_OPEN =
            "<font sizeToken=common_footnote_text_style__font_size"
                    + " colorTokenV2=common_level2_base_color>";
    public static final String FOOTNOTE_CLOSE = "</font>";
    public static final String THINKING_STAGE_TEXT = "思考中…";
    public static final String INITIAL_CARD_TEXT = footnoteQuote(THINKING_STAGE_TEXT);
    public static final String ERROR_FALLBACK_TEXT = "处理过程中遇到异常，请稍后重试。";
    public static final int DEFAULT_CARD_MAX_CHARS =
            ChannelProgressConfig.DEFAULT_AI_CARD_MAX_CHARS;
    private static final String TRUNCATION_NOTICE = "\n\n" + footnoteQuote("（内容较长，已按钉钉单卡上限截断）");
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

    public static String footnoteQuote(String text) {
        String safe = text == null ? "" : text.replace("\r", " ").replace("\n", " ").trim();
        return "> " + FOOTNOTE_OPEN + safe + FOOTNOTE_CLOSE;
    }

    /** Returns true when {@code text} contains at least one CJK Han character. */
    public static boolean containsChinese(String text) {
        if (text == null || text.isEmpty()) {
            return false;
        }
        for (int i = 0; i < text.length(); ) {
            int cp = text.codePointAt(i);
            if (Character.UnicodeScript.of(cp) == Character.UnicodeScript.HAN) {
                return true;
            }
            i += Character.charCount(cp);
        }
        return false;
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

    /**
     * Formats a single final reply for degraded mode (missing template / 403 / legacy {@code
     * receipt}). Filters out pure English thinking chains and never exposes tool inputs.
     */
    public static String formatFinalReply(
            String finalText,
            String thinkingText,
            List<ToolStep> tools,
            boolean showThinkingSummary,
            int maxChars) {
        String answer = finalText == null ? "" : finalText.trim();
        if (!showThinkingSummary) {
            return answer;
        }
        String quote = buildProgressQuote(thinkingText, tools, false, true, maxChars, true);
        if (quote.isEmpty()) {
            return answer;
        }
        if (answer.isBlank()) {
            return quote;
        }
        return quote + "\n\n" + answer;
    }

    /**
     * Formats intermediate or finalized Markdown content for DingTalk AI Card streaming updates
     * ({@code PUT /v1.0/card/streaming} with {@code isFull=true}).
     *
     * <p>Guarantees non-empty output and enforces {@code cardMaxChars} (default 3000) with
     * Markdown-safe truncation.
     */
    public static String formatCardMarkdown(
            String thinkingText,
            List<ToolStep> tools,
            boolean activeToolPending,
            String answerText,
            boolean finalized,
            boolean showThinkingSummary,
            int thinkingMaxChars,
            int cardMaxChars) {
        int limit = Math.max(200, cardMaxChars);
        String answer = answerText == null ? "" : answerText.trim();
        String quote =
                buildProgressQuote(
                        thinkingText,
                        tools,
                        activeToolPending,
                        showThinkingSummary,
                        thinkingMaxChars,
                        finalized);

        if (finalized) {
            if (answer.isEmpty() && quote.isEmpty()) {
                return enforceCardLengthLimit(footnoteQuote("已完成"), limit);
            }
            return combineAndEnforceLimit(quote, answer, limit);
        }

        if (quote.isEmpty() && answer.isEmpty()) {
            return enforceCardLengthLimit(INITIAL_CARD_TEXT, limit);
        }
        if (answer.isEmpty()) {
            return enforceCardLengthLimit(quote, limit);
        }
        return combineAndEnforceLimit(quote, answer, limit);
    }

    /** Convenience overload with default 3000-char card cap and {@code activeToolPending=false}. */
    public static String formatCardMarkdown(
            String thinkingText,
            List<ToolStep> tools,
            String answerText,
            boolean finalized,
            boolean showThinkingSummary,
            int thinkingMaxChars) {
        return formatCardMarkdown(
                thinkingText,
                tools,
                false,
                answerText,
                finalized,
                showThinkingSummary,
                thinkingMaxChars,
                DEFAULT_CARD_MAX_CHARS);
    }

    /** Formats a guaranteed non-empty error card payload for {@code isError=true} finalization. */
    public static String formatErrorCardMarkdown(
            String partialAnswer, String reason, int cardMaxChars) {
        int limit = Math.max(200, cardMaxChars);
        String cleanReason = sanitizeText(reason == null ? "" : reason).trim();
        String errorQuote =
                cleanReason.isEmpty()
                        ? footnoteQuote(ERROR_FALLBACK_TEXT)
                        : footnoteQuote("处理异常：" + truncateSummary(cleanReason, 160));
        String partial = partialAnswer == null ? "" : partialAnswer.trim();
        if (partial.isEmpty()) {
            return enforceCardLengthLimit(errorQuote + "\n\n" + ERROR_FALLBACK_TEXT, limit);
        }
        return combineAndEnforceLimit(errorQuote, partial, limit);
    }

    private static String combineAndEnforceLimit(String quote, String answer, int maxChars) {
        String q = quote == null ? "" : quote.trim();
        String a = answer == null ? "" : answer.trim();
        if (q.isEmpty()) {
            return enforceCardLengthLimit(a, maxChars);
        }
        if (a.isEmpty()) {
            return enforceCardLengthLimit(q, maxChars);
        }
        String combined = q + "\n\n" + a;
        if (combined.length() <= maxChars) {
            return combined;
        }
        if (a.length() <= maxChars) {
            return a;
        }
        return enforceCardLengthLimit(a, maxChars);
    }

    /**
     * Enforces {@code maxChars} while keeping Markdown syntactically intact (closes any open
     * fenced code block, avoids cutting mid-{@code <font>} tag) and never returns an empty string.
     */
    public static String enforceCardLengthLimit(String markdown, int maxChars) {
        int limit = Math.max(200, maxChars);
        String text = markdown == null ? "" : markdown.trim();
        if (text.isEmpty()) {
            return INITIAL_CARD_TEXT;
        }
        if (text.length() <= limit) {
            return text;
        }
        String notice = TRUNCATION_NOTICE;
        int fenceReserve = 4;
        int budget = Math.max(1, limit - notice.length() - fenceReserve);
        String prefix = text.substring(0, Math.min(budget, text.length()));

        int lastFontOpen = prefix.lastIndexOf("<font");
        int lastFontClose = prefix.lastIndexOf(FOOTNOTE_CLOSE);
        if (lastFontOpen > lastFontClose) {
            int lineStart = prefix.lastIndexOf('\n', lastFontOpen);
            prefix = lineStart > 0 ? prefix.substring(0, lineStart) : "";
        }

        int lastNewline = prefix.lastIndexOf('\n');
        if (lastNewline > prefix.length() * 3 / 4) {
            prefix = prefix.substring(0, lastNewline);
        }
        prefix = prefix.stripTrailing();

        if (countTripleBackticks(prefix) % 2 == 1) {
            prefix = prefix + "\n```";
        }
        String result = prefix.isEmpty() ? notice.trim() : prefix + notice;
        if (result.length() > limit) {
            return hardTruncateAndCloseFences(text, limit);
        }
        return result;
    }

    /**
     * Last-resort hard truncation: keeps the result within {@code limit}, drops a fence marker cut
     * in half at the boundary, and closes a code fence left open by the cut.
     */
    static String hardTruncateAndCloseFences(String text, int limit) {
        String ellipsis = "…";
        String closer = "\n```";
        int hardBudget = Math.max(1, limit - ellipsis.length());
        String cut = text.substring(0, Math.min(hardBudget, text.length()));
        cut = dropPartialFenceAtEnd(text, cut);
        if (countTripleBackticks(cut) % 2 == 1) {
            int room = limit - ellipsis.length() - closer.length();
            if (cut.length() > room) {
                cut = text.substring(0, Math.max(0, room));
                cut = dropPartialFenceAtEnd(text, cut);
            }
            if (countTripleBackticks(cut) % 2 == 1
                    && cut.length() + closer.length() + ellipsis.length() <= limit) {
                cut = cut + closer;
            }
        }
        String base = cut.stripTrailing();
        String out = base + ellipsis;
        if (countTripleBackticks(out) % 2 == 1
                && base.length() + closer.length() + ellipsis.length() <= limit) {
            out = base + closer + ellipsis;
        }
        if (out.length() > limit) {
            out = out.substring(0, limit);
        }
        return out;
    }

    /** Removes 1 or 2 trailing backticks when the cut split a fence marker in half. */
    private static String dropPartialFenceAtEnd(String text, String cut) {
        int end = cut.length();
        int trailing = 0;
        while (trailing < end && cut.charAt(end - 1 - trailing) == '`') {
            trailing++;
        }
        if (trailing == 0 || trailing % 3 == 0) {
            return cut;
        }
        int following = 0;
        while (end + following < text.length() && text.charAt(end + following) == '`') {
            following++;
        }
        if ((trailing + following) % 3 == 0 && following > 0) {
            return cut.substring(0, end - trailing);
        }
        return cut;
    }

    private static int countTripleBackticks(String s) {
        int count = 0;
        int idx = 0;
        while ((idx = s.indexOf("```", idx)) >= 0) {
            count++;
            idx += 3;
        }
        return count;
    }

    private static String buildProgressQuote(
            String thinkingText,
            List<ToolStep> tools,
            boolean activeToolPending,
            boolean showThinkingSummary,
            int thinkingMaxChars,
            boolean finalized) {
        StringBuilder sb = new StringBuilder();
        boolean hasThinkingRaw = thinkingText != null && !thinkingText.isBlank();
        boolean hasChineseThinking = hasThinkingRaw && containsChinese(thinkingText);
        boolean hasTools = tools != null && !tools.isEmpty();

        if (showThinkingSummary && hasChineseThinking) {
            String summary = truncateSummary(thinkingText, thinkingMaxChars);
            if (!summary.isEmpty()) {
                sb.append(footnoteQuote(finalized ? "思考过程" : "思考中")).append("\n");
                for (String line : summary.split("\n", -1)) {
                    if (!line.isBlank()) {
                        sb.append(footnoteQuote(line)).append("\n");
                    }
                }
            }
        } else if (!finalized && !hasTools && !activeToolPending) {
            sb.append(footnoteQuote(THINKING_STAGE_TEXT)).append("\n");
        }

        if (hasTools) {
            for (ToolStep step : tools) {
                String safeName = sanitizeToolName(step.name());
                String label =
                        switch (step.status()) {
                            case RUNNING -> "正在调用 `" + safeName + "` 工具…";
                            case COMPLETED -> "已调用 `" + safeName + "` 工具";
                            case FAILED -> "调用 `" + safeName + "` 工具失败";
                        };
                sb.append(footnoteQuote(label)).append("\n");
            }
        } else if (activeToolPending && !finalized) {
            sb.append(footnoteQuote("正在调用工具…")).append("\n");
        }

        return sb.toString().trim();
    }
}
