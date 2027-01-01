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

    @Test
    void chainedCompactionsFeedPriorSummaryIntoNextCompactionInput() {
        ControlPlaneClient cp = mock(ControlPlaneClient.class);
        TurnLeaseService leaseService = mock(TurnLeaseService.class);
        AgentStateStore stateStore = mock(AgentStateStore.class);
        SessionEventLog eventLog = mock(SessionEventLog.class);

        SessionResolveResult resolved =
                resolveResult("sess-chain", "namespace:default:default", "agent-1");
        when(cp.resolveSession("sess-chain")).thenReturn(resolved);
        TurnLeaseService.TurnLease lease = mock(TurnLeaseService.TurnLease.class);
        when(leaseService.acquireOrConflict(
                        eq("sess-chain"), eq("namespace:default:default"), isNull()))
                .thenReturn(lease);

        List<Msg> liveContext = new ArrayList<>();
        liveContext.add(Msg.builder().role(MsgRole.SYSTEM).textContent("System prompt").build());
        liveContext.add(
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("请记住：项目代号 ORION-9981，预算 42 万元，负责人陈工。" + "背景说明".repeat(25))
                        .build());
        liveContext.add(
                Msg.builder()
                        .role(MsgRole.ASSISTANT)
                        .textContent("已记住 ORION-9981 / 42 万元 / 陈工。" + "确认回复".repeat(25))
                        .build());
        for (int i = 2; i <= 5; i++) {
            liveContext.add(
                    Msg.builder()
                            .role(MsgRole.USER)
                            .textContent("Turn " + i + " question: " + "常规问答内容".repeat(25))
                            .build());
            liveContext.add(
                    Msg.builder()
                            .role(MsgRole.ASSISTANT)
                            .textContent("Turn " + i + " answer: " + "常规回答详情".repeat(25))
                            .build());
        }

        AgentState[] currentState = {
            AgentState.builder()
                    .sessionId("sess-chain")
                    .userId("namespace:default:default")
                    .context(new ArrayList<>(liveContext))
                    .build()
        };
        when(stateStore.get(
                        "namespace:default:default", "sess-chain", "agent_state", AgentState.class))
                .thenAnswer(inv -> Optional.of(currentState[0]));
        org.mockito.Mockito.doAnswer(
                        inv -> {
                            currentState[0] = inv.getArgument(3);
                            return null;
                        })
                .when(stateStore)
                .save(
                        eq("namespace:default:default"),
                        eq("sess-chain"),
                        eq("agent_state"),
                        org.mockito.ArgumentMatchers.any(AgentState.class));

        List<String> capturedPrompts = new ArrayList<>();
        Model recordingModel =
                new Model() {
                    @Override
                    public Flux<ChatResponse> stream(
                            List<Msg> messages, List<ToolSchema> tools, GenerateOptions options) {
                        String promptText = messages.get(0).getTextContent();
                        capturedPrompts.add(promptText);
                        int callIdx = capturedPrompts.size();
                        String out =
                                promptText.contains("ORION-9981")
                                        ? "事实摘要#" + callIdx + "：项目代号=ORION-9981，预算=42万元，负责人=陈工。"
                                        : "No earlier conversation exists to summarize.";
                        return Flux.just(
                                ChatResponse.builder()
                                        .content(List.of(TextBlock.builder().text(out).build()))
                                        .build());
                    }

                    @Override
                    public String getModelName() {
                        return "recording-compaction-model";
                    }
                };

        SessionCompactionService svc =
                new SessionCompactionService(
                        cp, leaseService, stateStore, eventLog, recordingModel, null, null);

        // Compaction #1
        Map<String, Object> r1 = svc.compress("sess-chain");
        assertEquals("compacted", r1.get("status"));
        assertEquals(1, capturedPrompts.size());
        assertTrue(
                capturedPrompts.get(0).contains("ORION-9981"),
                "Compaction #1 input must contain Round 1 facts via {messages}");

        // Append turns for Compaction #2
        for (int i = 6; i <= 8; i++) {
            currentState[0]
                    .contextMutable()
                    .add(
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .textContent("Turn " + i + " question: " + "后续技术问答".repeat(25))
                                    .build());
            currentState[0]
                    .contextMutable()
                    .add(
                            Msg.builder()
                                    .role(MsgRole.ASSISTANT)
                                    .textContent("Turn " + i + " answer: " + "后续技术解答".repeat(25))
                                    .build());
        }
        Map<String, Object> r2 = svc.compress("sess-chain");
        assertEquals("compacted", r2.get("status"));
        assertEquals(2, capturedPrompts.size());
        assertTrue(
                capturedPrompts.get(1).contains("事实摘要#1")
                        && capturedPrompts.get(1).contains("ORION-9981"),
                "Compaction #2 input must receive Compaction #1 prior summary");

        // Append turns for Compaction #3
        for (int i = 9; i <= 11; i++) {
            currentState[0]
                    .contextMutable()
                    .add(
                            Msg.builder()
                                    .role(MsgRole.USER)
                                    .textContent("Turn " + i + " question: " + "第三阶段问答".repeat(25))
                                    .build());
            currentState[0]
                    .contextMutable()
                    .add(
                            Msg.builder()
                                    .role(MsgRole.ASSISTANT)
                                    .textContent("Turn " + i + " answer: " + "第三阶段解答".repeat(25))
                                    .build());
        }
        Map<String, Object> r3 = svc.compress("sess-chain");
        assertEquals("compacted", r3.get("status"));
        assertEquals(3, capturedPrompts.size());
        assertTrue(
                capturedPrompts.get(2).contains("事实摘要#2")
                        && capturedPrompts.get(2).contains("ORION-9981"),
                "Compaction #3 input must receive Compaction #2 prior summary");

        Msg finalSummary =
                currentState[0].getContext().stream()
                        .filter(m -> ConversationCompactor.SUMMARY_MSG_NAME.equals(m.getName()))
                        .findFirst()
                        .orElseThrow();
        assertTrue(
                finalSummary.getTextContent().contains("ORION-9981")
                        && finalSummary.getTextContent().contains("42万元")
                        && finalSummary.getTextContent().contains("陈工"),
                "Final summary after 3 chained compactions must retain Round 1 facts");
    }
}
