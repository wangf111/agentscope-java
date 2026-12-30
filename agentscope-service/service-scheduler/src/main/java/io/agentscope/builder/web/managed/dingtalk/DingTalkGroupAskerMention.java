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
import io.agentscope.core.message.TextBlock;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import java.util.List;

/**
 * Prefixes a DingTalk group reply with a blue {@code @displayName} of the original asker. The
 * staff id stays in {@code atUserIds} so DingTalk can still notify the person. Direct chats and
 * missing staff ids leave the reply unchanged.
 */
public final class DingTalkGroupAskerMention {

    private DingTalkGroupAskerMention() {}

    public static Msg decorate(InboundMessage inbound, Msg reply) {
        if (reply == null) {
            return null;
        }
        List<String> atUserIds = atUserIds(inbound);
        if (atUserIds.isEmpty()) {
            return reply;
        }
        String text = reply.getTextContent();
        if (text == null || text.isBlank()) {
            return reply;
        }
        String staffId = atUserIds.get(0);
        String displayName = displayName(inbound, staffId);
        String mention = mentionMarkup(displayName);
        if (text.contains("@" + staffId)
                || text.contains("@" + displayName)
                || text.startsWith(mention)) {
            return reply;
        }
        return reply.withContent(List.of(TextBlock.builder().text(mention + text).build()));
    }

    public static List<String> atUserIds(InboundMessage inbound) {
        String staffId = staffId(inbound);
        return staffId.isBlank() ? List.of() : List.of(staffId);
    }

    static String mentionMarkup(String displayName) {
        return "<font color=\"#0089ff\">@" + displayName + " </font>";
    }

    static String displayName(InboundMessage inbound, String staffId) {
        String nick = senderNick(inbound);
        return nick.isBlank() ? staffId : nick;
    }

    private static String senderNick(InboundMessage inbound) {
        if (inbound == null || inbound.messages() == null) {
            return "";
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            Object raw = msg.getMetadata().get("senderNick");
            if (raw != null && !String.valueOf(raw).isBlank()) {
                return String.valueOf(raw).trim().replace("<", "").replace(">", "");
            }
        }
        return "";
    }

    private static String staffId(InboundMessage inbound) {
        if (inbound == null
                || inbound.peer() == null
                || inbound.peer().kind() != PeerKind.GROUP
                || inbound.messages() == null) {
            return "";
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            Object raw = msg.getMetadata().get("senderStaffId");
            if (raw != null && !String.valueOf(raw).isBlank()) {
                return String.valueOf(raw).trim();
            }
        }
        String senderId = inbound.senderId();
        return senderId == null ? "" : senderId.trim();
    }
}
