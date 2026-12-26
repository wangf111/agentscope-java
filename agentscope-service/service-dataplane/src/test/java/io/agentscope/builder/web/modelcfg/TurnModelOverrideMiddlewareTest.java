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
package io.agentscope.builder.web.modelcfg;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.core.message.TextBlock;
import io.agentscope.core.message.ToolResultBlock;
import io.agentscope.core.message.ToolUseBlock;
import io.agentscope.core.middleware.ModelCallInput;
import io.agentscope.core.model.ChatResponse;
import io.agentscope.core.model.GenerateOptions;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Flux;

class TurnModelOverrideMiddlewareTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void switchesOpenAiModelAndForwardsOverridesToTargetBaseUrl() throws Exception {
        AtomicReference<String> capturedAuth = new AtomicReference<>();
        AtomicReference<String> capturedPath = new AtomicReference<>();
        AtomicReference<String> capturedBody = new AtomicReference<>();

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/",
                exchange -> {
                    capturedPath.set(exchange.getRequestURI().getPath());
                    capturedAuth.set(exchange.getRequestHeaders().getFirst("Authorization"));
                    byte[] reqBytes = exchange.getRequestBody().readAllBytes();
                    capturedBody.set(new String(reqBytes, StandardCharsets.UTF_8));

                    String sse =
                            "data:"
                                + " {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"
                                + "data: [DONE]\n\n";
                    byte[] out = sse.getBytes(StandardCharsets.UTF_8);
                    exchange.getResponseHeaders()
                            .set("Content-Type", "text/event-stream; charset=utf-8");
                    exchange.sendResponseHeaders(200, out.length);
                    try (OutputStream os = exchange.getResponseBody()) {
                        os.write(out);
                    }
                });
        server.start();

        try {
            int port = server.getAddress().getPort();
            String baseUrl = "http://127.0.0.1:" + port + "/v1";
            String secretKey = "sk-test-override-key-7788";

            ResolvedModelConfig cfg =
                    new ResolvedModelConfig(
                            false,
                            "user",
                            "um_1",
                            "openai",
                            "custom-qwen-test",
                            baseUrl,
                            secretKey,
                            0.25,
                            0.85,
                            512,
                            4096,
                            null,
                            true,
                            null,
                            null,
                            false);

            RuntimeContext rc =
                    RuntimeContext.builder().put(ResolvedModelConfig.class, cfg).build();
            TurnModelOverrideMiddleware mw =
                    new TurnModelOverrideMiddleware(new ModelInstanceCache(16, 60_000));

            Msg userMsg =
                    Msg.builder()
                            .role(MsgRole.USER)
                            .content(TextBlock.builder().text("hello").build())
                            .build();
            ModelCallInput initial =
                    new ModelCallInput(
                            List.of(userMsg), List.of(), GenerateOptions.builder().build(), null);

            AtomicReference<ModelCallInput> seenInput = new AtomicReference<>();
            mw.onModelCall(
                            null,
                            rc,
                            initial,
                            updated -> {
                                seenInput.set(updated);
                                return Flux.empty();
                            })
                    .collectList()
                    .block();

            ModelCallInput overridden = seenInput.get();
            assertNotNull(overridden);
            assertNotNull(overridden.model());

            List<ChatResponse> responses =
                    overridden.model().stream(
                                    overridden.messages(), overridden.tools(), overridden.options())
                            .collectList()
                            .block();
            assertNotNull(responses);
            assertFalse(responses.isEmpty());

            assertEquals("Bearer " + secretKey, capturedAuth.get());
            assertTrue(
                    capturedPath.get() != null && capturedPath.get().endsWith("/chat/completions"),
                    "unexpected path: " + capturedPath.get());

            JsonNode reqJson = MAPPER.readTree(capturedBody.get());
            assertEquals("custom-qwen-test", reqJson.path("model").asText());
            assertEquals(0.25, reqJson.path("temperature").asDouble(), 1e-6);
            assertEquals(0.85, reqJson.path("top_p").asDouble(), 1e-6);
            assertEquals(512, reqJson.path("max_tokens").asInt());
            assertEquals("enabled", reqJson.path("thinking").path("type").asText());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void trimsHistoryByCompleteUserTurnsWithoutSplittingToolCallPairs() {
        Msg sys = textMsg(MsgRole.SYSTEM, "system prompt");

        // Turn 1 (with tool call & tool result)
        Msg u1 = textMsg(MsgRole.USER, "turn 1 question");
        Msg a1Tool = toolUseMsg("call_1", "search");
        Msg t1Result = toolResultMsg(MsgRole.TOOL, "call_1", "search", "result 1");
        Msg a1Final = textMsg(MsgRole.ASSISTANT, "turn 1 answer");

        // Turn 2 (with tool call & tool result wrapped as USER role)
        Msg u2 = textMsg(MsgRole.USER, "turn 2 question");
        Msg a2Tool = toolUseMsg("call_2", "calc");
        Msg t2Result = toolResultMsg(MsgRole.TOOL, "call_2", "calc", "42");
        Msg a2Final = textMsg(MsgRole.ASSISTANT, "turn 2 answer");

        // Turn 3
        Msg u3 = textMsg(MsgRole.USER, "turn 3 question");
        Msg a3Final = textMsg(MsgRole.ASSISTANT, "turn 3 answer");

        List<Msg> full =
                List.of(
                        sys, u1, a1Tool, t1Result, a1Final, u2, a2Tool, t2Result, a2Final, u3,
                        a3Final);

        // Keep last 2 complete turns -> system + turn 2 (intact tool pair!) + turn 3
        List<Msg> trimmed = TurnModelOverrideMiddleware.trimHistoryByRounds(full, 2);
        assertEquals(List.of(sys, u2, a2Tool, t2Result, a2Final, u3, a3Final), trimmed);

        // Keep last 1 complete turn -> system + turn 3
        List<Msg> trimmedOne = TurnModelOverrideMiddleware.trimHistoryByRounds(full, 1);
        assertEquals(List.of(sys, u3, a3Final), trimmedOne);

        // Null historyRounds -> untouched
        assertEquals(full, TurnModelOverrideMiddleware.trimHistoryByRounds(full, null));
    }

    @Test
    void toStringNeverLeaksPlaintextApiKey() {
        String secret = "sk-super-secret-do-not-log-9999";
        ResolvedModelConfig cfg =
                new ResolvedModelConfig(
                        false,
                        "platform",
                        "pm_1",
                        "openai",
                        "qwen3-max",
                        "http://10.0.0.5:8000/v1",
                        secret,
                        0.7,
                        0.9,
                        2048,
                        8192,
                        10,
                        false,
                        null,
                        null,
                        true);
        String rendered = cfg.toString();
        assertFalse(rendered.contains(secret), "toString must never contain plaintext apiKey");
        assertTrue(rendered.contains("apiKeyConfigured=true"));
    }

    private static Msg textMsg(MsgRole role, String text) {
        return Msg.builder().role(role).content(TextBlock.builder().text(text).build()).build();
    }

    private static Msg toolUseMsg(String id, String name) {
        return Msg.builder()
                .role(MsgRole.ASSISTANT)
                .content(ToolUseBlock.builder().id(id).name(name).input(Map.of()).build())
                .build();
    }

    private static Msg toolResultMsg(MsgRole role, String id, String name, String output) {
        return Msg.builder()
                .role(role)
                .content(
                        ToolResultBlock.builder()
                                .id(id)
                                .name(name)
                                .output(TextBlock.builder().text(output).build())
                                .build())
                .build();
    }
}
