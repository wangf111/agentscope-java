package io.agentscope.builder.web.contextopt;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.mockito.ArgumentMatchers.anyMap;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.ArgumentMatchers.isNull;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.verifyNoInteractions;
import static org.mockito.Mockito.when;

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.coord.TurnLeaseService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.managed.SessionEventTypes;
import io.agentscope.builder.web.managed.service.SessionEventLog;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import io.agentscope.core.model.Model;
import io.agentscope.core.model.ToolSchema;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.state.AgentStateStore;
import io.agentscope.harness.agent.memory.compaction.ConversationCompactor;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import org.junit.jupiter.api.Test;
import org.mockito.ArgumentCaptor;
import org.springframework.http.HttpStatus;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Flux;

class SessionCompactionServiceTest {

    private static Model stubSummaryModel(String summaryText) {
        return new Model() {
            @Override
            public Flux<ChatResponse> stream(
                    List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
                ChatResponse resp =
                        ChatResponse.builder()
                                .content(List.of(TextBlock.builder().text(summaryText).build()))
                                .build();
                return Flux.just(resp);
            }

            @Override
            public String getModelName() {
                return "stub-compaction-model";
            }
        };
    }

    private static SessionResolveResult resolveResult(
            String sessionId, String ownerId, String agentId) {
        ManagedSessionDto sess = mock(ManagedSessionDto.class);
        when(sess.id()).thenReturn(sessionId);
        when(sess.ownerId()).thenReturn(ownerId);
        when(sess.agentId()).thenReturn(agentId);
        SessionResolveResult resolved = mock(SessionResolveResult.class);
        when(resolved.session()).thenReturn(sess);
        return resolved;
    }

    @Test
    void compressesAgentStateWritesBackAndAppendsCompactedEvent() {
        ControlPlaneClient cp = mock(ControlPlaneClient.class);
        TurnLeaseService leaseService = mock(TurnLeaseService.class);
        AgentStateStore stateStore = mock(AgentStateStore.class);
        SessionEventLog eventLog = mock(SessionEventLog.class);

        SessionResolveResult resolved =
                resolveResult("sess-1", "namespace:default:default", "agent-1");
        when(cp.resolveSession("sess-1")).thenReturn(resolved);
        TurnLeaseService.TurnLease lease = mock(TurnLeaseService.TurnLease.class);
        when(leaseService.acquireOrConflict(
                        eq("sess-1"), eq("namespace:default:default"), isNull()))
                .thenReturn(lease);

        List<Msg> history = new ArrayList<>();
        history.add(Msg.builder().role(MsgRole.SYSTEM).textContent("System prompt").build());
        for (int i = 1; i <= 10; i++) {
            history.add(
                    Msg.builder()
                            .role(i % 2 == 1 ? MsgRole.USER : MsgRole.ASSISTANT)
                            .textContent("Round " + i + ": " + "详细讨论内容".repeat(40))
                            .build());
        }
        AgentState state =
                AgentState.builder()
                        .sessionId("sess-1")
                        .userId("namespace:default:default")
                        .context(history)
                        .build();
        when(stateStore.get("namespace:default:default", "sess-1", "agent_state", AgentState.class))
                .thenReturn(Optional.of(state));

        SessionCompactionService svc =
                new SessionCompactionService(
                        cp,
                        leaseService,
                        stateStore,
                        eventLog,
                        stubSummaryModel("历史对话摘要：双方已完成10轮需求讨论。"),
                        null,
                        null);

        Map<String, Object> result = svc.compress("sess-1");
        assertEquals("compacted", result.get("status"));
        assertTrue((int) result.get("afterMessages") < (int) result.get("beforeMessages"));
        assertTrue((int) result.get("afterChars") < (int) result.get("beforeChars"));

        ArgumentCaptor<AgentState> savedCaptor = ArgumentCaptor.forClass(AgentState.class);
        verify(stateStore)
                .save(
                        eq("namespace:default:default"),
                        eq("sess-1"),
                        eq("agent_state"),
                        savedCaptor.capture());
        List<Msg> savedMsgs = savedCaptor.getValue().getContext();
        assertEquals(MsgRole.SYSTEM, savedMsgs.get(0).getRole());
        assertTrue(
                savedMsgs.stream()
                        .anyMatch(m -> ConversationCompactor.SUMMARY_MSG_NAME.equals(m.getName())),
                "saved state must contain __compaction_summary__");

        verify(eventLog)
                .append(
                        eq("sess-1"),
                        eq(SessionEventTypes.AGENT_THREAD_CONTEXT_COMPACTED),
                        anyMap());
        verify(lease).close();
    }

    @Test
    void rejectsWhenTurnLeaseIsBusyAndNeverTouchesAgentState() {
        ControlPlaneClient cp = mock(ControlPlaneClient.class);
        TurnLeaseService leaseService = mock(TurnLeaseService.class);
        AgentStateStore stateStore = mock(AgentStateStore.class);
        SessionEventLog eventLog = mock(SessionEventLog.class);

        SessionResolveResult resolved =
                resolveResult("sess-busy", "namespace:default:default", "agent-1");
        when(cp.resolveSession("sess-busy")).thenReturn(resolved);
        when(leaseService.acquireOrConflict(
                        eq("sess-busy"), eq("namespace:default:default"), isNull()))
                .thenThrow(new ResponseStatusException(HttpStatus.CONFLICT, "busy"));

        SessionCompactionService svc =
                new SessionCompactionService(
                        cp, leaseService, stateStore, eventLog, stubSummaryModel("s"), null, null);

        ResponseStatusException ex =
                assertThrows(ResponseStatusException.class, () -> svc.compress("sess-busy"));
        assertEquals(HttpStatus.CONFLICT, ex.getStatusCode());
        verifyNoInteractions(stateStore);
        verifyNoInteractions(eventLog);
    }
}
