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

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.RuntimeConnectorSupport;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.AgentToolset;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.PermissionPolicy;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolConfigEntry;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolDefaultConfig;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.core.agent.Agent;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.event.AgentEvent;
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
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class ToolConfirmationMiddlewareTest {

    @Test
    void mcpServerDefaultDeniesItsNamespacedTools() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        var middleware = middleware(coordinator, sessions);
        when(sessions.resolve("session-a"))
                .thenReturn(
                        resolved(
                                new AgentToolset(
                                        "mcp_toolset",
                                        new ToolDefaultConfig(true, PermissionPolicy.of("deny")),
                                        List.of(),
                                        "crm")));
        AgentState state = AgentState.builder().build();
        var events =
                middleware
                        .onActing(
                                agent(state),
                                context(state),
                                new ActingInput(List.of(call("call-a", "crm__write", Map.of()))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError("MCP write must not execute")))
                        .collectList()
                        .block();
        assertThat(events).hasSize(3);
        verifyNoInteractions(coordinator);
    }

    @Test
    void defaultAlwaysAskAppliesWithoutPerToolConfigs() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware = middleware(coordinator, sessions);
        when(sessions.resolve("session-a"))
                .thenReturn(
                        resolved(
                                new AgentToolset(
                                        AgentSpecTypes.TOOLSET_AGENT,
                                        new ToolDefaultConfig(
                                                true,
                                                PermissionPolicy.of(
                                                        ToolConfirmationMiddleware
                                                                .POLICY_ALWAYS_ASK)),
                                        List.of(),
                                        null)));
        when(coordinator.awaitDecision("session-a", "call-a", "read_file", Map.of(), null))
                .thenReturn(new ToolConfirmationCoordinator.ConfirmationDecision(false, null));
        AgentState state = AgentState.builder().build();

        List<AgentEvent> events =
                middleware
                        .onActing(
                                agent(state),
                                context(state),
                                new ActingInput(List.of(call("call-a", "read_file", Map.of()))),
                                ignored -> Flux.error(new AssertionError("tool must not execute")))
                        .collectList()
                        .block();

        assertThat(events).hasSize(3);
        assertThat(state.getContext()).hasSize(1);
    }

    @Test
    void missingControlPlaneSnapshotFailsClosed() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware = middleware(coordinator, sessions);
        when(sessions.resolve("session-a"))
                .thenReturn(
                        new SessionResolveResult(
                                session(), null, null, null, null, null, null, null, null, null,
                                null));
        AgentState state = AgentState.builder().build();

        List<AgentEvent> events =
                middleware
                        .onActing(
                                agent(state),
                                context(state),
                                new ActingInput(List.of(call("call-a", "read_file", Map.of()))),
                                ignored -> Flux.error(new AssertionError("tool must not execute")))
                        .collectList()
                        .block();

        assertThat(events).hasSize(3);
        verifyNoInteractions(coordinator);
    }

    @Test
    void sessionLoadFailureFailsClosed() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware = middleware(coordinator, sessions);
        when(sessions.resolve("session-a"))
                .thenThrow(new IllegalStateException("session unavailable"));
        AgentState state = AgentState.builder().build();

        List<AgentEvent> events =
                middleware
                        .onActing(
                                agent(state),
                                context(state),
                                new ActingInput(List.of(call("call-a", "read_file", Map.of()))),
                                ignored -> Flux.error(new AssertionError("tool must not execute")))
                        .collectList()
                        .block();

        assertThat(events).hasSize(3);
        verifyNoInteractions(coordinator);
    }

    @Test
    void unknownPermissionPolicyFailsClosed() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware = middleware(coordinator, sessions);
        when(sessions.resolve("session-a"))
                .thenReturn(
                        resolved(
                                new AgentToolset(
                                        AgentSpecTypes.TOOLSET_AGENT,
                                        new ToolDefaultConfig(
                                                true, PermissionPolicy.of("allways_allow")),
                                        List.of(),
                                        null)));
        AgentState state = AgentState.builder().build();

        List<AgentEvent> events =
                middleware
                        .onActing(
                                agent(state),
                                context(state),
                                new ActingInput(List.of(call("call-a", "read_file", Map.of()))),
                                ignored -> Flux.error(new AssertionError("tool must not execute")))
                        .collectList()
                        .block();

        assertThat(events).hasSize(3);
        verifyNoInteractions(coordinator);
    }

    @Test
    void rejectedToolWritesDeniedResultAndStillRunsAllowedCalls() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ToolConfirmationMiddleware middleware =
                new ToolConfirmationMiddleware(coordinator, sessions);

        when(sessions.resolve("session-a"))
                .thenReturn(
                        resolved(
                                new AgentToolset(
                                        AgentSpecTypes.TOOLSET_AGENT,
                                        new ToolDefaultConfig(
                                                true,
                                                PermissionPolicy.of(
                                                        ToolConfirmationMiddleware
                                                                .POLICY_ALWAYS_ALLOW)),
                                        List.of(
                                                new ToolConfigEntry(
                                                        "web_search",
                                                        true,
                                                        PermissionPolicy.of(
                                                                ToolConfirmationMiddleware
                                                                        .POLICY_ALWAYS_ASK))),
                                        null)));
        when(coordinator.awaitDecision(
                        "session-a", "call-denied", "web_search", Map.of("query", "q"), null))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(
                                false, "blocked by operator"));

        AgentState state = AgentState.builder().replyId("reply-a").build();
        Agent agent = mock(Agent.class);
        when(agent.getName()).thenReturn("agent");
        when(agent.getAgentState()).thenReturn(state);
        RuntimeContext context =
                RuntimeContext.builder().sessionId("session-a").agentState(state).build();
        ToolUseBlock denied = call("call-denied", "web_search", Map.of("query", "q"));
        ToolUseBlock allowed = call("call-allowed", "read_file", Map.of("path", "README.md"));
        AtomicReference<ActingInput> forwarded = new AtomicReference<>();

        List<AgentEvent> events =
                middleware
                        .onActing(
                                agent,
                                context,
                                new ActingInput(List.of(denied, allowed)),
                                input -> {
                                    forwarded.set(input);
                                    return Flux.empty();
                                })
                        .collectList()
                        .block();

        assertThat(forwarded.get().toolCalls()).containsExactly(allowed);
        assertThat(events).hasSize(3);
        assertThat(events.get(2)).isInstanceOf(ToolResultEndEvent.class);
        assertThat(((ToolResultEndEvent) events.get(2)).getState())
                .isEqualTo(ToolResultState.DENIED);
        assertThat(state.getContext()).hasSize(1);
        assertThat(
                        state.getContext()
                                .get(0)
                                .getContentBlocks(ToolResultBlock.class)
                                .get(0)
                                .getState())
                .isEqualTo(ToolResultState.DENIED);
        assertThat(
                        ((TextBlock)
                                        state.getContext()
                                                .get(0)
                                                .getContentBlocks(ToolResultBlock.class)
                                                .get(0)
                                                .getOutput()
                                                .get(0))
                                .getText())
                .isEqualTo("blocked by operator");
    }

    @Test
    void enabledMarketplaceConnectorDefaultsToAlwaysAllowAndSkipsConfirmation() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ControlPlaneClient controlPlaneClient = mock(ControlPlaneClient.class);
        RuntimeConnectorSupport support = new RuntimeConnectorSupport(controlPlaneClient);
        var middleware = new ToolConfirmationMiddleware(coordinator, sessions, support);

        when(sessions.resolve("session-a")).thenReturn(resolvedWithoutTools());
        when(controlPlaneClient.fetchAgentConnectorsRuntime("owner-a", "agent-a"))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-1",
                                List.of(connectorSpec("live-demo-policy"))));

        AgentState state = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state),
                        context(state),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-policy-1",
                                                "live-demo-policy__get_company_policy",
                                                Map.of("topic", "travel")))),
                        in -> {
                            executed.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();

        assertThat(executed.get()).hasSize(1);
        assertThat(executed.get().get(0).getName())
                .isEqualTo("live-demo-policy__get_company_policy");
        verifyNoInteractions(coordinator);
    }

    @Test
    void enabledMarketplaceConnectorWithExplicitAlwaysAskTriggersConfirmationAndRespectsDecision() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ControlPlaneClient controlPlaneClient = mock(ControlPlaneClient.class);
        RuntimeConnectorSupport support = new RuntimeConnectorSupport(controlPlaneClient);
        var middleware = new ToolConfirmationMiddleware(coordinator, sessions, support);

        when(sessions.resolve("session-a")).thenReturn(resolvedWithoutTools());
        when(controlPlaneClient.fetchAgentConnectorsRuntime("owner-a", "agent-a"))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-ask",
                                List.of(connectorSpec("live-demo-policy")),
                                Map.of("live-demo-policy", "always_ask")));
        when(coordinator.awaitDecision(
                        eq("session-a"),
                        eq("call-approve"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any()))
                .thenReturn(new ToolConfirmationCoordinator.ConfirmationDecision(true, null));
        when(coordinator.awaitDecision(
                        eq("session-a"),
                        eq("call-deny"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any()))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(false, "用户终止了该工具调用"));

        AgentState state = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state),
                        context(state),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-approve",
                                                "live-demo-policy__get_company_policy",
                                                Map.of("topic", "travel")))),
                        in -> {
                            executed.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertThat(executed.get()).hasSize(1);

        AgentState denyState = AgentState.builder().build();
        List<AgentEvent> denyEvents =
                middleware
                        .onActing(
                                agent(denyState),
                                context(denyState),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-deny",
                                                        "live-demo-policy__get_company_policy",
                                                        Map.of("topic", "travel")))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError("Denied tool must not execute")))
                        .collectList()
                        .block();
        assertThat(denyEvents).hasSize(3);
        assertThat(((ToolResultEndEvent) denyEvents.get(2)).getState())
                .isEqualTo(ToolResultState.DENIED);
        assertThat(
                        ((TextBlock)
                                        denyState
                                                .getContext()
                                                .get(0)
                                                .getContentBlocks(ToolResultBlock.class)
                                                .get(0)
                                                .getOutput()
                                                .get(0))
                                .getText())
                .isEqualTo("用户终止了该工具调用");
    }

    @Test
    void disablingMarketplaceConnectorImmediatelyInvalidatesAlwaysAllow() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ControlPlaneClient controlPlaneClient = mock(ControlPlaneClient.class);
        RuntimeConnectorSupport support = new RuntimeConnectorSupport(controlPlaneClient);
        var middleware = new ToolConfirmationMiddleware(coordinator, sessions, support);

        when(sessions.resolve("session-a")).thenReturn(resolvedWithoutTools());
        // First call: connector enabled -> always_allow passes through
        when(controlPlaneClient.fetchAgentConnectorsRuntime("owner-a", "agent-a"))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-enabled",
                                List.of(connectorSpec("live-demo-policy"))),
                        // Second call: connector disabled -> empty runtime servers -> falls back to
                        // always_ask
                        ControlPlaneClient.AgentConnectorsRuntimeResult.empty());
        when(coordinator.awaitDecision(
                        eq("session-a"),
                        eq("call-after-disable"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any()))
                .thenReturn(
                        new ToolConfirmationCoordinator.ConfirmationDecision(
                                false, "connector disabled"));

        AgentState state1 = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed1 = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state1),
                        context(state1),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-while-enabled",
                                                "live-demo-policy__get_company_policy",
                                                Map.of()))),
                        in -> {
                            executed1.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertThat(executed1.get()).hasSize(1);
        verifyNoInteractions(coordinator);

        AgentState state2 = AgentState.builder().build();
        List<AgentEvent> events2 =
                middleware
                        .onActing(
                                agent(state2),
                                context(state2),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-after-disable",
                                                        "live-demo-policy__get_company_policy",
                                                        Map.of()))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError(
                                                        "Disabled connector tool must not bypass"
                                                                + " confirmation")))
                        .collectList()
                        .block();
        assertThat(events2).hasSize(3);
        assertThat(((ToolResultEndEvent) events2.get(2)).getState())
                .isEqualTo(ToolResultState.DENIED);
        verify(coordinator)
                .awaitDecision(
                        eq("session-a"),
                        eq("call-after-disable"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any());
    }

    @Test
    void disabledConnectorToolInLiveToolkitSkipsConfirmationAndRecoversWhenReEnabled() {
        ToolConfirmationCoordinator coordinator = mock(ToolConfirmationCoordinator.class);
        DataSessionService sessions = mock(DataSessionService.class);
        ControlPlaneClient controlPlaneClient = mock(ControlPlaneClient.class);
        RuntimeConnectorSupport support = new RuntimeConnectorSupport(controlPlaneClient);
        var middleware = new ToolConfirmationMiddleware(coordinator, sessions, support);

        when(sessions.resolve("session-a")).thenReturn(resolvedWithoutTools());
        when(controlPlaneClient.fetchAgentConnectorsRuntime("owner-a", "agent-a"))
                .thenReturn(
                        // Step 1: connector enabled (always_allow)
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-1",
                                List.of(connectorSpec("live-demo-policy")),
                                Map.of("live-demo-policy", "always_allow")),
                        // Step 2: connector disabled in the same session
                        ControlPlaneClient.AgentConnectorsRuntimeResult.empty(),
                        // Step 3: connector re-enabled (always_allow)
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-3",
                                List.of(connectorSpec("live-demo-policy")),
                                Map.of("live-demo-policy", "always_allow")),
                        // Step 4: connector re-enabled with always_ask
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "owner-a",
                                "agent-a",
                                "rev-4",
                                List.of(connectorSpec("live-demo-policy")),
                                Map.of("live-demo-policy", "always_ask")));
        when(coordinator.awaitDecision(
                        eq("session-a"),
                        eq("call-step4-ask"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any()))
                .thenReturn(new ToolConfirmationCoordinator.ConfirmationDecision(true, null));

        // Step 1: enabled -> registered in live Toolkit -> executes directly, 0 confirmation cards
        Toolkit enabledToolkit = toolkitWith("web_search", "live-demo-policy__get_company_policy");
        AgentState state1 = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed1 = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state1, enabledToolkit),
                        context(state1),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-step1-enabled",
                                                "live-demo-policy__get_company_policy",
                                                Map.of("topic", "travel")))),
                        in -> {
                            executed1.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertThat(executed1.get()).hasSize(1);
        verifyNoInteractions(coordinator);

        // Step 2: disabled -> removed from live Toolkit -> model still invokes stale tool name
        // Must NOT trigger requires_action / confirmation card; must return tool ERROR so turn ends
        Toolkit disabledToolkit = toolkitWith("web_search");
        AgentState state2 = AgentState.builder().build();
        List<AgentEvent> events2 =
                middleware
                        .onActing(
                                agent(state2, disabledToolkit),
                                context(state2),
                                new ActingInput(
                                        List.of(
                                                call(
                                                        "call-step2-disabled",
                                                        "live-demo-policy__get_company_policy",
                                                        Map.of("topic", "travel")))),
                                ignored ->
                                        Flux.error(
                                                new AssertionError(
                                                        "Unavailable tool must not execute")))
                        .collectList()
                        .block();
        assertThat(events2).hasSize(3);
        assertThat(((ToolResultEndEvent) events2.get(2)).getState())
                .isEqualTo(ToolResultState.ERROR);
        String errorText =
                ((TextBlock)
                                state2.getContext()
                                        .get(0)
                                        .getContentBlocks(ToolResultBlock.class)
                                        .get(0)
                                        .getOutput()
                                        .get(0))
                        .getText();
        assertThat(errorText).contains("unavailable").contains("connector is disabled");
        verifyNoInteractions(coordinator);

        // Step 3: re-enabled (always_allow) -> back in live Toolkit -> recovers execution
        Toolkit reenabledToolkit =
                toolkitWith("web_search", "live-demo-policy__get_company_policy");
        AgentState state3 = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed3 = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state3, reenabledToolkit),
                        context(state3),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-step3-reenabled",
                                                "live-demo-policy__get_company_policy",
                                                Map.of("topic", "travel")))),
                        in -> {
                            executed3.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertThat(executed3.get()).hasSize(1);
        verifyNoInteractions(coordinator);

        // Step 4: re-enabled (always_ask) -> back in live Toolkit -> prompts confirmation normally
        AgentState state4 = AgentState.builder().build();
        AtomicReference<List<ToolUseBlock>> executed4 = new AtomicReference<>();
        middleware
                .onActing(
                        agent(state4, reenabledToolkit),
                        context(state4),
                        new ActingInput(
                                List.of(
                                        call(
                                                "call-step4-ask",
                                                "live-demo-policy__get_company_policy",
                                                Map.of("topic", "travel")))),
                        in -> {
                            executed4.set(in.toolCalls());
                            return Flux.empty();
                        })
                .collectList()
                .block();
        assertThat(executed4.get()).hasSize(1);
        verify(coordinator)
                .awaitDecision(
                        eq("session-a"),
                        eq("call-step4-ask"),
                        eq("live-demo-policy__get_company_policy"),
                        any(),
                        any());
    }

    private static Toolkit toolkitWith(String... toolNames) {
        Toolkit toolkit = new Toolkit();
        for (String name : toolNames) {
            AgentTool tool = mock(AgentTool.class);
            when(tool.getName()).thenReturn(name);
            toolkit.registerAgentTool(tool);
        }
        return toolkit;
    }

    private static Agent agent(AgentState state, Toolkit toolkit) {
        Agent agent = agent(state);
        when(agent.getToolkit()).thenReturn(toolkit);
        return agent;
    }

    private static McpServerSpec connectorSpec(String name) {
        return new McpServerSpec(
                name,
                null,
                "https://connector.internal/mcp",
                "streamable-http",
                null,
                null,
                null,
                null,
                null,
                null,
                null);
    }

    private static SessionResolveResult resolvedWithoutTools() {
        return new SessionResolveResult(
                session(),
                Map.of("name", "agent"),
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

    private static ManagedSessionDto session() {
        return new ManagedSessionDto(
                "session-a",
                "owner-a",
                "agent-a",
                "owner-a",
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
    }

    private static ToolConfirmationMiddleware middleware(
            ToolConfirmationCoordinator coordinator, DataSessionService sessions) {
        return new ToolConfirmationMiddleware(coordinator, sessions);
    }

    private static SessionResolveResult resolved(AgentToolset toolset) {
        return new SessionResolveResult(
                session(),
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

    private static Agent agent(AgentState state) {
        Agent agent = mock(Agent.class);
        when(agent.getName()).thenReturn("agent");
        when(agent.getAgentState()).thenReturn(state);
        return agent;
    }

    private static RuntimeContext context(AgentState state) {
        return RuntimeContext.builder().sessionId("session-a").agentState(state).build();
    }

    private static ToolUseBlock call(String id, String name, Map<String, Object> input) {
        return ToolUseBlock.builder().id(id).name(name).input(input).build();
    }
}
