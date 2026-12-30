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
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.jupiter.api.Test;

class DingTalkGroupQuoteReplyTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void extractsQuoteTargetFromGroupInbound() {
        InboundMessage inbound = groupInbound("msg-origin-1", "$:LWCP_v1:$sender-open");
        var target = DingTalkGroupQuoteReply.quoteTarget(inbound);
        assertTrue(target.isPresent());
        assertEquals("msg-origin-1", target.get().openMessageId());
        assertEquals("$:LWCP_v1:$sender-open", target.get().senderOpenDingTalkId());
    }

    @Test
    void ignoresDirectChatEvenWhenMessageIdsExist() {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("你好")
                        .metadata(
                                Map.of(
                                        "channelMessageId",
                                        "msg-dm-1",
                                        "rawSenderId",
                                        "$:LWCP_v1:$sender-open"))
                        .build();
        InboundMessage inbound = InboundMessage.dm("dt-1", "staff-1", List.of(msg));
        assertTrue(DingTalkGroupQuoteReply.quoteTarget(inbound).isEmpty());
    }

    @Test
    void groupReplyPostsMarkdownQuoteFields() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<String> bodies = new CopyOnWriteArrayList<>();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(exchange, 200, "{\"accessToken\":\"tok-1\",\"expireIn\":7200}");
                        return;
                    }
                    bodies.add(
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8));
                    writeJson(exchange, 200, "{\"processQueryKey\":\"pqk-1\"}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(apiBase, tokens, "robot-1");
            DingTalkGroupQuoteReply quote = new DingTalkGroupQuoteReply(apiBase, tokens, "robot-1");
            InboundMessage inbound = groupInbound("msg-origin-1", "$:LWCP_v1:$sender-open");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "ak-1", "dt-1:GROUP:cid-group-99", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

            quote.send(address, inbound, reply, fallback).block();

            assertEquals(1, bodies.size());
            JsonNode body = MAPPER.readTree(bodies.get(0));
            assertEquals("robot-1", body.path("robotCode").asText());
            assertEquals("cid-group-99", body.path("openConversationId").asText());
            assertEquals("sampleMarkdown", body.path("msgKey").asText());
            assertEquals("msg-origin-1", body.path("referenceOpenMessageId").asText());
            assertEquals("$:LWCP_v1:$sender-open", body.path("srcMsgSendOpenDingTalkId").asText());
            JsonNode param = MAPPER.readTree(body.path("msgParam").asText());
            assertEquals(
                    "<font color=\"#0089ff\">@staff-bob </font>这是答案", param.path("text").asText());
            assertEquals("staff-bob", param.path("at").path("atUserIds").get(0).asText());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void quoteFailureFallsBackToOrdinaryGroupSend() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<JsonNode> bodies = new CopyOnWriteArrayList<>();
        AtomicInteger sendCalls = new AtomicInteger();
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(exchange, 200, "{\"accessToken\":\"tok-1\",\"expireIn\":7200}");
                        return;
                    }
                    JsonNode body =
                            MAPPER.readTree(
                                    new String(
                                            exchange.getRequestBody().readAllBytes(),
                                            StandardCharsets.UTF_8));
                    bodies.add(body);
                    int n = sendCalls.incrementAndGet();
                    if (n == 1) {
                        writeJson(exchange, 400, "{\"code\":\"invalidParameter\"}");
                        return;
                    }
                    writeJson(exchange, 200, "{\"processQueryKey\":\"pqk-2\"}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(apiBase, "ak-1", "as-1");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(apiBase, tokens, "robot-1");
            DingTalkGroupQuoteReply quote = new DingTalkGroupQuoteReply(apiBase, tokens, "robot-1");
            InboundMessage inbound = groupInbound("msg-origin-1", "$:LWCP_v1:$sender-open");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "ak-1", "dt-1:GROUP:cid-group-99", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

            quote.send(address, inbound, reply, fallback).block();

            assertEquals(2, bodies.size());
            assertEquals("msg-origin-1", bodies.get(0).path("referenceOpenMessageId").asText());
            assertFalse(bodies.get(1).has("referenceOpenMessageId"));
            assertEquals("cid-group-99", bodies.get(1).path("openConversationId").asText());
        } finally {
            server.stop(0);
        }
    }

    private static InboundMessage groupInbound(String messageId, String rawSenderId) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("@bot 你好")
                        .metadata(
                                Map.of(
                                        "channelMessageId",
                                        messageId,
                                        "rawSenderId",
                                        rawSenderId,
                                        "senderStaffId",
                                        "staff-bob"))
                        .build();
        return InboundMessage.builder("dt-1", Peer.group("cid-group-99"), List.of(msg))
                .senderId("staff-bob")
                .build();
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
}
