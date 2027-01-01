package io.agentscope.builder.web.a2a;

import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.SessionEventDto;
import io.agentscope.builder.web.managed.SessionEventTypes;
import io.agentscope.builder.web.managed.service.SessionEventLog;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;
import org.springframework.stereotype.Component;

/**
 * Bridges a Bot turn directly onto dataplane's {@link DataSessionService} and {@link
 * SessionEventLog}. Used both by the A2A server's {@link DataplaneBotAgentRunner} and as the
 * adapter-free fallback when A2A transport is unavailable.
 */
@Component
public class DataplaneBotTurnBridge {

    private final DataSessionService sessionService;
    private final SessionEventLog eventLog;

    public DataplaneBotTurnBridge(DataSessionService sessionService, SessionEventLog eventLog) {
        this.sessionService = sessionService;
        this.eventLog = eventLog;
    }

    public String runTurnAndAwaitReply(
            String ownerId,
            String sessionId,
            String originatingUserId,
            String prompt,
            Duration timeout) {
        List<SessionEventDto> existing = eventLog.list(sessionId, null);
        long afterSeq = existing.isEmpty() ? 0L : existing.get(existing.size() - 1).seq();

        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put(
                "content", List.of(Map.of("type", "text", "text", prompt == null ? "" : prompt)));
        if (originatingUserId != null && !originatingUserId.isBlank()) {
            payload.put("speaker", Map.of("userId", originatingUserId));
        }

        AtomicReference<SessionEventDto> admitted = new AtomicReference<>();
        sessionService.runTurn(
                ownerId,
                sessionId,
                payload,
                true,
                () ->
                        admitted.set(
                                eventLog.append(
                                        sessionId, SessionEventTypes.USER_MESSAGE, payload)));
        if (admitted.get() == null) {
            eventLog.append(sessionId, SessionEventTypes.USER_MESSAGE, payload);
        }

        long effectiveAfter = admitted.get() != null ? admitted.get().seq() : afterSeq;
        Duration wait =
                timeout == null || timeout.isNegative() || timeout.isZero()
                        ? Duration.ofSeconds(180)
                        : timeout;

        StringBuilder reply = new StringBuilder();
        AtomicReference<String> errorRef = new AtomicReference<>();

        eventLog.subscribe(sessionId, effectiveAfter)
                .takeUntil(
                        ev -> {
                            String t = ev.type();
                            return SessionEventTypes.SESSION_STATUS_IDLE.equals(t)
                                    || SessionEventTypes.SESSION_STATUS_TERMINATED.equals(t)
                                    || SessionEventTypes.SESSION_ERROR.equals(t);
                        })
                .doOnNext(
                        ev -> {
                            if (SessionEventTypes.AGENT_MESSAGE.equals(ev.type())) {
                                String text = extractText(ev.payload());
                                if (!text.isBlank()) {
                                    if (!reply.isEmpty()) reply.append("\n");
                                    reply.append(text);
                                }
                            } else if (SessionEventTypes.SESSION_ERROR.equals(ev.type())) {
                                String msg = extractText(ev.payload());
                                errorRef.set(msg.isBlank() ? "session error" : msg);
                            }
                        })
                .blockLast(wait);

        if (errorRef.get() != null && reply.isEmpty()) {
            throw new IllegalStateException("子 Bot 执行失败：" + errorRef.get());
        }
        return reply.toString().trim();
    }

    public void triggerTurnAsync(
            String ownerId, String sessionId, String originatingUserId, String message) {
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put(
                "content", List.of(Map.of("type", "text", "text", message == null ? "" : message)));
        if (originatingUserId != null && !originatingUserId.isBlank()) {
            payload.put("speaker", Map.of("userId", originatingUserId));
        }
        AtomicReference<SessionEventDto> admitted = new AtomicReference<>();
        sessionService.runTurn(
                ownerId,
                sessionId,
                payload,
                true,
                () ->
                        admitted.set(
                                eventLog.append(
                                        sessionId, SessionEventTypes.USER_MESSAGE, payload)));
        if (admitted.get() == null) {
            eventLog.append(sessionId, SessionEventTypes.USER_MESSAGE, payload);
        }
    }

    static String extractText(Map<String, Object> payload) {
        if (payload == null) return "";
        Object content = payload.get("content");
        if (content instanceof String s) return s;
        if (content instanceof List<?> list) {
            StringBuilder sb = new StringBuilder();
            for (Object item : list) {
                if (item instanceof Map<?, ?> m) {
                    Object t = m.get("text");
                    if (t != null) {
                        if (!sb.isEmpty()) sb.append("\n");
                        sb.append(t);
                    }
                }
            }
            return sb.toString();
        }
        Object msg = payload.get("message");
        if (msg != null) return String.valueOf(msg);
        Object err = payload.get("error");
        return err != null ? String.valueOf(err) : "";
    }
}
