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

import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.auth.InternalTokenAuthFilter;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.core.ParameterizedTypeReference;
import org.springframework.stereotype.Component;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/**
 * Bridges inbound IM channel turns (DingTalk, Feishu, WeCom, GitHub, GitLab, ...) into the
 * managed-session model across plane boundaries:
 *
 * <ol>
 *   <li>{@code POST /api/internal/sessions/find-or-create} on the <b>control plane</b> resolves
 *       (or creates and version-pins) the session for the channel conversation;
 *   <li>{@code POST /api/sessions/{id}/events} on the <b>data plane</b> posts the user message,
 *       which schedules the harness turn asynchronously;
 *   <li>{@code GET /api/sessions/{id}/events/stream} on the <b>data plane</b> is subscribed over
 *       SSE for real-time token/thinking/tool deltas, seamlessly falling back to persisted {@code
 *       GET /api/sessions/{id}/events?after=seq} polling if the stream disconnects or fails.
 * </ol>
 */
@Component
public class ManagedSessionChannelBridge {

    private static final Logger log = LoggerFactory.getLogger(ManagedSessionChannelBridge.class);

    private static final ParameterizedTypeReference<List<SessionEventDto>> EVENT_LIST =
            new ParameterizedTypeReference<>() {};

    static final List<String> POLL_EVENT_TYPES =
            List.of(
                    SessionEventTypes.AGENT_MESSAGE,
                    SessionEventTypes.AGENT_THINKING,
                    SessionEventTypes.AGENT_TOOL_USE,
                    SessionEventTypes.AGENT_MCP_TOOL_USE,
                    SessionEventTypes.AGENT_CUSTOM_TOOL_USE,
                    SessionEventTypes.SESSION_STATUS_IDLE,
                    SessionEventTypes.SESSION_STATUS_TERMINATED,
                    SessionEventTypes.SESSION_REQUIRES_ACTION,
                    SessionEventTypes.SESSION_ERROR);

    static final String TIMEOUT_REPLY = "回答超时，请稍后再问一次。";

    private final WebClient controlPlane;
    private final WebClient dataPlane;
    private final DataPlaneSessionEventStreamClient eventStreamClient;
    private final long replyTimeoutMs;
    private final long pollIntervalMs;

    public ManagedSessionChannelBridge(
            @Qualifier("controlPlaneWebClient") WebClient controlPlane,
            @Qualifier("dataPlaneWebClient") WebClient dataPlane,
            @Value("${builder.scheduler.reply-timeout-ms:120000}") long replyTimeoutMs,
            @Value("${builder.scheduler.poll-interval-ms:1000}") long pollIntervalMs) {
        this(
                controlPlane,
                dataPlane,
                new DataPlaneSessionEventStreamClient(dataPlane, new ObjectMapper()),
                replyTimeoutMs,
                pollIntervalMs);
    }

    @Autowired
    public ManagedSessionChannelBridge(
            @Qualifier("controlPlaneWebClient") WebClient controlPlane,
            @Qualifier("dataPlaneWebClient") WebClient dataPlane,
            DataPlaneSessionEventStreamClient eventStreamClient,
            @Value("${builder.scheduler.reply-timeout-ms:120000}") long replyTimeoutMs,
            @Value("${builder.scheduler.poll-interval-ms:1000}") long pollIntervalMs) {
        this.controlPlane = controlPlane;
        this.dataPlane = dataPlane;
        this.eventStreamClient = eventStreamClient;
        this.replyTimeoutMs = replyTimeoutMs;
        this.pollIntervalMs = pollIntervalMs;
    }

    public Mono<String> dispatchAndAwaitReply(
            String ownerId, String agentId, String externalKey, String text) {
        return dispatchAndAwaitReply(ownerId, agentId, externalKey, text, null);
    }

    @FunctionalInterface
    public interface EventListener {
        void onEvent(String eventType, Map<String, Object> payload);
    }

    public Mono<String> dispatchAndAwaitReply(
            String ownerId,
            String agentId,
            String externalKey,
            String text,
            Map<String, Object> speaker) {
        return dispatchAndAwaitReply(ownerId, agentId, externalKey, text, speaker, null);
    }

    public Mono<String> dispatchAndAwaitReply(
            String ownerId,
            String agentId,
            String externalKey,
            String text,
            Map<String, Object> speaker,
            EventListener listener) {
        return Mono.fromCallable(
                        () -> doDispatch(ownerId, agentId, externalKey, text, speaker, listener))
                .subscribeOn(Schedulers.boundedElastic());
    }

    /** @deprecated use {@link #dispatchAndAwaitReply(String, String, String, String)} */
    @Deprecated
    public Mono<String> dispatchAndAwaitReply(String ownerId, String agentId, String text) {
        return dispatchAndAwaitReply(ownerId, agentId, null, text, null);
    }

    private String doDispatch(
            String ownerId,
            String agentId,
            String externalKey,
            String text,
            Map<String, Object> speaker,
            EventListener listener) {
        ManagedSessionDto session = findOrCreateSession(ownerId, agentId, externalKey);
        long after = postUserMessage(ownerId, session.id(), text, speaker);
        return awaitReply(ownerId, session.id(), after, listener);
    }

    private ManagedSessionDto findOrCreateSession(
            String ownerId, String agentId, String externalKey) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("ownerId", ownerId);
        body.put("agentId", agentId);
        if (externalKey != null && !externalKey.isBlank()) {
            body.put("externalKey", externalKey);
        }
        return controlPlane
                .post()
                .uri("/api/internal/sessions/find-or-create")
                .header(InternalTokenAuthFilter.INTERNAL_USER_HEADER, ownerId)
                .bodyValue(body)
                .retrieve()
                .bodyToMono(ManagedSessionDto.class)
                .block(Duration.ofSeconds(30));
    }

    private long postUserMessage(
            String ownerId, String sessionId, String text, Map<String, Object> speaker) {
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("text", text);
        if (speaker != null && !speaker.isEmpty()) {
            payload.put("speaker", speaker);
        }
        Map<String, Object> body =
                Map.of(
                        "events",
                        List.of(
                                Map.of(
                                        "type",
                                        SessionEventTypes.USER_MESSAGE,
                                        "payload",
                                        payload)));
        List<SessionEventDto> persisted =
                dataPlane
                        .post()
                        .uri("/api/sessions/{id}/events", sessionId)
                        .header(InternalTokenAuthFilter.INTERNAL_USER_HEADER, ownerId)
                        .bodyValue(body)
                        .retrieve()
                        .bodyToMono(EVENT_LIST)
                        .block(Duration.ofSeconds(30));
        long max = 0L;
        if (persisted != null) {
            for (SessionEventDto e : persisted) {
                max = Math.max(max, e.seq());
            }
        }
        return max;
    }

    /**
     * Subscribes to data-plane SSE for real-time deltas and persisted events until the turn
     * terminates; seamlessly falls back to persisted event polling if SSE disconnects or fails.
     */
    private String awaitReply(
            String ownerId, String sessionId, long after, EventListener listener) {
        long deadline = System.currentTimeMillis() + replyTimeoutMs;
        String reply = null;

        if (eventStreamClient != null) {
            long remainingMs = Math.max(500L, deadline - System.currentTimeMillis());
            DataPlaneSessionEventStreamClient.StreamResult streamResult =
                    eventStreamClient.streamUntilTerminal(
                            ownerId, sessionId, after, remainingMs, listener);
            after = Math.max(after, streamResult.lastSeq());
            if (streamResult.reply() != null && !streamResult.reply().isBlank()) {
                reply = streamResult.reply();
            }
            if (streamResult.completedNormally()) {
                return finishReply(streamResult.terminalType(), reply);
            }
            log.warn(
                    "Data-plane SSE stream ended before terminal event (session={}, lastSeq={},"
                            + " reason={}), falling back to event polling",
                    sessionId,
                    after,
                    streamResult.fallbackReason());
        }

        return pollUntilTerminal(ownerId, sessionId, after, reply, deadline, listener);
    }

    private String pollUntilTerminal(
            String ownerId,
            String sessionId,
            long after,
            String initialReply,
            long deadline,
            EventListener listener) {
        String reply = initialReply;
        final long startAfter = after;
        while (System.currentTimeMillis() < deadline) {
            List<SessionEventDto> events;
            final long afterSeq = after;
            try {
                events = listEvents(ownerId, sessionId, afterSeq, POLL_EVENT_TYPES);
            } catch (Exception ex) {
                log.warn("session event poll failed (session={}): {}", sessionId, ex.getMessage());
                events = List.of();
            }
            if (events != null) {
                for (SessionEventDto e : events) {
                    after = Math.max(after, e.seq());
                    if (listener != null && e.type() != null) {
                        try {
                            listener.onEvent(e.type(), e.payload());
                        } catch (Exception listenerEx) {
                            log.debug(
                                    "session event listener failed (session={}, type={}): {}",
                                    sessionId,
                                    e.type(),
                                    listenerEx.getMessage());
                        }
                    }
                    if (SessionEventTypes.AGENT_MESSAGE.equals(e.type())) {
                        String text = payloadText(e.payload());
                        if (text != null && !text.isBlank()) {
                            reply = text;
                        }
                    } else if (isTerminal(e.type())) {
                        return finishReply(e.type(), reply);
                    }
                }
            }
            try {
                Thread.sleep(pollIntervalMs);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                break;
            }
        }
        String recovered = fetchLastAgentMessage(ownerId, sessionId, startAfter);
        if (recovered != null) {
            return recovered;
        }
        return reply != null ? reply : TIMEOUT_REPLY;
    }

    private List<SessionEventDto> listEvents(
            String ownerId, String sessionId, long afterSeq, List<String> types) {
        return dataPlane
                .get()
                .uri(
                        uriBuilder -> {
                            uriBuilder
                                    .path("/api/sessions/{id}/events")
                                    .queryParam("after", afterSeq);
                            if (types != null) {
                                for (String type : types) {
                                    uriBuilder.queryParam("types", type);
                                }
                            }
                            return uriBuilder.build(sessionId);
                        })
                .header(InternalTokenAuthFilter.INTERNAL_USER_HEADER, ownerId)
                .retrieve()
                .bodyToMono(EVENT_LIST)
                .block(Duration.ofSeconds(30));
    }

    private String fetchLastAgentMessage(String ownerId, String sessionId, long after) {
        try {
            List<SessionEventDto> events =
                    listEvents(ownerId, sessionId, after, List.of(SessionEventTypes.AGENT_MESSAGE));
            String reply = null;
            if (events != null) {
                for (SessionEventDto e : events) {
                    if (SessionEventTypes.AGENT_MESSAGE.equals(e.type())) {
                        String text = payloadText(e.payload());
                        if (text != null && !text.isBlank()) {
                            reply = text;
                        }
                    }
                }
            }
            return reply;
        } catch (Exception ex) {
            log.warn(
                    "session agent.message fallback fetch failed (session={}): {}",
                    sessionId,
                    ex.getMessage());
            return null;
        }
    }

    private static String finishReply(String terminalType, String reply) {
        if (reply != null) {
            return reply;
        }
        return switch (terminalType) {
            case SessionEventTypes.SESSION_REQUIRES_ACTION -> "当前需要确认工具调用，请到控制台处理。";
            case SessionEventTypes.SESSION_ERROR -> "这次回答失败了，请稍后再试。";
            default -> "这次没有生成文字回复，请稍后再问一次。";
        };
    }

    private static boolean isTerminal(String type) {
        return SessionEventTypes.SESSION_STATUS_IDLE.equals(type)
                || SessionEventTypes.SESSION_STATUS_TERMINATED.equals(type)
                || SessionEventTypes.SESSION_REQUIRES_ACTION.equals(type)
                || SessionEventTypes.SESSION_ERROR.equals(type);
    }

    private static String payloadText(Map<String, Object> payload) {
        if (payload == null) {
            return null;
        }
        Object text = payload.get("text");
        return text != null ? String.valueOf(text) : null;
    }
}
