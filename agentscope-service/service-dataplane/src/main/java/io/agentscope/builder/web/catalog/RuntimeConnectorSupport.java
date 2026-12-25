/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.catalog;

import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.spec.AgentSpecCodec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.AgentToolset;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.PermissionPolicy;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolDefaultConfig;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.harness.agent.tools.ToolsConfig;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;

/**
 * Isolated helper for merging live connector-marketplace MCP servers into a session's {@link
 * ToolsConfig} without invasive edits to upstream {@link HarnessAgentBuildService}.
 */
final class RuntimeConnectorSupport {

    private RuntimeConnectorSupport() {}

    static String resolveConnectorOwnerId(
            ManagedSessionDto session, SessionResolveResult resolved) {
        if (session.agentOwnerId() != null && !session.agentOwnerId().isBlank()) {
            return session.agentOwnerId();
        }
        if (resolved != null
                && resolved.agentSnapshot() != null
                && resolved.agentSnapshot().get("ownerId") instanceof String owner
                && !owner.isBlank()) {
            return owner;
        }
        return session.ownerId();
    }

    /**
     * Merges live enabled connector-marketplace MCP servers into the agent's {@link ToolsConfig}
     * with {@code required = false} while preserving all existing manual {@code mcpServers}.
     */
    static ToolsConfig mergeRuntimeConnectors(
            List<AgentToolset> baseTools,
            List<McpServerSpec> baseServers,
            List<McpServerSpec> runtimeConnectors) {
        List<McpServerSpec> mergedServers = new ArrayList<>();
        Map<String, Integer> indexByName = new LinkedHashMap<>();
        if (baseServers != null) {
            for (McpServerSpec s : baseServers) {
                if (s == null || s.name() == null || s.name().isBlank()) continue;
                indexByName.put(s.name(), mergedServers.size());
                mergedServers.add(s);
            }
        }
        List<AgentToolset> mergedTools =
                baseTools != null ? new ArrayList<>(baseTools) : new ArrayList<>();
        LinkedHashSet<String> declaredMcpToolsets = new LinkedHashSet<>();
        for (AgentToolset ts : mergedTools) {
            if (ts != null
                    && AgentSpecTypes.TOOLSET_MCP.equals(ts.type())
                    && ts.mcpServerName() != null) {
                declaredMcpToolsets.add(ts.mcpServerName());
            }
        }
        if (runtimeConnectors != null) {
            for (McpServerSpec rc : runtimeConnectors) {
                if (rc == null || rc.name() == null || rc.name().isBlank()) continue;
                McpServerSpec optionalSpec =
                        new McpServerSpec(
                                rc.name(),
                                rc.type(),
                                rc.url(),
                                rc.transport(),
                                rc.command(),
                                rc.args(),
                                rc.env(),
                                rc.headers(),
                                rc.queryParams(),
                                rc.enableTools(),
                                rc.timeout(),
                                rc.disableTools(),
                                Boolean.FALSE,
                                rc.initializationTimeout());
                Integer existingIdx = indexByName.get(rc.name());
                if (existingIdx != null) {
                    mergedServers.set(existingIdx, optionalSpec);
                } else {
                    indexByName.put(rc.name(), mergedServers.size());
                    mergedServers.add(optionalSpec);
                }
                if (!declaredMcpToolsets.contains(rc.name())) {
                    mergedTools.add(
                            new AgentToolset(
                                    AgentSpecTypes.TOOLSET_MCP,
                                    new ToolDefaultConfig(
                                            Boolean.TRUE,
                                            PermissionPolicy.of(
                                                    AgentSpecTypes.POLICY_ALWAYS_ALLOW)),
                                    null,
                                    rc.name()));
                    declaredMcpToolsets.add(rc.name());
                }
            }
        }
        return AgentSpecCodec.toToolsConfig(mergedTools, mergedServers);
    }
}
