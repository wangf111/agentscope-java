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

import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.managed.ChannelProgressConfig;
import io.agentscope.builder.web.managed.DingTalkAiCardClient;
import io.agentscope.core.message.Msg;
import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import io.agentscope.extensions.channel.dingtalk.DingTalkOutboundClient;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import io.agentscope.harness.agent.gateway.channel.PeerKind;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.http.MediaType;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/**
 * Sends DingTalk group replies with real @ mentions:
 *
 * <ul>
 *   <li>Standard @-bot group replies: via inbound {@code sessionWebhook} with top-level {@code
 *       at.atUserIds} and {@code @<senderStaffId>} in body.
 *   <li>Unmentioned knowledge auto-answer ({@code mentioned=false}): via one-shot AI Card with
 *       {@code imGroupOpenDeliverModel.atUserIds} and {@code cardAtUserIds} using {@code
 *       mentionUserId}.
 *   <li>Fallback: clean Markdown via {@code POST /v1.0/robot/groupMessages/send} without fake
 *       {@code <font>} @ markup or quote blocks.
 * </ul>
 */
public final class DingTalkGroupQuoteReply {

    private static final Logger log = LoggerFactory.getLogger(DingTalkGroupQuoteReply.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final WebClient client;
    private final DingTalkAccessTokenProvider tokenProvider;
    private final String robotCode;
    private final DingTalkWebhookReplyClient webhookClient;
    private final DingTalkReplyContextStore replyContextStore;
    private final DingTalkAiCardClient aiCardClient;
    private final ChannelProgressConfig progressConfig;

    public DingTalkGroupQuoteReply(
            String apiBase, DingTalkAccessTokenProvider tokenProvider, String robotCode) {
        this(apiBase, tokenProvider, robotCode, new DingTalkWebhookReplyClient(), null, null, null);
    }

    public DingTalkGroupQuoteReply(
            String apiBase,
            DingTalkAccessTokenProvider tokenProvider,
            String robotCode,
            DingTalkWebhookReplyClient webhookClient,
            DingTalkReplyContextStore replyContextStore) {
        this(apiBase, tokenProvider, robotCode, webhookClient, replyContextStore, null, null);
    }

    public DingTalkGroupQuoteReply(
            String apiBase,
            DingTalkAccessTokenProvider tokenProvider,
            String robotCode,
            DingTalkWebhookReplyClient webhookClient,
            DingTalkReplyContextStore replyContextStore,
            DingTalkAiCardClient aiCardClient,
            ChannelProgressConfig progressConfig) {
        this.client = WebClient.builder().baseUrl(apiBase).build();
        this.tokenProvider = tokenProvider;
        this.robotCode = robotCode;
        this.webhookClient =
                webhookClient == null ? new DingTalkWebhookReplyClient() : webhookClient;
        this.replyContextStore = replyContextStore;
        this.aiCardClient = aiCardClient;
        this.progressConfig = progressConfig;
    }

    public record QuoteTarget(String openMessageId, String senderOpenDingTalkId) {}

    public static Optional<QuoteTarget> quoteTarget(InboundMessage inbound) {
        if (inbound == null
                || inbound.peer() == null
                || inbound.peer().kind() != PeerKind.GROUP
                || inbound.messages() == null) {
            return Optional.empty();
        }
        String messageId = "";
        String senderId = "";
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            messageId = firstNonBlank(messageId, metadata(msg, "channelMessageId"));
            senderId = firstNonBlank(senderId, metadata(msg, "rawSenderId"));
        }
        if (messageId.isBlank() || senderId.isBlank()) {
            return Optional.empty();
        }
        return Optional.of(new QuoteTarget(messageId, senderId));
    }

    public Mono<Void> send(
            OutboundAddress address,
            InboundMessage inbound,
            Msg reply,
            DingTalkOutboundClient fallback) {
        if (reply == null) {
            return Mono.empty();
        }
        if (inbound == null || inbound.peer() == null || inbound.peer().kind() != PeerKind.GROUP) {
            return fallback == null ? Mono.empty() : fallback.send(address, List.of(reply));
        }
        String text = reply.getTextContent();
        if (text == null || text.isBlank()) {
            return Mono.empty();
        }
        if (DingTalkGroupAskerMention.isAutoAnswer(inbound)) {
            return sendAutoAnswerCardOrFallback(address, inbound, reply, text, fallback);
        }
        String channelId = inbound.channelId();
        String messageId = inboundMetadata(inbound, "channelMessageId");
        String conversationId = groupConversationId(address);
        if (replyContextStore != null) {
            DingTalkReplyContextStore.TakeResult taken =
                    replyContextStore.take(channelId, messageId, conversationId);
            String staffId = DingTalkGroupAskerMention.realMentionStaffId(inbound);
            if (staffId.isBlank() && taken.context() != null) {
                staffId = taken.context().senderStaffId();
            }
            if (staffId.isBlank()) {
                log.warn("DingTalk group real-@ fallback: reason=missing_staff_id");
                return sendFallbackMarkdown(address, reply, fallback);
            }
            if (taken.status() == DingTalkReplyContextStore.Status.VALID) {
                String displayName = DingTalkGroupAskerMention.displayName(inbound, staffId);
                return webhookClient
                        .sendGroupReply(
                                taken.context().sessionWebhook(), staffId, displayName, text)
                        .onErrorResume(
                                err -> {
                                    log.warn(
                                            "DingTalk group real-@ fallback:"
                                                    + " reason=webhook_send_failed");
                                    return sendFallbackMarkdown(address, reply, fallback);
                                });
            }
            String reason =
                    switch (taken.status()) {
                        case EXPIRED -> "webhook_expired";
                        case CONVERSATION_MISMATCH -> "webhook_conversation_mismatch";
                        default -> "webhook_missing";
                    };
            log.warn("DingTalk group real-@ fallback: reason={}", reason);
            return sendFallbackMarkdown(address, reply, fallback);
        }
        log.warn("DingTalk group real-@ fallback: reason=webhook_missing");
        return sendFallbackMarkdown(address, reply, fallback);
    }

    private Mono<Void> sendAutoAnswerCardOrFallback(
            OutboundAddress address,
            InboundMessage inbound,
            Msg reply,
            String text,
            DingTalkOutboundClient fallback) {
        String mentionUserId = DingTalkGroupAskerMention.realMentionStaffId(inbound);
        if (mentionUserId.isBlank()) {
            log.warn("DingTalk group real-@ fallback: reason=missing_mention_user_id");
            return sendFallbackMarkdown(address, reply, fallback);
        }
        if (aiCardClient == null
                || progressConfig == null
                || !progressConfig.hasAiCardCredentials()) {
            log.warn("DingTalk group real-@ fallback: reason=card_config_missing");
            return sendFallbackMarkdown(address, reply, fallback);
        }
        String displayName = DingTalkGroupAskerMention.displayName(inbound, mentionUserId);
        return Mono.fromRunnable(
                        () ->
                                aiCardClient.sendOneShotGroupAnswerCard(
                                        progressConfig, address, mentionUserId, displayName, text))
                .subscribeOn(Schedulers.boundedElastic())
                .then()
                .onErrorResume(
                        err -> {
                            log.warn("DingTalk group real-@ fallback: reason=card_deliver_failed");
                            return sendFallbackMarkdown(address, reply, fallback);
                        });
    }

    public Mono<Void> sendFallbackMarkdown(
            OutboundAddress address, Msg reply, DingTalkOutboundClient fallback) {
        if (reply == null) {
            return Mono.empty();
        }
        String conversationId = groupConversationId(address);
        if (conversationId.isBlank()) {
            return fallback == null ? Mono.empty() : fallback.send(address, List.of(reply));
        }
        return sendGroupMarkdown(conversationId, reply)
                .onErrorResume(
                        err -> {
                            log.warn(
                                    "DingTalk group markdown fallback failed, trying outbound"
                                            + " client: reason=group_markdown_failed");
                            return fallback == null
                                    ? Mono.error(err)
                                    : fallback.send(address, List.of(reply));
                        });
    }

    private Mono<Void> sendGroupMarkdown(String conversationId, Msg reply) {
        String text = reply.getTextContent();
        if (text == null || text.isBlank()) {
            return Mono.empty();
        }
        Map<String, Object> param = new LinkedHashMap<>();
        param.put("title", "Agent");
        param.put("text", text);
        String msgParam;
        try {
            msgParam = MAPPER.writeValueAsString(param);
        } catch (Exception e) {
            return Mono.error(new IllegalStateException("Failed to encode DingTalk msgParam", e));
        }
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("robotCode", robotCode);
        body.put("msgKey", "sampleMarkdown");
        body.put("msgParam", msgParam);
        body.put("openConversationId", conversationId);
        return Mono.defer(tokenProvider::token)
                .flatMap(
                        token ->
                                client.post()
                                        .uri("/v1.0/robot/groupMessages/send")
                                        .header("x-acs-dingtalk-access-token", token)
                                        .contentType(MediaType.APPLICATION_JSON)
                                        .bodyValue(body)
                                        .retrieve()
                                        .bodyToMono(String.class)
                                        .timeout(Duration.ofSeconds(10))
                                        .doOnError(
                                                err -> {
                                                    String msg = err.getMessage();
                                                    if (msg != null
                                                            && (msg.contains("AccessToken")
                                                                    || msg.contains("token"))) {
                                                        tokenProvider.invalidate();
                                                    }
                                                })
                                        .then());
    }

    private static String groupConversationId(OutboundAddress address) {
        if (address == null || address.to() == null) {
            return "";
        }
        String to = address.to();
        int sep = to.indexOf(':');
        if (sep < 0) {
            return "";
        }
        String rest = to.substring(sep + 1);
        int sep2 = rest.indexOf(':');
        if (sep2 < 0) {
            return "";
        }
        String kind = rest.substring(0, sep2);
        if (!"GROUP".equalsIgnoreCase(kind)) {
            return "";
        }
        return rest.substring(sep2 + 1);
    }

    private static String inboundMetadata(InboundMessage inbound, String key) {
        if (inbound == null || inbound.messages() == null) {
            return "";
        }
        for (Msg msg : inbound.messages()) {
            if (msg == null || msg.getMetadata() == null) {
                continue;
            }
            String v = metadata(msg, key);
            if (!v.isBlank()) {
                return v;
            }
        }
        return "";
    }

    private static String metadata(Msg msg, String key) {
        Object value = msg.getMetadata().get(key);
        return value == null ? "" : String.valueOf(value).trim();
    }

    private static String firstNonBlank(String current, String next) {
        return current == null || current.isBlank() ? (next == null ? "" : next) : current;
    }
}
