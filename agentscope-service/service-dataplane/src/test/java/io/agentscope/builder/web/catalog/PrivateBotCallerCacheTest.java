/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.catalog;

import static org.assertj.core.api.Assertions.assertThat;
import static org.mockito.ArgumentMatchers.any;
import static org.mockito.ArgumentMatchers.eq;
import static org.mockito.Mockito.mock;
import static org.mockito.Mockito.verify;
import static org.mockito.Mockito.when;

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.spec.AgentSpecCodec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.managed.AgentVersionSnapshot;
import io.agentscope.builder.web.managed.DataSessionService;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.builder.web.managed.SessionAgentBuildSpec;
import io.agentscope.harness.agent.HarnessAgent;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;

class PrivateBotCallerCacheTest {

    @Test
    void privateBotPersonalConnectorBypassesCacheSoSubsequentCallerNeverReusesCreatorInstance() {
        ControlPlaneClient cp = mock(ControlPlaneClient.class);
        ManagedSessionDto session =
                new ManagedSessionDto(
                        "sess-priv-1",
                        "namespace:default:default",
                        "bot-priv-1",
                        "namespace:default:default",
                        1,
                        "latest",
                        null,
                        "env-1",
                        "channel:ch1:group:g1",
                        List.of(),
                        List.of(),
                        List.of(),
                        "idle",
                        Map.of(),
                        1L,
                        1L,
                        null);
        SessionResolveResult resolved =
                new SessionResolveResult(
                        session,
                        Map.of("id", "bot-priv-1", "version", 1, "name", "PrivateBot"),
                        Path.of("/tmp").toString(),
                        null,
                        null,
                        Map.of(),
                        null,
                        List.of(),
                        List.of(),
                        Map.of(),
                        Map.of(),
                        null);
        when(cp.resolveSession("sess-priv-1")).thenReturn(resolved);

        McpServerSpec orgServer =
                new McpServerSpec(
                        "org-search",
                        null,
                        "https://org.example.test/mcp",
                        "streamable-http",
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        null);
        McpServerSpec personalServer =
                new McpServerSpec(
                        "creator-kb",
                        null,
                        "https://personal.example.test/mcp",
                        "streamable-http",
                        null,
                        null,
                        null,
                        Map.of("Authorization", "Bearer creator-secret"),
                        null,
                        null,
                        null);

        when(cp.fetchAgentConnectorsRuntime(
                        "namespace:default:default", "bot-priv-1", "creator", null))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "namespace:default:default",
                                "bot-priv-1",
                                "rev-creator",
                                List.of(orgServer, personalServer),
                                Map.of(),
                                true));
        when(cp.fetchAgentConnectorsRuntime(
                        "namespace:default:default", "bot-priv-1", "other", null))
                .thenReturn(
                        new ControlPlaneClient.AgentConnectorsRuntimeResult(
                                "namespace:default:default",
                                "bot-priv-1",
                                "rev-other",
                                List.of(orgServer),
                                Map.of(),
                                false));

        List<List<String>> builtConnectors = new ArrayList<>();
        AtomicInteger buildSeq = new AtomicInteger();
        HarnessAgentBuildService svc =
                new HarnessAgentBuildService(
                        Optional.empty(),
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        cp) {
                    @Override
                    protected HarnessAgent build(
                            ManagedSessionDto s,
                            SessionAgentBuildSpec sp,
                            SessionResolveResult r,
                            ControlPlaneClient.AgentConnectorsRuntimeResult cr,
                            String cacheKey) {
                        buildSeq.incrementAndGet();
                        builtConnectors.add(
                                cr.safeServers().stream().map(McpServerSpec::name).toList());
                        return mock(HarnessAgent.class);
                    }
                };
        SessionAgentBuildSpec spec =
                new SessionAgentBuildSpec(1, "env-1", null, null, List.of(), List.of(), List.of());

        // Turn 1: Creator calls -> personal connector injected, ephemeral (not cached).
        HarnessAgentBuildService.BuiltAgent turn1 =
                svc.getOrBuildAgentForTurn(session, spec, "creator");
        assertThat(turn1.ephemeral()).isTrue();
        assertThat(builtConnectors.get(0)).containsExactly("org-search", "creator-kb");

        // Turn 2: Another user calls same Bot/session -> MUST NOT reuse Turn 1 instance, no
        // personal connector.
        HarnessAgentBuildService.BuiltAgent turn2 =
                svc.getOrBuildAgentForTurn(session, spec, "other");
        assertThat(turn2.ephemeral()).isFalse();
        assertThat(turn2.agent()).isNotSameAs(turn1.agent());
        assertThat(builtConnectors.get(1)).containsExactly("org-search");

        // Turn 3: Creator calls again -> fresh ephemeral instance built, never reusing Turn 1 or
        // Turn 2.
        HarnessAgentBuildService.BuiltAgent turn3 =
                svc.getOrBuildAgentForTurn(session, spec, "creator");
        assertThat(turn3.ephemeral()).isTrue();
        assertThat(turn3.agent()).isNotSameAs(turn1.agent());
        assertThat(turn3.agent()).isNotSameAs(turn2.agent());
        assertThat(buildSeq.get()).isEqualTo(3);
    }

    @Test
    void callerResolutionPreventsExternalSpeakerSpoofingAndFailClosesUnboundChannel() {
        SessionResolveResult resolvedWithCreator =
                new SessionResolveResult(
                        null, Map.of(), null, null, null, Map.of(), null, List.of(), List.of(),
                        Map.of(), Map.of(), "creator");

        // Unbound DingTalk speaker (empty string turn caller) overrides session fallback -> "".
        assertThat(RuntimeConnectorSupport.resolveCallerUserId(resolvedWithCreator, "")).isEmpty();
        // Bound DingTalk speaker overrides session fallback.
        assertThat(RuntimeConnectorSupport.resolveCallerUserId(resolvedWithCreator, "other"))
                .isEqualTo("other");
        // No per-turn override -> falls back to control-plane resolved callerUserId.
        assertThat(RuntimeConnectorSupport.resolveCallerUserId(resolvedWithCreator, null))
                .isEqualTo("creator");

        // External JWT user cannot spoof speaker.userId.
        assertThat(
                        DataSessionService.resolveTurnCallerUserId(
                                "other", Map.of("userId", "creator"), false))
                .isEqualTo("other");
        assertThat(
                        DataSessionService.resolveTurnCallerUserId(
                                "namespace:default:default", Map.of("userId", "creator"), false))
                .isNull();
        // Trusted internal channel call honors bound speaker.userId and fail-closes unbound
        // speaker.
        assertThat(
                        DataSessionService.resolveTurnCallerUserId(
                                "namespace:default:default", Map.of("userId", "creator"), true))
                .isEqualTo("creator");
        assertThat(
                        DataSessionService.resolveTurnCallerUserId(
                                "namespace:default:default", Map.of("dingtalkNick", "Guest"), true))
                .isEmpty();
    }

    @Test
    void mergeEnabledConnectorPoliciesPassesResolvedOrBoundCallerUserId() {
        ControlPlaneClient cp = mock(ControlPlaneClient.class);
        when(cp.fetchAgentConnectorsRuntime(any(), any(), any(), any()))
                .thenReturn(ControlPlaneClient.AgentConnectorsRuntimeResult.empty());
        RuntimeConnectorSupport support = new RuntimeConnectorSupport(cp);
        ManagedSessionDto session =
                new ManagedSessionDto(
                        "sess-2",
                        "namespace:default:default",
                        "bot-priv-2",
                        "namespace:default:default",
                        1,
                        "latest",
                        null,
                        "env-1",
                        null,
                        List.of(),
                        List.of(),
                        List.of(),
                        "idle",
                        Map.of(),
                        1L,
                        1L,
                        null);
        SessionResolveResult resolved =
                new SessionResolveResult(
                        session, Map.of(), null, null, null, Map.of(), null, List.of(), List.of(),
                        Map.of(), Map.of(), "creator");
        AgentVersionSnapshot snap =
                new AgentVersionSnapshot(
                        "Bot",
                        null,
                        null,
                        null,
                        null,
                        AgentSpecCodec.defaultToolsets(),
                        List.of(),
                        List.of(),
                        null,
                        null,
                        null,
                        List.of(),
                        null,
                        List.of(),
                        null,
                        null);

        support.mergeEnabledConnectorPolicies(resolved, snap);
        verify(cp)
                .fetchAgentConnectorsRuntime(
                        eq("namespace:default:default"), eq("bot-priv-2"), eq("creator"), eq(null));

        support.bindTurnCaller("sess-2", "group-speaker");
        try {
            support.mergeEnabledConnectorPolicies(resolved, snap);
            verify(cp)
                    .fetchAgentConnectorsRuntime(
                            eq("namespace:default:default"),
                            eq("bot-priv-2"),
                            eq("group-speaker"),
                            eq(null));
        } finally {
            support.clearTurnCaller("sess-2");
        }
    }
}
