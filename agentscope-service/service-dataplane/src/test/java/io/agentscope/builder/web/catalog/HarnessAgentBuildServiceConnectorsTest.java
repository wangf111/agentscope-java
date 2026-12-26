/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.catalog;

import static org.assertj.core.api.Assertions.assertThat;

import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.spec.AgentSpecCodec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.managed.SessionAgentBuildSpec;
import io.agentscope.harness.agent.tools.ToolsConfig;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;

class HarnessAgentBuildServiceConnectorsTest {

    @Test
    void enabledRuntimeConnectorsAreMergedAsOptionalAndManualServersPreserved() {
        McpServerSpec manual =
                new McpServerSpec(
                        "manual-mcp",
                        null,
                        "https://manual.example.com/mcp",
                        "streamable-http",
                        null,
                        null,
                        null,
                        Map.of("X-Manual", "1"),
                        null,
                        null,
                        null);
        McpServerSpec marketplace =
                new McpServerSpec(
                        "stub-connector",
                        null,
                        "http://127.0.0.1:18100/mcp",
                        "streamable-http",
                        null,
                        null,
                        null,
                        Map.of("Authorization", "Bearer test-secret"),
                        Map.of("mode", "v1"),
                        null,
                        null,
                        null,
                        Boolean.TRUE, // should be normalized to false (optional)
                        null);

        ToolsConfig merged =
                RuntimeConnectorSupport.mergeRuntimeConnectors(
                        AgentSpecCodec.defaultToolsets(), List.of(manual), List.of(marketplace));

        assertThat(merged.getMcpServers()).containsKeys("manual-mcp", "stub-connector");
        var stubCfg = merged.getMcpServers().get("stub-connector");
        assertThat(stubCfg.getUrl()).isEqualTo("http://127.0.0.1:18100/mcp");
        assertThat(stubCfg.isRequired()).isFalse();
        assertThat(stubCfg.getHeaders()).containsEntry("Authorization", "Bearer test-secret");
        assertThat(stubCfg.getQueryParams()).containsEntry("mode", "v1");
    }

    @Test
    void disabledConnectorsAreAbsentFromMergedToolsConfig() {
        McpServerSpec manual =
                new McpServerSpec(
                        "manual-mcp",
                        null,
                        "https://manual.example.com/mcp",
                        "streamable-http",
                        null,
                        null,
                        null,
                        null,
                        null,
                        null,
                        null);

        ToolsConfig merged =
                RuntimeConnectorSupport.mergeRuntimeConnectors(
                        AgentSpecCodec.defaultToolsets(), List.of(manual), List.of());

        assertThat(merged.getMcpServers()).containsOnlyKeys("manual-mcp");
    }

    @Test
    void materializationFingerprintChangesWhenConnectorsRevisionChanges() {
        SessionResolveResult resolved =
                new SessionResolveResult(
                        null,
                        Map.of("id", "ag-1", "version", 1, "name", "Bot"),
                        null,
                        null,
                        null,
                        Map.of(),
                        null,
                        List.of(),
                        List.of(),
                        Map.of(),
                        Map.of());
        SessionAgentBuildSpec spec =
                new SessionAgentBuildSpec(1, null, null, null, List.of(), List.of());

        String fpEnabled =
                HarnessAgentBuildService.materializationFingerprint(
                        resolved, spec, "rev-enabled-1");
        String fpDisabled =
                HarnessAgentBuildService.materializationFingerprint(
                        resolved, spec, "rev-disabled-2");
        String fpSame =
                HarnessAgentBuildService.materializationFingerprint(
                        resolved, spec, "rev-enabled-1");

        assertThat(fpEnabled).isNotEqualTo(fpDisabled);
        assertThat(fpEnabled).isEqualTo(fpSame);
    }
}
