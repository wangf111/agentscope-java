/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.managed;

import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.scheduling.annotation.EnableScheduling;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/** Authenticated, durable work intake. The control plane resolves the human identity and target. */
@Component
@EnableScheduling
public class ChannelWorkBridge {
    private static final Logger log = LoggerFactory.getLogger(ChannelWorkBridge.class);
    private final WebClient control;
    private final ManagedSessionChannelBridge chat;
    private final ChannelManager channels;
    private final ChannelProgressNotifier progressNotifier;

    public ChannelWorkBridge(
            @Qualifier("controlPlaneWebClient") WebClient control,
            ManagedSessionChannelBridge chat,
            ChannelManager channels) {
        this(control, chat, channels, null);
    }

    @Autowired
    public ChannelWorkBridge(
            @Qualifier("controlPlaneWebClient") WebClient control,
            ManagedSessionChannelBridge chat,
            ChannelManager channels,
            ChannelProgressNotifier progressNotifier) {
        this.control = control;
        this.chat = chat;
        this.channels = channels;
        this.progressNotifier = progressNotifier;
    }

    public Mono<Msg> receive(InboundMessage in) {
        if (in == null)
            return Mono.error(
                    new IllegalArgumentException("Normalized channel identity is required"));
        Msg message =
                in.messages().stream()
                        .filter(m -> m.getRole() == MsgRole.USER)
                        .reduce((first, last) -> last)
                        .orElse(null);
        if (message == null || message.getTextContent() == null) return Mono.empty();
        Map<String, Object> metadata =
                message.getMetadata() == null ? Map.of() : message.getMetadata();
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("channelId", in.channelId());
        body.put("accountId", empty(in.accountId()));
        body.put("senderId", empty(in.senderId()));
        body.put("peerKind", in.peer().kind().name());
        body.put("peerId", in.peer().id());
        body.put("messageId", metadata.getOrDefault("channelMessageId", ""));
        body.put("replyToId", metadata.getOrDefault("channelReplyToId", ""));
        body.put("threadId", metadata.getOrDefault("channelThreadId", ""));
        body.put("senderNick", stringMeta(metadata, "senderNick"));
        body.put("senderStaffId", stringMeta(metadata, "senderStaffId"));
        body.put("text", message.getTextContent());
        if (metadata.containsKey("mentioned")) {
            body.put("mentioned", mentionedFlag(metadata.get("mentioned")));
        }
        return control.post()
                .uri("/api/internal/channels/inbound")
                .bodyValue(body)
                .retrieve()
                .bodyToMono(Intake.class)
                .timeout(Duration.ofSeconds(10))
                .flatMap(
                        result -> {
                            if (Boolean.TRUE.equals(result.chat())) {
                                String chatText = chatText(result, message.getTextContent());
                                boolean autoAnswer = Boolean.TRUE.equals(result.autoAnswer());
                                ChannelProgressNotifier.ProgressSession progress =
                                        !autoAnswer && progressNotifier != null
                                                ? progressNotifier.startTurn(in)
                                                : ChannelProgressNotifier.ProgressSession.noop();
                                if (progress.isNoop()) {
                                    return chat.dispatchAndAwaitReply(
                                                    result.ownerId(),
                                                    result.agentId(),
                                                    result.externalKey(),
                                                    chatText,
                                                    result.speaker())
                                            .flatMap(
                                                    text ->
                                                            visibleReply(text)
                                                                    ? Mono.just(reply(text))
                                                                    : Mono.empty());
                                }
                                return Mono.fromRunnable(progress::onTurnAccepted)
                                        .subscribeOn(Schedulers.boundedElastic())
                                        .then(
                                                chat.dispatchAndAwaitReply(
                                                        result.ownerId(),
                                                        result.agentId(),
                                                        result.externalKey(),
                                                        chatText,
                                                        result.speaker(),
                                                        progress::onEvent))
                                        .onErrorResume(
                                                err ->
                                                        Mono.fromRunnable(
                                                                        () ->
                                                                                progress
                                                                                        .onTurnError(
                                                                                                err))
                                                                .subscribeOn(
                                                                        Schedulers.boundedElastic())
                                                                .then(Mono.error(err)))
                                        .flatMap(
                                                rawReply ->
                                                        Mono.fromCallable(
                                                                        () ->
                                                                                progress
                                                                                        .onFinalReply(
                                                                                                rawReply))
                                                                .subscribeOn(
                                                                        Schedulers
                                                                                .boundedElastic()))
                                        .flatMap(
                                                finalText ->
                                                        visibleReply(finalText)
                                                                ? Mono.just(reply(finalText))
                                                                : Mono.empty());
                            }
                            return result.reply() == null || result.reply().isBlank()
                                    ? Mono.empty()
                                    : Mono.just(reply(result.reply()));
                        });
    }

    /** A claimed delivery is never reported as accepted until the provider returns a message ID. */
    @Scheduled(fixedDelayString = "${builder.scheduler.channel-delivery-poll-ms:1000}")
    public void deliverPending() {
        try {
            Delivery d =
                    control.post()
                            .uri("/api/internal/channels/deliveries/claim")
                            .retrieve()
                            .bodyToMono(Delivery.class)
                            .block(Duration.ofSeconds(15));
            if (d == null) return;
            String messageId;
            try {
                var channel =
                        channels.getChannel(d.channelId())
                                .orElseThrow(
                                        () ->
                                                new IllegalStateException(
                                                        "Channel transport unavailable"));
                OutboundAddress address =
                        new OutboundAddress(
                                d.channelId(),
                                d.accountId(),
                                d.channelId() + ":" + d.peerKind() + ":" + d.peerId(),
                                d.threadId() == null || d.threadId().isBlank()
                                        ? null
                                        : d.threadId());
                messageId =
                        channel.deliverWithReceipt(address, reply(d.text()), d.id())
                                .block(Duration.ofSeconds(30));
                if (messageId == null || messageId.isBlank())
                    throw new IllegalStateException("Provider receipt missing");
            } catch (Exception failure) {
                receipt(
                        d,
                        Map.of(
                                "leaseToken",
                                d.leaseToken(),
                                "error",
                                failure.getClass().getSimpleName()));
                return;
            }
            // If persistence fails the lease expires. The next worker reuses the delivery ID
            // as provider idempotency key; it never invents a second logical notification.
            receipt(d, Map.of("leaseToken", d.leaseToken(), "providerMessageId", messageId));
        } catch (Exception failure) {
            log.debug("Channel delivery worker will retry: {}", failure.getClass().getSimpleName());
        }
    }

    private void receipt(Delivery d, Map<String, String> body) {
        control.post()
                .uri("/api/internal/channels/deliveries/{id}/receipt", d.id())
                .bodyValue(body)
                .retrieve()
                .toBodilessEntity()
                .block(Duration.ofSeconds(10));
    }

    private static Msg reply(String text) {
        return Msg.builder().role(MsgRole.ASSISTANT).textContent(text).build();
    }

    private static String empty(String value) {
        return value == null ? "" : value;
    }

    private static String stringMeta(Map<String, Object> metadata, String key) {
        if (metadata == null) return "";
        Object val = metadata.get(key);
        return val == null ? "" : String.valueOf(val).trim();
    }

    static final String AUTO_ANSWER_SKIP = "__SKIP_GROUP_REPLY__";

    static final String AUTO_ANSWER_PREFIX =
            "[群聊自动答疑]\n这条消息没有@机器人。请先检索已接入的企业知识库。"
                    + "若知识库能明确回答，直接给出简洁答案，不要提及本说明。"
                    + "若知识库无法回答，请只回复："
                    + AUTO_ANSWER_SKIP
                    + "\n用户问题：\n";

    static String chatText(Intake result, String original) {
        if (result != null && Boolean.TRUE.equals(result.autoAnswer())) {
            return AUTO_ANSWER_PREFIX + (original == null ? "" : original);
        }
        return original;
    }

    static boolean visibleReply(String text) {
        if (text == null) {
            return false;
        }
        String trimmed = text.trim();
        return !trimmed.isEmpty() && !AUTO_ANSWER_SKIP.equals(trimmed);
    }

    private static boolean mentionedFlag(Object raw) {
        if (raw instanceof Boolean b) {
            return b;
        }
        return raw != null && Boolean.parseBoolean(String.valueOf(raw));
    }

    record Intake(
            Boolean accepted,
            Boolean chat,
            Boolean autoAnswer,
            String reply,
            String ownerId,
            String agentId,
            String externalKey,
            Map<String, Object> speaker) {}

    record Delivery(
            String id,
            String leaseToken,
            String channelId,
            String accountId,
            String peerKind,
            String peerId,
            String threadId,
            String text) {}
}
