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
package io.agentscope.builder.web.managed.dingtalk;

import io.agentscope.core.message.Msg;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import java.util.List;

/**
 * Resolves real DingTalk group @ mention targets from inbound metadata and formats webhook bodies.
 *
 * <p>No longer injects fake blue {@code <font color="#0089ff">@name</font>} markup. Only real
 * enterprise {@code staffId} values (never {@code conversationId} or {@code openDingTalkId}) are
 * returned for @ mentions.
 */
public final class DingTalkGroupAskerMention {

    private DingTalkGroupAskerMention() {}

    /**
     * Kept for source compatibility; returns {@code reply} unchanged so neither real-@ nor fallback
     * paths inject fake {@code <font>} @ markup.
     */
    public static Msg decorate(InboundMessage inbound, Msg reply) {
        return reply;
    }

    public static List<String> atUserIds(InboundMessage inbound) {
        String staffId = realMentionStaffId(inbound);
        return staffId.isBlank() ? List.of() : List.of(staffId);
    }

    /**
     * Resolves a verified enterprise {@code userId} ({@code staffId}) for group @ mention.
     *
     * <ul>
     *   <li>Unmentioned auto-answer ({@code mentioned=false}): reads ONLY {@code mentionUserId}.
     *   <li>Standard @-bot group reply: reads ONLY {@code senderStaffId}.
     *   <li>Never falls back to {@code inbound.senderId()} (which may be {@code conversationId} or
     *       {@code openDingTalkId}).
     * </ul>
     */
    public static String realMentionStaffId(InboundMessage inbound) {
        if (inbound == null
                || inbound.peer() == null
                || inbound.peer().kind() != PeerKind.GROUP
                || inbound.messages() == null) {
            return "";
        }
        if (isAutoAnswer(inbound)) {
            return metadataValue(inbound, "mentionUserId");
        }
        return metadataValue(inbound, "senderStaffId");
    }

    public static boolean isAutoAnswer(InboundMessage inbound) {
        if (inbound == null || inbound.messages() == null) {
            return false;
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            Object raw = msg.getMetadata().get("mentioned");
            if (raw instanceof Boolean b) {
                if (!b) {
                    return true;
                }
            } else if (raw != null && "false".equalsIgnoreCase(String.valueOf(raw).trim())) {
                return true;
            }
        }
        return false;
    }

    public static String displayName(InboundMessage inbound, String fallback) {
        String nick = senderNick(inbound);
        if (!nick.isBlank()) {
            return nick;
        }
        return fallback == null ? "" : fallback.trim();
    }

    /**
     * Formats text/markdown body for DingTalk {@code sessionWebhook}: strips any duplicate leading
     * {@code @displayName} or {@code @staffId} and prefixes {@code @<staffId>}.
     */
    public static String formatWebhookBody(
            String staffId, String displayName, String rawText, boolean markdown) {
        String body = rawText == null ? "" : rawText;
        String stripped = stripLeadingMention(body, staffId, displayName);
        if (markdown) {
            return "@" + staffId + " \n\n" + stripped;
        }
        return "@" + staffId + " " + stripped;
    }

    private static String stripLeadingMention(String text, String staffId, String displayName) {
        String trimmed = text.stripLeading();
        if (staffId != null && !staffId.isBlank() && trimmed.startsWith("@" + staffId)) {
            return trimMentionSeparator(trimmed.substring(1 + staffId.length()));
        }
        if (displayName != null
                && !displayName.isBlank()
                && trimmed.startsWith("@" + displayName)) {
            return trimMentionSeparator(trimmed.substring(1 + displayName.length()));
        }
        return text;
    }

    private static String trimMentionSeparator(String rest) {
        int idx = 0;
        while (idx < rest.length()) {
            char ch = rest.charAt(idx);
            if (ch == ' ' || ch == '\t' || ch == ':' || ch == '：' || ch == ',' || ch == '，') {
                idx++;
            } else {
                break;
            }
        }
        return rest.substring(idx);
    }

    private static String senderNick(InboundMessage inbound) {
        String raw = metadataValue(inbound, "senderNick");
        if (raw.isBlank()) {
            return "";
        }
        return raw.replace("<", "")
                .replace(">", "")
                .replace("\"", "")
                .replace("\r", "")
                .replace("\n", "")
                .trim();
    }

    private static String metadataValue(InboundMessage inbound, String key) {
        if (inbound == null || inbound.messages() == null) {
            return "";
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            Object raw = msg.getMetadata().get(key);
            if (raw != null && !String.valueOf(raw).isBlank()) {
                return String.valueOf(raw).trim();
            }
        }
        return "";
    }
}
