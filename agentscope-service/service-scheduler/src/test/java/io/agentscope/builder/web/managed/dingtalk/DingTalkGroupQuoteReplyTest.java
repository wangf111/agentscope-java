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

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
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
import java.time.Clock;
import java.time.Instant;
import java.time.ZoneOffset;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import org.junit.jupiter.api.Test;

class DingTalkGroupQuoteReplyTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void groupTextReplySendsRealAtViaSessionWebhook() throws Exception {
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
                    calls.add(new RecordedCall(path, body));
                    writeJson(exchange, 200, "{\"errcode\":0,\"errmsg\":\"ok\"}");
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            DingTalkReplyContextStore store = new DingTalkReplyContextStore(true);
            store.put(
                    "dt-1",
                    "fake-msg-1",
                    base + "/robot/sendBySession?session=fake-sess-1",
                    System.currentTimeMillis() + 60_000L,
                    "fake-staff-1",
                    "fake-cid-1");
            DingTalkGroupQuoteReply sender =
                    new DingTalkGroupQuoteReply(
                            base, tokens, "fake-robot", new DingTalkWebhookReplyClient(), store);

            InboundMessage inbound = groupInbound("fake-msg-1", "fake-staff-1", "测试用户A");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是纯文本答案").build();

            sender.send(address, inbound, reply, fallback).block();

            assertEquals(1, calls.size());
            assertEquals("/robot/sendBySession", calls.get(0).path());
            JsonNode payload = MAPPER.readTree(calls.get(0).body());
            assertEquals("text", payload.path("msgtype").asText());
            assertEquals("@fake-staff-1 这是纯文本答案", payload.path("text").path("content").asText());
            assertEquals("fake-staff-1", payload.path("at").path("atUserIds").get(0).asText());
            assertFalse(payload.path("at").path("isAtAll").asBoolean());
            assertFalse(calls.get(0).body().contains("<font"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void groupMarkdownReplySendsRealAtViaSessionWebhook() throws Exception {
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
                    calls.add(new RecordedCall(path, body));
                    writeJson(exchange, 200, "{\"errcode\":0,\"errmsg\":\"ok\"}");
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            DingTalkReplyContextStore store = new DingTalkReplyContextStore(true);
            store.put(
                    "dt-1",
                    "fake-msg-2",
                    base + "/robot/sendBySession?session=fake-sess-2",
                    System.currentTimeMillis() + 60_000L,
                    "fake-staff-1",
                    "fake-cid-1");
            DingTalkGroupQuoteReply sender =
                    new DingTalkGroupQuoteReply(
                            base, tokens, "fake-robot", new DingTalkWebhookReplyClient(), store);

            InboundMessage inbound = groupInbound("fake-msg-2", "fake-staff-1", "测试用户A");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("**标题**\n- 条目一").build();

            sender.send(address, inbound, reply, fallback).block();

            assertEquals(1, calls.size());
            assertEquals("/robot/sendBySession", calls.get(0).path());
            JsonNode payload = MAPPER.readTree(calls.get(0).body());
            assertEquals("markdown", payload.path("msgtype").asText());
            assertEquals(
                    "@fake-staff-1 \n\n**标题**\n- 条目一",
                    payload.path("markdown").path("text").asText());
            assertEquals("fake-staff-1", payload.path("at").path("atUserIds").get(0).asText());
            assertFalse(payload.path("at").path("isAtAll").asBoolean());
            assertFalse(calls.get(0).body().contains("<font"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void expiredOrMissingWebhookFallsBackToCleanMarkdownWithoutFakeFontOrQuote() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<RecordedCall> calls = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"fake-tok\",\"expireIn\":7200}");
                        return;
                    }
                    String body =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    calls.add(new RecordedCall(path, body));
                    writeJson(exchange, 200, "{\"processQueryKey\":\"fake-pqk\"}");
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            Clock fixedClock = Clock.fixed(Instant.ofEpochMilli(100_000L), ZoneOffset.UTC);
            DingTalkReplyContextStore store = new DingTalkReplyContextStore(fixedClock, 16, true);
            store.put(
                    "dt-1",
                    "fake-msg-exp",
                    base + "/robot/sendBySession?session=fake-exp",
                    90_000L,
                    "fake-staff-1",
                    "fake-cid-1");
            DingTalkGroupQuoteReply sender =
                    new DingTalkGroupQuoteReply(
                            base, tokens, "fake-robot", new DingTalkWebhookReplyClient(), store);

            InboundMessage inbound = groupInbound("fake-msg-exp", "fake-staff-1", "测试用户A");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是退回答案").build();

            sender.send(address, inbound, reply, fallback).block();

            assertEquals(1, calls.size());
            assertEquals("/v1.0/robot/groupMessages/send", calls.get(0).path());
            JsonNode body = MAPPER.readTree(calls.get(0).body());
            assertEquals("sampleMarkdown", body.path("msgKey").asText());
            assertTrue(body.path("referenceOpenMessageId").isMissingNode());
            assertTrue(body.path("srcMsgSendOpenDingTalkId").isMissingNode());
            JsonNode param = MAPPER.readTree(body.path("msgParam").asText());
            assertEquals("这是退回答案", param.path("text").asText());
            assertFalse(param.path("text").asText().contains("<font"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void webhookRejectionErrcodeFallsBackToCleanMarkdown() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<RecordedCall> calls = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"fake-tok\",\"expireIn\":7200}");
                        return;
                    }
                    String body =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    calls.add(new RecordedCall(path, body));
                    if ("/robot/sendBySession".equals(path)) {
                        writeJson(exchange, 200, "{\"errcode\":310000,\"errmsg\":\"expired\"}");
                        return;
                    }
                    writeJson(exchange, 200, "{\"processQueryKey\":\"fake-pqk\"}");
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            DingTalkReplyContextStore store = new DingTalkReplyContextStore(true);
            store.put(
                    "dt-1",
                    "fake-msg-rej",
                    base + "/robot/sendBySession?session=fake-rej",
                    System.currentTimeMillis() + 60_000L,
                    "fake-staff-1",
                    "fake-cid-1");
            DingTalkGroupQuoteReply sender =
                    new DingTalkGroupQuoteReply(
                            base, tokens, "fake-robot", new DingTalkWebhookReplyClient(), store);

            InboundMessage inbound = groupInbound("fake-msg-rej", "fake-staff-1", "测试用户A");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-1", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是退回答案").build();

            sender.send(address, inbound, reply, fallback).block();

            assertEquals(2, calls.size());
            assertEquals("/robot/sendBySession", calls.get(0).path());
            assertEquals("/v1.0/robot/groupMessages/send", calls.get(1).path());
        } finally {
            server.stop(0);
        }
    }

    private static InboundMessage groupInbound(String msgId, String staffId, String nick) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("你好")
                        .metadata(
                                Map.of(
                                        "channelMessageId",
                                        msgId,
                                        "rawSenderId",
                                        "fake-open-sender",
                                        "senderStaffId",
                                        staffId,
                                        "senderNick",
                                        nick))
                        .build();
        return InboundMessage.builder("dt-1", Peer.group("fake-cid-1"), List.of(msg))
                .senderId(staffId)
                .build();
    }

    private record RecordedCall(String path, String body) {}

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
