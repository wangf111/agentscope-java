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
package io.agentscope.builder.web.managed;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.databind.node.ObjectNode;
import io.agentscope.builder.control.ControlPlaneClient;
import io.agentscope.builder.control.SessionResolveResult;
import io.agentscope.builder.web.catalog.RuntimeConnectorSupport;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.AgentToolset;
import io.agentscope.builder.web.catalog.spec.AgentSpecTypes.McpServerSpec;
import io.agentscope.harness.agent.tools.McpServerConfig;
import io.agentscope.harness.agent.tools.ToolsConfig;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Service;
import org.springframework.web.server.ResponseStatusException;

/** Resolves session MCP servers and proxies MCP App resource / tool traffic. */
@Service
public class ForkMcpAppService {

    private static final Set<String> ALLOWED_METHODS =
            Set.of("tools/call", "tools/list", "resources/read", "resources/list", "ping");

    private final ControlPlaneClient controlPlaneClient;
    private final VaultCredentialResolver vaultCredentialResolver;
    private final ForkMcpJsonRpcClient mcpClient;
    private final ObjectMapper objectMapper;

    public ForkMcpAppService(
            ControlPlaneClient controlPlaneClient,
            VaultCredentialResolver vaultCredentialResolver,
            ForkMcpJsonRpcClient mcpClient,
            ObjectMapper objectMapper) {
        this.controlPlaneClient = controlPlaneClient;
        this.vaultCredentialResolver = vaultCredentialResolver;
        this.mcpClient = mcpClient;
        this.objectMapper = objectMapper;
    }

    public Map<String, Object> resolve(String ownerId, String sessionId, String toolName) {
        SessionMcp session = load(ownerId, sessionId);
        if (session.servers.isEmpty()) {
            return Map.of("supported", false, "toolName", toolName == null ? "" : toolName);
        }
        ForkMcpAppSupport.PrefixedTool parsed =
                ForkMcpAppSupport.splitToolName(toolName, session.servers.keySet());
        if (parsed.serverName() != null) {
            Map<String, Object> found =
                    resolveOnServer(
                            session, parsed.serverName(), parsed.remoteToolName(), toolName);
            if (found != null) {
                return found;
            }
        } else {
            for (String serverName : session.servers.keySet()) {
                Map<String, Object> found =
                        resolveOnServer(session, serverName, parsed.remoteToolName(), toolName);
                if (found != null) {
                    return found;
                }
            }
        }
        return Map.of("supported", false, "toolName", toolName == null ? "" : toolName);
    }

    /**
     * Lists the MCP App metadata declared by the tool definitions of this session's MCP servers.
     * The adapter uses this list to annotate messages, including historical ones, so the browser
     * only resolves tools that actually declare an MCP App. Tools without a UI are retained as
     * names only because the first matching tool determines the result in {@link #resolve}.
     */
    public Map<String, Object> catalog(String ownerId, String sessionId) {
        SessionMcp session = load(ownerId, sessionId);
        java.util.List<Map<String, Object>> servers = new java.util.ArrayList<>();
        boolean partial = false;
        for (Map.Entry<String, McpServerConfig> entry : session.servers.entrySet()) {
            java.util.List<Map<String, Object>> tools = new java.util.ArrayList<>();
            try {
                for (JsonNode tool : mcpClient.listTools(entry.getValue())) {
                    String name = text(tool, "name");
                    if (name == null) {
                        continue;
                    }
                    Map<String, Object> item = new LinkedHashMap<>();
                    item.put("name", name);
                    String uri = ForkMcpAppSupport.uiResourceUri(tool);
                    if (uri != null) {
                        item.put("_meta", Map.of("ui", Map.of("resourceUri", uri)));
                    }
                    tools.add(item);
                }
            } catch (RuntimeException ex) {
                // An unavailable MCP server must not prevent the conversation from loading.
                partial = true;
                tools.clear();
            }
            Map<String, Object> server = new LinkedHashMap<>();
            server.put("serverName", entry.getKey());
            server.put("tools", tools);
            servers.add(server);
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("servers", servers);
        out.put("partial", partial);
        return out;
    }

    public Map<String, Object> listSandboxTools(String ownerId, String sessionId) {
        SessionMcp session = load(ownerId, sessionId);
        java.util.List<Map<String, Object>> tools = new java.util.ArrayList<>();
        boolean partial = false;
        for (Map.Entry<String, McpServerConfig> entry : session.servers.entrySet()) {
            try {
                for (JsonNode tool : mcpClient.listTools(entry.getValue())) {
                    String remote = text(tool, "name");
                    if (remote == null) {
                        continue;
                    }
                    Map<String, Object> item = new LinkedHashMap<>();
                    item.put("name", entry.getKey() + "__" + remote);
                    item.put("serverName", entry.getKey());
                    item.put("remoteName", remote);
                    String description = text(tool, "description");
                    if (description != null) {
                        item.put("description", description);
                    }
                    if (tool.has("inputSchema") && !tool.get("inputSchema").isNull()) {
                        item.put(
                                "inputSchema",
                                objectMapper.convertValue(tool.get("inputSchema"), Map.class));
                    }
                    tools.add(item);
                }
            } catch (RuntimeException ex) {
                partial = true;
            }
        }
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("tools", tools);
        out.put("partial", partial);
        return out;
    }

    public Map<String, Object> readUiResource(
            String ownerId, String sessionId, String serverName, String uri) {
        if (uri == null || !uri.startsWith("ui://")) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_REQUEST, "ui:// resource URI required");
        }
        SessionMcp session = load(ownerId, sessionId);
        McpServerConfig config = requireServer(session, serverName);
        JsonNode result = mcpClient.readResource(config, uri);
        String html = ForkMcpAppSupport.htmlFromResource(result);
        if (html == null || html.isBlank()) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_GATEWAY, "MCP App resource did not return HTML");
        }
        JsonNode meta = ForkMcpAppSupport.resourceMeta(result);
        Map<String, Object> out = new LinkedHashMap<>();
        out.put("serverName", serverName);
        out.put("uri", uri);
        out.put("mimeType", ForkMcpAppSupport.MCP_APP_MIME);
        out.put("html", html);
        out.put("resourceDomains", ForkMcpAppSupport.cspDomains(meta, "resourceDomains"));
        out.put("connectDomains", ForkMcpAppSupport.cspDomains(meta, "connectDomains"));
        return out;
    }

    public JsonNode rpc(
            String ownerId, String sessionId, String serverName, String method, JsonNode params) {
        if (method == null || !ALLOWED_METHODS.contains(method)) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_REQUEST, "MCP method is not allowed: " + method);
        }
        SessionMcp session = load(ownerId, sessionId);
        McpServerConfig config = requireServer(session, serverName);
        JsonNode safeParams =
                params == null || params.isNull() ? objectMapper.createObjectNode() : params;
        if ("resources/read".equals(method)) {
            String uri = text(safeParams, "uri");
            if (uri == null || !uri.startsWith("ui://")) {
                throw new ResponseStatusException(
                        HttpStatus.BAD_REQUEST, "MCP App resource reads must use ui:// URIs");
            }
        }
        if ("tools/call".equals(method)) {
            String name = text(safeParams, "name");
            if (name == null) {
                throw new ResponseStatusException(
                        HttpStatus.BAD_REQUEST, "tools/call name required");
            }
            ForkMcpAppSupport.PrefixedTool parsed =
                    ForkMcpAppSupport.splitToolName(name, session.servers.keySet());
            if (parsed.serverName() != null && !serverName.equals(parsed.serverName())) {
                throw new ResponseStatusException(
                        HttpStatus.BAD_REQUEST, "tools/call server mismatch");
            }
            ObjectNode rewritten =
                    safeParams instanceof ObjectNode objectNode
                            ? objectNode.deepCopy()
                            : objectMapper.convertValue(safeParams, ObjectNode.class);
            rewritten.put("name", parsed.remoteToolName());
            safeParams = rewritten;
        }
        if ("ping".equals(method)) {
            return objectMapper.createObjectNode();
        }
        return mcpClient.call(config, method, safeParams);
    }

    private Map<String, Object> resolveOnServer(
            SessionMcp session, String serverName, String remoteToolName, String originalName) {
        McpServerConfig config = session.servers.get(serverName);
        if (config == null) {
            return null;
        }
        for (JsonNode tool : mcpClient.listTools(config)) {
            String name = text(tool, "name");
            if (name == null) {
                continue;
            }
            if (!name.equals(remoteToolName) && !name.equals(originalName)) {
                continue;
            }
            String uri = ForkMcpAppSupport.uiResourceUri(tool);
            if (uri == null) {
                return Map.of(
                        "supported",
                        false,
                        "toolName",
                        originalName,
                        "serverName",
                        serverName,
                        "remoteToolName",
                        name);
            }
            Map<String, Object> out = new LinkedHashMap<>();
            out.put("supported", true);
            out.put("toolName", originalName);
            out.put("serverName", serverName);
            out.put("remoteToolName", name);
            out.put("resourceUri", uri);
            out.put("mimeType", ForkMcpAppSupport.MCP_APP_MIME);
            return out;
        }
        return null;
    }

    private SessionMcp load(String ownerId, String sessionId) {
        SessionResolveResult resolved = controlPlaneClient.resolveSession(sessionId, ownerId);
        authorize(ownerId, resolved);
        AgentVersionSnapshotHolder snapshot = snapshotOf(resolved);
        String connectorOwnerId =
                RuntimeConnectorSupport.resolveConnectorOwnerId(resolved.session(), resolved);
        String callerUserId = RuntimeConnectorSupport.resolveCallerUserId(resolved, ownerId);
        ControlPlaneClient.AgentConnectorsRuntimeResult runtime =
                controlPlaneClient.fetchAgentConnectorsRuntime(
                        connectorOwnerId,
                        resolved.session().agentId(),
                        callerUserId,
                        resolved.dataScopeMode());
        ToolsConfig toolsConfig =
                RuntimeConnectorSupport.mergeRuntimeConnectors(
                        snapshot.tools,
                        snapshot.mcpServers,
                        runtime == null ? List.of() : runtime.safeServers());
        toolsConfig =
                vaultCredentialResolver.resolveSessionToolsConfig(
                        toolsConfig, resolved.vaultCredentials());
        Map<String, McpServerConfig> servers = new LinkedHashMap<>();
        if (toolsConfig != null && toolsConfig.getMcpServers() != null) {
            servers.putAll(toolsConfig.getMcpServers());
        }
        return new SessionMcp(servers);
    }

    private static void authorize(String ownerId, SessionResolveResult resolved) {
        if (resolved == null || resolved.session() == null) {
            throw new ResponseStatusException(HttpStatus.NOT_FOUND, "Session not found");
        }
        String sessionOwner = resolved.session().ownerId();
        if (ownerId != null && ownerId.equals(sessionOwner)) {
            return;
        }
        // Chat / workspace sessions are owned by namespace:{tenant}:{namespace}, not the JWT user.
        if (sessionOwner != null && sessionOwner.startsWith("namespace:")) {
            return;
        }
        throw new ResponseStatusException(HttpStatus.FORBIDDEN, "Session access denied");
    }

    private AgentVersionSnapshotHolder snapshotOf(SessionResolveResult resolved) {
        if (resolved.agentSnapshot() == null || resolved.agentSnapshot().isEmpty()) {
            throw new ResponseStatusException(
                    HttpStatus.NOT_FOUND, "Session agent snapshot is missing");
        }
        try {
            var snapshot =
                    objectMapper.convertValue(
                            resolved.agentSnapshot(),
                            io.agentscope.builder.web.managed.AgentVersionSnapshot.class);
            return new AgentVersionSnapshotHolder(snapshot.tools(), snapshot.mcpServers());
        } catch (IllegalArgumentException ex) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_GATEWAY, "Failed to parse session agent snapshot");
        }
    }

    private static McpServerConfig requireServer(SessionMcp session, String serverName) {
        if (serverName == null || serverName.isBlank()) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "serverName is required");
        }
        McpServerConfig config = session.servers.get(serverName);
        if (config == null) {
            throw new ResponseStatusException(
                    HttpStatus.NOT_FOUND, "MCP server is not available on this session");
        }
        return config;
    }

    private static String text(JsonNode node, String field) {
        if (node == null) {
            return null;
        }
        JsonNode value = node.get(field);
        if (value == null || value.isNull() || !value.isValueNode()) {
            return null;
        }
        String text = value.asText();
        return text == null || text.isBlank() ? null : text;
    }

    private record SessionMcp(Map<String, McpServerConfig> servers) {}

    private record AgentVersionSnapshotHolder(
            List<AgentToolset> tools, List<McpServerSpec> mcpServers) {}
}
