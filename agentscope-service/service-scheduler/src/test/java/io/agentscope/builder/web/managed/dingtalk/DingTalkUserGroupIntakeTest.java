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
import static org.junit.jupiter.api.Assertions.assertTrue;

import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import java.util.Map;
import java.util.Optional;
import org.junit.jupiter.api.Test;

class DingTalkUserGroupIntakeTest {

    @Test
    void unmentionedSelfMessageBecomesUnmentionedGroupInbound() {
        Optional<InboundMessage> inbound =
                DingTalkUserGroupIntake.accept(
                        request(
                                "我能怎么样使用数据中台",
                                "万广丰",
                                "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
                                "275251301719965912"));

        assertTrue(inbound.isPresent());
        InboundMessage message = inbound.get();
        assertEquals("ch_128ddaa1ddd2", message.accountId());
        assertEquals(PeerKind.GROUP, message.peer().kind());
        assertEquals("cid2i0f1luH2viCzkWxc8SjdA==", message.peer().id());
        assertEquals("275251301719965912", message.senderId());
        assertEquals("我能怎么样使用数据中台", message.messages().get(0).getTextContent());
        Map<String, Object> metadata = message.messages().get(0).getMetadata();
        assertEquals(Boolean.FALSE, metadata.get("mentioned"));
        assertEquals("万广丰", metadata.get("senderNick"));
        assertEquals("275251301719965912", metadata.get("senderStaffId"));
        assertEquals("msg-self-1", metadata.get("channelMessageId"));
        assertEquals("cid2i0f1luH2viCzkWxc8SjdA==", metadata.get("conversationId"));
    }

    @Test
    void robotMessageAndAlreadyMentionedBotAreIgnored() {
        assertTrue(
                DingTalkUserGroupIntake.accept(
                                request("你好", "测试-wgf-1", "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV", ""))
                        .isEmpty());
        assertTrue(
                DingTalkUserGroupIntake.accept(
                                request(
                                        "@测试-wgf-1 你好",
                                        "万广丰",
                                        "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
                                        "275251301719965912"))
                        .isEmpty());
    }

    @Test
    void mentionUserIdIsStoredSeparatelyWithoutChangingSenderStaffId() {
        DingTalkUserGroupIntake.Request req =
                new DingTalkUserGroupIntake.Request(
                        "ch_fake_1",
                        "fake-cid-1",
                        "fake-msg-1",
                        "测试用户B",
                        "fake-open-id-b",
                        "fake-open-id-b",
                        "知识库问题",
                        "测试机器人",
                        "fake-bot-open-id",
                        "fake-staff-b");
        Optional<InboundMessage> inbound = DingTalkUserGroupIntake.accept(req);
        assertTrue(inbound.isPresent());
        assertEquals("fake-open-id-b", inbound.get().senderId());
        Map<String, Object> metadata = inbound.get().messages().get(0).getMetadata();
        assertEquals("fake-open-id-b", metadata.get("senderStaffId"));
        assertEquals("fake-staff-b", metadata.get("mentionUserId"));
        assertEquals("fake-staff-b", DingTalkGroupAskerMention.realMentionStaffId(inbound.get()));

        DingTalkUserGroupIntake.Request reqNoMention =
                new DingTalkUserGroupIntake.Request(
                        "ch_fake_1",
                        "fake-cid-1",
                        "fake-msg-2",
                        "测试用户C",
                        "fake-open-id-c",
                        "fake-open-id-c",
                        "知识库问题",
                        "测试机器人",
                        "fake-bot-open-id",
                        "");
        Optional<InboundMessage> inboundNoMention = DingTalkUserGroupIntake.accept(reqNoMention);
        assertTrue(inboundNoMention.isPresent());
        assertEquals("", DingTalkGroupAskerMention.realMentionStaffId(inboundNoMention.get()));
    }

    private static DingTalkUserGroupIntake.Request request(
            String text, String nick, String openId, String staffId) {
        return new DingTalkUserGroupIntake.Request(
                "ch_128ddaa1ddd2",
                "cid2i0f1luH2viCzkWxc8SjdA==",
                "msg-self-1",
                nick,
                openId,
                staffId,
                text,
                "测试-wgf-1",
                "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV");
    }
}
