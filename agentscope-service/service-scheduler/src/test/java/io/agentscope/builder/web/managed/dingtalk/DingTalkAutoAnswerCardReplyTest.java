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
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ch.qos.logback.classic.Logger;
import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.core.read.ListAppender;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.builder.web.managed.ChannelProgressConfig;
import io.agentscope.builder.web.managed.DingTalkAiCardClient;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import io.agentscope.extensions.channel.dingtalk.DingTalkOutboundClient;
import io.agentscope.harness.agent.gateway.channel.InboundMessage;
import io.agentscope.harness.agent.gateway.channel.OutboundAddress;
import io.agentscope.harness.agent.gateway.channel.Peer;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.Test;
import org.slf4j.LoggerFactory;

class DingTalkAutoAnswerCardReplyTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void autoAnswerWithMentionUserIdAndCardTemplateSendsOneShotCardWithRealAt() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<RecordedCall> calls = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    String body =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"fake-tok\",\"expireIn\":7200}");
                        return;
                    }
                    calls.add(new RecordedCall(exchange.getRequestMethod(), path, body));
                    writeJson(exchange, 200, "{\"success\":true,\"result\":true}");
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            ChannelProgressConfig cfg =
                    ChannelProgressConfig.fromProperties(
                            Map.of(
                                    "aiCardTemplateId",
                                    "fake-tpl-1.schema",
                                    "aiCardContentKey",
                                    "content",
                                    "apiBase",
                                    base,
                                    "appKey",
                                    "fake-ak",
                                    "appSecret",
                                    "fake-as",
                                    "robotCode",
                                    "fake-robot"));
            DingTalkGroupQuoteReply sender =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            null,
                            new DingTalkAiCardClient(MAPPER),
                            cfg);

            InboundMessage inbound = autoAnswerInbound("fake-open-b", "fake-staff-b", "测试用户B");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("知识库命中答案").build();

            sender.send(address, inbound, reply, fallback).block();

            assertEquals(3, calls.size());
            assertEquals("POST", calls.get(0).method());
            assertEquals("/v1.0/card/instances/createAndDeliver", calls.get(0).path());
            JsonNode create = MAPPER.readTree(calls.get(0).body());
            assertEquals("fake-tpl-1.schema", create.path("cardTemplateId").asText());
            assertEquals(1, create.path("userIdType").asInt());
            assertEquals("fake-staff-b", create.path("cardAtUserIds").get(0).asText());
            assertEquals(
                    "测试用户B",
                    create.path("imGroupOpenDeliverModel")
                            .path("atUserIds")
                            .path("fake-staff-b")
                            .asText());
            assertEquals(
                    "知识库命中答案",
                    create.path("cardData").path("cardParamMap").path("content").asText());
            String outTrackId = create.path("outTrackId").asText();

            assertEquals("PUT", calls.get(1).method());
            assertEquals("/v1.0/card/streaming", calls.get(1).path());
            JsonNode stream = MAPPER.readTree(calls.get(1).body());
            assertEquals(outTrackId, stream.path("outTrackId").asText());
            assertTrue(stream.path("isFull").asBoolean());
            assertTrue(stream.path("isFinalize").asBoolean());
            assertEquals("知识库命中答案", stream.path("content").asText());

            assertEquals("PUT", calls.get(2).method());
            assertEquals("/v1.0/card/instances", calls.get(2).path());
            JsonNode patch = MAPPER.readTree(calls.get(2).body());
            assertEquals(outTrackId, patch.path("outTrackId").asText());
            assertEquals(
                    "3", patch.path("cardData").path("cardParamMap").path("flowStatus").asText());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void autoAnswerFallbacksLogReasonOnlyAndDeliverCleanMarkdown() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<RecordedCall> calls = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    String body =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"fake-tok\",\"expireIn\":7200}");
                        return;
                    }
                    calls.add(new RecordedCall(exchange.getRequestMethod(), path, body));
                    if ("/v1.0/card/instances/createAndDeliver".equals(path)) {
                        writeJson(exchange, 403, "{\"code\":\"Forbidden\"}");
                        return;
                    }
                    writeJson(exchange, 200, "{\"processQueryKey\":\"fake-pqk\"}");
                });
        server.start();

        Logger logger = (Logger) LoggerFactory.getLogger(DingTalkGroupQuoteReply.class);
        ListAppender<ILoggingEvent> appender = new ListAppender<>();
        appender.start();
        logger.addAppender(appender);
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("秘密退回答案").build();

            // 1. Missing mentionUserId
            ChannelProgressConfig validCfg =
                    ChannelProgressConfig.fromProperties(
                            Map.of(
                                    "aiCardTemplateId",
                                    "fake-tpl-1.schema",
                                    "apiBase",
                                    base,
                                    "appKey",
                                    "fake-ak",
                                    "appSecret",
                                    "fake-as",
                                    "robotCode",
                                    "fake-robot"));
            DingTalkGroupQuoteReply senderWithCard =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            null,
                            new DingTalkAiCardClient(MAPPER),
                            validCfg);
            senderWithCard
                    .send(address, autoAnswerInbound("fake-open-x", "", "测试用户X"), reply, fallback)
                    .block();

            // 2. Missing card template
            ChannelProgressConfig noTplCfg =
                    ChannelProgressConfig.fromProperties(
                            Map.of(
                                    "apiBase",
                                    base,
                                    "appKey",
                                    "fake-ak",
                                    "appSecret",
                                    "fake-as",
                                    "robotCode",
                                    "fake-robot"));
            DingTalkGroupQuoteReply senderNoTpl =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            null,
                            new DingTalkAiCardClient(MAPPER),
                            noTplCfg);
            senderNoTpl
                    .send(
                            address,
                            autoAnswerInbound("fake-open-y", "fake-staff-y", "测试用户Y"),
                            reply,
                            fallback)
                    .block();

            // 3. Card deliver failure (403)
            senderWithCard
                    .send(
                            address,
                            autoAnswerInbound("fake-open-z", "fake-staff-z", "测试用户Z"),
                            reply,
                            fallback)
                    .block();

            long markdownCount =
                    calls.stream()
                            .filter(c -> "/v1.0/robot/groupMessages/send".equals(c.path()))
                            .count();
            assertEquals(3, markdownCount);

            List<String> logs =
                    appender.list.stream().map(ILoggingEvent::getFormattedMessage).toList();
            assertTrue(logs.stream().anyMatch(m -> m.contains("reason=missing_mention_user_id")));
            assertTrue(logs.stream().anyMatch(m -> m.contains("reason=card_config_missing")));
            assertTrue(logs.stream().anyMatch(m -> m.contains("reason=card_deliver_failed")));
            for (String logLine : logs) {
                assertFalse(logLine.contains("fake-staff-"));
                assertFalse(logLine.contains("fake-open-"));
                assertFalse(logLine.contains("秘密退回答案"));
                assertFalse(logLine.contains("sendBySession"));
            }
        } finally {
            logger.detachAppender(appender);
            server.stop(0);
        }
    }

    private static InboundMessage autoAnswerInbound(
            String openId, String mentionUserId, String nick) {
        Map<String, Object> meta = new LinkedHashMap<>();
        meta.put("channelMessageId", "fake-auto-msg-1");
        meta.put("conversationId", "fake-cid-1");
        meta.put("mentioned", Boolean.FALSE);
        meta.put("senderNick", nick);
        meta.put("senderStaffId", openId);
        meta.put("rawSenderId", openId);
        if (mentionUserId != null && !mentionUserId.isBlank()) {
            meta.put("mentionUserId", mentionUserId);
        }
        Msg msg = Msg.builder().role(MsgRole.USER).textContent("怎么用").metadata(meta).build();
        return InboundMessage.builder("dt-1", Peer.group("fake-cid-1"), List.of(msg))
                .senderId(openId)
                .build();
    }

    private record RecordedCall(String method, String path, String body) {}

    private static void writeJson(
            com.sun.net.httpserver.HttpExchange exchange, int status, String json)
            throws IOException {
        byte[] bytes = json.getBytes(StandardCharsets.UTF_8);
        exchange.getResponseHeaders().set("Content-Type", "application/json");
        exchange.sendResponseHeaders(status, bytes.length);
        try (OutputStream out = exchange.getResponseBody()) {
            out.write(bytes);
        }
    }
}
