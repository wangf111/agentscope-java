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

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.managed.ChannelProgressConfig;
import io.agentscope.builder.web.managed.DingTalkAiCardClient;
import io.agentscope.core.message.Msg;
import io.agentscope.extensions.channel.common.BotLoopGuard;
import io.agentscope.extensions.channel.common.IdempotencyStore;
import io.agentscope.extensions.channel.common.InMemoryAccessTokenStore;
import io.agentscope.extensions.channel.common.InboundEventDeduplicator;
import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import io.agentscope.extensions.channel.dingtalk.DingTalkChannel;
import io.agentscope.extensions.channel.dingtalk.DingTalkChannelProperties;
import io.agentscope.extensions.channel.dingtalk.DingTalkInboundMapper;
import io.agentscope.extensions.channel.dingtalk.DingTalkOutboundClient;
import io.agentscope.harness.agent.gateway.Gateway;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.ChannelConfig;
import io.agentscope.harness.agent.gateway.channel.ChannelRouter;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import io.agentscope.harness.agent.gateway.channel.RouteResult;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Mono;

/**
 * Scheduler-side DingTalk channel adapter that swaps the upstream stream client for {@link
 * ResilientDingTalkStreamClient} without modifying {@code agentscope-extensions}.
 *
 * <p>In {@code http} mode it delegates entirely to the native {@link DingTalkChannel} (so the
 * callback registry keeps working). In {@code stream} mode it reuses the upstream properties,
 * token provider, outbound client, inbound mapper, idempotency store, bot-loop guard and router,
 * and mirrors the native intake and delivery behaviour.
 */
public final class ResilientDingTalkChannel implements Channel, ChannelRuntimeHealth {

    private static final Logger log = LoggerFactory.getLogger(ResilientDingTalkChannel.class);

    private final String channelId;
    private final DingTalkChannel delegate;
    private final ChannelConfig config;
    private final DingTalkChannelProperties properties;
    private final DingTalkOutboundClient outboundClient;
    private final DingTalkGroupQuoteReply quoteReply;
    private final DingTalkReplyContextStore replyContextStore;
    private final DingTalkThinkingEmotion thinkingEmotion;
    private final DingTalkInboundMapper mapper;
    private final InboundEventDeduplicator idempotency;
    private final BotLoopGuard botLoopGuard;
    private final ChannelRouter router;
    private final ResilientDingTalkStreamClient streamClient;

    private volatile Gateway gateway;
    private volatile boolean started;

    private ResilientDingTalkChannel(
            String channelId,
            DingTalkChannel delegate,
            ChannelConfig config,
            DingTalkChannelProperties properties,
            DingTalkOutboundClient outboundClient,
            DingTalkGroupQuoteReply quoteReply,
            DingTalkReplyContextStore replyContextStore,
            DingTalkThinkingEmotion thinkingEmotion,
            DingTalkInboundMapper mapper,
            InboundEventDeduplicator idempotency,
            BotLoopGuard botLoopGuard,
            ChannelRouter router,
            ResilientDingTalkStreamClient streamClient) {
        this.channelId = channelId;
        this.delegate = delegate;
        this.config = config;
        this.properties = properties;
        this.outboundClient = outboundClient;
        this.quoteReply = quoteReply;
        this.replyContextStore = replyContextStore;
        this.thinkingEmotion = thinkingEmotion;
        this.mapper = mapper;
        this.idempotency = idempotency;
        this.botLoopGuard = botLoopGuard;
        this.router = router;
        this.streamClient = streamClient;
    }

    /** Builds the adapter with process-local idempotency and token stores. */
    public static ResilientDingTalkChannel fromProperties(
            String channelId,
            ChannelConfig routing,
            Map<String, Object> rawProperties,
            DingTalkStreamKeepaliveOptions options) {
        return fromProperties(channelId, routing, rawProperties, new IdempotencyStore(), options);
    }

    /** Builds the adapter with a caller-supplied deduplicator. */
    public static ResilientDingTalkChannel fromProperties(
            String channelId,
            ChannelConfig routing,
            Map<String, Object> rawProperties,
            InboundEventDeduplicator idempotency,
            DingTalkStreamKeepaliveOptions options) {
        Objects.requireNonNull(channelId, "channelId");
        DingTalkChannelProperties props = DingTalkChannelProperties.from(channelId, rawProperties);
        if (DingTalkChannelProperties.MODE_HTTP.equals(props.mode())) {
            DingTalkChannel nativeChannel =
                    DingTalkChannel.fromProperties(
                            channelId,
                            routing,
                            rawProperties,
                            idempotency,
                            new InMemoryAccessTokenStore());
            return new ResilientDingTalkChannel(
                    channelId,
                    nativeChannel,
                    routing,
                    props,
                    null,
                    null,
                    null,
                    null,
                    null,
                    idempotency,
                    null,
                    null,
                    null);
        }
        DingTalkAccessTokenProvider tokenProvider =
                new DingTalkAccessTokenProvider(
                        props.apiBase(),
                        props.appKey(),
                        props.appSecret(),
                        new InMemoryAccessTokenStore());
        DingTalkOutboundClient outbound =
                new DingTalkOutboundClient(props.apiBase(), tokenProvider, props.robotCode());
        DingTalkReplyContextStore replyContextStore =
                new DingTalkReplyContextStore(
                        DingTalkReplyContextStore.isLoopbackApiBase(props.apiBase()));
        DingTalkWebhookReplyClient webhookReplyClient = new DingTalkWebhookReplyClient();
        ChannelProgressConfig progressConfig = ChannelProgressConfig.fromProperties(rawProperties);
        DingTalkAiCardClient aiCardClient = new DingTalkAiCardClient(new ObjectMapper());
        DingTalkGroupQuoteReply quoteReply =
                new DingTalkGroupQuoteReply(
                        props.apiBase(),
                        tokenProvider,
                        props.robotCode(),
                        webhookReplyClient,
                        replyContextStore,
                        aiCardClient,
                        progressConfig);
        DingTalkThinkingEmotion thinkingEmotion =
                new DingTalkThinkingEmotion(props.apiBase(), tokenProvider, props.robotCode());
        DingTalkInboundMapper mapper = new DingTalkInboundMapper(channelId, props.appKey());
        ResilientDingTalkChannel[] holder = new ResilientDingTalkChannel[1];
        ResilientDingTalkStreamClient client =
                new ResilientDingTalkStreamClient(
                        props,
                        payload -> holder[0].onInboundPayload(payload),
                        options,
                        null,
                        channelId);
        ResilientDingTalkChannel channel =
                new ResilientDingTalkChannel(
                        channelId,
                        null,
                        Objects.requireNonNull(routing, "routing"),
                        props,
                        outbound,
                        quoteReply,
                        replyContextStore,
                        thinkingEmotion,
                        mapper,
                        Objects.requireNonNull(idempotency, "idempotency"),
                        new BotLoopGuard(),
                        new ChannelRouter(routing.defaultAgentId()),
                        client);
        holder[0] = channel;
        return channel;
    }

    @Override
    public String channelId() {
        return channelId;
    }

    @Override
    public ChannelConfig config() {
        return delegate != null ? delegate.config() : config;
    }

    @Override
    public void init(Gateway gateway) {
        if (delegate != null) {
            delegate.init(gateway);
            return;
        }
        if (this.gateway == null) {
            this.gateway = Objects.requireNonNull(gateway, "gateway");
        }
    }

    @Override
    public void start() {
        started = true;
        if (delegate != null) {
            delegate.start();
            return;
        }
        streamClient.start();
        log.info(
                "DingTalk channel '{}' started in {} mode with resilient stream client",
                channelId,
                properties.mode());
    }

    @Override
    public void stop() {
        started = false;
        if (delegate != null) {
            delegate.stop();
            return;
        }
        streamClient.stop();
        log.info("DingTalk channel '{}' stopped", channelId);
    }

    @Override
    public Mono<Msg> dispatch(InboundMessage message) {
        if (delegate != null) {
            return delegate.dispatch(message);
        }
        Objects.requireNonNull(message, "message");
        Gateway g = gateway;
        if (g == null) {
            return Mono.error(
                    new IllegalStateException(
                            "DingTalkChannel '" + channelId + "' has no gateway"));
        }
        RouteResult route = router.resolveRoute(config, message);
        String openMsgId = inboundMetadata(message, "channelMessageId");
        String openConversationId = inboundConversationId(message);
        Mono<Void> attachThinking = attachThinking(openMsgId, openConversationId);
        Mono<Void> recallThinking = recallThinking(openMsgId, openConversationId);
        return attachThinking.then(
                g.run(
                                route.context(),
                                message.messages(),
                                route.outboundAddress(),
                                message.runtimeContext(),
                                message)
                        .flatMap(
                                reply ->
                                        sendReply(route.outboundAddress(), message, reply)
                                                .thenReturn(reply))
                        .flatMap(reply -> recallThinking.thenReturn(reply))
                        .switchIfEmpty(recallThinking.then(Mono.empty()))
                        .onErrorResume(err -> recallThinking.then(Mono.error(err)))
                        .doFinally(
                                signal -> {
                                    if (replyContextStore != null) {
                                        replyContextStore.remove(channelId, openMsgId);
                                    }
                                }));
    }

    @Override
    public void deliver(OutboundAddress address, List<Msg> messages) {
        if (delegate != null) {
            delegate.deliver(address, messages);
            return;
        }
        if (messages == null || messages.isEmpty()) {
            return;
        }
        outboundClient
                .send(address, messages)
                .doOnError(
                        err ->
                                log.warn(
                                        "DingTalk channel '{}' deliver failed: {}",
                                        channelId,
                                        err.getClass().getSimpleName()))
                .subscribe();
    }

    @Override
    public Mono<String> deliverWithReceipt(
            OutboundAddress address, Msg message, String deliveryId) {
        if (delegate != null) {
            return delegate.deliverWithReceipt(address, message, deliveryId);
        }
        return Channel.super.deliverWithReceipt(address, message, deliveryId);
    }

    @Override
    public boolean applyRoutingConfig(ChannelConfig newConfig) {
        if (delegate != null) {
            return delegate.applyRoutingConfig(newConfig);
        }
        return false;
    }

    @Override
    public HealthSnapshot healthSnapshot() {
        if (streamClient == null) {
            // http mode has no persistent stream; mirror lifecycle
            return new HealthSnapshot(started, 0L, 0L, 0L, 0L, null);
        }
        return streamClient.healthSnapshot();
    }

    void onInboundPayload(JsonNode payload) {
        Optional<String> msgId = DingTalkInboundMapper.extractMsgId(payload);
        if (msgId.isPresent() && !idempotency.firstSeen(channelId + "|" + msgId.get())) {
            log.debug(
                    "DingTalk dispatch: duplicate msgId={} (channelId='{}')",
                    msgId.get(),
                    channelId);
            return;
        }
        Optional<InboundMessage> inbound = mapper.map(payload);
        if (inbound.isEmpty()) {
            return;
        }
        InboundMessage in = inbound.get();
        if (!botLoopGuard.allow(in.peer().key())) {
            log.warn(
                    "DingTalk dispatch: bot-loop guard tripped for peer='{}' (channelId='{}')",
                    in.peer().key(),
                    channelId);
            return;
        }
        captureReplyContext(payload, in);
        dispatch(in)
                .doOnError(
                        err ->
                                log.warn(
                                        "DingTalk channel '{}' dispatch failed: {}",
                                        channelId,
                                        err.getClass().getSimpleName()))
                .subscribe();
    }

    DingTalkReplyContextStore replyContextStore() {
        return replyContextStore;
    }

    private void captureReplyContext(JsonNode payload, InboundMessage inbound) {
        if (replyContextStore == null
                || payload == null
                || inbound == null
                || inbound.peer() == null
                || inbound.peer().kind() != PeerKind.GROUP) {
            return;
        }
        String msgId = inboundMetadata(inbound, "channelMessageId");
        String webhook = textValue(payload, "sessionWebhook");
        long expiredAtMs = longValue(payload, "sessionWebhookExpiredTime");
        String staffId = textValue(payload, "senderStaffId");
        String conversationId = inboundConversationId(inbound);
        replyContextStore.put(channelId, msgId, webhook, expiredAtMs, staffId, conversationId);
    }

    private static String textValue(JsonNode payload, String field) {
        JsonNode node = payload.get(field);
        return (node == null || node.isNull()) ? "" : node.asText("");
    }

    private static long longValue(JsonNode payload, String field) {
        JsonNode node = payload.get(field);
        if (node == null || node.isNull()) {
            return 0L;
        }
        if (node.isNumber()) {
            return node.asLong(0L);
        }
        try {
            return Long.parseLong(node.asText("").trim());
        } catch (NumberFormatException ex) {
            return 0L;
        }
    }

    private Mono<Void> attachThinking(String openMsgId, String openConversationId) {
        return thinkingEmotion == null
                ? Mono.empty()
                : thinkingEmotion.attach(openMsgId, openConversationId);
    }

    private Mono<Void> recallThinking(String openMsgId, String openConversationId) {
        return thinkingEmotion == null
                ? Mono.empty()
                : thinkingEmotion.recall(openMsgId, openConversationId);
    }

    private static String inboundConversationId(InboundMessage inbound) {
        if (inbound == null || inbound.peer() == null) {
            return "";
        }
        String fromMeta = inboundMetadata(inbound, "conversationId");
        if (!fromMeta.isBlank()) {
            return fromMeta;
        }
        return inbound.peer().kind() == PeerKind.GROUP ? inbound.peer().id() : "";
    }

    private static String inboundMetadata(InboundMessage inbound, String key) {
        if (inbound == null || inbound.messages() == null) {
            return "";
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            Object value = msg.getMetadata().get(key);
            if (value != null && !String.valueOf(value).isBlank()) {
                return String.valueOf(value).trim();
            }
        }
        return "";
    }

    private Mono<Void> sendReply(OutboundAddress address, InboundMessage inbound, Msg reply) {
        if (reply == null) {
            return Mono.empty();
        }
        Mono<Void> send =
                quoteReply != null
                        ? quoteReply.send(address, inbound, reply, outboundClient)
                        : outboundClient.send(address, List.of(reply));
        return send.doOnError(
                err ->
                        log.warn(
                                "DingTalk channel '{}' reply send failed: {}",
                                channelId,
                                err.getClass().getSimpleName()));
    }
}
