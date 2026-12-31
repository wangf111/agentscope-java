/*
 * Copyright 2024-2026 the original author or authors.
 * Licensed under the Apache License, Version 2.0.
 */
package io.agentscope.builder.web.catalog;

import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.spec.AgentSpecCodec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.AgentToolset;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.PermissionPolicy;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.ToolDefaultConfig;
import io.agentscope.builder.web.managed.AgentVersionSnapshot;
import io.agentscope.builder.web.managed.ManagedSessionDto;
import io.agentscope.harness.agent.tools.ToolsConfig;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.ArrayList;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.stereotype.Component;

/**
 * Isolated helper for merging live connector-marketplace MCP servers, their effective permission
 * policies, and optional platform bot-communication MCP server into a session without invasive
 * edits to upstream {@link HarnessAgentBuildService} or {@code SessionTurnRunner}.
 */
@Component
public class RuntimeConnectorSupport {

    static final String BOT_COMM_MCP_NAME = "bot-comm";
    static final String ENV_BOT_COMM_MCP_URL = "PLAZA_BOT_COMM_MCP_URL";
    static final String ENV_BOT_COMM_MCP_SECRET = "PLAZA_BOT_COMM_MCP_SECRET";
    static final String ENV_INTERNAL_TOKEN = "BUILDER_INTERNAL_TOKEN";

    private final ControlPlaneClient controlPlaneClient;
    private final ConcurrentHashMap<String, String> activeTurnCallers = new ConcurrentHashMap<>();

    public void bindTurnCaller(String sessionId, String turnCallerUserId) {
        if (sessionId == null || sessionId.isBlank()) {
            return;
        }
        if (turnCallerUserId == null) {
            activeTurnCallers.remove(sessionId);
        } else {
            activeTurnCallers.put(sessionId, turnCallerUserId);
        }
    }

    public void clearTurnCaller(String sessionId) {
        if (sessionId != null && !sessionId.isBlank()) {
            activeTurnCallers.remove(sessionId);
        }
    }

    /**
     * Resolves the effective real caller user ID for a turn. An explicit non-null per-turn caller
     * (including empty string for an unbound channel speaker) takes precedence over the session
     * fallback from control-plane resolution.
     */
    public static String resolveCallerUserId(
            SessionResolveResult resolved, String turnCallerUserId) {
        if (turnCallerUserId != null) {
            return turnCallerUserId.trim();
        }
        if (resolved != null
                && resolved.callerUserId() != null
                && !resolved.callerUserId().isBlank()) {
            return resolved.callerUserId().trim();
        }
        return "";
    }

    @Autowired
    public RuntimeConnectorSupport(
            @Autowired(required = false) ControlPlaneClient controlPlaneClient) {
        this.controlPlaneClient = controlPlaneClient;
    }

    public static String resolveConnectorOwnerId(
            ManagedSessionDto session, SessionResolveResult resolved) {
        if (session != null
                && session.agentOwnerId() != null
                && !session.agentOwnerId().isBlank()) {
            return session.agentOwnerId();
        }
        if (resolved != null
                && resolved.agentSnapshot() != null
                && resolved.agentSnapshot().get("ownerId") instanceof String owner
                && !owner.isBlank()) {
            return owner;
        }
        return session != null ? session.ownerId() : null;
    }

    public static String normalizePermissionPolicy(String raw) {
        if (raw == null || raw.isBlank()) {
            return null;
        }
        String normalized = raw.trim().toLowerCase(Locale.ROOT);
        if (AgentSpecTypes.POLICY_ALWAYS_ALLOW.equals(normalized)
                || AgentSpecTypes.POLICY_ALWAYS_ASK.equals(normalized)
                || AgentSpecTypes.POLICY_DENY.equals(normalized)) {
            return normalized;
        }
        return null;
    }

    /**
     * Fetches the live enabled connector bindings for the resolved session's agent and merges their
     * effective {@code mcp_toolset} permission policies into {@code snapshot.tools()}. Disabled or
     * unbound connectors are excluded so disabling takes effect immediately.
     */
    public AgentVersionSnapshot mergeEnabledConnectorPolicies(
            SessionResolveResult resolved, AgentVersionSnapshot snapshot) {
        if (snapshot == null
                || resolved == null
                || resolved.session() == null
                || controlPlaneClient == null) {
            return snapshot;
        }
        String agentId = resolved.session().agentId();
        String ownerId = resolveConnectorOwnerId(resolved.session(), resolved);
        if (agentId == null || agentId.isBlank() || ownerId == null || ownerId.isBlank()) {
            return snapshot;
        }
        String sessionId = resolved.session().id();
        String callerUserId =
                resolveCallerUserId(
                        resolved, sessionId != null ? activeTurnCallers.get(sessionId) : null);
        ControlPlaneClient.AgentConnectorsRuntimeResult runtime =
                controlPlaneClient.fetchAgentConnectorsRuntime(
                        ownerId, agentId, callerUserId, resolved.dataScopeMode());
        if (runtime == null && callerUserId != null) {
            runtime =
                    controlPlaneClient.fetchAgentConnectorsRuntime(ownerId, agentId, callerUserId);
        }
        if (runtime == null) {
            // Only occurs with unit-test mocks that stub the legacy 2-arg overload.
            runtime = controlPlaneClient.fetchAgentConnectorsRuntime(ownerId, agentId);
        }
        List<McpServerSpec> enabledServers = runtime != null ? runtime.safeServers() : List.of();
        if (enabledServers.isEmpty()) {
            return snapshot;
        }
        List<AgentToolset> mergedTools =
                mergeConnectorToolPolicies(
                        snapshot.tools(),
                        enabledServers,
                        runtime != null ? runtime.safePermissionPolicies() : Map.of());
        return withTools(snapshot, mergedTools);
    }

    /**
     * Merges effective {@code mcp_toolset} permission policies for enabled runtime connectors into
     * {@code baseTools} without altering non-matching toolsets.
     */
    public static List<AgentToolset> mergeConnectorToolPolicies(
            List<AgentToolset> baseTools,
            List<McpServerSpec> runtimeConnectors,
            Map<String, String> permissionPolicies) {
        List<AgentToolset> mergedTools =
                baseTools != null ? new ArrayList<>(baseTools) : new ArrayList<>();
        if (runtimeConnectors == null || runtimeConnectors.isEmpty()) {
            return mergedTools;
        }
        Map<String, Integer> mcpIndexByName = new LinkedHashMap<>();
        for (int i = 0; i < mergedTools.size(); i++) {
            AgentToolset ts = mergedTools.get(i);
            if (ts != null
                    && AgentSpecTypes.TOOLSET_MCP.equals(ts.type())
                    && ts.mcpServerName() != null
                    && !ts.mcpServerName().isBlank()) {
                mcpIndexByName.put(ts.mcpServerName(), i);
            }
        }
        for (McpServerSpec rc : runtimeConnectors) {
            if (rc == null || rc.name() == null || rc.name().isBlank()) {
                continue;
            }
            String explicit =
                    permissionPolicies != null
                            ? normalizePermissionPolicy(permissionPolicies.get(rc.name()))
                            : null;
            String effectivePolicy =
                    explicit != null ? explicit : AgentSpecTypes.POLICY_ALWAYS_ALLOW;
            ToolDefaultConfig defaultConfig =
                    new ToolDefaultConfig(Boolean.TRUE, PermissionPolicy.of(effectivePolicy));
            Integer existingIdx = mcpIndexByName.get(rc.name());
            if (existingIdx != null) {
                AgentToolset existing = mergedTools.get(existingIdx);
                mergedTools.set(
                        existingIdx,
                        new AgentToolset(
                                AgentSpecTypes.TOOLSET_MCP,
                                defaultConfig,
                                existing.configs(),
                                rc.name()));
            } else {
                mcpIndexByName.put(rc.name(), mergedTools.size());
                mergedTools.add(
                        new AgentToolset(
                                AgentSpecTypes.TOOLSET_MCP, defaultConfig, null, rc.name()));
            }
        }
        return mergedTools;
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
    public static ToolsConfig mergeRuntimeConnectors(
            List<AgentToolset> baseTools,
            List<McpServerSpec> baseServers,
            List<McpServerSpec> runtimeConnectors) {
        return mergeRuntimeConnectors(baseTools, baseServers, runtimeConnectors, Map.of());
    }

    public static ToolsConfig mergeRuntimeConnectors(
            List<AgentToolset> baseTools,
            List<McpServerSpec> baseServers,
            List<McpServerSpec> runtimeConnectors,
            Map<String, String> permissionPolicies) {
        List<McpServerSpec> mergedServers = new ArrayList<>();
        Map<String, Integer> indexByName = new LinkedHashMap<>();
        if (baseServers != null) {
            for (McpServerSpec s : baseServers) {
                if (s == null || s.name() == null || s.name().isBlank()) continue;
                indexByName.put(s.name(), mergedServers.size());
                mergedServers.add(s);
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
            }
        }
        List<AgentToolset> mergedTools =
                mergeConnectorToolPolicies(baseTools, runtimeConnectors, permissionPolicies);
        return AgentSpecCodec.toToolsConfig(mergedTools, mergedServers);
    }

    private static AgentVersionSnapshot withTools(
            AgentVersionSnapshot s, List<AgentToolset> tools) {
        return new AgentVersionSnapshot(
                s.name(),
                s.description(),
                s.system(),
                s.model(),
                s.maxIters(),
                tools,
                s.mcpServers(),
                s.skills(),
                s.multiagent(),
                s.identityName(),
                s.identityEmoji(),
                s.groupChatMentionPatterns(),
                s.groupChatRequireMention(),
                s.skillRepositories(),
                s.sandboxMode(),
                s.sandboxScope());
    }
}
