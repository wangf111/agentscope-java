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
import io.agentscope.builder.web.managed.ForkSandboxToolCallService;
import io.agentscope.builder.web.managed.ForkSandboxToolTokenService;
import org.springframework.http.HttpStatus;
import org.springframework.http.MediaType;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestHeader;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;
import reactor.core.publisher.Mono;
import reactor.core.scheduler.Schedulers;

/** Session-scoped connector tool proxy for Docker sandbox Python scripts. */
@RestController
@RequestMapping("/api/sandbox/tools")
public class ForkSandboxToolController {

    private final ForkSandboxToolTokenService tokenService;
    private final ForkSandboxToolCallService callService;
    private final ObjectMapper objectMapper;

    public ForkSandboxToolController(
            ForkSandboxToolTokenService tokenService,
            ForkSandboxToolCallService callService,
            ObjectMapper objectMapper) {
        this.tokenService = tokenService;
        this.callService = callService;
        this.objectMapper = objectMapper;
    }

    @GetMapping(produces = MediaType.APPLICATION_JSON_VALUE)
    public Mono<String> list(
            @RequestHeader(value = "X-Agentscope-Sandbox-Token", required = false) String token) {
        return Mono.fromCallable(
                        () -> {
                            ForkSandboxToolTokenService.SessionRef session = requireSession(token);
                            return objectMapper.writeValueAsString(
                                    callService.listTools(session.ownerId(), session.sessionId()));
                        })
                .subscribeOn(Schedulers.boundedElastic());
    }

    @PostMapping(
            value = "/call",
            consumes = MediaType.APPLICATION_JSON_VALUE,
            produces = MediaType.APPLICATION_JSON_VALUE)
    public Mono<String> call(
            @RequestHeader(value = "X-Agentscope-Sandbox-Token", required = false) String token,
            @RequestBody String body) {
        return Mono.fromCallable(
                        () -> {
                            ForkSandboxToolTokenService.SessionRef session = requireSession(token);
                            JsonNode payload =
                                    body == null || body.isBlank()
                                            ? objectMapper.createObjectNode()
                                            : objectMapper.readTree(body);
                            String toolName = payload.path("tool_name").asText(null);
                            JsonNode arguments = payload.get("arguments");
                            JsonNode result =
                                    callService.call(
                                            session.ownerId(),
                                            session.sessionId(),
                                            toolName,
                                            arguments);
                            return objectMapper.writeValueAsString(result);
                        })
                .subscribeOn(Schedulers.boundedElastic());
    }

    private ForkSandboxToolTokenService.SessionRef requireSession(String token) {
        try {
            return tokenService.require(token);
        } catch (IllegalArgumentException ex) {
            throw new ResponseStatusException(HttpStatus.UNAUTHORIZED, ex.getMessage());
        }
    }
}
