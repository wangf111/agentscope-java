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

import io.agentscope.core.message.Msg;
import io.agentscope.harness.agent.gateway.Gateway;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.ChannelConfig;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import java.util.List;
import java.util.Optional;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Mono;

class DingTalkUserGroupInboundHandlerTest {

    @Test
    void acceptedMessageIsDispatchedOnce() {
        RecordingChannel channel = new RecordingChannel();
        DingTalkUserGroupInboundHandler handler =
                new DingTalkUserGroupInboundHandler(id -> Optional.of(channel));
        DingTalkUserGroupIntake.Request request = selfQuestion();

        assertEquals("dispatched", handler.handle(request));
        assertEquals("duplicate", handler.handle(request));
        assertEquals(1, channel.dispatched.size());
        assertEquals("我能怎么样使用数据中台", channel.dispatched.get(0).messages().get(0).getTextContent());
    }

    @Test
    void missingChannelDoesNotConsumeTheMessage() {
        DingTalkUserGroupInboundHandler handler =
                new DingTalkUserGroupInboundHandler(id -> Optional.empty());
        DingTalkUserGroupIntake.Request request = selfQuestion();

        assertEquals("channel_unavailable", handler.handle(request));
        assertEquals("channel_unavailable", handler.handle(request));
    }

    private static DingTalkUserGroupIntake.Request selfQuestion() {
        return new DingTalkUserGroupIntake.Request(
                "ch_128ddaa1ddd2",
                "cid2i0f1luH2viCzkWxc8SjdA==",
                "msg-self-1",
                "万广丰",
                "D7cMvzcSSr0BUwYzFlN28MHCSRpc6wedw",
                "275251301719965912",
                "我能怎么样使用数据中台",
                "测试-wgf-1",
                "D7cMvzcSSr0BE6XB12ut8qZ0wqyIbx7MV");
    }

    private static final class RecordingChannel implements Channel {
        private final List<InboundMessage> dispatched = new CopyOnWriteArrayList<>();

        @Override
        public String channelId() {
            return "ch_128ddaa1ddd2";
        }

        @Override
        public ChannelConfig config() {
            return ChannelConfig.of("ch_128ddaa1ddd2", "agent-1");
        }

        @Override
        public void init(Gateway gateway) {}

        @Override
        public void start() {}

        @Override
        public void stop() {}

        @Override
        public Mono<Msg> dispatch(InboundMessage message) {
            dispatched.add(message);
            return Mono.empty();
        }

        @Override
        public void deliver(OutboundAddress address, List<Msg> messages) {}
    }
}
