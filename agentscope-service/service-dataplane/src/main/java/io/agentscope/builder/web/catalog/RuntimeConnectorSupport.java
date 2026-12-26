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
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/**
 * Isolated helper for merging live connector-marketplace MCP servers and optional platform
 * bot-communication MCP server into a session's {@link ToolsConfig} without invasive edits to
 * upstream {@link HarnessAgentBuildService}.
 */
final class RuntimeConnectorSupport {

    static final String BOT_COMM_MCP_NAME = "bot-comm";
    static final String ENV_BOT_COMM_MCP_URL = "PLAZA_BOT_COMM_MCP_URL";
    static final String ENV_BOT_COMM_MCP_SECRET = "PLAZA_BOT_COMM_MCP_SECRET";
    static final String ENV_INTERNAL_TOKEN = "BUILDER_INTERNAL_TOKEN";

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
     * Appends the built-in Bot Communication MCP endpoint when {@code PLAZA_BOT_COMM_MCP_URL} is
     * configured. Signs a short-lived HMAC token scoped strictly to {@code (userId, fromBotId,
     * sessionId)} and never forwards any connector or channel credentials.
     */
    static List<McpServerSpec> appendBuiltinBotCommMcp(
            List<McpServerSpec> runtimeConnectors, ManagedSessionDto session, String agentId) {
        String mcpUrl = System.getenv(ENV_BOT_COMM_MCP_URL);
        String secret = System.getenv(ENV_BOT_COMM_MCP_SECRET);
        if (secret == null || secret.isBlank()) {
            secret = System.getenv(ENV_INTERNAL_TOKEN);
        }
        return appendBuiltinBotCommMcp(runtimeConnectors, session, agentId, mcpUrl, secret);
    }

    static List<McpServerSpec> appendBuiltinBotCommMcp(
            List<McpServerSpec> runtimeConnectors,
            ManagedSessionDto session,
            String agentId,
            String mcpUrl,
            String hmacSecret) {
        List<McpServerSpec> out =
                runtimeConnectors != null ? new ArrayList<>(runtimeConnectors) : new ArrayList<>();
        if (mcpUrl == null || mcpUrl.isBlank() || session == null) {
            return out;
        }
        String userId = session.ownerId() != null ? session.ownerId() : "";
        String fromBotId =
                (agentId != null && !agentId.isBlank())
                        ? agentId
                        : (session.agentId() != null ? session.agentId() : "");
        String sessionId = session.id() != null ? session.id() : "";
        String token = signBotCommToken(userId, fromBotId, sessionId, hmacSecret);
        Map<String, String> headers = new LinkedHashMap<>();
        if (!token.isBlank()) {
            headers.put("X-Bot-Comm-Token", token);
        }
        McpServerSpec spec =
                new McpServerSpec(
                        BOT_COMM_MCP_NAME,
                        "mcp",
                        mcpUrl.trim(),
                        "http",
                        null,
                        null,
                        null,
                        headers,
                        null,
                        List.of("bot_list", "bot_send", "bot_inbox", "group_post"),
                        null,
                        null,
                        Boolean.FALSE,
                        null);
        out.add(spec);
        return out;
    }

    static String signBotCommToken(
            String userId, String fromBotId, String sessionId, String secret) {
        if (secret == null || secret.isBlank()) {
            return "";
        }
        long exp = Instant.now().getEpochSecond() + 3600;
        String payloadJson =
                "{\"userId\":\""
                        + escapeJson(userId)
                        + "\",\"fromBotId\":\""
                        + escapeJson(fromBotId)
                        + "\",\"sessionId\":\""
                        + escapeJson(sessionId)
                        + "\",\"exp\":"
                        + exp
                        + "}";
        String payloadB64 =
                Base64.getUrlEncoder()
                        .withoutPadding()
                        .encodeToString(payloadJson.getBytes(StandardCharsets.UTF_8));
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(secret.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
            byte[] sig = mac.doFinal(payloadB64.getBytes(StandardCharsets.UTF_8));
            String sigB64 = Base64.getUrlEncoder().withoutPadding().encodeToString(sig);
            return payloadB64 + "." + sigB64;
        } catch (Exception e) {
            throw new IllegalStateException("Failed to sign bot-comm MCP token", e);
        }
    }

    private static String escapeJson(String s) {
        if (s == null) return "";
        return s.replace("\\", "\\\\").replace("\"", "\\\"");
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
