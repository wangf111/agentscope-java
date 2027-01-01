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
 * SessionEventLog}. Tracks real session turn completion ({@code session.status_idle} / {@code
 * session.status_terminated} / {@code session.error}) rather than blindly swallowing read timeouts.
 */
@Component
public class DataplaneBotTurnBridge {

    public static class BotTurnFailureException extends RuntimeException {
        public BotTurnFailureException(String message) {
            super(message);
        }
    }

    public static class BotTurnTimeoutException extends BotTurnFailureException {
        public BotTurnTimeoutException(String message) {
            super(message);
        }
    }

    private final DataSessionService sessionService;
    private final SessionEventLog eventLog;
    private DelegationTimeoutProperties timeoutProperties = new DelegationTimeoutProperties();

    public DataplaneBotTurnBridge(DataSessionService sessionService, SessionEventLog eventLog) {
        this.sessionService = sessionService;
        this.eventLog = eventLog;
    }

    @org.springframework.beans.factory.annotation.Autowired(required = false)
    public void setTimeoutProperties(DelegationTimeoutProperties timeoutProperties) {
        if (timeoutProperties != null) {
            this.timeoutProperties = timeoutProperties;
        }
    }

    private final ThreadLocal<String> currentBotId = new ThreadLocal<>();

    public void bindBotId(String botId) {
        if (botId == null || botId.isBlank()) {
            currentBotId.remove();
        } else {
            currentBotId.set(botId.trim());
        }
    }

    public void clearBotId() {
        currentBotId.remove();
    }

    public long latestSeq(String sessionId) {
        if (sessionId == null || sessionId.isBlank() || eventLog == null) {
            return 0L;
        }
        List<SessionEventDto> existing = eventLog.list(sessionId, null);
        return existing.isEmpty() ? 0L : existing.get(existing.size() - 1).seq();
    }

    public String runTurnAndAwaitReply(
            String ownerId,
            String sessionId,
            String originatingUserId,
            String prompt,
            Duration timeout) {
        long afterSeq = latestSeq(sessionId);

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
        return awaitExistingTurnCompletion(sessionId, effectiveAfter, timeout);
    }

    /**
     * Observes an already-submitted turn on {@code sessionId} (without triggering a new turn) until
     * it emits a terminal event ({@code session.status_idle}, {@code session.status_terminated}, or
     * {@code session.error}). Throws {@link BotTurnFailureException} on session error and {@link
     * BotTurnTimeoutException} if no terminal event arrives before deadline.
     */
    public String awaitExistingTurnCompletion(String sessionId, long afterSeq, Duration timeout) {
        DelegationTimeoutProperties.Limits limits = timeoutProperties.limitsFor(currentBotId.get());
        Duration absolute = DelegationTimeoutProperties.resolveOrDefault(timeout);
        if (currentBotId.get() != null && timeoutProperties.limitsFor(currentBotId.get()) != null) {
            absolute = limits.absolute();
        }
        Duration inactivity = limits.inactivity();
        long startNanos = System.nanoTime();
        long hardDeadlineNanos = startNanos + absolute.toNanos();
        long lastProgressNanos = startNanos;
        long lastSeq = afterSeq;
        long pollSleepMs = Math.min(250L, Math.max(10L, inactivity.toMillis() / 10L));

        while (true) {
            List<SessionEventDto> events = eventLog.list(sessionId, null);
            StringBuilder reply = new StringBuilder();
            String errorMsg = null;
            boolean terminal = false;

            for (SessionEventDto ev : events) {
                if (ev.seq() > lastSeq) {
                    lastSeq = ev.seq();
                    lastProgressNanos = System.nanoTime();
                }
                if (ev.seq() <= afterSeq) continue;
                String t = ev.type();
                if (SessionEventTypes.AGENT_MESSAGE.equals(t)) {
                    String text = extractText(ev.payload());
                    if (!text.isBlank()) {
                        if (!reply.isEmpty()) reply.append("\n");
                        reply.append(text);
                    }
                } else if (SessionEventTypes.SESSION_ERROR.equals(t)) {
                    String msg = extractText(ev.payload());
                    errorMsg = msg.isBlank() ? "session error" : msg;
                    terminal = true;
                } else if (SessionEventTypes.SESSION_STATUS_IDLE.equals(t)
                        || SessionEventTypes.SESSION_STATUS_TERMINATED.equals(t)) {
                    terminal = true;
                }
            }

            if (errorMsg != null) {
                throw new BotTurnFailureException("子 Bot 执行失败：" + errorMsg);
            }
            if (terminal) {
                return reply.toString().trim();
            }
            long now = System.nanoTime();
            if (now >= hardDeadlineNanos) {
                throw new BotTurnTimeoutException(
                        "子 Bot 执行超时（超过绝对上限 "
                                + absolute.toSeconds()
                                + "s 未达到完成状态），sessionId="
                                + sessionId);
            }
            if (now - lastProgressNanos >= inactivity.toNanos()) {
                throw new BotTurnTimeoutException(
                        "子 Bot 执行超时（超过 "
                                + inactivity.toSeconds()
                                + "s 无新事件，判定为卡住），sessionId="
                                + sessionId);
            }
            try {
                Thread.sleep(pollSleepMs);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                throw new BotTurnFailureException("子 Bot 等待被中断：" + sessionId);
            }
        }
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
        Object text = payload.get("text");
        if (text != null) return String.valueOf(text);
        Object msg = payload.get("message");
        if (msg != null) return String.valueOf(msg);
        Object err = payload.get("error");
        return err != null ? String.valueOf(err) : "";
    }
}
