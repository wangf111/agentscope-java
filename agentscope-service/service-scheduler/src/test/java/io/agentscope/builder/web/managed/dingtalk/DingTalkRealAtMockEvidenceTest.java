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
import com.fasterxml.jackson.databind.SerializationFeature;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.builder.web.managed.ChannelProgressConfig;
import io.agentscope.builder.web.managed.DingTalkAiCardClient;
import io.agentscope.core.message.Msg;
import io.agentscope.core.message.MsgRole;
import io.agentscope.extensions.channel.dingtalk.DingTalkAccessTokenProvider;
import io.agentscope.extensions.channel.dingtalk.DingTalkOutboundClient;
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
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Clock;
import java.time.Instant;
import java.time.ZoneOffset;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicReference;
import org.junit.jupiter.api.Test;
import reactor.core.publisher.Mono;

/**
 * End-to-end mock DingTalk server verification covering every group reply mode and fallback path.
 * When {@code -Ddingtalk.evidence.dir=<dir>} is provided, saves sanitized request captures as JSON.
 */
class DingTalkRealAtMockEvidenceTest {

    private static final ObjectMapper MAPPER =
            new ObjectMapper().enable(SerializationFeature.INDENT_OUTPUT);

    @Test
    void endToEndMockServerCapturesAllModesAndFallbacks() throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        List<Map<String, Object>> currentCalls = new CopyOnWriteArrayList<>();
        AtomicBoolean rejectWebhook = new AtomicBoolean(false);
        AtomicBoolean rejectCard = new AtomicBoolean(false);
        AtomicReference<CountDownLatch> latchRef = new AtomicReference<>();

        server.createContext(
                "/",
                exchange -> {
                    String method = exchange.getRequestMethod();
                    String path = exchange.getRequestURI().getPath();
                    String rawBody =
                            new String(
                                    exchange.getRequestBody().readAllBytes(),
                                    StandardCharsets.UTF_8);
                    if ("/v1.0/oauth2/accessToken".equals(path)) {
                        writeJson(
                                exchange,
                                200,
                                "{\"accessToken\":\"fake-token-001\",\"expireIn\":7200}");
                        return;
                    }
                    Map<String, Object> rec = new LinkedHashMap<>();
                    rec.put("method", method);
                    rec.put("path", path);
                    try {
                        rec.put("body", MAPPER.readValue(rawBody, Object.class));
                    } catch (Exception ex) {
                        rec.put("body", rawBody);
                    }
                    currentCalls.add(rec);
                    if ("/robot/sendBySession".equals(path) && rejectWebhook.get()) {
                        writeJson(
                                exchange, 200, "{\"errcode\":310000,\"errmsg\":\"fake expired\"}");
                    } else if ("/v1.0/card/instances/createAndDeliver".equals(path)
                            && rejectCard.get()) {
                        writeJson(exchange, 403, "{\"code\":\"Forbidden\"}");
                    } else {
                        writeJson(
                                exchange,
                                200,
                                "{\"errcode\":0,\"errmsg\":\"ok\",\"success\":true,\"result\":true,\"processQueryKey\":\"fake-pqk\"}");
                    }
                    CountDownLatch latch = latchRef.get();
                    if (latch != null) {
                        latch.countDown();
                    }
                });
        server.start();
        try {
            String base = "http://127.0.0.1:" + server.getAddress().getPort();
            String evidenceDir = System.getProperty("dingtalk.evidence.dir", "").trim();

            // 1. Webhook text real @
            currentCalls.clear();
            CountDownLatch l1 = new CountDownLatch(3);
            latchRef.set(l1);
            ResilientDingTalkChannel chText = newChannel(base, true, "这是纯文本回复");
            chText.onInboundPayload(
                    inboundPayload(
                            base,
                            "fake-msg-01",
                            "fake-staff-001",
                            "测试用户A",
                            System.currentTimeMillis() + 60_000L));
            assertTrue(l1.await(5, TimeUnit.SECONDS));
            assertEquals("/robot/sendBySession", currentCalls.get(1).get("path"));
            saveEvidence(evidenceDir, "01-webhook-text-real-at.json", currentCalls);

            // 2. Webhook markdown real @
            currentCalls.clear();
            CountDownLatch l2 = new CountDownLatch(3);
            latchRef.set(l2);
            ResilientDingTalkChannel chMd = newChannel(base, true, "**结论**\n- 第一条\n- 第二条");
            chMd.onInboundPayload(
                    inboundPayload(
                            base,
                            "fake-msg-02",
                            "fake-staff-001",
                            "测试用户A",
                            System.currentTimeMillis() + 60_000L));
            assertTrue(l2.await(5, TimeUnit.SECONDS));
            assertEquals("/robot/sendBySession", currentCalls.get(1).get("path"));
            saveEvidence(evidenceDir, "02-webhook-markdown-real-at.json", currentCalls);

            latchRef.set(null);
            DingTalkAccessTokenProvider tokens =
                    new DingTalkAccessTokenProvider(base, "fake-ak", "fake-as");
            DingTalkOutboundClient fallback =
                    new DingTalkOutboundClient(base, tokens, "fake-robot");
            OutboundAddress address =
                    new OutboundAddress("dt-1", "fake-ak", "dt-1:GROUP:fake-cid-001", null);
            ChannelProgressConfig cardCfg =
                    ChannelProgressConfig.fromProperties(
                            Map.of(
                                    "aiCardTemplateId",
                                    "fake-tpl-001.schema",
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

            // 3. Auto-answer one-shot AI card real @
            currentCalls.clear();
            DingTalkGroupQuoteReply autoSender =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            null,
                            new DingTalkAiCardClient(MAPPER),
                            cardCfg);
            autoSender
                    .send(
                            address,
                            autoAnswerInbound("fake-open-002", "fake-staff-002", "测试用户B"),
                            assistantMsg("知识库自动答疑结果"),
                            fallback)
                    .block();
            assertEquals(3, currentCalls.size());
            assertEquals("/v1.0/card/instances/createAndDeliver", currentCalls.get(0).get("path"));
            saveEvidence(evidenceDir, "03-auto-answer-card-real-at.json", currentCalls);

            // 4. Fallback: expired sessionWebhook
            currentCalls.clear();
            Clock fixedClock = Clock.fixed(Instant.ofEpochMilli(200_000L), ZoneOffset.UTC);
            DingTalkReplyContextStore expStore =
                    new DingTalkReplyContextStore(fixedClock, 16, true);
            expStore.put(
                    "dt-1",
                    "fake-msg-04",
                    base + "/robot/sendBySession?session=fake-exp",
                    100_000L,
                    "fake-staff-001",
                    "fake-cid-001");
            DingTalkGroupQuoteReply expSender =
                    new DingTalkGroupQuoteReply(
                            base, tokens, "fake-robot", new DingTalkWebhookReplyClient(), expStore);
            expSender
                    .send(
                            address,
                            normalGroupInbound("fake-msg-04", "fake-staff-001", "测试用户A"),
                            assistantMsg("过期退回回复"),
                            fallback)
                    .block();
            assertEquals(1, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(0).get("path"));
            saveEvidence(evidenceDir, "04-fallback-webhook-expired.json", currentCalls);

            // 5. Fallback: missing sessionWebhook
            currentCalls.clear();
            expSender
                    .send(
                            address,
                            normalGroupInbound("fake-msg-05", "fake-staff-001", "测试用户A"),
                            assistantMsg("缺失退回回复"),
                            fallback)
                    .block();
            assertEquals(1, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(0).get("path"));
            saveEvidence(evidenceDir, "05-fallback-webhook-missing.json", currentCalls);

            // 6. Fallback: missing senderStaffId
            currentCalls.clear();
            DingTalkReplyContextStore noStaffStore = new DingTalkReplyContextStore(true);
            noStaffStore.put(
                    "dt-1",
                    "fake-msg-06",
                    base + "/robot/sendBySession?session=fake-nostaff",
                    System.currentTimeMillis() + 60_000L,
                    "",
                    "fake-cid-001");
            DingTalkGroupQuoteReply noStaffSender =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            noStaffStore);
            noStaffSender
                    .send(
                            address,
                            normalGroupInbound("fake-msg-06", "", "外部用户"),
                            assistantMsg("无staffId退回回复"),
                            fallback)
                    .block();
            assertEquals(1, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(0).get("path"));
            saveEvidence(evidenceDir, "06-fallback-missing-staff-id.json", currentCalls);

            // 7. Fallback: webhook rejected with errcode != 0
            currentCalls.clear();
            rejectWebhook.set(true);
            noStaffStore.put(
                    "dt-1",
                    "fake-msg-07",
                    base + "/robot/sendBySession?session=fake-rej",
                    System.currentTimeMillis() + 60_000L,
                    "fake-staff-001",
                    "fake-cid-001");
            noStaffSender
                    .send(
                            address,
                            normalGroupInbound("fake-msg-07", "fake-staff-001", "测试用户A"),
                            assistantMsg("拒绝退回回复"),
                            fallback)
                    .block();
            rejectWebhook.set(false);
            assertEquals(2, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(1).get("path"));
            saveEvidence(evidenceDir, "07-fallback-webhook-rejected.json", currentCalls);

            // 8. Fallback: auto-answer missing mentionUserId
            currentCalls.clear();
            autoSender
                    .send(
                            address,
                            autoAnswerInbound("fake-open-003", "", "测试用户C"),
                            assistantMsg("缺mentionUserId退回"),
                            fallback)
                    .block();
            assertEquals(1, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(0).get("path"));
            saveEvidence(
                    evidenceDir, "08-fallback-auto-answer-missing-mention-id.json", currentCalls);

            // 9. Fallback: auto-answer missing card template
            currentCalls.clear();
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
            DingTalkGroupQuoteReply noTplSender =
                    new DingTalkGroupQuoteReply(
                            base,
                            tokens,
                            "fake-robot",
                            new DingTalkWebhookReplyClient(),
                            null,
                            new DingTalkAiCardClient(MAPPER),
                            noTplCfg);
            noTplSender
                    .send(
                            address,
                            autoAnswerInbound("fake-open-002", "fake-staff-002", "测试用户B"),
                            assistantMsg("缺卡片模板退回"),
                            fallback)
                    .block();
            assertEquals(1, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(0).get("path"));
            saveEvidence(
                    evidenceDir, "09-fallback-auto-answer-no-card-template.json", currentCalls);

            // 10. Fallback: auto-answer card createAndDeliver 403
            currentCalls.clear();
            rejectCard.set(true);
            autoSender
                    .send(
                            address,
                            autoAnswerInbound("fake-open-002", "fake-staff-002", "测试用户B"),
                            assistantMsg("卡片投放失败退回"),
                            fallback)
                    .block();
            rejectCard.set(false);
            assertEquals(2, currentCalls.size());
            assertEquals("/v1.0/robot/groupMessages/send", currentCalls.get(1).get("path"));
            saveEvidence(
                    evidenceDir, "10-fallback-auto-answer-card-deliver-403.json", currentCalls);

            assertFalse(currentCalls.toString().contains("<font"));
        } finally {
            server.stop(0);
        }
    }

    private static ResilientDingTalkChannel newChannel(
            String base, boolean withCard, String replyText) {
        Map<String, Object> props = new LinkedHashMap<>();
        props.put("appKey", "fake-ak");
        props.put("appSecret", "fake-as");
        props.put("robotCode", "fake-robot");
        props.put("apiBase", base);
        props.put("streamRegisterUrl", base + "/v1.0/gateway/connections/open");
        if (withCard) {
            props.put("aiCardTemplateId", "fake-tpl-001.schema");
        }
        ResilientDingTalkChannel ch =
                ResilientDingTalkChannel.fromProperties(
                        "dt-1",
                        ChannelConfig.of("dt-1", "agent-1"),
                        props,
                        DingTalkStreamKeepaliveOptions.defaults());
        ch.init(
                new Gateway() {
                    @Override
                    public void bindMainAgent(HarnessAgent agent) {}

                    @Override
                    public Mono<Msg> run(MsgContext context, List<Msg> messages) {
                        return Mono.just(assistantMsg(replyText));
                    }
                });
        return ch;
    }

    private static JsonNode inboundPayload(
            String base, String msgId, String staffId, String nick, long expiredAtMs)
            throws Exception {
        Map<String, Object> payload = new LinkedHashMap<>();
        payload.put("msgtype", "text");
        payload.put("text", Map.of("content", "你好"));
        payload.put("msgId", msgId);
        payload.put("conversationType", "2");
        payload.put("conversationId", "fake-cid-001");
        payload.put("senderStaffId", staffId);
        payload.put("senderId", "fake-open-001");
        payload.put("senderNick", nick);
        payload.put("isInAtList", true);
        payload.put("sessionWebhook", base + "/robot/sendBySession?session=fake-session");
        payload.put("sessionWebhookExpiredTime", expiredAtMs);
        return MAPPER.valueToTree(payload);
    }

    private static InboundMessage normalGroupInbound(String msgId, String staffId, String nick) {
        Map<String, Object> meta = new LinkedHashMap<>();
        meta.put("channelMessageId", msgId);
        meta.put("conversationId", "fake-cid-001");
        meta.put("senderNick", nick);
        if (staffId != null && !staffId.isBlank()) {
            meta.put("senderStaffId", staffId);
        }
        Msg msg = Msg.builder().role(MsgRole.USER).textContent("你好").metadata(meta).build();
        return InboundMessage.builder("dt-1", Peer.group("fake-cid-001"), List.of(msg))
                .senderId(staffId == null || staffId.isBlank() ? "fake-cid-001" : staffId)
                .build();
    }

    private static InboundMessage autoAnswerInbound(
            String openId, String mentionUserId, String nick) {
        Map<String, Object> meta = new LinkedHashMap<>();
        meta.put("channelMessageId", "fake-auto-msg");
        meta.put("conversationId", "fake-cid-001");
        meta.put("mentioned", Boolean.FALSE);
        meta.put("senderNick", nick);
        meta.put("senderStaffId", openId);
        meta.put("rawSenderId", openId);
        if (mentionUserId != null && !mentionUserId.isBlank()) {
            meta.put("mentionUserId", mentionUserId);
        }
        Msg msg = Msg.builder().role(MsgRole.USER).textContent("知识库问题").metadata(meta).build();
        return InboundMessage.builder("dt-1", Peer.group("fake-cid-001"), List.of(msg))
                .senderId(openId)
                .build();
    }

    private static Msg assistantMsg(String text) {
        return Msg.builder().role(MsgRole.ASSISTANT).textContent(text).build();
    }

    private static void saveEvidence(String dir, String fileName, List<Map<String, Object>> calls)
            throws IOException {
        if (dir == null || dir.isBlank()) {
            return;
        }
        Path outDir = Path.of(dir);
        Files.createDirectories(outDir);
        Map<String, Object> doc = new LinkedHashMap<>();
        doc.put("scenario", fileName.replace(".json", ""));
        doc.put("calls", new ArrayList<>(calls));
        Files.writeString(
                outDir.resolve(fileName),
                MAPPER.writeValueAsString(doc) + "\n",
                StandardCharsets.UTF_8);
    }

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
