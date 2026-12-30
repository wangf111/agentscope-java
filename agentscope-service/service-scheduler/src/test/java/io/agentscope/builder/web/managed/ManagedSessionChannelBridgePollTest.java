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

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.Executors;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.Test;
import org.springframework.web.reactive.function.client.WebClient;

class ManagedSessionChannelBridgePollTest {

    private HttpServer server;
    private final List<String> eventQueries = new CopyOnWriteArrayList<>();

    @AfterEach
    void stop() {
        if (server != null) {
            server.stop(0);
        }
    }

    @Test
    void pollAsksOnlyForReplyAndProgressEventsAndReturnsAgentMessage() throws Exception {
        startServer(
                exchange -> {
                    String query = exchange.getRequestURI().getQuery();
                    eventQueries.add(query == null ? "" : query);
                    if (query != null && query.contains("types=")) {
                        writeJson(
                                exchange,
                                200,
                                eventsJson(
                                        event(2, SessionEventTypes.AGENT_MESSAGE, "知识库答案"),
                                        event(3, SessionEventTypes.SESSION_STATUS_IDLE, null)));
                        return;
                    }
                    writeJson(exchange, 500, "{\"error\":\"unfiltered poll too large\"}");
                });

        String reply =
                bridge(5_000, 50)
                        .dispatchAndAwaitReply("owner-1", "agent-1", "ext-1", "问一句")
                        .block();

        assertEquals("知识库答案", reply);
        assertTrue(
                eventQueries.stream()
                        .anyMatch(q -> q.contains("types=") && q.contains("agent.message")),
                "poll must request agent.message via types filter: " + eventQueries);
        assertTrue(
                eventQueries.stream()
                        .noneMatch(
                                q ->
                                        q.contains("agent.tool_result")
                                                || q.contains("agent.mcp_tool_result")),
                "poll must not pull bulky tool results: " + eventQueries);
    }

    @Test
    void timeoutFetchesLastAgentMessageInsteadOfLeakingEnglishProcessingText() throws Exception {
        startServer(
                exchange -> {
                    String query = exchange.getRequestURI().getQuery();
                    eventQueries.add(query == null ? "" : query);
                    boolean messageOnly =
                            query != null
                                    && query.contains("types=")
                                    && query.contains("agent.message")
                                    && !query.contains("agent.thinking");
                    if (messageOnly) {
                        writeJson(
                                exchange,
                                200,
                                eventsJson(
                                        event(9, SessionEventTypes.AGENT_MESSAGE, "超时前已经写完的答案")));
                        return;
                    }
                    writeJson(exchange, 200, eventsJson());
                });

        String reply =
                bridge(250, 40).dispatchAndAwaitReply("owner-1", "agent-1", "ext-1", "问一句").block();

        assertEquals("超时前已经写完的答案", reply);
        assertFalse(reply.contains("still processing"));
    }

    @Test
    void timeoutWithoutAnswerUsesChineseCopy() throws Exception {
        startServer(exchange -> writeJson(exchange, 200, eventsJson()));

        String reply =
                bridge(250, 40).dispatchAndAwaitReply("owner-1", "agent-1", "ext-1", "问一句").block();

        assertEquals("回答超时，请稍后再问一次。", reply);
        assertFalse(reply.contains("still processing"));
        assertFalse(reply.contains("the agent"));
    }

    private ManagedSessionChannelBridge bridge(long timeoutMs, long pollMs) {
        WebClient client =
                WebClient.builder()
                        .baseUrl("http://127.0.0.1:" + server.getAddress().getPort())
                        .build();
        return new ManagedSessionChannelBridge(client, client, timeoutMs, pollMs);
    }

    private void startServer(Handler eventsHandler) throws IOException {
        server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/api/internal/sessions/find-or-create".equals(path)) {
                        writeJson(
                                exchange,
                                200,
                                "{\"id\":\"sess-1\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                        return;
                    }
                    if (path.contains("/events/stream")) {
                        exchange.sendResponseHeaders(500, -1);
                        exchange.close();
                        return;
                    }
                    if (path.endsWith("/events") && "POST".equals(exchange.getRequestMethod())) {
                        writeJson(
                                exchange,
                                200,
                                "[" + eventJson(1, SessionEventTypes.USER_MESSAGE, "问一句") + "]");
                        return;
                    }
                    if (path.endsWith("/events") && "GET".equals(exchange.getRequestMethod())) {
                        eventsHandler.handle(exchange);
                        return;
                    }
                    exchange.sendResponseHeaders(404, -1);
                    exchange.close();
                });
        server.setExecutor(Executors.newCachedThreadPool());
        server.start();
    }

    private static void writeJson(HttpExchange exchange, int status, String body)
            throws IOException {
        byte[] bytes = body.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().add("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, bytes.length);
        exchange.getResponseBody().write(bytes);
        exchange.close();
    }

    private static String eventsJson(String... events) {
        return "[" + String.join(",", events) + "]";
    }

    private static String event(long seq, String type, String text) {
        return eventJson(seq, type, text);
    }

    private static String eventJson(long seq, String type, String text) {
        try {
            Map<String, Object> payload = text == null ? Map.of() : Map.of("text", text);
            return new ObjectMapper()
                    .writeValueAsString(
                            new SessionEventDto(
                                    "e" + seq, "sess-1", seq, type, payload, null, seq));
        } catch (Exception ex) {
            throw new IllegalStateException(ex);
        }
    }

    @FunctionalInterface
    private interface Handler {
        void handle(HttpExchange exchange) throws IOException;
    }
}
