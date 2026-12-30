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

/**
 * Sends a DingTalk group reply as a Markdown quote of the original user message. Quote fields follow
 * the robot group-send contract used by DingTalk Workspace: {@code referenceOpenMessageId} plus
 * {@code srcMsgSendOpenDingTalkId}. Direct chats and missing quote ids fall back to the ordinary
 * outbound client. A failed quote send also falls back so the answer is still delivered.
 */
public final class DingTalkGroupQuoteReply {

    private static final Logger log = LoggerFactory.getLogger(DingTalkGroupQuoteReply.class);
    private static final ObjectMapper MAPPER = new ObjectMapper();

    private final WebClient client;
    private final DingTalkAccessTokenProvider tokenProvider;
    private final String robotCode;

    public DingTalkGroupQuoteReply(
            String apiBase, DingTalkAccessTokenProvider tokenProvider, String robotCode) {
        this.client = WebClient.builder().baseUrl(apiBase).build();
        this.tokenProvider = tokenProvider;
        this.robotCode = robotCode;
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
        Msg mentioned = DingTalkGroupAskerMention.decorate(inbound, reply);
        Optional<QuoteTarget> target = quoteTarget(inbound);
        if (target.isEmpty() || fallback == null) {
            return sendGroupOrFallback(address, inbound, mentioned, fallback, null);
        }
        return sendGroupMarkdown(address, inbound, mentioned, target.get())
                .onErrorResume(
                        err -> {
                            log.warn(
                                    "DingTalk group quote reply failed, falling back to ordinary"
                                            + " send: {}",
                                    err.getClass().getSimpleName());
                            return sendGroupOrFallback(address, inbound, mentioned, fallback, null);
                        });
    }

    private Mono<Void> sendGroupOrFallback(
            OutboundAddress address,
            InboundMessage inbound,
            Msg reply,
            DingTalkOutboundClient fallback,
            QuoteTarget target) {
        if (DingTalkGroupAskerMention.atUserIds(inbound).isEmpty()
                || groupConversationId(address).isBlank()) {
            return fallback == null ? Mono.empty() : fallback.send(address, List.of(reply));
        }
        return sendGroupMarkdown(address, inbound, reply, target)
                .onErrorResume(
                        err ->
                                fallback == null
                                        ? Mono.error(err)
                                        : fallback.send(address, List.of(reply)));
    }

    private Mono<Void> sendGroupMarkdown(
            OutboundAddress address, InboundMessage inbound, Msg reply, QuoteTarget target) {
        String text = reply.getTextContent();
        if (text == null || text.isBlank()) {
            return Mono.empty();
        }
        String conversationId = groupConversationId(address);
        if (conversationId.isBlank()) {
            return Mono.error(
                    new IllegalArgumentException("DingTalk group conversation id missing"));
        }
        Map<String, Object> param = new LinkedHashMap<>();
        param.put("title", "Agent");
        param.put("text", text);
        List<String> atUserIds = DingTalkGroupAskerMention.atUserIds(inbound);
        if (!atUserIds.isEmpty()) {
            Map<String, Object> at = new LinkedHashMap<>();
            at.put("atUserIds", atUserIds);
            at.put("isAtAll", false);
            param.put("at", at);
        }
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
        if (target != null) {
            body.put("referenceOpenMessageId", target.openMessageId());
            body.put("srcMsgSendOpenDingTalkId", target.senderOpenDingTalkId());
        }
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

    private static String metadata(Msg msg, String key) {
        Object value = msg.getMetadata().get(key);
        return value == null ? "" : String.valueOf(value).trim();
    }

    private static String firstNonBlank(String current, String next) {
        return current == null || current.isBlank() ? (next == null ? "" : next) : current;
    }
}
