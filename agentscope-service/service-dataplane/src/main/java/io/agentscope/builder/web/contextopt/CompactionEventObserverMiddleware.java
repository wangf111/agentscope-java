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
package io.agentscope.builder.web.contextopt;

import io.agentscope.builder.web.managed.SessionEventTypes;
import io.agentscope.builder.web.managed.service.SessionEventLog;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
import io.agentscope.core.message.Msg;
import io.agentscope.core.middleware.AgentInput;
import io.agentscope.core.middleware.MiddlewareBase;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.state.AgentStateStore;
import io.agentscope.harness.agent.memory.compaction.ConversationCompactor;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.function.Function;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import reactor.core.publisher.Flux;

/**
 * Observes automatic compaction performed by {@code CompactionMiddleware} without modifying
 * {@code agentscope-core} or {@code agentscope-harness}.
 */
public class CompactionEventObserverMiddleware implements MiddlewareBase {

    private static final Logger log =
            LoggerFactory.getLogger(CompactionEventObserverMiddleware.class);

    private final AgentStateStore stateStore;
    private final SessionEventLog eventLog;
    private final String ownerId;
    private final String sessionId;

    public CompactionEventObserverMiddleware(
            AgentStateStore stateStore,
            SessionEventLog eventLog,
            String ownerId,
            String sessionId) {
        this.stateStore = stateStore;
        this.eventLog = eventLog;
        this.ownerId = ownerId;
        this.sessionId = sessionId;
    }

    @Override
    public int order() {
        return 10;
    }

    @Override
    public Flux<AgentEvent> onAgent(
            Agent agent,
            RuntimeContext ctx,
            AgentInput input,
            Function<AgentInput, Flux<AgentEvent>> next) {
        String beforeFingerprint = summaryFingerprint();
        int beforeCount = currentMessageCount();
        return next.apply(input)
                .doOnComplete(
                        () -> {
                            try {
                                String afterFingerprint = summaryFingerprint();
                                if (!afterFingerprint.isEmpty()
                                        && !afterFingerprint.equals(beforeFingerprint)) {
                                    int afterCount = currentMessageCount();
                                    Map<String, Object> payload = new LinkedHashMap<>();
                                    payload.put("source", "auto");
                                    payload.put("beforeMessages", beforeCount);
                                    payload.put("afterMessages", afterCount);
                                    payload.put("summaryPresent", true);
                                    eventLog.append(
                                            sessionId,
                                            SessionEventTypes.AGENT_THREAD_CONTEXT_COMPACTED,
                                            payload);
                                }
                            } catch (Exception ex) {
                                log.debug(
                                        "Failed to record auto compaction event for {}: {}",
                                        sessionId,
                                        ex.getMessage());
                            }
                        });
    }

    private int currentMessageCount() {
        if (stateStore == null) {
            return 0;
        }
        Optional<AgentState> state =
                stateStore.get(ownerId, sessionId, "agent_state", AgentState.class);
        return state.map(s -> s.getContext().size()).orElse(0);
    }

    private String summaryFingerprint() {
        if (stateStore == null) {
            return "";
        }
        Optional<AgentState> state =
                stateStore.get(ownerId, sessionId, "agent_state", AgentState.class);
        if (state.isEmpty()) {
            return "";
        }
        List<Msg> msgs = state.get().getContext();
        StringBuilder sb = new StringBuilder();
        for (Msg m : msgs) {
            if (m != null && ConversationCompactor.SUMMARY_MSG_NAME.equals(m.getName())) {
                String txt = m.getTextContent();
                sb.append(txt == null ? "" : txt.length() + ":" + txt.hashCode()).append(";");
            }
        }
        return sb.toString();
    }
}
