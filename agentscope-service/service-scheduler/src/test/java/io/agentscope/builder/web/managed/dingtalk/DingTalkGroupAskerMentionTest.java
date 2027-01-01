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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.Peer;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;

class DingTalkGroupAskerMentionTest {

    @Test
    void decorateDoesNotInjectFakeFontMention() {
        InboundMessage inbound = groupInbound("fake-staff-001", "测试用户A");
        Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

        Msg decorated = DingTalkGroupAskerMention.decorate(inbound, reply);

        assertEquals("这是答案", decorated.getTextContent());
        assertFalse(decorated.getTextContent().contains("<font"));
        assertEquals(List.of("fake-staff-001"), DingTalkGroupAskerMention.atUserIds(inbound));
    }

    @Test
    void realMentionStaffIdNeverFallsBackToConversationOrSenderId() {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("你好")
                        .metadata(Map.of("senderNick", "外部用户"))
                        .build();
        InboundMessage inbound =
                InboundMessage.builder("dt-1", Peer.group("cid-group-fake"), List.of(msg))
                        .senderId("cid-group-fake")
                        .build();

        assertEquals("", DingTalkGroupAskerMention.realMentionStaffId(inbound));
        assertTrue(DingTalkGroupAskerMention.atUserIds(inbound).isEmpty());
    }

    @Test
    void directChatReturnsNoAtUserIds() {
        Msg inboundMsg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("你好")
                        .metadata(Map.of("senderStaffId", "fake-staff-001", "senderNick", "测试用户A"))
                        .build();
        InboundMessage inbound = InboundMessage.dm("dt-1", "fake-staff-001", List.of(inboundMsg));

        assertTrue(DingTalkGroupAskerMention.atUserIds(inbound).isEmpty());
    }

    @Test
    void formatWebhookBodyPrefixesStaffIdAndAvoidsDuplicateLeadingNick() {
        String textBody =
                DingTalkGroupAskerMention.formatWebhookBody(
                        "fake-staff-001", "测试用户A", "@测试用户A 这是答案", false);
        assertEquals("@fake-staff-001 这是答案", textBody);
        assertFalse(textBody.contains("<font"));

        String mdBody =
                DingTalkGroupAskerMention.formatWebhookBody(
                        "fake-staff-001", "测试用户A", "**结论**\n- 第一条", true);
        assertEquals("@fake-staff-001 \n\n**结论**\n- 第一条", mdBody);
        assertFalse(mdBody.contains("<font"));
    }

    @Test
    void autoAnswerUsesOnlyMentionUserId() {
        Msg noMentionId =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("怎么用数据中台")
                        .metadata(
                                Map.of(
                                        "mentioned",
                                        Boolean.FALSE,
                                        "senderStaffId",
                                        "fake-open-id-not-staff"))
                        .build();
        InboundMessage inboundNoId =
                InboundMessage.builder("dt-1", Peer.group("cid-group-fake"), List.of(noMentionId))
                        .senderId("fake-open-id-not-staff")
                        .build();
        assertEquals("", DingTalkGroupAskerMention.realMentionStaffId(inboundNoId));

        Msg withMentionId =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("怎么用数据中台")
                        .metadata(
                                Map.of(
                                        "mentioned",
                                        Boolean.FALSE,
                                        "senderStaffId",
                                        "fake-open-id-not-staff",
                                        "mentionUserId",
                                        "fake-staff-002"))
                        .build();
        InboundMessage inboundWithId =
                InboundMessage.builder("dt-1", Peer.group("cid-group-fake"), List.of(withMentionId))
                        .senderId("fake-open-id-not-staff")
                        .build();
        assertEquals("fake-staff-002", DingTalkGroupAskerMention.realMentionStaffId(inboundWithId));
    }

    private static InboundMessage groupInbound(String staffId, String nick) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("怎么用")
                        .metadata(Map.of("senderStaffId", staffId, "senderNick", nick))
                        .build();
        return InboundMessage.builder("dt-1", Peer.group("cid-group-fake"), List.of(msg))
                .senderId(staffId)
                .build();
    }
}
