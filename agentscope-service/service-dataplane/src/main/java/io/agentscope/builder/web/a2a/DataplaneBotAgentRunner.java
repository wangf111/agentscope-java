package io.agentscope.builder.web.a2a;

import io.agentscope.core.a2a.server.executor.runner.AgentRequestOptions;
import io.agentscope.core.a2a.server.executor.runner.AgentRunner;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.event.TextBlockDeltaEvent;
import io.agentscope.core.message.Msg;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import java.util.UUID;
import reactor.core.publisher.Flux;
import reactor.core.scheduler.Schedulers;

/**
 * Custom {@link AgentRunner} adapting upstream {@code agentscope-extensions-a2a-server} onto a
 * dataplane Bot's existing managed session turn.
 */
final class DataplaneBotAgentRunner implements AgentRunner {

    @FunctionalInterface
    interface TurnExecutor {
        String execute(
                String ownerId,
                String sessionId,
                String originatingUserId,
                String prompt,
                Duration timeout);
    }

    private final String botId;
    private final String botName;
    private final String botDescription;
    private final TurnExecutor turnExecutor;
    private final Duration turnTimeout;

    DataplaneBotAgentRunner(
            String botId,
            String botName,
            String botDescription,
            TurnExecutor turnExecutor,
            Duration turnTimeout) {
        this.botId = botId;
        this.botName = botName == null || botName.isBlank() ? botId : botName;
        this.botDescription = botDescription == null ? "" : botDescription;
        this.turnExecutor = turnExecutor;
        this.turnTimeout = turnTimeout == null ? Duration.ofSeconds(180) : turnTimeout;
    }

    @Override
    public String getAgentName() {
        return botName;
    }

    @Override
    public String getAgentDescription() {
        return botDescription;
    }

    @Override
    public Flux<AgentEvent> streamEvents(List<Msg> requestMessages, AgentRequestOptions options) {
        return Flux.<AgentEvent>defer(
                        () -> {
                            String prompt = joinMessages(requestMessages);
                            Map<String, Object> meta = firstMetadata(requestMessages);
                            String sessionId =
                                    firstNonBlank(
                                            stringMeta(meta, "sessionId"),
                                            options != null ? options.getSessionId() : null);
                            String ownerId =
                                    firstNonBlank(
                                            stringMeta(meta, "ownerId"),
                                            stringMeta(meta, "userId"),
                                            options != null ? options.getUserId() : null);
                            String callerUserId =
                                    firstNonBlank(
                                            stringMeta(meta, "userId"),
                                            options != null ? options.getUserId() : null,
                                            ownerId);
                            if (sessionId.isBlank() || ownerId.isBlank()) {
                                return Flux.error(
                                        new IllegalArgumentException(
                                                "A2A delegation requires sessionId and"
                                                        + " ownerId/userId metadata for bot "
                                                        + botId));
                            }
                            String reply =
                                    turnExecutor.execute(
                                            ownerId, sessionId, callerUserId, prompt, turnTimeout);
                            String replyId = UUID.randomUUID().toString();
                            TextBlockDeltaEvent delta =
                                    new TextBlockDeltaEvent(
                                            replyId, replyId, reply == null ? "" : reply);
                            return Flux.just(delta);
                        })
                .subscribeOn(Schedulers.boundedElastic());
    }

    @Override
    public void stop(String taskId) {
        // Best-effort cancellation hook.
    }

    private static String joinMessages(List<Msg> msgs) {
        if (msgs == null || msgs.isEmpty()) return "";
        StringBuilder sb = new StringBuilder();
        for (Msg m : msgs) {
            if (m == null) continue;
            String t = m.getTextContent();
            if (t != null && !t.isBlank()) {
                if (!sb.isEmpty()) sb.append("\n");
                sb.append(t);
            }
        }
        return sb.toString();
    }

    private static Map<String, Object> firstMetadata(List<Msg> msgs) {
        if (msgs == null) return Map.of();
        for (Msg m : msgs) {
            if (m != null && m.getMetadata() != null && !m.getMetadata().isEmpty()) {
                return m.getMetadata();
            }
        }
        return Map.of();
    }

    private static String stringMeta(Map<String, Object> meta, String key) {
        if (meta == null) return "";
        Object v = meta.get(key);
        return v == null ? "" : String.valueOf(v).trim();
    }

    private static String firstNonBlank(String... values) {
        for (String v : values) {
            if (v != null && !v.isBlank()) return v.trim();
        }
        return "";
    }
}
