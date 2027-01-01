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

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.coord.TurnLeaseService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.managed.SessionEventTypes;
import io.agentscope.builder.web.managed.service.SessionEventLog;
import io.agentscope.builder.web.modelcfg.ModelConfigResolver;
import io.agentscope.builder.web.modelcfg.ModelInstanceCache;
import io.agentscope.builder.web.modelcfg.ResolvedModelConfig;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.model.Model;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.state.AgentStateStore;
import io.agentscope.harness.agent.memory.compaction.CompactionConfig;
import io.agentscope.harness.agent.memory.compaction.ConversationCompactor;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Service;
import org.springframework.web.server.ResponseStatusException;

/**
 * Isolated manual compaction service for {@code POST /agentscope/sessions/{id}/compress}.
 */
@Service
public class SessionCompactionService {

    private static final Logger log = LoggerFactory.getLogger(SessionCompactionService.class);

    private final ControlPlaneClient controlPlaneClient;
    private final TurnLeaseService turnLeaseService;
    private final AgentStateStore agentStateStore;
    private final SessionEventLog eventLog;
    private final Model defaultModel;
    private final ModelConfigResolver modelConfigResolver;
    private final ModelInstanceCache modelInstanceCache;

    @Autowired
    public SessionCompactionService(
            ControlPlaneClient controlPlaneClient,
            TurnLeaseService turnLeaseService,
            AgentStateStore agentStateStore,
            SessionEventLog eventLog,
            @Autowired(required = false) Model defaultModel,
            @Autowired(required = false) ModelConfigResolver modelConfigResolver) {
        this(
                controlPlaneClient,
                turnLeaseService,
                agentStateStore,
                eventLog,
                defaultModel,
                modelConfigResolver,
                ModelInstanceCache.shared());
    }

    SessionCompactionService(
            ControlPlaneClient controlPlaneClient,
            TurnLeaseService turnLeaseService,
            AgentStateStore agentStateStore,
            SessionEventLog eventLog,
            Model defaultModel,
            ModelConfigResolver modelConfigResolver,
            ModelInstanceCache modelInstanceCache) {
        this.controlPlaneClient = controlPlaneClient;
        this.turnLeaseService = turnLeaseService;
        this.agentStateStore = agentStateStore;
        this.eventLog = eventLog;
        this.defaultModel = defaultModel;
        this.modelConfigResolver = modelConfigResolver;
        this.modelInstanceCache =
                modelInstanceCache != null ? modelInstanceCache : ModelInstanceCache.shared();
    }

    public Map<String, Object> compress(String sessionId) {
        SessionResolveResult resolved = controlPlaneClient.resolveSession(sessionId);
        ManagedSessionDto session = resolved.session();
        String ownerId = session.ownerId();
        String agentId = session.agentId();

        try (TurnLeaseService.TurnLease ignoredLease =
                turnLeaseService.acquireOrConflict(sessionId, ownerId, null)) {
            Optional<AgentState> loaded =
                    agentStateStore.get(ownerId, sessionId, "agent_state", AgentState.class);
            if (loaded.isEmpty() || loaded.get().getContext().isEmpty()) {
                return buildResult(sessionId, "skipped", 0, 0, 0, 0, "no agent_state messages");
            }

            AgentState state = loaded.get();
            List<Msg> allMessages = new ArrayList<>(state.getContext());
            List<Msg> systemMessages = new ArrayList<>();
            List<Msg> conversationMessages = new ArrayList<>();
            for (Msg m : allMessages) {
                if (m != null && m.getRole() == MsgRole.SYSTEM) {
                    systemMessages.add(m);
                } else if (m != null) {
                    conversationMessages.add(m);
                }
            }

            int beforeMessages = allMessages.size();
            int beforeChars = estimateChars(allMessages);
            if (conversationMessages.size() <= 2) {
                return buildResult(
                        sessionId,
                        "skipped",
                        beforeMessages,
                        beforeMessages,
                        beforeChars,
                        beforeChars,
                        "conversation too short to compact");
            }

            Model compactionModel =
                    TextOnlyCompactionModel.wrap(
                            resolveCompactionModel(ownerId, sessionId, agentId));
            if (compactionModel == null) {
                throw new ResponseStatusException(
                        HttpStatus.SERVICE_UNAVAILABLE,
                        "No compaction model available for session " + sessionId);
            }

            int keepRecent = Math.max(1, Math.min(4, conversationMessages.size() / 3));
            CompactionConfig manualConfig =
                    CompactionConfig.builder()
                            .triggerMessages(Math.min(2, conversationMessages.size()))
                            .triggerTokens(0)
                            .keepMessages(keepRecent)
                            .keepTokens(0)
                            .flushBeforeCompact(false)
                            .offloadBeforeCompact(false)
                            .truncateArgs(
                                    CompactionConfig.TruncateArgsConfig.builder()
                                            .triggerMessages(2)
                                            .keepMessages(keepRecent)
                                            .maxArgLength(800)
                                            .build())
                            .prune(
                                    CompactionConfig.PruneConfig.builder()
                                            .protectTokens(400)
                                            .minimumTokens(200)
                                            .maxOutputChars(600)
                                            .build())
                            .summaryPrompt(ContextCompactionProperties.FACT_ONLY_SUMMARY_PROMPT)
                            .model(compactionModel)
                            .build();

            RuntimeContext rc =
                    RuntimeContext.builder().sessionId(sessionId).userId(ownerId).build();
            ConversationCompactor compactor = new ConversationCompactor(compactionModel, null);
            Optional<List<Msg>> compactedOpt =
                    compactor
                            .compactIfNeeded(
                                    rc, conversationMessages, manualConfig, agentId, sessionId)
                            .block();

            if (compactedOpt == null || compactedOpt.isEmpty()) {
                return buildResult(
                        sessionId,
                        "skipped",
                        beforeMessages,
                        beforeMessages,
                        beforeChars,
                        beforeChars,
                        "compactor returned no reduction");
            }

            List<Msg> compactedConv = compactedOpt.get();
            List<Msg> merged = new ArrayList<>(systemMessages.size() + compactedConv.size());
            merged.addAll(systemMessages);
            merged.addAll(compactedConv);

            int afterMessages = merged.size();
            int afterChars = estimateChars(merged);
            boolean hasSummary =
                    compactedConv.stream()
                            .anyMatch(
                                    m ->
                                            m != null
                                                    && ConversationCompactor.SUMMARY_MSG_NAME
                                                            .equals(m.getName()));

            state.contextMutable().clear();
            state.contextMutable().addAll(merged);
            agentStateStore.save(ownerId, sessionId, "agent_state", state);

            Map<String, Object> eventPayload = new LinkedHashMap<>();
            eventPayload.put("source", "manual");
            eventPayload.put("beforeMessages", beforeMessages);
            eventPayload.put("afterMessages", afterMessages);
            eventPayload.put("beforeChars", beforeChars);
            eventPayload.put("afterChars", afterChars);
            eventPayload.put("summaryPresent", hasSummary);
            eventLog.append(
                    sessionId, SessionEventTypes.AGENT_THREAD_CONTEXT_COMPACTED, eventPayload);

            log.info(
                    "Manual compaction succeeded for session {}: messages {} -> {}, chars {} -> {}",
                    sessionId,
                    beforeMessages,
                    afterMessages,
                    beforeChars,
                    afterChars);
            return buildResult(
                    sessionId,
                    "compacted",
                    beforeMessages,
                    afterMessages,
                    beforeChars,
                    afterChars,
                    hasSummary ? "compacted with summary" : "compacted");
        }
    }

    private Model resolveCompactionModel(String ownerId, String sessionId, String agentId) {
        if (modelConfigResolver != null) {
            try {
                ResolvedModelConfig cfg =
                        modelConfigResolver.resolve(ownerId, agentId, sessionId).orElse(null);
                if (cfg != null
                        && !cfg.useEnvDefault()
                        && cfg.modelId() != null
                        && !cfg.modelId().isBlank()) {
                    return modelInstanceCache.getOrCreate(cfg);
                }
            } catch (Exception ex) {
                log.debug(
                        "ModelConfigResolver lookup failed during manual compress for {}: {}",
                        sessionId,
                        ex.getMessage());
            }
        }
        return defaultModel;
    }

    private static int estimateChars(List<Msg> messages) {
        int total = 0;
        for (Msg m : messages) {
            if (m == null) {
                continue;
            }
            String t = m.getTextContent();
            if (t != null) {
                total += t.length();
            }
        }
        return total;
    }

    private static Map<String, Object> buildResult(
            String sessionId,
            String status,
            int beforeMessages,
            int afterMessages,
            int beforeChars,
            int afterChars,
            String detail) {
        Map<String, Object> body = new LinkedHashMap<>();
        body.put("sessionId", sessionId);
        body.put("command", "compress");
        body.put("status", status);
        body.put("beforeMessages", beforeMessages);
        body.put("afterMessages", afterMessages);
        body.put("beforeChars", beforeChars);
        body.put("afterChars", afterChars);
        body.put("detail", detail);
        return body;
    }
}
