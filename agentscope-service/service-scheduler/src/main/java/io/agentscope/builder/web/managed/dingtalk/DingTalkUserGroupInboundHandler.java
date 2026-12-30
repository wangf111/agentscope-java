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

import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import java.util.Optional;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;

/** Dispatches personal-avatar group messages through the live DingTalk robot channel. */
@Component
public class DingTalkUserGroupInboundHandler {

    private static final Logger log =
            LoggerFactory.getLogger(DingTalkUserGroupInboundHandler.class);

    private final Function<String, Optional<Channel>> channels;
    private final ConcurrentHashMap<String, Boolean> seen = new ConcurrentHashMap<>();

    @Autowired
    public DingTalkUserGroupInboundHandler(ChannelManager channelManager) {
        this(channelManager::getChannel);
    }

    DingTalkUserGroupInboundHandler(Function<String, Optional<Channel>> channels) {
        this.channels = channels;
    }

    public String handle(DingTalkUserGroupIntake.Request request) {
        Optional<InboundMessage> inbound = DingTalkUserGroupIntake.accept(request);
        if (inbound.isEmpty()) {
            return "ignored";
        }
        String channelId = request.channelId().trim();
        Optional<Channel> channel = channels.apply(channelId);
        if (channel.isEmpty()) {
            return "channel_unavailable";
        }
        String dedupeKey = channelId + "|" + request.messageId().trim();
        if (seen.putIfAbsent(dedupeKey, Boolean.TRUE) != null) {
            return "duplicate";
        }
        channel.get()
                .dispatch(inbound.get())
                .doOnError(
                        err ->
                                log.warn(
                                        "DingTalk user-group dispatch failed channel='{}': {}",
                                        channelId,
                                        err.getClass().getSimpleName()))
                .subscribe();
        return "dispatched";
    }
}
