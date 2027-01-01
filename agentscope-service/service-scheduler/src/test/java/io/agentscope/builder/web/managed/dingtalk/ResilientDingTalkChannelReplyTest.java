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
import io.agentscope.core.agent.RuntimeContext;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.harness.agent.HarnessAgent;
import io.agentscope.harness.agent.gateway.Gateway;
import io.agentscope.harness.agent.gateway.MsgContext;
import io.agentscope.harness.agent.gateway.channel.ChannelConfig;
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
import reactor.core.publisher.Mono;

class ResilientDingTalkChannelReplyTest {

    private static final ObjectMapper MAPPER = new ObjectMapper();

    @Test
    void groupDispatchAttachesThinkingThenMentionsAskerAndRecalls() throws Exception {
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
                    writeJson(exchange, 200, "{\"success\":true,\"processQueryKey\":\"pqk-1\"}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            ResilientDingTalkChannel channel =
                    ResilientDingTalkChannel.fromProperties(
                            "dt-1",
                            ChannelConfig.of("dt-1", "agent-1"),
                            Map.of(
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1",
                                    "robotCode",
                                    "robot-1",
                                    "apiBase",
                                    apiBase,
                                    "streamRegisterUrl",
                                    apiBase + "/v1.0/gateway/connections/open"),
                            DingTalkStreamKeepaliveOptions.defaults());
            channel.init(new FixedReplyGateway("这是答案"));
            Msg inboundMsg =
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
                                            "staff-bob",
                                            "senderNick",
                                            "测试用户A"))
                            .build();
            InboundMessage inbound =
                    InboundMessage.builder("dt-1", Peer.group("cid-group-99"), List.of(inboundMsg))
                            .senderId("staff-bob")
                            .build();

            channel.dispatch(inbound).block();

            assertEquals(3, calls.size());
            assertEquals("/v1.0/robot/emotion/reply", calls.get(0).path());
            JsonNode attach = MAPPER.readTree(calls.get(0).body());
            assertEquals("msg-origin-1", attach.path("openMsgId").asText());
            assertEquals("cid-group-99", attach.path("openConversationId").asText());
            assertEquals("/v1.0/robot/groupMessages/send", calls.get(1).path());
            JsonNode send = MAPPER.readTree(calls.get(1).body());
            JsonNode param = MAPPER.readTree(send.path("msgParam").asText());
            assertEquals("这是答案", param.path("text").asText());
            assertTrue(!param.path("text").asText().contains("<font"));
            assertEquals("/v1.0/robot/emotion/recall", calls.get(2).path());
            JsonNode recall = MAPPER.readTree(calls.get(2).body());
            assertEquals("msg-origin-1", recall.path("openMsgId").asText());
            assertTrue(recall.path("openConversationId").asText().contains("cid-group-99"));
        } finally {
            server.stop(0);
        }
    }

    @Test
    void groupInboundPayloadWithSessionWebhookSendsRealAtAndCleansStore() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<Recorded> calls = new CopyOnWriteArrayList<>();
        java.util.concurrent.CountDownLatch done = new java.util.concurrent.CountDownLatch(3);
        server.createContext(
                "/",
                exchange -> {
                    String path = exchange.getRequestURI().getPath();
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange, 200, "{\"accessToken\":\"fake-tok\",\"expireIn\":7200}");
                        return;
                    }
                    calls.add(
                            new Recorded(
                                    path,
                                    new String(
                                            exchange.getRequestBody().readAllBytes(),
                                            StandardCharsets.UTF_8)));
                    writeJson(exchange, 200, "{\"errcode\":0,\"errmsg\":\"ok\",\"success\":true}");
                    done.countDown();
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            ResilientDingTalkChannel channel =
                    ResilientDingTalkChannel.fromProperties(
                            "dt-1",
                            ChannelConfig.of("dt-1", "agent-1"),
                            Map.of(
                                    "appKey",
                                    "fake-ak",
                                    "appSecret",
                                    "fake-as",
                                    "robotCode",
                                    "fake-robot",
                                    "apiBase",
                                    apiBase,
                                    "streamRegisterUrl",
                                    apiBase + "/v1.0/gateway/connections/open"),
                            DingTalkStreamKeepaliveOptions.defaults());
            channel.init(new FixedReplyGateway("这是纯文本答案"));
            String payloadJson =
                    "{"
                            + "\"msgtype\":\"text\","
                            + "\"text\":{\"content\":\"你好\"},"
                            + "\"msgId\":\"fake-msg-wh-1\","
                            + "\"conversationType\":\"2\","
                            + "\"conversationId\":\"fake-cid-99\","
                            + "\"senderStaffId\":\"fake-staff-1\","
                            + "\"senderId\":\"fake-open-1\","
                            + "\"senderNick\":\"测试用户A\","
                            + "\"isInAtList\":true,"
                            + "\"sessionWebhook\":\""
                            + apiBase
                            + "/robot/sendBySession?session=fake-sess-1\","
                            + "\"sessionWebhookExpiredTime\":"
                            + (System.currentTimeMillis() + 60_000L)
                            + "}";
            channel.onInboundPayload(MAPPER.readTree(payloadJson));

            assertTrue(done.await(5, java.util.concurrent.TimeUnit.SECONDS));
            assertEquals(3, calls.size());
            assertEquals("/v1.0/robot/emotion/reply", calls.get(0).path());
            assertEquals("/robot/sendBySession", calls.get(1).path());
            JsonNode wh = MAPPER.readTree(calls.get(1).body());
            assertEquals("text", wh.path("msgtype").asText());
            assertEquals("@fake-staff-1 这是纯文本答案", wh.path("text").path("content").asText());
            assertEquals("fake-staff-1", wh.path("at").path("atUserIds").get(0).asText());
            assertEquals(false, wh.path("at").path("isAtAll").asBoolean());
            assertTrue(!calls.get(1).body().contains("<font"));
            assertEquals("/v1.0/robot/emotion/recall", calls.get(2).path());
            assertEquals(0, channel.replyContextStore().size());
        } finally {
            server.stop(0);
        }
    }

    @Test
    void groupDispatchRecallsThinkingWhenKnowledgeGateSkipsReply() throws Exception {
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
                    writeJson(exchange, 200, "{\"success\":true,\"processQueryKey\":\"pqk-1\"}");
                });
        server.start();
        try {
            String apiBase = "http://127.0.0.1:" + server.getAddress().getPort();
            ResilientDingTalkChannel channel =
                    ResilientDingTalkChannel.fromProperties(
                            "dt-1",
                            ChannelConfig.of("dt-1", "agent-1"),
                            Map.of(
                                    "appKey",
                                    "ak-1",
                                    "appSecret",
                                    "as-1",
                                    "robotCode",
                                    "robot-1",
                                    "apiBase",
                                    apiBase,
                                    "streamRegisterUrl",
                                    apiBase + "/v1.0/gateway/connections/open"),
                            DingTalkStreamKeepaliveOptions.defaults());
            channel.init(new EmptyReplyGateway());
            Msg inboundMsg =
                    Msg.builder()
                            .role(MsgRole.USER)
                            .textContent("你知道我是谁吗？")
                            .metadata(
                                    Map.of(
                                            "channelMessageId",
                                            "msg-origin-skip",
                                            "rawSenderId",
                                            "$:LWCP_v1:$sender-open",
                                            "senderStaffId",
                                            "staff-bob",
                                            "senderNick",
                                            "万广丰",
                                            "mentioned",
                                            Boolean.FALSE))
                            .build();
            InboundMessage inbound =
                    InboundMessage.builder("dt-1", Peer.group("cid-group-99"), List.of(inboundMsg))
                            .senderId("staff-bob")
                            .build();

            channel.dispatch(inbound).block();

            assertEquals(2, calls.size());
            assertEquals("/v1.0/robot/emotion/reply", calls.get(0).path());
            assertEquals("/v1.0/robot/emotion/recall", calls.get(1).path());
            JsonNode recall = MAPPER.readTree(calls.get(1).body());
            assertEquals("msg-origin-skip", recall.path("openMsgId").asText());
        } finally {
            server.stop(0);
        }
    }

    private record Recorded(String path, String body) {}

    private static final class FixedReplyGateway implements Gateway {
        private final String reply;

        private FixedReplyGateway(String reply) {
            this.reply = reply;
        }

        @Override
        public void bindMainAgent(HarnessAgent agent) {}

        @Override
        public Mono<Msg> run(MsgContext context, List<Msg> messages) {
            return Mono.just(Msg.builder().role(MsgRole.ASSISTANT).textContent(reply).build());
        }

        @Override
        public Mono<Msg> run(
                MsgContext context,
                List<Msg> messages,
                OutboundAddress outboundAddress,
                RuntimeContext callerContext,
                InboundMessage inboundMessage) {
            return run(context, messages);
        }
    }

    private static final class EmptyReplyGateway implements Gateway {
        @Override
        public void bindMainAgent(HarnessAgent agent) {}

        @Override
        public Mono<Msg> run(MsgContext context, List<Msg> messages) {
            return Mono.empty();
        }

        @Override
        public Mono<Msg> run(
                MsgContext context,
                List<Msg> messages,
                OutboundAddress outboundAddress,
                RuntimeContext callerContext,
                InboundMessage inboundMessage) {
            return run(context, messages);
        }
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
