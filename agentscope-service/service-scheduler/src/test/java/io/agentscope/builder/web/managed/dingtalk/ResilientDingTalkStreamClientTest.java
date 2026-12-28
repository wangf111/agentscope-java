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
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ch.qos.logback.classic.Logger;
import ch.qos.logback.classic.spi.ILoggingEvent;
import ch.qos.logback.classic.spi.IThrowableProxy;
import ch.qos.logback.core.read.ListAppender;
import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpServer;
import io.agentscope.extensions.channel.dingtalk.DingTalkChannelProperties;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.concurrent.CopyOnWriteArrayList;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.BooleanSupplier;
import org.junit.jupiter.api.AfterEach;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.slf4j.LoggerFactory;

/** Isolated tests against a local RFC 6455 server; never contacts DingTalk. */
class ResilientDingTalkStreamClientTest {

    private static final ObjectMapper JSON = new ObjectMapper();
    private static final String APP_SECRET = "test-app-secret-DO-NOT-LOG-7f3a";
    private static final String TICKET = "test-ticket-DO-NOT-LOG-91bc";

    private MiniWebSocketServer ws;
    private HttpServer register;
    private final List<JsonNode> received = new CopyOnWriteArrayList<>();
    private ResilientDingTalkStreamClient client;
    private ListAppender<ILoggingEvent> logs;
    private Logger root;

    static final class FakeTime implements ResilientDingTalkStreamClient.TimeSource {
        final AtomicLong wallOffsetMs = new AtomicLong();

        @Override
        public long wallClockMs() {
            return System.currentTimeMillis() + wallOffsetMs.get();
        }

        @Override
        public long monoNanos() {
            return System.nanoTime();
        }
    }

    private final FakeTime time = new FakeTime();

    @BeforeEach
    void setUp() throws Exception {
        ws = new MiniWebSocketServer();
        register = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        register.createContext(
                "/open",
                ex -> {
                    ex.getRequestBody().readAllBytes();
                    String body =
                            "{\"endpoint\":\"ws://127.0.0.1:"
                                    + ws.port()
                                    + "/connect\",\"ticket\":\""
                                    + TICKET
                                    + "\"}";
                    byte[] b = body.getBytes(StandardCharsets.UTF_8);
                    ex.getResponseHeaders().add("Content-Type", "application/json");
                    ex.sendResponseHeaders(200, b.length);
                    ex.getResponseBody().write(b);
                    ex.close();
                });
        register.start();
        root = (Logger) LoggerFactory.getLogger(org.slf4j.Logger.ROOT_LOGGER_NAME);
        logs = new ListAppender<>();
        logs.start();
        root.addAppender(logs);
    }

    @AfterEach
    void tearDown() {
        if (client != null) {
            client.stop();
        }
        root.detachAppender(logs);
        register.stop(0);
        ws.close();
    }

    private ResilientDingTalkStreamClient newClient(DingTalkStreamKeepaliveOptions options) {
        DingTalkChannelProperties props =
                new DingTalkChannelProperties(
                        "test-app-key",
                        APP_SECRET,
                        "robot",
                        "stream",
                        null,
                        "http://127.0.0.1:9",
                        "http://127.0.0.1:9",
                        "http://127.0.0.1:" + register.getAddress().getPort() + "/open");
        client =
                new ResilientDingTalkStreamClient(
                        props, received::add, options, time, "test-channel");
        return client;
    }

    private static DingTalkStreamKeepaliveOptions opts(
            long ping, long pong, long jump, long probe) {
        return new DingTalkStreamKeepaliveOptions(ping, pong, jump, probe, 15_000L, 200L, 1_000L);
    }

    private static void await(String what, long timeoutMs, BooleanSupplier cond)
            throws InterruptedException {
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (System.currentTimeMillis() < deadline) {
            if (cond.getAsBoolean()) {
                return;
            }
            Thread.sleep(25);
        }
        throw new AssertionError("timeout waiting for: " + what);
    }

    private static List<String> allTexts(MiniWebSocketServer s) {
        return s.connections().stream().flatMap(c -> c.texts.stream()).toList();
    }

    private static boolean hasText(MiniWebSocketServer.Conn c, String needle) {
        return c != null && c.texts.stream().anyMatch(t -> t.contains(needle));
    }

    @Test
    void scenario1_normalHeartbeatAndSystemPingEcho() throws Exception {
        newClient(opts(300, 2_000, 15_000, 5_000)).start();
        await("connected", 5_000, () -> client.healthSnapshot().connected());
        MiniWebSocketServer.Conn c = ws.latest();
        await("client pings", 5_000, () -> c.pings.get() >= 2);
        Thread.sleep(1_000);
        assertEquals(1, ws.acceptedConnections(), "healthy connection must not reconnect");
        assertTrue(client.healthSnapshot().connected());
        assertTrue(client.healthSnapshot().lastPongEpochMs() > 0, "pong recorded");

        c.sendText(
                "{\"specVersion\":\"1.0\",\"type\":\"SYSTEM\",\"headers\":{\"topic\":\"ping\","
                        + "\"messageId\":\"sys-ping-1\",\"contentType\":\"application/json\"},"
                        + "\"data\":\"{\\\"opaque\\\":\\\"abc-123\\\"}\"}");
        await("system ping reply", 5_000, () -> hasText(c, "sys-ping-1"));
        String reply = c.texts.stream().filter(t -> t.contains("sys-ping-1")).findFirst().get();
        JsonNode node = JSON.readTree(reply);
        assertEquals(200, node.path("code").asInt());
        assertEquals("sys-ping-1", node.path("headers").path("messageId").asText());
        assertEquals("{\"opaque\":\"abc-123\"}", node.path("data").asText());
        assertTrue(client.healthSnapshot().lastInboundEpochMs() > 0);
    }

    @Test
    void scenario2_systemDisconnectTriggersFastReconnectAndCallbacksFlow() throws Exception {
        newClient(opts(5_000, 2_000, 15_000, 5_000)).start();
        await("connected", 5_000, () -> client.healthSnapshot().connected());
        MiniWebSocketServer.Conn first = ws.latest();
        long t0 = System.currentTimeMillis();
        first.sendText(
                "{\"type\":\"SYSTEM\",\"headers\":{\"topic\":\"disconnect\","
                        + "\"messageId\":\"sys-dc-1\"},\"data\":\"{}\"}");
        await("reconnected", 5_000, () -> ws.acceptedConnections() >= 2);
        long elapsed = System.currentTimeMillis() - t0;
        assertTrue(elapsed < 3_000, "disconnect reconnect should be fast, took " + elapsed);
        await("connected again", 5_000, () -> client.healthSnapshot().connected());
        MiniWebSocketServer.Conn second = ws.latest();
        second.sendText(
                "{\"type\":\"CALLBACK\",\"headers\":{\"topic\":\"/v1.0/im/bot/messages/get\","
                        + "\"messageId\":\"cb-1\"},\"data\":\"{\\\"msgId\\\":\\\"m-1\\\"}\"}");
        await("callback ack", 5_000, () -> hasText(second, "cb-1"));
        JsonNode ack =
                JSON.readTree(
                        second.texts.stream().filter(t -> t.contains("cb-1")).findFirst().get());
        assertEquals(200, ack.path("code").asInt());
        await("consumer", 5_000, () -> !received.isEmpty());
        assertEquals("m-1", received.get(0).path("msgId").asText());
    }

    @Test
    void scenario3_silentBlackholeDetectedByPongTimeoutAndRebuilt() throws Exception {
        newClient(opts(300, 800, 15_000, 5_000)).start();
        await("connected", 5_000, () -> client.healthSnapshot().connected());
        ws.replyPong = false; // TCP stays open, server never answers pings
        await("blackhole detected and rebuilt", 8_000, () -> ws.acceptedConnections() >= 2);
        assertTrue(ws.connections().get(0).closed || ws.openConnections().size() <= 1);
        ws.replyPong = true;
        await("recovered", 5_000, () -> client.healthSnapshot().connected());
        assertTrue(client.healthSnapshot().reconnectCount() >= 1);
        MiniWebSocketServer.Conn latest = ws.latest();
        latest.sendText(
                "{\"type\":\"CALLBACK\",\"headers\":{\"messageId\":\"cb-after\"},"
                        + "\"data\":\"{\\\"msgId\\\":\\\"m-2\\\"}\"}");
        await("callback after recovery", 5_000, () -> hasText(latest, "cb-after"));
    }

    @Test
    void scenario4_clockJumpProbesAndRebuildsBlackholeQuickly() throws Exception {
        newClient(opts(60_000, 15_000, 15_000, 1_000)).start();
        await("connected", 5_000, () -> client.healthSnapshot().connected());
        MiniWebSocketServer.Conn first = ws.latest();
        ws.replyPong = false;
        Thread.sleep(500);
        assertEquals(0, first.pings.get(), "no regular ping expected before interval");
        time.wallOffsetMs.addAndGet(60_000); // simulate host suspend / wall clock jump
        await("probe ping after clock jump", 3_000, () -> first.pings.get() >= 1);
        long t0 = System.currentTimeMillis();
        await("rebuilt after probe timeout", 4_000, () -> ws.acceptedConnections() >= 2);
        long elapsed = System.currentTimeMillis() - t0;
        assertTrue(elapsed < 3_500, "probe rebuild should use short timeout, took " + elapsed);
        ws.replyPong = true;
        await("recovered", 5_000, () -> client.healthSnapshot().connected());
    }

    @Test
    void scenario5_noCredentialLogsAndStopLeavesNoReconnectOrThreads() throws Exception {
        newClient(opts(300, 800, 15_000, 5_000)).start();
        await("connected", 5_000, () -> client.healthSnapshot().connected());
        ws.replyPong = false;
        await("rebuilt", 8_000, () -> ws.acceptedConnections() >= 2);
        ws.latest()
                .sendText(
                        "{\"type\":\"SYSTEM\",\"headers\":{\"topic\":\"disconnect\"},"
                                + "\"data\":\"{}\"}");
        await("reconnected after disconnect", 5_000, () -> ws.acceptedConnections() >= 3);
        // force a registration failure path as well
        client.stop();
        int accepted = ws.acceptedConnections();
        Thread.sleep(1_500);
        assertEquals(accepted, ws.acceptedConnections(), "no reconnect after stop");
        assertFalse(client.isRunning());
        boolean threadAlive =
                Thread.getAllStackTraces().keySet().stream()
                        .anyMatch(
                                th ->
                                        th.getName().equals("dingtalk-stream-keepalive")
                                                && th.isAlive());
        assertFalse(threadAlive, "scheduler thread must exit after stop");

        StringBuilder all = new StringBuilder();
        for (ILoggingEvent e : logs.list) {
            all.append(e.getFormattedMessage()).append('\n');
            IThrowableProxy tp = e.getThrowableProxy();
            while (tp != null) {
                all.append(tp.getClassName()).append(':').append(tp.getMessage()).append('\n');
                tp = tp.getCause();
            }
        }
        String text = all.toString();
        assertTrue(text.contains("DingTalk Stream"), "expected stream logs captured");
        assertFalse(text.contains(APP_SECRET), "appSecret leaked");
        assertFalse(text.contains(TICKET), "ticket leaked");
        assertFalse(text.contains("?ticket="), "ticket query leaked");
        assertFalse(text.contains("ticket=" + TICKET));
        ChannelRuntimeHealth.HealthSnapshot snap = client.healthSnapshot();
        if (snap.lastError() != null) {
            assertFalse(snap.lastError().contains(TICKET));
            assertFalse(snap.lastError().contains(APP_SECRET));
        }
        assertNotNull(snap);
    }
}
