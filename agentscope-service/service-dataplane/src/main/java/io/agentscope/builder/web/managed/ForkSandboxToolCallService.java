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
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;
import org.springframework.http.HttpStatus;
import org.springframework.stereotype.Service;
import org.springframework.web.server.ResponseStatusException;

/** Executes a session-authorized connector tool call on behalf of the sandbox. */
@Service
public class ForkSandboxToolCallService {

    private final ForkMcpAppService mcpAppService;
    private final ObjectMapper objectMapper;

    public ForkSandboxToolCallService(ForkMcpAppService mcpAppService, ObjectMapper objectMapper) {
        this.mcpAppService = mcpAppService;
        this.objectMapper = objectMapper;
    }

    public Map<String, Object> listTools(String ownerId, String sessionId) {
        return mcpAppService.listSandboxTools(ownerId, sessionId);
    }

    public JsonNode call(String ownerId, String sessionId, String toolName, JsonNode arguments) {
        if (toolName == null || toolName.isBlank()) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "tool_name is required");
        }
        String serverName = resolveServerName(ownerId, sessionId, toolName);
        ObjectNode params = objectMapper.createObjectNode();
        params.put("name", toolName);
        params.set(
                "arguments",
                arguments == null || arguments.isNull()
                        ? objectMapper.createObjectNode()
                        : arguments);
        JsonNode raw = mcpAppService.rpc(ownerId, sessionId, serverName, "tools/call", params);
        return unwrap(raw);
    }

    private String resolveServerName(String ownerId, String sessionId, String toolName) {
        Map<String, Object> catalog = mcpAppService.catalog(ownerId, sessionId);
        @SuppressWarnings("unchecked")
        List<Map<String, Object>> servers =
                (List<Map<String, Object>>) catalog.getOrDefault("servers", List.of());
        Set<String> serverNames = new LinkedHashSet<>();
        for (Map<String, Object> server : servers) {
            Object name = server.get("serverName");
            if (name != null) {
                serverNames.add(String.valueOf(name));
            }
        }
        ForkMcpAppSupport.PrefixedTool parsed =
                ForkMcpAppSupport.splitToolName(toolName, serverNames);
        if (parsed.serverName() != null) {
            return parsed.serverName();
        }
        for (Map<String, Object> server : servers) {
            @SuppressWarnings("unchecked")
            List<Map<String, Object>> tools =
                    (List<Map<String, Object>>) server.getOrDefault("tools", List.of());
            for (Map<String, Object> tool : tools) {
                String name = String.valueOf(tool.getOrDefault("name", ""));
                if (name.equals(parsed.remoteToolName()) || name.equals(toolName)) {
                    return String.valueOf(server.get("serverName"));
                }
            }
        }
        throw new ResponseStatusException(HttpStatus.NOT_FOUND, "当前会话找不到连接器工具：" + toolName);
    }

    private JsonNode unwrap(JsonNode raw) {
        if (raw == null || raw.isNull()) {
            return objectMapper.createObjectNode();
        }
        if (raw.has("content") && raw.get("content").isArray()) {
            StringBuilder text = new StringBuilder();
            for (JsonNode item : raw.get("content")) {
                if (item != null && "text".equals(item.path("type").asText()) && item.has("text")) {
                    if (text.length() > 0) {
                        text.append('\n');
                    }
                    text.append(item.get("text").asText(""));
                }
            }
            if (text.length() > 0) {
                try {
                    return objectMapper.readTree(text.toString());
                } catch (Exception ignored) {
                    ObjectNode wrap = objectMapper.createObjectNode();
                    wrap.put("text", text.toString());
                    return wrap;
                }
            }
        }
        return raw;
    }
}
