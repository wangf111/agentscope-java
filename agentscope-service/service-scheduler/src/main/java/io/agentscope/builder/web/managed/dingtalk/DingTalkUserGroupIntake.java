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
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.Peer;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;

/**
 * Maps a personal-avatar group message into the existing DingTalk robot inbound path. Messages
 * that already {@code @} the robot stay on Stream; robot echoes are dropped. The avatar owner's
 * own unmentioned messages are accepted.
 */
public final class DingTalkUserGroupIntake {

    private DingTalkUserGroupIntake() {}

    public record Request(
            String channelId,
            String conversationId,
            String messageId,
            String senderNick,
            String senderOpenDingTalkId,
            String senderStaffId,
            String text,
            String botDisplayName,
            String botOpenDingTalkId,
            String mentionUserId) {

        public Request(
                String channelId,
                String conversationId,
                String messageId,
                String senderNick,
                String senderOpenDingTalkId,
                String senderStaffId,
                String text,
                String botDisplayName,
                String botOpenDingTalkId) {
            this(
                    channelId,
                    conversationId,
                    messageId,
                    senderNick,
                    senderOpenDingTalkId,
                    senderStaffId,
                    text,
                    botDisplayName,
                    botOpenDingTalkId,
                    null);
        }
    }

    public static Optional<InboundMessage> accept(Request request) {
        if (request == null
                || blank(request.channelId())
                || blank(request.conversationId())
                || blank(request.messageId())
                || blank(request.text())) {
            return Optional.empty();
        }
        if (isRobot(request) || mentionsBot(request)) {
            return Optional.empty();
        }
        String staffId = firstNonBlank(request.senderStaffId(), request.senderOpenDingTalkId());
        if (blank(staffId)) {
            return Optional.empty();
        }
        Map<String, Object> metadata = new LinkedHashMap<>();
        metadata.put("channelMessageId", request.messageId().trim());
        metadata.put("conversationId", request.conversationId().trim());
        metadata.put("mentioned", Boolean.FALSE);
        if (!blank(request.senderNick())) {
            metadata.put("senderNick", request.senderNick().trim());
        }
        if (!blank(request.senderStaffId())) {
            metadata.put("senderStaffId", request.senderStaffId().trim());
        }
        if (!blank(request.senderOpenDingTalkId())) {
            metadata.put("rawSenderId", request.senderOpenDingTalkId().trim());
        }
        if (!blank(request.mentionUserId())) {
            metadata.put("mentionUserId", request.mentionUserId().trim());
        }
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .name(staffId)
                        .textContent(request.text().trim())
                        .metadata(metadata)
                        .build();
        return Optional.of(
                InboundMessage.builder(
                                request.channelId().trim(),
                                Peer.group(request.conversationId().trim()),
                                List.of(msg))
                        .accountId(request.channelId().trim())
                        .senderId(staffId)
                        .build());
    }

    private static boolean isRobot(Request request) {
        String botOpenId = trim(request.botOpenDingTalkId());
        String senderOpenId = trim(request.senderOpenDingTalkId());
        if (!botOpenId.isEmpty() && botOpenId.equals(senderOpenId)) {
            return true;
        }
        String botName = trim(request.botDisplayName());
        return !botName.isEmpty() && botName.equals(trim(request.senderNick()));
    }

    private static boolean mentionsBot(Request request) {
        String botName = trim(request.botDisplayName());
        return !botName.isEmpty() && request.text().contains("@" + botName);
    }

    private static boolean blank(String value) {
        return value == null || value.trim().isEmpty();
    }

    private static String trim(String value) {
        return value == null ? "" : value.trim();
    }

    private static String firstNonBlank(String first, String second) {
        if (!blank(first)) {
            return first.trim();
        }
        return trim(second);
    }
}
