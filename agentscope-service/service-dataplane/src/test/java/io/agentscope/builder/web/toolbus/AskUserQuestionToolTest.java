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
package io.agentscope.builder.web.toolbus;

import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.verifyNoInteractions;
import static org.mockito.Mockito.when;

import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.AgentToolset;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.PermissionPolicy;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolConfigEntry;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolDefaultConfig;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.ToolResultEndEvent;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolResultState;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ActingInput;
import io.agentscope.core.state.AgentState;
import io.agentscope.core.tool.AgentTool;
import io.agentscope.core.tool.Toolkit;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class AskUserQuestionToolTest {

    @Test
    void registersInToolkitWithExpectedSchema() {
        Toolkit toolkit = new Toolkit();
        toolkit.registerTool(new AskUserQuestionTool());

        AgentTool tool = toolkit.getTool(AskUserQuestionTool.TOOL_NAME);
        assertThat(tool).isNotNull();
        assertThat(tool.getName()).isEqualTo("ask_user_question");
        assertThat(tool.getDescription()).contains("业务决策");

        Map<String, Object> schema = tool.getParameters();
        assertThat(schema).isNotNull();
        @SuppressWarnings("unchecked")
        Map<String, Object> props = (Map<String, Object>) schema.get("properties");
        assertThat(props).containsKeys("title", "description", "options", "allow_custom");
    }

    @Test
    void forcesSuspensionEvenWhenDefaultPolicyIsAlwaysAllowAndRewritesUserChoiceToSuccess() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);
        when(sessions.resolve("session-q")).thenReturn(resolvedAlwaysAllow());
        when(coordinator.awaitDecision(
                        eq("session-q"),
                        eq("call-q1"),
                        eq(AskUserQuestionTool.TOOL_NAME),
                        any(),
                        any()))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(
                                false, "用户选择：2 退回（value=return）"));

        AgentState state = AgentState.builder().build();
        Toolkit toolkit = new Toolkit();
        toolkit.registerTool(new AskUserQuestionTool());

        var events =
                middleware
                        .onActing(
                                agent(state, toolkit),
                                context(state),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-q1",
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        Map.of(
                                                                "title",
                                                                "请选择采购审批意见",
                                                                "options",
                                                                List.of(
                                                                        Map.of("label", "通过"),
                                                                        Map.of(
                                                                                "label", "退回",
                                                                                "value", "return"),
                                                                        Map.of("label", "终止")))))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError(
                                                        "ask_user_question must be"
                                                                + " short-circuited")))
                        .collectList()
                        .block();

        verify(coordinator)
                .awaitDecision(
                        eq("session-q"),
                        eq("call-q1"),
                        eq(AskUserQuestionTool.TOOL_NAME),
                        any(),
                        any());
        assertThat(events).hasSize(3);
        ToolResultEndEvent end = (ToolResultEndEvent) events.get(2);
        assertThat(end.getState()).isEqualTo(ToolResultState.SUCCESS);

        ToolResultBlock block =
                state.getContext().get(0).getFirstContentBlock(ToolResultBlock.class);
        assertThat(block.getState()).isEqualTo(ToolResultState.SUCCESS);
        assertThat(((TextBlock) block.getOutput().get(0)).getText())
                .isEqualTo("用户选择：2 退回（value=return）");
    }

    @Test
    void rewritesUserCustomNoteToSuccess() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);
        when(sessions.resolve("session-q")).thenReturn(resolvedAlwaysAllow());
        when(coordinator.awaitDecision(
                        eq("session-q"),
                        eq("call-q2"),
                        eq(AskUserQuestionTool.TOOL_NAME),
                        any(),
                        any()))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(
                                false, "用户补充意见：请先补齐供应商报价单再审批"));

        AgentState state = AgentState.builder().build();
        Toolkit toolkit = new Toolkit();
        toolkit.registerTool(new AskUserQuestionTool());

        var events =
                middleware
                        .onActing(
                                agent(state, toolkit),
                                context(state),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-q2",
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        Map.of("title", "请选择审批动作")))),
                                ignored -> Flux.error(new AssertionError("must short-circuit")))
                        .collectList()
                        .block();

        assertThat(((ToolResultEndEvent) events.get(2)).getState())
                .isEqualTo(ToolResultState.SUCCESS);
        ToolResultBlock block =
                state.getContext().get(0).getFirstContentBlock(ToolResultBlock.class);
        assertThat(((TextBlock) block.getOutput().get(0)).getText())
                .isEqualTo("用户补充意见：请先补齐供应商报价单再审批");
    }

    @Test
    void keepsAbortAndTimeoutAsDenied() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);
        when(sessions.resolve("session-q")).thenReturn(resolvedAlwaysAllow());
        when(coordinator.awaitDecision(
                        eq("session-q"),
                        eq("call-abort"),
                        eq(AskUserQuestionTool.TOOL_NAME),
                        any(),
                        any()))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(
                                false, "会话已终止，该工具调用未执行"));

        AgentState state = AgentState.builder().build();
        Toolkit toolkit = new Toolkit();
        toolkit.registerTool(new AskUserQuestionTool());

        var events =
                middleware
                        .onActing(
                                agent(state, toolkit),
                                context(state),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-abort",
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        Map.of("title", "请选择")))),
                                ignored -> Flux.error(new AssertionError("must short-circuit")))
                        .collectList()
                        .block();

        assertThat(((ToolResultEndEvent) events.get(2)).getState())
                .isEqualTo(ToolResultState.DENIED);
    }

    @Test
    void managedAllowTrueReturnsSafeFallbackSuccessWithoutExecutingTool() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);
        when(sessions.resolve("session-q")).thenReturn(resolvedAlwaysAllow());
        when(coordinator.awaitDecision(
                        eq("session-q"),
                        eq("call-managed"),
                        eq(AskUserQuestionTool.TOOL_NAME),
                        any(),
                        any()))
                .thenReturn(new ToolConfirmationCoordinator.ConfirmationDecision(true, null));

        AgentState state = AgentState.builder().build();
        Toolkit toolkit = new Toolkit();
        toolkit.registerTool(new AskUserQuestionTool());

        var events =
                middleware
                        .onActing(
                                agent(state, toolkit),
                                context(state),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-managed",
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        Map.of("title", "请选择")))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError(
                                                        "must short-circuit even on allow=true")))
                        .collectList()
                        .block();

        assertThat(((ToolResultEndEvent) events.get(2)).getState())
                .isEqualTo(ToolResultState.SUCCESS);
        ToolResultBlock block =
                state.getContext().get(0).getFirstContentBlock(ToolResultBlock.class);
        assertThat(((TextBlock) block.getOutput().get(0)).getText())
                .isEqualTo(AskUserQuestionTool.MANAGED_APPROVED_FALLBACK_MESSAGE);
    }

    @Test
    void explicitDenyPolicyBlocksAskUserQuestionWithoutSuspending() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);
        when(sessions.resolve("session-q"))
                .thenReturn(
                        resolvedWithTools(
                                new AgentToolset(
                                        AgentSpecTypes.TOOLSET_AGENT,
                                        new ToolDefaultConfig(
                                                true,
                                                PermissionPolicy.of(
                                                        ToolConfirmationMiddleware
                                                                .POLICY_ALWAYS_ALLOW)),
                                        List.of(
                                                new ToolConfigEntry(
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        true,
                                                        PermissionPolicy.of(
                                                                ToolConfirmationMiddleware
                                                                        .POLICY_DENY))),
                                        null)));

        AgentState state = AgentState.builder().build();
        var events =
                middleware
                        .onActing(
                                agent(state, null),
                                context(state),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-denied",
                                                        AskUserQuestionTool.TOOL_NAME,
                                                        Map.of("title", "请选择")))),
                                ignored -> Flux.error(new AssertionError("must not execute")))
                        .collectList()
                        .block();

        assertThat(((ToolResultEndEvent) events.get(2)).getState())
                .isEqualTo(ToolResultState.DENIED);
        verifyNoInteractions(coordinator);
    }

    @Test
    void onSystemPromptInjectsGuidanceIdempotently() {
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(
                        mock(ToolConfirmationCoordinator.class), mock(DataSessionService.class));

        String once = middleware.onSystemPrompt(null, RuntimeContext.empty(), "你是企业助手。").block();
        assertThat(once).contains(AskUserQuestionTool.SYSTEM_PROMPT_MARKER);
        assertThat(once).contains("ask_user_question");

        String twice = middleware.onSystemPrompt(null, RuntimeContext.empty(), once).block();
        assertThat(twice).isEqualTo(once);
    }

    private static SessionResolveResult resolvedAlwaysAllow() {
        return resolvedWithTools(
                new AgentToolset(
                        AgentSpecTypes.TOOLSET_AGENT,
                        new ToolDefaultConfig(
                                true,
                                PermissionPolicy.of(
                                        ToolConfirmationMiddleware.POLICY_ALWAYS_ALLOW)),
                        List.of(),
                        null));
    }

    private static SessionResolveResult resolvedWithTools(AgentToolset toolset) {
        ManagedSessionDto session =
                new ManagedSessionDto(
                        "session-q",
                        "owner-q",
                        "agent-q",
                        "owner-q",
                        1,
                        "managed",
                        null,
                        null,
                        null,
                        List.of(),
                        List.of(),
                        List.of(),
                        "running",
                        null,
                        1,
                        1,
                        null);
        return new SessionResolveResult(
                session,
                Map.of("name", "agent", "tools", List.of(toolset)),
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                null,
                null);
    }

    private static Agent agent(AgentState state, Toolkit toolkit) {
        Agent agent = mock(Agent.class);
        when(agent.getName()).thenReturn("agent");
        when(agent.getAgentState()).thenReturn(state);
        when(agent.getToolkit()).thenReturn(toolkit);
        return agent;
    }

    private static RuntimeContext context(AgentState state) {
        return RuntimeContext.builder().sessionId("session-q").agentState(state).build();
    }

    private static ToolUseBlock call(String id, String name, Map<String, Object> input) {
        return ToolUseBlock.builder().id(id).name(name).input(input).build();
    }
}
