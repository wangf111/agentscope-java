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
package io.agentscope.builder.web.managed.dingtalk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.Test;

class DingTalkThinkingEmotionTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void attachPostsThinkingEmotionOnOriginalMessage() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<Recorded> calls = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(exchange, 200, "{\"accessToken\":\"tok-1\",\"expireIn\":7200}");
                        return;
                    }
                    calls.add(
                            new Recorded(
                                    path,
                                    new String(
                                            exchange.getRequestBody().readAllBytes(),
                                            StandardCharsets.UTF_8)));
                    writeJson(exchange, 200, "{\"success\":true}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkThinkingEmotion emotion =
                    new DingTalkThinkingEmotion(apiBase, tokens, "robot-1");

            emotion.attach("msg-origin-1", "cid-group-99").block();

            assertEquals(1, calls.size());
            assertEquals("/v1.0/robot/emotion/reply", calls.get(0).path());
            JsonNode body = MAPPER.readTree(calls.get(0).body());
            assertEquals("robot-1", body.path("robotCode").asText());
            assertEquals("msg-origin-1", body.path("openMsgId").asText());
            assertEquals("cid-group-99", body.path("openConversationId").asText());
            assertEquals(2, body.path("emotionType").asInt());
            assertEquals("🤔思考中", body.path("emotionName").asText());
            assertEquals("2659900", body.path("textEmotion").path("emotionId").asText());
            assertEquals("im_bg_1", body.path("textEmotion").path("backgroundId").asText());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void recallPostsThinkingEmotionRecall() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<String> paths = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(exchange, 200, "{\"accessToken\":\"tok-1\",\"expireIn\":7200}");
                        return;
                    }
                    paths.add(path);
                    writeJson(exchange, 200, "{\"success\":true}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkThinkingEmotion emotion =
                    new DingTalkThinkingEmotion(apiBase, tokens, "robot-1");

            emotion.recall("msg-origin-1", "cid-group-99").block();

            assertEquals(List.of("/v1.0/robot/emotion/recall"), paths);
        } finally {
            server.stop(0);
        }
    }

    @Test
    void missingIdsSkipEmotionCalls() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<String> paths = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    paths.add(exchange.getRequestURI().getPath());
                    writeJson(exchange, 200, "{\"success\":true}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkThinkingEmotion emotion =
                    new DingTalkThinkingEmotion(apiBase, tokens, "robot-1");

            emotion.attach("", "cid-group-99").block();
            emotion.recall("msg-origin-1", " ").block();

            assertTrue(paths.isEmpty());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void attachFailureDoesNotFailTheTurn() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(exchange, 200, "{\"accessToken\":\"tok-1\",\"expireIn\":7200}");
                        return;
                    }
                    writeJson(exchange, 500, "{\"code\":\"system.err\"}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkThinkingEmotion emotion =
                    new DingTalkThinkingEmotion(apiBase, tokens, "robot-1");

            emotion.attach("msg-origin-1", "cid-group-99").block();
        } finally {
            server.stop(0);
        }
    }

    private record Recorded(String path, String body) {}

    private static void writeJson(
            com.sun.net.httpserver.HttpExchange exchange, int status, String json)
            throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, bytes.length);
        try (OutputStream os = exchange.getResponseBody()) {
            os.write(bytes);
        }
    }
}
