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
package io.agentscope.builder.web.api;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import io.agentscope.builder.web.managed.ForkMcpAppService;
import java.util.Map;
import org.springframework.security.core.Authentication;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Scheduler;
import reactor.core.scheduler.Schedulers;

/** Fork-only session APIs that let Chat host MCP Apps without exposing MCP credentials. */
@RestController
@RequestMapping("/api/sessions/{id}/mcp-apps")
public class ForkMcpAppController {

    private static final Scheduler BLOCKING = Schedulers.boundedElastic();

    private final ForkMcpAppService mcpAppService;
    private final ObjectMapper objectMapper;

    public ForkMcpAppController(ForkMcpAppService mcpAppService, ObjectMapper objectMapper) {
        this.mcpAppService = mcpAppService;
        this.objectMapper = objectMapper;
    }

    @GetMapping("/resolve")
    public Mono<Map<String, Object>> resolve(
            @PathVariable("id") String id,
            @RequestParam("toolName") String toolName,
            Authentication auth) {
        String userId = (String) auth.getPrincipal();
        return Mono.fromCallable(() -> mcpAppService.resolve(userId, id, toolName))
                .subscribeOn(BLOCKING);
    }

    @GetMapping("/catalog")
    public Mono<Map<String, Object>> catalog(@PathVariable("id") String id, Authentication auth) {
        String userId = (String) auth.getPrincipal();
        return Mono.fromCallable(() -> mcpAppService.catalog(userId, id)).subscribeOn(BLOCKING);
    }

    @GetMapping("/resource")
    public Mono<Map<String, Object>> resource(
            @PathVariable("id") String id,
            @RequestParam("serverName") String serverName,
            @RequestParam("uri") String uri,
            Authentication auth) {
        String userId = (String) auth.getPrincipal();
        return Mono.fromCallable(() -> mcpAppService.readUiResource(userId, id, serverName, uri))
                .subscribeOn(BLOCKING);
    }

    @PostMapping("/rpc")
    public Mono<Object> rpc(
            @PathVariable("id") String id, @RequestBody RpcRequest body, Authentication auth) {
        String userId = (String) auth.getPrincipal();
        return Mono.fromCallable(
                        () ->
                                toPlainJson(
                                        mcpAppService.rpc(
                                                userId,
                                                id,
                                                body == null ? null : body.serverName(),
                                                body == null ? null : body.method(),
                                                toJsonNode(body == null ? null : body.params()))))
                .subscribeOn(BLOCKING);
    }

    private JsonNode toJsonNode(Object params) {
        if (params == null) {
            return objectMapper.createObjectNode();
        }
        if (params instanceof JsonNode node) {
            return node;
        }
        return objectMapper.valueToTree(params);
    }

    private Object toPlainJson(JsonNode node) {
        if (node == null || node.isNull() || node.isMissingNode()) {
            return Map.of();
        }
        return objectMapper.convertValue(node, Object.class);
    }

    /** Boot 4 WebFlux uses Jackson 3, which cannot bind Jackson 2 {@link JsonNode}. */
    public record RpcRequest(String serverName, String method, Object params) {}
}
