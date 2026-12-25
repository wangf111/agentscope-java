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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.LinkedHashMap;
import java.util.Map;
import org.junit.jupiter.api.Test;

class SessionTurnRunnerSpeakerTest {

    @Test
    void injectsFullSpeakerContextIntoModelInput() {
        Map<String, Object> speaker = new LinkedHashMap<>();
        speaker.put("displayName", "王小明");
        speaker.put("username", "wangxm");
        speaker.put("dingtalkNick", "小明(钉钉)");
        speaker.put("senderStaffId", "staff-007");

        String formatted = SessionTurnRunner.formatUserInputWithSpeaker("我是谁？", speaker);
        assertTrue(formatted.contains("[当前说话人身份]"));
        assertTrue(formatted.contains("系统用户显示名: 王小明"));
        assertTrue(formatted.contains("系统用户名: wangxm"));
        assertTrue(formatted.contains("钉钉昵称: 小明(钉钉)"));
        assertTrue(formatted.contains("钉钉员工ID: staff-007"));
        assertTrue(formatted.endsWith("我是谁？"));
    }

    @Test
    void degradesGracefullyWhenFieldsMissing() {
        Map<String, Object> partial = Map.of("dingtalkNick", "仅昵称");
        String formatted = SessionTurnRunner.formatUserInputWithSpeaker("你好", partial);
        assertTrue(formatted.contains("钉钉昵称: 仅昵称"));
        assertFalse(formatted.contains("系统用户显示名"));
        assertFalse(formatted.contains("系统用户名"));
        assertFalse(formatted.contains("钉钉员工ID"));
        assertTrue(formatted.endsWith("你好"));
    }

    @Test
    void returnsOriginalMessageWhenSpeakerAbsentOrEmpty() {
        assertEquals("原始消息", SessionTurnRunner.formatUserInputWithSpeaker("原始消息", null));
        assertEquals("原始消息", SessionTurnRunner.formatUserInputWithSpeaker("原始消息", Map.of()));
        assertEquals(
                "原始消息",
                SessionTurnRunner.formatUserInputWithSpeaker(
                        "原始消息", Map.of("displayName", "   ", "username", "")));
    }

    @Test
    void extractsSpeakerFromUserMessagePayloadWithoutAlteringText() {
        Map<String, Object> payload =
                Map.of("text", "我是谁", "speaker", Map.of("displayName", "李四", "dingtalkNick", "老李"));
        assertEquals("我是谁", DataSessionService.extractUserMessage(payload));
        Map<String, Object> speaker = DataSessionService.extractSpeaker(payload);
        assertEquals("李四", speaker.get("displayName"));
        assertEquals("老李", speaker.get("dingtalkNick"));
        assertTrue(DataSessionService.extractSpeaker(Map.of("text", "hi")).isEmpty());
    }
}
