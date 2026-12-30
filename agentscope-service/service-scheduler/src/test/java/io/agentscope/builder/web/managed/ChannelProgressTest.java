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

import com.fasterxml.jackson.databind.JsonNode;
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
import java.time.Clock;
import java.time.Instant;
import java.time.ZoneId;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicLong;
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
        assertEquals(ChannelProgressConfig.Mode.CARD, cfg.mode());
        assertTrue(cfg.showThinkingSummary());
        assertEquals(600, cfg.thinkingSummaryMaxChars());
        assertEquals("content", cfg.aiCardContentKey());
        assertEquals(3000, cfg.aiCardMaxChars());
        assertEquals("ak-1", cfg.robotCode());

        ChannelConfigEntry feishu = new ChannelConfigEntry();
        feishu.setType("feishu");
        assertEquals(ChannelProgressConfig.Mode.OFF, ChannelProgressConfig.from(feishu).mode());

        ChannelProgressConfig legacyReceipt =
                ChannelProgressConfig.fromProperties(
                        Map.of(
                                "progressFeedback",
                                "receipt",
                                "showThinkingSummary",
                                false,
                                "thinkingSummaryMaxChars",
                                10,
                                "aiCardMaxChars",
                                100));
        assertEquals(ChannelProgressConfig.Mode.RECEIPT, legacyReceipt.mode());
        assertFalse(legacyReceipt.showThinkingSummary());
        assertEquals(100, legacyReceipt.thinkingSummaryMaxChars());
        assertEquals(500, legacyReceipt.aiCardMaxChars());

        ChannelProgressConfig clampedHigh =
                ChannelProgressConfig.fromProperties(
                        Map.of("thinkingSummaryMaxChars", 99999, "aiCardMaxChars", 99999));
        assertEquals(2000, clampedHigh.thinkingSummaryMaxChars());
        assertEquals(12000, clampedHigh.aiCardMaxChars());
    }

    @Test
    void formatterFiltersEnglishThinkingRedactsSecretsAndProtectsToolInputs() {
        // Pure English thinking must NEVER leak into card markdown or final reply
        String streamingEnglish =
                ChannelProgressFormatter.formatCardMarkdown(
                        "Let me analyze the user's request step by step in English.",
                        List.of(),
                        false,
                        "",
                        false,
                        true,
                        600,
                        3000);
        assertFalse(streamingEnglish.contains("analyze"));
        assertTrue(streamingEnglish.contains("思考中…"));
        assertTrue(streamingEnglish.contains("common_footnote_text_style__font_size"));
        assertFalse(streamingEnglish.contains("<details>"));

        String finalEnglish =
                ChannelProgressFormatter.formatCardMarkdown(
                        "Internal English chain of thought that should stay hidden.",
                        List.of(),
                        false,
                        "这是最终中文回答。",
                        true,
                        true,
                        600,
                        3000);
        assertFalse(finalEnglish.contains("Internal English"));
        assertEquals("这是最终中文回答。", finalEnglish);

        // Security hard test: tool_use payload contains secrets in input/arguments
        Map<String, Object> toolPayload = new LinkedHashMap<>();
        toolPayload.put("toolCallId", "call_1");
        toolPayload.put("toolName", "search_kb");
        toolPayload.put(
                "input",
                Map.of(
                        "apiKey", "secret-api-key-999",
                        "token", "tok-secret-888",
                        "Authorization", "Bearer secret-xyz-777"));
        toolPayload.put("arguments", "{\"token\":\"secret-arg-666\"}");

        String extractedName = ChannelProgressFormatter.extractToolName(toolPayload);
        assertEquals("search_kb", extractedName);

        List<ChannelProgressFormatter.ToolStep> steps =
                List.of(
                        new ChannelProgressFormatter.ToolStep(
                                "call_1",
                                extractedName,
                                ChannelProgressFormatter.ToolStatus.COMPLETED));

        String chineseFormatted =
                ChannelProgressFormatter.formatCardMarkdown(
                        "先检索资料，注意 Authorization: Bearer secret-in-thinking-123 和 sk-abc1234567890",
                        steps,
                        false,
                        "最终回答内容",
                        true,
                        true,
                        600,
                        3000);
        assertTrue(chineseFormatted.contains("先检索资料"));
        assertTrue(chineseFormatted.contains("search_kb"));
        assertTrue(chineseFormatted.contains("最终回答内容"));
        assertFalse(chineseFormatted.contains("secret-in-thinking-123"));
        assertFalse(chineseFormatted.contains("sk-abc1234567890"));
        assertFalse(chineseFormatted.contains("secret-api-key-999"));
        assertFalse(chineseFormatted.contains("tok-secret-888"));
        assertFalse(chineseFormatted.contains("<details>"));
    }

    @Test
    void formatterEnforces3000CharLimitAndClosesCodeFences() {
        StringBuilder longCode = new StringBuilder("以下是代码示例：\n```java\n");
        for (int i = 0; i < 180; i++) {
            longCode.append("System.out.println(\"line-").append(i).append("-0123456789\");\n");
        }
        longCode.append("```\n结束。");

        String bounded =
                ChannelProgressFormatter.formatCardMarkdown(
                        "中文思考过程", List.of(), false, longCode.toString(), true, true, 600, 3000);
        assertFalse(bounded.isBlank());
        assertTrue(bounded.length() <= 3000, "Expected <= 3000 chars, got " + bounded.length());
        assertTrue(bounded.contains("已按钉钉单卡上限截断"));
        // Verify triple backticks are balanced (even count)
        int fences = countOccurrences(bounded, "```");
        assertEquals(0, fences % 2, "Expected balanced code fences, got " + fences);
    }

    @Test
    void hardTruncationFallbackClosesCodeFencesWithin3000Chars() {
        String fence = "```";
        // Case 1: cut lands inside an open code block -> fence must be closed.
        String open = "前言\n" + fence + "java\n" + "int value = 1;\n".repeat(400);
        // Case 2: cut splits a fence marker in half (boundary falls on the marker).
        String split = "a".repeat(2997) + "\n" + fence + "\ncode\n" + fence + "\n";
        // Case 3: plain text without fences stays plain.
        String plain = "普通正文".repeat(1200);
        for (String input : List.of(open, split, plain)) {
            String out = ChannelProgressFormatter.hardTruncateAndCloseFences(input, 3000);
            assertFalse(out.isBlank());
            assertTrue(out.length() <= 3000, "Expected <= 3000 chars, got " + out.length());
            assertEquals(
                    0,
                    countOccurrences(out, fence) % 2,
                    "Expected balanced code fences after hard truncation, got: "
                            + out.substring(Math.max(0, out.length() - 20)));
        }
        String openOut = ChannelProgressFormatter.hardTruncateAndCloseFences(open, 3000);
        assertTrue(openOut.contains(fence), "open block case should keep and close its fence");
        // Smaller configured limits (limit floor is 200) must also stay balanced and bounded.
        for (int limit : new int[] {200, 500, 2999}) {
            for (int offset = 0; offset < 6; offset++) {
                String shifted = "b".repeat(offset) + "\n" + fence + "\n" + "x".repeat(6000);
                String out = ChannelProgressFormatter.hardTruncateAndCloseFences(shifted, limit);
                assertTrue(out.length() <= limit, "limit " + limit + " got " + out.length());
                assertEquals(0, countOccurrences(out, fence) % 2, "limit " + limit);
            }
        }
    }

    @Test
    void aiCardClientCachesTokenUsesOfficialPathsAndToleratesFlowStatusPatchFailure()
            throws Exception {
        AtomicInteger tokenCalls = new AtomicInteger();
        List<RecordedRequest> requests = new CopyOnWriteArrayList<>();
        AtomicBoolean failInstancesPatch = new AtomicBoolean(true);

        HttpServer dingServer = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        dingServer.createContext(
                "/",
                exchange -> {
                    String method = exchange.getRequestMethod();
                    String path = exchange.getRequestURI().getPath();
                    String bodyStr =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    requests.add(new RecordedRequest(method, path, bodyStr));
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        int n = tokenCalls.incrementAndGet();
                        writeJson(
                                exchange,
                                200,
                                "{\"accessToken\":\"tok-" + n + "\",\"expireIn\":7200}");
                        return;
                    }
                    if ("/v1.0/card/instances".equals(path) && failInstancesPatch.get()) {
                        writeJson(exchange, 500, "{\"code\":\"InternalError\"}");
                        return;
                    }
                    writeJson(exchange, 200, "{\"success\":true}");
                });
        dingServer.start();
        try {
            String apiBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            MutableClock clock = new MutableClock(1_700_000_000_000L);
            DingTalkAiCardClient client =
                    new DingTalkAiCardClient(WebClient.builder(), MAPPER, clock);
            ChannelProgressConfig cfg =
                    ChannelProgressConfig.fromProperties(
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-official.schema",
                                    "apiBase",
                                    apiBase,
                                    "appKey",
                                    "ak-cache",
                                    "appSecret",
                                    "as-cache",
                                    "robotCode",
                                    "robot-1"));

            // Direct chat
            OutboundAddress dmAddr =
                    new OutboundAddress("dt-1", "ak-cache", "dt-1:DIRECT:staff-42", null);
            DingTalkAiCardClient.CardHandle h1 =
                    client.createAndDeliver(
                            cfg, dmAddr, ChannelProgressFormatter.INITIAL_CARD_TEXT);
            client.streamUpdate(cfg, h1, "第一段", false, false);
            // Finalize should NOT throw even though PUT /v1.0/card/instances returns 500
            client.streamUpdate(cfg, h1, "完整回答", true, false);

            // Group chat within TTL should reuse cached token
            OutboundAddress grpAddr =
                    new OutboundAddress("dt-1", "ak-cache", "dt-1:GROUP:cid-group-99", null);
            failInstancesPatch.set(false);
            DingTalkAiCardClient.CardHandle h2 =
                    client.createAndDeliver(
                            cfg, grpAddr, ChannelProgressFormatter.INITIAL_CARD_TEXT);
            assertEquals(1, tokenCalls.get(), "Expected cached accessToken reuse within TTL");

            // Advance clock within 120s of 7200s expiry -> should refresh token
            clock.advanceMs((7200L - 100L) * 1000L);
            client.streamUpdate(cfg, h2, "群聊回答", true, false);
            assertEquals(2, tokenCalls.get(), "Expected proactive token refresh within 120s lead");

            // Verify official path (never /v1.0/card/ai/...)
            List<RecordedRequest> creates =
                    requests.stream()
                            .filter(r -> "/v1.0/card/instances/createAndDeliver".equals(r.path()))
                            .toList();
            assertEquals(2, creates.size());
            assertTrue(
                    requests.stream().noneMatch(r -> r.path().contains("/card/ai/")),
                    "Must never call A2UI /v1.0/card/ai/ path");

            JsonNode dmCreate = MAPPER.readTree(creates.get(0).body());
            assertEquals("dtv1.card//IM_ROBOT.staff-42", dmCreate.path("openSpaceId").asText());
            assertEquals(
                    "IM_ROBOT",
                    dmCreate.path("imRobotOpenDeliverModel").path("spaceType").asText());
            assertEquals(
                    "1",
                    dmCreate.path("cardData").path("cardParamMap").path("flowStatus").asText());

            JsonNode grpCreate = MAPPER.readTree(creates.get(1).body());
            assertEquals(
                    "dtv1.card//IM_GROUP.cid-group-99", grpCreate.path("openSpaceId").asText());
            assertEquals(
                    "robot-1",
                    grpCreate.path("imGroupOpenDeliverModel").path("robotCode").asText());
        } finally {
            dingServer.stop(0);
        }
    }

    @Test
    void e2eScenario1_cardTrueStreamingSingleBubble() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        HttpServer backendServer =
                startMockBackendServer(
                        exchange -> {
                            String path = exchange.getRequestURI().getPath();
                            if ("/api/internal/sessions/find-or-create".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "{\"id\":\"sess-1\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                                return;
                            }
                            if ("POST".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-1/events".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":1,\"type\":\"user.message\",\"createdAt\":0}]");
                                return;
                            }
                            if ("/api/sessions/sess-1/events/stream".equals(path)) {
                                String query = exchange.getRequestURI().getQuery();
                                assertTrue(
                                        query != null
                                                && query.contains("event_deltas=agent.message"));
                                assertTrue(query.contains("event_deltas=agent.thinking"));
                                assertTrue(query.contains("event_deltas=agent.tool_use"));

                                exchange.getResponseHeaders()
                                        .add("Content-Type", "text/event-stream;charset=UTF-8");
                                exchange.sendResponseHeaders(200, 0);
                                try (OutputStream os = exchange.getResponseBody()) {
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of("type", "agent.thinking", "delta", "先查一下北京天气"));
                                    sleepMs(90);
                                    writeSse(
                                            os,
                                            "event_start",
                                            -1,
                                            Map.of("type", "agent.tool_use", "event_id", "ev-t1"));
                                    sleepMs(90);
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of(
                                                    "type",
                                                    "agent.tool_use",
                                                    "delta",
                                                    "{\"apiKey\":\"LEAK_FORBIDDEN_KEY\"}"));
                                    writeSse(
                                            os,
                                            "agent.tool_use",
                                            2,
                                            Map.of(
                                                    "toolCallId",
                                                    "tc-1",
                                                    "toolName",
                                                    "weather_query",
                                                    "input",
                                                    Map.of("token", "LEAK_FORBIDDEN_TOKEN")));
                                    sleepMs(90);
                                    writeSse(
                                            os,
                                            "agent.tool_result",
                                            3,
                                            Map.of(
                                                    "toolCallId",
                                                    "tc-1",
                                                    "toolName",
                                                    "weather_query",
                                                    "state",
                                                    "COMPLETED"));
                                    sleepMs(90);
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of("type", "agent.message", "delta", "北京今天晴，"));
                                    sleepMs(90);
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of("type", "agent.message", "delta", "气温 22℃。"));
                                    sleepMs(60);
                                    writeSse(
                                            os,
                                            "agent.message",
                                            4,
                                            Map.of("text", "北京今天晴，气温 22℃。"));
                                    writeSse(os, "session.status_idle", 5, Map.of());
                                }
                                return;
                            }
                            writeJson(exchange, 404, "{}");
                        });

        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            String backendBase = "http://127.0.0.1:" + backendServer.getAddress().getPort();

            RecordingChannel channel = new RecordingChannel("dt-card");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-1.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            60L);

            ManagedSessionChannelBridge bridge =
                    new ManagedSessionChannelBridge(
                            WebClient.builder().baseUrl(backendBase).build(),
                            WebClient.builder().baseUrl(backendBase).build(),
                            new DataPlaneSessionEventStreamClient(
                                    WebClient.builder().baseUrl(backendBase).build(), MAPPER),
                            10_000L,
                            100L);

            InboundMessage inbound = buildDirectInbound("dt-card", "staff-boss", "北京天气");
            ChannelProgressNotifier.ProgressSession session = notifier.startTurn(inbound);
            session.onTurnAccepted();
            String rawReply =
                    bridge.dispatchAndAwaitReply(
                                    "owner-1",
                                    "agent-1",
                                    "dt:dm:staff-boss",
                                    "北京天气",
                                    null,
                                    session::onEvent)
                            .block();
            String fallbackText = session.onFinalReply(rawReply);

            // Total bubbles = 1 (the single AI card; zero ordinary text bubbles)
            assertEquals("", fallbackText);
            assertEquals(0, channel.delivered.size(), "Must deliver 0 ordinary text bubbles");

            List<RecordedRequest> creates =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/instances/createAndDeliver".equals(r.path()))
                            .toList();
            List<RecordedRequest> streams =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/streaming".equals(r.path()))
                            .toList();
            List<RecordedRequest> patches =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/instances".equals(r.path()))
                            .toList();

            assertEquals(1, creates.size());
            assertTrue(
                    streams.size() >= 3,
                    "Expected multiple throttled streaming updates, got " + streams.size());
            assertEquals(1, patches.size());

            // Verify initial flowStatus="1" and openSpaceId uses senderStaffId
            JsonNode createJson = MAPPER.readTree(creates.get(0).body());
            assertEquals("dtv1.card//IM_ROBOT.staff-boss", createJson.path("openSpaceId").asText());
            assertEquals(
                    "1",
                    createJson.path("cardData").path("cardParamMap").path("flowStatus").asText());

            // Verify streaming updates are all isFull=true, non-empty, no leaked tool inputs
            boolean sawIncrementalAnswer = false;
            for (int i = 0; i < streams.size(); i++) {
                JsonNode s = MAPPER.readTree(streams.get(i).body());
                assertTrue(s.path("isFull").asBoolean());
                String content = s.path("content").asText();
                assertFalse(content.isBlank());
                assertFalse(content.contains("LEAK_FORBIDDEN"));
                if (i < streams.size() - 1) {
                    assertFalse(s.path("isFinalize").asBoolean());
                    if (content.contains("北京今天晴，")) {
                        sawIncrementalAnswer = true;
                    }
                } else {
                    assertTrue(s.path("isFinalize").asBoolean());
                    assertFalse(s.path("isError").asBoolean());
                    assertTrue(content.contains("北京今天晴，气温 22℃。"));
                    assertTrue(content.contains("weather_query"));
                }
            }
            assertTrue(sawIncrementalAnswer, "Expected incremental answer chunk before finalize");

            // Verify terminal flowStatus="3" patch
            JsonNode patchJson = MAPPER.readTree(patches.get(0).body());
            assertEquals(
                    "3",
                    patchJson.path("cardData").path("cardParamMap").path("flowStatus").asText());
        } finally {
            dingServer.stop(0);
            backendServer.stop(0);
        }
    }

    @Test
    void e2eScenario2_englishThinkingFilteredInSseStream() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        HttpServer backendServer =
                startMockBackendServer(
                        exchange -> {
                            String path = exchange.getRequestURI().getPath();
                            if ("/api/internal/sessions/find-or-create".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "{\"id\":\"sess-2\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                                return;
                            }
                            if ("POST".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-2/events".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":1,\"type\":\"user.message\",\"createdAt\":0}]");
                                return;
                            }
                            if ("/api/sessions/sess-2/events/stream".equals(path)) {
                                exchange.getResponseHeaders()
                                        .add("Content-Type", "text/event-stream;charset=UTF-8");
                                exchange.sendResponseHeaders(200, 0);
                                try (OutputStream os = exchange.getResponseBody()) {
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of(
                                                    "type",
                                                    "agent.thinking",
                                                    "delta",
                                                    "Step 1: I should call search_docs with secret"
                                                            + " token."));
                                    sleepMs(80);
                                    writeSse(
                                            os,
                                            "agent.tool_use",
                                            2,
                                            Map.of(
                                                    "toolCallId",
                                                    "tc-en",
                                                    "toolName",
                                                    "search_docs",
                                                    "input",
                                                    Map.of("secret", "TOP_SECRET_ARG")));
                                    sleepMs(80);
                                    writeSse(
                                            os,
                                            "agent.tool_result",
                                            3,
                                            Map.of(
                                                    "toolCallId",
                                                    "tc-en",
                                                    "toolName",
                                                    "search_docs",
                                                    "state",
                                                    "COMPLETED"));
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of(
                                                    "type",
                                                    "agent.message",
                                                    "delta",
                                                    "已为您查到最新季度数据。"));
                                    writeSse(
                                            os, "agent.message", 4, Map.of("text", "已为您查到最新季度数据。"));
                                    writeSse(os, "session.status_idle", 5, Map.of());
                                }
                                return;
                            }
                            writeJson(exchange, 404, "{}");
                        });

        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            String backendBase = "http://127.0.0.1:" + backendServer.getAddress().getPort();
            RecordingChannel channel = new RecordingChannel("dt-en");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-en.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ManagedSessionChannelBridge bridge =
                    new ManagedSessionChannelBridge(
                            WebClient.builder().baseUrl(backendBase).build(),
                            WebClient.builder().baseUrl(backendBase).build(),
                            new DataPlaneSessionEventStreamClient(
                                    WebClient.builder().baseUrl(backendBase).build(), MAPPER),
                            10_000L,
                            100L);

            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(buildDirectInbound("dt-en", "staff-2", "查季度数据"));
            session.onTurnAccepted();
            String reply =
                    bridge.dispatchAndAwaitReply(
                                    "owner-1",
                                    "agent-1",
                                    "dt:dm:staff-2",
                                    "查季度数据",
                                    null,
                                    session::onEvent)
                            .block();
            assertEquals("", session.onFinalReply(reply));

            List<RecordedRequest> streams =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/streaming".equals(r.path()))
                            .toList();
            assertFalse(streams.isEmpty());
            for (RecordedRequest req : streams) {
                String content = MAPPER.readTree(req.body()).path("content").asText();
                assertFalse(
                        content.contains("Step 1:"), "English thinking must not leak: " + content);
                assertFalse(content.contains("TOP_SECRET_ARG"), "Tool args must not leak");
            }
            String finalContent =
                    MAPPER.readTree(streams.get(streams.size() - 1).body())
                            .path("content")
                            .asText();
            assertTrue(finalContent.contains("已为您查到最新季度数据。"));
            assertTrue(finalContent.contains("search_docs"));
        } finally {
            dingServer.stop(0);
            backendServer.stop(0);
        }
    }

    @Test
    void e2eScenario3_errorFinalizeWithNonEmptyContentAndFlowStatus5() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        HttpServer backendServer =
                startMockBackendServer(
                        exchange -> {
                            String path = exchange.getRequestURI().getPath();
                            if ("/api/internal/sessions/find-or-create".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "{\"id\":\"sess-err\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                                return;
                            }
                            if ("POST".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-err/events".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":1,\"type\":\"user.message\",\"createdAt\":0}]");
                                return;
                            }
                            if ("/api/sessions/sess-err/events/stream".equals(path)) {
                                exchange.getResponseHeaders()
                                        .add("Content-Type", "text/event-stream;charset=UTF-8");
                                exchange.sendResponseHeaders(200, 0);
                                try (OutputStream os = exchange.getResponseBody()) {
                                    writeSse(
                                            os,
                                            "session.error",
                                            2,
                                            Map.of("message", "upstream model timeout"));
                                }
                                return;
                            }
                            writeJson(exchange, 404, "{}");
                        });

        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            String backendBase = "http://127.0.0.1:" + backendServer.getAddress().getPort();
            RecordingChannel channel = new RecordingChannel("dt-err");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-err.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ManagedSessionChannelBridge bridge =
                    new ManagedSessionChannelBridge(
                            WebClient.builder().baseUrl(backendBase).build(),
                            WebClient.builder().baseUrl(backendBase).build(),
                            new DataPlaneSessionEventStreamClient(
                                    WebClient.builder().baseUrl(backendBase).build(), MAPPER),
                            10_000L,
                            100L);

            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(buildDirectInbound("dt-err", "staff-3", "触发异常"));
            session.onTurnAccepted();
            String reply =
                    bridge.dispatchAndAwaitReply(
                                    "owner-1",
                                    "agent-1",
                                    "dt:dm:staff-3",
                                    "触发异常",
                                    null,
                                    session::onEvent)
                            .block();
            assertEquals("", session.onFinalReply(reply));
            assertEquals(0, channel.delivered.size());

            List<RecordedRequest> streams =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/streaming".equals(r.path()))
                            .toList();
            assertEquals(1, streams.size());
            JsonNode errStream = MAPPER.readTree(streams.get(0).body());
            assertTrue(errStream.path("isError").asBoolean());
            assertTrue(errStream.path("isFinalize").asBoolean());
            assertFalse(errStream.path("content").asText().isBlank());

            List<RecordedRequest> patches =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/instances".equals(r.path()))
                            .toList();
            assertEquals(1, patches.size());
            assertEquals(
                    "5",
                    MAPPER.readTree(patches.get(0).body())
                            .path("cardData")
                            .path("cardParamMap")
                            .path("flowStatus")
                            .asText());
        } finally {
            dingServer.stop(0);
            backendServer.stop(0);
        }
    }

    @Test
    void e2eScenario4_card3000CharSafetyCap() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        StringBuilder huge = new StringBuilder("长文本代码回复：\n```java\n");
        for (int i = 0; i < 200; i++) {
            huge.append("String row").append(i).append(" = \"0123456789abcdef0123456789\";\n");
        }
        huge.append("```\n完毕。");
        String hugeAnswer = huge.toString();

        HttpServer backendServer =
                startMockBackendServer(
                        exchange -> {
                            String path = exchange.getRequestURI().getPath();
                            if ("/api/internal/sessions/find-or-create".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "{\"id\":\"sess-len\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                                return;
                            }
                            if ("POST".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-len/events".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":1,\"type\":\"user.message\",\"createdAt\":0}]");
                                return;
                            }
                            if ("/api/sessions/sess-len/events/stream".equals(path)) {
                                exchange.getResponseHeaders()
                                        .add("Content-Type", "text/event-stream;charset=UTF-8");
                                exchange.sendResponseHeaders(200, 0);
                                try (OutputStream os = exchange.getResponseBody()) {
                                    writeSse(
                                            os,
                                            "event_delta",
                                            -1,
                                            Map.of("type", "agent.message", "delta", hugeAnswer));
                                    sleepMs(70);
                                    writeSse(os, "agent.message", 2, Map.of("text", hugeAnswer));
                                    writeSse(os, "session.status_idle", 3, Map.of());
                                }
                                return;
                            }
                            writeJson(exchange, 404, "{}");
                        });

        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            String backendBase = "http://127.0.0.1:" + backendServer.getAddress().getPort();
            RecordingChannel channel = new RecordingChannel("dt-len");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-len.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ManagedSessionChannelBridge bridge =
                    new ManagedSessionChannelBridge(
                            WebClient.builder().baseUrl(backendBase).build(),
                            WebClient.builder().baseUrl(backendBase).build(),
                            new DataPlaneSessionEventStreamClient(
                                    WebClient.builder().baseUrl(backendBase).build(), MAPPER),
                            10_000L,
                            100L);

            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(buildDirectInbound("dt-len", "staff-len", "生成长代码"));
            session.onTurnAccepted();
            String reply =
                    bridge.dispatchAndAwaitReply(
                                    "owner-1",
                                    "agent-1",
                                    "dt:dm:staff-len",
                                    "生成长代码",
                                    null,
                                    session::onEvent)
                            .block();
            assertEquals("", session.onFinalReply(reply));
            assertEquals(0, channel.delivered.size());

            List<RecordedRequest> streams =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/streaming".equals(r.path()))
                            .toList();
            assertFalse(streams.isEmpty());
            for (RecordedRequest req : streams) {
                String c = MAPPER.readTree(req.body()).path("content").asText();
                assertFalse(c.isBlank());
                assertTrue(c.length() <= 3000, "Expected <= 3000 chars, got " + c.length());
                assertEquals(0, countOccurrences(c, "```") % 2, "Code fences must be balanced");
            }
        } finally {
            dingServer.stop(0);
            backendServer.stop(0);
        }
    }

    @Test
    void e2eScenario5_forbidden403AndMissingTemplateSilentDegradeSingleBubble() throws Exception {
        // Case A: 403 on createAndDeliver
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer forbiddenServer = startMockDingTalkServer(dingCalls, 403);
        try {
            String dingBase = "http://127.0.0.1:" + forbiddenServer.getAddress().getPort();
            RecordingChannel channel403 = new RecordingChannel("dt-403");
            ChannelProgressNotifier notifier403 =
                    buildNotifier(
                            channel403,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-403.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);

            ChannelProgressNotifier.ProgressSession s403 =
                    notifier403.startTurn(buildDirectInbound("dt-403", "staff-4", "你好"));
            s403.onTurnAccepted();
            assertFalse(s403.isCardActive());
            assertTrue(s403.isDegradedToSingleReply());
            assertEquals(0, channel403.delivered.size(), "Must NEVER send a receipt bubble on 403");
            String final403 = s403.onFinalReply("最终单条回答");
            assertEquals("最终单条回答", final403);
            assertEquals(0, channel403.delivered.size());

            // Case B: Missing aiCardTemplateId
            RecordingChannel channelNoTpl = new RecordingChannel("dt-notpl");
            ChannelProgressNotifier notifierNoTpl =
                    buildNotifier(
                            channelNoTpl,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ChannelProgressNotifier.ProgressSession sNoTpl =
                    notifierNoTpl.startTurn(buildDirectInbound("dt-notpl", "staff-4", "你好"));
            sNoTpl.onTurnAccepted();
            assertFalse(sNoTpl.isCardActive());
            assertTrue(sNoTpl.isDegradedToSingleReply());
            assertEquals(
                    0,
                    channelNoTpl.delivered.size(),
                    "Must NEVER send a receipt bubble when template missing");
            assertEquals("单条回复内容", sNoTpl.onFinalReply("单条回复内容"));

            // Case C: Legacy "receipt" config value
            RecordingChannel channelLegacy = new RecordingChannel("dt-legacy");
            ChannelProgressNotifier notifierLegacy =
                    buildNotifier(
                            channelLegacy,
                            Map.of(
                                    "progressFeedback",
                                    "receipt",
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ChannelProgressNotifier.ProgressSession sLegacy =
                    notifierLegacy.startTurn(buildDirectInbound("dt-legacy", "staff-4", "你好"));
            sLegacy.onTurnAccepted();
            assertEquals(
                    0, channelLegacy.delivered.size(), "Legacy receipt must NOT send 2 bubbles");
            assertEquals("兼容单条回复", sLegacy.onFinalReply("兼容单条回复"));
        } finally {
            forbiddenServer.stop(0);
        }
    }

    @Test
    void groupTurnSkipsAiCardSoQuotedMarkdownReplyCanBeSent() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            RecordingChannel channel = new RecordingChannel("dt-group-quote");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-1.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            InboundMessage inbound = buildGroupInbound("dt-group-quote", "cid-group-99", "你好");
            ChannelProgressNotifier.ProgressSession session = notifier.startTurn(inbound);
            session.onTurnAccepted();
            assertTrue(session.isNoop() || !session.isCardActive());
            assertEquals(
                    0,
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/instances/createAndDeliver".equals(r.path()))
                            .count());
            assertEquals("群聊最终回答", session.onFinalReply("群聊最终回答"));
        } finally {
            dingServer.stop(0);
        }
    }

    @Test
    void e2eScenario6_sseDisconnectFallbackToPolling() throws Exception {
        List<RecordedRequest> dingCalls = new CopyOnWriteArrayList<>();
        AtomicInteger pollCount = new AtomicInteger();
        HttpServer dingServer = startMockDingTalkServer(dingCalls, 200);
        HttpServer backendServer =
                startMockBackendServer(
                        exchange -> {
                            String path = exchange.getRequestURI().getPath();
                            if ("/api/internal/sessions/find-or-create".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "{\"id\":\"sess-fb\",\"status\":\"IDLE\",\"createdAt\":0,\"updatedAt\":0}");
                                return;
                            }
                            if ("POST".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-fb/events".equals(path)) {
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":1,\"type\":\"user.message\",\"createdAt\":0}]");
                                return;
                            }
                            if ("/api/sessions/sess-fb/events/stream".equals(path)) {
                                // Simulate abrupt SSE error/disconnect
                                writeJson(exchange, 503, "{\"error\":\"sse unavailable\"}");
                                return;
                            }
                            if ("GET".equals(exchange.getRequestMethod())
                                    && "/api/sessions/sess-fb/events".equals(path)) {
                                pollCount.incrementAndGet();
                                writeJson(
                                        exchange,
                                        200,
                                        "[{\"seq\":2,\"type\":\"agent.message\",\"createdAt\":0,\"payload\":{\"text\":\"断流兜底轮询成功拿到的回复\"}},"
                                            + "{\"seq\":3,\"type\":\"session.status_idle\",\"createdAt\":0,\"payload\":{}}]");
                                return;
                            }
                            writeJson(exchange, 404, "{}");
                        });

        try {
            String dingBase = "http://127.0.0.1:" + dingServer.getAddress().getPort();
            String backendBase = "http://127.0.0.1:" + backendServer.getAddress().getPort();
            RecordingChannel channel = new RecordingChannel("dt-fb");
            ChannelProgressNotifier notifier =
                    buildNotifier(
                            channel,
                            Map.of(
                                    "progressFeedback",
                                    "card",
                                    "aiCardTemplateId",
                                    "tpl-fb.schema",
                                    "apiBase",
                                    dingBase,
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1"),
                            50L);
            ManagedSessionChannelBridge bridge =
                    new ManagedSessionChannelBridge(
                            WebClient.builder().baseUrl(backendBase).build(),
                            WebClient.builder().baseUrl(backendBase).build(),
                            new DataPlaneSessionEventStreamClient(
                                    WebClient.builder().baseUrl(backendBase).build(), MAPPER),
                            10_000L,
                            80L);

            ChannelProgressNotifier.ProgressSession session =
                    notifier.startTurn(buildDirectInbound("dt-fb", "staff-6", "断流测试"));
            session.onTurnAccepted();
            String reply =
                    bridge.dispatchAndAwaitReply(
                                    "owner-1",
                                    "agent-1",
                                    "dt:dm:staff-6",
                                    "断流测试",
                                    null,
                                    session::onEvent)
                            .block();
            assertEquals("断流兜底轮询成功拿到的回复", reply);
            assertEquals("", session.onFinalReply(reply));
            assertTrue(pollCount.get() >= 1, "Expected fallback poll after SSE 503");

            List<RecordedRequest> streams =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/streaming".equals(r.path()))
                            .toList();
            assertFalse(streams.isEmpty());
            JsonNode lastStream = MAPPER.readTree(streams.get(streams.size() - 1).body());
            assertTrue(lastStream.path("isFinalize").asBoolean());
            assertTrue(lastStream.path("content").asText().contains("断流兜底轮询成功拿到的回复"));

            List<RecordedRequest> patches =
                    dingCalls.stream()
                            .filter(r -> "/v1.0/card/instances".equals(r.path()))
                            .toList();
            assertEquals(1, patches.size());
            assertEquals(
                    "3",
                    MAPPER.readTree(patches.get(0).body())
                            .path("cardData")
                            .path("cardParamMap")
                            .path("flowStatus")
                            .asText());
        } finally {
            dingServer.stop(0);
            backendServer.stop(0);
        }
    }

    // ---- Test helpers ----

    private static HttpServer startMockDingTalkServer(List<RecordedRequest> calls, int createStatus)
            throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext(
                "/",
                exchange -> {
                    String method = exchange.getRequestMethod();
                    String path = exchange.getRequestURI().getPath();
                    String bodyStr =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    calls.add(new RecordedRequest(method, path, bodyStr));
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"mock-tok\",\"expireIn\":7200}");
                        return;
                    }
                    if ("/v1.0/card/instances/createAndDeliver".equals(path)) {
                        writeJson(
                                exchange,
                                createStatus,
                                createStatus == 200
                                        ? "{\"success\":true}"
                                        : "{\"code\":\"Forbidden.AccessDenied\"}");
                        return;
                    }
                    writeJson(exchange, 200, "{\"success\":true}");
                });
        server.start();
        return server;
    }

    private static HttpServer startMockBackendServer(com.sun.net.httpserver.HttpHandler handler)
            throws IOException {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", handler);
        server.start();
        return server;
    }

    private static void writeSse(
            OutputStream os, String type, long seq, Map<String, Object> payload)
            throws IOException {
        Map<String, Object> dto = new LinkedHashMap<>();
        dto.put("id", seq > 0 ? "ev-" + seq : null);
        dto.put("sessionId", "sess-test");
        dto.put("seq", seq);
        dto.put("type", type);
        dto.put("payload", payload);
        dto.put("createdAt", System.currentTimeMillis());
        String json = MAPPER.writeValueAsString(dto);
        String frame = "event: " + type + "\ndata: " + json + "\n\n";
        os.write(frame.getBytes(StandardCharsets.UTF_8));
        os.flush();
    }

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

    private static ChannelProgressNotifier buildNotifier(
            RecordingChannel channel, Map<String, Object> props, long throttleMs) {
        ChannelManager manager = new ChannelManager();
        manager.register(channel);
        ChannelRuntimeCatalog catalog = new ChannelRuntimeCatalog();
        ChannelConfigEntry entry = new ChannelConfigEntry();
        entry.setType("dingtalk");
        entry.setProperties(new LinkedHashMap<>(props));
        catalog.replaceAll(Map.of(channel.channelId(), entry));
        DingTalkAiCardClient cardClient = new DingTalkAiCardClient(WebClient.builder(), MAPPER);
        return new ChannelProgressNotifier(
                manager, catalog, cardClient, throttleMs, Clock.systemUTC());
    }

    private static InboundMessage buildDirectInbound(
            String channelId, String staffId, String text) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent(text)
                        .metadata(Map.of("senderStaffId", staffId))
                        .build();
        return InboundMessage.dm(channelId, "raw-user-id", List.of(msg));
    }

    private static InboundMessage buildGroupInbound(String channelId, String groupId, String text) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent(text)
                        .metadata(
                                Map.of(
                                        "senderStaffId",
                                        "staff-bob",
                                        "channelMessageId",
                                        "msg-origin-1",
                                        "rawSenderId",
                                        "$:LWCP_v1:$sender-open"))
                        .build();
        return InboundMessage.builder(
                        channelId,
                        io.agentscope.harness.agent.gateway.channel.Peer.group(groupId),
                        List.of(msg))
                .senderId("staff-bob")
                .build();
    }

    private static int countOccurrences(String text, String sub) {
        int count = 0;
        int idx = 0;
        while ((idx = text.indexOf(sub, idx)) >= 0) {
            count++;
            idx += sub.length();
        }
        return count;
    }

    private static void sleepMs(long ms) {
        try {
            Thread.sleep(ms);
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
        }
    }

    private record RecordedRequest(String method, String path, String body) {}

    private static final class MutableClock extends Clock {
        private final AtomicLong millis;

        private MutableClock(long initialMillis) {
            this.millis = new AtomicLong(initialMillis);
        }

        void advanceMs(long deltaMs) {
            millis.addAndGet(deltaMs);
        }

        @Override
        public ZoneId getZone() {
            return ZoneId.of("UTC");
        }

        @Override
        public Clock withZone(ZoneId zone) {
            return this;
        }

        @Override
        public Instant instant() {
            return Instant.ofEpochMilli(millis.get());
        }
    }

    private static final class RecordingChannel implements Channel {
        private final String id;
        final List<String> delivered = new CopyOnWriteArrayList<>();

        private RecordingChannel(String id) {
            this.id = id;
        }

        @Override
        public String channelId() {
            return id;
        }

        @Override
        public ChannelConfig config() {
            return null;
        }

        @Override
        public void init(io.agentscope.harness.agent.gateway.Gateway gateway) {}

        @Override
        public void start() {}

        @Override
        public void stop() {}

        @Override
        public Mono<Msg> dispatch(InboundMessage message) {
            return Mono.empty();
        }

        @Override
        public void deliver(OutboundAddress address, List<Msg> messages) {
            if (messages != null) {
                for (Msg m : messages) {
                    if (m != null && m.getTextContent() != null) {
                        delivered.add(m.getTextContent());
                    }
                }
            }
        }
    }
}
