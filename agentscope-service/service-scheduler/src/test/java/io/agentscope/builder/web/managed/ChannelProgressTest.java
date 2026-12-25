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
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.builder.runtime.config.ChannelConfigEntry;
import io.agentscope.builder.web.config.ChannelRuntimeCatalog;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.gateway.ChannelManager;
import io.agentscope.harness.agent.gateway.channel.Channel;
import io.agentscope.harness.agent.gateway.channel.ChannelConfig;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;
import org.springframework.web.reactive.function.client.WebClient;
import reactor.core.publisher.Mono;

class ChannelProgressTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void configDefaultsAndBounds() {
        ChannelConfigEntry dt = new ChannelConfigEntry();
        dt.setType("dingtalk");
        dt.setProperties(Map.of("appKey", "ak-1", "appSecret", "as-1"));

        ChannelProgressConfig cfg = ChannelProgressConfig.from(dt);
        assertEquals(ChannelProgressConfig.Mode.RECEIPT, cfg.mode());
        assertTrue(cfg.showThinkingSummary());
        assertEquals(600, cfg.thinkingSummaryMaxChars());
        assertEquals("content", cfg.aiCardContentKey());
        assertEquals("ak-1", cfg.robotCode());

        ChannelConfigEntry feishu = new ChannelConfigEntry();
        feishu.setType("feishu");
        assertEquals(ChannelProgressConfig.Mode.OFF, ChannelProgressConfig.from(feishu).mode());

        ChannelProgressConfig clampedLow =
                ChannelProgressConfig.fromProperties(
                        Map.of(
                                "progressFeedback",
                                "card",
                                "showThinkingSummary",
                                false,
                                "thinkingSummaryMaxChars",
                                10));
        assertEquals(ChannelProgressConfig.Mode.CARD, clampedLow.mode());
        assertFalse(clampedLow.showThinkingSummary());
        assertEquals(100, clampedLow.thinkingSummaryMaxChars());

        ChannelProgressConfig clampedHigh =
                ChannelProgressConfig.fromProperties(Map.of("thinkingSummaryMaxChars", 99999));
        assertEquals(2000, clampedHigh.thinkingSummaryMaxChars());
    }

    @Test
    void formatterTruncatesAtExactMaxCharsAndNeverLeaksToolInputs() {
        String longThinking = "思".repeat(750);
        String truncated = ChannelProgressFormatter.truncateSummary(longThinking, 600);
        assertEquals(601, truncated.length());
        assertTrue(truncated.endsWith("…"));

        // Security hard test: tool_use payload contains secrets in input/arguments
        Map<String, Object> toolPayload = new LinkedHashMap<>();
        toolPayload.put("toolCallId", "call_1");
        toolPayload.put("toolName", "search_kb");
        toolPayload.put(
                "input",
                Map.of(
                        "apiKey", "secret-api-key-999",
                        "token", "tok-secret-888",
                        "Authorization", "Bearer secret-xyz-777",
                        "password", "super-secret-pass"));
        toolPayload.put("arguments", "{\"token\":\"secret-arg-666\"}");

        String extractedName = ChannelProgressFormatter.extractToolName(toolPayload);
        assertEquals("search_kb", extractedName);

        List<ChannelProgressFormatter.ToolStep> steps =
                List.of(
                        new ChannelProgressFormatter.ToolStep(
                                "call_1",
                                extractedName,
                                ChannelProgressFormatter.ToolStatus.COMPLETED));

        String formatted =
                ChannelProgressFormatter.formatFinalReply(
                        "最终回答内容",
                        "先检索资料，注意 Authorization: Bearer secret-in-thinking-123 和"
                                + " sk-1234567890abcdef",
                        steps,
                        true,
                        600);

        assertTrue(formatted.contains("> **思考过程**"));
        assertTrue(formatted.contains("> **工具调用**"));
        assertTrue(formatted.contains("search_kb"));
        assertTrue(formatted.contains("已完成"));
        assertTrue(formatted.contains("最终回答内容"));
        // Zero secret leaks
        assertFalse(formatted.contains("secret-api-key-999"));
        assertFalse(formatted.contains("tok-secret-888"));
        assertFalse(formatted.contains("secret-xyz-777"));
        assertFalse(formatted.contains("super-secret-pass"));
        assertFalse(formatted.contains("secret-arg-666"));
        assertFalse(formatted.contains("secret-in-thinking-123"));
        assertFalse(formatted.contains("sk-1234567890abcdef"));
    }

    @Test
    void notifierReceiptModeSendsReceiptBeforeFinalReply() {
        RecordingChannel ch = new RecordingChannel("dingtalk-1");
        ChannelManager manager = new ChannelManager();
        manager.register(ch);

        ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
        ChannelConfigEntry entry = new ChannelConfigEntry();
        entry.setType("dingtalk");
        entry.setProperties(
                Map.of(
                        "progressFeedback",
                        "receipt",
                        "showThinkingSummary",
                        true,
                        "thinkingSummaryMaxChars",
                        600));
        catalog.replaceAll(Map.of("dingtalk-1", entry));

        ChannelProgressNotifier notifier =
                new ChannelProgressNotifier(manager, catalog, new DingTalkAiCardClient(MAPPER));
        ChannelProgressNotifier.ProgressSession session =
                notifier.startTurn(sampleInbound("dingtalk-1", "user-42", "你好"));

        session.onTurnAccepted();
        assertEquals(1, ch.deliveredTexts.size());
        assertEquals(ChannelProgressFormatter.RECEIPT_TEXT, ch.deliveredTexts.get(0));

        session.onEvent(SessionEventTypes.AGENT_THINKING, Map.of("text", "正在分析用户问题"));
        session.onEvent(
                SessionEventTypes.AGENT_TOOL_USE,
                Map.of(
                        "toolCallId",
                        "tc1",
                        "toolName",
                        "lookup_weather",
                        "input",
                        Map.of("Authorization", "Bearer secret-demo-123")));
        session.onEvent(
                SessionEventTypes.AGENT_TOOL_RESULT,
                Map.of("toolCallId", "tc1", "toolName", "lookup_weather", "state", "SUCCESS"));

        String finalOut = session.onFinalReply("深圳今天晴，24°C。");
        assertTrue(finalOut.contains("正在分析用户问题"));
        assertTrue(finalOut.contains("lookup_weather"));
        assertTrue(finalOut.contains("已完成"));
        assertTrue(finalOut.contains("深圳今天晴，24°C。"));
        assertFalse(finalOut.contains("secret-demo-123"));
    }

    @Test
    void notifierCardModeStreamsAndSuppressesDuplicateBatchSend() throws Exception {
        List<String> paths = new CopyOnWriteArrayList<>();
        List<String> bodies = new CopyOnWriteArrayList<>();

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/v1.0/oauth2/accessToken",
                ex -> {
                    paths.add(ex.getRequestURI().getPath());
                    respond(ex, 200, "{\"accessToken\":\"mock-tok\"}");
                });
        server.createContext(
                "/v1.0/card/ai/instances/createAndDeliver",
                ex -> {
                    paths.add(ex.getRequestURI().getPath());
                    bodies.add(
                            new String(ex.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                    respond(ex, 200, "{\"result\":true}");
                });
        server.createContext(
                "/v1.0/card/streaming",
                ex -> {
                    paths.add(ex.getRequestURI().getPath());
                    bodies.add(
                            new String(ex.getRequestBody().readAllBytes(), StandardCharsets.UTF_8));
                    respond(ex, 200, "{\"result\":true}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            RecordingChannel ch = new RecordingChannel("dingtalk-card");
            ChannelManager manager = new ChannelManager();
            manager.register(ch);

            ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
            ChannelConfigEntry entry = new ChannelConfigEntry();
            entry.setType("dingtalk");
            entry.setProperties(
                    Map.of(
                            "progressFeedback", "card",
                            "showThinkingSummary", true,
                            "thinkingSummaryMaxChars", 600,
                            "aiCardTemplateId", "tpl-123.schema",
                            "aiCardContentKey", "content",
                            "apiBase", apiBase,
                            "appKey", "ak",
                            "appSecret", "as",
                            "robotCode", "rc"));
            catalog.replaceAll(Map.of("dingtalk-card", entry));

            ChannelProgressNotifier notifier =
                    new ChannelProgressNotifier(manager, catalog, new DingTalkAiCardClient(MAPPER));
            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(sampleInbound("dingtalk-card", "user-7", "帮我查一下"));

            session.onTurnAccepted();
            assertTrue(session.isCardActive());
            assertEquals(0, ch.deliveredTexts.size());

            Thread.sleep(400);
            session.onEvent(SessionEventTypes.AGENT_THINKING, Map.of("text", "正在检索知识库"));

            String finalOut = session.onFinalReply("这是最终答案。");
            assertEquals(
                    "", finalOut, "Card mode finalize must return empty to avoid duplicate reply");
            assertEquals(0, ch.deliveredTexts.size());
            assertTrue(paths.contains("/v1.0/oauth2/accessToken"));
            assertTrue(paths.contains("/v1.0/card/ai/instances/createAndDeliver"));
            long streamCount = paths.stream().filter(p -> p.equals("/v1.0/card/streaming")).count();
            assertTrue(streamCount >= 2, "Expected intermediate and final streaming calls");
            assertTrue(
                    bodies.get(bodies.size() - 1).contains("\"isFinalize\":true"),
                    "Last streaming call must set isFinalize=true");
        } finally {
            server.stop(0);
        }
    }

    @Test
    void notifierCardMode403DegradesSeamlesslyToReceiptAndSingleFinalReply() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/v1.0/oauth2/accessToken",
                ex -> respond(ex, 200, "{\"accessToken\":\"mock-tok\"}"));
        server.createContext(
                "/v1.0/card/ai/instances/createAndDeliver",
                ex -> respond(ex, 403, "{\"code\":\"Forbidden.AccessDenied\"}"));
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            RecordingChannel ch = new RecordingChannel("dingtalk-403");
            ChannelManager manager = new ChannelManager();
            manager.register(ch);

            ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
            ChannelConfigEntry entry = new ChannelConfigEntry();
            entry.setType("dingtalk");
            entry.setProperties(
                    Map.of(
                            "progressFeedback", "card",
                            "showThinkingSummary", true,
                            "aiCardTemplateId", "tpl-403.schema",
                            "apiBase", apiBase,
                            "appKey", "ak",
                            "appSecret", "as",
                            "robotCode", "rc"));
            catalog.replaceAll(Map.of("dingtalk-403", entry));

            ChannelProgressNotifier notifier =
                    new ChannelProgressNotifier(manager, catalog, new DingTalkAiCardClient(MAPPER));
            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(sampleInbound("dingtalk-403", "user-9", "测试降级"));

            session.onTurnAccepted();
            assertFalse(session.isCardActive());
            assertTrue(session.isDegradedToReceipt());
            assertEquals(1, ch.deliveredTexts.size());
            assertEquals(ChannelProgressFormatter.RECEIPT_TEXT, ch.deliveredTexts.get(0));

            session.onEvent(SessionEventTypes.AGENT_THINKING, Map.of("text", "降级后思考摘要"));
            String finalOut = session.onFinalReply("降级后的唯一最终回答");
            assertTrue(finalOut.contains("降级后思考摘要"));
            assertTrue(finalOut.contains("降级后的唯一最终回答"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void bridgeEndToEndForwardsThinkingAndToolsAndDeliversReceiptFirst() throws Exception {
        AtomicInteger pollCount = new AtomicInteger(0);
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/api/internal/channels/inbound",
                ex ->
                        respond(
                                ex,
                                200,
                                "{\"accepted\":true,\"chat\":true,\"ownerId\":\"u1\",\"agentId\":\"a1\",\"externalKey\":\"ext1\"}"));
        server.createContext(
                "/api/internal/sessions/find-or-create",
                ex -> respond(ex, 200, "{\"id\":\"sess-1\",\"createdAt\":0,\"updatedAt\":0}"));
        server.createContext(
                "/api/sessions/sess-1/events",
                ex -> {
                    if ("POST".equalsIgnoreCase(ex.getRequestMethod())) {
                        respond(
                                ex,
                                200,
                                "[{\"seq\":1,\"createdAt\":0,\"type\":\"user.message\",\"payload\":{\"text\":\"hi\"}}]");
                        return;
                    }
                    int n = pollCount.incrementAndGet();
                    if (n == 1) {
                        respond(
                                ex,
                                200,
                                "[{\"seq\":2,\"createdAt\":0,\"type\":\"agent.thinking\",\"payload\":{\"text\":\"先想一想\"}},"
                                    + "{\"seq\":3,\"createdAt\":0,\"type\":\"agent.tool_use\",\"payload\":{\"toolCallId\":\"c1\",\"toolName\":\"kb_query\",\"input\":{\"token\":\"secret-leak-check\"}}},"
                                    + "{\"seq\":4,\"createdAt\":0,\"type\":\"agent.tool_result\",\"payload\":{\"toolCallId\":\"c1\",\"toolName\":\"kb_query\",\"state\":\"SUCCESS\"}}"
                                    + "]");
                    } else {
                        respond(
                                ex,
                                200,
                                "[{\"seq\":5,\"createdAt\":0,\"type\":\"agent.message\",\"payload\":{\"text\":\"你好，这是答案\"}},"
                                    + "{\"seq\":6,\"createdAt\":0,\"type\":\"session.status_idle\",\"payload\":{}}"
                                    + "]");
                    }
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            WebClient client = WebClient.builder().baseUrl(base).build();

            RecordingChannel ch = new RecordingChannel("dingtalk-e2e");
            ChannelManager manager = new ChannelManager();
            manager.register(ch);

            ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
            ChannelConfigEntry entry = new ChannelConfigEntry();
            entry.setType("dingtalk");
            entry.setProperties(Map.of("progressFeedback", "receipt", "showThinkingSummary", true));
            catalog.replaceAll(Map.of("dingtalk-e2e", entry));

            ManagedSessionChannelBridge sessionBridge =
                    new ManagedSessionChannelBridge(client, client, 5000, 50);
            ChannelProgressNotifier notifier =
                    new ChannelProgressNotifier(manager, catalog, new DingTalkAiCardClient(MAPPER));
            ChannelWorkBridge workBridge =
                    new ChannelWorkBridge(client, sessionBridge, manager, notifier);

            Msg reply = workBridge.receive(sampleInbound("dingtalk-e2e", "u-1", "hi")).block();
            assertNotNull(reply);
            assertEquals(1, ch.deliveredTexts.size());
            assertEquals(ChannelProgressFormatter.RECEIPT_TEXT, ch.deliveredTexts.get(0));
            String text = reply.getTextContent();
            assertTrue(text.contains("先想一想"));
            assertTrue(text.contains("kb_query"));
            assertTrue(text.contains("你好，这是答案"));
            assertFalse(text.contains("secret-leak-check"));
        } finally {
            server.stop(0);
        }
    }

    private static InboundMessage sampleInbound(String channelId, String peerId, String text) {
        Msg msg = Msg.builder().role(MsgRole.USER).textContent(text).build();
        return InboundMessage.dm(channelId, peerId, List.of(msg));
    }

    private static void respond(com.sun.net.httpserver.HttpExchange ex, int status, String json)
            throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        ex.getResponseHeaders().add("Content-Type", "application/json");
        ex.sendResponseHeaders(status, bytes.length);
        try (OutputStream os = ex.getResponseBody()) {
            os.write(bytes);
        }
    }

    private static final class RecordingChannel implements Channel {
        private final String id;
        final List<String> deliveredTexts = new ArrayList<>();

        RecordingChannel(String id) {
            this.id = id;
        }

        @Override
        public String channelId() {
            return id;
        }

        @Override
        public ChannelConfig config() {
            return ChannelConfig.builder(id).build();
        }

        @Override
        public Mono<Msg> dispatch(InboundMessage message) {
            return Mono.empty();
        }

        @Override
        public void deliver(OutboundAddress address, List<Msg> messages) {
            if (messages != null) {
                for (Msg m : messages) {
                    if (m != null && m.getTextContent() != null) {
                        deliveredTexts.add(m.getTextContent());
                    }
                }
            }
        }
    }
}
