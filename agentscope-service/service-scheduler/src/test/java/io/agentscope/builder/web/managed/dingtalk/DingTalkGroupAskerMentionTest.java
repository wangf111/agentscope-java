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
import org.junit.jupiter.api.Test;

class DingTalkGroupAskerMentionTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void groupReplyShowsAskerNameAndKeepsStaffIdForNotification() {
        InboundMessage inbound = groupInbound("275251301719965912", "万广丰");
        Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

        Msg decorated = DingTalkGroupAskerMention.decorate(inbound, reply);

        assertEquals("<font color=\"#0089ff\">@万广丰 </font>这是答案", decorated.getTextContent());
        assertEquals(List.of("275251301719965912"), DingTalkGroupAskerMention.atUserIds(inbound));
    }

    @Test
    void groupReplyFallsBackToStaffIdWhenNickIsMissing() {
        InboundMessage inbound = groupInbound("staff-bob", "");
        Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

        Msg decorated = DingTalkGroupAskerMention.decorate(inbound, reply);

        assertEquals("<font color=\"#0089ff\">@staff-bob </font>这是答案", decorated.getTextContent());
    }

    @Test
    void directChatReplyIsUnchanged() {
        Msg inboundMsg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("你好")
                        .metadata(Map.of("senderStaffId", "staff-bob", "senderNick", "万广丰"))
                        .build();
        InboundMessage inbound = InboundMessage.dm("dt-1", "staff-bob", List.of(inboundMsg));
        Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

        Msg decorated = DingTalkGroupAskerMention.decorate(inbound, reply);

        assertEquals("这是答案", decorated.getTextContent());
        assertTrue(DingTalkGroupAskerMention.atUserIds(inbound).isEmpty());
    }

    @Test
    void alreadyMentionedReplyIsNotPrefixedTwice() {
        InboundMessage inbound = groupInbound("staff-bob", "万广丰");
        Msg reply =
                Msg.builder()
                        .role(MsgRole.ASSISTANT)
                        .textContent("<font color=\"#0089ff\">@万广丰 </font>这是答案")
                        .build();

        Msg decorated = DingTalkGroupAskerMention.decorate(inbound, reply);

        assertEquals("<font color=\"#0089ff\">@万广丰 </font>这是答案", decorated.getTextContent());
    }

    @Test
    void groupSendIncludesAskerAtUserIds() throws Exception {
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
            InboundMessage inbound = groupInbound("staff-bob", "万广丰");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "ak-1", "dt-1:GROUP:cid-group-99", null);
            Msg reply = Msg.builder().role(MsgRole.ASSISTANT).textContent("这是答案").build();

            quote.send(address, inbound, reply, fallback).block();

            assertEquals(1, bodies.size());
            JsonNode body = MAPPER.readTree(bodies.get(0));
            JsonNode param = MAPPER.readTree(body.path("msgParam").asText());
            assertEquals("<font color=\"#0089ff\">@万广丰 </font>这是答案", param.path("text").asText());
            assertEquals("staff-bob", param.path("at").path("atUserIds").get(0).asText());
            assertFalse(param.path("at").path("isAtAll").asBoolean());
        } finally {
            server.stop(0);
        }
    }

    private static InboundMessage groupInbound(String staffId, String nick) {
        Msg msg =
                Msg.builder()
                        .role(MsgRole.USER)
                        .textContent("@bot 你好")
                        .metadata(
                                Map.of(
                                        "channelMessageId",
                                        "msg-origin-1",
                                        "rawSenderId",
                                        "$:LWCP_v1:$sender-open",
                                        "senderStaffId",
                                        staffId,
                                        "senderNick",
                                        nick))
                        .build();
        return InboundMessage.builder("dt-1", Peer.group("cid-group-99"), List.of(msg))
                .senderId(staffId)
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
