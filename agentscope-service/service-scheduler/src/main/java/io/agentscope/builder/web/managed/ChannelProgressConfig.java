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

import io.agentscope.builder.runtime.config.ChannelConfigEntry;
import java.util.Locale;
import java.util.Map;

/**
 * Per-channel progress feedback and thinking summary configuration resolved from {@link
 * ChannelConfigEntry#getProperties()}.
 *
 * <p>DingTalk defaults to {@link Mode#CARD} (single AI card in-place streaming when {@code
 * aiCardTemplateId} and credentials are present; silently degrades to a single final reply bubble
 * otherwise — never sends a separate "已收到，正在思考…" receipt bubble).
 */
public record ChannelProgressConfig(
        Mode mode,
        boolean showThinkingSummary,
        int thinkingSummaryMaxChars,
        String aiCardTemplateId,
        String aiCardContentKey,
        int aiCardMaxChars,
        String apiBase,
        String appKey,
        String appSecret,
        String robotCode) {

    public enum Mode {
        OFF,
        /** Legacy value kept for backwards-compatible parsing; degrades to single final reply. */
        RECEIPT,
        CARD
    }

    public static final Mode DEFAULT_MODE = Mode.CARD;
    public static final boolean DEFAULT_SHOW_THINKING_SUMMARY = true;
    public static final int DEFAULT_THINKING_SUMMARY_MAX_CHARS = 600;
    public static final int MIN_THINKING_SUMMARY_MAX_CHARS = 100;
    public static final int MAX_THINKING_SUMMARY_MAX_CHARS = 2000;
    public static final String DEFAULT_AI_CARD_CONTENT_KEY = "content";
    public static final int DEFAULT_AI_CARD_MAX_CHARS = 3000;
    public static final int MIN_AI_CARD_MAX_CHARS = 500;
    public static final int MAX_AI_CARD_MAX_CHARS = 12000;
    public static final String DEFAULT_DINGTALK_API_BASE = "https://api.dingtalk.com";

    public static ChannelProgressConfig disabled() {
        return new ChannelProgressConfig(
                Mode.OFF,
                false,
                DEFAULT_THINKING_SUMMARY_MAX_CHARS,
                "",
                DEFAULT_AI_CARD_CONTENT_KEY,
                DEFAULT_AI_CARD_MAX_CHARS,
                DEFAULT_DINGTALK_API_BASE,
                "",
                "",
                "");
    }

    public static ChannelProgressConfig from(ChannelConfigEntry entry) {
        if (entry == null || !isDingTalk(entry)) {
            return disabled();
        }
        return fromProperties(entry.getProperties());
    }

    public static ChannelProgressConfig fromProperties(Map<String, Object> properties) {
        Map<String, Object> props = properties == null ? Map.of() : properties;
        Mode mode = parseMode(firstNonBlank(props, "progressFeedback", "progress_feedback"));
        boolean showThinking =
                parseBoolean(
                        props,
                        DEFAULT_SHOW_THINKING_SUMMARY,
                        "showThinkingSummary",
                        "show_thinking_summary");
        int maxChars =
                clampMaxChars(
                        parseInt(
                                props,
                                DEFAULT_THINKING_SUMMARY_MAX_CHARS,
                                "thinkingSummaryMaxChars",
                                "thinking_summary_max_chars"));
        String templateId = firstNonBlank(props, "aiCardTemplateId", "ai_card_template_id");
        String contentKey = firstNonBlank(props, "aiCardContentKey", "ai_card_content_key");
        if (contentKey.isEmpty()) {
            contentKey = DEFAULT_AI_CARD_CONTENT_KEY;
        }
        int cardMaxChars =
                clampCardMaxChars(
                        parseInt(
                                props,
                                DEFAULT_AI_CARD_MAX_CHARS,
                                "aiCardMaxChars",
                                "ai_card_max_chars"));
        String apiBase = firstNonBlank(props, "apiBase", "api_base");
        if (apiBase.isEmpty()) {
            apiBase = DEFAULT_DINGTALK_API_BASE;
        }
        if (apiBase.endsWith("/")) {
            apiBase = apiBase.substring(0, apiBase.length() - 1);
        }
        String appKey = firstNonBlank(props, "appKey", "app_key");
        String appSecret = firstNonBlank(props, "appSecret", "app_secret");
        String robotCode = firstNonBlank(props, "robotCode", "robot_code");
        if (robotCode.isEmpty()) {
            robotCode = appKey;
        }
        return new ChannelProgressConfig(
                mode,
                showThinking,
                maxChars,
                templateId,
                contentKey,
                cardMaxChars,
                apiBase,
                appKey,
                appSecret,
                robotCode);
    }

    public static boolean isDingTalk(ChannelConfigEntry entry) {
        return entry != null && "dingtalk".equalsIgnoreCase(entry.getType());
    }

    public boolean hasAiCardCredentials() {
        return !aiCardTemplateId.isBlank()
                && !appKey.isBlank()
                && !appSecret.isBlank()
                && !robotCode.isBlank();
    }

    public static Mode parseMode(String raw) {
        if (raw == null || raw.isBlank()) {
            return DEFAULT_MODE;
        }
        return switch (raw.trim().toLowerCase(Locale.ROOT)) {
            case "off", "none", "disabled" -> Mode.OFF;
            case "card", "ai_card", "aicard" -> Mode.CARD;
            case "receipt" -> Mode.RECEIPT;
            default -> DEFAULT_MODE;
        };
    }

    public static int clampMaxChars(int value) {
        if (value < MIN_THINKING_SUMMARY_MAX_CHARS) {
            return MIN_THINKING_SUMMARY_MAX_CHARS;
        }
        if (value > MAX_THINKING_SUMMARY_MAX_CHARS) {
            return MAX_THINKING_SUMMARY_MAX_CHARS;
        }
        return value;
    }

    public static int clampCardMaxChars(int value) {
        if (value < MIN_AI_CARD_MAX_CHARS) {
            return MIN_AI_CARD_MAX_CHARS;
        }
        if (value > MAX_AI_CARD_MAX_CHARS) {
            return MAX_AI_CARD_MAX_CHARS;
        }
        return value;
    }

    private static String firstNonBlank(Map<String, Object> props, String... keys) {
        for (String key : keys) {
            Object v = props.get(key);
            if (v != null) {
                String s = String.valueOf(v).trim();
                if (!s.isEmpty()) {
                    return s;
                }
            }
        }
        return "";
    }

    private static boolean parseBoolean(
            Map<String, Object> props, boolean defaultVal, String... keys) {
        for (String key : keys) {
            Object v = props.get(key);
            if (v instanceof Boolean b) {
                return b;
            }
            if (v != null) {
                String s = String.valueOf(v).trim().toLowerCase(Locale.ROOT);
                if ("true".equals(s) || "1".equals(s)) {
                    return true;
                }
                if ("false".equals(s) || "0".equals(s)) {
                    return false;
                }
            }
        }
        return defaultVal;
    }

    private static int parseInt(Map<String, Object> props, int defaultVal, String... keys) {
        for (String key : keys) {
            Object v = props.get(key);
            if (v instanceof Number n) {
                return n.intValue();
            }
            if (v != null) {
                try {
                    return Integer.parseInt(String.valueOf(v).trim());
                } catch (NumberFormatException ignored) {
                    // fall through
                }
            }
        }
        return defaultVal;
    }
}
