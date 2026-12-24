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
import io.agentscope.harness.agent.tools.McpServerConfig;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.atomic.AtomicLong;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Component;
import org.springframework.web.server.ResponseStatusException;

/**
 * Session-scoped Streamable HTTP MCP client used by the fork MCP App host. Credentials stay on the
 * data plane; the browser never talks to the MCP gateway directly.
 */
@Component
public class ForkMcpJsonRpcClient {

    private static final String PROTOCOL_VERSION = "2025-03-26";
    private static final Duration DEFAULT_TIMEOUT = Duration.ofSeconds(60);

    private final ObjectMapper objectMapper;
    private final HttpClient httpClient;
    private final AtomicLong ids = new AtomicLong(1);

    public ForkMcpJsonRpcClient(ObjectMapper objectMapper) {
        this.objectMapper = objectMapper;
        this.httpClient =
                HttpClient.newBuilder()
                        .version(HttpClient.Version.HTTP_1_1)
                        .connectTimeout(Duration.ofSeconds(15))
                        .followRedirects(HttpClient.Redirect.NORMAL)
                        .build();
    }

    public JsonNode call(McpServerConfig config, String method, JsonNode params) {
        LiveSession session = open(config);
        try {
            return request(session, method, params);
        } finally {
            closeQuietly(session);
        }
    }

    public List<JsonNode> listTools(McpServerConfig config) {
        LiveSession session = open(config);
        try {
            List<JsonNode> tools = new ArrayList<>();
            String cursor = null;
            do {
                ObjectNode params = objectMapper.createObjectNode();
                if (cursor != null) {
                    params.put("cursor", cursor);
                }
                JsonNode result = request(session, "tools/list", params);
                JsonNode list = result.path("tools");
                if (list.isArray()) {
                    list.forEach(tools::add);
                }
                cursor = text(result, "nextCursor");
            } while (cursor != null);
            return tools;
        } finally {
            closeQuietly(session);
        }
    }

    public JsonNode readResource(McpServerConfig config, String uri) {
        ObjectNode params = objectMapper.createObjectNode();
        params.put("uri", uri);
        return call(config, "resources/read", params);
    }

    public JsonNode callTool(McpServerConfig config, String name, JsonNode arguments) {
        ObjectNode params = objectMapper.createObjectNode();
        params.put("name", name);
        params.set(
                "arguments",
                arguments == null || arguments.isNull()
                        ? objectMapper.createObjectNode()
                        : arguments);
        return call(config, "tools/call", params);
    }

    private LiveSession open(McpServerConfig config) {
        if (config == null || config.getUrl() == null || config.getUrl().isBlank()) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "MCP server URL is missing");
        }
        String transport =
                config.getTransport() == null
                        ? "http"
                        : config.getTransport().toLowerCase(Locale.ROOT);
        if ("stdio".equals(transport)) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_REQUEST, "stdio MCP servers cannot host MCP Apps");
        }
        LiveSession session = new LiveSession();
        session.url = withQuery(config.getUrl(), config.getQueryParams());
        session.headers = config.getHeaders() == null ? Map.of() : config.getHeaders();
        session.timeout =
                config.getTimeout() != null && !config.getTimeout().isZero()
                        ? config.getTimeout()
                        : DEFAULT_TIMEOUT;
        ObjectNode params = objectMapper.createObjectNode();
        params.put("protocolVersion", PROTOCOL_VERSION);
        params.set("capabilities", objectMapper.createObjectNode());
        ObjectNode clientInfo = objectMapper.createObjectNode();
        clientInfo.put("name", "agentscope-fork-mcp-app");
        clientInfo.put("version", "1.0.0");
        params.set("clientInfo", clientInfo);
        request(session, "initialize", params);
        notify(session, "notifications/initialized");
        return session;
    }

    private JsonNode request(LiveSession session, String method, JsonNode params) {
        ObjectNode body = objectMapper.createObjectNode();
        body.put("jsonrpc", "2.0");
        body.put("id", ids.getAndIncrement());
        body.put("method", method);
        if (params != null) {
            body.set("params", params);
        }
        JsonNode response = post(session, body, true);
        if (response.has("error") && !response.get("error").isNull()) {
            JsonNode error = response.get("error");
            String message = text(error, "message");
            throw new ResponseStatusException(
                    HttpStatus.BAD_GATEWAY,
                    "MCP " + method + " failed: " + (message == null ? error.toString() : message));
        }
        JsonNode result = response.get("result");
        return result == null || result.isNull() ? objectMapper.createObjectNode() : result;
    }

    private void notify(LiveSession session, String method) {
        ObjectNode body = objectMapper.createObjectNode();
        body.put("jsonrpc", "2.0");
        body.put("method", method);
        post(session, body, false);
    }

    private JsonNode post(LiveSession session, ObjectNode body, boolean expectBody) {
        try {
            HttpRequest.Builder builder =
                    HttpRequest.newBuilder(URI.create(session.url))
                            .timeout(session.timeout)
                            .header("Content-Type", "application/json")
                            .header("Accept", "application/json, text/event-stream")
                            .header("MCP-Protocol-Version", PROTOCOL_VERSION)
                            .POST(
                                    HttpRequest.BodyPublishers.ofString(
                                            objectMapper.writeValueAsString(body),
                                            StandardCharsets.UTF_8));
            if (session.mcpSessionId != null && !session.mcpSessionId.isBlank()) {
                builder.header("Mcp-Session-Id", session.mcpSessionId);
            }
            if (session.headers != null) {
                session.headers.forEach(
                        (key, value) -> {
                            if (key != null
                                    && value != null
                                    && !key.equalsIgnoreCase("Content-Type")
                                    && !key.equalsIgnoreCase("Accept")
                                    && !key.equalsIgnoreCase("Mcp-Session-Id")) {
                                builder.header(key, value);
                            }
                        });
            }
            HttpResponse<String> response =
                    httpClient.send(builder.build(), HttpResponse.BodyHandlers.ofString());
            String sessionHeader =
                    ForkMcpAppSupport.headerIgnoreCase(response.headers().map(), "mcp-session-id");
            if (sessionHeader != null && !sessionHeader.isBlank()) {
                session.mcpSessionId = sessionHeader;
            }
            int status = response.statusCode();
            if (status == 202 || status == 204) {
                return objectMapper.createObjectNode();
            }
            if (status < 200 || status >= 300) {
                throw new ResponseStatusException(
                        HttpStatus.BAD_GATEWAY, "MCP HTTP " + status + " from " + session.url);
            }
            if (!expectBody) {
                return objectMapper.createObjectNode();
            }
            String contentType = response.headers().firstValue("Content-Type").orElse("");
            return ForkMcpAppSupport.parseJsonRpcBody(objectMapper, contentType, response.body());
        } catch (ResponseStatusException ex) {
            throw ex;
        } catch (InterruptedException ex) {
            Thread.currentThread().interrupt();
            throw new ResponseStatusException(HttpStatus.BAD_GATEWAY, "MCP request interrupted");
        } catch (Exception ex) {
            throw new ResponseStatusException(
                    HttpStatus.BAD_GATEWAY, "MCP request failed: " + ex.getMessage(), ex);
        }
    }

    private void closeQuietly(LiveSession session) {
        if (session == null || session.mcpSessionId == null || session.mcpSessionId.isBlank()) {
            return;
        }
        try {
            HttpRequest.Builder builder =
                    HttpRequest.newBuilder(URI.create(session.url))
                            .timeout(Duration.ofSeconds(5))
                            .header("Mcp-Session-Id", session.mcpSessionId)
                            .DELETE();
            if (session.headers != null) {
                session.headers.forEach(
                        (key, value) -> {
                            if (key != null && value != null) {
                                builder.header(key, value);
                            }
                        });
            }
            httpClient.send(builder.build(), HttpResponse.BodyHandlers.discarding());
        } catch (Exception ignored) {
            // Best-effort session teardown.
        }
    }

    static String withQuery(String url, Map<String, String> queryParams) {
        if (queryParams == null || queryParams.isEmpty()) {
            return url;
        }
        StringBuilder out = new StringBuilder(url);
        out.append(url.contains("?") ? '&' : '?');
        boolean first = true;
        for (Map.Entry<String, String> entry : new LinkedHashMap<>(queryParams).entrySet()) {
            if (entry.getKey() == null) {
                continue;
            }
            if (!first) {
                out.append('&');
            }
            first = false;
            out.append(URLEncoder.encode(entry.getKey(), StandardCharsets.UTF_8));
            out.append('=');
            out.append(
                    URLEncoder.encode(
                            entry.getValue() == null ? "" : entry.getValue(),
                            StandardCharsets.UTF_8));
        }
        return out.toString();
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

    private static final class LiveSession {
        private String url;
        private Map<String, String> headers;
        private Duration timeout;
        private String mcpSessionId;
    }
}
