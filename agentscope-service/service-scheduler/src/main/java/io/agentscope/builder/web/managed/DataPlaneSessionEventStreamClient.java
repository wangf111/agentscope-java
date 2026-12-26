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
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.core.ParameterizedTypeReference;
import org.springframework.http.MediaType;
import org.springframework.http.codec.ServerSentEvent;
import org.springframework.stereotype.Component;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.Disposable;
import reactor.core.scheduler.Schedulers;

/**
 * Independent SSE consumer in {@code service-scheduler} that subscribes to {@code service-dataplane}
 * native token-level streaming endpoint:
 *
 * <pre>
 * GET /api/sessions/{id}/events/stream?after={seq}
 *     &amp;event_deltas=agent.message
 *     &amp;event_deltas=agent.thinking
 *     &amp;event_deltas=agent.tool_use
 * </pre>
 *
 * <p>Requires zero changes to {@code service-dataplane}. If the stream disconnects, errors, or
 * completes before a terminal session event, returns {@code completedNormally=false} with the last
 * observed sequence number so {@link ManagedSessionChannelBridge} can seamlessly fall back to
 * persisted event polling.
 */
@Component
public class DataPlaneSessionEventStreamClient {

    private static final Logger log =
            LoggerFactory.getLogger(DataPlaneSessionEventStreamClient.class);

    private static final ParameterizedTypeReference<ServerSentEvent<String>> SSE_TYPE =
            new ParameterizedTypeReference<>() {};

    private static final List<String> DEFAULT_EVENT_DELTAS =
            List.of(
                    SessionEventTypes.AGENT_MESSAGE,
                    SessionEventTypes.AGENT_THINKING,
                    SessionEventTypes.AGENT_TOOL_USE);

    private final WebClient dataPlane;
    private final ObjectMapper objectMapper;

    public DataPlaneSessionEventStreamClient(
            @Qualifier("dataPlaneWebClient") WebClient dataPlane, ObjectMapper objectMapper) {
        this.dataPlane = dataPlane;
        this.objectMapper = objectMapper;
    }

    public record StreamResult(
            boolean completedNormally,
            String terminalType,
            String reply,
            long lastSeq,
            String fallbackReason) {}

    public StreamResult streamUntilTerminal(
            String ownerId,
            String sessionId,
            long afterSeq,
            long timeoutMs,
            ManagedSessionChannelBridge.EventListener listener) {
        long effectiveTimeoutMs = Math.max(500L, timeoutMs);
        AtomicLong lastSeq = new AtomicLong(afterSeq);
        AtomicReference<String> persistedReply = new AtomicReference<>(null);
        StringBuilder streamedReply = new StringBuilder();
        AtomicReference<String> terminalType = new AtomicReference<>(null);
        AtomicReference<String> errorReason = new AtomicReference<>(null);
        AtomicBoolean completedNormally = new AtomicBoolean(false);
        CountDownLatch done = new CountDownLatch(1);
        AtomicReference<Disposable> subscriptionRef = new AtomicReference<>();

        Disposable disposable =
                dataPlane
                        .get()
                        .uri(
                                uriBuilder -> {
                                    var b =
                                            uriBuilder
                                                    .path("/api/sessions/{id}/events/stream")
                                                    .queryParam("after", afterSeq);
                                    for (String deltaType : DEFAULT_EVENT_DELTAS) {
                                        b = b.queryParam("event_deltas", deltaType);
                                    }
                                    return b.build(sessionId);
                                })
                        .header(InternalTokenAuthFilter.INTERNAL_USER_HEADER, ownerId)
                        .accept(MediaType.TEXT_EVENT_STREAM)
                        .retrieve()
                        .bodyToFlux(SSE_TYPE)
                        .timeout(Duration.ofMillis(effectiveTimeoutMs))
                        .publishOn(Schedulers.boundedElastic())
                        .subscribe(
                                sse -> {
                                    if (completedNormally.get()) {
                                        return;
                                    }
                                    String data = sse.data();
                                    if (data == null || data.isBlank()) {
                                        return;
                                    }
                                    SessionEventDto dto;
                                    try {
                                        dto = objectMapper.readValue(data, SessionEventDto.class);
                                    } catch (Exception parseEx) {
                                        log.debug(
                                                "Ignoring unparseable SSE frame on session={}: {}",
                                                sessionId,
                                                parseEx.getMessage());
                                        return;
                                    }
                                    if (dto == null || dto.type() == null) {
                                        return;
                                    }
                                    if (dto.seq() > 0) {
                                        lastSeq.accumulateAndGet(dto.seq(), Math::max);
                                    }
                                    if (listener != null) {
                                        try {
                                            listener.onEvent(dto.type(), dto.payload());
                                        } catch (Exception listenerEx) {
                                            log.debug(
                                                    "SSE listener failed (session={}, type={}):"
                                                            + " {}",
                                                    sessionId,
                                                    dto.type(),
                                                    listenerEx.getMessage());
                                        }
                                    }
                                    if (SessionEventTypes.EVENT_DELTA.equals(dto.type())) {
                                        Map<String, Object> p = dto.payload();
                                        if (p != null
                                                && SessionEventTypes.AGENT_MESSAGE.equals(
                                                        String.valueOf(p.get("type")))) {
                                            Object delta = p.get("delta");
                                            if (delta != null) {
                                                synchronized (streamedReply) {
                                                    streamedReply.append(delta);
                                                }
                                            }
                                        }
                                    } else if (SessionEventTypes.AGENT_MESSAGE.equals(dto.type())) {
                                        String text = extractText(dto.payload());
                                        if (text != null && !text.isBlank()) {
                                            persistedReply.set(text);
                                        }
                                    } else if (isTerminal(dto.type())) {
                                        terminalType.set(dto.type());
                                        completedNormally.set(true);
                                        done.countDown();
                                        Disposable sub = subscriptionRef.get();
                                        if (sub != null && !sub.isDisposed()) {
                                            sub.dispose();
                                        }
                                    }
                                },
                                err -> {
                                    errorReason.set(
                                            err.getClass().getSimpleName()
                                                    + ": "
                                                    + err.getMessage());
                                    done.countDown();
                                },
                                done::countDown);
        subscriptionRef.set(disposable);

        try {
            boolean finished = done.await(effectiveTimeoutMs + 250L, TimeUnit.MILLISECONDS);
            if (!finished && !completedNormally.get()) {
                errorReason.compareAndSet(null, "SSE await timeout");
            }
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
            errorReason.compareAndSet(null, "Interrupted");
        } finally {
            if (!disposable.isDisposed()) {
                disposable.dispose();
            }
        }

        String finalReply = persistedReply.get();
        if (finalReply == null) {
            synchronized (streamedReply) {
                if (streamedReply.length() > 0) {
                    finalReply = streamedReply.toString();
                }
            }
        }
        return new StreamResult(
                completedNormally.get(),
                terminalType.get(),
                finalReply,
                lastSeq.get(),
                errorReason.get());
    }

    private static boolean isTerminal(String type) {
        return SessionEventTypes.SESSION_STATUS_IDLE.equals(type)
                || SessionEventTypes.SESSION_STATUS_TERMINATED.equals(type)
                || SessionEventTypes.SESSION_REQUIRES_ACTION.equals(type)
                || SessionEventTypes.SESSION_ERROR.equals(type);
    }

    private static String extractText(Map<String, Object> payload) {
        if (payload == null) {
            return null;
        }
        Object text = payload.get("text");
        return text != null ? String.valueOf(text) : null;
    }
}
